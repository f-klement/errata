package cfn

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for where
// its value starts, whatever the template holds: resources with
// properties written as plain, quoted and block scalars, as functions in
// short and long form, and as lists across lines, with LF and CRLF line
// ends, blank lines and comments between. The oracle counts the line of
// the offset each value was written at with lineend, as every built in
// reader counts lines. Each value's text and its not literal mark are the
// ones the generator wrote.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write("Resources:" + g.end())
		var want []string
		for i := range rapid.IntRange(1, 3).Draw(t, "resources") {
			id := "R" + strconv.Itoa(i)
			g.write("  " + id + ":" + g.end() + "    Type: AWS::S3::Bucket" + g.end() + "    Properties:" + g.end())
			for j := range rapid.IntRange(1, 4).Draw(t, "properties") {
				want = append(want, g.property(id, "P"+strconv.Itoa(j)))
			}
		}
		data := g.b.String()
		got := shown(extractSpec(t, `{"resource": "*", "key": "Properties[*]"}`, file("t.yaml", data)))
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
		last := len(lineend.Starts([]byte(data)))
		for _, v := range extractSpec(t, `{"resource": "*", "key": "Properties[*]"}`, file("t.yaml", data)).Values {
			if v.File != "t.yaml" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
		}
	})
}

// gen writes a template and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "# a comment" + nl, "      # indented" + nl}).Draw(g.t, "after")
}

// property writes the property name of the resource id, and returns the
// value an extract shows for it.
func (g *gen) property(id, name string) string {
	g.write("      " + name + ":")
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	kind := rapid.IntRange(0, 6).Draw(g.t, "value")
	if kind >= 5 {
		g.write(g.end())
	} else {
		g.write(" ")
	}
	at := g.b.Len()
	text, written, literal := g.value(kind, n)
	if kind >= 5 {
		at += len("        ")
	}
	g.write(written + g.end())
	v := "t.yaml:" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	if !literal {
		v += " (not literal)"
	}
	return v + " key " + name + " when Resources." + id + ".Properties." + name
}

// value is a value's text as an extract returns it, as the file writes
// it, and whether it is literal, by kind.
func (g *gen) value(kind int, n string) (string, string, bool) {
	switch kind {
	case 0:
		return n, n, true
	case 1:
		return "s" + n, `"s` + n + `"`, true
	case 2:
		return `{"Fn::Sub": "${A}` + n + `"}`, "!Sub ${A}" + n, false
	case 3:
		return "3.10", "3.10", false
	case 4:
		return "x\n" + n + "\n", "|\n        x\n        " + n, true
	case 5:
		return `{"Fn::Join": ["-", ["a", "` + n + `"]]}`, "        Fn::Join:\n          - '-'\n          - [a, '" + n + "']", false
	}
	return `{"Ref": "R` + n + `"}`, "        Ref: R" + n, false
}
