package extracttest

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
)

// Replay is one input measured against the extractors' earlier limits,
// rebuilt by its shape: what reading it must give. S is the spec of the
// reader it is read with.
type Replay[S any] struct {
	Name string
	Spec S // its file is f
	Body func() string
	// Either Values is the count of values and Last the text of the last
	// one, or Refused is the whole message.
	Values  int
	Last    string
	Refused string
	// TimeLimit replaces a regex search's time limit, so a refusal on time
	// comes fast.
	TimeLimit time.Duration
	// Bound is the most time reading the input may take, without -race, at
	// the fastest of up to three reads (fastest). A full case sets none: its
	// Quarter bounds it.
	Bound time.Duration
	// Full marks a case at the size measured against its quadratic pass,
	// which only make slow runs: -race slows it past make test's time. A
	// case of the same shape at a smaller size stays in make test, within
	// OtherBound.
	Full bool
	// Quarter is a full case's input at a quarter of the work, of the same
	// shape, which must read without an error. The full input may take at
	// most ratio times its CPU time, and a pause more (againstQuarter), so
	// the bound holds on a node of any speed: a quadratic read takes about
	// sixteen times as long, and a linear one four times, up to seven where
	// the quarter reads in a few milliseconds, which the pause covers:
	// beside 200 busy loops jsonc's linear reads took 6.2 and 6.8 times
	// their quarters of 12 and 10 ms. Each read is timed by the CPU time of
	// the test process (CPUTime), which the other processes on a loaded node
	// do not add to: on wall time, beside 200 busy loops at -cpu 1, a linear
	// read of jsonc, toml and yaml each took more than eight times its
	// quarter in one of three runs. CPU time counts no child process and no
	// time spent waiting, so a full case's reader must do its work in the
	// test process.
	Quarter func() string
}

// ratio is how many times as long as its Quarter a full case may take.
const ratio = 8

// pause is the time a full case may take past ratio times its Quarter's,
// for a collection or a pause of the runtime in a read of a few
// milliseconds.
const pause = 100 * time.Millisecond

// OtherBound is the bound of a case that sets none: none of those replays a
// quadratic pass, so it stops a read gone badly wrong and was measured
// against no slow pass. It was 1 s until shell's deep pipelines took 1.06 s
// in CI beside two other pipelines. On 2026-10-26, with three runs of every
// package's replays at once on builder, the slowest of them, shell's
// assignments at 1 MiB, took 1.44 s at the fastest of three reads, and the
// slowest under -race at make test's size 0.39 s.
const OtherBound = 2 * time.Second

// boundOf is c's Bound, or OtherBound when it sets none.
func boundOf[S any](c Replay[S]) time.Duration {
	if c.Bound == 0 {
		return OtherBound
	}
	return c.Bound
}

// reads is how many times fastest reads an input that keeps going over its
// bound.
const reads = 3

// fastest reads with read, and again while the read takes more than bound,
// up to reads times. A linear read that a loaded node slows passes on a
// later read, and a quadratic one is slow every time: on 2026-10-26 three
// concurrent runs on builder took shell's and jenkins' linear shapes to
// 1.6 s against their bound of 1 s. It returns the first read's values and
// error, and the fastest read's time.
func fastest[V any](bound time.Duration, read func() (V, time.Duration, error)) (V, time.Duration, error) {
	got, best, err := read()
	for i := 1; i < reads && best > bound; i++ {
		_, took, _ := read()
		best = min(best, took)
	}
	return got, best, err
}

// logTook logs the time a case was judged by and its bound. go test prints
// it under -v and on a failure only.
func logTook(t *testing.T, took, bound time.Duration) {
	t.Helper()
	t.Log(tookLine(took, bound))
}

// tookLine is the line logTook logs, in the one form ci/replay-load.sh
// parses.
func tookLine(took, bound time.Duration) string {
	return fmt.Sprintf("took %v, bound %v", took, bound)
}

// timed is a read of root with e that gives its time.
func timed(e check.Extractor, root string) func() ([]check.Value, time.Duration, error) {
	return func() ([]check.Value, time.Duration, error) {
		start := time.Now()
		got, err := e.Extract(context.Background(), root)
		return got, time.Since(start), err
	}
}

// RunReplays reads the cases whose Full is full, each with the extractor
// build makes of its spec, from a file named f: a full case against its
// Quarter, any other within its Bound or OtherBound.
func RunReplays[S any](t *testing.T, build func(S) (check.Extractor, error), cases []Replay[S], full bool) {
	t.Helper()
	for _, c := range cases {
		if c.Full != full {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			if MutationRun && c.TimeLimit == 0 {
				// Under Gremlins only the cases of the regex clock run: the
				// others bound the time of a whole parse, which no mutant of
				// an operator was seen to change, and cost a second a mutant.
				t.Skip("make test runs it; Gremlins runs the cases that stop on the clock")
			}
			e, err := build(c.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if c.TimeLimit > 0 {
				e = withTimeLimit(t, e, c.TimeLimit)
			}
			read := withinBound[S]
			if c.Full {
				read = withinQuarter[S]
			}
			got, err := read(t, e, c)
			switch {
			case c.Refused != "":
				if err == nil || !strings.HasPrefix(err.Error(), c.Refused) {
					t.Errorf("error %v, want %q", err, c.Refused)
				}
			case err != nil:
				t.Errorf("error %v, want %d values", err, c.Values)
			case len(got) != c.Values || got[len(got)-1].Text != c.Last:
				t.Errorf("%d values, %s; want %d, the last %q", len(got), Texts(got[max(0, len(got)-3):]), c.Values, c.Last)
			}
		})
	}
}

