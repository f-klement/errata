package baremetal

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// f2bOnFiles is fail2ban 1.1.0's status of a jail on two files with three
// bans, as captured in the lab.
const f2bOnFiles = "Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t0\n|  |- Total failed:\t0\n|  `- File list:\t/var/log/a.log /var/log/b.log\n`- Actions\n   |- Currently banned:\t3\n   |- Total banned:\t3\n   `- Banned IP list:\t192.0.2.1 198.51.100.7 2001:db8::1\n"

// f2bLogpathAB and f2bBanip3 are what get sshd logpath and get sshd banip
// --with-time write beside f2bOnFiles, in the forms captured in
// fail2ban-files-logpath.txt and fail2ban-files-banip.txt.
const (
	f2bLogpathAB = "Current monitored log file(s):\n|- /var/log/a.log\n`- /var/log/b.log\n"
	f2bBanip3    = "192.0.2.1 \t2026-12-17 10:00:00 + 600 = 2026-12-17 10:10:00\n198.51.100.7 \t2026-12-17 10:00:01 + 600 = 2026-12-17 10:10:01\n2001:db8::1 \t2026-12-17 10:00:02 + 600 = 2026-12-17 10:10:02\n"
)

// f2bOneRegex, f2bNoRegex and f2bNftables are what get sshd failregex,
// get sshd ignoreregex and get sshd actions write, in the forms captured
// in fail2ban-sshd-failregex.txt, fail2ban-ignoreregex-none.txt and
// fail2ban-sshd-actions.txt, for a filter of one failregex and none to
// ignore, and the one action nftables; and f2bRules their JSON.
const (
	f2bOneRegex = "The following regular expression are defined:\n`- [0]: ^Failed password for .* from x$\n"
	f2bNoRegex  = "No regular expression is defined\n"
	f2bNftables = "The jail sshd has the following actions:\nnftables\n"
	f2bRules    = `"failregex":["^Failed password for .* from x$"],"ignoreregex":[]`
)

// sshdJail is a run whose spec names the jail sshd.
var sshdJail = run{spec: Spec{jail: "sshd"}}

// moreFrom is a toolMore that answers the commands of more by their
// index from answers, and fails the test for any other; get failregex,
// get ignoreregex and get actions, which a read of a running jail always
// runs, answer f2bOneRegex, f2bNoRegex and f2bNftables unless answers
// holds theirs.
func moreFrom(t *testing.T, answers map[int]string) toolMore {
	t.Helper()
	return func(i int) ([]byte, error) {
		a, ok := answers[i]
		if !ok {
			a, ok = map[int]string{f2bFailregex: f2bOneRegex, f2bIgnoreregex: f2bNoRegex, f2bActionsAt: f2bNftables}[i]
		}
		if !ok {
			t.Errorf("more's command %d was asked for", i)
			return nil, &toolStop{gap: "not asked"}
		}
		return []byte(a), nil
	}
}

// A jail's status as fail2ban 1.1.0 wrote it, read into its document: on
// files, its files, and the bans it holds, each list that holds a space
// read from the command that writes one a line, and a list with no space
// from status alone; on the journal, one term, which may hold a space
// that no field and = follows. Planted breaks: File list read as one
// path; the banned list left as one word; f2bFiles never asking get
// logpath; f2bBans never asking get banip.
func TestFail2banStatusIsReadIntoItsDocument(t *testing.T) {
	one := strings.NewReplacer("/var/log/a.log /var/log/b.log", "/var/log/a.log", "Currently banned:\t3", "Currently banned:\t1", "192.0.2.1 198.51.100.7 2001:db8::1", "192.0.2.1").Replace(f2bOnFiles)
	journal := strings.Replace(one, "File list:\t/var/log/a.log", "Journal matches:\tMESSAGE=a b + c", 1)
	for _, c := range []struct {
		out     string
		answers map[int]string
		want    string
	}{
		{f2bOnFiles, map[int]string{0: f2bLogpathAB, 1: f2bBanip3}, `{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"0","file_list":["/var/log/a.log","/var/log/b.log"],` + f2bRules + `},"actions":{"currently_banned":"3","total_banned":"3","banned_ip_list":["192.0.2.1","198.51.100.7","2001:db8::1"],"names":["nftables"]}}`},
		{one, nil, `{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"0","file_list":["/var/log/a.log"],` + f2bRules + `},"actions":{"currently_banned":"1","total_banned":"3","banned_ip_list":["192.0.2.1"],"names":["nftables"]}}`},
		{strings.NewReplacer("/var/log/a.log /var/log/b.log", "", "Currently banned:\t3", "Currently banned:\t0", "192.0.2.1 198.51.100.7 2001:db8::1", "").Replace(f2bOnFiles), nil, `{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"0","file_list":[],` + f2bRules + `},"actions":{"currently_banned":"0","total_banned":"3","banned_ip_list":[],"names":["nftables"]}}`},
		{strings.Replace(f2bOnFiles, "/var/log/a.log /var/log/b.log", "/srv/a /var/log/auth.log", 1), map[int]string{0: "Current monitored log file(s):\n`- /srv/a /var/log/auth.log\n", 1: f2bBanip3}, `"file_list":["/srv/a /var/log/auth.log"]`},
		{strings.NewReplacer("Currently banned:\t3", "Currently banned:\t2", "192.0.2.1 198.51.100.7 2001:db8::1", "a b 192.0.2.1").Replace(f2bOnFiles), map[int]string{0: f2bLogpathAB, 1: "a b \t2026-12-17 10:00:00 + 600 = 2026-12-17 10:10:00\n192.0.2.1 \t2026-12-17 10:00:01 + 600 = 2026-12-17 10:10:01\n"}, `"banned_ip_list":["a b","192.0.2.1"]`},
		{journal, nil, `"journal_matches":[["MESSAGE=a b + c"]]`},
	} {
		data, err := sshdJail.fail2banReply([]byte(c.out), moreFrom(t, c.answers))
		if err != nil || !strings.Contains(string(data), c.want) {
			t.Errorf("fail2ban writing %q: %s, %v; want %s", c.out, data, err, c.want)
		}
	}
}

