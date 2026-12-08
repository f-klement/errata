package live

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// fake reads by returning objs, gap and err, and records the query it was
// given.
type fake struct {
	objs   []provider.Object
	gap    string
	err    error
	cannot bool
	got    *provider.Query
}

func (fake) Name() string { return "fake" }
func (f fake) Capabilities() provider.Capabilities {
	return provider.Capabilities{Read: !f.cannot}
}
func (fake) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, errors.New("fake does not render")
}
func (f fake) ReadObjects(_ context.Context, q provider.Query) ([]provider.Object, string, error) {
	if f.got != nil {
		*f.got = q
	}
	return f.objs, f.gap, f.err
}

// missing is a provider that is not installed and says so itself, as
// plugin.Provider does for a plugin the lock does not pin.
type missing struct{ fake }

func (missing) Fault() error { return nil }
func (missing) Lacks(op string) string {
	return "errata-ext-fake is not installed; install it with errata plugin install fake (" + op + ")"
}

// renderOnly renders and does not read.
type renderOnly struct{}

func (renderOnly) Name() string                        { return "r" }
func (renderOnly) Capabilities() provider.Capabilities { return provider.Capabilities{Render: true} }
func (renderOnly) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, nil
}

// noReader says it reads and is no provider.Reader.
type noReader struct{ renderOnly }

func (noReader) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }

// deployment is a live Deployment in prod whose container api runs image,
// at its reply path.
func deployment(name, image string, replicas int) provider.Object {
	return provider.Object{File: "apps/v1/Deployment/prod/" + name + ".json", APIVersion: "apps/v1", Kind: "Deployment", Namespace: "prod", Name: name, Doc: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name, "namespace": "prod"},
		"spec": map[string]any{"replicas": replicas, "template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "api", "image": image, "args": []any{"--port=$(PORT)"}}},
		}}},
	}}
}

// run builds s with p and extracts.
func run(t *testing.T, s Spec, p provider.Provider) ([]check.Value, error) {
	t.Helper()
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), t.TempDir())
}

func spec(path string, o k8s.Object) Spec {
	return Spec{Provider: Kubernetes, Object: obj(o), Path: path}
}

// obj is o as a config writes it under object.
func obj(o k8s.Object) json.RawMessage {
	raw, err := json.Marshal(o)
	if err != nil {
		panic(err)
	}
	return raw
}

// A live entry sends the provider its selector and bound, and reads the
// path in each object returned, each value at its object's reply path,
// line 0, marked as no file of the repository. Planted breaks: the
// namespace left out of the query; Missing not set; placed taking the
// first object for every value.
func TestALiveEntryReadsThePathInEachObject(t *testing.T) {
	var got provider.Query
	p := fake{objs: []provider.Object{deployment("api", "api:2", 3), deployment("web", "web:1", 2)}, got: &got}
	vs, err := run(t, Spec{Provider: Kubernetes, Object: obj(k8s.Object{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "prod"}), Path: "spec.replicas", MaxBytes: 4096}, p)
	if err != nil {
		t.Fatal(err)
	}
	if got != (provider.Query{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "prod", MaxBytes: 4096}) {
		t.Errorf("query %+v", got)
	}
	want := []check.Value{
		{Text: "3", At: check.Location{File: "apps/v1/Deployment/prod/api.json", Missing: true}},
		{Text: "2", At: check.Location{File: "apps/v1/Deployment/prod/web.json", Missing: true}},
	}
	if len(vs) != 2 || vs[0].Text != want[0].Text || vs[0].At != want[0].At || vs[1].Text != want[1].Text || vs[1].At != want[1].At {
		t.Errorf("values %+v, want %+v", vs, want)
	}
}

