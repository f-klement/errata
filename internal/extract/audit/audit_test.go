package audit

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// show lists values as file:line text, a record as its fields.
func show(vs []check.Value) string {
	var parts []string
	for _, v := range vs {
		parts = append(parts, fmt.Sprintf("%s:%d %s", v.At.File, v.At.Line, v.Text))
	}
	return strings.Join(parts, " | ")
}

// extract builds s and reads it from a repository of files git tracks.
func extract(t *testing.T, files map[string]string, s Spec) (string, error) {
	t.Helper()
	x, err := Build(s)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Tracked(t, files))
	return show(vs), err
}

// rulesD names the .rules files of etc/audit/rules.d.
func rulesD(rules, as string) Spec {
	return Spec{Where: core.Where{Files: []string{"etc/audit/rules.d/*.rules"}}, Rules: rules, As: as}
}

// optionOf reads option o from the .rules files of etc/audit/rules.d.
func optionOf(o string) Spec {
	return Spec{Where: core.Where{Files: []string{"etc/audit/rules.d/*.rules"}}, Option: o}
}

type readCase struct {
	name  string
	files map[string]string
	spec  Spec
	want  string
}

func runReads(t *testing.T, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := extract(t, c.files, c.spec)
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// A watch of /etc/ufw for writes is gone when a later file's -D -k drops
// its key, which augenrules leaves in place; a bare -D in a later file
// drops nothing, since augenrules moves the last bare -D to the top of
// the rules it writes. Planted breaks: merge leaving a bare -D in place,
// and deleteKey dropping nothing.
func TestALaterFilesDeleteDropsTheWatch(t *testing.T) {
	ufw := "-w /etc/ufw -p wa -k firewall\n"
	runReads(t, []readCase{
		{"-D -k drops it", map[string]string{
			"etc/audit/rules.d/10-ufw.rules":   ufw,
			"etc/audit/rules.d/90-clear.rules": "-D -k firewall\n",
		}, rulesD("watch", "record"), ""},
		{"a bare -D goes first", map[string]string{
			"etc/audit/rules.d/10-ufw.rules":   ufw,
			"etc/audit/rules.d/90-clear.rules": "-D\n",
		}, rulesD("watch", "record"), `etc/audit/rules.d/10-ufw.rules:1 {"key": ["firewall"], "path": "/etc/ufw", "perms": "wa"}`},
		{"-W drops it", map[string]string{
			"etc/audit/rules.d/10-ufw.rules":   ufw,
			"etc/audit/rules.d/90-clear.rules": "-W /etc/ufw -p aw -k firewall\n",
		}, rulesD("watch", ""), ""},
	})
}

// auditctl -R reads a file in its own order, so a bare -D there drops
// every rule before it. Planted break: names merging every file.
func TestABareDeleteInAudits(t *testing.T) {
	runReads(t, []readCase{{"audit.rules", map[string]string{
		"etc/audit/audit.rules": "-w /etc/ufw -p wa\n-D\n-w /etc/ssh/sshd_config -p wa -k sshd\n",
	}, Spec{Where: core.Where{File: "etc/audit/audit.rules"}, Rules: "watch"}, "etc/audit/audit.rules:3 /etc/ssh/sshd_config"}})
}

// -e takes the last value across the files, which augenrules writes last
// whatever file it is in. Planted break: merge keeping the first -e.
func TestEnableTakesTheLastValue(t *testing.T) {
	runReads(t, []readCase{{"-e", map[string]string{
		"etc/audit/rules.d/10-base.rules":     "-e 1\n-b 8192\n",
		"etc/audit/rules.d/99-finalize.rules": "-e 2\n",
		"etc/audit/rules.d/50-ufw.rules":      "-w /etc/ufw -p wa\n-e 0\n",
	}, optionOf("e"), "etc/audit/rules.d/99-finalize.rules:1 2"}})
}

// A watch's record holds its path without its trailing slashes, its
// permissions in the order rwxa, rwxa when it gives none, and its keys; a
// syscall rule's record its list, action, fields as written, syscalls,
// all when it names none, a perm field's class too, and keys, -F key=
// among them. The rules come list by list, and the -A rules of a
// list come first, the last first. Planted breaks: permission keeping the
// written order; finish leaving all out; rules taking the -A rules in
// file order.
func TestRecords(t *testing.T) {
	rules := "-w /etc/ssh/ -p aw -k sshd -k ssh\n" +
		"-w /etc/shadow\n" +
		"-a always,exit -F arch=b64 -S execve,execveat -k exec\n" +
		"-a exit,never -S open -F auid=4294967295 -F key=noise\n" +
		"-A always,exit -F path=/usr/bin/su -F perm=x -C euid!=uid -k priv\n" +
		"-A never,exit -F dir=/tmp -F perm=w\n" +
		"-a always,task\n" +
		"-a always,exit -F arch=b32 -F perm=wa -k k\n"
	files := map[string]string{"etc/audit/rules.d/50.rules": rules}
	runReads(t, []readCase{
		{"watches", files, rulesD("watch", "record"), `etc/audit/rules.d/50.rules:1 {"key": ["sshd", "ssh"], "path": "/etc/ssh", "perms": "wa"} | ` +
			`etc/audit/rules.d/50.rules:2 {"key": [], "path": "/etc/shadow", "perms": "rwxa"}`},
		{"paths", files, rulesD("watch", ""), "etc/audit/rules.d/50.rules:1 /etc/ssh | etc/audit/rules.d/50.rules:2 /etc/shadow"},
		{"syscalls", files, rulesD("syscall", "record"), `etc/audit/rules.d/50.rules:6 {"action": "never", "fields": ["dir=/tmp", "perm=w"], "key": [], "list": "exit", "syscalls": ["all"]} | ` +
			`etc/audit/rules.d/50.rules:5 {"action": "always", "fields": ["path=/usr/bin/su", "perm=x", "euid!=uid"], "key": ["priv"], "list": "exit", "syscalls": ["all"]} | ` +
			`etc/audit/rules.d/50.rules:3 {"action": "always", "fields": ["arch=b64"], "key": ["exec"], "list": "exit", "syscalls": ["execve", "execveat"]} | ` +
			`etc/audit/rules.d/50.rules:4 {"action": "never", "fields": ["auid=4294967295"], "key": ["noise"], "list": "exit", "syscalls": ["open"]} | ` +
			`etc/audit/rules.d/50.rules:8 {"action": "always", "fields": ["arch=b32", "perm=wa"], "key": ["k"], "list": "exit", "syscalls": ["all"]} | ` +
			`etc/audit/rules.d/50.rules:7 {"action": "always", "fields": [], "key": [], "list": "task", "syscalls": []}`},
	})
}

// A setting is the value auditctl sends: -e and -f as written, -b, -r and
// --backlog_wait_time as strtoul reads them in C's bases, kept to 32 bits,
// and --loginuid-immutable true. The last line that sets one wins, and a
// setting no line sets gives no value. Planted breaks: number returning
// the text as written; numberBase reading 010 as ten.
func TestSettings(t *testing.T) {
	file := func(body string) map[string]string {
		return map[string]string{"etc/audit/audit.rules": body}
	}
	one := func(o string) Spec { return Spec{Where: core.Where{File: "etc/audit/audit.rules"}, Option: o} }
	runReads(t, []readCase{
		{"hex", file("-b 0x2000\n"), one("b"), "etc/audit/audit.rules:1 8192"},
		{"octal", file("-b 010\n"), one("b"), "etc/audit/audit.rules:1 8"},
		{"a bad octal digit", file("-b 08\n"), one("b"), "etc/audit/audit.rules:1 0"},
		{"junk after", file("-r 100k\n"), one("r"), "etc/audit/audit.rules:1 100"},
		{"32 bits", file("--backlog_wait_time 4294967297\n"), one("backlog_wait_time"), "etc/audit/audit.rules:1 1"},
		{"a prefix of a long option", file("--backlog=60000\n"), one("backlog_wait_time"), "etc/audit/audit.rules:1 60000"},
		{"immutable", file("--loginuid-immutable\n"), one("loginuid-immutable"), "etc/audit/audit.rules:1 true"},
		{"the last wins", file("-f 1\n-b 1 -f 2\n"), one("f"), "etc/audit/audit.rules:2 2"},
		{"none", file("-w /etc/x\n"), one("e"), ""},
		{"-i and -c set nothing", file("-i\n-c\n-e 1\n"), one("e"), "etc/audit/audit.rules:3 1"},
	})
}

// refusal reads body as audit.rules, and fails unless the read is refused
// with a message that names the line, at, and holds want.
func refusal(t *testing.T, body, at, want string) {
	t.Helper()
	root := extracttest.Repo(t, map[string]string{"audit.rules": body})
	_, err := extracttest.Run(t, Build, Spec{Where: core.Where{File: "audit.rules"}, Rules: "watch"}, root)
	extracttest.WantError(t, err, want)
	extracttest.WantError(t, err, at)
}

// A line auditctl refuses never reads as a rule or a setting: auditctl -R
// stops at it, so neither it nor any line after it loads. An option with
// no argument, an empty, missing or unknown value, a field, a syscall, a
// list or an action auditctl does not know, a key where auditctl takes
// none or one it splits, and -i, -c or --loginuid-immutable beside
// another option, after which auditctl loads no rule of the line, are
// each refused, naming the line. Planted breaks, one for each group: flag
// taking any value; field taking a field with no value; syscallName
// taking any name; ruleSetup taking any list; keyField skipping its
// dependency; keyOperator finding none; checkStops passing every line;
// watchPath taking a long last name, and a long path; field, compare and
// keyField taking a 64th field; stringValue, archValue and permValue
// taking any operator; deleteAll taking a key keys.add refuses; userValue
// and groupValue taking any name.
func TestARefusedLineIsNoRule(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"-w", "auditctl refuses -w with no argument after it"},
		{"-w etc/ufw", "the path must start with /"},
		{"-w /etc/ufw -p", "auditctl refuses -p with no argument after it"},
		{"-w /etc/ufw -p wq", "each is r, w, x or a"},
		{"-w /etc/ufw -p rwxar", "longer than 4 letters"},
		{"-w /etc/ufw -k", "auditctl refuses -k with no argument after it"},
		{"-w /etc/ufw -k a\x01b", "holds the byte 0x01"},
		{"-w /etc/ufw -k " + strings.Repeat("k", 257), "past 256 bytes"},
		{"-a always,exit -S open -F key=", "errata reads no empty key"},
		{"-k x -w /etc/ufw", "auditctl refuses -k before a watch"},
		{"-p wa -w /etc/ufw", "auditctl refuses -p before a watch"},
		{"-w /etc/ufw # note", "parameter passed without an option given"},
		{"-w /etc/ufw\t-p wa", "parameter passed without an option given"},
		{"\t# note", "parameter passed without an option given"},
		{"-e 3", "it takes 0, 1 or 2"},
		{"-e", "auditctl refuses -e with no argument after it"},
		{"-f 01", "it takes 0, 1 or 2"},
		{"-b x", "it takes a number"},
		{"-b 99999999999999999999", "past 64 bits"},
		{"-a always,exit -F uid=", "which has no value"},
		{"-a always,exit -F =0", "which has no name"},
		{"-a always,exit -F uid", "which has no operator"},
		{"-a always,exit -F bogus=1", "is no field it knows"},
		{"-a always,exit -F a0=x", "its value is a number"},
		{"-a always,exit -F exit=EBOGUS", "an errno name"},
		{"-a always,exit -F arch=b64 -S nosuch", "auditctl refuses the syscall"},
		{"-a always,exit -F arch=aarch64 -S open", "the aarch64 table names no syscall"},
		{"-a always,exit -S 2048", "auditctl refuses the syscall"},
		{"-a always,exit -S open -F arch=b64", "arch goes before every syscall"},
		{"-a always,bogus", "it takes a list and an action"},
		{"-a always", "it takes a list and an action"},
		{"-a possible,exit", "action possible"},
		{"-a always,exit -a always,exit", "a second -a"},
		{"-a always,task -S open", "a syscall on the task list"},
		{"-a always,exit -F uid=0 -k k", "auditctl refuses -k before a watch, or before a syscall"},
		{"-a always,exit -F uid=0 -F key=k", "auditctl refuses a key on a rule with no syscall"},
		{"-a always,exit -C euid=gid", "two user IDs, or two group IDs"},
		{"-a always,exit -C auid=loginuid", "two user IDs, or two group IDs"},
		{"-a always,user -F path=/x", "read on the exit list alone"},
		{"-F uid=0", "auditctl refuses -F before -a"},
		{"-S open", "errata reads -S after -a"},
		{"-x", `auditctl refuses the option "-x"`},
		{"--reset", "names no long option or more than one"},
		{"--loginuid-immutable=1", "takes no argument"},
		{"open", "parameter passed without an option given"},
		{"-D -w /x", "auditctl reads -D alone"},
		{"-w /x -D", "auditctl reads -D as the first word"},
		{"-w /etc/ufw -i", "errata reads -i on a line of its own: auditctl stops reading a line at it, and loads no rule the line gives"},
		{"-c -i", "errata reads -c on a line of its own"},
		{"-ic", "errata reads -i on a line of its own"},
		{"--loginuid --loginuid", "errata reads --loginuid-immutable on a line of its own"},
		{"-w /etc/ufw -k a!=b", "splits that at the != the key holds"},
		{"-a always,exit -S open -F key=a>=b", "splits that at the >= the key holds"},
		{"-l", `errata does not read the option "-l"`},
		{"-R /etc/audit/x.rules", "auditctl refuses -R inside a rules file"},
		{"-e 1 -w /etc/ufw", "a setting and a rule on lines of their own"},
		{"-w /etc/ufw -a always,exit", "errata reads a watch of -w, -p and -k alone"},
		{"-w /etc/ufw -S open", "errata reads a watch of -w, -p and -k alone"},
		{"-a always,exit -S open -p wa", "errata reads -p on a watch alone"},
		{"-w /a/" + strings.Repeat("n", nameMax+1), "its last name is longer than 255 bytes"},
		{"-w " + strings.Repeat("/abcdefg", pathMax/8), "a path of 4096 bytes or more"},
		{"-a always,exit -S open -F uid=0" + strings.Repeat(" -F uid=0", 63), "more than 63 fields"},
		{"-a always,exit -S open" + strings.Repeat(" -F uid=0", 63) + " -C euid!=uid", "more than 63 fields"},
		{"-a always,exit -S open" + strings.Repeat(" -F uid=0", 63) + " -k k", "more than 63 fields"},
		{"-a always,exit -S open -F exe>/bin/sh", "exe takes = or != alone"},
		{"-a always,exit -F arch>b64 -S open", "arch takes = or != alone"},
		{"-a always,exit -F perm!=wa", "perm takes = alone"},
		{"-D -k a!=b", "splits that at the != the key holds"},
		{"-D -k a\x01b", "holds the byte 0x01"},
		{"-D -k " + strings.Repeat("k", maxKeyLen+1), "past 256 bytes"},
		{"-A user,always -F auid!==1", `no user or group is named "=1"`},
		{"-d user,always -F gid=-1 -F saddr_fam=45", `no user or group is named "-1"`},
	} {
		t.Run(c.line, func(t *testing.T) {
			refusal(t, "-w /etc/before\n"+c.line+"\n", "audit.rules: line 2: ", c.want)
		})
	}
}

