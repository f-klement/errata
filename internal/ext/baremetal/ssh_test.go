package baremetal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fake is an ssh the tests run in place of the system's: a shell script
// that records its arguments and then runs body.
type fake struct {
	t   *testing.T
	log string
}

// fakeSSH puts a fake ssh in place for the test, which records its
// arguments, each ended by a NUL, and then runs body, a shell script.
func fakeSSH(t *testing.T, body string) fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	exe := filepath.Join(dir, "ssh")
	text := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + quote(log) + "\n" + body + "\n"
	if err := os.WriteFile(exe, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	old := sshProgram
	sshProgram = exe
	t.Cleanup(func() { sshProgram = old })
	return fake{t: t, log: log}
}

// thisHost is a fake ssh's body that runs the remote command here, as the
// host's shell would: it passes over the options and the destination and
// hands the rest, joined by spaces as ssh joins it, to sh.
const thisHost = `while [ "$1" != -- ]; do shift; done; shift; shift; exec /bin/sh -c "$*"`

// ran reports whether the fake ran.
func (f fake) ran() bool {
	_, err := os.Stat(f.log)
	return err == nil
}

// args are the arguments the fake was run with.
func (f fake) args() []string {
	f.t.Helper()
	data, err := os.ReadFile(f.log)
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

// spec is a read's spec of path on nas1, as JSON.
func fileSpec(path string) string { return `{"host":"nas1","file":"` + path + `"}` }

// The plugin runs ssh with the options that hold whatever the user's
// config says, a connect timeout of a fifth of the read's, ends the
// options before the destination, and sends the fixed script with the
// mode and the path as its quoted arguments. Planted breaks: -- left out;
// StrictHostKeyChecking=accept-new; the connect timeout a half.
func TestSSHIsRunWithTheOptionsThatHoldAndTheQuotedCommand(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	readReply(t, `{"host":"admin@nas1","kernel":"cmdline"}`, 1<<20)
	want := []string{"-T", "-a", "-x", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=10", "--", "admin@nas1", "sh -c '" + script + "' sh 'read' '/proc/cmdline'"}
	if got := f.args(); !slices.Equal(got, want) {
		t.Errorf("ssh ran with\n%q\nwant\n%q", got, want)
	}
}

// A file the host's shell reads through the fixed script comes back under
// its path without the leading /, byte for byte; so do /proc/cmdline and
// an effective sysctl, read here as a host would read them. Planted
// breaks: the reply's path keeping its leading /; the script's $1 not
// quoted, so a path of a , or a + is read as it is anyway, but /proc/sys's
// value is cut at a space.
func TestAFileIsReadThroughTheHostsShell(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	path := filepath.Join(dir, "a+b,c.conf")
	if err := os.WriteFile(path, []byte("options zfs zfs_arc_max=1\n\x00\xff"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := readReply(t, fileSpec(path), 1<<20)
	if len(r.Files) != 1 || r.Files[0].Path != strings.TrimPrefix(path, "/") || string(r.Files[0].Data) != "options zfs zfs_arc_max=1\n\x00\xff" {
		t.Errorf("reply = %+v", r)
	}
	if runtime.GOOS != "linux" {
		return
	}
	for spec, file := range map[string]string{`{"host":"nas1","kernel":"cmdline"}`: "/proc/cmdline", `{"host":"nas1","sysctl":"kernel.ostype"}`: "/proc/sys/kernel/ostype"} {
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		r := readReply(t, spec, 1<<20)
		if len(r.Files) != 1 || r.Files[0].Path != file[1:] || string(r.Files[0].Data) != string(want) {
			t.Errorf("a read of %s replied %+v, want %s holding %q", spec, r, file[1:], want)
		}
	}
}

// Nothing at the path is a reply of no file, which exists reads as false
// (ADR 0006): no name there, a name on the way that is a file, and a link
// that dangles. A directory at the path, and anything else that is no
// regular file, is an error. Planted breaks: the -f test removed, so cat
// fails on the directory with its own status; exitMissing replied as an
// error.
func TestNothingAtThePathIsNoFileAndADirectoryIsAnError(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "none"), filepath.Join(file, "x"), filepath.Join(dir, "dangling"), filepath.Join(dir, "no", "such", "dir")} {
		r := readReply(t, fileSpec(p), 1<<20)
		if r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
			t.Errorf("a read of %s replied %+v, want no file", p, r)
		}
	}
	r := readReply(t, fileSpec(dir), 1<<20)
	if r.Error == nil || !strings.Contains(*r.Error, dir+" on nas1 is not a regular file") {
		t.Errorf("a read of a directory replied %+v, want an error", r)
	}
}

// A link that leads to a link that dangles is nothing there, as the
// kernel reads it, and so is a relative link that dangles; a loop of
// links, at the path or on the way to it, is an error, since exists reads
// a loop as unknown (ADR 0006), where test -e reads it as nothing there.
// Planted breaks: the walk's bound of 40 links read as nothing there; a
// relative link's target read from / rather than from its directory.
func TestALoopOfLinksIsAnErrorAndAChainThatDanglesIsNoFile(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	for link, to := range map[string]string{
		"loop1": "loop2", "loop2": filepath.Join(dir, "loop1"), "self": "self",
		"chain": "dangling", "dangling": filepath.Join(dir, "gone"), "up": "../" + filepath.Base(dir) + "/gone",
	} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{filepath.Join(dir, "chain"), filepath.Join(dir, "chain", "x"), filepath.Join(dir, "up")} {
		if r := readReply(t, fileSpec(p), 1<<20); r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
			t.Errorf("a read of %s replied %+v, want no file", p, r)
		}
	}
	for _, p := range []string{filepath.Join(dir, "loop1"), filepath.Join(dir, "loop2", "x"), filepath.Join(dir, "self")} {
		if r := readReply(t, fileSpec(p), 1<<20); r.Error == nil || *r.Error != p+" on nas1 leads through more than 40 links, a loop of links" {
			t.Errorf("a read of %s replied %+v, want the loop's error", p, r)
		}
	}
}

