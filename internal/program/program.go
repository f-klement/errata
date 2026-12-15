// Package program starts every program errata runs and waits for it: a
// program check's, a generated check's generator, and later a plugin's.
// Each starts through Run, so all of them get the same handling of the
// working directory, environment (Spec.Env), stdin, timeout, bound on output and, on
// unix, kill of the process group, during the run and once the program
// exits. What a program's exit and output mean is its caller's: the check
// protocol reads a verdict from them (internal/protocol), a generated check
// compares the output with a file.
//
// The bound on output holds in one of two ways, which the caller picks. A
// generator's bound stops it: the byte past the bound kills its process
// group, as a timeout does, and Ended.OverBound names the stream. A program
// check's bound drains (Spec.Drain): errata keeps the first Bound bytes of
// each stream, reads the rest and drops it, and the program runs to its exit
// or its timeout, with Ended.Cut naming each stream it dropped bytes of.
package program

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/f-klement/errata/internal/program/pipewait"
)

// Spec is one program to run.
type Spec struct {
	// Argv is the program and its arguments, started as they are, never
	// through a shell.
	Argv []string
	// Dir is the working directory.
	Dir string
	// Env is the program's whole environment, each entry KEY=value. nil
	// or empty gives it none: errata passes on none of its own variables
	// unless the caller names them, so a program that is not the
	// repository's own, such as a plugin, does not see the CI job's tokens
	// by default. A caller that runs the repository's own code, as a
	// program check, a generator and git do, passes os.Environ() with its
	// variables appended.
	Env []string
	// Stdin is what the program reads on stdin. nil is the null device, so
	// a program that reads stdin reads nothing and goes on, where a
	// terminal or errata's own stdin would hold it until the timeout.
	Stdin []byte
	// Timeout stops the program and its process group once it passes; 0 is
	// none.
	Timeout time.Duration
	// Bound is the most bytes errata holds of stdout, and of stderr apart:
	// the byte after it on either stops the program as a timeout does,
	// unless Drain is set. 0 holds all of both.
	Bound int64
	// StderrBound, when above 0, is the most bytes errata holds of stderr
	// in place of Bound, which then bounds stdout alone. A plugin's
	// stdout holds its reply and may be large, where its stderr is for a
	// message, which uses only its last bytes.
	StderrBound int64
	// Drain makes Bound hold without stopping the program: errata reads
	// what the program writes past it on either stream and drops it, and
	// the program runs to its exit or its timeout.
	Drain bool
}

// Git is the Spec of git run with args in dir as errata runs it, the one
// place that says how: git never prompts (GIT_TERMINAL_PROMPT=0), takes no
// lock it may skip (--no-optional-locks), so it writes nothing to a
// repository it only reads, runs no hook (core.hooksPath=/dev/null), since
// hooks are for a checkout the user makes, and writes its messages in
// English (LC_ALL=C), which a caller may read. Env is errata's own with
// those two appended. The caller sets Timeout and Bound.
func Git(dir string, args ...string) Spec {
	return Spec{
		Argv: append([]string{"git", "--no-optional-locks", "-c", "core.hooksPath=" + os.DevNull}, args...),
		Dir:  dir,
		Env:  append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"),
	}
}

// Ended is how one run of a program ended: what it wrote, the error the run
// ended with (pipewait.Run), and what stopped it, when errata did. A run
// that wrote past a stopping bound always ends with an error: the kill's,
// exec.ErrWaitDelay for an output held past the exit, or errOverBound for a
// program that had exited 0 before errata read past the bound, so a caller
// that reads Err alone never takes the cut output for the whole. Both flags
// are read once the run has returned, on a run that ended with an error and
// not by its bound. Cancelled is set when the caller's context has ended by
// then, as when an interrupt stops errata's run; TimedOut when the Spec's
// timeout has ended and the caller's context has not. A program that fails
// on its own, or that the timeout killed, just before the caller's context
// ends reads as cancelled. At most one of the two is set. OverBound is the
// stream, "stdout" or "stderr", the program wrote past a stopping bound on,
// "" when it wrote past none; a run stopped by its bound is neither
// cancelled nor timed out. Cut lists the streams, stdout before stderr,
// that the program wrote past a draining bound on, whose bytes past it
// errata dropped; it is nil when the bound stops or the program wrote past
// none.
type Ended struct {
	Stdout, Stderr []byte
	Err            error
	Cancelled      bool
	TimedOut       bool
	OverBound      string
	Cut            []string
}

