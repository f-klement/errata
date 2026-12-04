package gemspec

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The read takes time in proportion to the file: each statement's end and
// modifier are found once for the file, not once for each call on the
// block's parameter. A chain of assignments, s.name = s.name = ... "x",
// puts every call in one statement, where a walk to the statement's end
// from each call costs the chain's length squared; lines of assignments
// are the common shape. Each shape's CPU time is held to a ratio, so that
// it holds on a loaded node: a quarter of the input is read too, and the
// whole may take at most eight times as long and a pause
// (extracttest.WithinTime). A linear read takes about four times, and a
// quadratic one sixteen. A list of authors, one a line, gives a value on each line, whose line
// numbers are counted once for the file. Planted breaks: statementOf
// finding every statement's end again at each call; read counting each
// value's line from the file's start, which took 2.5 s of a read of
// 100,000 values (train 17).
func TestTheReadIsLinearInTheFile(t *testing.T) {
	chain := func(n int) string {
		return block("s.name = " + strings.Repeat("s.name = ", n) + `"x"`)
	}
	lines := func(n int) string {
		return block(strings.Repeat("s.name = \"x\"\n", n))
	}
	authors := func(n int) string {
		return block("s.authors = %w[\n" + strings.Repeat("ann\n", n) + "]")
	}
	name := spec{attribute: "name"}
	for _, c := range []struct {
		name  string
		spec  spec
		input func(int) string
		size  int
	}{
		{"a chain of assignments", name, chain, 4096},
		{"lines of assignments", name, lines, 8192},
		{"a list of authors, one a line", spec{attribute: "authors"}, authors, 65536},
	} {
		t.Run(c.name, func(t *testing.T) {
			extracttest.WithinTime(t, 0, reading(t, c.spec, c.input(c.size)), reading(t, c.spec, c.input(c.size/4)))
		})
	}
}

// reading is a read of what s names from data, which must give a value.
func reading(t *testing.T, s spec, data string) func() {
	t.Helper()
	return func() {
		vals, err := s.read(wire.File{Path: "f.gemspec", Data: []byte(data)}, wire.MaxValues)
		if err != nil || len(vals) == 0 {
			t.Fatalf("got %v, %v, want a value", vals, err)
		}
	}
}
