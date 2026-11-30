package rendered

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// fake renders by returning objs, and records the source it was given.
type fake struct {
	objs   []provider.Object
	err    error
	cannot bool
	got    *provider.Source
}

func (fake) Name() string { return "fake" }
func (f fake) Capabilities() provider.Capabilities {
	return provider.Capabilities{Render: !f.cannot}
}
func (fake) Reconciler() provider.ReconcilerModel { return provider.ReconcilerModel{} }
func (f fake) Render(_ context.Context, src provider.Source) ([]provider.Object, error) {
	if f.got != nil {
		*f.got = src
	}
	return f.objs, f.err
}

// missing is a provider that is not installed and says so itself, as
// plugin.Provider does for a plugin the lock does not pin.
type missing struct{ fake }

func (missing) Fault() error { return nil }
func (missing) Lacks(op string) string {
	return "errata-ext-fake is not installed; install it with errata plugin install fake (" + op + ")"
}

// deployment is a Deployment from file whose container api runs image.
func deployment(file, name, image string, replicas int) provider.Object {
	return provider.Object{File: file, APIVersion: "apps/v1", Kind: "Deployment", Name: name, Doc: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name},
		"spec": map[string]any{"replicas": replicas, "template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "api", "image": image}},
		}}},
	}}
}

var chart = map[string]string{
	"c/Chart.yaml":          "apiVersion: v2\nname: c\nversion: 0.1.0\n",
	"c/templates/api.yaml":  "kind: Deployment\n",
	"c/templates/web.yaml":  "kind: Deployment\n",
	"c/values.yaml":         "a: 1\n",
	"deploy/prod.yaml":      "a: 2\n",
	"elsewhere/unread.yaml": "a: 3\n",
}

// run builds s with p and extracts under root.
func run(t *testing.T, s Spec, p provider.Provider, root string) ([]check.Value, error) {
	t.Helper()
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), root)
}

func spec(path string, obj k8s.Object) Spec {
	return Spec{Where: core.Where{Files: []string{"c/**", "deploy/prod.yaml"}}, Provider: "fake", Dir: "c", Select: Select{Object: obj, Path: path}}
}

// A render hands the provider the entry's files, its dir and its settings
// in key order, and each value is at the file of the object it was read
// from, line 0. Planted breaks: placed keeping the rendered line; settings
// in map order; read leaving out the last file.
func TestReadsAPathInTheRenderedObjects(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	var got provider.Source
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}, got: &got}
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Settings = map[string]Settings{"values": {"c/values.yaml", "deploy/prod.yaml"}, "release": {"api"}, "namespace": {"prod"}}
	vs, err := run(t, s, p, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []check.Value{{Text: "3", At: check.Location{File: "c/templates/api.yaml"}}, {Text: "1", At: check.Location{File: "c/templates/web.yaml"}}}
	if len(vs) != 2 || vs[0].Text != want[0].Text || vs[0].At != want[0].At || vs[1].Text != want[1].Text || vs[1].At != want[1].At {
		t.Errorf("values = %+v, want %+v", vs, want)
	}
	var paths []string
	for _, f := range got.Files {
		paths = append(paths, f.Path)
	}
	if want := []string{"c/Chart.yaml", "c/templates/api.yaml", "c/templates/web.yaml", "c/values.yaml", "deploy/prod.yaml"}; !slices.Equal(paths, want) {
		t.Errorf("Render got files %v, want %v", paths, want)
	}
	if string(got.Files[4].Data) != chart["deploy/prod.yaml"] {
		t.Errorf("deploy/prod.yaml reached Render as %q", got.Files[4].Data)
	}
	wantSettings := []provider.Setting{{Key: "namespace", Value: "prod"}, {Key: "release", Value: "api"}, {Key: "values", Value: "c/values.yaml"}, {Key: "values", Value: "deploy/prod.yaml"}}
	if got.Dir != "c" || !slices.Equal(got.Settings, wantSettings) || got.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Render got dir %q, settings %v, max_bytes %d", got.Dir, got.Settings, got.MaxBytes)
	}
}

// The object and container selectors are the k8s kind's.
func TestSelectsAsTheK8sKindDoes(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}}
	s := spec("image", k8s.Object{Kind: "Deployment", Name: "web"})
	s.Container = "api"
	vs, err := run(t, s, p, root)
	if err != nil || len(vs) != 1 || vs[0].Text != "web:1.0" || vs[0].At.File != "c/templates/web.yaml" {
		t.Fatalf("values = %+v, %v; want web:1.0 at c/templates/web.yaml", vs, err)
	}
	_, err = run(t, spec("image", k8s.Object{Kind: "StatefulSet"}), p, root)
	extracttest.WantError(t, err, "c: no object is")
}

