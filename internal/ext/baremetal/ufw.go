package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// ufw: status runs ufw status verbose (#373), which writes text: the
// plugin reads it here into a JSON document that json reads, as it reads
// the kernel's tables (table.go), since a regex over ufw's columns would
// read an app's name, an interface or a comment as a rule's fields.
// Everything is measured against ufw 0.36.2 (Debian 13), its
// backend_iptables.get_status read in its source and its output captured
// in a lab: testdata/tool/ufw-grid.txt holds what it wrote for 427 rules
// and ufw-grid.jsonl the fields of each, from ufw's own rule objects.

// ufwStatus is the one value ufw takes: the status ufw status verbose
// writes.
const ufwStatus = "status"

// ufwModule is ufw: status, the rules and policies ufw status verbose
// writes, replied as a JSON document.
var ufwModule = oneValueTool(oneValueRead{
	value: ufwStatus, field: func(s Spec) string { return s.Ufw },
	tool: tool{key: "ufw", argv: []string{"ufw", "status", "verbose"}, more: [][]string{ufwNumbered}, check: run.ufwReply},
	path: "/ufw/status.json", what: "the rules and policies ufw status verbose writes", sudo: sudoTool,
	document: func(s Spec) document {
		return document{"ufw " + s.Ufw, "'rules[*]', as: record, fields: {action: action, port: to_port, from: from_address}"}
	},
	reader: "json, such as json: {path: status}, which is inactive for a firewall that is off",
})

// ufwInactive is what ufw status verbose writes where its chains are not
// loaded: iptables -L ufw-user-input exits 1. It writes nothing else then.
const ufwInactive = "Status: inactive\n"

// The four lines that open an active firewall's status, each read whole:
// the logging level, or off; the default policies, routed disabled where
// the host forwards no packets; and the policy of an app profile ufw has
// not seen. ufw writes Logging: unknown where its config names no level
// it knows, which no pattern here takes, so a rule over it is unknown.
var (
	ufwLogging  = regexp.MustCompile(`^Logging: (?:off|on \((low|medium|high|full)\))$`)
	ufwDefaults = regexp.MustCompile(`^Default: (allow|deny|reject) \(incoming\), (allow|deny|reject) \(outgoing\), (allow|deny|reject|disabled) \(routed\)$`)
	ufwProfiles = regexp.MustCompile(`^New profiles: (skip|allow|deny|reject)$`)
)

// The two lines that head the rules, as get_status pads them.
const (
	ufwHeader = "To                         Action      From"
	ufwRuler  = "--                         ------      ----"
)

// ufwActive is the document of an active firewall: its logging level or
// off, its default policies and the policy of new app profiles, and a
// record for each rule, in ufw's order.
type ufwActive struct {
	Status      string    `json:"status"`
	Logging     string    `json:"logging"`
	Default     ufwPolicy `json:"default"`
	NewProfiles string    `json:"new_profiles"`
	Rules       []ufwRule `json:"rules"`
}

// ufwPolicy is ufw's default policy for each chain.
type ufwPolicy struct {
	Incoming string `json:"incoming"`
	Outgoing string `json:"outgoing"`
	Routed   string `json:"routed"`
}

// ufwRule is one rule of ufw status verbose, every field a string: Action
// allow, deny, reject or limit; Direction in, out or fwd, a route rule;
// each side's address, any where ufw writes Anywhere or none, its port as
// ufw writes it (22, 80,443, 1000:2000), any where it writes none, and the
// app profile it came from, empty for none; Protocol, any where ufw writes
// none; Family ipv4 or ipv6; the interfaces the rule matches packets
// coming in and going out on, empty for any; Log, log or log-all where the
// rule logs; and Comment.
type ufwRule struct {
	Action       string `json:"action"`
	Direction    string `json:"direction"`
	ToAddress    string `json:"to_address"`
	ToPort       string `json:"to_port"`
	ToApp        string `json:"to_app"`
	FromAddress  string `json:"from_address"`
	FromPort     string `json:"from_port"`
	FromApp      string `json:"from_app"`
	Protocol     string `json:"protocol"`
	Family       string `json:"family"`
	InterfaceIn  string `json:"interface_in"`
	InterfaceOut string `json:"interface_out"`
	Log          string `json:"log"`
	Comment      string `json:"comment"`
}

