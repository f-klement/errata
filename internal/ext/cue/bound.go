package cue

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
)

// The bounds of one evaluation. cuelang.org/go takes no context and cannot be
// stopped, so the plugin bounds the process: an evaluation past one is
// abandoned, the reply says which bound it reached, and the process exits
// once it has answered, which ends the evaluation with it. They are
// variables so the tests can lower them.
var (
	// deadline is how long the plugin evaluates one request: below
	// wire.ExtractTimeout, errata's 30 s for an extract, so it still
	// answers before errata kills it.
	deadline = 20 * time.Second
	// memCap is the most Go heap and stack the process may hold while it
	// evaluates, 512 MiB until a measured corpus peak sets it at four
	// times that peak, as internal/heapcap's cap is set.
	memCap uint64 = 512 << 20
	// stackCap is the largest stack one goroutine may grow. Past it the
	// runtime ends the process, which errata reads as a plugin that
	// answered nothing: the rule is unknown.
	stackCap = 256 << 20
	// poll is how often the watchdog reads the heap and stacks.
	poll = 10 * time.Millisecond
)

// limitOnce sets the process's limits once.
var limitOnce sync.Once

// limit sets the runtime's soft memory limit to memCap, so the collector
// works hard before the watchdog fires, and the stack bound to stackCap,
// each only where it lowers a bound already set, as the mutation
// watchdog's own is.
func limit() {
	limitOnce.Do(func() {
		debug.SetMemoryLimit(min(debug.SetMemoryLimit(-1), int64(memCap))) //nolint:gosec // memCap is 512 MiB, far below MaxInt64
		debug.SetMaxStack(min(debug.SetMaxStack(stackCap), stackCap))
	})
}

// bounded is what read returns, or the error of the bound it reached
// first: the deadline, or the memory cap. A panic of read is an error
// too, naming it.
func bounded[T any](what string, read func() (T, error)) (T, error) {
	limit()
	expired := make(chan time.Time, 1)
	var mu sync.Mutex
	// The bounds are read once, here, so a goroutine that outlives the
	// call never reads them while a test sets them again.
	wait, most := deadline, memCap
	why := serve.Late(what, wait)
	stop := make(chan struct{})
	defer close(stop)
	go watch(stop, expired, wait, most, func(heap uint64) {
		mu.Lock()
		defer mu.Unlock()
		why = fmt.Errorf("%s: the evaluation held %d MiB, past the plugin's cap of %d MiB, so errata does not wait for it", what, heap>>20, most>>20)
	})
	return serve.Within(expired, func() (got T, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("%s: the evaluation failed: %v", what, r)
			}
		}()
		return read()
	}, func() error {
		mu.Lock()
		defer mu.Unlock()
		return why
	})
}

// watch sends on expired once wait passes, or once the heap and stacks
// pass most, after calling over with what it read; it ends when stop
// closes.
func watch(stop <-chan struct{}, expired chan<- time.Time, wait time.Duration, most uint64, over func(uint64)) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	var m runtime.MemStats
	for {
		select {
		case <-stop:
			return
		case t := <-timer.C:
			expired <- t
			return
		case t := <-tick.C:
			runtime.ReadMemStats(&m)
			if held := heldBy(&m); past(held, most) {
				// HeapAlloc counts garbage the collector has not swept
				// yet, such as an earlier evaluation's, so the cap is
				// judged on what a collection leaves live.
				runtime.GC()
				runtime.ReadMemStats(&m)
				if held = heldBy(&m); !past(held, most) {
					continue
				}
				over(held)
				expired <- t
				return
			}
		}
	}
}

// heldBy is what the evaluation holds by m: the heap and the stacks.
func heldBy(m *runtime.MemStats) uint64 { return m.HeapAlloc + m.StackInuse }

// past reports whether held is past the cap most.
func past(held, most uint64) bool { return held > most }
