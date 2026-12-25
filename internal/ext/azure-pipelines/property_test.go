package azurepipelines

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line errata counts for where
// it starts, whatever the pipeline holds: variables in the mapping or the
// list form, written as plain, quoted and block scalars, each read by a
// step's input as $(name), with LF and CRLF line ends, blank lines and
// comments between. The oracle counts the line of the offset each value
// was written at with lineend, as every built in reader counts lines; an
// input that reads a variable is at the variable's line.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		n := rapid.IntRange(1, 4).Draw(t, "variables")
		list := rapid.Bool().Draw(t, "list form")
		g.write("variables:" + g.end())
		var want []string
		for i := range n {
			want = append(want, g.variable("V"+strconv.Itoa(i), list))
		}
		g.write("steps:" + g.end() + "- task: Use@1" + g.end() + "  name: s" + g.end() + "  inputs:" + g.end())
		for i := range n {
			g.write("    i" + strconv.Itoa(i) + ": $(V" + strconv.Itoa(i) + ")" + g.end())
		}
		data := g.b.String()
		r := ext.Extract(t, `{"step": "s", "key": "inputs[*]"}`, accepttest.File("azure-pipelines.yml", data))
		if got := shown(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
	})
}

// gen writes a pipeline and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "# a comment" + nl, "    # indented" + nl}).Draw(g.t, "after")
}

// variable writes the variable name, and returns the value an input that
// reads it shows.
func (g *gen) variable(name string, list bool) string {
	if list {
		g.write("- name: " + name + g.end() + "  value: ")
	} else {
		g.write("  " + name + ": ")
	}
	at := g.b.Len()
	text, written := g.value(rapid.IntRange(0, 3).Draw(g.t, "value"), strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n")))
	g.write(written + g.end())
	line := strconv.Itoa(lineend.Line([]byte(g.b.String()), at))
	return "azure-pipelines.yml:" + line + "=" + text
}

// value is a value's text and the text the file writes, by kind; each is
// literal. yaml.v3 places a block scalar on the line of its |.
func (g *gen) value(kind int, n string) (string, string) {
	switch kind {
	case 0:
		return "v" + n, "v" + n
	case 1:
		return "s" + n, `"s` + n + `"`
	case 2:
		return "1." + n + ".0", "'1." + n + ".0'"
	}
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "block's line end")
	return "x" + n, "|-" + nl + "      x" + n
}
