package jsonnet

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

// Garbage does not count against the cap: the watchdog does not fire
// while the heap holds more garbage than the cap, which the collector has
// not swept, and the evaluation little. Planted break: watch judging the
// heap without a collection, which fired for the garbage.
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
// Planted break: watch never arming its timer, which waited for the
// whole evaluation.
func TestAnEvaluationPastTheDeadlineIsUnknown(t *testing.T) {
	defer func(d time.Duration) { deadline = d }(deadline)
	deadline = 50 * time.Millisecond
	defer settle(t)
	code := "{ v: std.sum([std.length(std.range(1, 2000)) for i in std.range(1, 20000)]) }\n"
	wantContains(t, read(t, specOf("v", opts{}), files("main.jsonnet", code)...), "error: ", "main.jsonnet: not read within 50ms")
}

// An evaluation whose heap passes the cap is unknown, naming the cap, and
// errata does not wait for it to end. Planted break: watch reading only
// the stacks, which let the evaluation finish.
func TestAnEvaluationPastTheMemoryCapIsUnknown(t *testing.T) {
	defer func(c uint64) { memCap = c }(memCap)
	memCap = 32 << 20
	defer settle(t)
	code := "{ v: std.length(std.join(',', std.makeArray(150000, function(i) std.toString(i)))) }\n"
	wantContains(t, read(t, specOf("v", opts{}), files("main.jsonnet", code)...), "error: ", "past the plugin's cap of 32 MiB")
}

// A panic in an evaluation is unknown, naming it. Planted break: bounded
// without its recover, which ended the test binary.
func TestAPanicIsUnknown(t *testing.T) {
	_, err := bounded("main.jsonnet", func() (int, error) { panic("boom") })
	if err == nil || !strings.Contains(err.Error(), "main.jsonnet: the evaluation failed: boom") {
		t.Fatalf("got %v, want the panic named", err)
	}
	got, err := bounded("main.jsonnet", func() (int, error) { return 3, errors.New("no") })
	if got != 3 || err == nil {
		t.Fatalf("got %d, %v; want read's own result", got, err)
	}
}

// jsonnet's own stack bound is the jsonnet command's 500 frames.
func TestDeepRecursionFailsAsJsonnetFails(t *testing.T) {
	code := "local f(n) = if n == 0 then 0 else 1 + f(n - 1);\n{ v: f(600), w: f(400) }\n"
	wantContains(t, read(t, specOf("v", opts{}), files("main.jsonnet", code)...), "error: ", "max stack frames exceeded")
	want(t, read(t, specOf("w", opts{}), files("main.jsonnet", code)...), "main.jsonnet:2=400")
}
