package cue

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// drawnNames are the field names a drawn file writes; _h and #d the cue
// command does not export.
var drawnNames = []string{"a", "b", "c", "x-y", "1", "_h", "#d"}

// drawnSeps are what a drawn file writes between tokens: blanks, every
// line end errata counts (a lone CR among them, which CUE takes for a
// blank), and comments.
var drawnSeps = []string{" ", "\n", "\r\n", "\r", "\t", " // c\n", "\n\n"}

// lit is a scalar a drawn file writes: its source, and the text the cue
// command prints for it.
type lit struct{ src, text string }

var drawnLits = []lit{
	{"1", "1"}, {"0.5", "0.5"}, {"1.0", "1.0"}, {"1e3", "1E+3"}, {"0x10", "16"}, {`"s"`, "s"},
	{`"d q"`, "d q"}, {`#"r\"#`, `r\`}, {"'b'", "Yg=="}, {"true", "true"}, {"null", "null"}, {`"1"`, "1"},
	{"\"\"\"\n\tt\n\t\"\"\"", "t"}, {"int & 4", "4"}, {"*7 | int", "7"},
}

// leaf is a scalar a drawn file writes, with where it should be read: its
// path, text and line.
type leaf struct {
	path []string
	text string
	line int
}

// writer writes a drawn file, counting lines as errata does.
type writer struct {
	b strings.Builder
}

func (w *writer) line() int { return lineend.Count([]byte(w.b.String()), 0, w.b.Len()) + 1 }

func (w *writer) sep(t *rapid.T) { w.b.WriteString(rapid.SampledFrom(drawnSeps).Draw(t, "sep")) }

// fields writes drawn fields at path, depth levels deep at most, each
// ended by a comma, and returns the leaves the cue command exports.
func (w *writer) fields(t *rapid.T, path []string, depth int) []leaf {
	var out []leaf
	names := rapid.SliceOfNDistinct(rapid.SampledFrom(drawnNames), 0, 3, rapid.ID[string]).Draw(t, "names")
	for _, name := range names {
		w.sep(t)
		if _, err := strconv.Atoi(name); err == nil || strings.Contains(name, "-") {
			w.b.WriteString(`"` + name + `"`)
		} else {
			w.b.WriteString(name)
		}
		optional := rapid.Bool().Draw(t, "optional")
		if optional {
			w.b.WriteString("?")
		}
		w.b.WriteString(":")
		w.sep(t)
		p := append(slices.Clone(path), name)
		shown := !optional && name != "_h" && name != "#d"
		if depth > 0 && rapid.Bool().Draw(t, "nested") {
			w.b.WriteString("{")
			got := w.fields(t, p, depth-1)
			w.sep(t)
			w.b.WriteString("}")
			if shown {
				out = append(out, got...)
			}
		} else {
			l := rapid.SampledFrom(drawnLits).Draw(t, "lit")
			line := w.line()
			w.b.WriteString(l.src)
			if shown {
				out = append(out, leaf{path: p, text: l.text, line: line})
			}
		}
		w.b.WriteString(",")
	}
	return out
}

// pathOf is a leaf's path as the grammar writes it.
func pathOf(p []string) string {
	var b strings.Builder
	for i, n := range p {
		if strings.Contains(n, "-") || i == 0 && n == "1" {
			b.WriteString("['" + n + "']")
			continue
		}
		if i > 0 {
			b.WriteString(".")
		}
		b.WriteString(n)
	}
	return b.String()
}

// Whatever literal fields a file writes, in whatever layout, every field
// the cue command exports is read with its text at the line its literal
// starts on, as errata counts lines. Planted break: at taking CUE's own
// line, which counts line feeds alone and put a literal after a lone CR a
// line early.
func TestEveryLiteralIsReadAtItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var w writer
		w.b.WriteString("package p\n")
		leaves := w.fields(t, nil, 2)
		fs := []wire.File{{Path: "m.cue", Data: []byte(w.b.String())}}
		for _, l := range leaves {
			got := cells(ext.Extract(t, specOf(pathOf(l.path), opts{}), fs...))
			want := "m.cue:" + strconv.Itoa(l.line) + "=" + l.text
			if len(got) != 1 || got[0] != want {
				t.Fatalf("%s in\n%q\ngot %q, want %q", pathOf(l.path), w.b.String(), got, want)
			}
		}
	})
}