// A live entry reads by container as the k8s kind does, and the kubelet's
// $(NAME) in an arg is not literal, since the server holds the reference.
// Planted break: Describe saying the values are all literal.
func TestALiveValueIsLiteralAsTheServerHoldsIt(t *testing.T) {
	p := fake{objs: []provider.Object{deployment("api", "api:2", 3)}}
	vs, err := run(t, Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Deployment", Name: "api"}), Container: "api", Path: "args[*]"}, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 1 || vs[0].Text != "--port=$(PORT)" || !vs[0].NotLiteral {
		t.Errorf("values %+v, want the arg marked not literal", vs)
	}
	vs, err = run(t, Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Deployment", Name: "api"}), Container: "api", Path: "image"}, p)
	if err != nil || len(vs) != 1 || vs[0].Text != "api:2" || vs[0].NotLiteral {
		t.Errorf("image %+v, %v, want api:2 literal", vs, err)
	}
	if d := Describe(spec("x", k8s.Object{Kind: "Pod"})); !d.NotLiteral || d.Scope != check.ScopeLive || d.Provider != Kubernetes || d.Label != Key {
		t.Errorf("Describe %+v", d)
	}
}

// The provider's gap is check.Unreached, which skips the rule; its error
// and a selector that matches no object fail the extractor, so the rule is
// unknown. Planted breaks: the gap returned as a plain error; zero objects
// returning no value, which allow_empty would excuse.
func TestAGapIsUnreachedAndNoObjectIsAnError(t *testing.T) {
	_, err := run(t, spec("spec.replicas", k8s.Object{Kind: "Deployment"}), fake{gap: "no cluster here"})
	var u *check.Unreached
	if !errors.As(err, &u) || u.Gap != "no cluster here" {
		t.Errorf("gap: %v, want Unreached", err)
	}
	_, err = run(t, spec("spec.replicas", k8s.Object{Kind: "Deployment"}), fake{err: errors.New("a 500")})
	if err == nil || errors.As(err, &u) || !strings.Contains(err.Error(), "live: fake could not read the live objects: a 500") {
		t.Errorf("error: %v", err)
	}
	_, err = run(t, spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod", Name: "api"}), fake{})
	if err == nil || errors.As(err, &u) || !strings.Contains(err.Error(), `holds no object of kind "Deployment", namespace "prod", name "api"`) || !strings.Contains(err.Error(), "allow_empty does not apply") {
		t.Errorf("no object: %v", err)
	}
}

// A provider that is not installed says so, and one that does not read is
// refused, before any read. Planted breaks: Lacks not asked; the Reader
// assertion's result ignored.
func TestAProviderThatCannotReadIsRefused(t *testing.T) {
	_, err := run(t, spec("a", k8s.Object{Kind: "Pod"}), missing{})
	if err == nil || !strings.Contains(err.Error(), "errata-ext-fake is not installed; install it with errata plugin install fake (read)") {
		t.Errorf("missing: %v", err)
	}
	for _, p := range []provider.Provider{renderOnly{}, noReader{}, fake{cannot: true}} {
		if _, err := run(t, spec("a", k8s.Object{Kind: "Pod"}), p); err == nil || !strings.Contains(err.Error(), "does not read") {
			t.Errorf("%s: %v", p.Name(), err)
		}
	}
}

// Build refuses a spec with no provider, a provider not loaded, a negative
// bound, and a selector the k8s reader refuses. Planted break: the
// provider check dropped.
func TestBuildRefuses(t *testing.T) {
	for _, c := range []struct {
		s    Spec
		p    provider.Provider
		want string
	}{
		{Spec{Object: obj(k8s.Object{Kind: "Pod"}), Path: "a"}, fake{}, "provider names no plugin"},
		{spec("a", k8s.Object{Kind: "Pod"}), nil, "no provider kubernetes was loaded"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Path: "a", MaxBytes: -1}, fake{}, "max_bytes must not be negative"},
		{spec("a", k8s.Object{}), fake{}, "live: k8s: object.kind is required"},
	} {
		if _, err := Build(c.s, c.p); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.s, err, c.want)
		}
	}
}

// Resolve writes the default bound out, and Place keeps the whole spec,
// since none of it is a file. Planted break: Resolve leaving 0.
func TestResolveAndPlace(t *testing.T) {
	s := spec("a", k8s.Object{Kind: "Pod"})
	if r := Resolve(s); r.MaxBytes != check.DefaultMaxBytes || r.Path != "a" {
		t.Errorf("Resolve %+v", r)
	}
	if p := Place(s); !slices.Equal([]string{p.Provider, string(p.Object), p.Path}, []string{Kubernetes, `{"kind":"Pod"}`, "a"}) {
		t.Errorf("Place %+v", p)
	}
}
