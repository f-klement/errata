package baremetal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The tool reads that need root, each as a spec on admin@nas1 with sudo
// and without it, the program it runs, its arguments, the reply's path,
// the fixture under testdata/tool its fake program writes, and, for a
// reader the plugin parses into a document, the fixture that holds the
// reply; and the commands of more its fixture makes the read run, with
// theirs: a jail on two files, one of whose paths holds a space, with two
// bans, the stock sshd filter and the one action dummy, and rules with
// comments, each as captured in the lab.
var toolCases = []toolCase{
	{"nftables", `{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"}`, "nft", []string{"-j", "list", "table", "inet", "crowdsec"}, "nftables/inet/crowdsec.json", "nft-crowdsec.json", "", nil},
	{"sshd", `{"host":"admin@nas1","sshd":"effective"`, "sshd", []string{"-T"}, "sshd/effective", "sshd-T.txt", "", nil},
	{"audit", `{"host":"admin@nas1","audit":"rules"`, "auditctl", []string{"-l"}, "audit/rules", "auditctl-l.txt", "", nil},

	// The tool reads of #375 that need root (hoststate.go), by key.
	{"journal", `{"host":"admin@nas1","journal":"boots"`, "journalctl", []string{"--list-boots", "-o", "json"}, "journal/boots.json", "journalctl-list-boots.json", "", nil},
	{"needrestart", `{"host":"admin@nas1","needrestart":"services"`, "needrestart", []string{"-b"}, "needrestart/services", "needrestart-b.txt", "", nil},

	// #373: fail2ban and ufw, whose text the plugin parses.
	{"fail2ban", `{"host":"admin@nas1","fail2ban":{"jail":"sshd"}`, "fail2ban-client", []string{"status", "sshd"}, "fail2ban/sshd.json", "fail2ban-files.txt", "fail2ban-files.json", []toolStep{
		{[]string{"get", "sshd", "logpath"}, "fail2ban-files-logpath.txt"},
		{[]string{"get", "sshd", "banip", "--with-time"}, "fail2ban-files-banip.txt"},
		{[]string{"get", "sshd", "failregex"}, "fail2ban-sshd-failregex.txt"},
		{[]string{"get", "sshd", "ignoreregex"}, "fail2ban-ignoreregex-none.txt"},
		{[]string{"get", "sshd", "actions"}, "fail2ban-sshd-actions.txt"},
	}},
	// #414: properties of a jail's action, by its name.
	{"fail2ban", `{"host":"admin@nas1","fail2ban":{"jail":"sshd","action":"dummy","properties":["actionban","timeout"]}`, "fail2ban-client", []string{"get", "sshd", "actionproperties", "dummy"}, "fail2ban/sshd/dummy.json", "fail2ban-sshd-actionproperties.txt", "fail2ban-action.json", []toolStep{
		{[]string{"get", "sshd", "action", "dummy", "actionban"}, "fail2ban-sshd-actionban.txt"},
		{[]string{"get", "sshd", "action", "dummy", "timeout"}, "fail2ban-sshd-timeout.txt"},
	}},
	{"ufw", `{"host":"admin@nas1","ufw":"status"`, "ufw", []string{"status", "verbose"}, "ufw/status.json", "ufw-commented.txt", "ufw-commented.json", []toolStep{
		{[]string{"status", "numbered"}, "ufw-commented-numbered.txt"},
	}},
}

// toolCase is one of toolCases.
type toolCase struct {
	key, spec, program     string
	args                   []string
	reply, fixture, golden string
	more                   []toolStep
}

// toolStep is a command of a tool's more a case runs: its arguments and
// the fixture its fake program writes for them.
type toolStep struct {
	args    []string
	fixture string
}

// ran are the arguments c's program runs with, one run after another:
// its own, then each of more's.
func (c toolCase) ran() []string {
	all := slices.Clone(c.args)
	for _, m := range c.more {
		all = append(all, m.args...)
	}
	return all
}

// commands are c's commands as the plugin runs them, the program by path.
func (c toolCase) commands(path string) []string {
	lines := []string{strings.Join(append([]string{path}, c.args...), " ")}
	for _, m := range c.more {
		lines = append(lines, strings.Join(append([]string{path}, m.args...), " "))
	}
	return lines
}

// replied is what c's read replies for its fixture: the golden fixture
// where it has one, else the fixture as the tool wrote it.
func (c toolCase) replied(t *testing.T) string {
	t.Helper()
	return toolFixture(t, cmpOr(c.golden, c.fixture))
}

// toolHost is a host a tool read runs its script on here, through a fake
// ssh: sys stands for the system's directories toolScript looks in first,
// and user for the ssh user's PATH after them, which holds sh, ls and
// readlink alone until a test puts a program there. The host's locale is
// German, as a login may set it. The fake swaps the
// script's systemPath for sys, and its rootOnly for the owner it is made
// with and the directory that holds sys and user, the top of the script's
// walk, since no directory a test makes is root's; it fails with status 99
// when the command holds either not, so the test runs the script as the
// plugin sends it with programs of its own in place of the host's.
type toolHost struct {
	t         *testing.T
	sys, user string
	f         fake
}

// newToolHost is a toolHost whose id -u prints uid, and whose programs
// the script holds to be root's alone: the test's own user owns them.
func newToolHost(t *testing.T, uid string) toolHost {
	t.Helper()
	return newToolHostOwnedBy(t, uid, strconv.Itoa(os.Getuid()))
}

// newToolHostOwnedBy is a toolHost whose id -u prints uid, and whose
// script takes owner for root, the owner of a program it may run as root.
func newToolHostOwnedBy(t *testing.T, uid, owner string) toolHost {
	t.Helper()
	return newToolHostOn(t, uid, owner, false)
}