// Journal matches whose split nothing tells are left out of the jail's
// document and named under filter.unknown, never read one way, while
// running, the counts and the bans beside them still read: get
// journalmatch joins them as status does (beautifier.py, 1.1.0), and a
// term's value may hold a space, + among them (a quoted term of the
// filter's journalmatch, measured). So Debian 13's own
// "_SYSTEMD_UNIT=ssh.service + _COMM=sshd", captured in fail2ban-sshd.txt,
// which may be one term, reads with no journal_matches, as do
// "MESSAGE=x _COMM=sshd", which is one term in the lab, and the capture of
// a filter whose journalmatch is "MESSAGE=x _COMM=sshd" +
// _SYSTEMD_UNIT=sshd.service _COMM=sshd + "MESSAGE=a + _COMM=b", three
// groups that status and get journalmatch both write as one line that
// splits more ways than one. Planted breaks: f2bMatches splitting at a
// space followed by a field; an unsure list failing the whole document.
func TestJournalMatchesNothingSplitsForSureAreUnknown(t *testing.T) {
	debian := toolFixture(t, "fail2ban-sshd.txt")
	for _, matches := range []string{"_SYSTEMD_UNIT=ssh.service + _COMM=sshd", "MESSAGE=x _COMM=sshd", "MESSAGE=x _COMM=sshd + _SYSTEMD_UNIT=sshd.service _COMM=sshd + MESSAGE=a + _COMM=b", "MESSAGE=a  _COMM=b"} {
		out := strings.Replace(debian, "_SYSTEMD_UNIT=ssh.service + _COMM=sshd", matches, 1)
		data, err := sshdJail.fail2banReply([]byte(out), moreFrom(t, nil))
		if want := `{"jail":"sshd","running":"true","filter":{"currently_failed":"0","total_failed":"0",` + f2bRules + `,"unknown":["journal_matches"]},"actions":{"currently_banned":"1","total_banned":"1","banned_ip_list":["203.0.113.9"],"names":["nftables"]}}`; err != nil || string(data) != want {
			t.Errorf("the journal matches %q: %s, %v; want %s", matches, data, err, want)
		}
	}
}