// stat reads none of the file: a file of 4096 bytes is one document under
// its path, whatever its size, within a max_bytes of the path and the
// document; nothing there is no file, within a max_bytes of the path
// alone, whose mark is longer than the document's; a directory is an
// error that names the type to ask for, as stat asks for a regular file
// unless type says otherwise. Planted breaks: stat sent as read, so the
// file's bytes come back and pass max_bytes; the mode left out of the
// remote command; the bound sized for the stat mark alone (metal24 N1).
func TestStatReadsNoneOfTheFile(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	path := filepath.Join(dir, "big")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	stat := func(p string) string { return `{"host":"nas1","stat":"` + p + `"}` }
	r := readReply(t, stat(path), 1<<20)
	if len(r.Files) != 1 || r.Files[0].Path != path[1:] || !strings.HasPrefix(string(r.Files[0].Data), `{"type":"file","mode":"0644",`) || r.Error != nil {
		t.Fatalf("a stat of a file of 4096 bytes replied %+v, want one document of a file of mode 0644", r)
	}
	if r := readReply(t, stat(path), int64(len(path)-1+len(r.Files[0].Data))); len(r.Files) != 1 || r.Error != nil {
		t.Errorf("a stat within max_bytes of its path and document replied %+v, want the document", r)
	}
	none := filepath.Join(dir, "none")
	if r := readReply(t, stat(none), int64(len(none))); r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
		t.Errorf("a stat of nothing within max_bytes of its path replied %+v, want no file", r)
	}
	if r := readReply(t, stat(dir), 1<<20); r.Error == nil || *r.Error != dir+" on nas1 is a directory, not a file; name the type to find there with type, such as type: directory" {
		t.Errorf("a stat of a directory replied %+v, want an error", r)
	}
}

// The script's refusals, denied and nosearch, are gaps whoever runs the
// test, each with its reason, and nosearch stays a gap with no byte of
// max_bytes left after the path. Planted breaks: denied replied as an
// error; the file kind's bound sized for missing rather than noreadlink.
func TestTheScriptsRefusalIsAGap(t *testing.T) {
	for mark, want := range map[string]string{
		"denied":   "the ssh user on nas1 may not read /proc/cmdline; to ask only whether it is there, name it with stat in place of file",
		"nosearch": "the ssh user on nas1 may not search the directory that would hold /proc/cmdline",
	} {
		fakeSSH(t, "echo errata-baremetal:"+mark)
		r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1<<20)
		if r.Gap == nil || *r.Gap != want {
			t.Errorf("the script's %s replied %+v, want the gap %q", mark, r, want)
		}
	}
	fakeSSH(t, "echo errata-baremetal:nosearch")
	if r := readReply(t, `{"host":"nas1","file":"/etc/a"}`, int64(len("etc/a"))); r.Gap == nil || r.Error != nil {
		t.Errorf("nosearch with no byte left after the path replied %+v, want a gap", r)
	}
}

