package prometheus

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for where
// it starts, whatever the rule file holds: alerts whose labels and
// annotations are written as plain, quoted and block scalars, some of
// them templates, with LF and CRLF line ends, blank lines and comments
// between. The oracle counts the line of the offset each value was
// written at with lineend, as every built in reader counts lines. Each
// value's text and its not literal mark are the ones the generator wrote.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write("groups:" + g.end() + "  - name: g" + g.end() + "    rules:" + g.end())
		var want []string
		for i := range rapid.IntRange(1, 3).Draw(t, "alerts") {
			name := "A" + strconv.Itoa(i)
			g.write("      - alert: " + name + g.end() + "        labels:" + g.end())
			for j := range rapid.IntRange(1, 4).Draw(t, "labels") {
				want = append(want, g.label(name, "l"+strconv.Itoa(j)))
			}
		}
		data := g.b.String()
		r := extractSpec(t, prom, `{"alert": "*", "key": "labels[*]"}`, file("r.yml", data))
		if got := shown(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
		last := len(lineend.Starts([]byte(data)))
		for _, v := range r.Values {
			if v.File != "r.yml" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
		}
	})
}

// gen writes a rule file and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "# a comment" + nl, "          # indented" + nl}).Draw(g.t, "after")
}

// label writes the label name of the alert, and returns the value an
// extract shows for it.
func (g *gen) label(alert, name string) string {
	g.write("          " + name + ":")
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	kind := rapid.IntRange(0, 4).Draw(g.t, "value")
	g.write(" ")
	at := g.b.Len()
	text, written, literal := g.value(kind, n)
	g.write(written + g.end())
	v := "r.yml:" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	if !literal {
		v += " (not literal)"
	}
	return v + " key " + name + ` when group "g", alert "` + alert + `", labels.` + name
}

// value is a value's text as an extract returns it, as the file writes
// it, and whether it is literal, by kind. yaml.v3 places a block scalar on
// the line of its |.
func (g *gen) value(kind int, n string) (string, string, bool) {
	switch kind {
	case 0:
		return "v" + n, "v" + n, true
	case 1:
		return "s" + n, `"s` + n + `"`, true
	case 2:
		return "{{ $labels.x" + n + " }}", `'{{ $labels.x` + n + ` }}'`, false
	case 3:
		return "on", "on", false
	}
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "block's line end")
	return "x" + n + "\n", "|" + nl + "            x" + n, true
}