// An answer fail2ban would not write for the jail asked for is an error,
// never a document a rule could pass on: nothing, another jail's status,
// a line missing or one too many, a heading with a value, a count that is
// no whole number, a list that is neither files nor matches, journal
// matches that open on no field of the journal, a relative
// file, a get logpath whose paths are not the File list or that is out of
// shape, a get banip whose bans do not number Currently banned or whose
// line is no ban and its times, and text that is not UTF-8; and, as
// captured, a path holding a line break, /var/log/n, a break and |-
// /var/log/m, which writes a line of its own in status and in get
// logpath, and a ban's id x, a break and y, which writes one in status.
// A command of
// more that stops the read stops it with its own error. Planted breaks:
// the jail's name in the first line not checked; f2bFiles taking a
// relative path; the count pattern taking any word; a heading's value not
// checked; the logpath paths not held to the File list; the bans not held
// to the count.
func TestAFail2banAnswerOutOfShapeIsAnError(t *testing.T) {
	both := map[int]string{0: f2bLogpathAB, 1: f2bBanip3}
	for _, c := range []struct {
		out     string
		answers map[int]string
		want    string
	}{
		{"", nil, "nothing, where it writes the jail's status"},
		{strings.Replace(f2bOnFiles, "jail: sshd", "jail: sshd-ddos", 1), nil, `"Status for the jail: sshd-ddos", where it writes "Status for the jail: sshd"`},
		{strings.Replace(f2bOnFiles, "   `- Banned IP list:\t192.0.2.1 198.51.100.7 2001:db8::1\n", "", 1), nil, "7 lines after the first, where it writes 8"},
		{f2bOnFiles + "x\n", nil, "9 lines after the first, where it writes 8"},
		{strings.Replace(f2bOnFiles, "|- Filter", "|- Filter x", 1), nil, `"|- Filter x", where it writes "|- Filter..."`},
		{strings.Replace(f2bOnFiles, "Currently failed:\t0", "Currently failed: 0", 1), nil, `where it writes "|  |- Currently failed:\t..."`},
		{strings.Replace(f2bOnFiles, "Total banned:\t3", "Total banned:\t-1", 1), nil, `the count "-1", which is no whole number`},
		{strings.Replace(f2bOnFiles, "Total failed:\t0", "Total failed:\t", 1), nil, `the count "", which is no whole number`},
		{strings.Replace(f2bOnFiles, "File list:", "Socket list:", 1), nil, "where it writes File list or Journal matches"},
		{strings.Replace(f2bOnFiles, "File list:\t/var/log/a.log /var/log/b.log", "Journal matches:\tx=y", 1), nil, `the Journal matches "x=y", which do not start with a field of the journal and =`},
		{strings.Replace(f2bOnFiles, "/var/log/a.log /var/log/b.log", "a.log", 1), map[int]string{1: f2bBanip3}, `whose file "a.log" is no absolute path`},
		{f2bOnFiles, map[int]string{0: "Current monitored log file(s):\n|- /var/log/a.log\n`- /var/log/c.log\n"}, "which joined by a space are not the File list"},
		{f2bOnFiles, map[int]string{0: "Current monitored log file(s):\n|- /var/log/a.log\n|- /var/log/b.log\n"}, "where it writes \"`- \" and a path"},
		{f2bOnFiles, map[int]string{0: "No file is currently monitored\n"}, "where it writes Current monitored log file(s)"},
		{f2bOnFiles, map[int]string{0: ""}, "where it writes Current monitored log file(s)"},
		{f2bOnFiles, map[int]string{0: f2bLogpathAB, 1: strings.SplitAfter(f2bBanip3, "\n")[0]}, "1 bans, where status counted 3"},
		{f2bOnFiles, map[int]string{0: f2bLogpathAB, 1: strings.Replace(f2bBanip3, " \t", "\t", 1)}, "where it writes a ban and its times"},
		{f2bOnFiles, map[int]string{0: f2bLogpathAB, 1: strings.Replace(f2bBanip3, "192.0.2.1", "\xff", 1)}, "text that is not UTF-8"},
		{strings.Replace(f2bOnFiles, "a.log", "\xff.log", 1), both, "text that is not UTF-8"},
		{strings.Replace(toolFixture(t, "fail2ban-files.txt"), "/var/log/b.log", "/var/log/b.log /var/log/n\n|- /var/log/m", 1), nil, "9 lines after the first, where it writes 8"},
		{toolFixture(t, "fail2ban-files.txt"), map[int]string{0: strings.Replace(toolFixture(t, "fail2ban-files-logpath.txt"), "`- /var/log/b.log", "|- /var/log/b.log\n`- /var/log/n\n|- /var/log/m", 1)}, `"` + "`- /var/log/n" + `", where it writes "|- " and a path`},
		{strings.Replace(toolFixture(t, "fail2ban-files.txt"), "a b\n", "a b x\ny\n", 1), nil, "9 lines after the first, where it writes 8"},
	} {
		_, err := sshdJail.fail2banReply([]byte(c.out), moreFrom(t, c.answers))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("fail2ban writing %q: %v, want an error naming %q", c.out, err, c.want)
		}
	}
	stop := func(int) ([]byte, error) { return nil, &toolStop{gap: "denied"} }
	if _, err := sshdJail.fail2banReply([]byte(f2bOnFiles), stop); err == nil || err.Error() != "denied" {
		t.Errorf("get logpath stopping the read: %v, want its stop", err)
	}
}