// newToolHostOn is a toolHost whose id -u prints uid and whose script
// takes owner for root; with relative, the ssh user's PATH is . alone and
// the script runs in user, as in a home directory.
func newToolHostOn(t *testing.T, uid, owner string, relative bool) toolHost {
	t.Helper()
	h := toolHost{t: t, sys: t.TempDir(), user: t.TempDir()}
	for _, dir := range []string{h.sys, h.user} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.program(h.sys, "id", `[ "$1" = -u ] && echo `+uid)
	for _, name := range []string{"sh", "ls", "readlink"} {
		bin, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(bin, filepath.Join(h.user, name)); err != nil {
			t.Fatal(err)
		}
	}
	old := "PATH=" + systemPath + ":"
	top := filepath.Dir(h.sys)
	userPath := "PATH=" + quote(h.user) + "; "
	if relative {
		userPath = "cd " + quote(h.user) + "; PATH=.; "
	}
	h.f = fakeSSH(t, "LC_ALL=de_DE.UTF-8; export LC_ALL; "+userPath+"export PATH; "+
		`while [ "$1" != -- ]; do shift; done; shift; shift; c=$*; old=`+quote(old)+`; own=`+quote(rootOnly)+`; `+
		`case $c in *"$old"*"$own"*) ;; *) exit 99;; esac; `+
		`c="${c%%"$old"*}PATH=`+h.sys+`:${c#*"$old"}"; `+
		`exec /bin/sh -c "${c%%"$own"*}own=`+owner+`; top=`+top+`; ${c#*"$own"}"`)
	return h
}

// program writes a program name into dir that runs body, a shell script
// whose PATH is the host's.
func (h toolHost) program(dir, name, body string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// toolFor writes c's program into dir: it records its arguments as tool
// does, after those of each run before it, and writes the fixture of the
// command it runs, c's own or one of more's; it returns the log.
func (h toolHost) toolFor(dir string, c toolCase) string {
	h.t.Helper()
	log := filepath.Join(h.t.TempDir(), c.program+"-args")
	var body strings.Builder
	body.WriteString("printf '%s\\0' \"$@\" >> " + quote(log) + "\ncase \"$*\" in\n")
	for _, m := range c.more {
		body.WriteString(quote(strings.Join(m.args, " ")) + ") /bin/cat " + quote(filepath.Join(fixtureDir(h.t), m.fixture)) + ";;\n")
	}
	h.program(dir, c.program, body.String()+"*) /bin/cat "+quote(filepath.Join(fixtureDir(h.t), c.fixture))+";;\nesac")
	return log
}

// tool writes a program name into dir that records its arguments, each
// ended by a NUL, in a log of its own, then writes the fixture to stdout,
// what text says to stderr, and exits with status; it returns the log.
func (h toolHost) tool(dir, name, fixture, stderr string, status int) string {
	h.t.Helper()
	log := filepath.Join(h.t.TempDir(), name+"-args")
	body := "printf '%s\\0' \"$@\" > " + quote(log) + "\n"
	if fixture != "" {
		body += "/bin/cat " + quote(filepath.Join(fixtureDir(h.t), fixture)) + "\n"
	}
	body += "printf %s " + quote(stderr) + " >&2\nexit " + string(rune('0'+status))
	h.program(dir, name, body)
	return log
}

// fixtureDir is testdata/tool, absolute, since the fake programs run in
// another directory.
func fixtureDir(tb testing.TB) string {
	tb.Helper()
	dir, err := filepath.Abs("testdata/tool")
	if err != nil {
		tb.Fatal(err)
	}
	return dir
}

// toolFixture is the bytes of testdata/tool/name.
func toolFixture(tb testing.TB, name string) string {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir(tb), name))
	if err != nil {
		tb.Fatal(err)
	}
	return string(data)
}

// logged are the arguments the fake at log ran with, or nil when it never
// ran.
func logged(t *testing.T, log string) []string {
	t.Helper()
	return sudoArgs(t, log)
}

// With sudo: true, each tool read runs on the host exactly sudo -n -u root, the
// program by the path the system's directories hold it at, and its fixed
// arguments, and replies what the program wrote under its own path, for
// an ssh user who is root too, since sudo: true asks for sudo. The ssh
// user's PATH holds a program of the same name first, which never runs.
// Planted breaks: the script running sudo without -n; the script looking
// at the user's PATH before the system's; a tool's argument dropped from
// its argv; checkSudo refusing sudo beside a tool; the script running the
// program itself for a root ssh user under sudo: true.
func TestAToolReadRunsOnlyItsFixedCommandThroughSudo(t *testing.T) {
	for _, c := range toolCases {
		for _, uid := range []string{"1000", "0"} {
			throughSudo(t, c, uid)
		}
	}
}

// throughSudo checks c read with sudo: true on a host whose id -u prints
// uid, for TestAToolReadRunsOnlyItsFixedCommandThroughSudo.
func throughSudo(t *testing.T, c toolCase, uid string) {
	t.Helper()
	c.key += " as uid " + uid
	h := newToolHost(t, uid)
	sudo := filepath.Join(t.TempDir(), "sudo-args")
	h.program(h.sys, "sudo", "printf '%s\\0' \"$@\" > "+quote(sudo)+"\n"+grants)
	tool := h.toolFor(h.sys, c)
	shadow := h.tool(h.user, c.program, "", "", 0)
	r := readReply(t, c.spec+`,"sudo":true}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != c.reply || string(r.Files[0].Data) != c.replied(t) {
		t.Errorf("%s: replied %+v", c.key, r)
	}
	commands := c.commands(filepath.Join(h.sys, c.program))
	if got, want := logged(t, sudo), append([]string{"-n", "-u", "root"}, strings.Split(commands[len(commands)-1], " ")...); !slices.Equal(got, want) {
		t.Errorf("%s: sudo ran last with %q, want %q", c.key, got, want)
	}
	if got := logged(t, tool); !slices.Equal(got, c.ran()) {
		t.Errorf("%s: %s ran with %q, want %q", c.key, c.program, got, c.ran())
	}
	if logged(t, shadow) != nil {
		t.Errorf("%s: the %s on the ssh user's PATH ran", c.key, c.program)
	}
}

// Where the ssh user is root, a tool read without sudo runs the program
// itself with its fixed arguments, and sudo never runs. A program found
// only on the ssh user's PATH runs, as on a host whose tools live outside
// the system's directories. Planted breaks: the root case asking for
// sudo; the user's PATH left off the script's.
func TestAToolReadAsRootRunsTheProgramItself(t *testing.T) {
	for _, c := range toolCases {
		h := newToolHost(t, "0")
		sudo := h.tool(h.sys, "sudo", "", "", 0)
		tool := h.toolFor(h.user, c)
		r := readReply(t, c.spec+`}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != c.reply || string(r.Files[0].Data) != c.replied(t) {
			t.Errorf("%s: replied %+v", c.key, r)
		}
		if got := logged(t, tool); !slices.Equal(got, c.ran()) {
			t.Errorf("%s: %s ran with %q, want %q", c.key, c.program, got, c.ran())
		}
		if logged(t, sudo) != nil {
			t.Errorf("%s: sudo ran for the root user", c.key)
		}
	}
}