// augenrules merges a rules.d's .rules files in the order of sort -V, as
// coreutils 9 reads it: this is the order augenrules 4.0.2 (ls -v) wrote
// for these names in a lab, on Debian trixie. A name that starts with .,
// and one that does not end in .rules, is passed over. Planted breaks:
// versionOrder without its suffix pass; order ranking letters after
// other bytes.
func TestTheFilesMergeInAugenrulesOrder(t *testing.T) {
	order := []string{"~a", "0", "00", "000", "01", "1", "1a", "1-2", "1-10", "1.5", "1.10", "9", "10", "10-base-config", "11-loginuid",
		"30-pci-dss-v31", "30-stig", "43-module-load", "99-finalize", "A", "Z", "a.b", "a", "a01", "a1", "a9", "a10", "ab", "audit.d",
		"audit", "a-b", "a.1", "a.9", "a.10", "b~", "v1.2~1", "v1.2", "v1.2a", "v1.10", "z-1", "z.1", "z_1", "#x", "+x", "-x", "_a", "Ä", "é"}
	files := map[string]string{"rules.d/.hidden.rules": "-w /n/hidden\n", "rules.d/x.rules.bak": "-w /n/bak\n", "rules.d/foo.RULES": "-w /n/upper\n"}
	var want []string
	for _, n := range order {
		files["rules.d/"+n+".rules"] = "-w /n/" + n + "\n"
		want = append(want, fmt.Sprintf("rules.d/%s.rules:1 /n/%s", n, n))
	}
	got, err := extract(t, files, Spec{Where: core.Where{Files: []string{"rules.d/*"}}, Rules: "watch"})
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(want, " | "); got != w {
		t.Errorf("got  %s\nwant %s", got, w)
	}
}

