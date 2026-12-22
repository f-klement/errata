package jsonnet

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// drawnNames are the field names a drawn file writes.
var drawnNames = []string{"a", "b", "c", "x-y", "1"}

// drawnSeps are what a drawn file writes between tokens: blanks, every
// line end errata counts (a lone CR among them, which jsonnet takes for a
// blank), and comments.
var drawnSeps = []string{" ", "\n", "\r\n", "\r", "\t", " // c\n", " /* c\n */ ", " # c\n"}

// lit is a scalar a drawn file writes: its source, and the text and type
// jsonnet prints for it.
type lit struct{ src, text, typ string }

var drawnLits = []lit{
	{"1", "1", "number"}, {"0.5", "0.5", "number"}, {"25", "25", "number"}, {"'s'", "s", "string"},
	{`"d q"`, "d q", "string"}, {"@'v\\'", `v\`, "string"}, {"true", "true", "boolean"}, {"null", "null", "null"},
	{"'1'", "1", "string"}, {"|||\n  t\n|||", "t\n", "string"},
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

// object writes an object of drawn fields at path, depth levels deep at
// most, and returns its leaves.
func (w *writer) object(t *rapid.T, path []string, depth int) []leaf {
	var out []leaf
	w.b.WriteString("{")
	names := rapid.SliceOfNDistinct(rapid.SampledFrom(drawnNames), 0, 3, rapid.ID[string]).Draw(t, "names")
	for i, name := range names {
		w.sep(t)
		if i > 0 {
			w.b.WriteString(",")
			w.sep(t)
		}
		if _, err := strconv.Atoi(name); err == nil || strings.Contains(name, "-") {
			w.b.WriteString("'" + name + "'")
		} else {
			w.b.WriteString(name)
		}
		hide := rapid.SampledFrom([]string{":", "::", ":::"}).Draw(t, "hide")
		w.b.WriteString(hide)
		w.sep(t)
		p := append(slices.Clone(path), name)
		hidden := hide == "::"
		if depth > 0 && rapid.Bool().Draw(t, "nested") {
			got := w.object(t, p, depth-1)
			if !hidden {
				out = append(out, got...)
			}
			continue
		}
		l := rapid.SampledFrom(drawnLits).Draw(t, "lit")
		line := w.line()
		w.b.WriteString(l.src)
		if !hidden {
			out = append(out, leaf{path: p, text: l.text, line: line})
		}
	}
	w.sep(t)
	w.b.WriteString("}")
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

// Whatever literal object a file writes, in whatever layout, every field
// jsonnet prints is read with its text at the line its literal starts on,
// as errata counts lines, and a hidden one is not read. Planted break:
// line returning go-jsonnet's own line, which counts line feeds alone and
// put a literal after a lone CR a line early.
func TestEveryLiteralIsReadAtItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var w writer
		if rapid.Bool().Draw(t, "local") {
			w.b.WriteString("local x = 1;")
			w.sep(t)
		}
		leaves := w.object(t, nil, 2)
		fs := []wire.File{{Path: "m.jsonnet", Data: []byte(w.b.String())}}
		for _, l := range leaves {
			got := cells(ext.Extract(t, specOf(pathOf(l.path), opts{}), fs...))
			want := "m.jsonnet:" + strconv.Itoa(l.line) + "=" + l.text
			if len(got) != 1 || got[0] != want {
				t.Fatalf("%s in\n%q\ngot %q, want %q", pathOf(l.path), w.b.String(), got, want)
			}
		}
	})
}
