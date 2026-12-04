package gitopsres

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// Any document reads without a crash, for every kind and field, into
// scalars each at a line of the file, and so do its charts. The seeds
// hold each kind, an ApplicationSet whose list fills a placeholder, and
// an alias. Planted break: a hit made of the source mapping rather than
// its scalar.
func FuzzRead(f *testing.F) {
	for _, s := range []string{
		applicationDoc, project, flux,
		appSet("false", "  - git: {repoURL: r, revision: v}\n", "{{version}}", "{{cluster}}"),
		appSet("true", "", "{{ .version }}", "x"),
		"apiVersion: argoproj.io/v1\nkind: Application\nx: &a {repoURL: u, chart: c}\nspec: {sources: [*a, *a]}\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<14 {
			return
		}
		docs, _, err := yaml.ParseNoted([]byte(src), 0, nil)
		if err != nil {
			return
		}
		lines := core.LastLine([]byte(src))
		inFile := func(h Hit) {
			if h.Node == nil || h.Node.Shape != core.Scalar || h.Node.Line < 1 || h.Node.Line > lines {
				t.Fatalf("%s: a hit %+v outside the file's %d lines, or no scalar", h.At, h.Node, lines)
			}
		}
		for _, d := range docs {
			for _, field := range Fields(KindOf(d)) {
				hs, _ := Read(d, field)
				for _, h := range hs {
					inFile(h)
				}
			}
			cs, _ := Charts(d)
			for _, c := range cs {
				for _, h := range c.Versions {
					inFile(h)
				}
			}
		}
	})
}
