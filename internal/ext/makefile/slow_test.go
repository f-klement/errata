package makefile

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// slowOnly skips t under -race and -short, and make slow runs it once,
// plain, from the Makefile's SLOW_TESTS, which scripts/slowtests lists from
// the tests that call it. It is for the oracle cases make test leaves out:
// the four oracle tables took 73 s of the package's 138 s under make
// test's flags on builder, alone, and the package passed the gate's 4
// minutes beside the other packages. The reader runs no goroutine, so the
// race detector checks nothing in them. Unlike the slowOnly of most
// packages it does not skip under the mutation tag: the oracle cases kill
// mutants no other test does, and Gremlins ran them all before they were
// split.
func slowOnly(t *testing.T) {
	t.Helper()
	if testing.Short() || extracttest.RaceEnabled {
		t.Skip("too slow under the race detector; make slow runs it")
	}
}

// raceSample is the share of an oracle corpus make test checks: every
// raceSample-th case, from the first. Each oracle test's slowOnly twin
// checks the rest, so every case runs on every gate, and both run under
// mutation.
const raceSample = 8

// sampled is whether case i is among those make test checks.
func sampled(i int) bool { return i%raceSample == 0 }

// unsampled is whether case i is among those the slowOnly twin checks.
func unsampled(i int) bool { return !sampled(i) }
