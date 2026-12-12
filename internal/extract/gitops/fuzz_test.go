package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	goyaml "go.yaml.in/yaml/v3"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Any manifest reads without a crash, into values each at a line of the
// file, for any kind, field, namespace and name the spec loads with, in
// YAML and JSON. The seeds hold an Application of two sources, an
// ApplicationSet whose list fills a placeholder, a Flux GitRepository in a
// List, and an alias. Planted break: a value's line taken from the
// object rather than the node.
func FuzzGitOps(f *testing.F) {
	seeds := []struct{ body, kind, field string }{
		{manifests, "Application", "revision"},
		{"apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  generators: [{list: {elements: [{v: 1}]}}]\n  template: {spec: {source: {chart: c, targetRevision: '{{v}}'}}}\n", "ApplicationSet", "version"},
		{"kind: List\napiVersion: v1\nitems:\n- {apiVersion: source.toolkit.fluxcd.io/v1, kind: GitRepository, spec: {ref: {tag: v1}}}\n", "GitRepository", "revision"},
		{"x: &a {repoURL: u}\napiVersion: argoproj.io/v1\nkind: Application\nspec: {sources: [*a, *a]}\n", "Application", "source"},
		{"{\"apiVersion\": \"argoproj.io/v1\", \"kind\": \"AppProject\", \"spec\": {\"sourceRepos\": [\"a\"]}}", "AppProject", "source"},
		{"apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec:\n  sources:\n  - {repoURL: https://git.example.com/a.git, path: p, helm: {valueFiles: [v.yaml, $r/w.yaml]}}\n  - {repoURL: https://git.example.com/a.git, ref: r}\n", "Application", "value_files"},
	}
	for _, s := range seeds {
		f.Add(s.body, s.kind, s.field, "", "", false)
	}
	f.Fuzz(func(t *testing.T, body, kind, field, namespace, name string, json bool) {
		file := "m.yaml"
		if json {
			file = "m.json"
		}
		s := Spec{Where: core.Where{File: file, MaxBytes: 1 << 16}, Object: Object{Kind: kind, Namespace: namespace, Name: name}, Field: field}
		x, err := build(s)
		if err != nil || int64(len(body)) > s.MaxBytes {
			return
		}
		if v, ok := x.(valueFiles); ok {
			x, err = core.BuildOneOrSet(kindKey, v.spec.Where, readers(v.spec, v.parsers, &repository{remotes: []string{"https://git.example.com/a.git"}}))
			if err != nil {
				t.Fatal(err)
			}
		}
		got, err := x.(core.FileReader).FromShared([]byte(body), &core.Spent{})
		if err != nil {
			return
		}
		lines := core.LastLine([]byte(body))
		for _, v := range got {
			if v.At.File != file || v.At.Line < 1 || v.At.Line > lines {
				t.Fatalf("%q at %s:%d, outside the file", v.Text, v.At.File, v.At.Line)
			}
		}
	})
}

// Every field of every kind, written with any scalar, comes back once, at
// a line of the file that holds its text.
func TestPropertyGitOpsValuesSitAtTheirLine(t *testing.T) {
	root := extracttest.Tracked(t, nil) // value_files reads the repository's remotes
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.StringMatching(`[a-zA-Z0-9./:_-][a-zA-Z0-9./:_ -]{0,30}[a-zA-Z0-9./:_-]`).Draw(t, "text")
		place := rapid.SampledFrom(places).Draw(t, "place")
		obj := map[string]any{"apiVersion": place.apiVersion, "kind": place.kind, "metadata": map[string]any{"name": "n"}}
		put(obj, place.path, text)
		data, err := goyaml.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "o.yaml"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		x, err := build(Spec{Where: core.Where{File: "o.yaml"}, Object: Object{Kind: place.kind}, Field: place.field})
		if err != nil {
			t.Fatal(err)
		}
		got, err := x.Extract(t.Context(), root)
		if err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		if len(got) != 1 || got[0].Text != text {
			t.Fatalf("got %v, want %q\n%s", got, text, data)
		}
		lines := strings.Split(string(core.LineFeeds(data)), "\n")
		extracttest.CheckLine(t, got[0], lines, data)
		if !strings.Contains(lines[got[0].At.Line-1], text) {
			t.Fatalf("line %d is %q, which does not hold %q\n%s", got[0].At.Line, lines[got[0].At.Line-1], text, data)
		}
	})
}

// place is where one kind writes one field, a path of keys, an index
// below a key standing for a list's first item.
type place struct {
	apiVersion, kind, field string
	path                    []any
}

// places is a place of every field of every kind.
var places = func() []place {
	argo, flux := "argoproj.io/v1alpha1", map[string]string{
		"GitRepository": "source.toolkit.fluxcd.io/v1", "OCIRepository": "source.toolkit.fluxcd.io/v1beta2",
		"HelmRepository": "source.toolkit.fluxcd.io/v1", "HelmChart": "source.toolkit.fluxcd.io/v1",
		"HelmRelease": "helm.toolkit.fluxcd.io/v2", "Kustomization": "kustomize.toolkit.fluxcd.io/v1",
	}
	ps := []place{
		{argo, "Application", gitopsres.Source, []any{"spec", "sources", 0, "repoURL"}},
		{argo, "Application", gitopsres.Revision, []any{"spec", "source", "targetRevision"}},
		{argo, "Application", gitopsres.Chart, []any{"spec", "source", "chart"}},
		{argo, "Application", gitopsres.Path, []any{"spec", "source", "path"}},
		{argo, "Application", gitopsres.Destination, []any{"spec", "destination", "server"}},
		{argo, "Application", gitopsres.Namespace, []any{"spec", "destination", "namespace"}},
		{argo, "Application", gitopsres.SyncOptions, []any{"spec", "syncPolicy", "syncOptions", 0}},
		{argo, "Application", gitopsres.ValueFiles, []any{"spec", "source", "helm", "valueFiles", 0}},
		{argo, "ApplicationSet", gitopsres.Source, []any{"spec", "generators", 0, "git", "repoURL"}},
		{argo, "ApplicationSet", gitopsres.Path, []any{"spec", "template", "spec", "source", "path"}},
		{argo, "AppProject", gitopsres.Source, []any{"spec", "sourceRepos", 0}},
		{argo, "AppProject", gitopsres.Destination, []any{"spec", "destinations", 0, "name"}},
	}
	for kind, v := range flux {
		ps = append(ps, place{v, kind, gitopsres.Interval, []any{"spec", "interval"}})
	}
	return append(ps,
		place{flux["GitRepository"], "GitRepository", gitopsres.Revision, []any{"spec", "ref", "commit"}},
		place{flux["HelmRelease"], "HelmRelease", gitopsres.Version, []any{"spec", "chart", "spec", "version"}},
		place{flux["Kustomization"], "Kustomization", gitopsres.Path, []any{"spec", "path"}},
	)
}()

// put sets the value at path in m, making each step as it goes.
func put(m map[string]any, path []any, v any) {
	var cur any = m
	for i, step := range path {
		var next any = map[string]any{}
		if i == len(path)-1 {
			next = v
		} else if _, ok := path[i+1].(int); ok {
			next = []any{nil}
		}
		switch c := cur.(type) {
		case map[string]any:
			c[step.(string)] = next
		case []any:
			c[step.(int)] = next
		}
		cur = next
	}
}