// An answer the script did not write is an error, not a value: a forced
// command of authorized_keys that writes nothing, or exits 3 as the
// script once did for nothing there; a login shell that writes a banner
// before the script's mark; and a mark with more after it where only the
// mark is due. Planted breaks: an exit of 0 with no mark read as an empty
// file; a mark found anywhere in stdout rather than at its start.
func TestAnAnswerWithoutTheScriptsMarkIsAnError(t *testing.T) {
	for body, want := range map[string]string{
		"exit 0":                            `ssh to nas1 answered without the read script's mark, so something else answered in its place, such as a forced command or a login shell that writes: ""`,
		"exit 3":                            "reading /proc/cmdline on nas1 failed with status 3",
		"echo Welcome to nas1; " + thisHost: `ssh to nas1 answered without the read script's mark, so something else answered in its place, such as a forced command or a login shell that writes: "Welcome to nas1\nerrata-baremetal:file\n`,
		"echo errata-baremetal:missing; echo stray": `such as a forced command or a login shell that writes: "errata-baremetal:missing\nstray\n"`,
	} {
		fakeSSH(t, body)
		r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a fake ssh running %q replied %+v, want an error naming %q", body, r, want)
		}
	}
}

// A file the ssh user may not read, or one in a directory it may not
// search, is a gap for file: the read is refused, and the rule is
// skipped. stat reads only the file's type, mode and owner, so a file the
// user may not read is its document, which exists reads as true (ADR 0006);
// a directory it may not search is still a gap. root reads every file,
// so the test needs another user, and a runner pod's root skips it.
// Planted breaks, by hand as a user (the report says where): the -r test
// removed; the walk's search test left out; stat reading as read does.
func TestAPermissionRefusalIsAGap(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	closed := filepath.Join(dir, "closed")
	for _, p := range []string{secret, filepath.Join(closed, "f")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	if r := readReply(t, fileSpec(secret), 1<<20); r.Gap == nil || *r.Gap != "the ssh user on nas1 may not read "+secret+"; to ask only whether it is there, name it with stat in place of file" {
		t.Errorf("a read of %s replied %+v, want a gap", secret, r)
	}
	for _, p := range []string{filepath.Join(closed, "f"), filepath.Join(closed, "none")} {
		for _, spec := range []string{fileSpec(p), `{"host":"nas1","stat":"` + p + `"}`} {
			if r := readReply(t, spec, 1<<20); r.Gap == nil || *r.Gap != "the ssh user on nas1 may not search the directory that would hold "+p {
				t.Errorf("a read of %s replied %+v, want a gap", spec, r)
			}
		}
	}
	if r := readReply(t, `{"host":"nas1","stat":"`+secret+`"}`, 1<<20); len(r.Files) != 1 || !strings.HasPrefix(string(r.Files[0].Data), `{"type":"file","mode":"0000",`) || r.Gap != nil {
		t.Errorf("a stat of %s, which the user may not read, replied %+v, want its document, mode 0000", secret, r)
	}
}

// ssh's own failure is a gap when the host cannot be reached at all: a
// name that does not resolve, a connection refused, a key refused. Any
// other failure is an error with ssh's message: a host key known_hosts
// does not hold, a connection closed, and a remote status of the script's
// that is none of its own. Planted breaks: Permission denied left out of
// unreachable; the 255 case removed, so every failure of ssh is an error.
func TestSSHsFailureIsAGapOnlyWhenTheHostCannotBeReached(t *testing.T) {
	for _, c := range []struct {
		stderr string
		status int
		gap    bool
		want   string
	}{
		{"ssh: Could not resolve hostname nas1: Name or service not known", 255, true, "ssh cannot reach nas1: ssh: Could not resolve hostname nas1: Name or service not known"},
		{"ssh: connect to host nas1 port 22: Connection refused", 255, true, "ssh cannot reach nas1: ssh: connect to host nas1 port 22: Connection refused"},
		{"admin@nas1: Permission denied (publickey).", 255, true, "ssh cannot reach nas1: admin@nas1: Permission denied (publickey)."},
		{"No ED25519 host key is known for nas1 and you have requested strict checking.\nHost key verification failed.", 255, false, "ssh to nas1 failed: No ED25519 host key is known for nas1 and you have requested strict checking. Host key verification failed."},
		{"", 255, false, "ssh to nas1 failed: ssh wrote nothing on stderr"},
		{"Connection closed by 10.0.0.5 port 22", 255, false, "ssh to nas1 failed: Connection closed by 10.0.0.5 port 22"},
		{"sh: not found", 127, false, "reading /proc/cmdline on nas1 failed with status 127: sh: not found"},
	} {
		fakeSSH(t, "printf '%s\\n' "+quote(c.stderr)+" >&2; exit "+strconv.Itoa(c.status))
		r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1<<20)
		switch {
		case c.gap && (r.Gap == nil || *r.Gap != c.want):
			t.Errorf("ssh failing with %q replied %+v, want the gap %q", c.stderr, r, c.want)
		case !c.gap && (r.Error == nil || *r.Error != c.want):
			t.Errorf("ssh failing with %q replied %+v, want the error %q", c.stderr, r, c.want)
		}
	}
}