// ufwNumbered is the command a ufw read runs after status verbose where a
// rule has a comment (ufwReply).
var ufwNumbered = []string{"ufw", "status", "numbered"}

// ufwReply is the reply of ufw status verbose: its JSON document, once
// every line is one ufw writes. An inactive firewall is the document
// {"status": "inactive"} and no other field, so a rule over its default
// policy or its rules finds no value, and is unknown unless allow_empty
// lists the extractor; a rule that asks status == ['active'] is false.
//
// ufw writes a comment as it is, and a comment may hold a line break, so
// the line after it may be one the comment wrote, a rule that is not
// there, which nothing in status verbose tells from a real one. Where a
// rule has a comment, the plugin runs ufw status numbered, more's 0, which
// writes the same comments and puts [ N] before each rule it writes
// (ufwCounted). A line a comment wrote is the same text in both: it must
// open on [ N] there, and no line that does is a rule of status verbose,
// so the read is refused either way. The numbers must run 1, 2 and so on,
// and end at the count of rules status verbose read, so a rule added or
// dropped between the two commands, or a comment's line break added or
// taken away, is refused too, even where the line a comment wrote is in
// status verbose alone. Two changes that leave the count alike go unseen.
func (r run) ufwReply(data []byte, more toolMore) ([]byte, error) {
	doc, err := ufwVerbose(data)
	if err != nil || !slices.ContainsFunc(doc.active.Rules, func(u ufwRule) bool { return u.Comment != "" }) {
		return doc.json(err)
	}
	numbered, err := more(0)
	if err != nil {
		return nil, err
	}
	if err := ufwCounted(numbered, len(doc.active.Rules)); err != nil {
		return nil, fmt.Errorf("rules with a comment, and ufw status numbered wrote %w", err)
	}
	return doc.json(nil)
}

// ufwDoc is what ufw status verbose read as: raw, the document of an
// inactive firewall, or active's.
type ufwDoc struct {
	raw    []byte
	active ufwActive
}

// json is the reply's bytes of d, or err.
func (d ufwDoc) json(err error) ([]byte, error) {
	switch {
	case err != nil:
		return nil, err
	case d.raw != nil:
		return d.raw, nil
	}
	return json.Marshal(d.active)
}

// ufwVerbose reads what ufw status verbose wrote (ufwReply).
func ufwVerbose(data []byte) (ufwDoc, error) {
	if string(data) == ufwInactive {
		return ufwDoc{raw: []byte(`{"status":"inactive"}`)}, nil
	}
	if len(data) == 0 {
		return ufwDoc{}, errors.New("nothing, where it writes Status: inactive for a firewall that is off")
	}
	if text := string(data); strings.ToValidUTF8(text, "") != text {
		return ufwDoc{}, errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	lines, err := tableLines(data, "the answer")
	if err != nil {
		return ufwDoc{}, err
	}
	doc, err := ufwDocument(lines)
	if err != nil {
		return ufwDoc{}, err
	}
	return ufwDoc{active: doc}, nil
}

// ufwCounted refuses what ufw status numbered wrote unless it is an
// active firewall's status, ufw's heading of rules indented by the width
// of a number, then lines each empty or opening on the next number from
// 1, as ufw writes it, "[%2d] ", and an empty line at the end; the last
// number must be rules, the count of rules status verbose read. A line a
// comment wrote that opens on a number is no rule of status verbose,
// which ufwRuleLine refuses.
func ufwCounted(data []byte, rules int) error {
	lines, err := tableLines(data, "the answer")
	if err != nil {
		return err
	}
	if !ufwCountedHead(lines) {
		return errors.New("lines that are no active firewall's rules under ufw's heading")
	}
	n := 0
	for i, line := range lines[4 : len(lines)-1] {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, fmt.Sprintf("[%2d] ", n+1)) {
			return fmt.Errorf("line %d, %q, which does not open on the number of rule %d", i+5, line, n+1)
		}
		n++
	}
	if n != rules {
		return fmt.Errorf("%d rules, where status verbose wrote %d", n, rules)
	}
	return nil
}