// What auditctl and the kernel refuse across lines, and what augenrules
// writes in a way errata cannot place, refuses the read, naming the file
// and the line: a line after -e 2, which locks the rules; a rule the
// kernel holds already, and a delete of one it does not; a line whose
// class gawk and mawk tell apart; a file whose last line cat joins to the
// next file's first; a NUL byte, a lone CR, a line too long for
// auditctl's buffer, a mark byte of auditctl's escapes; a rules.d line
// that ends in a CR, which augenrules before 3.1.1 keeps, unless it is a
// comment; files of two directories, a name augenrules up to 4.1 splits,
// and a template.
// Planted breaks, one for each: load reading on past -e 2; add taking a
// rule twice; remove deleting nothing silently; merge trusting gawk's
// class; lines skipping its join check; checkLine passing a lone CR;
// checkSet taking two directories; mergedEnd taking every CR, and
// refusing a comment's.
func TestRefusedReads(t *testing.T) {
	d := "etc/audit/rules.d/"
	for _, c := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"after -e 2", map[string]string{"etc/audit/audit.rules": "-e 2\n-w /etc/x\n"}, "etc/audit/audit.rules: line 2: the kernel refuses every change after the -e 2 at etc/audit/audit.rules:1"},
		{"-e 2 then -e 1", map[string]string{"etc/audit/audit.rules": "-e 2 -e 1\n"}, "line 1: the kernel refuses -e after the -e 2 before it on the line"},
		{"twice", map[string]string{d + "10.rules": "-w /etc/x -p wa\n", d + "20.rules": "-w /etc/x/ -p aw\n"}, d + "20.rules: line 1: the kernel refuses the rule, which it holds already from " + d + "10.rules:1"},
		{"a delete of none", map[string]string{d + "10.rules": "-w /etc/x -p wa\n-W /etc/x -p r\n"}, d + "10.rules: line 2: the kernel holds no such rule to delete"},
		{"an indented -e", map[string]string{d + "10.rules": "  -e 2\n"}, d + "10.rules: line 1: augenrules' awk reads the line as a -e line, of which the last goes last in gawk and as a rule, kept in place in mawk"},
		{"a -D and a space", map[string]string{d + "10.rules": "-D \n"}, "in gawk and as a rule, kept in place in mawk"},
		{"an indented comment", map[string]string{d + "10.rules": "\t# c\n"}, "as a comment, dropped in gawk"},
		{"s, mawk's \\s", map[string]string{d + "10.rules": "ss-e 1\n"}, "as a rule, kept in place in gawk and as a -e line"},
		{"joined", map[string]string{d + "10.rules": "-w /etc/x", d + "20.rules": "-D\n"}, d + "10.rules does not end in a line end, so augenrules' cat joins its last line to the first line of " + d + "20.rules"},
		{"a NUL", map[string]string{d + "10.rules": "-w /etc/x\x00y\n"}, "line 1: the line holds a NUL byte"},
		{"a lone CR", map[string]string{d + "10.rules": "# c\r-w /etc/x\n"}, "line 1: the line holds a CR before its end"},
		{"a mark", map[string]string{d + "10.rules": "-w /etc/x\x07\n"}, "line 1: the line holds a byte 0x07 or 0x04"},
		{"too long", map[string]string{d + "10.rules": "-w /" + strings.Repeat("a", lineSize) + "\n"}, "line 1: the line is 6148 bytes long, and auditctl reads a line of 6143 bytes or more as two"},
		{"two directories", map[string]string{"a/rules.d/10.rules": "-w /a\n", "b/rules.d/10.rules": "-w /b\n"}, "a/rules.d/10.rules and b/rules.d/10.rules are in two directories"},
		{"a space in a name", map[string]string{d + "1 0.rules": "-w /a\n"}, d + "1 0.rules: augenrules up to 4.1 splits a name at white space"},
		{"-e 2 and a CR", map[string]string{d + "10.rules": "-e 2\r\n"}, d + "10.rules: line 1: the line ends in a CR, which augenrules 3.1.1 and later take off"},
		{"-p wa and a CR", map[string]string{d + "10.rules": "# c\r\n-w /etc/ufw -p wa\r\n"}, d + "10.rules: line 2: the line ends in a CR"},
		{"an empty line and a CR", map[string]string{d + "10.rules": "\r\n-w /etc/ufw\n"}, d + "10.rules: line 1: the line ends in a CR"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := rulesD("watch", "")
			s.Files = []string{"*/rules.d/*", "etc/audit/rules.d/*"}
			if _, ok := c.files["etc/audit/audit.rules"]; ok {
				s = Spec{Where: core.Where{File: "etc/audit/audit.rules"}, Rules: "watch"}
			}
			_, err := extract(t, c.files, s)
			extracttest.WantError(t, err, c.want)
		})
	}
}

// errata reads no template as audit rules: file: refuses one, and files:
// passes over it, as augenrules passes over a file that does not end in
// .rules. Planted break: names taking every file of files:.
func TestATemplateIsNoRulesFile(t *testing.T) {
	files := map[string]string{"etc/audit/rules.d/10.rules.j2": "-w /a\n", "etc/audit/rules.d/20.rules": "-w /b\n"}
	all := Spec{Where: core.Where{Files: []string{"etc/audit/rules.d/*"}}, Rules: "watch"}
	runReads(t, []readCase{{"files", files, all, "etc/audit/rules.d/20.rules:1 /b"}})
	_, err := extract(t, files, Spec{Where: core.Where{File: "etc/audit/rules.d/10.rules.j2"}, Rules: "watch"})
	extracttest.WantError(t, err, "etc/audit/rules.d/10.rules.j2: errata does not read a template as audit rules")
}