// A file whose path and bytes come to more than max_bytes is an error,
// and one that fits exactly is read, as errata bounds a reply's files. So
// is a file short enough to fit the room the bound leaves for the
// script's longest mark. Planted breaks: the path's length left out of
// the limit; limit+1 read as limit, so a file that fits exactly is
// refused; answer not holding the file to the limit (metal24 N1).
func TestAFilePastMaxBytesIsAnError(t *testing.T) {
	fakeSSH(t, thisHost)
	path := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 1000)), 0o644); err != nil {
		t.Fatal(err)
	}
	fits := int64(len(path) - 1 + 1000)
	if r := readReply(t, fileSpec(path), fits); len(r.Files) != 1 || len(r.Files[0].Data) != 1000 {
		t.Errorf("a read within max_bytes %d replied %+v", fits, r)
	}
	r := readReply(t, fileSpec(path), fits-1)
	if r.Error == nil || !strings.Contains(*r.Error, "holds more than max_bytes, "+strconv.FormatInt(fits-1, 10)) {
		t.Errorf("a read past max_bytes replied %+v, want an error", r)
	}
	small := filepath.Join(filepath.Dir(path), "small")
	if err := os.WriteFile(small, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := readReply(t, fileSpec(small), int64(len(small)-1+2)); r.Error == nil || !strings.Contains(*r.Error, "holds more than max_bytes, "+strconv.Itoa(len(small)-1+2)) {
		t.Errorf("a file of 3 bytes read with 2 left after its path replied %+v, want an error", r)
	}
	if r := readReply(t, fileSpec(path), 5); r.Error == nil || !strings.Contains(*r.Error, "alone is longer than max_bytes") {
		t.Errorf("a read whose path passes max_bytes replied %+v, want an error", r)
	}
}

// A run that writes past max_bytes is killed at once, and does not wait
// for the timeout: the fake writes more than the bound and stays, as an
// ssh whose host still writes does, and a read that took 30 s waited for
// the timeout's kill at 50 s. Planted break: the kill on the bound left
// out.
func TestARunPastMaxBytesIsKilledAtOnce(t *testing.T) {
	fakeSSH(t, `echo errata-baremetal:file; printf "%2000s" x; exec sleep 60`)
	start := time.Now()
	r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1024)
	if r.Error == nil || *r.Error != "/proc/cmdline on nas1 holds more than max_bytes, 1024, with its path; raise max_bytes to read it" {
		t.Errorf("a read past max_bytes replied %+v", r)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("the read took %s, waiting for ssh past the bound", took)
	}
}

// An ssh that does not finish within the timeout is killed, and the read
// is an error that says so. The fake sleeps 60 s as a child of its shell,
// as a ProxyCommand outlives a killed ssh, and holds ssh's pipes open, so
// a read that took 30 s waited for it, which only a broken kill or a
// held output wait never closes does. Planted break: the timeout's context
// not handed to the command.
func TestAnSSHPastItsTimeoutIsAnError(t *testing.T) {
	fakeSSH(t, "echo connecting >&2; sleep 60")
	old := timeout
	timeout = 200 * time.Millisecond
	t.Cleanup(func() { timeout = old })
	start := time.Now()
	r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1<<20)
	if r.Error == nil || *r.Error != "ssh to nas1 did not finish within 200ms: connecting" {
		t.Errorf("a read past the timeout replied %+v", r)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("the read took %s, waiting for ssh past its timeout", took)
	}
}

// stalled is a writer whose first write returns only stall after it
// began, as a copy does on a machine so loaded that the plugin's process
// is not run for that long.
type stalled struct {
	stall time.Duration
	got   []byte
}

func (s *stalled) Write(p []byte) (int, error) {
	if s.got == nil {
		time.Sleep(s.stall)
	}
	s.got = append(s.got, p...)
	return len(p), nil
}

