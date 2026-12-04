package extracttest

import (
	"fmt"
	"testing"
	"time"
)

// WithinTime holds one case of a bounds test to its time, by the CPU time
// of the test process (CPUTime), which other processes on a loaded node do
// not add to. read reads the case's input and checks what it gives; quarter,
// when not nil, does the same for a quarter of the input, of the same shape.
//
// With a quarter, the input may take ratio times the quarter and a pause
// (againstQuarter). Without one, read runs once, and with a bound above 0
// up to three times, until a read takes no more than bound times
// RaceSlowdown (fastest). CPU time counts no child process and no time spent
// waiting, so read must do its work in the test process. Beside 200 busy
// loops at -cpu 1, on wall time, mdparse's tag of a million attributes took
// 3.75 s against its 1 s at the fastest of three reads, and text's unclosed
// code spans 12.8 s against 10 s under -race.
func WithinTime(t *testing.T, bound time.Duration, read, quarter func()) {
	t.Helper()
	took, limit, over := overTime(bound, read, quarter)
	if limit > 0 {
		logTook(t, took, limit)
	}
	if over != "" {
		t.Error(over)
	}
}

// overTime reads as WithinTime says and returns the time the case was
// judged by, the limit it was held to, 0 for none, and why it is over the
// limit, "" when it is not.
func overTime(bound time.Duration, read, quarter func()) (took, limit time.Duration, over string) {
	if quarter != nil {
		r := againstQuarter(cpuTimedCall(quarter), cpuTimedCall(read))
		limit = limitOf(r.quarter)
		if r.whole > limit {
			over = fmt.Sprintf("took %v of CPU, over %v, %d times the %v of a quarter of the input and %v", r.whole, limit, ratio, r.quarter, pause)
		}
		return r.whole, limit, over
	}
	if bound == 0 {
		read()
		return 0, 0, ""
	}
	limit = bound * RaceSlowdown
	if _, took, _ = fastest(limit, cpuTimedCall(read)); took > limit {
		over = fmt.Sprintf("took %v of CPU in the fastest of %d tries, over %v", took, reads, limit)
	}
	return took, limit, over
}

// cpuTimedCall is read as fastest and againstQuarter take it, giving the
// CPU time the test process spent on it.
func cpuTimedCall(read func()) func() (struct{}, time.Duration, error) {
	return func() (struct{}, time.Duration, error) {
		start := CPUTime()
		read()
		return struct{}{}, CPUTime() - start, nil
	}
}
