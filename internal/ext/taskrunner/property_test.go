package taskrunner

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// drawnFiller is lines each format reads as nothing: blank lines,
// comments, blanks.
var drawnFiller = map[format][]string{
	formatJust:  {"", "# v := 'no'", "  ", "\t"},
	formatNinja: {"", "# v = no", "  # v = no"},
	formatTask:  {"", "# V: no", "  # V: no"},
}

// Every value of a variable lies inside its file, on the line of the
// definition the tool keeps, whatever filler stands around the
// definitions: just's last under allow-duplicate-variables, ninja's last
// at the top, go-task's one key of a mapping. Planted breaks: lineAt
// counting from 0; parseTopLet keeping the first binding.
func TestPropertyAValueLiesOnItsDefinitionsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := rapid.SampledFrom([]format{formatJust, formatNinja, formatTask}).Draw(t, "format")
		var b strings.Builder
		line, want := 0, ""
		write := func(s string) {
			b.WriteString(s + "\n")
			line++
		}
		switch f {
		case formatJust:
			write("set allow-duplicate-variables")
		case formatTask:
			write("version: '3'")
			write("vars:")
		case formatNinja:
			// A build.ninja needs no header.
		}
		defs := rapid.IntRange(1, 6).Draw(t, "defs")
		for d := range defs {
			for range rapid.IntRange(0, 3).Draw(t, "filler") {
				write(rapid.SampledFrom(drawnFiller[f]).Draw(t, "line"))
			}
			v := "v" + strconv.Itoa(d)
			switch f {
			case formatJust:
				write("v := '" + v + "'")
			case formatNinja:
				write("v = " + v)
			case formatTask:
				if d < defs-1 {
					continue // a mapping holds a key once
				}
				write("  V: " + v)
			}
			want = oracleRoots[f] + ":" + strconv.Itoa(line) + "=" + v
		}
		name := map[format]string{formatJust: "v", formatNinja: "v", formatTask: "V"}[f]
		spec := `{"format":"` + string(f) + `","var":"` + name + `"}`
		if got := read(t, spec, accepttest.File(oracleRoots[f], b.String())); got != want {
			t.Fatalf("got %q, want %q, from\n%s", got, want, b.String())
		}
	})
}
