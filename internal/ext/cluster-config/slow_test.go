package clusterconfig

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// slowOnly skips t under -race, -short and the mutation tag, and make slow
// runs it once, plain, from the Makefile's SLOW_TESTS, which
// scripts/slowtests lists from the tests that call it. It is for the
// oracle cases make test leaves out: the seven corpora took over 3 minutes
// on a workstation under go test. The plugin runs no goroutine, so the
// race detector checks nothing in them. Under the mutation tag a pass with
// them took 18.3 s against 2.3 s without, for one kill among 17
// survivors, which a unit row now makes (TestK3sANullOrAListKeepsItsShape).
func slowOnly(t *testing.T) {
	t.Helper()
	if testing.Short() || extracttest.RaceEnabled || extracttest.MutationRun {
		t.Skip("too slow under the race detector and the mutation tag; make slow runs it")
	}
}

// raceSample is the share of an oracle corpus make test checks: every
// raceSample-th case, from the first. The slowOnly twin checks the rest,
// so every case runs on every gate.
const raceSample = 16

// sampled is whether case i is among those make test checks.
func sampled(i int) bool { return i%raceSample == 0 }

// unsampled is whether case i is among those the slowOnly twin checks.
func unsampled(i int) bool { return !sampled(i) }
