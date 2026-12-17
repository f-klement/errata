package rendered

import (
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/provider"
)

// source is a Source of the chart c, rendered by fake, for an entry of
// the kind istio whose files name the chart and production's values.
func source(t *testing.T, w core.Where) provider.Rendering {
	t.Helper()
	r, err := CheckSource("istio", Source{Provider: "fake", Dir: "c", Settings: map[string]Settings{"release": {"api"}}}, w)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A source renders the entry's files through the provider with its dir
// and settings, and returns the objects as files, one for each file an
// object came from, object i of a file on line 2i+2. Planted breaks:
// Render sending no settings; asFiles giving each object a file of its
// own.
func TestASourceRendersTheEntrysFilesIntoFiles(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	var got provider.Source
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/api.yaml", "api2", "api:2.0", 2), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}, got: &got}
	r, err := source(t, core.Where{Files: []string{"c/**", "deploy/prod.yaml"}}).Render(t.Context(), root, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Dir != "c" || !slices.Equal(got.Settings, []provider.Setting{{Key: "release", Value: "api"}}) || len(got.Files) != 5 {
		t.Errorf("Render got dir %q, settings %v, %d files", got.Dir, got.Settings, len(got.Files))
	}
	if len(r.Files()) != 2 || r.Files()[0].Path != "c/templates/api.yaml" || r.Files()[1].Path != "c/templates/web.yaml" {
		t.Fatalf("files = %+v", r.Files())
	}
	lines := strings.Split(string(r.Files()[0].Data), "\n")
	if len(lines) != 5 || lines[0] != "---" || !strings.Contains(lines[1], `"name":"api"`) || lines[2] != "---" || !strings.Contains(lines[3], `"name":"api2"`) {
		t.Errorf("c/templates/api.yaml holds %q", r.Files()[0].Data)
	}
}

// A value is not literal when the object on its line is one the provider
// cannot vouch for, and a value on no object's line when any object of its
// file is; a value of another object of the file stays literal. Planted
// breaks: NotLiteral judging every line by the whole file; the even line
// test dropped, which judged line 3 by the second object. An object with
// marked paths is read at its grain, since a plugin's value names no
// path: planted break, NotLiteral reading NotLiteral alone. A value on no
// object's line of a file none of whose objects is marked stays literal:
// planted break, NotLiteral judging line 0 not literal.
func TestAValueIsNotLiteralWhereItsObjectIsNot(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	marked := deployment("c/templates/api.yaml", "api2", "api:2.0", 2)
	marked.NotLiteral = true
	paths := deployment("c/templates/web.yaml", "web2", "web:1.0", 2)
	paths.Marks = []string{"/spec/replicas"}
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), marked, deployment("c/templates/web.yaml", "web", "web:1.0", 1), paths}}
	r, err := source(t, core.Where{Files: []string{"c/**"}}).Render(t.Context(), root, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		file string
		line int
		want bool
	}{
		{"c/templates/api.yaml", 2, false},
		{"c/templates/api.yaml", 3, true},
		{"c/templates/api.yaml", 4, true},
		{"c/templates/api.yaml", 0, true},
		{"c/templates/web.yaml", 2, false},
		{"c/templates/web.yaml", 4, true},
		{"c/templates/web.yaml", 0, true},
	} {
		if got := r.NotLiteral(c.file, c.line, "x"); got != c.want {
			t.Errorf("%s:%d not literal = %v, want %v", c.file, c.line, got, c.want)
		}
	}
	p.objs = p.objs[:3]
	if r, err = source(t, core.Where{Files: []string{"c/**"}}).Render(t.Context(), root, p); err != nil {
		t.Fatal(err)
	}
	if r.NotLiteral("c/templates/web.yaml", 0, "x") {
		t.Error("c/templates/web.yaml:0 is not literal, though no object of the file is")
	}
}