// A render that fails, a provider that does not render or is not
// installed, and objects from a file the render was not given make the
// rule unknown, each named.
// Planted breaks: the capability check removed; src.Check not called;
// an Explained provider judged by its capabilities, which say it renders.
func TestARenderThatFailsIsAnError(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	_, err := run(t, s, fake{err: errors.New("lookup reads a cluster")}, root)
	extracttest.WantError(t, err, "rendered: fake could not render c: lookup reads a cluster")
	_, err = run(t, s, fake{cannot: true}, root)
	extracttest.WantError(t, err, "rendered: provider fake does not render")
	_, err = run(t, s, missing{fake{objs: []provider.Object{deployment("c/templates/api.yaml", "x", "x", 1)}}}, root)
	extracttest.WantError(t, err, "rendered: errata-ext-fake is not installed; install it with errata plugin install fake (render)")
	if _, err := Build(s, nil); err == nil || err.Error() != "rendered: no provider fake was loaded" {
		t.Errorf("Build with no provider: %v", err)
	}
	_, err = run(t, s, fake{objs: []provider.Object{deployment("elsewhere/unread.yaml", "x", "x", 1)}}, root)
	extracttest.WantError(t, err, `names the file "elsewhere/unread.yaml", which the render was not given`)
	_, err = run(t, s, fake{objs: []provider.Object{{File: "c/Chart.yaml", Kind: "Deployment", Name: "x", Doc: map[string]any{"f": func() {}}}}}, root)
	extracttest.WantError(t, err, "the object Deployment x from c/Chart.yaml")
}

// Globs that match no file render nothing and return no value.
func TestNoFileRendersNothing(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"none/**"}
	var got provider.Source
	vs, err := run(t, s, fake{got: &got}, root)
	if err != nil || vs == nil || len(vs) != 0 || got.Dir != "" {
		t.Fatalf("values = %v, %v, render got %+v; want none and no render", vs, err, got)
	}
}

// The files hold at most max_bytes in all. Planted break: left not
// lowered by each file.
func TestFilesHoldMaxBytesInAll(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"c/Chart.yaml": "12345", "c/values.yaml": "12345"})
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files, s.MaxBytes = []string{"c/**"}, 9
	_, err := run(t, s, fake{}, root)
	extracttest.WantError(t, err, "rendered: read c/values.yaml: the file is 5 bytes, over the limit of 4 bytes; set max_bytes: on the extractor to read a larger file; the files an entry of rendered reads hold at most max_bytes, 9, in all")
	s.MaxBytes = 10
	var got provider.Source
	if _, err := run(t, s, fake{got: &got}, root); len(got.Files) != 2 {
		t.Errorf("10 bytes under max_bytes 10 did not render: %v", err)
	}
}

func TestBuildRefuses(t *testing.T) {
	ok := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	for _, tc := range []struct {
		edit func(*Spec)
		want string
	}{
		{func(s *Spec) { s.Provider = "" }, "provider names no plugin"},
		{func(s *Spec) { s.Dir = "" }, "dir names no directory"},
		{func(s *Spec) { s.Files = nil }, "write files, the globs of every file the render reads, such as [c/**]"},
		{func(s *Spec) { s.File = "c/Chart.yaml" }, "write files"},
		{func(s *Spec) { s.Object.Kind = "" }, "rendered: k8s"},
		{func(s *Spec) { s.Files = []string{"/abs"} }, "rendered"},
	} {
		s := ok
		tc.edit(&s)
		_, err := Build(s, fake{})
		extracttest.WantError(t, err, tc.want)
	}
	if d := Describe(ok); d.Label != Key || !d.NotLiteral || d.Shape != check.ShapeFlat {
		t.Errorf("Describe = %+v", d)
	}
}

func TestSettingsAreAStringOrAList(t *testing.T) {
	var s Spec
	if err := json.Unmarshal([]byte(`{"settings": {"release": "api", "values": ["a.yaml", "b.yaml"]}}`), &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Settings["release"], Settings{"api"}) || !slices.Equal(s.Settings["values"], Settings{"a.yaml", "b.yaml"}) {
		t.Errorf("settings = %v", s.Settings)
	}
	if err := json.Unmarshal([]byte(`{"settings": {"release": 1}}`), &s); err == nil || !strings.Contains(err.Error(), "a setting is a string or a list of strings") {
		t.Errorf("a number: %v", err)
	}
}

// Place keeps only the files, cleaned and sorted, and Resolve writes out
// max_bytes and shares no settings with the spec. Planted break: Resolve
// returning the settings map itself.
func TestPlaceAndResolve(t *testing.T) {
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files, s.MaxBytes = []string{"./deploy/prod.yaml", "c/**"}, 9
	s.Settings = map[string]Settings{"values": {"a.yaml"}}
	if p := Place(s); !slices.Equal(p.Files, []string{"c/**", "deploy/prod.yaml"}) || p.MaxBytes != 0 || p.Dir != "c" {
		t.Errorf("Place = %+v", p)
	}
	r := Resolve(s)
	r.Settings["values"][0] = "b.yaml"
	r.Settings["release"] = Settings{"x"}
	if s.Settings["values"][0] != "a.yaml" || len(s.Settings) != 1 || r.MaxBytes != 9 {
		t.Errorf("Resolve shared the settings: %v, max_bytes %d", s.Settings, r.MaxBytes)
	}
	if r := Resolve(spec("a", k8s.Object{})); r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve wrote max_bytes %d", r.MaxBytes)
	}
}
