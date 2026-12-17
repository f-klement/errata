package baremetal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeSudo is a sudo the remote command finds first on PATH, for a fake
// ssh that runs it here: a shell script that records its arguments, each
// ended by a NUL, and then runs body. It returns the fake ssh's body,
// thisHost with the fake's directory first on PATH, and the log.
func fakeSudo(t *testing.T, body string) (sshBody, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "sudo-args")
	text := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + quote(log) + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + quote(dir) + ":$PATH; export PATH; " + thisHost, log
}

// sudoArgs are the arguments the fake sudo at log was run with, or nil
// when it never ran.
func sudoArgs(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

// grants is a fake sudo's body that runs what it was asked to, past -n
// -u root, as a sudo whose sudoers rule grants it as root does, and asked
// with -l -u root whether it would, writes the command on stdout and exits
// 0, as sudo 1.9 does. Without -u root it answers as sudo 1.9.16p2 and
// 1.9.13p3 do where sudoers sets runas_default to another user and grants
// the command as root alone (measured): a password is required, status 1.
const grants = `[ "$1" = -n ] || exit 9; shift; l=; if [ "$1" = -l ]; then l=1; shift; fi; ` +
	`if [ "$1" != -u ] || [ "$2" != root ]; then echo "sudo: a password is required" >&2; exit 1; fi; shift 2; ` +
	`if [ -n "$l" ]; then echo "$*"; exit 0; fi; exec "$@"`

// runasDefault is a fake sudo's body for a host whose sudoers sets
// runas_default=nobody and grants the command as root and as nobody alike:
// without -u, sudo runs it as nobody, status 0 (sudo 1.9.16p2 and
// 1.9.13p3, measured). The command finds the user it runs as in RUNAS, and
// cat run as nobody is refused as it is on a root-only file.
const runasDefault = `[ "$1" = -n ] || exit 9; shift; l=; if [ "$1" = -l ]; then l=1; shift; fi; ` +
	`u=nobody; if [ "$1" = -u ]; then u=$2; shift 2; fi; if [ -n "$l" ]; then echo "$*"; exit 0; fi; ` +
	`if [ "$u" != root ] && [ "$1" = cat ]; then echo "cat: $3: Permission denied" >&2; exit 1; fi; ` +
	`RUNAS=$u; export RUNAS; exec "$@"`

// secretFile is a file of the test's own, holding text, for a read
// through sudo.
func secretFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A file with sudo: true is read on the host by exactly sudo -n -u root
// cat -- <path>, the path as the config wrote it, and its bytes come back under
// the path as a file read without sudo does. The script asks for sudo by
// its mode, quoted as the path is. Planted breaks: the script running sudo
// cat without -n; the -- dropped; the reply taking the file mark for a
// read through sudo.
func TestASudoReadRunsExactlySudoNCatOnThePath(t *testing.T) {
	body, log := fakeSudo(t, grants)
	f := fakeSSH(t, body)
	path := secretFile(t, "root:*:20000:0:99999:7:::\n")
	r := readReply(t, `{"host":"admin@nas1","file":"`+path+`","sudo":true}`, 1<<20)
	if len(r.Files) != 1 || r.Files[0].Path != strings.TrimPrefix(path, "/") || string(r.Files[0].Data) != "root:*:20000:0:99999:7:::\n" {
		t.Errorf("a read through sudo replied %+v", r)
	}
	if got, want := sudoArgs(t, log), []string{"-n", "-u", "root", "cat", "--", path}; !slices.Equal(got, want) {
		t.Errorf("sudo ran with %q, want %q", got, want)
	}
	if args := f.args(); args[len(args)-1] != "sh -c '"+script+"' sh 'sudo' '"+path+"'" {
		t.Errorf("ssh sent %q", args[len(args)-1])
	}
}

// A path without sudo: true never goes through sudo, whether it is read,
// stat'ed, a sysctl or a kernel file, and sudo: false is no sudo. Planted
// break: mode giving sudo for every file.
func TestAPathWithoutSudoNeverGoesThroughSudo(t *testing.T) {
	body, log := fakeSudo(t, grants)
	fakeSSH(t, body)
	path := secretFile(t, "x")
	for _, spec := range []string{
		fileSpec(path),
		`{"host":"nas1","file":"` + path + `","sudo":false}`,
		`{"host":"nas1","stat":"` + path + `"}`,
		`{"host":"nas1","sysctl":"kernel.ostype"}`,
		`{"host":"nas1","kernel":"cmdline"}`,
	} {
		readReply(t, spec, 1<<20)
		if got := sudoArgs(t, log); got != nil {
			t.Errorf("a read of %s ran sudo with %q", spec, got)
		}
	}
}

// sudo goes with file and the tool reads alone: with stat, sysctl or
// kernel it is refused before ssh starts, since the plugin would run
// another command than cat or read a path the config does not write. A sudo of another type than
// a boolean is refused by the strict decode. A file with , or : is
// refused with sudo, since the gap's sudoers line would grant
// /root/x,/bin/sh as two commands, the second a root shell (#342).
//
// sudo written in another case is refused, never read: encoding/json
// alone would match SUDO to Spec.Sudo and keep the last, so an object a
// review reads as sudo: false would be read, and declared, as root
// (#342). Planted breaks: checkSudo not called; checkSudo
// taking , and :; the strict decode taking a member in another case.
func TestSudoGoesWithFileAndToolsAlone(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		`{"host":"nas1","stat":"/etc/shadow","sudo":true}`:             "sudo reads a file as root through sudo -n -u root cat, or runs a tool read's command through sudo -n -u root, so it goes with those alone",
		`{"host":"nas1","sysctl":"kernel.cad_pid","sudo":true}`:        "so it goes with those alone",
		`{"host":"nas1","kernel":"cmdline","sudo":true}`:               "so it goes with those alone",
		`{"host":"nas1","file":"/etc/shadow","sudo":"yes"}`:            "sudo",
		`{"host":"nas1","file":"/etc/shadow","sudo":true,"Sudo":1}`:    `the member "Sudo" must be written "sudo"`,
		`{"host":"nas1","file":"/etc/hosts","sudo":false,"SUDO":true}`: `the member "SUDO" must be written "sudo"`,
		`{"host":"admin@nas1","file":"/root/x,/bin/sh","sudo":true}`:   `file "/root/x,/bin/sh" holds , or :, which sudoers reads as syntax`,
		`{"host":"admin@nas1","file":"/root/a:b","sudo":true}`:         `file "/root/a:b" holds , or :, which sudoers reads as syntax`,
		`{"host":"ALL@nas1","file":"/etc/shadow","sudo":true}`:         "the sudoers line for the user ALL grants every user of the host",
		`{"host":"ssh://ALL@nas1","file":"/etc/shadow","sudo":true}`:   "the sudoers line for the user ALL grants every user of the host",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
}

// A sudo that would ask for a password, or whose sudoers rules do not
// grant the command, is a gap that names the sudoers line granting it,
// never a file: not even what the sudo wrote on stdout before it failed.
// A host with no sudo is a gap too. Planted breaks: sudoFailure not
// called, so the run is an error with its status; the sudo mark's answer
// taken whatever the status; the user left out of the line.
func TestASudoRefusalIsAGapNamingTheSudoersLine(t *testing.T) {
	path := secretFile(t, "x")
	for host, c := range map[string]struct{ body, user string }{
		"admin@nas1":          {`echo "sudo: a password is required" >&2; exit 1`, "admin"},
		"ssh://ops@nas1:2222": {`printf 'half'; echo "Sorry, user ops is not allowed to execute '/usr/bin/cat -- x' as root on nas1." >&2; exit 1`, "ops"},
		"nas1":                {`echo "sh: 1: sudo: not found" >&2; exit 127`, "<ssh user>"},
	} {
		body, _ := fakeSudo(t, c.body)
		fakeSSH(t, body)
		r := readReply(t, `{"host":"`+host+`","file":"`+path+`","sudo":true}`, 1<<20)
		line := c.user + " ALL=(root) NOPASSWD: /usr/bin/cat -- " + path + ", with cat written where the host has it, which command -v cat prints there, such as /bin/cat on Alpine"
		if r.Gap == nil || !strings.HasPrefix(*r.Gap, "sudo on "+host+" did not run cat -- "+path+" without a password: ") || !strings.HasSuffix(*r.Gap, "; the sudoers line that grants it is "+line) || r.Files != nil {
			t.Errorf("a refused sudo on %s replied %+v, want a gap naming %q", host, r, line)
		}
	}
}

// A read through sudo that fails before the script's sudo mark, such as
// a forced command or a login shell that exits 1 before the script runs,
// is an error with its status: sudo never ran, so no sudoers line is
// missing, and it is no gap (#342). Planted break: failed taking every
// nonzero exit of a read through sudo as sudo's.
func TestASudoReadThatFailsBeforeTheMarkIsAnError(t *testing.T) {
	fakeSSH(t, `echo "This account is restricted." >&2; exit 1`)
	r := readReply(t, `{"host":"nas1","file":"/etc/shadow","sudo":true}`, 1<<20)
	if r.Error == nil || !strings.HasPrefix(*r.Error, "reading /etc/shadow on nas1 failed with status 1") || r.Gap != nil || r.Files != nil {
		t.Errorf("a read through sudo that failed before the mark replied %+v, want an error with its status", r)
	}
}

// cat run through sudo that fails is an error, whose message is cat's:
// sudo ran it, so no sudoers line is missing, and the file it could not
// read is no file and no value. Planted break: sudoFailure giving a gap
// for every failure.
func TestACatThatFailsThroughSudoIsAnError(t *testing.T) {
	body, _ := fakeSudo(t, `echo "cat: $6: No such file or directory" >&2; exit 1`)
	fakeSSH(t, body)
	path := secretFile(t, "x")
	r := readReply(t, `{"host":"nas1","file":"`+path+`","sudo":true}`, 1<<20)
	if r.Error == nil || *r.Error != "sudo -n -u root cat -- "+path+" on nas1 failed: cat: "+path+": No such file or directory" || r.Files != nil {
		t.Errorf("a failed cat through sudo replied %+v", r)
	}
}

// A read through sudo takes only the sudo mark: an answer that opens on
// the file mark, which the script writes for a read without sudo alone,
// is not the script's answer to it, and a read without sudo takes no
// sudo mark. Planted break: answer taking either mark for either read.
func TestAReadTakesOnlyItsOwnMark(t *testing.T) {
	fakeSSH(t, `printf 'errata-baremetal:file\nx'`)
	if r := readReply(t, `{"host":"nas1","file":"/etc/shadow","sudo":true}`, 1<<20); r.Error == nil || !strings.Contains(*r.Error, "without the read script's mark") {
		t.Errorf("a read through sudo took the file mark: %+v", r)
	}
	fakeSSH(t, `printf 'errata-baremetal:sudo\nx'`)
	if r := readReply(t, fileSpec("/etc/shadow"), 1<<20); r.Error == nil || !strings.Contains(*r.Error, "without the read script's mark") {
		t.Errorf("a read without sudo took the sudo mark: %+v", r)
	}
}

// A file under a directory the ssh user may not search is read through
// sudo: the user cannot tell whether it is there, and root can. A file
// the user finds missing is no file, and sudo never runs. root searches
// every directory, so the test needs another user, and a runner pod's
// root skips it. Planted breaks, by hand as a user: the walk's sudo left
// out, so the read is a gap; the walk's sudo running before missing.
func TestASudoReadPassesADirectoryTheUserMayNotSearch(t *testing.T) {
	body, log := fakeSudo(t, grants)
	fakeSSH(t, body)
	dir := t.TempDir()
	if r := readReply(t, `{"host":"nas1","file":"`+filepath.Join(dir, "none")+`","sudo":true}`, 1<<20); r.Files == nil || len(r.Files) != 0 || sudoArgs(t, log) != nil {
		t.Errorf("a missing file through sudo replied %+v, sudo ran with %q; want no file and no sudo", r, sudoArgs(t, log))
	}
	if os.Geteuid() == 0 {
		t.Skip("root searches every directory")
	}
	closed := filepath.Join(dir, "closed")
	path := filepath.Join(closed, "f")
	if err := os.MkdirAll(closed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	r := readReply(t, `{"host":"nas1","file":"`+path+`","sudo":true}`, 1<<20)
	if got := sudoArgs(t, log); !slices.Equal(got, []string{"-n", "-u", "root", "cat", "--", path}) {
		t.Errorf("sudo ran with %q, reply %+v", got, r)
	}
}

// A read as root runs as root even where sudoers sets runas_default to
// another user, since the script names root with -u for sudo -l and for
// the run alike. There, sudo without -u runs needrestart as nobody, which
// writes its version line alone and exits 0: the same answer as root's on
// a host with nothing to restart, so no_stale_libraries would hold on a
// host that needs restarts. cat run as nobody is refused a root-only file.
// Planted breaks: the tool script's run without -u root; the file
// script's cat without -u root.
func TestARootReadNeverRunsAsTheRunasDefaultUser(t *testing.T) {
	h := newToolHost(t, "1000")
	h.program(h.sys, "sudo", runasDefault)
	h.program(h.sys, "needrestart", `if [ "$RUNAS" = root ]; then /bin/cat `+quote(filepath.Join(fixtureDir(t), "needrestart-b.txt"))+`; else echo "NEEDRESTART-VER: 3.11"; fi`)
	r := readReply(t, `{"host":"admin@nas1","needrestart":"services","sudo":true}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != toolFixture(t, "needrestart-b.txt") {
		t.Errorf("needrestart through a sudo whose runas_default is nobody replied %+v, want root's answer", r)
	}
	body, _ := fakeSudo(t, runasDefault)
	fakeSSH(t, body)
	path := secretFile(t, "root:*:20000:0:99999:7:::\n")
	r = readReply(t, `{"host":"admin@nas1","file":"`+path+`","sudo":true}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != "root:*:20000:0:99999:7:::\n" {
		t.Errorf("a file through a sudo whose runas_default is nobody replied %+v, want root's read", r)
	}
}