// A running jail's regular expressions and the names of its actions, as
// fail2ban 1.1.0 wrote them in the lab, read into its document: the
// stock sshd filter's 22 failregex, with <HOST> replaced, and none to
// ignore; two to ignore; the one action of a jail, and none. Names that
// get actions joins with ", ", two actions or one whose name holds it,
// which the lab server took alike (fail2ban-multi-actions-comma.txt), are
// left out and named under actions.unknown, while every other field reads;
// a name with a comma and no blank after it is one name. Planted breaks:
// f2bRegexes dropping the last line; get ignoreregex read from get
// failregex's answer; f2bActionNames splitting at ", "; an unsure list
// failing the whole document.
func TestAJailsRegexesAndActionNamesAreRead(t *testing.T) {
	sshd := func(s string) string {
		return strings.NewReplacer("jail multi ", "jail sshd ", "jail none", "jail sshd").Replace(s)
	}
	read := func(answers map[int]string) f2bDoc {
		t.Helper()
		data, err := sshdJail.fail2banReply([]byte(toolFixture(t, "fail2ban-sshd.txt")), moreFrom(t, answers))
		var doc f2bDoc
		if err == nil {
			err = json.Unmarshal(data, &doc)
		}
		if err != nil || doc.Filter == nil || doc.Actions == nil || len(doc.Actions.BannedIPList) != 1 {
			t.Fatalf("answers %v: %s, %v", answers, data, err)
		}
		return doc
	}
	doc := read(map[int]string{f2bFailregex: toolFixture(t, "fail2ban-sshd-failregex.txt"), f2bIgnoreregex: toolFixture(t, "fail2ban-ignoreregex-none.txt"), f2bActionsAt: toolFixture(t, "fail2ban-sshd-actions.txt")})
	if f := deref(doc.Filter.FailRegex); len(f) != 22 || !strings.HasPrefix(f[0], "^[aA]uthentication (?:failure|error|failed) for (?P<user>.*?) ") || !strings.HasPrefix(f[21], "^(?P<nofail>Connection from) (?:") || doc.Filter.IgnoreRegex == nil || len(*doc.Filter.IgnoreRegex) != 0 {
		t.Errorf("the stock sshd filter: failregex %q, ignoreregex %v", f, doc.Filter.IgnoreRegex)
	}
	if n := doc.Actions.Names; n == nil || !slices.Equal(*n, []string{"dummy"}) || doc.Actions.Unknown != nil {
		t.Errorf("the action dummy: %+v", doc.Actions)
	}
	doc = read(map[int]string{f2bIgnoreregex: toolFixture(t, "fail2ban-multi-ignoreregex.txt"), f2bActionsAt: sshd(toolFixture(t, "fail2ban-none-actions.txt"))})
	if i := deref(doc.Filter.IgnoreRegex); len(i) != 2 || !strings.HasPrefix(i[0], "^ignored user .* from (?:") || i[1] != "^another" || !slices.Equal(deref(doc.Filter.FailRegex), []string{"^Failed password for .* from x$"}) {
		t.Errorf("two to ignore: %q, failregex %v", i, doc.Filter.FailRegex)
	}
	if n := doc.Actions.Names; n == nil || len(*n) != 0 || doc.Actions.Unknown != nil {
		t.Errorf("no actions: %+v", doc.Actions)
	}
	for _, actions := range []string{toolFixture(t, "fail2ban-multi-actions.txt"), toolFixture(t, "fail2ban-multi-actions-comma.txt"), "The jail sshd has the following actions:\na\nb\n"} {
		doc = read(map[int]string{f2bActionsAt: sshd(actions)})
		if doc.Actions.Names != nil || !slices.Equal(doc.Actions.Unknown, []string{"names"}) || doc.Actions.CurrentlyBanned != "1" {
			t.Errorf("the actions %q: %+v, want the names unknown", actions, doc.Actions)
		}
	}
	doc = read(map[int]string{f2bActionsAt: "The jail sshd has the following actions:\na,b\n"})
	if n := doc.Actions.Names; n == nil || !slices.Equal(*n, []string{"a,b"}) {
		t.Errorf("the action a,b: %+v", doc.Actions)
	}
}

