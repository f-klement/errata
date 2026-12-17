package baremetal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/program/pipewait"
)

// sshProgram is the ssh the plugin runs, by its absolute path, since
// errata passes no PATH: "" for the system's (systemSSH). A test build sets
// it to a fake with -ldflags "-X <this package>.sshProgram=<path>"; no
// request and no variable can.
var sshProgram = ""

// systemSSH is the path of the system's ssh on goos: OpenSSH's in
// System32 on Windows, under the system root errata passes there, and
// /usr/bin/ssh elsewhere, where Linux distributions and macOS put it.
func systemSSH(goos string, getenv func(string) string) string {
	if goos == "windows" {
		return getenv("SYSTEMROOT") + `\System32\OpenSSH\ssh.exe`
	}
	return "/usr/bin/ssh"
}

// program is the ssh the plugin runs.
func program() string {
	if sshProgram != "" {
		return sshProgram
	}
	return systemSSH(runtime.GOOS, os.Getenv)
}

// timeout is how long a read waits for ssh before it kills it: less than
// errata's bound on the request, so the plugin replies with what ssh had
// written by then, rather than errata killing it with nothing said. A
// variable so a test can shorten it.
var timeout = wire.ProviderTimeout - 10*time.Second

// sshArgs are ssh's arguments to run remote on host. -T asks for no
// terminal, -a and -x forward no agent and no X11, and
// ClearAllForwardings drops the forwardings the user's config names: a
// read opens nothing on either side. BatchMode never prompts, so a key or
// a password ssh would ask for is a refusal, and StrictHostKeyChecking=yes
// refuses a host key known_hosts does not hold. ConnectTimeout gives up on
// a host that does not answer within a fifth of the read's timeout
// (connectTimeout), so a host that is down fails with ssh's message well
// before the timeout kills it with less to say. ssh takes the first value
// it finds for an option, so these hold over the user's config. -- ends
// the options before host, which checkHost already holds to no leading -.
func sshArgs(host, remote string) []string {
	return []string{
		"-T", "-a", "-x",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "ClearAllForwardings=yes",
		"-o", "ConnectTimeout=" + strconv.Itoa(connectTimeout(timeout)),
		"--", host, remote,
	}
}

// connectTimeout is ssh's ConnectTimeout, in whole seconds, for a read
// that waits at most d: a fifth of d, and a second at the least, since 0
// would leave ssh to wait as long as the system does.
func connectTimeout(d time.Duration) int {
	return max(1, int(d/5/time.Second))
}

// maxStderr is the most of ssh's stderr a read keeps, the end of it, for
// a message.
const maxStderr = 4096

// sshFailed is ssh's own exit status, for a failure of its own rather
// than of the remote command.
const sshFailed = 255

