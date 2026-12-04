package extracttest

import (
	"strings"
	"testing"
	"time"
)

// burn spends d of the test process's CPU time.
func burn(d time.Duration) {
	for start := CPUTime(); CPUTime()-start < d; {
	}
}

// A case is timed by CPU time, not by the wall clock: a read that sleeps
// past its bound spends none of it, and passes. Planted break: cpuTimedCall
// timing by time.Now, which failed the sleep.
func TestWithinTimeCountsCPUTimeNotWaiting(t *testing.T) {
	n := 0
	_, _, over := overTime(5*time.Millisecond, func() {
		n++
		time.Sleep(10*time.Millisecond*RaceSlowdown + 50*time.Millisecond)
	}, nil)
	if over != "" || n != 1 {
		t.Errorf("a read that sleeps: %d reads, %q; want one read within its bound", n, over)
	}
}

// A case with a bound fails when every one of three reads spends more CPU
// time than the bound, and one without a bound reads once and is held to
// nothing. Planted breaks: took compared with < 0; the read skipped when
// there is no bound.
func TestWithinTimeHoldsABound(t *testing.T) {
	n := 0
	took, limit, over := overTime(time.Millisecond, func() { n++; burn(15 * time.Millisecond * RaceSlowdown) }, nil)
	if n != reads || limit != time.Millisecond*RaceSlowdown || took <= limit || !strings.Contains(over, "in the fastest of 3 tries, over") {
		t.Errorf("a slow read: %d reads, took %v, limit %v, %q; want %d reads over the limit", n, took, limit, over, reads)
	}
	n = 0
	if _, limit, over := overTime(0, func() { n++ }, nil); n != 1 || limit != 0 || over != "" {
		t.Errorf("no bound: %d reads, limit %v, %q; want one read and no limit", n, limit, over)
	}
}

// A case with a quarter may take ratio times the quarter and a pause: a
// linear read passes, and one far past that fails. Planted break: the
// quarter and the whole swapped, which passed the slow whole.
func TestWithinTimeHoldsTheWholeToItsQuarter(t *testing.T) {
	ms := time.Millisecond
	if _, _, over := overTime(0, func() { burn(4 * ms) }, func() { burn(ms) }); over != "" {
		t.Errorf("a linear read: %q", over)
	}
	_, limit, over := overTime(0, func() { burn(250 * ms) }, func() { burn(ms) })
	if limit < pause || !strings.Contains(over, "times the") {
		t.Errorf("a read past its quarter: limit %v, %q; want it over", limit, over)
	}
}