// Each tool needs root. Without sudo: true, for an ssh user who is not
// root, the rule is skipped with a gap naming the key to set, the command
// that records it and the sudoers line that grants each command the read
// may run, by the program's path on the host; the program never runs.
// Planted breaks: the id check dropped, so the program runs as the user;
// needroot read as an error; the program's path left out of the sudoers
// line; the lines of more left out.
func TestAToolThatNeedsRootWithoutSudoIsAGapNamingTheGrant(t *testing.T) {
	for _, c := range toolCases {
		h := newToolHost(t, "1000")
		tool := h.toolFor(h.sys, c)
		r := readReply(t, c.spec+`}`, 1<<20)
		var grants []string
		for _, command := range c.commands(filepath.Join(h.sys, c.program)) {
			grants = append(grants, "admin ALL=(root) NOPASSWD: "+command)
		}
		line := "line " + grants[0]
		if len(grants) > 1 {
			line = "lines " + strings.Join(grants, " and ")
		}
		if r.Gap == nil || r.Error != nil || r.Files != nil || !strings.Contains(*r.Gap, "write sudo: true beside "+c.key+", record it with errata plugin sudo") || !strings.HasSuffix(*r.Gap, "sudoers "+line) {
			t.Errorf("%s: replied %+v, want a gap naming %q", c.key, r, line)
		}
		if logged(t, tool) != nil {
			t.Errorf("%s: %s ran as the ssh user", c.key, c.program)
		}
	}
}

// A host without the program makes the rule unknown, as the ssh user and
// through sudo alike; a host without sudo skips a read through it. The
// script looks for a program it is handed by name, so one no host has
// stands for each. Planted breaks: notinstalled read as a gap; nosudo
// read as an error; the script's command -v check dropped, so sudo runs
// a program that is not there.
func TestAToolTheHostLacksIsUnknownAndSudoItLacksIsAGap(t *testing.T) {
	for _, c := range toolCases {
		for _, sudo := range []string{"", `,"sudo":true`} {
			h := newToolHost(t, "0")
			h.tool(h.sys, "sudo", "", "", 0)
			r := readReply(t, c.spec+sudo+`}`, 1<<20)
			if want := "nas1 has no " + c.program + ", in the system's directories or on the ssh user's PATH"; r.Error == nil || !strings.HasPrefix(*r.Error, "admin@"+want) {
				t.Errorf("%s%s without %s: replied %+v, want an error naming %q", c.key, sudo, c.program, r, want)
			}
		}
		h := newToolHost(t, "1000")
		tool := h.toolFor(h.sys, c)
		r := readReply(t, c.spec+`,"sudo":true}`, 1<<20)
		if want := "admin@nas1 has no sudo, so " + c.program; r.Gap == nil || !strings.HasPrefix(*r.Gap, want) {
			t.Errorf("%s through a sudo the host lacks: replied %+v, want a gap naming %q", c.key, r, want)
		}
		if logged(t, tool) != nil {
			t.Errorf("%s: %s ran with no sudo", c.key, c.program)
		}
	}
	h := newToolHost(t, "0")
	h.tool(h.sys, "sudo", "", "", 0)
	for _, mode := range []string{modeUser, modeSudo} {
		command := strings.Join([]string{"sh", "-c", quote(toolScript), "sh", quote(mode), quote("errata-no-such-tool"), quote("-x")}, " ")
		out, err := runHere(t, command)
		if err != nil || out != mark+"notinstalled\n" {
			t.Errorf("the script in mode %s for a program no host has wrote %q, %v", mode, out, err)
		}
	}
}

// runHere runs command through the fake ssh in place, on the host of the
// toolHost that put it there, and returns what it wrote on stdout.
func runHere(t *testing.T, command string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), sshProgram, sshArgs("nas1", command)...)
	out, err := cmd.Output()
	return string(out), err
}

// sudo -n -l -u root, asked whether sudo runs the command without a password,
// answers before anything runs. Where it says no, with status 1 and in
// sudo 1.9's words or none, as it says where sudoers grants another
// argument vector alone (measured, sudo 1.9.16p2), the rule is skipped
// with the sudoers line that grants the command, and the program never
// runs; where it fails otherwise, in words sudo does not write or with
// another status, the rule is unknown with its message. The script runs
// sudo in the C locale, so a host whose locale is German still gets
// sudo's refusal in the words the plugin reads. sudo-rs 0.2.16 refuses a
// command that wants a password in words of its own (measured). Planted
// breaks: toolDenied taking any status; toolDenied taking any words; a
// refusal's words dropped from sudoRefusals, may not run sudo on and
// interactive authentication is required among them; LC_ALL=C dropped
// from toolScript.
func TestASudoRefusalOfAToolIsAGapAndItsFailureUnknown(t *testing.T) {
	german := `if [ "$LC_ALL" = C ]; then echo 'sudo: a password is required' >&2; else echo 'sudo: Ein Passwort ist notwendig' >&2; fi; exit 1`
	for _, c := range []struct {
		stderr string
		status int
		gap    string
		err    string
	}{
		{"sudo: a password is required\n", 1, "the sudoers line that grants it is admin ALL=(root) NOPASSWD: ", ""},
		{"Sorry, user admin may not run sudo on nas1.\n", 1, "may not run sudo on nas1", ""},
		{german, 1, "sudo: a password is required; the sudoers line", ""},
		{"Sorry, user admin is not allowed to execute '/usr/sbin/auditctl -l' as root on nas1.\n", 1, "is not allowed to execute", ""},
		{"admin is not in the sudoers file.\n", 1, "is not in the sudoers file", ""},
		{"sudo: interactive authentication is required\n", 1, "sudo: interactive authentication is required; the sudoers line that grants it is admin ALL=(root) NOPASSWD: ", ""},
		{"sudo: a terminal is required to read the password; either use the -S option to read from standard input or configure an askpass helper\n", 1, "a terminal is required", ""},
		{"", 1, "will not run auditctl -l without a password: sudo -n -l -u root does not list it; the sudoers line", ""},
		{"sudo: nope\n", 1, "", "sudo -n -l -u root on admin@nas1, asked whether it runs auditctl -l without a password, failed with status 1: sudo: nope"},
		{"sudo: a password is required\n", 2, "", "failed with status 2: sudo: a password is required"},
		{"sudo: sorry, you must have a tty to run sudo\n", 1, "", "failed with status 1: sudo: sorry, you must have a tty to run sudo"},
	} {
		h := newToolHost(t, "1000")
		body := "printf %s " + quote(c.stderr) + " >&2; exit " + strconv.Itoa(c.status)
		if c.stderr == german {
			body = german
		}
		h.program(h.sys, "sudo", `if [ "$2" = -l ]; then `+body+`; fi; shift 3; exec "$@"`)
		tool := h.tool(h.sys, "auditctl", "auditctl-l.txt", "", 0)
		r := readReply(t, `{"host":"admin@nas1","audit":"rules","sudo":true}`, 1<<20)
		switch {
		case c.gap != "" && (r.Gap == nil || r.Error != nil || !strings.Contains(*r.Gap, c.gap) || !strings.HasSuffix(*r.Gap, filepath.Join(h.sys, "auditctl")+" -l")):
			t.Errorf("sudo -l writing %q, status %d: replied %+v, want a gap naming %q", c.stderr, c.status, r, c.gap)
		case c.err != "" && (r.Error == nil || r.Gap != nil || !strings.Contains(*r.Error, c.err)):
			t.Errorf("sudo -l writing %q, status %d: replied %+v, want an error naming %q", c.stderr, c.status, r, c.err)
		}
		if logged(t, tool) != nil {
			t.Errorf("sudo -l writing %q, status %d: auditctl ran", c.stderr, c.status)
		}
	}
}

