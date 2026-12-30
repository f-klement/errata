package devloop

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line its node or its argument
// is written on, whatever comes before it: comments, blank lines, other
// documents, CRLF line ends. The oracle counts the line of the offset of
// the @ marking each value with lineend, as every built in reader counts
// lines. Planted breaks: clone dropping a node's line; tiltRead.add
// counting lines from 0.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		eol := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "eol")
		pad := func(label, comment string) string {
			var b strings.Builder
			for range rapid.IntRange(0, 3).Draw(t, label) {
				b.WriteString(rapid.SampledFrom([]string{"", comment + " note", "   "}).Draw(t, label+"-line") + "\n")
			}
			return b.String()
		}
		image := rapid.StringMatching(`[a-z][a-z0-9]{0,8}`).Draw(t, "image")
		for _, c := range []struct{ name, spec, text string }{
			{"skaffold.yaml", `{"key": "build.artifacts[*].image", "profiles": ["p"]}`,
				pad("s1", "#") + "apiVersion: skaffold/v4beta14\nkind: Config\n" + pad("s2", "#") + "build:\n  artifacts:\n  - image: x\nprofiles:\n- name: p\n" + pad("s3", "#") + "  build:\n    artifacts:\n    - image: @" + image + "\n"},
			{"devspace.yaml", `{"key": "images.a.image", "profiles": ["p"]}`,
				pad("d1", "#") + "version: v2beta1\nimages:\n  a:\n    image: x\nprofiles:\n- name: p\n" + pad("d2", "#") + "  merge:\n    images:\n      a:\n        image: @" + image + "\n"},
			{"Tiltfile", `{"call": "docker_build", "arg": "dockerfile"}`,
				pad("t1", "#") + "docker_build(\n  'x',\n" + pad("t2", "#") + "  '.',\n  dockerfile=@'" + image + "')\n"},
		} {
			before, _, _ := strings.Cut(c.text, "@")
			line := lineend.Line([]byte(strings.ReplaceAll(before, "\n", eol)), len(strings.ReplaceAll(before, "\n", eol)))
			data := strings.ReplaceAll(strings.Replace(c.text, "@", "", 1), "\n", eol)
			got := ext.Extract(t, c.spec, accepttest.File(c.name, data))
			if len(got.Values) != 1 || got.Values[0].Line != line || *got.Values[0].Text != image {
				t.Fatalf("%s: got %q, want %q at line %d\n%q", c.name, shown(got), image, line, data)
			}
		}
	})
}
