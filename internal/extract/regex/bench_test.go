package regex

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// BenchmarkRegexSet builds a regex extractor over a generated set of 64
// files, the most a files: list names, of 100 lines each, and reads them,
// as a rule run does: a pattern that
// looks back and has no literal prefix, as k3s's image patterns do, and a
// (?{name}) pattern of 20 values. Compiling for each file cost most of the
// time and the allocation of both before ticket 324.
func BenchmarkRegexSet(b *testing.B) {
	root := b.TempDir()
	names := make([]string, 64)
	for i := range names {
		names[i] = fmt.Sprintf("apps/app%03d.yaml", i)
		body := extracttest.RepeatLines(100, func(j int) string {
			return fmt.Sprintf("    image: registry.example/app%d:1.%d.%d\n", (i+j)%50, i, j)
		})
		p := filepath.Join(root, names[i])
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	apps := make([]check.Value, 20)
	for i := range apps {
		apps[i] = check.Value{Text: fmt.Sprintf("app%d", i*2), At: check.Location{File: "apps.txt", Line: i + 1}}
	}
	cases := []struct {
		name   string
		spec   Spec
		values map[string][]check.Value
	}{
		{"search", Spec{Files: names, Pattern: `(?:^|\s)image:\s*['"]?([\w./-]+):[\w.-]+\b`}, nil},
		{"reference", Spec{Files: names, Pattern: `(?:^|\s)image:\s*['"]?registry\.example/((?{apps})):[\w.-]+\b`},
			map[string][]check.Value{"apps": apps}},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				e, err := Build(c.spec)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := e.ExtractWith(b.Context(), root, c.values); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