// ufwCountedHead reports whether lines, ufw status numbered's, open on an
// active firewall's status and ufw's heading of rules indented by the
// width of a number, and end in an empty line.
func ufwCountedHead(lines []string) bool {
	const indent = "     "
	return len(lines) >= 5 && lines[0] == "Status: active" && lines[1] == "" && lines[2] == indent+ufwHeader && lines[3] == indent+ufwRuler && lines[len(lines)-1] == ""
}

// ufwDocument reads the lines of an active firewall's status: the four
// lines that open it, then, where it has rules, an empty line, the two
// that head them and a line for each rule, with an empty line between the
// incoming, outgoing and routed rules and after the last.
func ufwDocument(lines []string) (ufwActive, error) {
	doc, err := ufwHead(lines)
	if err != nil || len(lines) == 4 {
		return doc, err
	}
	if doc.Rules, err = ufwRules(lines); err != nil {
		return ufwActive{}, err
	}
	return doc, nil
}

// ufwHead is the document of an active firewall's four opening lines,
// with no rule.
func ufwHead(lines []string) (ufwActive, error) {
	if len(lines) < 4 || lines[0] != "Status: active" {
		return ufwActive{}, fmt.Errorf("%q, where it writes Status: active or Status: inactive", lines[0])
	}
	doc := ufwActive{Status: "active", Rules: []ufwRule{}}
	logging := ufwLogging.FindStringSubmatch(lines[1])
	defaults := ufwDefaults.FindStringSubmatch(lines[2])
	profiles := ufwProfiles.FindStringSubmatch(lines[3])
	switch {
	case logging == nil:
		return ufwActive{}, fmt.Errorf("%q, which is no logging level ufw writes", lines[1])
	case defaults == nil:
		return ufwActive{}, fmt.Errorf("%q, which is no default policy ufw writes", lines[2])
	case profiles == nil:
		return ufwActive{}, fmt.Errorf("%q, which is no policy of new profiles ufw writes", lines[3])
	}
	doc.Logging = cmpOr(logging[1], "off")
	doc.Default = ufwPolicy{Incoming: defaults[1], Outgoing: defaults[2], Routed: defaults[3]}
	doc.NewProfiles = profiles[1]
	return doc, nil
}

// ufwRules reads the rules after the four opening lines of an active
// firewall's status: under ufw's heading, at least one, and an empty
// line after the last.
//
// ufw writes an empty line between its incoming, outgoing and routed
// rules alone, so an empty line anywhere else, one after another, or
// between two rules of one direction, is refused: a comment that ends in a
// line break writes one there, and the comment read would be cut short.
func ufwRules(lines []string) ([]ufwRule, error) {
	if !ufwHeaded(lines) {
		return nil, errors.New("rules under no heading of ufw's, or with no empty line after them")
	}
	var list ufwRuleList
	for i, line := range lines[7 : len(lines)-1] {
		if err := list.add(i+8, line); err != nil {
			return nil, err
		}
	}
	switch {
	case len(list.rules) == 0:
		return nil, errors.New("a heading of rules and no rule under it")
	case list.gap:
		return nil, errors.New("an empty line after the last rule, where ufw writes one alone")
	}
	return list.rules, nil
}

// ufwRuleList is the rules read so far, and gap, whether the line before
// was empty.
type ufwRuleList struct {
	rules []ufwRule
	gap   bool
}

// add reads line n: a rule, or an empty line, which may stand only after
// a rule and before a rule of another direction.
func (l *ufwRuleList) add(n int, line string) error {
	if line == "" {
		if l.gap || len(l.rules) == 0 {
			return fmt.Errorf("line %d, an empty line where ufw writes none", n)
		}
		l.gap = true
		return nil
	}
	rule, err := ufwRuleLine(line)
	if err != nil {
		return fmt.Errorf("line %d, %q, %w", n, line, err)
	}
	if l.gap && rule.Direction == l.rules[len(l.rules)-1].Direction {
		return fmt.Errorf("line %d, an empty line between two rules of one direction, where ufw writes none", n-1)
	}
	l.gap = false
	l.rules = append(l.rules, rule)
	return nil
}

// ufwHeaded reports whether the lines after the four opening ones are an
// empty line, ufw's heading of rules and an empty line at the end.
func ufwHeaded(lines []string) bool {
	return len(lines) >= 8 && lines[4] == "" && lines[5] == ufwHeader && lines[6] == ufwRuler && lines[len(lines)-1] == ""
}