// fileF is a repository of one file, f, that holds body.
func fileF(t *testing.T, body string) string {
	t.Helper()
	return Repo(t, map[string]string{"f": body})
}

// withinBound reads c's input with e, the fastest of up to three reads
// within its Bound or OtherBound, and returns the first read's values and
// error.
func withinBound[S any](t *testing.T, e check.Extractor, c Replay[S]) ([]check.Value, error) {
	t.Helper()
	bound := boundOf(c) * RaceSlowdown
	got, took, err := fastest(bound, timed(e, fileF(t, c.Body())))
	logTook(t, took, bound)
	if took > bound {
		t.Errorf("took %v, over %v", took, bound)
	}
	return got, err
}

// withinQuarter reads c's input and its Quarter with e (againstQuarter),
// fails when the input took more than ratio times its Quarter and a pause,
// and returns the first read's values and error.
func withinQuarter[S any](t *testing.T, e check.Extractor, c Replay[S]) ([]check.Value, error) {
	t.Helper()
	if c.Quarter == nil {
		t.Fatal("a full case has no Quarter to be held to")
	}
	r := againstQuarter(cpuTimed(e, fileF(t, c.Quarter())), cpuTimed(e, fileF(t, c.Body())))
	logTook(t, r.whole, limitOf(r.quarter))
	if r.quarterErr != nil {
		t.Errorf("a quarter of the input: error %v", r.quarterErr)
	}
	if limit := limitOf(r.quarter); r.whole > limit {
		t.Errorf("took %v of CPU, over %v, %d times the %v of a quarter of the input and %v", r.whole, limit, ratio, r.quarter, pause)
	}
	return r.got, r.err
}

// cpuTimed is a read of root with e that gives the CPU time the test
// process spent on it.
func cpuTimed(e check.Extractor, root string) func() ([]check.Value, time.Duration, error) {
	return func() ([]check.Value, time.Duration, error) {
		start := CPUTime()
		got, err := e.Extract(context.Background(), root)
		return got, CPUTime() - start, err
	}
}

// limitOf is the most a full case may take when its Quarter took quarter.
func limitOf(quarter time.Duration) time.Duration {
	return ratio*quarter + pause
}

// paired is what againstQuarter gives: the first read's values and error,
// the first read of the quarter's error, and the fastest time of each.
type paired[V any] struct {
	got             V
	err, quarterErr error
	whole, quarter  time.Duration
}

// againstQuarter reads the quarter and then the whole, and again while the
// fastest whole takes more than limitOf the fastest quarter, up to reads
// times. A read that a collection or a cold cache slowed passes on a later
// pair, and a quadratic one is over every time.
func againstQuarter[V any](quarter, whole func() (V, time.Duration, error)) paired[V] {
	var p paired[V]
	for i := range reads {
		_, q, qerr := quarter()
		got, w, err := whole()
		if i == 0 {
			p = paired[V]{got: got, err: err, quarterErr: qerr, whole: w, quarter: q}
		}
		p.whole, p.quarter = min(p.whole, w), min(p.quarter, q)
		if p.whole <= limitOf(p.quarter) {
			break
		}
	}
	return p
}

// withTimeLimit is e with its TimeLimit field set to d: the regex search's,
// which this package cannot name, since core's own tests import it.
func withTimeLimit(t *testing.T, e check.Extractor, d time.Duration) check.Extractor {
	t.Helper()
	v := reflect.New(reflect.TypeOf(e)).Elem()
	v.Set(reflect.ValueOf(e))
	if v.Kind() != reflect.Struct || !v.FieldByName("TimeLimit").CanSet() {
		t.Fatalf("a case with a time limit builds %T, which has no TimeLimit to set", e)
	}
	v.FieldByName("TimeLimit").Set(reflect.ValueOf(d))
	ex, ok := v.Interface().(check.Extractor)
	if !ok {
		t.Fatalf("%T is no longer an extractor", e)
	}
	return ex
}

// RunShapes reads each case, a dense shape of a file, from the file fileOf
// names, within its Bound or OtherBound. Last is a prefix of the last
// value's text: a shape's last value may be as long as the file.
func RunShapes[S any](t *testing.T, build func(S) (check.Extractor, error), cases []Replay[S], fileOf func(S) string) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			root := Repo(t, map[string]string{fileOf(c.Spec): c.Body()})
			e, err := build(c.Spec)
			if err != nil {
				t.Fatal(err)
			}
			bound := boundOf(c)
			got, took, err := fastest(bound*RaceSlowdown, timed(e, root))
			logTook(t, took, bound*RaceSlowdown)
			if took > bound*RaceSlowdown {
				t.Errorf("took %v, over %v", took, bound*RaceSlowdown)
			}
			switch {
			case c.Refused != "":
				if err == nil || !strings.HasPrefix(err.Error(), c.Refused) {
					t.Errorf("error %v, want %q", err, c.Refused)
				}
			case err != nil:
				t.Errorf("error %v", err)
			case len(got) != c.Values || (c.Values > 0 && !strings.HasPrefix(got[len(got)-1].Text, c.Last)):
				t.Errorf("%d values, want %d", len(got), c.Values)
			}
		})
	}
}
