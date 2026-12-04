package extracttest

import (
	"testing"
	"time"
)

// A case measured past OtherBound carries its own Bound, and both runners
// read it. RunShapes once took OtherBound for every case, whatever its
// Bound.
func TestBoundIsTheCasesOwnOrOtherBound(t *testing.T) {
	if got := boundOf(Replay[struct{}]{}); got != OtherBound {
		t.Errorf("a case with no Bound: %v, want OtherBound, %v", got, OtherBound)
	}
	if got := boundOf(Replay[struct{}]{Bound: 3500 * time.Millisecond}); got != 3500*time.Millisecond {
		t.Errorf("a case with a Bound of 3.5 s: %v", got)
	}
}

// A read over its bound is read again, up to three times, and judged by its
// fastest: a linear shape a loaded node slowed failed CI at 1.07 s against
// 1 s, and three runs at once on builder took one to 1.6 s. A read within
// its bound is read once, and one over it every time stays over it.
func TestFastestReadsAgainOnlyWhileOverTheBound(t *testing.T) {
	for _, c := range []struct {
		name  string
		times []time.Duration
		reads int
		best  time.Duration
	}{
		{"within the bound", []time.Duration{900 * time.Millisecond, 0, 0}, 1, 900 * time.Millisecond},
		{"slowed once", []time.Duration{1500 * time.Millisecond, 600 * time.Millisecond, 0}, 2, 600 * time.Millisecond},
		{"over the bound every time", []time.Duration{3 * time.Second, 2 * time.Second, 4 * time.Second}, 3, 2 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := 0
			got, best, err := fastest(time.Second, func() (int, time.Duration, error) {
				n++
				return n, c.times[n-1], nil
			})
			if got != 1 || err != nil {
				t.Errorf("values of read %d, error %v; want the first read's", got, err)
			}
			if n != c.reads || best != c.best {
				t.Errorf("%d reads, the fastest %v; want %d, %v", n, best, c.reads, c.best)
			}
		})
	}
}

// ci/replay-load.sh reads a case's time and bound from this line under -v,
// and its test in ci/test-ci.sh feeds it lines of this form. The planted
// break: "%v of %v", which the script's table read as no time at all.
func TestTookLineIsTheFormReplayLoadParses(t *testing.T) {
	if got := tookLine(412*time.Millisecond, 2*time.Second); got != "took 412ms, bound 2s" {
		t.Errorf("tookLine = %q, want %q", got, "took 412ms, bound 2s")
	}
}

// A full case may take eight times its quarter, and a tenth of a second
// more. Planted breaks: four times, which a linear read can reach; no
// pause.
func TestAFullCaseMayTakeEightTimesItsQuarter(t *testing.T) {
	if got := limitOf(50 * time.Millisecond); got != 500*time.Millisecond {
		t.Errorf("limitOf(50ms) = %v, want 500ms", got)
	}
}

// The pairs are read again while the whole is over its limit, up to three
// times, each judged by its fastest: a pair slowed once passes on the
// next, and a quadratic read is over every time. A pair within its limit
// is read once. Planted breaks: no read after the first; the slowest
// whole kept.
func TestAgainstQuarterReadsAgainOnlyWhileOver(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		name           string
		quarter, whole []time.Duration
		pairs          int
		bestQ, bestW   time.Duration
	}{
		{"linear", []time.Duration{10 * ms}, []time.Duration{40 * ms}, 1, 10 * ms, 40 * ms},
		{"slowed once", []time.Duration{10 * ms, 12 * ms}, []time.Duration{900 * ms, 45 * ms}, 2, 10 * ms, 45 * ms},
		{"quadratic", []time.Duration{100 * ms, 90 * ms, 110 * ms}, []time.Duration{1600 * ms, 1500 * ms, 1700 * ms}, 3, 90 * ms, 1500 * ms},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, m := 0, 0
			p := againstQuarter(func() (int, time.Duration, error) {
				n++
				return -n, c.quarter[n-1], nil
			}, func() (int, time.Duration, error) {
				m++
				return m, c.whole[m-1], nil
			})
			if p.got != 1 || p.err != nil || p.quarterErr != nil {
				t.Errorf("values of read %d, errors %v, %v; want the first read's", p.got, p.err, p.quarterErr)
			}
			if n != c.pairs || m != c.pairs || p.quarter != c.bestQ || p.whole != c.bestW {
				t.Errorf("%d and %d reads, the fastest %v and %v; want %d pairs, %v and %v", n, m, p.quarter, p.whole, c.pairs, c.bestQ, c.bestW)
			}
		})
	}
}
