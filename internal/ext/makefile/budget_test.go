package makefile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A value that doubles 25 times passes max_bytes, 1 MiB, which the read
// refuses as it expands; a chain of recursive variables that each expand
// the one before twice inside $(info ...) gives nothing but costs 2^18
// expansions, about 5 MiB of text, which the read refuses at its budget of
// 64 bytes for each byte of a max_bytes of 4 KiB; and a file of many
// assignments that refer to the one before reads in time linear in its
// size (extracttest.WithinTime, with a quarter of the lines as its
// quarter). Planted breaks: spend counting nothing; expand checking no
// length. Each guard alone fails its own case, and neither break runs
// long or past the pod's memory. The chain was 2^22 expansions at a
// max_bytes of 1 MiB, which spent the whole 64 MiB budget before it was
// refused: 57 s under make test's flags on builder, and past the gate's 4
// minutes beside the other packages.
func TestTheReadIsBounded(t *testing.T) {
	t.Run("doubling", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("V0 := x\n")
		for i := 1; i <= 25; i++ {
			fmt.Fprintf(&b, "V%d := $(V%d)$(V%d)\n", i, i-1, i-1)
		}
		got := strings.Join(cells(ext.Extract(t, `{"variable":"V25"}`, accepttest.File("Makefile", b.String()))), "")
		if !strings.HasPrefix(got, "error: expanding a value passes 1048576 bytes") {
			t.Errorf("doubling 25 times: %.200q", got)
		}
	})
	t.Run("expansions", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("C0 = x\n")
		for i := 1; i <= 18; i++ {
			fmt.Fprintf(&b, "C%d = $(info $(C%d)$(C%d))\n", i, i-1, i-1)
		}
		b.WriteString("V := $(C18)\n")
		r := spec{variable: "V", dialect: &gnu}.resolve([]wire.File{accepttest.File("Makefile", b.String())}, 4<<10)
		if r.Error == nil || !strings.Contains(*r.Error, "for each byte of max_bytes") {
			t.Errorf("2^18 expansions: %+v", r)
		}
	})
	t.Run("chain", func(t *testing.T) {
		chain := func(n int) func() {
			var c strings.Builder
			c.WriteString("V0 := x\n")
			for i := 1; i < n; i++ {
				fmt.Fprintf(&c, "V%d := $(V%d)\nt%d: $(V%d)\n\techo $$x\n", i, i-1, i, i)
			}
			s := spec{variable: fmt.Sprintf("V%d", n-1), dialect: &gnu}
			files := []wire.File{accepttest.File("Makefile", c.String())}
			return func() {
				if r := s.resolve(files, 1<<26); len(r.Values) != 1 || *r.Values[0].Text != "x" {
					t.Errorf("the chain of %d: %+v", n, r)
				}
			}
		}
		extracttest.WithinTime(t, 0, chain(40000), chain(10000))
	})
}

// shapes are the hostile Makefiles the review of #59 measured, each built
// at a size n: a value of n quoted #s; a value continued over n lines; one
// rule line of n targets and n recipe lines; a static pattern rule of n
// targets and n prerequisites; and a Makefile of n comment lines that
// includes itself twice inside a conditional. Each was quadratic or worse.
var shapes = []struct {
	name, query, recipe string
	text                func(n int) string
}{
	{"quoted #s", "V", "", func(n int) string { return "V = " + strings.Repeat(`\#`, n) + "\n" }},
	{"continued lines", "V", "", func(n int) string { return "V = a\\\n" + strings.Repeat("a\\\n", n) + "\n" }},
	{"targets by recipe lines", "t0", ".", func(n int) string {
		return strings.Join(words("t", n), " ") + ": p\n" + strings.Repeat("\techo x\n", n)
	}},
	{"static pattern", "t0", "", func(n int) string {
		return strings.Join(words("t", n), " ") + ": t%: " + strings.Join(words("p", n), " ") + "\n"
	}},
	{"self-include", "V", "", func(n int) string {
		return "V = 1\nifdef X\ninclude Makefile\ninclude Makefile\nendif\n" + strings.Repeat("# a comment line\n", n/16)
	}},
}

// words are prefix0 to prefix<n-1>.
func words(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

// Each shape reads in time linear in its size, against a quarter of it
// (extracttest.WithinTime): 40000 quoted #s, 40000 continued lines, 4000
// targets by 4000 recipe lines, 4000 targets by 4000 prerequisites, and a
// self-include padded to 68 KB, each read with max_bytes of 1 MiB, which
// none comes near. A read that hangs fails after a minute, which no load
// comes near, and one that passes the budget fails at once. Planted breaks: stop rebuilding the line at
// each quoted byte; splitLogical joining with +=; addRecipe giving each
// rule a list of its own; addRule building each target's prerequisites;
// includePath reading includes on past maxDepth.
func TestHostileShapesReadInLinearTime(t *testing.T) {
	sizes := map[string]int{"quoted #s": 40000, "continued lines": 40000, "targets by recipe lines": 4000, "static pattern": 4000, "self-include": 68000}
	for _, sh := range shapes {
		t.Run(sh.name, func(t *testing.T) {
			read := func(n int) func() {
				s := spec{dialect: &gnu}
				if sh.query == "V" {
					s.variable = sh.query
				} else {
					s.target = sh.query
				}
				if sh.recipe != "" {
					s.recipe = anyLine
				}
				files := []wire.File{accepttest.File("Makefile", sh.text(n))}
				return func() {
					done := make(chan wire.ExtractReply, 1)
					go func() { done <- s.resolve(files, 1<<20) }()
					select {
					case r := <-done:
						if r.Error != nil || len(r.Values) == 0 {
							t.Errorf("%d: %+v", n, r)
						}
					case <-time.After(time.Minute):
						t.Fatalf("%d: still reading after a minute", n)
					}
				}
			}
			n := sizes[sh.name]
			extracttest.WithinTime(t, 0, read(n), read(n/4))
		})
	}
}

// A Makefile that includes f0.mk twice, each fN.mk including the next twice
// down to f20.mk, reads 2^21 files; each read counts at least 1 KiB against
// the budget, so the read stops at it instead. Planted break: readFile
// counting nothing.
func TestEachReadCountsAgainstTheBudget(t *testing.T) {
	files := []wire.File{accepttest.File("Makefile", "include f0.mk\ninclude f0.mk\n")}
	for i := range 20 {
		files = append(files, accepttest.File(fmt.Sprintf("f%d.mk", i), fmt.Sprintf("include f%d.mk\ninclude f%d.mk\n", i+1, i+1)))
	}
	files = append(files, accepttest.File("f20.mk", "V = 1\n"))
	r := spec{variable: "V", dialect: &gnu}.resolve(files, 1<<20)
	if r.Error == nil || !strings.Contains(*r.Error, "for each byte of max_bytes") {
		t.Fatalf("2^21 reads: %+v", r)
	}
}