// In a repository where Flux substitutes, a value that holds a variable
// Flux replaces is not literal, unless its object turns substitution off;
// turning it off never clears the provider's own mark. Planted breaks:
// Render not asking gitopsres whether Flux substitutes; NotLiteral letting
// substitution off clear the provider's mark.
func TestAFluxVariableIsNotLiteral(t *testing.T) {
	files := map[string]string{"c/Chart.yaml": chart["c/Chart.yaml"], "c/templates/off.yaml": "kind: Deployment\n", "flux.yaml": "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata: {name: app}\nspec:\n  postBuild:\n    substitute: {tag: \"2.0\"}\n"}
	root := extracttest.Tracked(t, files)
	off := deployment("c/templates/off.yaml", "off", "api:${tag}", 1)
	off.Doc["metadata"] = map[string]any{"name": "off", "annotations": map[string]any{"kustomize.toolkit.fluxcd.io/substitute": "disabled"}}
	offMarked := deployment("c/templates/off.yaml", "off2", "api:2.0", 1)
	offMarked.NotLiteral = true
	offMarked.Doc["metadata"] = map[string]any{"name": "off2", "annotations": map[string]any{"kustomize.toolkit.fluxcd.io/substitute": "disabled"}}
	p := fake{objs: []provider.Object{deployment("c/Chart.yaml", "api", "api:${tag}", 1), off, offMarked}}
	r, err := source(t, core.Where{Files: []string{"c/**"}}).Render(t.Context(), root, p)
	if err != nil {
		t.Fatal(err)
	}
	if !r.NotLiteral("c/Chart.yaml", 2, "api:${tag}") || r.NotLiteral("c/Chart.yaml", 2, "api:2.0") || r.NotLiteral("c/templates/off.yaml", 2, "api:${tag}") || !r.NotLiteral("c/templates/off.yaml", 4, "api:2.0") {
		t.Error("a Flux variable is not judged as Flux substitutes it")
	}
}

// A source that names no provider or no dir, or whose entry names file or
// no files, does not load; one whose provider was not loaded, that cannot
// render, or whose objects hold more than max_bytes makes the rule
// unknown, as does a read of its files that fails; globs that match
// nothing render nothing. Planted breaks: each case of sourceRefusal
// dropped in turn; within not called; > made >= in within; Render dropping
// a read error.
func TestASourceIsRefusedAsARenderedEntryIs(t *testing.T) {
	for _, c := range []struct {
		src  Source
		w    core.Where
		want string
	}{
		{Source{Dir: "c"}, core.Where{Files: []string{"c/**"}}, "istio: provider names no plugin"},
		{Source{Provider: "fake"}, core.Where{Files: []string{"c/**"}}, "istio: dir names no directory"},
		{Source{Provider: "fake", Dir: "c"}, core.Where{File: "c/Chart.yaml"}, "istio: write files, the globs of every file the render reads, such as [c/**]"},
		{Source{Provider: "fake", Dir: "c"}, core.Where{}, "istio: write files"},
		{Source{Provider: "fake", Dir: "c*"}, core.Where{Files: []string{"c/**"}}, "which errata reads as a glob's"},
	} {
		if _, err := CheckSource("istio", c.src, c.w); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v %+v: %v, want %q", c.src, c.w, err, c.want)
		}
	}
	root := extracttest.Tracked(t, chart)
	_, err := source(t, core.Where{Files: []string{"c/**"}}).Render(t.Context(), root, nil)
	extracttest.WantError(t, err, "istio: no provider fake was loaded")
	_, err = source(t, core.Where{Files: []string{"c/**"}}).Render(t.Context(), root, fake{cannot: true})
	extracttest.WantError(t, err, "istio: provider fake does not render")
	obj := []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3)}
	doc, err := asFiles("istio", obj)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(doc[0].Data))
	at := core.Where{Files: []string{"c/**"}, MaxBytes: size}
	if r, err := source(t, at).Render(t.Context(), root, fake{objs: obj}); err != nil || len(r.Files()) != 1 {
		t.Errorf("objects of max_bytes: %+v, %v", r, err)
	}
	at.MaxBytes = size - 1
	_, err = source(t, at).Render(t.Context(), root, fake{objs: obj})
	extracttest.WantError(t, err, "more than max_bytes")
	if r, err := source(t, core.Where{Files: []string{"none/**"}}).Render(t.Context(), root, fake{objs: obj}); err != nil || r != nil {
		t.Errorf("globs that match nothing: %+v, %v", r, err)
	}
	_, err = source(t, core.Where{Files: []string{"c/templates/**"}}).Render(t.Context(), root, fake{objs: obj})
	extracttest.WantError(t, err, `files leave out "c/Chart.yaml"`)
}
