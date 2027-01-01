package qmake

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every element an assignment outside a scope adds to V is a value at the
// line it stands on, whatever comments, blank lines, other variables and
// continued lines stand around it; an element a scope adds is not literal,
// at its line too; an = outside a scope starts the list again. Planted
// break: lex numbering a continued line's elements from the line the
// statement starts on.
func TestPropertyEveryElementLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		line := 1
		for range rapid.IntRange(0, 10).Draw(t, "statements") {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"# V = 9", "W = 9", "", "  ", "message(V = 9)"}).Draw(t, "other") + "\n")
				line++
			case 1:
				v := drawWord(t)
				b.WriteString("unix {\n  V += " + v + "\n}\n")
				want = append(want, "a.pro:"+strconv.Itoa(line+1)+"="+v+" [V] not literal")
				line += 3
			default:
				op := rapid.SampledFrom([]string{"=", "+="}).Draw(t, "op")
				if op == "=" {
					want = want[:0]
				}
				b.WriteString("V " + op)
				for i, n := 0, rapid.IntRange(1, 3).Draw(t, "words"); i < n; i++ {
					if i > 0 && rapid.Bool().Draw(t, "continue") {
						b.WriteString(" \\\n")
						line++
					}
					v := drawWord(t)
					b.WriteString(" " + v)
					want = append(want, "a.pro:"+strconv.Itoa(line)+"="+v+" [V]")
				}
				b.WriteString(rapid.SampledFrom([]string{"", " # c"}).Draw(t, "comment") + "\n")
				line++
			}
		}
		got := cells(ext.Extract(t, `{"variable": "V"}`, accepttest.File("a.pro", b.String())))
		if len(want) == 0 {
			if len(got) != 1 || !strings.HasPrefix(got[0], "no value: ") {
				t.Fatalf("got %q, want no value\nfrom %q", got, b.String())
			}
			return
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawWord is a word of a value, as qmake splits a value at its blanks.
func drawWord(t *rapid.T) string {
	return rapid.StringMatching(`[A-Za-z0-9_.=-]{1,8}`).Draw(t, "word")
}
