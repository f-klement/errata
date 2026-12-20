package proto

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// slowOnly skips t under -race, -short and Gremlins' mutation tag, and make
// slow runs it once, plain, from the Makefile's SLOW_TESTS, which
// scripts/slowtests lists from the tests that call it. It is for a test
// that times reads of files of tens of thousands of statements, which the
// race detector and a mutant's watchdog slow too much to compare.
func slowOnly(t *testing.T) {
	t.Helper()
	if testing.Short() || raceEnabled || mutationRun {
		t.Skip("it times reads of large files; make slow runs it")
	}
}

// The checks of a file's options and reservations cost time linear in the
// file: a file of n builtin options at the top, or of n reserved names, n
// reserved numbers or n extension ranges and then n fields, reads in at
// most 8 times the CPU time of the file of a quarter of n and a pause
// (extracttest.WithinTime), where a check that compares each with each one
// before it takes 16 times. At n = 16000 such a check took 0.5 to 1 s, and
// at the token limit it would take minutes. Planted breaks: once scanning
// the list's options; reuse scanning the reserved names; holder scanning
// every range.
func TestTheChecksCostTimeLinearInTheFile(t *testing.T) {
	slowOnly(t)
	const n = 32000
	lines := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	fields := func(n int) string { return lines(n, "  optional int32 f%[1]d = 2000%[1]d;\n") }
	for name, shape := range map[string]func(int) string{
		"builtin options": func(n int) string { return lines(n, "option o%d = 1;\n") },
		"reserved names": func(n int) string {
			return "message M {\n" + lines(n, "  reserved \"r%d\";\n") + fields(n) + "}\n"
		},
		"reserved numbers": func(n int) string {
			return "message M {\n" + lines(n, "  reserved 1%07d;\n") + fields(n) + "}\n"
		},
		"extension ranges": func(n int) string {
			return "message M {\n" + lines(n, "  extensions 1%07d;\n") + fields(n) + "}\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			extracttest.WithinTime(t, 0, parses(t, shape(n)), parses(t, shape(n/4)))
		})
	}
}

// parses is a parse of src, which must parse.
func parses(t *testing.T, src string) func() {
	t.Helper()
	return func() {
		if _, _, err := parse(accepttest.File("f.proto", "syntax = \"proto2\";\n"+src), 32<<20); err != nil {
			t.Fatal(err)
		}
	}
}
