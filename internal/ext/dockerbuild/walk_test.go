package dockerbuild

import (
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/extract/dockerfile"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/walk.txtar holds 400 cases drawn from a fixed seed,
// each a tree of files, the patterns of a .dockerignore and COPY sources,
// with what fsutil's FilterFS, which BuildKit's client walks a context
// with, sends of each path a source names or matches. fsutil is not one of
// errata's modules, so the answers are committed; testdata/walkoracle
// writes them again, in a pod:
//
//	cd internal/ext/dockerbuild/testdata/walkoracle && go run . > ../walk.txtar
//
// The kind's verdict on each source holds against the walk: ignored, the
// walk sends no path the source names; kept, it sends every one; unsure
// says nothing. Planted break: wildcard keeping a match a pattern with a
// wildcard excludes. The corpus draws few patterns with ! that bring back
// a path below an excluded directory; TestCopiesExcludedAreGiven holds
// that case.
func TestIgnoredCopiesAgreeWithTheWalk(t *testing.T) {
	a, err := txtar.ParseFile("testdata/walk.txtar")
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]map[string]string{}
	var order []string
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, "/")
		if parts[name] == nil {
			parts[name] = map[string]string{}
			order = append(order, name)
		}
		parts[name][part] = string(f.Data)
	}
	if len(order) != 400 {
		t.Fatalf("the corpus holds %d cases, want 400", len(order))
	}
	var verdicts [3]int
	for _, name := range order {
		c := parts[name]
		ig, err := newIgnoreFile(wire.File{Path: ".dockerignore", Data: []byte(c["patterns"])}, "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for line := range strings.Lines(c["sent"]) {
			src, matches, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
			v, err := ig.judge(dockerfile.Source{Path: src, Literal: true})
			if err != nil {
				t.Fatalf("%s: %s: %v", name, src, err)
			}
			verdicts[v]++
			for _, m := range strings.Fields(matches) {
				p, state, _ := strings.Cut(m, "=")
				if v == ignored && state == "sent" || v == kept && state == "absent" {
					t.Errorf("%s: the kind calls %s %s, and the walk has %s %s\npatterns:\n%stree:\n%s", name, src, verdictText[v], p, state, c["patterns"], c["tree"])
				}
			}
		}
	}
	t.Logf("kept %d, ignored %d, unsure %d", verdicts[kept], verdicts[ignored], verdicts[unsure])
	if verdicts[ignored] < 100 || verdicts[kept] < 100 {
		t.Fatalf("the corpus judges kept %d and ignored %d sources, too few of either to hold the kind", verdicts[kept], verdicts[ignored])
	}
}

// verdictText names a verdict for a message.
var verdictText = [...]string{kept: "kept", ignored: "ignored", unsure: "unsure"}