// Run starts s, waits for it and returns how it ended. On unix the program
// runs in a process group of its own, which the timeout and the bound kill
// whole (isolate), and which Run kills once the program has exited (reap),
// so a child the program left running does not outlive the run unless it
// left the group; elsewhere both are no-ops. A child that still holds the
// program's stdout or stderr holds the run for heldFor past the program's
// exit, and the run ends with exec.ErrWaitDelay when the program exited 0,
// or with its exit error otherwise (pipewait.Run). A Spec with no Argv
// starts nothing and ends with errNoArgv.
func Run(ctx context.Context, s Spec) Ended {
	if len(s.Argv) == 0 {
		return Ended{Err: errNoArgv}
	}
	timed := ctx
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		timed, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	// stop ends the program once it writes past the bound. It is a child
	// of the timeout's context, so timed.Err tells the two apart.
	stopped, stop := context.WithCancel(timed)
	defer stop()

	cmd := exec.CommandContext(stopped, s.Argv[0], s.Argv[1:]...)
	cmd.Dir = s.Dir
	// Never nil: exec gives a command with a nil Env errata's whole
	// environment.
	cmd.Env = append([]string{}, s.Env...)
	isolate(cmd)
	stdout := &bounded{limit: s.Bound, drain: s.Drain, stop: stop}
	stderr := &bounded{limit: s.stderrBound(), drain: s.Drain, stop: stop}

	err := pipewait.Run(cmd, s.Stdin, heldFor, stdout, stderr)
	reap(cmd)
	e := Ended{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), Err: err}
	e.overflow(s.Drain, stdout, stderr)
	e.stopped(ctx, timed)
	return e
}

// heldFor is how long a run waits for the program's output to end once the
// program has exited, before it asks whether a process still holds the
// output open; it asks again each heldFor after that. It is the time a
// child the program left gets to finish writing, and no verdict hangs on
// it: a run whose output no process holds reads it to its end however late
// errata gets to it on a loaded node.
const heldFor = time.Second

// stderrBound is the bound on stderr: StderrBound when set, else Bound.
func (s Spec) stderrBound() int64 {
	if s.StderrBound > 0 {
		return s.StderrBound
	}
	return s.Bound
}

// stopped records which context had ended once a run that failed for a
// reason other than its bound returned: the caller's, ctx, or the
// timeout's, timed, which is ctx itself when the Spec has no timeout. The
// caller's comes first, since its end ends timed as well.
func (e *Ended) stopped(ctx, timed context.Context) {
	if e.Err == nil || e.OverBound != "" {
		return
	}
	e.Cancelled = ctx.Err() != nil
	e.TimedOut = !e.Cancelled && timed.Err() != nil
}

// overflow records the streams that passed the bound: each one cut, for a
// run that drains, else the one that stopped the program.
func (e *Ended) overflow(drain bool, stdout, stderr *bounded) {
	switch {
	case drain:
		for _, b := range []struct {
			name string
			over bool
		}{{"stdout", stdout.over}, {"stderr", stderr.over}} {
			if b.over {
				e.Cut = append(e.Cut, b.name)
			}
		}
	case stdout.over:
		e.OverBound = "stdout"
	case stderr.over:
		e.OverBound = "stderr"
	}
}

// errNoArgv is how a Spec with no program to start ends.
var errNoArgv = errors.New("program: the Spec names no program to start, its argv is empty")

// errOverBound is what bounded returns for the write that passes its limit,
// which stops pipewait.Run's copy of the stream and is the run's error
// when the program had already exited 0.
var errOverBound = errors.New("a stream is over its bound")

// bounded holds what a program writes to one stream up to limit bytes, and
// for a write that passes it keeps what fits and sets over. Unless it
// drains, it then calls stop and fails the write, which ends
// pipewait.Run's copy of the stream; one that drains reports the whole
// write taken, so the copy goes on reading the stream and the program is
// never blocked on a full pipe. A limit of 0 holds everything. One copy
// goroutine writes to it and Run reads it only after pipewait.Run has
// waited for that copy, so it needs no lock.
type bounded struct {
	buf   bytes.Buffer
	limit int64
	drain bool
	over  bool
	stop  context.CancelFunc
}

func (b *bounded) Write(p []byte) (int, error) {
	if room := b.limit - int64(b.buf.Len()); b.limit > 0 && int64(len(p)) > room {
		b.buf.Write(p[:room])
		b.over = true
		if b.drain {
			return len(p), nil
		}
		b.stop()
		return int(room), errOverBound
	}
	return b.buf.Write(p)
}
