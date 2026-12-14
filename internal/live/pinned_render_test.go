package live

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// charted is a cluster that also renders: it returns objs, or err, for
// any render, and records the source it was sent.
type charted struct {
	cluster
	objs []provider.Object
	err  error
	got  *provider.Source
}

func (charted) Capabilities() provider.Capabilities {
	return provider.Capabilities{Read: true, Render: true}
}
func (c charted) Render(_ context.Context, src provider.Source) ([]provider.Object, error) {
	if c.got != nil {
		*c.got = src
	}
	return c.objs, c.err
}

// chartFiles are a chart under c and a values file beside it.
var chartFiles = map[string]string{
	"c/Chart.yaml":         "apiVersion: v2\nname: c\nversion: 0.1.0\n",
	"c/templates/api.yaml": "kind: Deployment\n",
	"c/templates/web.json": "{}\n",
	"c/values.yaml":        "image: nginx\n",
	"deploy/prod.yaml":     "image: nginx\n",
}

// renderedAPI is the Deployment api as a render returns it from
// c/templates/api.yaml, in namespace when it is set, whose init container
// migrate runs nginx@g and container api runs image.
func renderedAPI(namespace, image string) provider.Object {
	meta := map[string]any{"name": "api"}
	if namespace != "" {
		meta["namespace"] = namespace
	}
	return provider.Object{File: "c/templates/api.yaml", APIVersion: "apps/v1", Kind: "Deployment", Namespace: namespace, Name: "api", Doc: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta,
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
			"initContainers": []any{map[string]any{"name": "migrate", "image": "nginx@" + g}},
			"containers":     []any{map[string]any{"name": "api", "image": image}},
		}}},
	}}
}

// renderSpec is a pinned entry over the pods of prod whose pins are the
// render of the chart c by the provider name, with settings.
func renderSpec(name string, settings map[string]Settings) Spec {
	return Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod", Namespace: "prod"}), Pinned: &Pinned{
		Where:  core.Where{Files: []string{"c/**", "deploy/prod.yaml"}},
		Render: &provider.RenderSource{Provider: name, Dir: "c", Settings: settings},
	}}
}

// Settings are a render's settings, as the tests write them.
type Settings = provider.Settings

// runRendered extracts s through c in a repository of chartFiles.
func runRendered(t *testing.T, s Spec, c provider.Provider) ([]check.Value, error) {
	t.Helper()
	x, err := Build(s, c)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), extracttest.Tracked(t, chartFiles))
}

// A chart's render pins the pods as manifests do: a pod that runs another
// digest than the rendered Deployment pins is a value naming the pod, the
// container and both digests, at the template the object came from with
// no line, and the init container that runs its pin is no value. The
// render is sent the chart's files, its dir and its settings. A rendered
// object that writes no namespace is in the namespace the kubernetes
// plugin's settings name, where Helm installs it. Planted breaks: the
// namespace setting not read; the pin left at its line in the render's
// stream; the render sent without its settings.
func TestARenderedChartPinsThePods(t *testing.T) {
	var got provider.Source
	c := charted{cluster: deployed(
		ctr{group: "initContainers", name: "migrate", spec: "nginx@" + g, imageID: "docker.io/library/nginx@" + g},
		ctr{group: "containers", name: "api", spec: "nginx@" + x, status: "nginx@" + x, imageID: "docker.io/library/nginx@" + x},
	), objs: []provider.Object{renderedAPI("", "nginx:1.27@"+g)}, got: &got}
	vs, err := runRendered(t, renderSpec(Kubernetes, map[string]Settings{"namespace": {"prod"}, "values": {"c/values.yaml", "deploy/prod.yaml"}}), c)
	want := `nginx:1.27@` + g + `@c/templates/api.yaml:0 pod "prod/api-1" container "api", whose spec names ` + x + ` where git pins ` + g + `, as the runtime confirms; ` + x + ` may be another image, or one platform's manifest of the index ` + g
	if err != nil || shown(vs) != want {
		t.Fatalf("got %q, %v, want %q", shown(vs), err, want)
	}
	var settings []string
	for _, s := range got.Settings {
		settings = append(settings, s.Key+"="+s.Value)
	}
	if got.Dir != "c" || len(got.Files) != 5 || strings.Join(settings, " ") != "namespace=prod values=c/values.yaml values=deploy/prod.yaml" {
		t.Errorf("render sent dir %q, %d files, settings %v", got.Dir, len(got.Files), settings)
	}
	c.cluster = deployed(ctr{group: "containers", name: "api", spec: "nginx:1.27", status: "nginx:1.27", imageID: "docker.io/library/nginx@" + p})
	_, err = runRendered(t, renderSpec(Kubernetes, map[string]Settings{"namespace": {"prod"}}), c)
	if want := "and c/templates/api.yaml pins " + g + ": errata cannot tell"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("unconfirmed: %v, want %q", err, want)
	}
}

