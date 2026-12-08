package k8s

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// fluxKustomization is a Flux Kustomization of path whose spec.postBuild
// is postBuild, as flux bootstrap lays one out under clusters/.
func fluxKustomization(path, postBuild string) string {
	return "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata: {name: apps, namespace: flux-system}\nspec:\n  path: " + path +
		"\n  sourceRef: {kind: GitRepository, name: flux-system}\n" + postBuild
}

// fluxApps is a Flux Kustomization of ./apps that substitutes replicas.
var fluxApps = fluxKustomization("./apps", "  postBuild:\n    substitute: {replicas: \"3\"}\n")

// substituted is a Deployment whose fields hold each form of a variable
// Flux replaces, and a field that holds none.
const substituted = `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  replicas: ${replicas}
  minReadySeconds: ${ready:=5}
  revisionHistoryLimit: $${kept}
  paused: false
`

// In a repository where a Flux Kustomization's postBuild substitutes, a
// ${name} of any form in a manifest is not literal, wherever the manifest
// sits: under the Kustomization's spec.path, in a base outside it that a
// build reaches, and in a file a set reads. $${name} is not literal
// either, since Flux writes it as ${name}. An object marked
// kustomize.toolkit.fluxcd.io/substitute: disabled keeps its values
// literal, and so does a repository with no postBuild, or one whose
// postBuild sets nothing. A Kustomization file that does not parse may
// substitute, so it marks. Planted breaks: the scope always false; the
// disabled mark ignored; the escape left unmarked; the mark left out of a
// set.
func TestAFluxVariableIsNotLiteral(t *testing.T) {
	const marked = "${replicas}!(apps/m.yaml)@5 ${ready:=5}!(apps/m.yaml)@6 $${kept}!(apps/m.yaml)@7 false(apps/m.yaml)@8"
	const literal = "${replicas}(apps/m.yaml)@5 ${ready:=5}(apps/m.yaml)@6 $${kept}(apps/m.yaml)@7 false(apps/m.yaml)@8"
	disabled := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\n  annotations: {kustomize.toolkit.fluxcd.io/substitute: disabled}\nspec:\n  replicas: ${replicas}\n"
	overlay := fluxKustomization("./overlays/prod", "  postBuild:\n    substitute: {replicas: \"3\"}\n")
	for _, c := range []struct {
		name  string
		files map[string]string
		w     core.Where
		want  string
	}{
		{"under the path", map[string]string{"clusters/prod/apps.yaml": fluxApps, "apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, marked},
		{"a base outside the path", map[string]string{"clusters/prod/apps.yaml": overlay, "overlays/prod/kustomization.yaml": "resources: [../../apps]\n", "apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, marked},
		{"a set", map[string]string{"clusters/prod/apps.yaml": fluxApps, "apps/m.yaml": substituted}, core.Where{Files: []string{"apps/*.yaml"}}, marked},
		{"substitute disabled", map[string]string{"clusters/prod/apps.yaml": fluxApps, "apps/m.yaml": disabled}, core.Where{File: "apps/m.yaml"}, "${replicas}(apps/m.yaml)@7"},
		{"no postBuild", map[string]string{"clusters/prod/apps.yaml": fluxKustomization("./apps", ""), "apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, literal},
		{"an empty postBuild", map[string]string{"clusters/prod/apps.yaml": fluxKustomization("./apps", "  postBuild: {substitute: {}, substituteFrom: []}\n"), "apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, literal},
		{"no Flux", map[string]string{"apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, literal},
		{"a Kustomization that does not parse", map[string]string{"clusters/prod/apps.yaml": "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: [Kustomization\n", "apps/m.yaml": substituted}, core.Where{File: "apps/m.yaml"}, marked},
	} {
		got := values(extracttest.MustRun(t, build, Spec{Where: c.w, Object: Object{Kind: "Deployment"}, Path: "spec[*]"}, extracttest.Tracked(t, c.files)))
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The images and the pins of a manifest in a repository where Flux
// substitutes are not literal where they hold a ${name}, and literal
// elsewhere. Planted breaks: Images not asking the scope; Pins not marking
// the objects.
func TestAFluxVariableImageIsNotLiteral(t *testing.T) {
	m := "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec:\n  template:\n    spec:\n      containers:\n      - {name: api, image: \"ghcr.io/org/api:${tag}\"}\n      - {name: log, image: \"ghcr.io/org/log:1\"}\n"
	files := map[string]string{"clusters/apps.yaml": fluxApps, "m.yaml": m}
	x, err := Images("m.yaml", 0, parsers)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Tracked(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := values(vs), "ghcr.io/org/api:${tag}!@8 ghcr.io/org/log:1@9"; got != want {
		t.Errorf("images: got %q, want %q", got, want)
	}
	got, err := pinned(t, files, core.Where{Files: []string{"*.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "apps/v1 Deployment prod/api containers/api=ghcr.io/org/api:${tag}!@m.yaml:8\napps/v1 Deployment prod/api containers/log=ghcr.io/org/log:1@m.yaml:9"; got != want {
		t.Errorf("pins: got\n%s\nwant\n%s", got, want)
	}
}

// A YAML file git tracks that the working tree lacks, deleted before it
// is unstaged, is a file the scan cannot read: it may hold a Kustomization
// that substitutes, so a ${name} is not literal, and a rule on another
// file, one file or a set, still reads its literal values rather than
// fail on a file it never reads. Planted break: a read the scan cannot
// make returned as the error.
func TestAFileTheScanCannotReadRefusesNoRule(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"apps/m.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec:\n  replicas: 2\n  minReadySeconds: ${ready}\n", "old/gone.yaml": "kind: ConfigMap\n"})
	if err := os.Remove(filepath.Join(root, "old", "gone.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, w := range []core.Where{{File: "apps/m.yaml"}, {Files: []string{"apps/*.yaml"}}} {
		got := values(extracttest.MustRun(t, build, Spec{Where: w, Object: Object{Kind: "Deployment"}, Path: "spec[*]"}, root))
		if want := "2(apps/m.yaml)@5 ${ready}!(apps/m.yaml)@6"; got != want {
			t.Errorf("%v: got %q, want %q", w, got, want)
		}
	}
}

// A config that says Flux substitutes in the repository
// (check.FluxSubstitutes), for a fleet whose Kustomizations live in
// another repository, makes a ${name} not literal in a repository that
// holds no Kustomization, in one file and in a set. Without it the scan
// answers, and the same values are literal. Planted break: the config's
// mark ignored.
func TestTheConfigSaysFluxSubstitutes(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"apps/m.yaml": substituted})
	for _, c := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"marked", check.WithFluxSubstitutes(t.Context()), "${replicas}!(apps/m.yaml)@5 ${ready:=5}!(apps/m.yaml)@6 $${kept}!(apps/m.yaml)@7 false(apps/m.yaml)@8"},
		{"not marked", t.Context(), "${replicas}(apps/m.yaml)@5 ${ready:=5}(apps/m.yaml)@6 $${kept}(apps/m.yaml)@7 false(apps/m.yaml)@8"},
	} {
		for _, w := range []core.Where{{File: "apps/m.yaml"}, {Files: []string{"apps/*.yaml"}}} {
			x, err := build(Spec{Where: w, Object: Object{Kind: "Deployment"}, Path: "spec[*]"})
			if err != nil {
				t.Fatal(err)
			}
			vs, err := x.Extract(c.ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			if got := values(vs); got != c.want {
				t.Errorf("%s, %v: got %q, want %q", c.name, w, got, c.want)
			}
		}
	}
}
