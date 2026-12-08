package kustomize

import (
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// A value that holds a ${name} is not literal in a repository where a
// Flux Kustomization's postBuild substitutes, since Flux replaces it in
// the build's output, and literal in one where none does. Planted breaks:
// the scope left out of result; FluxVariable dropped from result; the
// run's flux.substitutes not handed to the scan.
func TestAFluxVariableIsNotLiteral(t *testing.T) {
	files := func(flux bool) map[string]string {
		f := map[string]string{"k/kustomization.yaml": "resources: [d.yaml]\nnamespace: ${ns}\nnamePrefix: app-\n", "k/d.yaml": ""}
		if flux {
			f["clusters/apps.yaml"] = "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata: {name: apps}\nspec:\n  path: ./k\n  postBuild:\n    substitute: {ns: prod}\n"
		}
		return f
	}
	for _, c := range []struct {
		name string
		flux bool
		spec Spec
		want string
	}{
		{"substituted", true, Spec{Read: "namespace"}, "${ns}!@k/kustomization.yaml:2"},
		{"no variable", true, Spec{Read: "namePrefix"}, "app-@k/kustomization.yaml:3"},
		{"no Flux", false, Spec{Read: "namespace"}, "${ns}@k/kustomization.yaml:2"},
	} {
		if got := run(t, files(c.flux), c.spec); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	s := Spec{Read: "namespace"}
	s.File = "k/kustomization.yaml"
	x, err := build(s)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(check.WithFluxSubstitutes(t.Context()), extracttest.Tracked(t, files(false)))
	if got, want := values(vs), "${ns}!@k/kustomization.yaml:2"; err != nil || got != want {
		t.Errorf("the config says Flux substitutes: got %q, %v, want %q", got, err, want)
	}
}