// A render's objects reach errata as YAML whatever file they came from, so
// an object of a .json resource is read as the YAML stream it is, and its
// pin is at that file. Planted break: the stream read under the object's
// own file name, which errata parses as one JSON document.
func TestAPinOfARenderedJSONFileReadsAsYAML(t *testing.T) {
	web := renderedAPI("prod", "nginx@"+g)
	web.File = "c/templates/web.json"
	pod := deployed(ctr{group: "containers", name: "api", spec: "nginx@" + x, imageID: "docker.io/library/nginx@" + x})
	vs, err := runRendered(t, renderSpec(Kubernetes, nil), charted{cluster: pod, objs: []provider.Object{web}})
	if want := `nginx@` + g + `@c/templates/web.json:0 pod "prod/api-1" container "api", whose spec names ` + x; err != nil || !strings.HasPrefix(shown(vs), want) {
		t.Errorf("got %q, %v, want %q", shown(vs), err, want)
	}
}

// A render that fails, a provider that does not render, and one that is
// not loaded fail the extractor, so the rule is unknown and no pod
// reads as running its pin. Globs that match no file render nothing, and
// the pods none of it pins fail it too. Planted breaks: a failed render
// read as no pins; the glob that matched nothing read as a pass.
func TestARenderThatFailsMakesPinnedUnknown(t *testing.T) {
	pod := deployed(ctr{group: "containers", name: "api", spec: "nginx@" + g, imageID: "docker.io/library/nginx@" + g})
	ns := map[string]Settings{"namespace": {"prod"}}
	for name, c := range map[string]struct {
		s    Spec
		p    provider.Provider
		want string
	}{
		"render fails":   {renderSpec(Kubernetes, ns), charted{cluster: pod, err: errors.New("parse error in api.yaml")}, "render: fake could not render c: parse error in api.yaml"},
		"cannot render":  {renderSpec(Kubernetes, ns), pod, "render: provider fake does not render"},
		"no such plugin": {renderSpec("helm", ns), charted{cluster: pod}, "render: no provider helm was loaded"},
	} {
		vs, err := runRendered(t, c.s, c.p)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %q, %v, want an error naming %q", name, shown(vs), err, c.want)
		}
	}
	s := renderSpec(Kubernetes, ns)
	s.Pinned.Files = []string{"nothing/**"}
	s.Pinned.Render.Dir = "nothing"
	_, err := runRendered(t, s, charted{cluster: pod})
	if want := `check the render's release and namespace settings against the release as installed`; err == nil || !strings.Contains(err.Error(), "none of the 1 pods read is pinned") || !strings.Contains(err.Error(), want) {
		t.Errorf("no file: %v, want none pinned and %q", err, want)
	}
}