// wait reads the output of an ssh that exited 0 to its end however late
// the plugin reads it, when no process holds it, and ends with no error:
// the copy of stdout stalls 200 ms, 200 times heldFor. An ssh whose child
// still holds stdout ends with exec.ErrWaitDelay once heldFor has passed,
// well before the child's 60 s. A load that kept the test from starting
// wait for 200 ms could only let the first case pass without testing it,
// never fail it. Planted break: wait judging by
// exec's clock, with cmd.WaitDelay = heldFor and exec's own copies, which
// ended the stalled ssh with exec.ErrWaitDelay.
func TestWaitReadsAnEndedOutputToItsEnd(t *testing.T) {
	old := heldFor
	heldFor = time.Millisecond
	t.Cleanup(func() { heldFor = old })

	fakeSSH(t, "echo it holds")
	slow := &stalled{stall: 200 * time.Millisecond}
	err := wait(exec.CommandContext(t.Context(), program()), slow, &tail{max: maxStderr})
	if err != nil || string(slow.got) != "it holds\n" {
		t.Fatalf("an ssh that exited 0, read late, ended with %v, having read %q", err, slow.got)
	}

	fakeSSH(t, "sleep 60 & echo it holds")
	start := time.Now()
	err = wait(exec.CommandContext(t.Context(), program()), &tail{max: maxStderr}, &tail{max: maxStderr})
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("an ssh whose child holds stdout ended with %v", err)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Fatalf("wait took %s, waiting on the child that held stdout", took)
	}
}

// An ssh errata cannot start is an error that says so.
func TestAnSSHThatIsNotThereIsAnError(t *testing.T) {
	old := sshProgram
	sshProgram = filepath.Join(t.TempDir(), "ssh")
	t.Cleanup(func() { sshProgram = old })
	r := readReply(t, `{"host":"nas1","kernel":"cmdline"}`, 1<<20)
	if r.Error == nil || !strings.Contains(*r.Error, "cannot run ssh") {
		t.Errorf("a read with no ssh replied %+v", r)
	}
}

// The system's ssh is /usr/bin/ssh, and OpenSSH's in System32 on Windows,
// under the system root errata passes there.
func TestTheSystemsSSH(t *testing.T) {
	getenv := func(n string) string {
		if n == "SYSTEMROOT" {
			return `D:\Win`
		}
		return ""
	}
	for goos, want := range map[string]string{"linux": "/usr/bin/ssh", "darwin": "/usr/bin/ssh", "windows": `D:\Win\System32\OpenSSH\ssh.exe`} {
		if got := systemSSH(goos, getenv); got != want {
			t.Errorf("systemSSH(%s) = %s, want %s", goos, got, want)
		}
	}
	if sshProgram == "" && program() != systemSSH(runtime.GOOS, os.Getenv) {
		t.Errorf("program() = %s, want the system's", program())
	}
}

// tail keeps the last bytes written to it, across writes.
func TestTailKeepsTheEnd(t *testing.T) {
	tl := &tail{max: 4}
	for _, s := range []string{"ab", "cdef", "g"} {
		if _, err := tl.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if got := tl.String(); got != "defg" {
		t.Errorf("tail kept %q, want defg", got)
	}
}

// bounded keeps what is written up to its max, across writes, and fails
// the write that would pass it, keeping what of it fits, once over has
// been called. Planted break: a write past the max kept none of itself.
func TestBoundedKeepsUpToItsMax(t *testing.T) {
	calls := 0
	b := &bounded{max: 4, over: func() { calls++ }}
	for _, s := range []string{"ab", "cd"} {
		if _, err := b.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if b.passed || calls != 0 || b.buf.String() != "abcd" {
		t.Errorf("4 bytes against a max of 4: passed %v, over called %d times, kept %q", b.passed, calls, b.buf.String())
	}
	b = &bounded{max: 4, over: func() { calls++ }}
	if n, err := b.Write([]byte("abcde")); n != 4 || !errors.Is(err, errOver) || !b.passed || calls != 1 || b.buf.String() != "abcd" {
		t.Errorf("5 bytes against a max of 4: wrote %d, %v, passed %v, over called %d times, kept %q", n, err, b.passed, calls, b.buf.String())
	}
}

// ssh's connect timeout is a fifth of the read's, in whole seconds, and a
// second at the least, since 0 would wait as long as the system does.
func TestTheConnectTimeoutIsAFifthOfTheReads(t *testing.T) {
	for d, want := range map[time.Duration]int{50 * time.Second: 10, 12 * time.Second: 2, 200 * time.Millisecond: 1, 0: 1} {
		if got := connectTimeout(d); got != want {
			t.Errorf("connectTimeout(%s) = %d, want %d", d, got, want)
		}
	}
}
