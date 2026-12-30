package maven

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line errata counts for the
// element that writes it, whatever the POM holds: properties and
// dependencies, each version written as text or as a property, with LF,
// CRLF and lone CR line ends, blank lines and comments between. The
// oracle counts with lineend the line of the offset each element was
// written at, as every built in reader counts lines; each value's text is
// the version the generator wrote for it, written out to three numbers.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write("<project>" + g.end() + "<groupId>g</groupId><artifactId>a</artifactId>" + g.end() + "<properties>" + g.end())
		n := rapid.IntRange(1, 6).Draw(t, "dependencies")
		props := map[int]int{} // a dependency's index to the offset of its property
		for i := range n {
			if rapid.Bool().Draw(t, "by property") {
				props[i] = g.b.Len()
				g.write("<v" + strconv.Itoa(i) + ">" + strconv.Itoa(i) + ".0</v" + strconv.Itoa(i) + ">" + g.end())
			}
		}
		g.write("</properties>" + g.end() + "<dependencies>" + g.end())
		var want []string
		for i := range n {
			version, at := strconv.Itoa(i)+".0", g.b.Len()
			if off, ok := props[i]; ok {
				version, at = "${v"+strconv.Itoa(i)+"}", off
			}
			g.write("<dependency>" + g.end() + "<groupId>x</groupId><artifactId>a" + strconv.Itoa(i) + "</artifactId>" + g.end())
			if _, ok := props[i]; !ok {
				at = g.b.Len()
			}
			g.write("<version>" + version + "</version>" + g.end() + "</dependency>" + g.end())
			want = append(want, strconv.Itoa(i)+".0.0@pom.xml:"+strconv.Itoa(lineend.Line([]byte(g.b.String()), at)))
		}
		g.write("</dependencies>" + g.end() + "</project>")
		data := g.b.String()
		got := got(t, "dependencies.dependency.version", accepttest.File("pom.xml", data))
		if got != strings.Join(want, " | ") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", got, strings.Join(want, " | "), data)
		}
	})
}

// gen writes a POM.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF, CRLF or a lone CR, maybe with a blank line or a
// comment after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "<!-- a comment -->" + nl, "  <!-- two" + nl + "lines -->" + nl}).Draw(g.t, "after")
}