// Once sudo -n -l -u root has said yes, a failure of the program sudo runs is the
// program's, whatever its stderr says: unknown with its message, never a
// gap, though sudo's refusal words stand in it. sshd -T writes paths and
// words of the config on stderr: a HostKey path that holds a password is
// required, beside a Match LocalPort block, makes it write both lines
// below and exit 255 while sshd -t takes the config (OpenSSH 10.0p2), so
// sshd would run with passwords on for port 22 and the rule be skipped.
// auditctl and nft that exit 1 with sudo's words stand for any tool that
// echoes them, and the last case is a sudo that lists the command yet asks
// for a password to run it, as one does where a sudoers line that wants a
// password for it sits beside a NOPASSWD line for another command (sudo
// 1.9.16p2). Planted breaks: toolFailed reading sudo's words as a refusal
// again; the script running the program without asking sudo -n -l -u root.
func TestAToolThatFailsInSudosWordsIsUnknownNeverAGap(t *testing.T) {
	hostKey := "Unable to load host key: /nonexistent/a password is required\n'Match LocalPort' in configuration but 'lport' not in connection test specification.\n"
	for _, c := range []struct {
		spec, program, stderr, sudo string
		status                      int
		want                        string
	}{
		{`{"host":"admin@nas1","sshd":"effective","sudo":true}`, "sshd", hostKey, grants, 255, "sshd -T on admin@nas1 failed with status 255: Unable to load host key: /nonexistent/a password is required 'Match LocalPort' in configuration but 'lport' not in connection test specification."},
		{`{"host":"admin@nas1","audit":"rules","sudo":true}`, "auditctl", "sudo: a password is required\n", grants, 1, "auditctl -l on admin@nas1 failed with status 1: sudo: a password is required"},
		{`{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"},"sudo":true}`, "nft", "Sorry, user admin is not allowed to execute '/usr/sbin/nft' as root on nas1.\n", grants, 1, "nft -j list table inet crowdsec on admin@nas1 failed with status 1: Sorry, user admin is not allowed to execute '/usr/sbin/nft' as root on nas1."},
		{`{"host":"admin@nas1","audit":"rules","sudo":true}`, "auditctl", "Error sending rule list data request (Operation not supported)\n", grants, 1, "auditctl -l on admin@nas1 failed with status 1: Error sending rule list data request (Operation not supported)"},
		{`{"host":"admin@nas1","audit":"rules","sudo":true}`, "auditctl", "", `[ "$2" = -l ] && exit 0; echo 'sudo: a password is required' >&2; exit 1`, 0, "auditctl -l on admin@nas1 failed with status 1: sudo: a password is required"},
	} {
		h := newToolHost(t, "1000")
		h.program(h.sys, "sudo", c.sudo)
		h.program(h.sys, c.program, "printf %s "+quote(c.stderr)+" >&2; exit "+strconv.Itoa(c.status))
		r := readReply(t, c.spec, 1<<20)
		if r.Error == nil || r.Gap != nil || *r.Error != c.want {
			t.Errorf("%s writing %q: replied %+v, want the error %q", c.program, c.stderr, r, c.want)
		}
	}
}

