package pythondeps

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// drawnFormat is how one file the kind reads is written for the property:
// its name, the lines before the entries, the lines its tool reads as
// nothing, and the entry that gives the package name the version v.
type drawnFormat struct {
	file   string
	header []string
	filler []string
	entry  func(name, v string) string
	// text is the value an entry of version v reads as.
	text func(v string) string
}

// drawnFormats are the formats the property draws from.
var drawnFormats = []drawnFormat{
	{"Pipfile", []string{"[packages]"}, []string{"", "# numpy = \"no\"", "  "},
		func(n, v string) string { return n + " = \"==" + v + "\"" }, func(v string) string { return "==" + v }},
	{"environment.yml", []string{"dependencies:"}, []string{"", "# - numpy=0", "  # - numpy=0"},
		func(n, v string) string { return "  - " + n + "==" + v }, func(v string) string { return "==" + v }},
	{"setup.cfg", []string{"[options]", "install_requires ="}, []string{"    # numpy==0", "    ; numpy==0"},
		func(n, v string) string { return "    " + n + "==" + v }, func(v string) string { return "==" + v }},
	{"pixi.toml", []string{"[dependencies]"}, []string{"", "# numpy = \"0\"", "  "},
		func(n, v string) string { return n + " = \"==" + v + "\"" }, func(v string) string { return "==" + v }},
}

// Every value lies inside its file, on the line of the entry that gives
// it, whatever filler and other packages stand around the entries: lines
// each tool reads as nothing. Planted breaks: cfgChunks counting each line
// of a value as the next line of the file, past the comment lines
// configparser leaves out; eachEntry reading a key that names another
// package.
func TestPropertyAValueLiesOnItsEntrysLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := rapid.SampledFrom(drawnFormats).Draw(t, "format")
		var b strings.Builder
		line := 0
		write := func(s string) {
			b.WriteString(s + "\n")
			line++
		}
		for _, h := range f.header {
			write(h)
		}
		var want []string
		for d := range rapid.IntRange(1, 5).Draw(t, "entries") {
			for range rapid.IntRange(0, 3).Draw(t, "filler") {
				write(rapid.SampledFrom(f.filler).Draw(t, "line"))
			}
			v := "1." + strconv.Itoa(d)
			if rapid.Bool().Draw(t, "other") {
				write(f.entry("scipy"+strconv.Itoa(d), v))
				continue
			}
			// A table holds a key once, so each entry spells the name
			// apart, in a case of its own, which PEP 503 folds to numpy.
			write(f.entry("numpy"[:d%5]+strings.ToUpper("numpy"[d%5:d%5+1])+"numpy"[d%5+1:], v))
			want = append(want, f.file+":"+strconv.Itoa(line)+"="+f.text(v))
		}
		got := read(t, "numpy", accepttest.File(f.file, b.String()))
		if len(want) == 0 {
			if !strings.HasPrefix(got, "no value: ") {
				t.Fatalf("got %q, want no value, from\n%s", got, b.String())
			}
			return
		}
		if w := strings.Join(want, "\n"); got != w {
			t.Fatalf("got %q, want %q, from\n%s", got, w, b.String())
		}
	})
}