// deref is the list at p, or none where p is nil.
func deref(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

// An answer of get failregex, get ignoreregex or get actions that fail2ban
// would not write for the jail is an error, never a list a rule could
// pass on: nothing, another heading, no line break at the end, text that
// is not UTF-8, and another jail's actions. A command that stops the read
// stops it with its own error. Planted break: the jail's name in get
// actions' heading not checked.
func TestARegexOrActionsAnswerOutOfShapeIsAnError(t *testing.T) {
	head := "The following regular expression are defined:\n"
	for _, c := range []struct {
		answers map[int]string
		want    string
	}{
		{map[int]string{f2bFailregex: ""}, "get failregex wrote " + `"", where it writes The following regular expression are defined:`},
		{map[int]string{f2bFailregex: "No regular expressions\n"}, "where it writes The following regular expression are defined:"},
		{map[int]string{f2bFailregex: head}, "where it writes The following regular expression are defined:"},
		{map[int]string{f2bFailregex: "No regular expression is defined\n`- [0]: x\n"}, "where it writes The following regular expression are defined:"},
		{map[int]string{f2bFailregex: strings.TrimSuffix(f2bOneRegex, "\n")}, "line 2 of get failregex has no line break at its end"},
		{map[int]string{f2bFailregex: head + "`- [0]: \xff\n"}, "get failregex wrote text that is not UTF-8"},
		{map[int]string{f2bIgnoreregex: "x\n"}, "get ignoreregex wrote \"x\\n\", where it writes"},
		{map[int]string{f2bActionsAt: ""}, `get actions wrote "", which has no line break at its end`},
		{map[int]string{f2bActionsAt: "nftables\n"}, `get actions wrote "nftables\n", where it writes "The jail sshd has the following actions:"`},
		{map[int]string{f2bActionsAt: toolFixture(t, "fail2ban-multi-actions.txt")}, `where it writes "The jail sshd has the following actions:"`},
		{map[int]string{f2bActionsAt: toolFixture(t, "fail2ban-none-actions.txt")}, `or "No actions for jail sshd"`},
		{map[int]string{f2bActionsAt: "The jail sshd has the following actions:\n\xff\n"}, "get actions wrote text that is not UTF-8"},
	} {
		_, err := sshdJail.fail2banReply([]byte(toolFixture(t, "fail2ban-sshd.txt")), moreFrom(t, c.answers))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("answers %v: %v, want an error naming %q", c.answers, err, c.want)
		}
	}
	for _, at := range []int{f2bFailregex, f2bIgnoreregex, f2bActionsAt} {
		stop := func(i int) ([]byte, error) {
			if i == at {
				return nil, &toolStop{gap: "denied"}
			}
			return moreFrom(t, nil)(i)
		}
		if _, err := sshdJail.fail2banReply([]byte(toolFixture(t, "fail2ban-sshd.txt")), stop); err == nil || err.Error() != "denied" {
			t.Errorf("command %d stopping the read: %v, want its stop", at, err)
		}
	}
}