// sudo -n -l -u root is asked for the very command sudo then runs, the program by
// its checked path and every argument, so sudo grants that argument
// vector and no other, and what it writes on stdout never reaches the
// reply; a command of more is asked for and run the same way, after the
// one before it. Where sudoers grants another argument vector alone, sudo
// -l says no and the program never runs; where it grants a tool's first
// command and not a command of more, the read stops with the gap naming
// that command's line. Planted breaks: the script asking sudo -n -l for
// the program without its arguments; its stdout left in the reply;
// toolMoreOf reading a stopped command of more as an empty answer.
func TestSudoIsAskedForTheExactCommandFirst(t *testing.T) {
	for _, c := range toolCases {
		h := newToolHost(t, "1000")
		calls := filepath.Join(t.TempDir(), "sudo-calls")
		path := filepath.Join(h.sys, c.program)
		commands := c.commands(path)
		var granted []string
		for _, command := range commands {
			granted = append(granted, quote("-n -l -u root "+command))
		}
		h.program(h.sys, "sudo", "echo \"$*\" >> "+quote(calls)+"\n"+
			`if [ "$2" = -l ]; then case "$*" in `+strings.Join(granted, "|")+`) ;; *) exit 1;; esac; echo "$5"; exit 0; fi; shift 3; exec "$@"`)
		h.toolFor(h.sys, c)
		r := readReply(t, c.spec+`,"sudo":true}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != c.replied(t) {
			t.Errorf("%s: replied %+v", c.key, r)
		}
		data, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		var want strings.Builder
		for _, command := range commands {
			want.WriteString("-n -l -u root " + command + "\n-n -u root " + command + "\n")
		}
		if string(data) != want.String() {
			t.Errorf("%s: sudo ran as\n%s, want\n%s", c.key, data, want.String())
		}
		if len(commands) == 1 {
			continue
		}
		h.program(h.sys, "sudo", `if [ "$2" = -l ]; then [ "$*" = `+quote("-n -l -u root "+commands[0])+` ] || exit 1; exit 0; fi; shift 3; exec "$@"`)
		r = readReply(t, c.spec+`,"sudo":true}`, 1<<20)
		if r.Gap == nil || r.Error != nil || r.Files != nil || !strings.HasSuffix(*r.Gap, "the sudoers line that grants it is admin ALL=(root) NOPASSWD: "+commands[1]) {
			t.Errorf("%s with its first command alone granted: replied %+v, want a gap naming the grant of %s", c.key, r, commands[1])
		}
	}
	h := newToolHost(t, "1000")
	h.program(h.sys, "sudo", `if [ "$2" = -l ]; then [ "$*" = "-n -l -u root `+filepath.Join(h.sys, "nft")+` -j list table inet other" ] || exit 1; exit 0; fi; shift 3; exec "$@"`)
	tool := h.tool(h.sys, "nft", "nft-crowdsec.json", "", 0)
	r := readReply(t, `{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"},"sudo":true}`, 1<<20)
	if r.Gap == nil || r.Error != nil || !strings.HasSuffix(*r.Gap, "sudo -n -l -u root does not list it; the sudoers line that grants it is admin ALL=(root) NOPASSWD: "+filepath.Join(h.sys, "nft")+" -j list table inet crowdsec") {
		t.Errorf("sudoers granting another table: replied %+v, want a gap naming the grant", r)
	}
	if logged(t, tool) != nil {
		t.Errorf("sudoers granting another table: nft ran")
	}
}

// A table nft says is not there is no file, which exists reads as false;
// any other failure of nft is unknown with its message. The stderr is
// nft 1.1.3's, captured for a table that is not there. Planted breaks:
// nftMissing taking any failure; nftMissing not called.
func TestATableNftDoesNotHaveIsNoFile(t *testing.T) {
	for stderr, want := range map[string]string{
		toolFixture(t, "nft-nope.stderr"): "",
		"Error: No such file or directory; did you mean table 'crowdsec' in family ip?\nlist table inet crowdsec\n": "",
		"netlink: Error: cache initialization failed: Operation not permitted\n":                                    "nft -j list table inet crowdsec on admin@nas1 failed with status 1: netlink: Error: cache initialization failed",
	} {
		h := newToolHost(t, "0")
		h.tool(h.sys, "nft", "", stderr, 1)
		r := readReply(t, `{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"}}`, 1<<20)
		switch {
		case want == "" && (r.Error != nil || r.Gap != nil || r.Files == nil || len(r.Files) != 0):
			t.Errorf("nft writing %q: replied %+v, want no file", stderr, r)
		case want != "" && (r.Error == nil || !strings.Contains(*r.Error, want)):
			t.Errorf("nft writing %q: replied %+v, want an error naming %q", stderr, r, want)
		}
	}
}

// Each tool read sends the fixed script with the mode, the program and
// each argument as a word of its own, quoted, whatever the object says.
// Planted breaks: an argument left unquoted; the mode not following sudo.
func TestTheToolCommandQuotesEveryWord(t *testing.T) {
	for _, c := range toolCases {
		for mode, sudo := range map[string]string{modeUser: "}", modeSudo: `,"sudo":true}`} {
			f := fakeSSH(t, "exit 0")
			readReply(t, c.spec+sudo, 1<<20)
			args := f.args()
			if want := "sh -c '" + toolScript + "' sh '" + mode + "' '" + c.program + "' '" + strings.Join(c.args, "' '") + "'"; args[len(args)-1] != want {
				t.Errorf("%s in mode %s sent\n%s\nwant\n%s", c.key, mode, args[len(args)-1], want)
			}
		}
	}
}

// An object of a tool read the plugin would not hand to ssh is refused
// with its reason, before ssh starts: a family nft does not list, a
// table's name nft would read as more than a name (a ;, a #, a space, a
// leading - or digit, a quote, a $), a name past nft's bound, a table
// object that is not exactly family and table, written so, and a value
// other than the one sshd and audit take. Planted breaks: the family not
// checked; nftName taking ;; the strict decode of the table dropped, so a
// member in another case is read; the sshd value not checked.
func TestAToolObjectThePluginWouldNotSendIsRefused(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		`{"host":"nas1","nftables":{"family":"inet6","table":"x"}}`:                               `nftables family "inet6" is none of ip, ip6, inet, arp, bridge, netdev`,
		`{"host":"nas1","nftables":{"family":"","table":"x"}}`:                                    "is none of ip",
		`{"host":"nas1","nftables":{"table":"x"}}`:                                                "is none of ip",
		`{"host":"nas1","nftables":{"family":"inet","table":""}}`:                                 `nftables table "" is no table name nft takes as a word`,
		`{"host":"nas1","nftables":{"family":"inet"}}`:                                            "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"x;flush ruleset"}}`:                  "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"x#y"}}`:                              "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"x y"}}`:                              "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"-x"}}`:                               "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"1x"}}`:                               "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"x'y"}}`:                              "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"$(id)"}}`:                            "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"a.b"}}`:                              "is no table name",
		`{"host":"nas1","nftables":{"family":"inet","table":"` + strings.Repeat("a", 256) + `"}}`: "at most 255",
		`{"host":"nas1","nftables":{"family":"inet","table":"x","chain":"y"}}`:                    `unknown field "chain"`,
		`{"host":"nas1","nftables":{"family":"inet","Table":"x"}}`:                                `the member "Table" must be written "table"`,
		`{"host":"nas1","nftables":{"family":"inet","table":"x","table":"y;z"}}`:                  `the member "table" is written twice`,
		`{"host":"nas1","nftables":"inet crowdsec"}`:                                              "nftables names a table as {family: inet, table: crowdsec}",
		`{"host":"nas1","nftables":{"family":"inet","table":"x"},"file":"/etc/a"}`:                "exactly one of file",
		`{"host":"nas1","sshd":"T"}`:                                                              `sshd "T" is not effective, the one value sshd takes`,
		`{"host":"nas1","sshd":"effective","audit":"rules"}`:                                      "exactly one of file",
		`{"host":"nas1","audit":"-D"}`:                                                            `audit "-D" is not rules, the one value audit takes`,
		`{"host":"ALL@nas1","audit":"rules","sudo":true}`:                                         "the sudoers line for the user ALL grants every user of the host",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	if _, err := ParseSpec([]byte(`{"host":"nas1","nftables":null}`)); err == nil || !strings.Contains(err.Error(), "null") {
		t.Errorf("nftables of null: %v, want it refused", err)
	}
}

// What a tool's command writes is replied only once it is what the tool
// writes: for nft one JSON document holding the table asked for and no
// other, for sshd -T lines of a keyword and its value, and for auditctl
// -l lines of rules, or No rules, which is no bytes. Anything else is an
// error, an empty answer above all, never a file a rule allowing an empty
// value would pass on; and an answer without the script's mark, or with a
// mark that does not go with what follows, is not the script's. Planted
// breaks: nftReply taking a list without the table; nftReply taking
// another table; the second-document check dropped; sshdReply taking an
// empty answer; everyLine passing over its lines; No rules replied as a
// line; toolMark taking a relative program path.
func TestAToolAnswerOutOfShapeIsAnError(t *testing.T) {
	nft := `{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"}}`
	sshd := `{"host":"nas1","sshd":"effective"}`
	audit := `{"host":"nas1","audit":"rules"}`
	run := mark + "run /usr/sbin/x\n"
	for _, c := range []struct{ spec, out, want string }{
		{nft, run + toolFixture(t, "nft-crowdsec.json"), ""},
		{nft, run, "wrote no JSON document of nftables"},
		{nft, run + `{"nftables": []}`, `wrote the tables [], where the table asked for is inet crowdsec alone`},
		{nft, run + `{"nftables": null}`, "where the table asked for is inet crowdsec alone"},
		{nft, run + `{"nftables": [{"table": {"family": "ip", "name": "crowdsec"}}]}`, `the tables ["ip crowdsec"]`},
		{nft, run + `{"nftables": [{"table": {"family": "inet", "name": "crowdsec"}}, {"table": {"family": "inet", "name": "crowdsec"}}]}`, "the tables"},
		{nft, run + `{"nftables": [{"table": {"family": "inet", "name": "crowdsec"}}]} {}`, "more than one JSON document"},
		{nft, run + `{"nftables": [{"table": {"family": "inet", "name": "crowdsec"}}], "x": 1}`, `unknown field "x"`},
		{nft, run + `{"nftables": [{"table": "inet crowdsec"}]}`, "a table that is no family and name"},
		{sshd, run + toolFixture(t, "sshd-T.txt"), ""},
		{sshd, run, "wrote nothing, where it writes every setting"},
		{sshd, run + "port 22\npermitrootlogin no", "a last line with no line break"},
		{sshd, run + "port 22\nPermitRootLogin yes\n", `"PermitRootLogin yes", which is not a keyword and its value`},
		{sshd, run + "port 22\n\n", `"", which is not a keyword and its value`},
		{audit, run + toolFixture(t, "auditctl-l.txt"), ""},
		{audit, run + noAuditRules, ""},
		{audit, run, "wrote nothing, where it writes No rules for none"},
		{audit, run + "No rules", "a last line with no line break"},
		{audit, run + "No rules\n-w /etc/shadow -p wa\n", `"No rules", which is not a rule`},
		{audit, run + "-w /etc/shadow -p wa\nwarning: x\n", `"warning: x", which is not a rule`},
		{audit, mark + "run usr/sbin/auditctl\n-w /etc/shadow -p wa\n", "answered without the read script's mark"},
		{audit, mark + "notinstalled /usr/sbin/auditctl\n", "answered without the read script's mark"},
		{audit, mark + "needroot /usr/sbin/auditctl\n-a\n", "answered without the read script's mark"},
		{audit, mark + "read /usr/sbin/auditctl\n-a\n", "answered without the read script's mark"},
		{audit, "Welcome to nas1\n-w /etc/shadow -p wa\n", "answered without the read script's mark"},
	} {
		fakeSSH(t, "printf %s "+quote(c.out))
		r := readReply(t, c.spec, 1<<20)
		switch {
		case c.want == "" && (r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != strings.TrimPrefix(strings.TrimPrefix(c.out, run), noAuditRules)):
			t.Errorf("%s answered %q: replied %+v, want what it wrote", c.spec, c.out, r)
		case c.want != "" && (r.Error == nil || !strings.Contains(*r.Error, c.want)):
			t.Errorf("%s answered %q: replied %+v, want an error naming %q", c.spec, c.out, r, c.want)
		}
	}
}

