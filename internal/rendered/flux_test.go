package rendered

import (
	"context"
	"maps"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// In a repository where a Flux Kustomization's postBuild substitutes, a
// rendered value that holds a ${name} is not literal, as Flux replaces it
// in what the render writes, unless its object is marked
// kustomize.toolkit.fluxcd.io/substitute: disabled, as a label or an
// annotation; a value with none, and every value in a repository where
// Flux does not substitute, stays literal. Planted breaks: placed ignoring
// the scope; the disabled mark ignored; the annotations not read; the
// run's flux.substitutes not handed to the scan.
func TestAFluxVariableInARenderIsNotLiteral(t *testing.T) {
	flux := maps.Clone(chart)
	flux["clusters/apps.yaml"] = "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata: {name: apps}\nspec:\n  path: ./c\n  postBuild:\n    substitute: {tag: \"2.0\"}\n"
	off := deployment("c/templates/api.yaml", "off", "off:${tag}", 1)
	off.Doc["metadata"].(map[string]any)["labels"] = map[string]any{"kustomize.toolkit.fluxcd.io/substitute": "disabled"}
	annotated := deployment("c/templates/api.yaml", "annotated", "annotated:${tag}", 1)
	annotated.Doc["metadata"].(map[string]any)["annotations"] = map[string]any{"kustomize.toolkit.fluxcd.io/substitute": "disabled"}
	objs := []provider.Object{deployment("c/templates/api.yaml", "api", "api:${tag}", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1), off, annotated}
	for _, c := range []struct {
		name  string
		files map[string]string
		ctx   context.Context
		want  []bool
	}{
		{"Flux substitutes", flux, t.Context(), []bool{true, false, false, false}},
		{"no Flux", chart, t.Context(), []bool{false, false, false, false}},
		{"the config says Flux substitutes", chart, check.WithFluxSubstitutes(t.Context()), []bool{true, false, false, false}},
	} {
		s := spec("image", k8s.Object{Kind: "Deployment"})
		s.Container = "api"
		x, err := Build(s, fake{objs: objs})
		if err != nil {
			t.Fatal(err)
		}
		vs, err := x.Extract(c.ctx, extracttest.Tracked(t, c.files))
		if err != nil {
			t.Fatal(err)
		}
		if len(vs) != len(c.want) {
			t.Fatalf("%s: values %+v, want %d", c.name, vs, len(c.want))
		}
		for i, v := range vs {
			if v.NotLiteral != c.want[i] {
				t.Errorf("%s: %s not literal %v, want %v", c.name, v.Text, v.NotLiteral, c.want[i])
			}
		}
	}
}
