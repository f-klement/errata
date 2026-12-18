package bazel

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for the
// start of its expression, whatever the file holds: calls across lines,
// lists, literals and expressions the file computes, CRLF and LF line
// ends, blank lines, and comments that hold a lone CR, which ends a line
// for errata and not for buildtools. The oracle counts the line of the
// offset each expression was written at with lineend, as every built in
// reader counts lines. Each value's text and its not literal mark are
// the ones the generator wrote.
func TestPropertyEveryValueLiesOnItsExpressionsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		var want []string
		calls := rapid.IntRange(0, 5).Draw(t, "calls")
		for i := range calls {
			g.write("f(" + g.end() + "    n = \"" + strconv.Itoa(i%2) + "\"," + g.end() + "    v = ")
			want = append(want, g.value()...)
			g.write("," + g.end() + ")" + g.end())
		}
		data := g.b.String()
		got := shown(read(t, "f", "v", "", file("BUILD", data)))
		switch {
		case len(want) > 0:
		case calls == 0:
			want = []string{"no value: no call of f in BUILD"}
		case calls == 1:
			want = []string{"no value: 1 call of f in BUILD, and none passes v"}
		default:
			want = []string{"no value: " + strconv.Itoa(calls) + " calls of f in BUILD, and none passes v"}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
		last := len(lineend.Starts([]byte(data)))
		for _, v := range read(t, "f", "v", "n=1", file("BUILD", data)).Values {
			if v.File != "BUILD" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
		}
	})
}

// gen writes a BUILD file and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// holding a lone CR after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "    # a\rb" + nl}).Draw(g.t, "after")
}

// value writes an arg's value, an expression or a list of them, and
// returns the values an extract shows for it.
func (g *gen) value() []string {
	if !rapid.Bool().Draw(g.t, "list") {
		return []string{g.expression()}
	}
	g.write("[" + g.end())
	var out []string
	for range rapid.IntRange(0, 3).Draw(g.t, "items") {
		g.write("        ")
		out = append(out, g.expression())
		g.write("," + g.end())
	}
	g.write("    ]")
	return out
}

// expression writes an expression and returns the value an extract shows
// for it.
func (g *gen) expression() string {
	at := g.b.Len()
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	text, written, literal := n, n, true
	switch rapid.IntRange(0, 4).Draw(g.t, "expression") {
	case 1:
		text, written = "s"+n, `"s`+n+`"`
	case 2:
		text, written, literal = "v"+n, "v"+n, false
	case 3:
		text, written = "-"+n, "-"+n
		if n == "0" {
			text = "0"
		}
	case 4:
		text = "g(\r\n  " + n + ")"
		written, literal = text, false
	}
	g.write(written)
	v := "BUILD:" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	if !literal {
		v += " (not literal)"
	}
	return v + " key v"
}