// cmpOr is s, or or where s is empty.
func cmpOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}

// ufwRuleLine reads one rule line: each way the line splits into the
// fields ufw writes, rebuilt as a rule and written again as ufw writes it
// (ufwRaw.line), must give the line back byte for byte. A line no split
// gives back is not ufw's. Where several do, the one that reads no app
// named v6, log or log-all is the line's, and with none or more than one
// such the line is refused. ufw writes its own words in those
// parentheses: an IPv6 rule with ports on both sides and no address as 22
// (v6) and 53 (v6), as it writes an IPv4 rule from the app v6 to the app
// v6, and a From of 26 columns or more that logs as 2001:db8::1 53 (log),
// as it writes the From of the app log (ufw-grid.txt holds both). Refusing
// such lines would make a host's ordinary rules unknown; the reading as
// ufw's own words has the same action, addresses and ports as the other,
// which only an app profile of that name could make. Its error completes
// "line N, q,".
func ufwRuleLine(line string) (ufwRule, error) {
	var found []ufwRule
	head, comment, commented := strings.Cut(line, " # ")
	for _, to := range ufwSides(head, 0) {
		found = append(found, ufwReadings(line, head, comment, commented, to)...)
	}
	return ufwChoose(found)
}

// ufwReadings are the rules with to as their To that line, whose text
// before its comment is head, reads as: each From after the action that
// rebuilds into a rule ufw writes as line.
func ufwReadings(line, head, comment string, commented bool, to ufwSide) []ufwRule {
	at := max(to.end+1, ufwColumn+1)
	if at > len(head) || strings.TrimRight(head[to.end:at], " ") != "" {
		return nil
	}
	action, direction, ok := ufwActionAt(head, at)
	if !ok {
		return nil
	}
	var found []ufwRule
	for _, from := range ufwSides(head, at+ufwActionWidth) {
		raw, ok := ufwBuild(to, from, action, direction, head[from.end:])
		if !ok {
			continue
		}
		if commented {
			raw.comment = comment
		}
		if raw.line() == line {
			found = append(found, raw.rule())
		}
	}
	return found
}

// ufwChoose is the line's rule among found, its readings (ufwRuleLine).
func ufwChoose(found []ufwRule) (ufwRule, error) {
	if len(found) == 0 {
		return ufwRule{}, errors.New("is no rule as ufw status verbose writes one")
	}
	plain := slices.DeleteFunc(slices.Clone(found), func(r ufwRule) bool {
		return slices.Contains(ufwWords, r.ToApp) || slices.Contains(ufwWords, r.FromApp)
	})
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(plain) == 1:
		return plain[0], nil
	}
	return ufwRule{}, fmt.Errorf("is %d rules as ufw writes them, read apart, so the plugin reads it as none", len(found))
}

// ufwColumn is the width ufw pads a rule's To and From to, and
// ufwActionWidth its action and direction, as get_status writes a rule:
// "%-26s %-12s%-26s%s%s".
const (
	ufwColumn      = 26
	ufwActionWidth = 12
)

// ufwActions and ufwDirections are the words of a rule's action and
// direction, as get_status writes them, in upper case.
var (
	ufwActions    = []string{"ALLOW", "DENY", "REJECT", "LIMIT"}
	ufwDirections = []string{"IN", "OUT", "FWD"}
)

// ufwActionAt reads the action and direction at at in head, padded to
// ufwActionWidth, in lower case.
func ufwActionAt(head string, at int) (string, string, bool) {
	if at+ufwActionWidth > len(head) {
		return "", "", false
	}
	field := head[at : at+ufwActionWidth]
	for _, a := range ufwActions {
		for _, d := range ufwDirections {
			if field == fmt.Sprintf("%-*s", ufwActionWidth, a+" "+d) {
				return strings.ToLower(a), strings.ToLower(d), true
			}
		}
	}
	return "", "", false
}

// ufwSide is one way to read a rule's To or From from where it starts:
// Anywhere, or an address, or a port, or both; a protocol after a /; an
// app profile in parentheses, with the (v6) ufw writes inside them for an
// IPv6 rule; the (v6) ufw writes after a side of an IPv6 rule with no
// address; and the interface after on. end is the index after it.
type ufwSide struct {
	anywhere bool
	address  string
	port     string
	proto    string
	app      string
	appV6    bool
	v6       bool
	iface    string
	end      int
}