// fetch asks after s's path on s's host through ssh, the file's bytes at
// most maxBytes in path and bytes together, as the reply's bound counts
// them: the file, no file when nothing is at the path, or a gap or an
// error (outcome). stdout is bounded as ssh writes it, and a run past the
// bound is killed at once: an ssh left writing would wait on a full pipe
// until the timeout. ssh runs through wait.
func fetch(ctx context.Context, s Spec, maxBytes int64) ([]wire.File, string, error) {
	name := replyPath(s.path)
	limit := maxBytes - int64(len(name))
	if limit < 0 {
		return nil, "", fmt.Errorf("the path %s alone is longer than max_bytes, %d", s.path, maxBytes)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a := s.asked(maxBytes, limit, name)
	var again func(command string, bound int64) (run, error)
	again = func(command string, bound int64) (run, error) {
		cmd := exec.CommandContext(ctx, program(), sshArgs(s.Host, command)...)
		stdout := &bounded{max: bound, over: cancel}
		stderr := &tail{max: maxStderr}
		err := wait(cmd, stdout, stderr)
		r := run{spec: s, limit: limit, out: stdout.buf.Bytes(), stderr: stderr.String(), over: stdout.passed, timedOut: ctx.Err() != nil && !stdout.passed, started: cmd.Process != nil}
		r.again = func(command string) (run, error) { return again(command, toolBound(limit)) }
		return r, err
	}
	r, err := again(a.command, a.bound)
	if !r.started {
		return nil, "", fmt.Errorf("cannot run ssh: %w", err)
	}
	return a.reply(r, err)
}

// heldFor is how long wait gives a child ssh leaves, such as a
// ProxyCommand, to let go of ssh's output once ssh has exited or been
// killed. A variable so a test can shorten it.
var heldFor = time.Second

// wait starts cmd, an ssh, copies its stdout and stderr into the two
// writers, and waits for it and for its output, with no stdin. It goes
// through pipewait, as errata's own programs do, so a child ssh leaves
// that still holds the output heldFor past ssh's end has it closed, and
// the read ends with what was read by then, while an output no process
// holds is read to its end however late the plugin comes to it. exec's
// WaitDelay judged both by its clock alone, and an ssh that exited 0 read
// as failed when the plugin was slow to read the output's end on a
// loaded machine. A cmd that did not start has no Process.
func wait(cmd *exec.Cmd, stdout, stderr io.Writer) error {
	return pipewait.Run(cmd, nil, heldFor, stdout, stderr)
}

// errOver is a bounded writer's error once more than its max was written.
var errOver = errors.New("past the bound")

// bounded is a writer that keeps at most max bytes. A write past them
// keeps what fits, so the mark that opens the output is kept, sets
// passed, calls over and fails.
type bounded struct {
	max    int64
	over   func()
	buf    bytes.Buffer
	passed bool
}

// Write keeps p, or what of p fits within b's max and fails.
func (b *bounded) Write(p []byte) (int, error) {
	room := b.max - int64(b.buf.Len())
	if int64(len(p)) <= room {
		return b.buf.Write(p)
	}
	b.buf.Write(p[:room])
	b.passed = true
	b.over()
	return int(room), errOver
}

// run is what one ssh run gave: what it wrote on stdout, the end of its
// stderr, whether it was stopped past the bound or its timeout, and
// whether ssh started at all; and limit, the bytes of max_bytes left after
// the reply's path. For a tool read, step is the command the run ran, 0
// for its argv and i for its more's at i-1, and again runs another
// command on the host through ssh, with the bound of a tool read and
// within the same timeout, for a command of more.
type run struct {
	spec     Spec
	limit    int64
	out      []byte
	stderr   string
	over     bool
	timedOut bool
	started  bool
	step     int
	again    func(command string) (run, error)
}

// outcome is the reply of r, which ended with err: past the bound or the
// timeout an error; a run of the script, what its mark says (answer); a
// failure of ssh's own, a gap or an error (sshFailure); any other exit
// an error with the message.
func (r run) outcome(err error, maxBytes int64, name string) ([]wire.File, string, error) {
	switch {
	case r.over && !bytes.HasPrefix(r.out, []byte(mark)):
		return nil, "", r.unmarked()
	case r.over:
		return nil, "", r.pastMaxBytes(maxBytes)
	case r.timedOut:
		return nil, "", fmt.Errorf("ssh to %s did not finish within %s%s", r.spec.Host, timeout, r.said())
	case err == nil:
		return r.answer(name, maxBytes)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil, "", fmt.Errorf("ssh to %s: %w%s", r.spec.Host, err, r.said())
	}
	return r.failed(exit.ExitCode())
}

// failed is the reply of a run that exited with code, not 0: a failure of
// ssh's own (sshFailure); a read through sudo whose sudo -n -u root cat
// failed after the script's sudo mark (sudoFailure); any other an error
// with the message.
func (r run) failed(code int) ([]wire.File, string, error) {
	if code == sshFailed {
		return r.sshFailure()
	}
	if r.spec.Sudo && bytes.HasPrefix(r.out, []byte(mark+modeSudo+"\n")) {
		return r.sudoFailure()
	}
	return nil, "", fmt.Errorf("reading %s on %s failed with status %d%s", r.spec.subject(), r.spec.Host, code, r.said())
}

// file is the reply of a run that wrote data behind the file's mark: the
// file under name, or the error of one past r.limit, which the bound does
// not catch when the file is shorter than the room it leaves for the
// script's longest mark.
func (r run) file(name string, data []byte, maxBytes int64) ([]wire.File, string, error) {
	if int64(len(data)) > r.limit {
		return nil, "", r.pastMaxBytes(maxBytes)
	}
	return []wire.File{{Path: name, Data: data}}, "", nil
}

// pastMaxBytes is the error of a read whose answer holds more than
// maxBytes with its path.
func (r run) pastMaxBytes(maxBytes int64) error {
	return fmt.Errorf("%s on %s holds more than max_bytes, %d, with its path; raise max_bytes to read it", r.spec.subject(), r.spec.Host, maxBytes)
}

// answer is the reply of a run that exited 0: for a unit, a kernel
// table, a stat or a glob, its own (unitAnswer, tableAnswer, statAnswer,
// globAnswer); else, by the script's mark, the
// file under name, no file, a gap or an error. A run whose stdout does
// not open on one of the marks, or holds more than the mark where only
// a mark is due, did not run the script, and its answer is not taken. A
// file past r.limit is an error, since the bound leaves room for the
// script's longest mark, which is longer than the file's (Spec.asked).
func (r run) answer(name string, maxBytes int64) ([]wire.File, string, error) {
	switch r.spec.kind() {
	case kindUnit:
		return r.unitAnswer(name)
	case kindTable:
		return r.tableAnswer(name, maxBytes)
	case kindStat:
		return r.statAnswer(name, maxBytes)
	case kindGlob:
		return r.globAnswer(maxBytes)
	case kindTool:
		return r.toolAnswer(0, name, maxBytes)
	case kindFile, kindPackage:
	}
	return r.fileAnswer(name, maxBytes)
}

// fileAnswer is answer's reply for a file kind, by the script's mark.
func (r run) fileAnswer(name string, maxBytes int64) ([]wire.File, string, error) {
	if data, ok := bytes.CutPrefix(r.out, []byte(mark+r.spec.fileWord()+"\n")); ok {
		return r.file(name, data, maxBytes)
	}
	switch string(r.out) {
	case mark + "notfile\n":
		return nil, "", fmt.Errorf("%s on %s is not a regular file", r.spec.path, r.spec.Host)
	case mark + "denied\n":
		return nil, fmt.Sprintf("the ssh user on %s may not read %s; to ask only whether it is there, name it with stat in place of file", r.spec.Host, r.spec.path), nil
	}
	return r.walkAnswer()
}

// walkAnswer is the reply of the walk's marks (walk), which script and
// statScript end on: no file for nothing there, a gap where the ssh user
// may not search, an error for a loop or a link it cannot follow, and an
// error for anything else, which no script wrote.
func (r run) walkAnswer() ([]wire.File, string, error) {
	switch string(r.out) {
	case mark + "missing\n":
		return []wire.File{}, "", nil
	case mark + "nosearch\n":
		return nil, fmt.Sprintf("the ssh user on %s may not search the directory that would hold %s", r.spec.Host, r.spec.path), nil
	case mark + "loop\n":
		return nil, "", fmt.Errorf("%s on %s leads through more than 40 links, a loop of links", r.spec.path, r.spec.Host)
	case mark + "noreadlink\n":
		return nil, "", fmt.Errorf("%s on %s leads through a link the host's readlink cannot follow", r.spec.path, r.spec.Host)
	}
	return nil, "", r.unmarked()
}

// sudoFailure is the reply of a read through sudo whose sudo -n -u root
// cat -- <path> exited other than 0, after the script's sudo mark: an error when
// cat ran and failed, which its message on stderr says by opening with
// cat:, such as a file that is not there under a directory the ssh user
// may not search; else a gap, since sudo did not run cat: it would ask
// for a password, the sudoers rules do not grant the command, or the host
// has no sudo. The gap names the sudoers line that grants it. Whatever
// cat wrote before it failed is not taken, so a refusal is never an
// empty file.
func (r run) sudoFailure() ([]wire.File, string, error) {
	for line := range strings.Lines(r.stderr) {
		if strings.HasPrefix(line, "cat:") {
			return nil, "", fmt.Errorf("sudo -n -u root cat -- %s on %s failed: %s", r.spec.path, r.spec.Host, r.message())
		}
	}
	return nil, fmt.Sprintf("sudo on %s did not run cat -- %s without a password: %s; the sudoers line that grants it is %s%s", r.spec.Host, r.spec.path, r.message(), sudoersLine(r.spec), catHint), nil
}

// sudoersLine is the line of sudoers that lets the ssh user of s run
// sudo -n -u root cat -- <path>, and nothing wider: the user of s's host,
// or <ssh user> when the host names none, and cat by the path sudo finds
// it at on most systems.
func sudoersLine(s Spec) string {
	user := sshUser(s)
	if user == "" {
		user = "<ssh user>"
	}
	return user + " ALL=(root) NOPASSWD: /usr/bin/cat -- " + s.path
}

// sshUser is the user s's host names, before its last @ and without
// ssh://, or "" when it names none.
func sshUser(s Spec) string {
	if i := strings.LastIndex(s.Host, "@"); i >= 0 {
		return strings.TrimPrefix(s.Host[:i], "ssh://")
	}
	return ""
}

// catHint ends a sudo gap: sudoersLine writes cat as /usr/bin/cat, and a
// host whose cat is elsewhere, such as Alpine's busybox at /bin/cat, is
// not granted by the line as it stands, and the gap would repeat.
const catHint = ", with cat written where the host has it, which command -v cat prints there, such as /bin/cat on Alpine"

// unmarked is the error of a run whose stdout does not open on the
// script's mark, with the start of what it wrote.
func (r run) unmarked() error {
	head := r.out[:min(len(r.out), 64)]
	return fmt.Errorf("ssh to %s answered without the read script's mark, so something else answered in its place, such as a forced command or a login shell that writes: %q%s", r.spec.Host, head, r.said())
}

// unreachable are the words of ssh's stderr that say the host cannot be
// reached at all: a name that does not resolve, a connection refused, and
// a refusal of the user's key or password. Each is a gap. Any other
// failure of ssh, a host key known_hosts does not hold among them, is an
// error: a key that changed may be another host, and a check over it must
// not be skipped in silence.
var unreachable = []string{"Could not resolve hostname", "Connection refused", "Permission denied"}

// sshFailure is the reply of a run in which ssh failed itself: a gap when
// its stderr says the host cannot be reached at all, else an error, each
// with ssh's message.
func (r run) sshFailure() ([]wire.File, string, error) {
	for _, words := range unreachable {
		if strings.Contains(r.stderr, words) {
			return nil, fmt.Sprintf("ssh cannot reach %s: %s", r.spec.Host, r.message()), nil
		}
	}
	return nil, "", fmt.Errorf("ssh to %s failed: %s", r.spec.Host, r.message())
}

// message is r's stderr, its lines joined, or that it said nothing.
func (r run) message() string {
	m := strings.Join(strings.Fields(r.stderr), " ")
	if m == "" {
		return "ssh wrote nothing on stderr"
	}
	return m
}

// said is ": " and r's message, when stderr holds one.
func (r run) said() string {
	if strings.TrimSpace(r.stderr) == "" {
		return ""
	}
	return ": " + r.message()
}

// tail is a writer that keeps the last max bytes written to it.
type tail struct {
	max int
	buf bytes.Buffer
}

// Write keeps p, dropping what is older than the last max bytes.
func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if extra := t.buf.Len() - t.max; extra > 0 {
		t.buf.Next(extra)
	}
	return len(p), nil
}

// String is what t kept.
func (t *tail) String() string { return t.buf.String() }
