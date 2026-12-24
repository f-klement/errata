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

// heavy is a package whose v takes 40000 list items to compute: a third of a
// second and near 90 MiB, under the mutation run's heap cap.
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

// An evaluation past the deadline is unknown, naming the deadline.
// Planted break: watch never arming its timer.
func TestAnEvaluationPastTheDeadlineIsUnknown(t *testing.T) {
	defer func(d time.Duration) { deadline = d }(deadline)
	deadline = 50 * time.Millisecond
	defer settle(t)
	wantContains(t, read(t, specOf("v", opts{}), files("main.cue", heavy)...), "error: ", "main.cue: not read within 50ms")
}

// An evaluation whose heap passes the cap is unknown, naming the cap, and
// errata does not wait for it to end. Planted break: watch reading only
// the stacks.
func TestAnEvaluationPastTheMemoryCapIsUnknown(t *testing.T) {
	defer func(c uint64) { memCap = c }(memCap)
	memCap = 32 << 20
	defer settle(t)
	wantContains(t, read(t, specOf("v", opts{}), files("main.cue", heavy)...), "error: ", "past the plugin's cap of 32 MiB")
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