// ufwPort is a port as ufw writes it: ports and ranges of them, joined by
// commas. ufwProto is a protocol ufw takes: tcp, udp, ah, esp, gre, ipv6,
// igmp; ufwApp an app profile's name (valid_profile_name); ufwIface an
// interface's name (set_interface), no longer than 15 bytes.
var (
	ufwPort  = regexp.MustCompile(`^[0-9]+(?::[0-9]+)?(?:,[0-9]+(?::[0-9]+)?)*$`)
	ufwProto = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
	ufwApp   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 _.+-]*$`)
	ufwIface = regexp.MustCompile(`^[a-zA-Z0-9_.+,=%@-]{1,15}`)
)

// ufwSides are the ways to read a side of a rule from s at i, one for
// each reading of a parenthesis that may be an app or ufw's (v6), and the
// interface after on or none. The rebuilt line decides which, if any, is
// the rule's (ufwRuleLine).
func ufwSides(s string, i int) []ufwSide {
	var sides []ufwSide
	for _, base := range ufwBases(s, i) {
		for _, side := range ufwTails(s, base) {
			sides = append(sides, side)
			if rest, ok := strings.CutPrefix(s[side.end:], " on "); ok {
				if name := ufwIface.FindString(rest); name != "" {
					side.iface = name
					side.end += len(" on ") + len(name)
					sides = append(sides, side)
				}
			}
		}
	}
	return sides
}

// ufwBases reads the first words of a side at i: Anywhere, with a
// protocol; an address, with a protocol where no port follows it; a port
// with a protocol; or an address and a port with one.
func ufwBases(s string, i int) []ufwSide {
	word, _, _ := strings.Cut(s[i:], " ")
	first, ok := ufwWord(word)
	if !ok {
		return nil
	}
	first.end = i + len(word)
	if first.anywhere || first.port != "" || first.proto != "" {
		return []ufwSide{first}
	}
	bases := []ufwSide{first}
	if rest, ok := strings.CutPrefix(s[first.end:], " "); ok {
		next, _, _ := strings.Cut(rest, " ")
		if both, ok := ufwWord(next); ok && both.port != "" {
			both.address = first.address
			both.end = first.end + 1 + len(next)
			bases = append(bases, both)
		}
	}
	return bases
}

// ufwWord reads one word of a side: Anywhere, an address or a port, each
// with a protocol after a / or none. A word that ends in / and letters
// after an address or a prefix has its protocol there, as 10.0.0.0/8/tcp;
// a prefix's length is digits, so the two never meet.
func ufwWord(word string) (ufwSide, bool) {
	body, proto := word, ""
	if i := strings.LastIndex(word, "/"); i >= 0 && ufwProto.MatchString(word[i+1:]) {
		body, proto = word[:i], word[i+1:]
	}
	switch {
	case body == "Anywhere":
		return ufwSide{anywhere: true, proto: proto}, true
	case ufwPort.MatchString(body):
		return ufwSide{port: body, proto: proto}, true
	case ufwAddress(body):
		return ufwSide{address: body, proto: proto}, true
	}
	return ufwSide{}, false
}

// ufwAddress reports whether s is an address or a prefix, as ufw writes a
// rule's: 10.0.0.5, 10.0.0.0/8, 2001:db8::/32.
func ufwAddress(s string) bool {
	if _, err := netip.ParsePrefix(s); err == nil {
		return true
	}
	_, err := netip.ParseAddr(s)
	return err == nil && !strings.Contains(s, "%")
}

// ufwTails are base, and base with what may follow it before an
// interface: an app in parentheses after a port, as (Apache Full) or
// (OpenSSH (v6)), and ufw's (v6) after that or after base alone. An app
// named v6 reads as either.
func ufwTails(s string, base ufwSide) []ufwSide {
	tails := []ufwSide{base}
	if app, ok := ufwAppAfter(s, base); ok {
		tails = append(tails, app)
	}
	for _, t := range tails {
		if strings.HasPrefix(s[t.end:], " (v6)") {
			t.v6 = true
			t.end += len(" (v6)")
			tails = append(tails, t)
		}
	}
	return tails
}

// ufwAppAfter is base with the app in parentheses after it, as (Apache
// Full), or (OpenSSH (v6)) on an IPv6 rule. No app's name holds a
// parenthesis, so the name ends at the first: a ) closes it, and a ( must
// open the (v6)) after a blank, which is not the name's. ufw writes an app
// only after a port, and this reads one after any side: location writes
// the app with the port alone (withPort), so a side with no port that
// reads an app never gives its line back, and the round trip refuses it.
func ufwAppAfter(s string, base ufwSide) (ufwSide, bool) {
	rest, ok := strings.CutPrefix(s[base.end:], " (")
	if !ok {
		return ufwSide{}, false
	}
	k := strings.IndexAny(rest, "()")
	if k < 0 {
		return ufwSide{}, false
	}
	name, close := rest[:k], ")"
	if rest[k] == '(' {
		name, close = strings.TrimSuffix(name, " "), " (v6))"
	}
	if !ufwApp.MatchString(name) || !strings.HasPrefix(rest[len(name):], close) {
		return ufwSide{}, false
	}
	base.app, base.appV6 = name, close != ")"
	base.end += len(" (") + len(name) + len(close)
	return base, true
}

// ufwWords are the words ufw writes in parentheses of its own after a
// side, which an app of the same name shares.
var ufwWords = []string{"v6", "log", "log-all"}

// ufwRaw is a rule as ufw holds it (common.UFWRule): an address of
// 0.0.0.0/0 or ::/0 for any, a port and a protocol of any for none.
type ufwRaw struct {
	action, direction      string
	dst, dport, dapp       string
	src, sport, sapp       string
	protocol               string
	v6                     bool
	ifaceIn, ifaceOut, log string
	comment                string
}

// ufwAnyV4 and ufwAnyV6 are the addresses ufw gives a side the rule names
// no address for, in each family, which its listing shows as anywhere.
const (
	ufwAnyV4 = "0.0.0.0/0"
	ufwAnyV6 = "::/0"
)

// ufwBuild is the rule that to and from, the action and the direction,
// and tail, the From's padding and the log attribute after it, read as;
// false where they cannot be one: an address of the other family than the
// rule's, or two protocols.
func ufwBuild(to, from ufwSide, action, direction, tail string) (ufwRaw, bool) {
	log, ok := ufwLogOf(tail)
	if !ok {
		return ufwRaw{}, false
	}
	v6, ok := ufwFamily(to, from)
	if !ok {
		return ufwRaw{}, false
	}
	if to.proto != "" && from.proto != "" && to.proto != from.proto {
		return ufwRaw{}, false
	}
	any := ufwAnyV4
	if v6 {
		any = ufwAnyV6
	}
	r := ufwRaw{
		action: action, direction: direction,
		dst: cmpOr(to.address, any), dport: cmpOr(to.port, "any"), dapp: to.app,
		src: cmpOr(from.address, any), sport: cmpOr(from.port, "any"), sapp: from.app,
		protocol: cmpOr(to.proto, cmpOr(from.proto, "any")), v6: v6, log: log,
	}
	r.ifaceIn, r.ifaceOut = to.iface, from.iface
	if direction == "fwd" {
		r.ifaceIn, r.ifaceOut = from.iface, to.iface
	}
	return r, true
}

// ufwLogOf is the log attribute tail, what follows a From, ends in, or
// none, and false where blanks are not all that come before it.
func ufwLogOf(tail string) (string, bool) {
	log := ""
	for _, l := range []string{"log", "log-all"} {
		if strings.HasSuffix(tail, " ("+l+")") {
			log = l
		}
	}
	return log, strings.TrimLeft(strings.TrimSuffix(tail, ufwAttribute(log)), " ") == ""
}

// ufwFamily reports whether the rule of to and from is IPv6, as either
// side says, and false where an address of either is of the other
// family.
func ufwFamily(to, from ufwSide) (bool, bool) {
	v6 := to.isV6() || from.isV6()
	for _, a := range []string{to.address, from.address} {
		if a != "" && ufwIsV6(a) != v6 {
			return false, false
		}
	}
	return v6, true
}

// isV6 reports whether s says its rule is IPv6: a (v6), an app's (v6) or
// an IPv6 address.
func (s ufwSide) isV6() bool { return s.v6 || s.appV6 || ufwIsV6(s.address) }

// ufwIsV6 reports whether a, an address or a prefix, is IPv6.
func ufwIsV6(a string) bool { return strings.Contains(a, ":") }

// ufwAttribute is what get_status writes after the From for a rule that
// logs.
func ufwAttribute(log string) string {
	if log == "" {
		return ""
	}
	return " (" + log + ")"
}

// line is r as ufw status verbose writes it, get_status's own steps
// ported line for line.
func (r ufwRaw) line() string {
	comment := ""
	if r.comment != "" {
		comment = " # " + r.comment
	}
	return fmt.Sprintf("%-*s %-*s%-*s%s%s", ufwColumn, r.location(true), ufwActionWidth, strings.ToUpper(r.action+" "+r.direction), ufwColumn, r.location(false), ufwAttribute(r.log), comment)
}

// location is r's To, for dst, or its From, as get_status writes it in
// verbose mode: the address unless any, the port with the protocol and
// the app, Anywhere where neither is shown, the protocol after an address
// where ufw shows it there, (v6) on an IPv6 rule with no address, and the
// interface: for a route rule the one packets come in on under From, and
// for any other under To.
func (r ufwRaw) location(dst bool) string {
	tmp, port, app := r.src, r.sport, r.sapp
	if dst {
		tmp, port, app = r.dst, r.dport, r.dapp
	}
	anywhere := tmp == ufwAnyV4 || tmp == ufwAnyV6
	loc := ""
	if !anywhere {
		loc = tmp
	}
	switch {
	case port != "any":
		loc = r.withPort(loc, tmp, port, app)
	case anywhere:
		loc = r.anywhere(tmp)
	case r.protocol != "any" && r.dport == r.sport:
		loc += "/" + r.protocol
	}
	return loc + r.on(dst)
}

// withPort is loc, a side's address as location writes it, with the
// side's port, the protocol and the side's app after it, and the (v6) of
// an IPv6 rule with no address on either side; tmp is the side's address
// as r holds it.
func (r ufwRaw) withPort(loc, tmp, port, app string) string {
	loc = strings.TrimPrefix(loc+" "+port, " ")
	if r.protocol != "any" {
		loc += "/" + r.protocol
	}
	if app != "" {
		loc += " (" + app + ufwV6(r.v6 && tmp == ufwAnyV6) + ")"
	}
	if r.v6 && r.src == ufwAnyV6 && r.dst == ufwAnyV6 && !strings.Contains(loc, " (v6)") {
		loc += " (v6)"
	}
	return loc
}

// anywhere is a side with no address and no port as location writes it,
// tmp its address as r holds it: Anywhere, the protocol where both sides
// are the same, and (v6) on an IPv6 rule.
func (r ufwRaw) anywhere(tmp string) string {
	loc := "Anywhere"
	if r.protocol != "any" && r.dst == r.src && r.dport == r.sport {
		loc += "/" + r.protocol
	}
	return loc + ufwV6(tmp == ufwAnyV6)
}

// on is the interface location writes after the To, for dst, or the
// From: for a route rule the one packets come in on under From, and for
// any other under To.
func (r ufwRaw) on(dst bool) string {
	in, out := r.ifaceIn, r.ifaceOut
	if r.direction == "fwd" {
		in, out = out, in
	}
	name := out
	if dst {
		name = in
	}
	if name == "" {
		return ""
	}
	return " on " + name
}

// ufwV6 is the (v6) ufw writes, where on is true.
func ufwV6(on bool) string {
	if on {
		return " (v6)"
	}
	return ""
}

// rule is r's record.
func (r ufwRaw) rule() ufwRule {
	address := func(a string) string {
		if a == ufwAnyV4 || a == ufwAnyV6 {
			return "any"
		}
		return a
	}
	family := "ipv4"
	if r.v6 {
		family = "ipv6"
	}
	return ufwRule{
		Action: r.action, Direction: r.direction,
		ToAddress: address(r.dst), ToPort: r.dport, ToApp: r.dapp,
		FromAddress: address(r.src), FromPort: r.sport, FromApp: r.sapp,
		Protocol: r.protocol, Family: family,
		InterfaceIn: r.ifaceIn, InterfaceOut: r.ifaceOut, Log: r.log, Comment: r.comment,
	}
}