// A rendered object that writes no namespace pins no pod when the render
// names none: with no namespace setting, or through a provider other than
// kubernetes, whose settings errata cannot read. The pod above which it
// stands makes the rule unknown, saying to set the namespace. A pin the
// render's provider cannot vouch for is not literal. Planted breaks: the
// namespace taken from another provider's settings; default assumed; the
// render's not literal mark dropped.
func TestARenderedPinWithNoNamespacePinsNoPod(t *testing.T) {
	pod := deployed(ctr{group: "containers", name: "api", spec: "nginx@" + x, imageID: "docker.io/library/nginx@" + x})
	for name, s := range map[string]Spec{
		"no setting":     renderSpec(Kubernetes, nil),
		"another plugin": renderSpec("other", map[string]Settings{"namespace": {"prod"}}),
	} {
		other := func(string) provider.Provider {
			return charted{cluster: pod, objs: []provider.Object{renderedAPI("", "nginx@"+g)}}
		}
		x, err := BuildWith(s, other)
		if err != nil {
			t.Fatal(err)
		}
		_, err = x.Extract(t.Context(), extracttest.Tracked(t, chartFiles))
		if want := `live: pod "prod/api-1" comes from Deployment "api", which c/templates/api.yaml writes with no namespace`; err == nil || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), "for a chart, set namespace in the render's settings to the namespace the release is installed in; for a kustomization, which takes no setting, write namespace in the kustomization; or write the namespace in the template") {
			t.Errorf("%s: %v, want %q and the fix", name, err, want)
		}
	}
	own := renderedAPI("prod", "nginx@"+g)
	vs, err := runRendered(t, renderSpec(Kubernetes, map[string]Settings{"namespace": {"dev"}}), charted{cluster: pod, objs: []provider.Object{own}})
	if want := `nginx@` + g + `@c/templates/api.yaml:0 pod "prod/api-1" container "api", whose spec names ` + x; err != nil || !strings.HasPrefix(shown(vs), want) {
		t.Errorf("own namespace: got %q, %v, want %q", shown(vs), err, want)
	}
	vouched := renderedAPI("prod", "nginx@"+g)
	vouched.NotLiteral = true
	vs, err = runRendered(t, renderSpec(Kubernetes, nil), charted{cluster: pod, objs: []provider.Object{vouched}})
	if want := `nginx@` + g + `@c/templates/api.yaml:0 !pod "prod/api-1" container "api"; the pin is not literal, so errata compares nothing`; err != nil || shown(vs) != want {
		t.Errorf("not literal: got %q, %v, want %q", shown(vs), err, want)
	}
}

// pinned's render is checked as a rendered entry's is when the config
// loads: it renders from files, never file, and names a provider and a
// dir. Place keeps the render, and Resolve copies its settings. Planted
// breaks: the render's source not checked; Resolve sharing the settings.
func TestAPinnedRenderIsCheckedAsRenderedIs(t *testing.T) {
	for _, c := range []struct {
		pd   Pinned
		want string
	}{
		{Pinned{Where: core.Where{File: "c/Chart.yaml"}, Render: &provider.RenderSource{Provider: Kubernetes, Dir: "c"}}, "live: pinned: render: write files"},
		{Pinned{Where: core.Where{Files: []string{"c/**"}}, Render: &provider.RenderSource{Provider: Kubernetes}}, "live: pinned: render: dir names no directory"},
		{Pinned{Where: core.Where{Files: []string{"c/**"}}, Render: &provider.RenderSource{Dir: "c"}}, "live: pinned: render: provider names no plugin"},
	} {
		s := renderSpec(Kubernetes, nil)
		s.Pinned = &c.pd
		if _, err := Build(s, charted{}); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.pd, err, c.want)
		}
	}
	s := renderSpec(Kubernetes, map[string]Settings{"namespace": {"prod"}})
	if p := Place(s); p.Pinned.Render == nil || p.Pinned.Render.Dir != "c" {
		t.Errorf("Place %+v", p.Pinned)
	}
	r := Resolve(s)
	r.Pinned.Render.Settings["namespace"][0] = "dev"
	if s.Pinned.Render.Settings["namespace"][0] != "prod" {
		t.Error("Resolve shares the render's settings with the spec it was given")
	}
}
