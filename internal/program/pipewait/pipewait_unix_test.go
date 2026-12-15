//go:build unix

package pipewait

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// writerHolds asks the pipe and takes nothing from it: a pipe whose writer
// is open is held, one whose writer is closed is not, with its bytes still
// unread or read, and every byte is there for the read after the question.
// Planted breaks: hungUp reading POLLIN for POLLHUP, which took a pipe with
// bytes in it for one that had ended; writerHolds taking Control's success
// for its failure.
func TestWriterHoldsAsksThePipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.Write([]byte("it holds\n")); err != nil {
		t.Fatal(err)
	}
	if !writerHolds(r) {
		t.Fatal("a pipe whose writer is open read as not held")
	}
	_ = w.Close()
	if writerHolds(r) {
		t.Fatal("a pipe whose writer is closed read as held, with its bytes unread")
	}
	if got, err := io.ReadAll(r); err != nil || string(got) != "it holds\n" {
		t.Fatalf("read after the question: %q, %v", got, err)
	}
	if writerHolds(r) {
		t.Fatal("a pipe read to its end read as held")
	}
	_ = r.Close()
	if writerHolds(r) {
		t.Fatal("a closed pipe read as held")
	}
}

// stalled is a writer whose first write returns only stall after it
// began, as a copy does on a node so loaded that errata's process is not
// run for that long.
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

// await waits on an output that no process holds for as long as errata
// takes to read it, many times every past the program's exit, and reports
// it not held, with every byte read; an output a process still holds is
// reported held and closed. The copy's stall of 200 ms is 200 times every:
// a load on the node that kept the test from calling await for 200 ms
// would let the copy finish first and pass the first case without testing
// it, never fail it. Planted break: closeHeld taking every output still
// being read for held, as exec's WaitDelay did, which read the stalled
// copy of an ended output as held.
func TestAwaitReadsAnEndedOutputToItsEnd(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("it holds\n")); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	slow := &stalled{stall: 200 * time.Millisecond}
	o := &output{r: r, done: make(chan struct{})}
	go o.copy(slow)
	if await([]*output{o}, time.Millisecond) || string(slow.got) != "it holds\n" {
		t.Fatalf("an ended output read late: held, or read %q", slow.got)
	}

	r, w, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	o = &output{r: r, done: make(chan struct{})}
	go o.copy(io.Discard)
	if !await([]*output{o}, time.Millisecond) {
		t.Fatal("an output whose writer is open read as not held")
	}
}

// errLate is the error lateStop fails its write with.
var errLate = errors.New("past the writer's bound")

// lateStop is a writer that is late to its first write, by stall, and then
// fails it, as a bound that stops the program fails the write past it: the
// program has exited 0 by the time errata reads past the bound.
type lateStop struct{ stall time.Duration }

func (l lateStop) Write([]byte) (int, error) {
	time.Sleep(l.stall)
	return 0, errLate
}

// A program that exits 0 before errata reads its output past a stopping
// bound ends the run with the writer's error, never nil, as exec's Wait
// ended it: a caller that reads the error first, as git's callers do,
// must not take the cut output for the whole. head writes 2000 bytes, which
// the pipe holds, and exits at once; the writer fails 200 ms later, long
// after the exit on any node, and a load that held the test longer only
// delays the failure. Planted break: Run returning nil in place of the
// copies' error, which ended the run with no error.
func TestRunEndsWithTheErrorOfAWriterThatStoppedLate(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "head", "-c", "2000", "/dev/zero")
	err := Run(cmd, nil, time.Second, lateStop{stall: 200 * time.Millisecond}, io.Discard)
	if !errors.Is(err, errLate) {
		t.Fatalf("a run whose writer failed after an exit of 0 ended with %v", err)
	}
}

// Run feeds stdin to the program whole, and a nil stdin is the null
// device, which reads as empty. The context's minute is far past any load
// and is no bound under test: a feed that never closes stdin leaves cat
// reading until the context kills it. Planted breaks: openPipes making no
// pipe for a stdin that is there, and the feed skipping a stdin that is
// there.
func TestRunFeedsStdinWhole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	in := []byte("line one\nline two\n")
	for _, tc := range []struct {
		name  string
		stdin []byte
	}{{"given", in}, {"nil", nil}} {
		var out strings.Builder
		if err := Run(exec.CommandContext(ctx, "cat"), tc.stdin, time.Second, &out, io.Discard); err != nil {
			t.Fatalf("%s stdin: cat ended with %v", tc.name, err)
		}
		if out.String() != string(tc.stdin) {
			t.Fatalf("%s stdin: cat wrote %q, want %q", tc.name, out.String(), tc.stdin)
		}
	}
}

// A program that exits non-zero ends the run with Wait's error, its exit
// code whole. Planted break: Run passing over Wait's error.
func TestRunEndsWithTheExitOfAProgramThatFailed(t *testing.T) {
	err := Run(exec.CommandContext(context.Background(), "sh", "-c", "exit 3"), nil, time.Second, io.Discard, io.Discard)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("a program that exited 3 ended the run with %v", err)
	}
}
