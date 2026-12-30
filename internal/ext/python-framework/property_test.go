package pyframework

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// filler are lines Python runs as setting no name: blank lines, comments,
// a docstring, a string that holds an assignment, and an assignment to a
// name of another case.
var filler = []string{"", "# NAME = 'no'", "  ", `"""NAME = 'no'"""`, "x = 'NAME = 1'", "name = 'lower'", "_NAME = 'private'"}

// drawModule draws a settings module's lines: filler, assignments of NAME to
// values named after their module and place, and, when star is not "",
// the star import at a drawn place. It returns the lines and, for each,
// the value it binds NAME to, "" for none and star for the import.
func drawModule(t *rapid.T, label, star string) ([]string, []string) {
	var lines, binds []string
	add := func(line, bind string) {
		lines = append(lines, line)
		binds = append(binds, bind)
	}
	defs := rapid.IntRange(0, 4).Draw(t, label+" defs")
	at := rapid.IntRange(0, defs).Draw(t, label+" star at")
	for d := 0; d <= defs; d++ {
		for range rapid.IntRange(0, 3).Draw(t, label+" filler") {
			add(rapid.SampledFrom(filler).Draw(t, label+" line"), "")
		}
		if star != "" && d == at {
			add(star, star)
		}
		if d < defs {
			v := label + strconv.Itoa(d)
			add("NAME = '"+v+"'", v)
		}
	}
	return lines, binds
}

// Every value lies inside its file, on the line of the binding Python
// ends with, whatever filler stands around the bindings and wherever the
// star import stands: the entry's last assignment after the import, else
// the imported module's last. Planted break: remap mapping each line one
// line too far down.
func TestPropertyAValueLiesOnItsBindingsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		baseLines, baseBinds := drawModule(t, "base", "")
		prodLines, prodBinds := drawModule(t, "prod", "from .base import *")
		baseLine, baseWant := 0, ""
		for i, b := range baseBinds {
			if b != "" {
				baseLine, baseWant = i+1, b
			}
		}
		file, line, want := "", 0, ""
		for i, b := range prodBinds {
			switch {
			case b == "":
			case b == "from .base import *" && baseWant != "":
				file, line, want = "s/base.py", baseLine, baseWant
			case b != "from .base import *":
				file, line, want = "s/prod.py", i+1, b
			}
		}
		fs := files("s/prod.py", strings.Join(prodLines, "\n")+"\n", "s/base.py", strings.Join(baseLines, "\n")+"\n")
		got := ext.Extract(t, `{"framework":"django","path":"NAME","context":["s/base.py"]}`, fs...)
		if want == "" {
			if got.NoValue == nil {
				t.Fatalf("no module sets NAME, and the reply is %q", shown(got))
			}
			return
		}
		if len(got.Values) != 1 || got.Values[0].NotLiteral || *got.Values[0].Text != want || got.Values[0].File != file || got.Values[0].Line != line {
			t.Fatalf("got %q, want %s:%d=%s", shown(got), file, line, want)
		}
	})
}
