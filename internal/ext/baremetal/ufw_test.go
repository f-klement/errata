package baremetal

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ufwDocOf is the document ufwVerbose makes of out, or the test fails.
func ufwDocOf(t *testing.T, out string) ufwActive {
	t.Helper()
	doc, err := ufwVerbose([]byte(out))
	if err != nil {
		t.Fatalf("ufwVerbose: %v", err)
	}
	return doc.active
}

// The ground truth: testdata/tool/ufw-grid.txt is what ufw 0.36.2 wrote
// for status verbose over 427 rules, made at random from every form its
// command line takes (route rules, interfaces, apps on either side, ports,
// ranges and lists of them, every protocol, log and log-all, comments),
// with app profiles named log, ALLOW IN, Web on eth0 and Anywhere,
// interfaces named ALLOW, IN, on and Anywhere, and comments holding #,
// (log) and a rule's columns. ufw-grid.jsonl holds each rule's fields, in
// the same order, as ufw's own rule objects hold them (the lab: Debian 13,
// in an unshared network namespace, ufw's UFWFrontend read from Python).
// The reader reads every line, and each into the fields ufw holds.
// Planted breaks: the protocol taken from the To alone; a route rule's
// interfaces not swapped; the (v6) inside an app's parentheses never read;
// the log attribute never read; the From's padding not required.
func TestUfwReadsEachRuleAsUfwHoldsIt(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(fixtureDir(t), "ufw-grid.txt"))
	if err != nil {
		t.Fatal(err)
	}
	doc := ufwDocOf(t, string(data))
	f, err := os.Open(filepath.Join(fixtureDir(t), "ufw-grid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var want []ufwRule
	for sc := bufio.NewScanner(f); sc.Scan(); {
		var o struct {
			Action, Direction, Dst, Dport, Src, Sport, Protocol, Dapp, Sapp string
			InterfaceIn                                                     string `json:"interface_in"`
			InterfaceOut                                                    string `json:"interface_out"`
			Logtype, Comment                                                string
			V6                                                              bool
		}
		if err := json.Unmarshal(sc.Bytes(), &o); err != nil {
			t.Fatal(err)
		}
		family := map[bool]string{false: "ipv4", true: "ipv6"}[o.V6]
		any := map[string]string{"0.0.0.0/0": "any", "::/0": "any"}
		want = append(want, ufwRule{
			Action: o.Action, Direction: o.Direction,
			ToAddress: cmpOr(any[o.Dst], o.Dst), ToPort: o.Dport, ToApp: o.Dapp,
			FromAddress: cmpOr(any[o.Src], o.Src), FromPort: o.Sport, FromApp: o.Sapp,
			Protocol: o.Protocol, Family: family, InterfaceIn: o.InterfaceIn, InterfaceOut: o.InterfaceOut,
			Log: o.Logtype, Comment: o.Comment,
		})
	}
	if len(want) != 427 || len(doc.Rules) != len(want) {
		t.Fatalf("read %d rules, and ufw holds %d", len(doc.Rules), len(want))
	}
	for i := range want {
		if doc.Rules[i] != want[i] {
			t.Errorf("rule %d: read %+v, ufw holds %+v", i+1, doc.Rules[i], want[i])
		}
	}
}

// The status of a host as ufw 0.36.2 wrote it, read into the document a
// reader can check by hand: logging low, the default policies, SSH from a
// LAN and a ULA, the web ports from anywhere on IPv4 and IPv6, and SMTP
// rejected going out. An inactive firewall is the document with status
// inactive alone, and an active one with no rules has an empty list.
// Planted breaks: logging read as on; Family ipv6 never set; an inactive
// firewall replying the default policies' fields.
func TestUfwStatusIsReadIntoItsDocument(t *testing.T) {
	data, err := run{}.ufwReply([]byte(toolFixture(t, "ufw-status-verbose.txt")), moreFrom(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != toolFixture(t, "ufw-status-verbose.json") {
		t.Errorf("read\n%s\nwant\n%s", got, toolFixture(t, "ufw-status-verbose.json"))
	}
	if data, err := (run{}).ufwReply([]byte(ufwInactive), moreFrom(t, nil)); err != nil || string(data) != `{"status":"inactive"}` {
		t.Errorf("an inactive firewall: %s, %v", data, err)
	}
	empty := "Status: active\nLogging: off\nDefault: deny (incoming), allow (outgoing), disabled (routed)\nNew profiles: skip\n"
	if data, err := (run{}).ufwReply([]byte(empty), moreFrom(t, nil)); err != nil || string(data) != `{"status":"active","logging":"off","default":{"incoming":"deny","outgoing":"allow","routed":"disabled"},"new_profiles":"skip","rules":[]}` {
		t.Errorf("an active firewall with no rules: %s, %v", data, err)
	}
}

// An answer ufw would not write is an error, never a document a rule could
// pass on: nothing, a status ufw does not write, Logging: unknown, which
// ufw writes for a level it does not know, a policy it does not write,
// rules under no heading or under one ufw does not write, or with no
// empty line after them, a heading with no rule, a line that is no rule, a field padded otherwise than ufw pads
// it, a line ufw would write for two rules read apart, an address of one
// family in a rule of the other, and text that is not UTF-8. Planted breaks: the
// Logging pattern taking unknown; the heading not checked; the family
// check dropped; the round trip through line dropped.
func TestAUfwAnswerOutOfShapeIsAnError(t *testing.T) {
	open := "Status: active\nLogging: on (low)\nDefault: deny (incoming), allow (outgoing), deny (routed)\nNew profiles: skip\n"
	rules := open + "\n" + ufwHeader + "\n" + ufwRuler + "\n"
	for out, want := range map[string]string{
		"":                      "nothing, where it writes Status: inactive",
		"Status: inactive":      "has no line break at its end",
		"Status: inactive\nx\n": `"Status: inactive", where it writes Status: active or Status: inactive`,
		"Status: enabled\n":     "where it writes Status: active",
		strings.Replace(open, "on (low)", "unknown", 1):                                  `"Logging: unknown", which is no logging level ufw writes`,
		strings.Replace(open, "deny (incoming)", "drop (incoming)", 1):                   "which is no default policy ufw writes",
		strings.Replace(open, "skip", "accept", 1):                                       "which is no policy of new profiles ufw writes",
		open + "\n22/tcp                     ALLOW IN    Anywhere                  \n\n": "rules under no heading",
		rules + "22/tcp                     ALLOW IN    Anywhere                  \n":    "rules under no heading",
		rules + "\n": "a heading of rules and no rule under it",
		open + "\nTo                         Action      Source\n" + ufwRuler + "\n22/tcp                     ALLOW IN    Anywhere                  \n\n": "rules under no heading",
		rules + "22/tcp                     ALLOW IN    \n\n":                                  "is no rule as ufw status verbose writes one",
		rules + "22/tcp                     PERMIT IN   Anywhere                  \n\n":        "is no rule",
		rules + "22/tcp                    ALLOW IN    Anywhere                  \n\n":         "is no rule",
		rules + "22/tcp                     ALLOW IN    Anywhere\n\n":                          "is no rule",
		rules + "22/tcp                     ALLOW IN    Anywhere/tcp              \n\n":        "is no rule",
		rules + "22/tcp                     ALLOW IN    10.0.0.0/8 (v6)           \n\n":        "is no rule",
		rules + "10.0.0.5 22/tcp            ALLOW IN    2001:db8::/32             \n\n":        "is no rule",
		rules + "9000                       ALLOW IN    Anywhere                   # \xff\n\n": "text that is not UTF-8",
	} {
		_, err := run{}.ufwReply([]byte(out), moreFrom(t, nil))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ufw writing %q: %v, want an error naming %q", out, err, want)
		}
	}
}

// Two forms ufw never writes, which the round trip alone would take,
// since written back each gives its line again: an address with a zone,
// fe80::1%eth0, which ufw refuses as no address, and an interface's name
// of 16 bytes, which set_interface refuses as too long (both measured,
// ufw 0.36.2). Each line is refused. Planted breaks: ufwAddress taking an
// address with a zone; ufwIface taking a name past 15 bytes.
func TestAUfwRuleInAFormUfwNeverWritesIsRefused(t *testing.T) {
	for _, r := range []ufwRaw{
		{action: "allow", direction: "in", dst: "fe80::1%eth0", dport: "22", src: "::/0", sport: "any", protocol: "tcp", v6: true},
		{action: "allow", direction: "in", dst: "0.0.0.0/0", dport: "22", src: "0.0.0.0/0", sport: "any", protocol: "tcp", ifaceIn: "abcdefghijklmnop"},
	} {
		if rule, err := ufwRuleLine(r.line()); err == nil {
			t.Errorf("%q read as %+v, want it refused", r.line(), rule)
		}
	}
}

// A line with more than one reading that uses no app named v6, log or
// log-all is refused, whichever comes first: no line in the grid has two
// such readings, so the readings are given here as ufwRuleLine would pass
// them. One plain reading beside one with an app named v6 is the plain
// one. Planted break: ufwChoose taking the first of several plain
// readings.
func TestUfwChoosesAReadingOnlyWhereOneIsPlain(t *testing.T) {
	plain := ufwRule{Action: "allow", ToPort: "22"}
	other := ufwRule{Action: "allow", ToPort: "22", ToApp: "OpenSSH"}
	v6 := ufwRule{Action: "allow", ToPort: "22", ToApp: "v6"}
	if rule, err := ufwChoose([]ufwRule{plain, other}); err == nil {
		t.Errorf("two plain readings: %+v, want an error", rule)
	}
	if rule, err := ufwChoose([]ufwRule{v6, plain}); err != nil || rule != plain {
		t.Errorf("a reading with an app named v6 and a plain one: %+v, %v; want %+v", rule, err, plain)
	}
}

// Each rule ufw writes reads back into the rule that writes it, in the
// forms the grid holds and the ones it leaves to chance: an app named log
// on a To, and one named v6 on the To of an IPv4 rule, which only one
// reading gives back; an IPv6 rule with ports on
// both sides and no address, which ufw writes as an IPv4 rule from an app
// named v6 to one, and a From of 26 columns or more that logs, which ufw
// writes as the From of an app named log, each read as ufw's own words
// (ufwRuleLine); an app on both sides, the To past its 26
// columns, the From past its 26 with a log attribute, a comment that
// holds what a From and a log attribute look like, and an IPv6 rule with
// an app and an address. Planted breaks: the comment cut at its last #;
// the reading with no app named so not preferred.
func TestUfwReadsEachRuleBackIntoTheRuleThatWritesIt(t *testing.T) {
	for _, r := range []ufwRaw{
		{action: "allow", direction: "in", dst: "0.0.0.0/0", dport: "7001", dapp: "log", src: "10.0.0.0/8", sport: "any", protocol: "tcp"},
		{action: "allow", direction: "in", dst: "0.0.0.0/0", dport: "53", dapp: "v6", src: "10.0.0.0/8", sport: "any", protocol: "any"},
		{action: "allow", direction: "in", dst: "::/0", dport: "22", src: "::/0", sport: "53", protocol: "tcp", v6: true},
		{action: "deny", direction: "in", dst: "2001:db8::1", dport: "any", src: "2001:db8:1234:5678:9abc:def0:1234:5678", sport: "53", protocol: "any", v6: true, log: "log"},
		{action: "limit", direction: "in", dst: "0.0.0.0/0", dport: "22", dapp: "OpenSSH", src: "0.0.0.0/0", sport: "53", sapp: "Bind9", protocol: "tcp"},
		{action: "deny", direction: "out", dst: "2001:db8:1234:5678:9abc:def0:1234:5678", dport: "7003,7004", dapp: "Web on eth0", src: "::/0", sport: "any", protocol: "tcp", v6: true, ifaceOut: "a,b=c%d"},
		{action: "reject", direction: "fwd", dst: "::/0", dport: "any", src: "fd00::/8", sport: "1000:2000", protocol: "udp", v6: true, ifaceIn: "ALLOW", ifaceOut: "on", log: "log-all"},
		{action: "allow", direction: "in", dst: "0.0.0.0/0", dport: "9000", src: "0.0.0.0/0", sport: "any", protocol: "any", comment: "Anywhere (log) # x  "},
		{action: "allow", direction: "in", dst: "2001:db8::1", dport: "22", dapp: "OpenSSH", src: "::/0", sport: "any", protocol: "tcp", v6: true},
	} {
		rule, err := ufwRuleLine(r.line())
		if err != nil || rule != r.rule() {
			t.Errorf("%q read as %+v, %v; want %+v", r.line(), rule, err, r.rule())
		}
	}
}

// withoutY is a capture of ufw-phantom.txt or its numbered twin less the
// rules commented y, whose second line opens on [ 9]: what is left is the
// rule 2222/tcp commented x, whose comment's second line is a deny that
// ufw status verbose writes as it writes a real one.
func withoutY(s string) string {
	var kept []string
	for line := range strings.Lines(s) {
		if !strings.Contains(line, "# y") && !strings.HasPrefix(line, "[ 9]") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// A rule a comment wrote is never read: ufw allow 2222/tcp comment
// $'x\n22/tcp   DENY IN   Anywhere' makes ufw status verbose write a
// deny that is not there, which status verbose alone reads as a rule
// (shown here first), so a rule asking for that deny would pass on it.
// status numbered writes the same line with no number before it, and the
// read is refused. Where the comment's second line opens on a number, as
// [ 9] does, status verbose refuses it itself. A comment that ends in a
// line break writes an empty line where ufw writes none, between two
// rules of one direction or after the last, and is refused too, so its
// comment is never read cut short. A status numbered that is no active
// firewall's rule list under ufw's heading is refused, and so is one
// whose numbers do not run 1, 2 and so on to the count of rules status
// verbose read: a number skipped, a rule fewer, and the race of the 2222
// rules deleted between the two commands, where status numbered, written
// afresh, holds no line of the comment and its numbers run in order, but
// three rules where status verbose read seven. Captured, ufw
// 0.36.2. Planted breaks:
// ufwReply never running status numbered; ufwCounted taking any line; the
// empty line between rules of one direction taken; the empty line after
// the last rule taken.
func TestAUfwRuleACommentWroteIsNeverRead(t *testing.T) {
	verbose, numbered := withoutY(toolFixture(t, "ufw-phantom.txt")), withoutY(toolFixture(t, "ufw-phantom-numbered.txt"))
	raced := "Status: active\n\n     " + ufwHeader + "\n     " + ufwRuler + "\n" +
		"[ 1] 80/tcp                     ALLOW IN    Anywhere                   # web\n" +
		"[ 2] 10.0.0.0/8 53/udp on eth1  ALLOW FWD   Anywhere on eth0           # rt\n" +
		"[ 3] 80/tcp (v6)                ALLOW IN    Anywhere (v6)              # web\n\n"
	doc, err := ufwVerbose([]byte(verbose))
	if err != nil || !slices.ContainsFunc(doc.active.Rules, func(r ufwRule) bool { return r.Action == "deny" && r.ToPort == "22" }) {
		t.Fatalf("status verbose alone: %+v, %v; want it to read the deny the comment wrote, which this test stands on", doc.active.Rules, err)
	}
	if data, err := (run{}).ufwReply([]byte(verbose), moreFrom(t, map[int]string{0: numbered})); err == nil || !strings.Contains(err.Error(), `"22/tcp                     DENY IN     Anywhere                  ", which does not open on the number of rule 2`) {
		t.Errorf("the deny a comment wrote: %s, %v; want it refused by status numbered", data, err)
	}
	for answer, want := range map[string]string{
		"Status: inactive\n":                          "lines that are no active firewall's rules under ufw's heading",
		strings.Replace(numbered, "     To", "To", 1): "lines that are no active firewall's rules under ufw's heading",
		numbered + "x":                                "has no line break at its end",
		raced:                                         "3 rules, where status verbose wrote 7",
	} {
		if data, err := (run{}).ufwReply([]byte(verbose), moreFrom(t, map[int]string{0: answer})); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status numbered writing %q: %s, %v; want an error naming %q", answer, data, err, want)
		}
	}
	commented, counted := toolFixture(t, "ufw-commented.txt"), toolFixture(t, "ufw-commented-numbered.txt")
	lessLast, _, _ := strings.Cut(counted, "[ 8]")
	for answer, want := range map[string]string{
		counted: "",
		strings.Replace(counted, "[ 8]", "[ 9]", 1): `"[ 9] 8080/tcp (v6)`,
		strings.Replace(counted, "[ 2]", "[2] ", 1): `which does not open on the number of rule 2`,
		lessLast + "\n": "7 rules, where status verbose wrote 8",
	} {
		_, err := (run{}).ufwReply([]byte(commented), moreFrom(t, map[int]string{0: answer}))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("status numbered writing %q: %v, want %q", answer, err, cmpOr(want, "no error"))
		}
	}
	if data, err := (run{}).ufwReply([]byte(toolFixture(t, "ufw-phantom.txt")), moreFrom(t, nil)); err == nil || !strings.Contains(err.Error(), `"[ 9] 22/tcp`) {
		t.Errorf("a comment's line that opens on a number: %s, %v; want it refused", data, err)
	}
	open := "Status: active\nLogging: on (low)\nDefault: deny (incoming), allow (outgoing), deny (routed)\nNew profiles: skip\n\n" + ufwHeader + "\n" + ufwRuler + "\n"
	x := "2222/tcp                   ALLOW IN    Anywhere                   # x\n"
	web := "80/tcp                     ALLOW IN    Anywhere                   # web\n"
	out := "25                         DENY OUT    Anywhere                  \n"
	for text, want := range map[string]string{
		open + x + "\n" + web + "\n":       "an empty line between two rules of one direction",
		open + web + x + "\n\n":            "an empty line after the last rule",
		open + "\n" + x + "\n":             "an empty line where ufw writes none",
		open + x + "\n\n" + out + "\n":     "an empty line where ufw writes none",
		open + web + x + "\n" + out + "\n": "",
	} {
		_, err := ufwVerbose([]byte(text))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("ufw writing %q: %v, want %q", text, err, cmpOr(want, "no error"))
		}
	}
}
