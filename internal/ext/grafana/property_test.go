package grafana

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line errata counts for where
// it starts, whatever the provisioning file holds: datasources whose
// jsonData values are written plain, quoted and as block scalars, some
// expanded from the environment, with LF and CRLF line ends, blank lines
// and comments between. The oracle counts the line of the offset each
// value was written at with lineend, as every built in reader counts
// lines. Each value's text and its not literal mark are the ones the
// generator wrote.
func TestPropertyEveryProvisionedValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write("apiVersion: 1" + g.end() + "datasources:" + g.end())
		var want []string
		for i := range rapid.IntRange(1, 3).Draw(t, "datasources") {
			name := "D" + strconv.Itoa(i)
			g.write("  - name: " + name + g.end() + "    jsonData:" + g.end())
			for j := range rapid.IntRange(1, 4).Draw(t, "keys") {
				want = append(want, g.value(name, "k"+strconv.Itoa(j)))
			}
		}
		data := g.b.String()
		r := ext.Extract(t, `{"datasource": "*", "key": "jsonData[*]"}`, accepttest.File("ds.yaml", data))
		if got := shown(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
	})
}

// Every panel's datasource lies on the line errata counts for where it
// starts, whatever the dashboard's layout: panels and their members on
// lines of their own or on one, with LF and CRLF line ends and blank
// lines between.
func TestPropertyEveryPanelsDatasourceLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write(`{"title": "T",` + g.space() + `"uid": "u",` + g.space() + `"panels": [`)
		var want []string
		for i := range rapid.IntRange(1, 4).Draw(t, "panels") {
			if i > 0 {
				g.write("," + g.space())
			}
			title := "P" + strconv.Itoa(i)
			g.write(`{"title": "` + title + `",` + g.space() + `"datasource":` + g.space() + `{"uid":` + g.space())
			at := g.b.Len()
			uid := "u" + strconv.Itoa(rapid.IntRange(0, 99).Draw(t, "uid"))
			g.write(strconv.Quote(uid) + "}}")
			line := lineend.Line([]byte(g.b.String()), at)
			want = append(want, "d.json:"+strconv.Itoa(line)+"="+uid+` key uid when dashboard "u", panel "`+title+`"`)
		}
		g.write("]}" + g.space())
		data := g.b.String()
		r := ext.Extract(t, `{"names": "panel_datasource_uids"}`, accepttest.File("d.json", data))
		if got := shown(r); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
	})
}

// gen writes a file and the values it expects of it.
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

// space is white space between JSON tokens: none, blanks, or line ends.
func (g *gen) space() string {
	return rapid.SampledFrom([]string{"", " ", "\n", "\r\n", "\n\n  ", "\r\n\r\n"}).Draw(g.t, "space")
}

// value writes the key name of the datasource ds's jsonData, and returns
// the value an extract shows for it.
func (g *gen) value(ds, name string) string {
	g.write("      " + name + ": ")
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	at := g.b.Len()
	text, written, literal := g.scalar(rapid.IntRange(0, 5).Draw(g.t, "value"), n)
	g.write(written + g.end())
	v := "ds.yaml:" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	if !literal {
		v += " (not literal)"
	}
	return v + " key " + name + ` when datasource "` + ds + `", jsonData.` + name
}

// scalar is a value's text as an extract returns it, as the file writes
// it, and whether it is literal, by kind. yaml.v3 places a block scalar on
// the line of its |.
func (g *gen) scalar(kind int, n string) (string, string, bool) {
	switch kind {
	case 0:
		return "v" + n, "v" + n, true
	case 1:
		return "s$" + n, `"s$$` + n + `"`, true
	case 2:
		return "${E" + n + "}", `'${E` + n + `}'`, false
	case 3:
		return "0" + n, "0" + n, false
	case 4:
		return n, n, true
	}
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "block's line end")
	return "x" + n + "\n", "|" + nl + "            x" + n, true
}
