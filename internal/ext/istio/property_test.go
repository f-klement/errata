package istio

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line its node is written on,
// whatever comes before it: comments, blank lines, other documents, CRLF
// line ends. The oracle counts the line of the offset each host and each
// subset name was written at with lineend, as every built in reader
// counts lines, and the reply must place the route's subset there and the
// DestinationRule's answer at the subset's name. Planted break: refOf
// placing a subset at its destination's host.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		eol := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "eol")
		var b strings.Builder
		pad := func(label string) {
			for range rapid.IntRange(0, 3).Draw(t, label) {
				b.WriteString(rapid.SampledFrom([]string{"", "# note", "   "}).Draw(t, label+"-line") + eol)
			}
		}
		at := func(s string) int {
			return lineend.Line([]byte(b.String()), b.Len()) + strings.Count(before(s), "\n")
		}
		subset := rapid.StringMatching(`[a-z][a-z0-9]{0,6}`).Draw(t, "subset")
		pad("before")
		vs := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n  http:\n  - route:\n    - destination:\n        host: a\n        subset: @" + subset + "\n"
		ref := at(vs)
		b.WriteString(strings.ReplaceAll(strings.Replace(vs, "@", "", 1), "\n", eol))
		b.WriteString("---" + eol)
		pad("between")
		d := "apiVersion: networking.istio.io/v1\nkind: DestinationRule\nmetadata: {name: d, namespace: shop}\nspec:\n  host: a\n  subsets:\n  - name: @" + subset + "\n"
		def := at(d)
		b.WriteString(strings.ReplaceAll(strings.Replace(d, "@", "", 1), "\n", eol))
		pad("after")
		data := b.String()
		text := "shop/a.shop.svc.cluster.local subset " + subset
		for list, line := range map[string]int{routeSubsets: ref, resolvedSubsets: def} {
			got := ext.Extract(t, `{"names": "`+list+`"}`, accepttest.File("m.yaml", data))
			if len(got.Values) != 1 || got.Values[0].Line != line || *got.Values[0].Text != text {
				t.Fatalf("%s: got %q, want the value %q at line %s\n%q", list, shown(got), text, strconv.Itoa(line), data)
			}
		}
	})
}

// before is s up to the @ that marks where a value is written.
func before(s string) string {
	b, _, _ := strings.Cut(s, "@")
	return b
}