// A jail the server does not hold, one that is not there or that the
// config leaves disabled, is a value: fail2ban-client exits 255 and says
// so on stdout (captured), and the reply is the jail's document with
// running false, as the ssh user who is root and through sudo alike. A
// server that is not running is unknown with fail2ban-client's message,
// and so is a 255 whose stdout names another jail, or says it on stderr
// alone. Planted breaks: f2bAbsent taking any status; f2bAbsent taking
// any jail's name; toolFailed not asking absent.
func TestAJailTheServerDoesNotHoldIsNotRunning(t *testing.T) {
	for uid, sudo := range map[string]string{"0": "", "1000": `,"sudo":true`} {
		h := newToolHost(t, uid)
		h.program(h.sys, "sudo", grants)
		h.program(h.sys, "fail2ban-client", "/bin/cat "+quote(filepath.Join(fixtureDir(t), "fail2ban-nope.stdout"))+"; /bin/cat "+quote(filepath.Join(fixtureDir(t), "fail2ban-nope.stderr"))+" >&2; exit 255")
		r := readReply(t, `{"host":"admin@nas1","fail2ban":{"jail":"nope"}`+sudo+`}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != "fail2ban/nope.json" || string(r.Files[0].Data) != `{"jail":"nope","running":"false"}` {
			t.Errorf("uid %s%s: replied %+v, want the jail not running", uid, sudo, r)
		}
	}
	for name, host := range map[string]string{
		"a server that is not running": "/bin/cat " + quote(filepath.Join(fixtureDir(t), "fail2ban-down.stderr")) + " >&2; exit 255",
		"another jail's name":          "echo \"Sorry but the jail 'sshd' does not exist\"; exit 255",
		"the words on stderr":          "echo \"Sorry but the jail 'nope' does not exist\" >&2; exit 255",
		"another status":               "echo \"Sorry but the jail 'nope' does not exist\"; exit 1",
	} {
		h := newToolHost(t, "0")
		h.program(h.sys, "fail2ban-client", host)
		r := readReply(t, `{"host":"root@nas1","fail2ban":{"jail":"nope"}}`, 1<<20)
		if r.Error == nil || r.Gap != nil || !strings.HasPrefix(*r.Error, "fail2ban-client status nope on root@nas1 failed with status ") {
			t.Errorf("%s: replied %+v, want unknown", name, r)
		}
	}
}

// A command of more that fails makes the rule unknown with its message,
// whatever it says: fail2ban-client get exits 255 saying the jail does
// not exist as status does (captured), which for get logpath, run after
// status found the jail, is the jail gone between the two, never a jail
// that is not running. Planted break: run.tool leaving absent on a command
// of more.
func TestACommandOfMoreThatFailsIsUnknown(t *testing.T) {
	h := newToolHost(t, "0")
	h.program(h.sys, "fail2ban-client", `if [ "$1" = status ]; then printf %s `+quote(f2bOnFiles)+`; exit 0; fi; echo "Sorry but the jail 'sshd' does not exist"; exit 255`)
	r := readReply(t, `{"host":"root@nas1","fail2ban":{"jail":"sshd"}}`, 1<<20)
	if want := "fail2ban-client get sshd logpath on root@nas1 failed with status 255"; r.Error == nil || r.Gap != nil || !strings.HasPrefix(*r.Error, want) {
		t.Errorf("get logpath failing: replied %+v, want an error naming %q", r, want)
	}
}

// An object of fail2ban or ufw the plugin would not hand to ssh is refused
// with its reason, before ssh starts: a jail's name that is empty, that
// fail2ban-client would read as an option or as --all, every jail, or
// that holds a blank, a ;, a /, a quote or a $, or starts with a ., a name
// past the plugin's bound, a jail object that is not exactly jail, written
// so, and a ufw value other than status. A name fail2ban took in the lab,
// a.b-c_d@e+f, is read. Planted breaks: jailName taking a leading -;
// parseJail's strict decode dropped; the ufw value not checked.
func TestAFirewallObjectThePluginWouldNotSendIsRefused(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		`{"host":"nas1","fail2ban":{"jail":""}}`:                                 `fail2ban jail "" is no jail name the plugin hands fail2ban-client`,
		`{"host":"nas1","fail2ban":{}}`:                                          "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"-x"}}`:                               "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"--all"}}`:                            "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"a b"}}`:                              "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"a;b"}}`:                              "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"a/b"}}`:                              "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"a'b"}}`:                              "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"$(id)"}}`:                            "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":".x"}}`:                               "is no jail name",
		`{"host":"nas1","fail2ban":{"jail":"` + strings.Repeat("a", 256) + `"}}`: "at most 255",
		`{"host":"nas1","fail2ban":{"jail":"x","filter":"sshd"}}`:                `unknown field "filter"`,
		`{"host":"nas1","fail2ban":{"Jail":"x"}}`:                                `the member "Jail" must be written "jail"`,
		`{"host":"nas1","fail2ban":"sshd"}`:                                      "fail2ban names a jail as {jail: sshd}",
		`{"host":"nas1","fail2ban":{"jail":"sshd"},"ufw":"status"}`:              "exactly one of file",
		`{"host":"nas1","ufw":"verbose"}`:                                        `ufw "verbose" is not status, the one value ufw takes`,
		`{"host":"nas1","ufw":"status","audit":"rules"}`:                         "exactly one of file",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	if _, err := ParseSpec([]byte(`{"host":"nas1","fail2ban":null}`)); err == nil || !strings.Contains(err.Error(), "null") {
		t.Errorf("fail2ban of null: %v, want it refused", err)
	}
	if s, err := ParseSpec([]byte(`{"host":"nas1","fail2ban":{"jail":"a.b-c_d@e+f"}}`)); err != nil || s.tool().line() != "fail2ban-client status a.b-c_d@e+f" || s.path != "/fail2ban/a.b-c_d@e+f.json" {
		t.Errorf("the jail a.b-c_d@e+f: %+v, %v", s, err)
	}
}

// A spec request takes fail2ban and ufw with sudo and declares each
// command it may run as a root read errata.lock records: status and the
// five get commands of fail2ban, status verbose and status numbered of
// ufw. Each replies a JSON document whatever the host holds, a jail that
// is not there and a firewall that is off among them, so json reads them,
// any other reader is refused naming json, and exists is refused, since
// it would read true whatever the document says. Planted breaks: fail2ban
// left out of document; the exists refusal dropped for ufw; the refusal
// offering exists to a document exists cannot read; root naming the first
// command alone.
func TestASpecRequestTakesFail2banAndUfwWithJsonAlone(t *testing.T) {
	var reply wire.SpecReply
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"json","object":{"host":"admin@nas1","fail2ban":{"jail":"sshd"},"sudo":true}},` +
		`{"reader":"json","object":{"host":"admin@nas1","ufw":"status","sudo":true}},` +
		`{"reader":"regex","object":{"host":"nas1","fail2ban":{"jail":"sshd"}}},` +
		`{"reader":"text","object":{"host":"nas1","ufw":"status"}},` +
		`{"reader":"exists","object":{"host":"nas1","fail2ban":{"jail":"sshd"}}},` +
		`{"reader":"exists","object":{"host":"nas1","ufw":"status","sudo":true}},` +
		`{"reader":"exists","object":{"host":"nas1","fail2ban":{"jail":"sshd","action":"dummy","properties":["actionban"]}}}]}`
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"=fail2ban-client status sshd|fail2ban-client get sshd logpath|fail2ban-client get sshd banip --with-time|fail2ban-client get sshd failregex|fail2ban-client get sshd ignoreregex|fail2ban-client get sshd actions",
		"=ufw status verbose|ufw status numbered",
		"fail2ban jail sshd replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: running}",
		"ufw status replies a JSON document, which text would not read as its fields; read it with json, such as json: {path: 'rules[*]', as: record, fields: {action: action, port: to_port, from: from_address}}",
		"fail2ban always replies what fail2ban-client status sshd writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: running}, which is false for a jail the server does not run",
		"ufw always replies what ufw status verbose writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: status}, which is inactive for a firewall that is off",
		"fail2ban always replies what fail2ban-client get sshd actionproperties dummy writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: present}, which is false for an action the jail does not have",
	}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		root, isRoot := strings.CutPrefix(w, "=")
		switch {
		case isRoot && (r.Error != nil || !slices.Equal(r.Root, strings.Split(root, "|"))):
			t.Errorf("entry %d: %+v, want root [%s]", i, r, root)
		case !isRoot && (r.Error == nil || *r.Error != w):
			t.Errorf("entry %d: %+v, want the error %q", i, r, w)
		}
	}
}

