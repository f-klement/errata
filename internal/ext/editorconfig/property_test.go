package editorconfig

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A glob and whether it matches src/a.go from the root's .editorconfig and
// from src/.editorconfig, as the three cores match it.
type drawnGlob struct {
	glob            string
	fromRoot, inSrc bool
}

var drawnGlobs = []drawnGlob{
	{"*", true, true}, {"*.go", true, true}, {"*.c", false, false}, {"src/*.go", true, false},
	{"/a.go", false, true}, {"{a,b}.go", true, true}, {"**/a.go", true, true}, {"[ab].go", true, true},
	{"?.go", true, true}, {"[!a].go", false, false}, {"src/?.c", false, false}, {"{x,y}", false, false},
}

// The value of a key for src/a.go is the last pair of it in a section
// that matches, reading the root's file before src's and each from the
// top, whatever blanks, comments and other keys stand around the pairs.
func TestPropertyTheLastMatchingPairWins(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		want := map[string]string{}
		root := drawFile(t, "root = true\n", ".editorconfig", false, want)
		src := drawFile(t, "", "src/.editorconfig", true, want)
		for _, key := range []string{"k", "j"} {
			got := strings.Join(cells(ext.Extract(t, specOf("src/a.go", key), root, src)), "")
			w, ok := want[key]
			if !ok {
				w = "no value: "
			}
			if !strings.HasPrefix(got, w) || ok && got != w {
				t.Fatalf("%s: got %q, want %q\n%s\n%s", key, got, w, root.Data, src.Data)
			}
		}
	})
}

// drawFile draws a file of sections of drawnGlobs, at path, the src file
// when inSrc, and records in want the cell of each pair that matches.
func drawFile(t *rapid.T, head, path string, inSrc bool, want map[string]string) wire.File {
	var b strings.Builder
	b.WriteString(head)
	n := strings.Count(head, "\n")
	line := func(s string) {
		b.WriteString(s + "\n")
		n++
	}
	for range rapid.IntRange(0, 4).Draw(t, "sections") {
		g := rapid.SampledFrom(drawnGlobs).Draw(t, "glob")
		line("[" + g.glob + "]")
		matches := g.fromRoot && !inSrc || g.inSrc && inSrc
		for range rapid.IntRange(0, 3).Draw(t, "lines") {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				line(rapid.SampledFrom([]string{"", "; c", "# c = d", "\t"}).Draw(t, "filler"))
			default:
				key := rapid.SampledFrom([]string{"k", "j", "K", "other"}).Draw(t, "key")
				value := rapid.StringMatching(`[a-z0-9][a-zA-Z0-9 ._-]{0,6}[a-z]`).Filter(func(v string) bool { return v != "unset" }).Draw(t, "value")
				line(rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "indent") + key + rapid.SampledFrom([]string{"=", " = ", "\t=  "}).Draw(t, "equals") + value + rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "trail"))
				if lk := strings.ToLower(key); matches && lk != "other" {
					want[lk] = path + ":" + strconv.Itoa(n) + "=" + value + " [" + lk + "]"
				}
			}
		}
	}
	return accepttest.File(path, b.String())
}
