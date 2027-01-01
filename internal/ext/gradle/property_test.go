package gradle

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for where
// the value is written, whatever the script holds: statements across
// lines, blocks, comments that hold a lone CR, CRLF and LF line ends, and
// values that are literals, references to gradle.properties, templates
// of them, and expressions Gradle computes. The oracle counts the line of
// each offset the generator wrote a value at with lineend, as every built
// in reader counts lines, and keeps the text and the not literal mark the
// generator meant. A value the allowlist does not admit, a call, a cast,
// an expression or a template of a number, makes every value of the
// script not literal, as written.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t, kotlin: rapid.Bool().Draw(t, "kotlin")}
		g.props.WriteString("# properties\n")
		var want, written []string
		for i := range rapid.IntRange(0, 6).Draw(t, "statements") {
			if rapid.Bool().Draw(t, "in a block") {
				g.write("dependencies {" + g.end())
				g.write("}" + g.end())
			}
			cell, as := g.value(i)
			want, written = append(want, cell), append(written, as)
			g.write(g.end())
		}
		if g.outside {
			want = written
		}
		script := "build.gradle"
		if g.kotlin {
			script += ".kts"
		}
		fs := files(script, g.b.String(), "settings.gradle", "", "gradle.properties", g.props.String())
		got := read(t, specOf("version"), fs...)
		if len(want) == 0 {
			want = []string{"no value: nothing in " + script + " is version"}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q\nand %q", strings.Join(got, "\n"), strings.Join(want, "\n"), g.b.String(), g.props.String())
		}
	})
}

// gen writes a script and its gradle.properties, and the values it
// expects of them.
type gen struct {
	t       *rapid.T
	kotlin  bool
	outside bool // a statement is off the allowlist
	b       strings.Builder
	props   strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or comments
// split by a lone CR after it, which ends a line comment as Gradle reads
// it, so the text after one is code.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "// a\r// b" + nl}).Draw(g.t, "after")
}

// quote is s as a string of the script's DSL.
func (g *gen) quote(s string) string {
	if g.kotlin {
		return `"` + s + `"`
	}
	return "'" + s + "'"
}

// value writes the i-th set of version and returns the cell an extract
// shows for its value, and the cell for it as written, not literal, which
// it shows when the script is off the allowlist.
func (g *gen) value(i int) (string, string) {
	script := "build.gradle"
	if g.kotlin {
		script += ".kts"
	}
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	kind := rapid.IntRange(0, 4).Draw(g.t, "value")
	key := "k" + strconv.Itoa(i)
	if kind == 1 && g.kotlin {
		g.write("val " + key + ": String by project" + g.end())
	}
	g.write("version = ")
	at := g.b.Len()
	cell := func(text string) string {
		return script + ":" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	}
	switch kind {
	case 1:
		line := lineend.Line([]byte(g.props.String()), g.props.Len())
		g.props.WriteString(key + " = " + n + "\n")
		g.write(key)
		return "gradle.properties:" + strconv.Itoa(line) + "=" + n, cell(key) + " (not literal)"
	case 2:
		// A comment here would be in the expression, and a lone CR ends
		// one where Groovy ends it too, so the line end is bare.
		g.outside = true
		text := g.quote("a") + " +" + rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "inner line end") + "  " + g.quote(n)
		g.write(text)
		return cell(text) + " (not literal)", cell(text) + " (not literal)"
	case 3:
		g.outside = true
		text := `"v${` + n + `}.` + n + `"`
		g.write(text)
		return cell("v" + n + "." + n), cell("v"+n+"."+n) + " (not literal)"
	case 4:
		g.outside = true
		text := "property(" + g.quote(key) + ")"
		g.props.WriteString(key + " = " + n + "\n")
		g.write(text)
		return cell(text) + " (not literal)", cell(text) + " (not literal)"
	}
	g.write(g.quote(n))
	return cell(n), cell(n) + " (not literal)"
}