// Read in protocol 7, Journal matches nothing splits for sure are written
// whole, as one term of one group, still named under filter.unknown, and
// marked at /filter/journal_matches, so a rule over them is unknown
// rather than empty; matches the plugin splits for sure, and a jail on
// files, are marked nowhere, and so is a field unknown names that the
// document leaves out. Planted breaks: unsure writing the matches where
// the jail watches files; the mark pointing at the document's top level;
// unknownPaths marking a field the document does not write.
func TestJournalMatchesNothingSplitsForSureAreMarkedInProtocol7(t *testing.T) {
	debian := toolFixture(t, "fail2ban-sshd.txt")
	marking := run{spec: Spec{jail: "sshd", Fail2ban: []byte(`{"jail":"sshd"}`), marks: true}}
	data, err := marking.fail2banReply([]byte(debian), moreFrom(t, nil))
	want := `"filter":{"currently_failed":"0","total_failed":"0","journal_matches":[["_SYSTEMD_UNIT=ssh.service + _COMM=sshd"]],` + f2bRules + `,"unknown":["journal_matches"]}`
	if err != nil || !strings.Contains(string(data), want) {
		t.Fatalf("the unsure matches in protocol 7: %s, %v; want %s", data, err, want)
	}
	files := []wire.File{{Path: "fail2ban/sshd.json", Data: data}}
	if got := notLiteral(marking.spec, files); len(got) != 1 || got[0].File != "fail2ban/sshd.json" || !slices.Equal(got[0].Paths, []string{"/filter/journal_matches"}) {
		t.Errorf("not_literal %+v, want /filter/journal_matches of fail2ban/sshd.json", got)
	}
	sure := strings.Replace(debian, "_SYSTEMD_UNIT=ssh.service + _COMM=sshd", "_SYSTEMD_UNIT=ssh.service", 1)
	for out, matches := range map[string]string{sure: `"journal_matches":[["_SYSTEMD_UNIT=ssh.service"]]`, f2bOnFiles: `"file_list":["/var/log/a.log","/var/log/b.log"],` + f2bRules + `}`} {
		data, err := marking.fail2banReply([]byte(out), moreFrom(t, map[int]string{0: f2bLogpathAB, 1: f2bBanip3}))
		if err != nil || !strings.Contains(string(data), matches) || strings.Count(string(data), "journal_matches") != strings.Count(matches, "journal_matches") || strings.Contains(string(data), "unknown") || notLiteral(marking.spec, []wire.File{{Path: "a", Data: data}}) != nil {
			t.Errorf("status %q in protocol 7: %s, %v; want %s, no unknown and no mark", out, data, err, matches)
		}
	}
	unwritten := []wire.File{{Path: "a", Data: []byte(`{"filter":{"unknown":["journal_matches"]}}`)}}
	if got := notLiteral(marking.spec, unwritten); got != nil {
		t.Errorf("not_literal of a document that names the matches unknown and leaves them out: %+v, want none", got)
	}
}

