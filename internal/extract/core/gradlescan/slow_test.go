package gradlescan

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// slowOnly skips t under -race and -short, and make slow runs it once,
// plain, from the Makefile's SLOW_TESTS, which scripts/slowtests lists from
// the tests that call it. It is for the linear cost test, which -race with
// make test's coverage made eight to eleven times slower (#472). Unlike the
// slowOnly of most packages it does not skip under the mutation tag: the
// test ran on every mutant before it moved here, and its package's floors
// count the mutants it kills.
func slowOnly(t *testing.T) {
	t.Helper()
	if testing.Short() || extracttest.RaceEnabled {
		t.Skip("too slow under the race detector; make slow runs it")
	}
}