// A tool's answer and its path come to at most max_bytes, whatever room
// the bound leaves for the script's longest mark; a command that fails
// before the script writes its mark is an error with its status. Planted
// breaks: toolRan not holding the answer to r.limit; toolAnswer reading an
// unmarked failure as unmarked.
func TestAToolAnswerPastMaxBytesIsAnError(t *testing.T) {
	fakeSSH(t, "printf %s "+quote(mark+"run /usr/sbin/auditctl\n-w /etc/shadow -p wa\n"))
	if r := readReply(t, `{"host":"nas1","audit":"rules"}`, int64(len("audit/rules-w /etc/shadow -p wa\n"))); r.Error != nil || len(r.Files) != 1 {
		t.Errorf("an answer of max_bytes with its path: replied %+v, want it read", r)
	}
	if r := readReply(t, `{"host":"nas1","audit":"rules"}`, int64(len("audit/rules-w /etc/shadow -p wa\n"))-1); r.Error == nil || !strings.Contains(*r.Error, "auditctl -l on nas1 holds more than max_bytes") {
		t.Errorf("an answer a byte past max_bytes: replied %+v, want an error", r)
	}
	for out, status := range map[string]string{"": "2", mark + "bogus\n": "3"} {
		fakeSSH(t, "printf %s "+quote(out)+"; echo 'sh: 1: cannot fork' >&2; exit "+status)
		if r := readReply(t, `{"host":"nas1","audit":"rules"}`, 1<<20); r.Error == nil || *r.Error != "reading auditctl -l on nas1 failed with status "+status+": sh: 1: cannot fork" {
			t.Errorf("a failure after %q: replied %+v", out, r)
		}
	}
}

