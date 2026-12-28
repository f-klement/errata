package rego

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line errata counts for the
// start of its term, whatever the module holds: constants, sets written
// across lines, partial sets over definitions, and values read from
// input; LF and CRLF line ends, blank lines, and comments that hold a lone
// CR, which ends a line for errata and not for OPA. The oracle counts the
// line of the offset each term was written at with lineend, as every built
// in reader counts lines. The same module in a ConstraintTemplate's literal
// block, with no lone CR since YAML reads one as a line end, is held to
// the lines of the YAML file. Each value's text and its not literal mark
// are the ones the generator wrote.
func TestPropertyEveryValueLiesOnItsTermsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inYAML := rapid.Bool().Draw(t, "in a template")
		g := &regoGen{t: t, lineCR: !inYAML}
		g.write("package p" + g.end())
		rules := rapid.IntRange(1, 4).Draw(t, "rules")
		for i := range rules {
			g.rule("r" + strconv.Itoa(i))
		}
		file, data := "p.rego", g.b.String()
		var shift int
		if inYAML {
			file = "t.yaml"
			head := "apiVersion: templates.gatekeeper.sh/v1\nkind: ConstraintTemplate\nmetadata: {name: t}\nspec:\n  targets:\n  - rego: |\n"
			shift = strings.Count(head, "\n")
			data = head + indent(lineend.Fold([]byte(data)))
		}
		for i := range rules {
			name := "r" + strconv.Itoa(i)
			r := extractSpec(t, map[string]any{"rule": name, "syntax": "v1"}, accepttest.File(file, data))
			var want []string
			for _, w := range g.want[name] {
				want = append(want, file+":"+strconv.Itoa(w.line+shift)+"="+w.text)
			}
			if got := strings.Join(shown(r), "\n"); got != strings.Join(want, "\n") {
				t.Fatalf("%s: got\n%s\nwant\n%s\nfrom %q", name, got, strings.Join(want, "\n"), data)
			}
		}
	})
}

// indent is a module's lines, each LF, indented as a block scalar's.
func indent(module []byte) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(string(module), "\n") {
		if l != "" {
			b.WriteString("      " + l)
		}
	}
	return b.String()
}

// wanted is one value the generator expects: its line in the module and
// how shown writes the rest.
type wanted struct {
	line int
	text string
}

// regoGen writes a module and the values it expects of each rule.
type regoGen struct {
	t      *rapid.T
	lineCR bool // a comment may hold a lone CR
	b      strings.Builder
	want   map[string][]wanted
	n      int
}

func (g *regoGen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// after it, a comment holding a lone CR where one may.
func (g *regoGen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	after := []string{"", nl, "# c" + nl}
	if g.lineCR {
		after = append(after, "# a\rb"+nl)
	}
	return nl + rapid.SampledFrom(after).Draw(g.t, "after")
}

// at is the line errata counts for the next byte written.
func (g *regoGen) at() int { return lineend.Line([]byte(g.b.String()), g.b.Len()) }

// expect records a value of rule name at the next byte written.
func (g *regoGen) expect(name, text string, literal bool) {
	if g.want == nil {
		g.want = map[string][]wanted{}
	}
	if !literal {
		text += " (not literal)"
	}
	g.want[name] = append(g.want[name], wanted{line: g.at(), text: text + " key " + name})
}

// scalar is a distinct constant scalar, as written and as its text.
func (g *regoGen) scalar() (string, string) {
	g.n++
	n := strconv.Itoa(g.n)
	switch rapid.IntRange(0, 3).Draw(g.t, "scalar") {
	case 0:
		return n, n
	case 1:
		return `"s` + n + `"`, "s" + n
	case 2:
		return "`r" + n + "`", "r" + n
	}
	return "-" + n + ".5", "-" + n + ".5"
}

// rule writes one rule named name: a constant, a set across lines, a
// partial set over definitions, or a value read from input.
func (g *regoGen) rule(name string) {
	switch rapid.IntRange(0, 3).Draw(g.t, "form") {
	case 0:
		w, text := g.scalar()
		g.write(name + " := ")
		g.expect(name, text, true)
		g.write(w + g.end())
	case 1:
		g.write(name + " := {" + g.end())
		for range rapid.IntRange(1, 3).Draw(g.t, "elements") {
			w, text := g.scalar()
			g.write("  ")
			g.expect(name, text, true)
			g.write(w + "," + g.end())
		}
		g.write("}" + g.end())
	case 2:
		for range rapid.IntRange(1, 3).Draw(g.t, "definitions") {
			w, text := g.scalar()
			g.write(name + " contains ")
			g.expect(name, text, true)
			g.write(w + g.end())
		}
	default:
		g.write(name + " := ")
		g.expect(name, "input.x", false)
		g.write("input.x" + g.end())
	}
}
