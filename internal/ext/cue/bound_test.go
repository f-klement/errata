package cue

import (
	"errors"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
)

// settle waits until every evaluation a test abandoned has ended, so it
// does not run on into the tests after it.
func settle(t *testing.T) {
	t.Helper()
	for serve.Reads() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
}

// heavy is a package whose v takes 40000 list items to compute: some tens
// of milliseconds on a fast node and near 90 MiB, under the mutation
// run's heap cap.
const heavy = "package p\n\nimport \"list\"\n\nv: len([for i in list.Range(0, 200, 1) for j in list.Range(0, 200, 1) {i + j}])\n"

// Garbage does not count against the cap: the watchdog does not fire
// while the heap holds more garbage than the cap, which the collector has
// not swept. Planted break: watch judging the heap without a collection.
func TestGarbageDoesNotCountAgainstTheCap(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	junk := make([][]byte, 96)
	for i := range junk {
		junk[i] = make([]byte, 1<<20)
	}
	junk = nil
	stop, expired := make(chan struct{}), make(chan time.Time, 1)
	fired := make(chan uint64, 1)
	go watch(stop, expired, time.Hour, 64<<20, func(held uint64) { fired <- held })
	select {
	case held := <-fired:
		t.Fatalf("the watchdog fired at %d MiB of garbage", held>>20)
	case <-time.After(10 * poll):
	}
	close(stop)
	_ = junk
}

// blocked is the error bounded returns for an evaluation that holds
// held bytes live and does not end until the test lets it go, so a bound
// it reaches is reached first on any node however fast it evaluates; the
// minute is how long the test waits for a bound of 50 ms or one poll.
func blocked(t *testing.T, held int) error {
	t.Helper()
	defer settle(t)
	release := make(chan struct{})
	defer close(release)
	got := make(chan error, 1)
	go func() {
		_, err := bounded("main.cue", func() (int, error) {
			live := make([]byte, held)
			<-release
			runtime.KeepAlive(live)
			return len(live), nil
		})
		got <- err
	}()
	select {
	case err := <-got:
		return err
	case <-time.After(time.Minute):
		t.Fatal("the evaluation was still waited on a minute past its bounds")
		return nil
	}
}

// An evaluation past the deadline is unknown, naming the deadline.
// Planted break: watch never arming its timer, which waited for the
// whole evaluation.
func TestAnEvaluationPastTheDeadlineIsUnknown(t *testing.T) {
	defer func(d time.Duration) { deadline = d }(deadline)
	deadline = 50 * time.Millisecond
	if err := blocked(t, 0); err == nil || !strings.Contains(err.Error(), "main.cue: not read within 50ms,") {
		t.Fatalf("got %v, want the deadline named", err)
	}
}

// An evaluation whose heap passes the cap is unknown, naming the cap, and
// errata does not wait for it to end. The deadline is 2 s, 200 polls, so a
// cap that never fires fails on the deadline's message within mutation's
// limit for one mutant rather than at the default 20 s. Planted breaks:
// watch reading only the stacks; the cap's second look negated.
func TestAnEvaluationPastTheMemoryCapIsUnknown(t *testing.T) {
	defer func(c uint64, d time.Duration) { memCap, deadline = c, d }(memCap, deadline)
	memCap, deadline = 32<<20, 2*time.Second
	if err := blocked(t, 64<<20); err == nil || !strings.Contains(err.Error(), "past the plugin's cap of 32 MiB") {
		t.Fatalf("got %v, want the cap named", err)
	}
}

// A request is evaluated under the bounds: one past a deadline of a
// nanosecond is unknown, naming the deadline. The evaluation takes tens of
// milliseconds on a fast node and the timer fires at once, so only a
// read that does not go through bounded finishes first. Planted break:
// the request read without bounded.
func TestARequestIsEvaluatedUnderTheBounds(t *testing.T) {
	defer func(d time.Duration) { deadline = d }(deadline)
	deadline = time.Nanosecond
	defer settle(t)
	wantContains(t, read(t, specOf("v", opts{}), files("main.cue", heavy)...), "error: ", "main.cue: not read within 1ns")
}

// A panic in an evaluation is unknown, naming it. Planted break: bounded
// without its recover.
func TestAPanicIsUnknown(t *testing.T) {
	_, err := bounded("main.cue", func() (int, error) { panic("boom") })
	if err == nil || !strings.Contains(err.Error(), "main.cue: the evaluation failed: boom") {
		t.Fatalf("got %v, want the panic named", err)
	}
	got, err := bounded("main.cue", func() (int, error) { return 3, errors.New("no") })
	if got != 3 || err == nil {
		t.Fatalf("got %d, %v; want read's own result", got, err)
	}
}