// A spec request takes each tool read with sudo and declares its command
// as the root read errata.lock records; without sudo it declares none.
// nftables replies JSON, so it goes with json and exists alone, and
// exists reads whether the table is there; sshd and audit always reply,
// so exists is refused, naming the reader to use. Planted breaks: root
// naming the file for a tool; nftables left out of document; the sshd
// and audit refusal dropped, so exists reads them as true.
func TestASpecRequestDeclaresAToolsCommandAsItsRootRead(t *testing.T) {
	var reply wire.SpecReply
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"json","object":{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"},"sudo":true}},` +
		`{"reader":"etc","object":{"host":"admin@nas1","sshd":"effective","sudo":true}},` +
		`{"reader":"regex","object":{"host":"admin@nas1","audit":"rules","sudo":true}},` +
		`{"reader":"exists","object":{"host":"root@nas1","nftables":{"family":"ip","table":"filter"}}},` +
		`{"reader":"regex","object":{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"}}},` +
		`{"reader":"exists","object":{"host":"nas1","sshd":"effective"}},` +
		`{"reader":"exists","object":{"host":"nas1","audit":"rules","sudo":true}}]}`
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"=nft -j list table inet crowdsec",
		"=sshd -T",
		"=auditctl -l",
		"=",
		"nftables inet crowdsec replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: 'nftables[*].chain.hook'}, or with exists",
		"sshd always replies what sshd -T writes while it runs, which exists would read as true whatever it holds; read it with regex, such as regex: {pattern: '^permitrootlogin (.+)$'}",
		"audit always replies what auditctl -l writes while it runs, which exists would read as true whatever it holds; read it with regex",
	}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		root, isRoot := strings.CutPrefix(w, "=")
		switch {
		case isRoot && root == "" && (r.Error != nil || r.Root == nil || len(r.Root) != 0):
			t.Errorf("entry %d: %+v, want root []", i, r)
		case isRoot && root != "" && (r.Error != nil || !slices.Equal(r.Root, []string{root})):
			t.Errorf("entry %d: %+v, want root [%s]", i, r, root)
		case !isRoot && (r.Error == nil || !strings.HasPrefix(*r.Error, w)):
			t.Errorf("entry %d: %+v, want the error %q", i, r, w)
		}
	}
}

// A program the script would run as root through sudo, or name in a
// sudoers line, is refused unless it and every directory up to / are
// root's alone, after the path is resolved: one only the ssh user's PATH
// holds in a directory others or the group may write, a link from the
// system's directories into one, a program whose owner is not root, and a
// program group may write. The rule is unknown, naming the path and why,
// and no sudoers line is given; sudo never runs. Planted breaks: each half
// of the mode pattern dropped; the owner not compared; readlink -f left
// out; the walk stopping at the program; the walk starting above it; the
// unsafe mark read as unmarked.
func TestAProgramThatIsNotRootsAloneNeverRunsAsRoot(t *testing.T) {
	other := strconv.Itoa(os.Getuid() + 1)
	for _, c := range []struct {
		name, owner, sudo string
		place             func(h toolHost) string
	}{
		{"others may write the user's PATH", "", `,"sudo":true`, func(h toolHost) string {
			h.tool(h.user, "auditctl", "auditctl-l.txt", "", 0)
			chmod(h.t, h.user, 0o757)
			return h.user
		}},
		{"group may write the user's PATH", "", "", func(h toolHost) string {
			h.tool(h.user, "auditctl", "auditctl-l.txt", "", 0)
			chmod(h.t, h.user, 0o775)
			return h.user
		}},
		{"a link into it", "", `,"sudo":true`, func(h toolHost) string {
			h.tool(h.user, "auditctl", "auditctl-l.txt", "", 0)
			if err := os.Symlink(filepath.Join(h.user, "auditctl"), filepath.Join(h.sys, "auditctl")); err != nil {
				h.t.Fatal(err)
			}
			chmod(h.t, h.user, 0o757)
			return h.user
		}},
		{"another owner", other, `,"sudo":true`, func(h toolHost) string {
			h.tool(h.sys, "auditctl", "auditctl-l.txt", "", 0)
			return filepath.Join(h.sys, "auditctl")
		}},
		{"a program group may write", "", `,"sudo":true`, func(h toolHost) string {
			h.tool(h.sys, "auditctl", "auditctl-l.txt", "", 0)
			chmod(h.t, filepath.Join(h.sys, "auditctl"), 0o775)
			return filepath.Join(h.sys, "auditctl")
		}},
	} {
		owner := c.owner
		if owner == "" {
			owner = strconv.Itoa(os.Getuid())
		}
		h := newToolHostOwnedBy(t, "1000", owner)
		sudo := h.tool(h.sys, "sudo", "", "", 0)
		bad := c.place(h)
		r := readReply(t, `{"host":"admin@nas1","audit":"rules"`+c.sudo+`}`, 1<<20)
		if want := "auditctl -l needs root, and on admin@nas1 the auditctl it would run is not root's alone: " + bad + ", on its path"; r.Error == nil || r.Gap != nil || !strings.HasPrefix(*r.Error, want) || strings.Contains(*r.Error, "NOPASSWD") {
			t.Errorf("%s: replied %+v, want an error naming %q", c.name, r, want)
		}
		if logged(t, sudo) != nil {
			t.Errorf("%s: sudo ran", c.name)
		}
	}
}

// chmod sets the mode of path, which umask does not narrow.
func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// A tool's command that exits 255, as sshd -T does on any error in its
// config, is the tool's failure, not ssh's: the rule is unknown with the
// tool's message, never skipped as a host ssh cannot reach, whatever that
// message says, as the ssh user who is root and through sudo alike. A run
// that fails with 255 after a mark line the script does not write is an
// error too. Planted breaks: toolOutcome handing a status of 255 to
// outcome; toolAnswer reading a failure after an unknown mark as ssh's;
// toolFailed's message for no stderr naming ssh.
func TestAToolThatExits255IsUnknownNeverAHostSshCannotReach(t *testing.T) {
	for _, stderr := range []string{
		"/etc/ssh/sshd_config.d/x.conf: Permission denied",
		"/etc/ssh/sshd_config.d/x.conf: line 6: Bad configuration option: Bogus",
		"Connection refused",
		"",
	} {
		for uid, sudo := range map[string]string{"0": "", "1000": `,"sudo":true`} {
			h := newToolHost(t, uid)
			h.program(h.sys, "sudo", grants)
			h.program(h.sys, "sshd", "echo "+quote(stderr)+" >&2; exit 255")
			r := readReply(t, `{"host":"admin@nas1","sshd":"effective"`+sudo+`}`, 1<<20)
			want := "sshd -T on admin@nas1 failed with status 255: " + stderr
			if stderr == "" {
				want = "sshd -T on admin@nas1 failed with status 255 and wrote nothing on stderr"
			}
			if r.Error == nil || r.Gap != nil || *r.Error != want {
				t.Errorf("sshd writing %q as uid %s: replied %+v, want the error %q", stderr, uid, r, want)
			}
		}
	}
	fakeSSH(t, "printf %s "+quote(mark+"ru")+"; echo 'Connection refused' >&2; exit 255")
	if r := readReply(t, `{"host":"nas1","sshd":"effective"}`, 1<<20); r.Error == nil || r.Gap != nil || *r.Error != "reading sshd -T on nas1 failed with status 255: Connection refused" {
		t.Errorf("a failure of 255 after a part of a mark: replied %+v", r)
	}
}