// A list under get failregex's or get ignoreregex's heading whose
// numbering breaks is one fail2ban writes for a regular expression that
// holds a line break, which no list read one a line can hold: a number
// out of turn, a branch out of place, an extra line, the lab's capture of
// ^another and x, a break and `- [2]: forged, a forged next line before
// the last one's, which repeats a number, and a break at the end. Each
// is named under filter.unknown while every other field reads; in
// protocol 4 the list is left out, and in 7 written as one expression,
// the lines after the heading, and marked not literal. Planted breaks:
// the number not checked; the last line's branch not checked; a broken
// list failing the whole document; unsure leaving the list out.
func TestARegexListWhoseNumberingBreaksIsUnknown(t *testing.T) {
	head := "The following regular expression are defined:\n"
	marking := run{spec: Spec{jail: "sshd", Fail2ban: []byte(`{"jail":"sshd"}`), marks: true}}
	for _, broken := range []string{
		head + "`- [1]: x\n",
		head + "`- [0]: a\n`- [1]: b\n",
		head + "|- [0]: a\n|- [1]: b\n",
		head + "|- [0]: a\n|- [1]: b\n`- [1]: c\n",
		head + "`- [0]: a\n\n",
		toolFixture(t, "fail2ban-multi-ignoreregex-forged.txt"),
	} {
		whole, err := json.Marshal([]string{strings.TrimSuffix(strings.TrimPrefix(broken, head), "\n")})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			at   int
			name string
		}{{f2bFailregex, "failregex"}, {f2bIgnoreregex, "ignoreregex"}} {
			answers := map[int]string{c.at: broken}
			data, err := sshdJail.fail2banReply([]byte(toolFixture(t, "fail2ban-sshd.txt")), moreFrom(t, answers))
			if err != nil || strings.Contains(string(data), `"`+c.name+`":`) || !strings.Contains(string(data), `"unknown":["journal_matches","`+c.name+`"]},"actions":{"currently_banned":"1","total_banned":"1","banned_ip_list":["203.0.113.9"],"names":["nftables"]}`) {
				t.Errorf("get %s writing %q in protocol 4: %s, %v; want it left out and named unknown", c.name, broken, data, err)
			}
			data, err = marking.fail2banReply([]byte(toolFixture(t, "fail2ban-sshd.txt")), moreFrom(t, answers))
			if err != nil || !strings.Contains(string(data), `"`+c.name+`":`+string(whole)+`,`) {
				t.Errorf("get %s writing %q in protocol 7: %s, %v; want it as %s", c.name, broken, data, err, whole)
				continue
			}
			got := notLiteral(marking.spec, []wire.File{{Path: "a", Data: data}})
			if len(got) != 1 || !slices.Equal(got[0].Paths, []string{"/filter/journal_matches", "/filter/" + c.name}) {
				t.Errorf("get %s writing %q in protocol 7: marks %+v, want the matches and %s", c.name, broken, got, c.name)
			}
		}
	}
}

// Read in protocol 7, names get actions joins so that nothing splits them
// for sure, as the lab's two actions dummy and second, are written as the
// one name get actions wrote, still named under actions.unknown, and
// marked at /actions/names, so a rule over them is unknown rather than
// empty; in protocol 4 they are left out as before, and a name read for
// sure is marked nowhere. Planted breaks: unknownAt leaving out
// /actions; f2bActions.unsure left uncalled.
func TestActionNamesNothingSplitsForSureAreMarkedInProtocol7(t *testing.T) {
	marking := run{spec: Spec{jail: "sshd", Fail2ban: []byte(`{"jail":"sshd"}`), marks: true}}
	files := toolFixture(t, "fail2ban-files.txt")
	answers := map[int]string{0: toolFixture(t, "fail2ban-files-logpath.txt"), 1: toolFixture(t, "fail2ban-files-banip.txt"), f2bActionsAt: strings.Replace(toolFixture(t, "fail2ban-multi-actions.txt"), "jail multi ", "jail sshd ", 1)}
	data, err := marking.fail2banReply([]byte(files), moreFrom(t, answers))
	if want := `"names":["dummy, second"],"unknown":["names"]}`; err != nil || !strings.HasSuffix(string(data), want+"}") {
		t.Fatalf("two actions in protocol 7: %s, %v; want %s", data, err, want)
	}
	if got := notLiteral(marking.spec, []wire.File{{Path: "a", Data: data}}); len(got) != 1 || !slices.Equal(got[0].Paths, []string{"/actions/names"}) {
		t.Errorf("two actions in protocol 7: marks %+v, want /actions/names", got)
	}
	data, err = sshdJail.fail2banReply([]byte(files), moreFrom(t, answers))
	if want := `"banned_ip_list":`; err != nil || strings.Contains(string(data), `"names":`) || !strings.HasSuffix(string(data), `,"unknown":["names"]}}`) || !strings.Contains(string(data), want) {
		t.Errorf("two actions in protocol 4: %s, %v; want the names left out", data, err)
	}
	delete(answers, f2bActionsAt)
	data, err = marking.fail2banReply([]byte(files), moreFrom(t, answers))
	if err != nil || notLiteral(marking.spec, []wire.File{{Path: "a", Data: data}}) != nil {
		t.Errorf("one action in protocol 7: %s, %v; want no mark", data, err)
	}
}