// auditctl -l that writes nothing, where auditing is off in the kernel or
// the host's namespace, is unknown with what auditctl said on stderr.
// Planted break: toolRan's error leaving out the stderr.
func TestAToolThatWritesNothingSaysWhy(t *testing.T) {
	h := newToolHost(t, "0")
	h.tool(h.sys, "auditctl", "", "The audit system is disabled\n", 0)
	r := readReply(t, `{"host":"root@nas1","audit":"rules"}`, 1<<20)
	if want := "auditctl -l on root@nas1 wrote nothing, where it writes No rules for none: The audit system is disabled"; r.Error == nil || *r.Error != want {
		t.Errorf("replied %+v, want the error %q", r, want)
	}
}

// A program the script finds on the ssh user's PATH that resolves to one
// of another name, such as a link ~/bin/auditctl to bash, never runs as
// root and is named in no sudoers line, through sudo or without it, though
// every directory on the way to it is root's alone. A needroot or sudo
// or denied mark that names such a program, which the script never writes, is an
// error too, never a gap with a sudoers line. Planted breaks: the
// script's name check dropped; the renamed mark read as unmarked; the
// plugin's check of the mark's name dropped, for sudo and for denied.
func TestAProgramOfAnotherNameNeverRunsAsRoot(t *testing.T) {
	for _, sudo := range []string{"", `,"sudo":true`} {
		h := newToolHost(t, "1000")
		ran := h.tool(h.sys, "sudo", "", "", 0)
		other := t.TempDir()
		chmod(t, other, 0o755)
		bash := h.tool(other, "bash", "auditctl-l.txt", "", 0)
		if err := os.Symlink(filepath.Join(other, "bash"), filepath.Join(h.user, "auditctl")); err != nil {
			t.Fatal(err)
		}
		r := readReply(t, `{"host":"admin@nas1","audit":"rules"`+sudo+`}`, 1<<20)
		if want := "auditctl -l needs root, and on admin@nas1 the auditctl it finds resolves to " + filepath.Join(other, "bash") + ", a program of another name"; r.Error == nil || r.Gap != nil || !strings.HasPrefix(*r.Error, want) || strings.Contains(*r.Error, "NOPASSWD") {
			t.Errorf("a link to bash%s: replied %+v, want an error naming %q", sudo, r, want)
		}
		if logged(t, ran) != nil || logged(t, bash) != nil {
			t.Errorf("a link to bash%s: sudo or bash ran", sudo)
		}
	}
	for _, host := range []string{
		"echo " + mark + "needroot /usr/bin/bash",
		"echo " + mark + "sudo /usr/bin/bash; echo 'sudo: a password is required' >&2; exit 1",
		"echo " + mark + "denied /usr/bin/bash; echo 'sudo: a password is required' >&2; exit 1",
	} {
		fakeSSH(t, host)
		r := readReply(t, `{"host":"admin@nas1","audit":"rules","sudo":true}`, 1<<20)
		if r.Error == nil || r.Gap != nil || !strings.Contains(*r.Error, "names /usr/bin/bash, which is not auditctl") {
			t.Errorf("a host that answers %q: replied %+v, want an error", host, r)
		}
	}
}

// Through sudo, the script runs the path it checked: the program a link on
// the ssh user's PATH resolves to, never the link, whose directory another
// run could change between the check and sudo. Planted break: sudo handed
// the path command -v found.
func TestSudoRunsThePathTheScriptChecked(t *testing.T) {
	h := newToolHost(t, "1000")
	sudo := filepath.Join(t.TempDir(), "sudo-args")
	h.program(h.sys, "sudo", "printf '%s\\0' \"$@\" > "+quote(sudo)+"\n"+grants)
	safe := t.TempDir()
	chmod(t, safe, 0o755)
	h.tool(safe, "auditctl", "auditctl-l.txt", "", 0)
	if err := os.Symlink(filepath.Join(safe, "auditctl"), filepath.Join(h.user, "auditctl")); err != nil {
		t.Fatal(err)
	}
	r := readReply(t, `{"host":"admin@nas1","audit":"rules","sudo":true}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 {
		t.Errorf("replied %+v", r)
	}
	if got, want := logged(t, sudo), []string{"-n", "-u", "root", filepath.Join(safe, "auditctl"), "-l"}; !slices.Equal(got, want) {
		t.Errorf("sudo ran with %q, want %q", got, want)
	}
}

// A program found by a relative entry of the ssh user's PATH, such as .,
// is the program in the directory the script runs in, the ssh user's
// home, not one the host lacks: a root ssh user runs it, and sudo runs it
// by its absolute path once the script's checks pass. Planted break: a
// relative path read as notinstalled.
func TestAProgramOnARelativePathEntryIsRead(t *testing.T) {
	for uid, sudo := range map[string]string{"0": "", "1000": `,"sudo":true`} {
		h := newToolHostOn(t, uid, strconv.Itoa(os.Getuid()), true)
		h.program(h.sys, "sudo", grants)
		tool := h.tool(h.user, "auditctl", "auditctl-l.txt", "", 0)
		r := readReply(t, `{"host":"admin@nas1","audit":"rules"`+sudo+`}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != toolFixture(t, "auditctl-l.txt") {
			t.Errorf("uid %s%s: replied %+v", uid, sudo, r)
		}
		if got := logged(t, tool); !slices.Equal(got, []string{"-l"}) {
			t.Errorf("uid %s%s: auditctl ran with %q", uid, sudo, got)
		}
	}
}
