package gitopsres

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// docs are the documents of src, as the yaml reader parses them.
func docs(t *testing.T, src string) []*core.Node {
	t.Helper()
	ds, err := yaml.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return ds
}

// hits lists hs as "text@line place", with a ! after a not literal text.
func hits(hs []Hit) string {
	var out []string
	for _, h := range hs {
		mark := ""
		if h.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s%s@%d %s", h.Node.Text, mark, h.Node.Line, h.At))
	}
	return strings.Join(out, ", ")
}

// readAll is field read in every document of src, or the error.
func readAll(t *testing.T, src, field string) string {
	t.Helper()
	var out []string
	for _, d := range docs(t, src) {
		hs, err := Read(d, field)
		if err != nil {
			return "error: " + err.Error()
		}
		if s := hits(hs); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " | ")
}

// applicationDoc writes each field of an Argo CD Application, two sources
// in spec.sources and one in spec.source, which Argo CD passes over.
const applicationDoc = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: web
spec:
  source:
    repoURL: https://charts.example.com
    chart: podinfo
    targetRevision: 6.5.0
  sources:
  - repoURL: https://git.example.com/app.git
    path: deploy/web
    targetRevision: main
  - repoURL: oci://ghcr.io/example
    chart: redis
    targetRevision: 18.0.0
  destination:
    # no server: Argo CD refuses a destination that names both
    name: in-cluster
    namespace: web
  syncPolicy:
    syncOptions:
    - CreateNamespace=true
    - ~
    - ServerSideApply=true
`

// An Application's fields are read in each item of spec.sources, which
// Argo CD syncs from in place of spec.source; a chart's version is the
// targetRevision of a source that names a chart, and a null is the field
// left out. Planted breaks: spec.sources not read, the version read from
// every source, a null item of syncOptions kept, destination.name not
// read, spec.source read beside spec.sources.
func TestApplicationFields(t *testing.T) {
	for _, c := range []struct{ field, want string }{
		{Source, "https://git.example.com/app.git@11 spec.sources[0].repoURL, oci://ghcr.io/example@14 spec.sources[1].repoURL"},
		{Revision, "main@13 spec.sources[0].targetRevision, 18.0.0@16 spec.sources[1].targetRevision"},
		{Chart, "redis@15 spec.sources[1].chart"},
		{Version, "18.0.0@16 spec.sources[1].targetRevision"},
		{Path, "deploy/web@12 spec.sources[0].path"},
		{Destination, "in-cluster@19 spec.destination.name"},
		{Namespace, "web@20 spec.destination.namespace"},
		{SyncOptions, "CreateNamespace=true@23 spec.syncPolicy.syncOptions[0], ServerSideApply=true@25 spec.syncPolicy.syncOptions[2]"},
		{Interval, ""},
	} {
		if got := readAll(t, applicationDoc, c.field); got != c.want {
			t.Errorf("%s: got %q, want %q", c.field, got, c.want)
		}
	}
}

// project is an AppProject with two source repositories and two
// destinations.
const project = `apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata: {name: team}
spec:
  sourceRepos:
  - https://git.example.com/*
  - ~
  destinations:
  - {server: https://kubernetes.default.svc, namespace: team-*}
  - {name: in-cluster, namespace: other}
`

// An AppProject's sources are its sourceRepos, and its destinations each
// item's server or name and namespace. Planted breaks: the name of a
// destination not read, the namespace read with the destination.
func TestAppProjectFields(t *testing.T) {
	for _, c := range []struct{ field, want string }{
		{Source, "https://git.example.com/*@6 spec.sourceRepos[0]"},
		{Destination, "https://kubernetes.default.svc@9 spec.destinations[0].server, in-cluster@10 spec.destinations[1].name"},
		{Namespace, "team-*@9 spec.destinations[0].namespace, other@10 spec.destinations[1].namespace"},
		{Revision, ""},
	} {
		if got := readAll(t, project, c.field); got != c.want {
			t.Errorf("%s: got %q, want %q", c.field, got, c.want)
		}
	}
}

// flux is one object of each Flux kind the package reads.
const flux = `apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata: {name: infra, namespace: flux-system}
spec:
  url: https://github.com/example/infra
  interval: 5m
  ref:
    branch: main
    tag: v1.2.0
    semver: ">=1.0.0"
    name: refs/heads/main
    commit: 0123abcd
---
apiVersion: source.toolkit.fluxcd.io/v1beta2
kind: OCIRepository
metadata: {name: manifests}
spec:
  url: oci://ghcr.io/example/manifests
  interval: 10m
  ref: {tag: "1.0", semver: "1.x", digest: "sha256:ab"}
---
apiVersion: source.toolkit.fluxcd.io/v1
kind: HelmRepository
metadata: {name: podinfo}
spec: {url: https://stefanprodan.github.io/podinfo, interval: 1h}
---
apiVersion: source.toolkit.fluxcd.io/v1
kind: HelmChart
metadata: {name: podinfo}
spec:
  chart: podinfo
  version: 6.x
  sourceRef: {kind: HelmRepository, name: podinfo}
  interval: 30m
---
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata: {name: podinfo, namespace: apps}
spec:
  interval: 15m
  targetNamespace: web
  chartRef: {kind: OCIRepository, name: charts}
  chart:
    spec:
      chart: podinfo
      version: ">=6.0.0 <7.0.0"
      sourceRef: {kind: HelmRepository, name: podinfo}
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: apps}
spec:
  interval: 10m
  path: ./apps
  sourceRef: {kind: GitRepository, name: infra}
  targetNamespace: apps
`

// Each Flux kind's fields are read where it writes them: a source's url, or
// the name of the source a release, a chart or a Kustomization refers
// to; every ref of a GitRepository and an OCIRepository; a chart and its
// version; a path, a target namespace and an interval. The revision is
// the one ref the controller checks out (TestFluxRefPrecedence). Planted
// breaks: the ref's commit not read, chartRef not read, the
// OCIRepository's digest not read, the HelmChart's version read from
// spec.chart.spec.
func TestFluxFields(t *testing.T) {
	for _, c := range []struct{ field, want string }{
		{Source, "https://github.com/example/infra@5 spec.url | oci://ghcr.io/example/manifests@18 spec.url | https://stefanprodan.github.io/podinfo@25 spec.url | podinfo@33 spec.sourceRef.name | podinfo@47 spec.chart.spec.sourceRef.name, charts@42 spec.chartRef.name | infra@55 spec.sourceRef.name"},
		{Revision, "0123abcd@12 spec.ref.commit | sha256:ab@20 spec.ref.digest"},
		{Chart, "podinfo@31 spec.chart | podinfo@45 spec.chart.spec.chart"},
		{Version, "6.x@32 spec.version | >=6.0.0 <7.0.0@46 spec.chart.spec.version"},
		{Path, "./apps@54 spec.path"},
		{Namespace, "web@41 spec.targetNamespace | apps@56 spec.targetNamespace"},
		{Interval, "5m@6 spec.interval | 10m@19 spec.interval | 1h@25 spec.interval | 30m@34 spec.interval | 15m@40 spec.interval | 10m@53 spec.interval"},
		{SyncOptions, ""},
	} {
		if got := readAll(t, flux, c.field); got != c.want {
			t.Errorf("%s: got %q, want %q", c.field, got, c.want)
		}
	}
}

// An object is of a GitOps kind only when its apiVersion names the kind's
// API group, at any version: kustomize's own Kustomization, an Application
// of another group, one with no group and one with no apiVersion are
// none. Planted breaks: the group not compared, the version compared.
func TestKindOfComparesTheGroup(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"apiVersion: kustomize.toolkit.fluxcd.io/v1beta2\nkind: Kustomization\n", "Kustomization"},
		{"apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n", ""},
		{"apiVersion: argoproj.io/v1alpha1\nkind: Application\n", "Application"},
		{"apiVersion: app.k8s.io/v1beta1\nkind: Application\n", ""},
		{"apiVersion: v1\nkind: Application\n", ""},
		{"apiVersion: argoproj.io\nkind: Application\n", ""},
		{"kind: Application\n", ""},
		{"apiVersion: argoproj.io/v1alpha1\nkind: Rollout\n", ""},
		{"- a\n", ""},
	} {
		if got := KindOf(docs(t, c.src)[0]); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}

// Kinds lists every kind, and Fields each kind's fields, sorted, and none
// for a kind the package does not read.
func TestKindsAndFields(t *testing.T) {
	if got := strings.Join(Kinds(), " "); got != "AppProject Application ApplicationSet GitRepository HelmChart HelmRelease HelmRepository Kustomization OCIRepository" {
		t.Errorf("Kinds: %s", got)
	}
	for k, want := range map[string]string{
		"Application":    "chart destination namespace path revision source sync_options value_files version",
		"ApplicationSet": "chart destination namespace path revision source sync_options version",
		"AppProject":     "destination namespace source",
		"HelmRelease":    "chart interval namespace source version",
		"Rollout":        "",
	} {
		if got := strings.Join(Fields(k), " "); got != want {
			t.Errorf("Fields(%s): got %q, want %q", k, got, want)
		}
	}
	if Fields("Rollout") != nil {
		t.Error("Fields of a kind not read is not nil")
	}
}

// A place that holds a mapping or a list where the kind writes a scalar,
// a scalar where it writes a list, a source that is no mapping, and a
// destination that names both a server and a name, are errors naming the
// line and the place; a destination where one is empty or computed is
// read, unless it keeps text outside its tags, which Argo CD keeps too.
// Planted breaks: the shape of a scalar not checked, the shape of a list
// not checked, a source not checked, a destination's server and name not
// checked, an empty or a computed one taken for a name, text around a tag
// not read, goTemplate's syntax not read.
func TestShapesTheControllerRefuses(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n"
	set := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nmetadata: {name: a}\nspec:\n"
	for _, c := range []struct{ src, field, want string }{
		{app + "  source: {repoURL: [a]}\n", Source, "error: line 5: spec.source.repoURL is a sequence, not a scalar"},
		{app + "  source: {chart: {a: b}}\n", Version, "error: line 5: spec.source.chart is a mapping, not a scalar"},
		{app + "  source: {chart: c, targetRevision: [1]}\n", Version, "error: line 5: spec.source.targetRevision is a sequence, not a scalar"},
		{app + "  source: x\n", Source, "error: line 5: spec.source is not a mapping"},
		{app + "  sources: [x]\n", Path, "error: line 5: spec.sources[0] is not a mapping"},
		{app + "  sources: x\n", Chart, "error: line 5: spec.sources is not a list"},
		{app + "  syncPolicy: {syncOptions: x}\n", SyncOptions, "error: line 5: spec.syncPolicy.syncOptions is not a list"},
		{app + "  syncPolicy: {syncOptions: [[x]]}\n", SyncOptions, "error: line 5: spec.syncPolicy.syncOptions[0] is a sequence, not a scalar"},
		{app + "  destination: {server: {}}\n", Destination, "error: line 5: spec.destination.server is a mapping, not a scalar"},
		{app + "  destination: {server: s,\n    name: n}\n", Destination, "error: line 6: spec.destination.server and spec.destination.name are both set, and Argo CD refuses a destination that names both a server and a name"},
		{app + "  destination: {server: s, name: ''}\n", Destination, "s@5 spec.destination.server, @5 spec.destination.name"},
		{app + "  destination: {server: '', name: n}\n", Destination, "@5 spec.destination.server, n@5 spec.destination.name"},
		{set + "  template: {spec: {destination: {server: '{{s}}', name: n}}}\n", Destination, "{{s}}!@5 spec.template.spec.destination.server, n@5 spec.template.spec.destination.name"},
		{set + "  template: {spec: {destination: {server: s, name: '${n}'}}}\n", Destination, "s@5 spec.template.spec.destination.server, ${n}@5 spec.template.spec.destination.name"},
		{set + "  template: {spec: {destination: {server: 'https://{{s}}', name: n}}}\n", Destination, "error: line 5: spec.template.spec.destination.server and spec.template.spec.destination.name are both set, and Argo CD refuses a destination that names both a server and a name"},
		{set + "  goTemplate: true\n  template: {spec: {destination: {server: 'https://{{ .s }}', name: n}}}\n", Destination, "error: line 6: spec.template.spec.destination.server and spec.template.spec.destination.name are both set, and Argo CD refuses a destination that names both a server and a name"},
		{set + "  goTemplate: true\n  template: {spec: {destination: {server: '{{ if .s }}https://x{{ end }}', name: n}}}\n", Destination, "{{ if .s }}https://x{{ end }}!@6 spec.template.spec.destination.server, n@6 spec.template.spec.destination.name"},
		{app + "  destination: {server: 'https://{{s}}', name: n}\n", Destination, "error: line 5: spec.destination.server and spec.destination.name are both set, and Argo CD refuses a destination that names both a server and a name"},
		{app + "  destination: {server: s, name: 'https://{{n}}'}\n", Destination, "error: line 5: spec.destination.server and spec.destination.name are both set, and Argo CD refuses a destination that names both a server and a name"},
		{app + "  destination: {server: !Ref s, name: n}\n", Destination, "s@5 spec.destination.server, n@5 spec.destination.name"},
		{app + "  destination: {server: !Sub 'https://{{s}}', name: n}\n", Destination, "https://{{s}}@5 spec.destination.server, n@5 spec.destination.name"},
		{"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nspec:\n  destinations: x\n", Namespace, "error: line 4: spec.destinations is not a list"},
		{"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nspec:\n  destinations: [{namespace: [a]}]\n", Namespace, "error: line 4: spec.destinations[0].namespace is a sequence, not a scalar"},
		{"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nspec:\n  destinations: ~\n  sourceRepos: ~\n", Namespace, ""},
		{set + "  generators: x\n  template: {spec: {source: {repoURL: a}}}\n", Source, "error: line 5: spec.generators is not a list"},
		{set + "  generators: [{git: {repoURL: [a]}}]\n", Source, "error: line 5: spec.generators[0].git.repoURL is a sequence, not a scalar"},
		{set + "  generators: [{git: {revision: [a]}}]\n", Revision, "error: line 5: spec.generators[0].git.revision is a sequence, not a scalar"},
		{set + "  template: {spec: {source: {repoURL: [a]}}}\n", Source, "error: line 5: spec.template.spec.source.repoURL is a sequence, not a scalar"},
		{set + "  generators: x\n  template: {spec: {source: {chart: c}}}\n", Chart, "error: line 5: spec.generators is not a list"},
		{"apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {tag: {}}}\n", Revision, "error: line 3: spec.ref.tag is a mapping, not a scalar"},
	} {
		if got := readAll(t, c.src, c.field); got != c.want {
			t.Errorf("%q %s: got %q, want %q", c.src, c.field, got, c.want)
		}
	}
}

// textAround holds a text that keeps a character outside its tags,
// whatever they render to: any tag in fasttemplate, a blank too unless a
// tag writes a trim mark, and a field of the parameters or a comment
// alone under goTemplate, where a blank does not count. Planted breaks:
// blanks taken for text under goTemplate or beside a mark, blanks not
// taken for text in fasttemplate, the trim set without CR and LF, a {{
// with no }} taken for a tag, an action under goTemplate taken for a
// field, a comment not taken for one, a comment that ends early taken for
// one, a text with no tag taken for one.
func TestTextAround(t *testing.T) {
	for _, c := range []struct {
		text       string
		goTemplate bool
		want       bool
	}{
		{"https://{{s}}", false, true},
		{"{{s}}/x", false, true},
		{"{{ if .s }}x{{ end }}", false, true},
		{"{{}}}", false, true},
		{"https://{{ .s }}", true, true},
		{"x{{- .s -}}", true, true},
		{"{{ if .s }}x{{ end }}", true, false},
		{"x{{ .s | lower }}", true, false},
		{" {{s}}\t", false, true},
		{" {{- s }}", false, false},
		{" {{ .s }}\t", true, false},
		{"{{ .s -}}\n", true, false},
		{"x{{/* c */}}", true, true},
		{"x{{- /* c */ -}}", true, true},
		{"x{{/* c */ d */}}", true, false},
		{"{{s}}{{n}}", false, false},
		{"x{{s", false, false},
		{"x{{s}}{{", false, false},
		{"x", false, false},
		{"", true, false},
	} {
		if got := textAround(c.text, c.goTemplate); got != c.want {
			t.Errorf("textAround(%q, %v) = %v, want %v", c.text, c.goTemplate, got, c.want)
		}
	}
}

// Computed holds a template's {{ and a ${name} Flux substitutes, and no
// other $ or brace. Planted breaks: {{ not read, a ${ with no } read, a
// second ${ after a first that is none not read, a digit first read.
func TestComputed(t *testing.T) {
	for text, want := range map[string]bool{
		"{{ .Values.tag }}":  true,
		"v{{version}}":       true,
		"${cluster}":         true,
		"apps/${region:=eu}": true,
		"${_x}":              true,
		"${#name}":           true,
		"${Name}":            true,
		"${a}":               true,
		"${A}":               true,
		"${z}":               true,
		"${Z}":               true,
		"${@}":               false,
		"$ {x} ${1} ${x}":    true,
		"${1}":               false,
		"${x":                false,
		"${":                 false,
		"$x {x} {x}":         false,
		"1.2.3":              false,
		"{ {x} }":            false,
		"${}":                false,
		"${-x}":              false,
		"${[x}":              false,
		"${`x}":              false,
		"${{x}":              true,
		"${zx}":              true,
		"${Zx}":              true,
		"${@x}":              false,
	} {
		if got := Computed(text); got != want {
			t.Errorf("Computed(%q) = %v, want %v", text, got, want)
		}
	}
}

// chartsOf lists the charts of every document of src as "name@place:
// versions".
func chartsOf(t *testing.T, src string) string {
	t.Helper()
	var out []string
	for _, d := range docs(t, src) {
		cs, err := Charts(d)
		if err != nil {
			return "error: " + err.Error()
		}
		for _, c := range cs {
			out = append(out, c.Name+"@"+c.At+": "+hits(c.Versions))
		}
	}
	return strings.Join(out, " | ")
}

// Charts are the charts an Application's sources name, each with its
// targetRevision or none, and a Flux HelmChart's and HelmRelease's chart
// with its version; a source with no chart names none. Planted breaks: a
// source with no chart given, the HelmRelease's version read from spec.
func TestCharts(t *testing.T) {
	want := "redis@spec.sources[1].chart: 18.0.0@16 spec.sources[1].targetRevision"
	if got := chartsOf(t, applicationDoc); got != want {
		t.Errorf("Application: got %q, want %q", got, want)
	}
	want = "podinfo@spec.chart: 6.x@32 spec.version | podinfo@spec.chart.spec.chart: >=6.0.0 <7.0.0@46 spec.chart.spec.version"
	if got := chartsOf(t, flux); got != want {
		t.Errorf("Flux: got %q, want %q", got, want)
	}
	if got := chartsOf(t, project); got != "" {
		t.Errorf("AppProject: got %q", got)
	}
	bad := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nspec: {chart: {spec: {chart: c, version: [1]}}}\n"
	if got := chartsOf(t, bad); got != "error: line 3: spec.chart.spec.version is a sequence, not a scalar" {
		t.Errorf("bad version: got %q", got)
	}
	bad = "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nspec: {chart: {spec: {chart: [c]}}}\n"
	if got := chartsOf(t, bad); got != "error: line 3: spec.chart.spec.chart is a sequence, not a scalar" {
		t.Errorf("bad chart: got %q", got)
	}
	bad = "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {sources: [{chart: [c]}]}\n"
	if got := chartsOf(t, bad); got != "error: line 3: spec.sources[0].chart is a sequence, not a scalar" {
		t.Errorf("bad Application chart: got %q", got)
	}
	bad = "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {sources: x}\n"
	if got := chartsOf(t, bad); got != "error: line 3: spec.sources is not a list" {
		t.Errorf("bad Application sources: got %q", got)
	}
}

// Name is an object's metadata.name, "" when it writes none or no
// scalar.
func TestName(t *testing.T) {
	for src, want := range map[string]string{"metadata: {name: a}\n": "a", "metadata: {name: [a]}\n": "", "kind: x\n": "", "metadata: x\n": ""} {
		if got := Name(docs(t, src)[0]); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
	if !slices.Equal(Fields("GitRepository"), []string{Interval, Revision, Source}) {
		t.Errorf("GitRepository fields: %v", Fields("GitRepository"))
	}
}

// Argo CD syncs from each item of spec.sources when it holds one, and from
// spec.source otherwise (ApplicationSpec.GetSources), in an Application
// and in an ApplicationSet's template. A source hydrator replaces both:
// the source, revision and path it syncs from are refused, and it names
// no chart. Planted breaks: spec.source read beside spec.sources, an
// empty spec.sources taken for sources, the hydrator not asked.
func TestApplicationSourcesAsArgoCDReadsThem(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n"
	set := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nmetadata: {name: a}\nspec:\n  template:\n    spec:\n"
	for _, c := range []struct{ src, field, want string }{
		{app + "  source: {repoURL: old, targetRevision: old}\n  sources: [{repoURL: new, targetRevision: new}]\n", Revision, "new@6 spec.sources[0].targetRevision"},
		{app + "  source: {repoURL: old, targetRevision: old}\n  sources: []\n", Revision, "old@5 spec.source.targetRevision"},
		{app + "  source: {repoURL: old, targetRevision: old}\n  sources: ~\n", Source, "old@5 spec.source.repoURL"},
		{app + "  source: {repoURL: stale, path: p}\n  sourceHydrator: {drySource: {repoURL: r}}\n", Path, "error: line 6: spec.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read"},
		{app + "  sourceHydrator: {syncSource: {targetBranch: b}}\n  source: {chart: c, targetRevision: 1.0.0}\n", Version, ""},
		{app + "  sourceHydrator: ~\n  source: {targetRevision: t}\n", Revision, "t@6 spec.source.targetRevision"},
		{set + "      source: {targetRevision: old}\n      sources: [{targetRevision: new}]\n", Revision, "new@8 spec.template.spec.sources[0].targetRevision"},
		{set + "      source: {targetRevision: stale}\n      sourceHydrator: {}\n", Revision, "error: line 8: spec.template.spec.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read"},
	} {
		if got := readAll(t, c.src, c.field); got != c.want {
			t.Errorf("%q %s:\ngot  %q\nwant %q", c.src, c.field, got, c.want)
		}
	}
	hydrated := app + "  sourceHydrator: {drySource: {repoURL: r}}\n  source: {chart: c, targetRevision: 1.0.0}\n"
	if got := chartsOf(t, hydrated); got != "" {
		t.Errorf("a hydrated Application's charts: %q", got)
	}
}

// Every field the kinds read is a string in their schema, so a number or a
// boolean there is refused, as the API server refuses the object: a YAML
// 1.20 is no version 1.20. Planted break: the scalar's type not checked.
func TestScalarsMustBeStrings(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n"
	for _, c := range []struct{ src, field, want string }{
		{app + "  source: {targetRevision: 1.20}\n", Revision, "error: line 5: spec.source.targetRevision is a number, not a string, which the resource's schema refuses"},
		{app + "  syncPolicy: {syncOptions: [true]}\n", SyncOptions, "error: line 5: spec.syncPolicy.syncOptions[0] is a boolean, not a string, which the resource's schema refuses"},
		{app + "  source: {targetRevision: '1.20'}\n", Revision, "1.20@5 spec.source.targetRevision"},
	} {
		if got := readAll(t, c.src, c.field); got != c.want {
			t.Errorf("%q:\ngot  %q\nwant %q", c.src, got, c.want)
		}
	}
}

// A GitRepository's revision is the one ref the controller checks out, by
// the switch of fluxcd/pkg's gogit Client.clone: commit, then name, tag,
// semver and branch. An OCIRepository's is its digest, then semver, then
// tag (OCIRepositoryReconciler.getArtifactRef). Each pair of refs gives
// the first. Planted breaks: every ref read, tag after semver, digest
// after tag.
func TestFluxRefPrecedence(t *testing.T) {
	for _, k := range []struct {
		head string
		refs []string
	}{
		{"apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\n", []string{"commit", "name", "tag", "semver", "branch"}},
		{"apiVersion: source.toolkit.fluxcd.io/v1beta2\nkind: OCIRepository\n", []string{"digest", "semver", "tag"}},
	} {
		for i, a := range k.refs {
			for _, b := range k.refs[i+1:] {
				for _, ref := range []string{a + ": A, " + b + ": B", b + ": B, " + a + ": A"} {
					src := k.head + "spec: {ref: {" + ref + "}}\n"
					if got, want := readAll(t, src, Revision), "A@3 spec.ref."+a; got != want {
						t.Errorf("%q: got %q, want %q", src, got, want)
					}
				}
			}
		}
	}
	if got := readAll(t, "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {commit: ~, branch: b}}\n", Revision); got != "b@3 spec.ref.branch" {
		t.Errorf("a null commit: %q", got)
	}
	if got := readAll(t, "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {commit: c, branch: [b]}}\n", Revision); got != "error: line 3: spec.ref.branch is a sequence, not a scalar" {
		t.Errorf("a ref of the wrong shape after the first: %q", got)
	}
	// Client.clone and getArtifactRef test each ref with != "", so an
	// empty one is the ref left out. Planted break: the empty text taken.
	for src, want := range map[string]string{
		"apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {commit: '', branch: main}}\n":             "main@3 spec.ref.branch",
		"apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {tag: '', semver: '1.x'}}\n":               "1.x@3 spec.ref.semver",
		"apiVersion: source.toolkit.fluxcd.io/v1beta2\nkind: OCIRepository\nspec: {ref: {digest: '', tag: v1}}\n":             "v1@3 spec.ref.tag",
		"apiVersion: source.toolkit.fluxcd.io/v1beta2\nkind: OCIRepository\nspec: {ref: {digest: '', semver: '', tag: ''}}\n": "",
	} {
		if got := readAll(t, src, Revision); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
}

// ranged lists hs as "text:Ranged".
func ranged(hs []Hit) string {
	var out []string
	for _, h := range hs {
		out = append(out, fmt.Sprintf("%s:%v", h.Node.Text, h.Ranged()))
	}
	return strings.Join(out, ", ")
}

// A chart's version and a Flux semver ref are constraints, which only one
// exact version of three numbers leaves literal: Masterminds reads the
// rest, such as ~> 1.2 or 1.2, otherwise than errata's semver may, and
// refuses a pre-release with an empty identifier or a number with a
// leading zero. A git source's targetRevision is ranged when Argo CD
// resolves it as a constraint (TestTagConstraints), and any other ref is
// no constraint. Planted breaks: Constraint not set on a chart's version,
// on a HelmChart's version, on a revision of a chart source, on a semver
// ref, on a value a list element fills; the exact version's pattern
// loosened, its pre-release as it was before.
func TestConstraintsAreExactOrRanged(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n  sources:\n  - {chart: c, targetRevision: '~> 1.2'}\n  - {chart: d, targetRevision: 1.2.3}\n  - {path: p, targetRevision: 1.x}\n"
	chart := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: HelmChart\nspec: {chart: c, version: 6.x}\n"
	release := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nspec: {chart: {spec: {chart: c, version: '>=1'}}}\n"
	gitSemver := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {semver: '1.2'}}\n"
	gitTag := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nspec: {ref: {tag: '1.2'}}\n"
	set := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n  generators: [{list: {elements: [{v: '~1.0'}, {v: 1.0.0}]}}]\n  template: {spec: {source: {chart: c, targetRevision: '{{v}}'}}}\n"
	for _, c := range []struct{ src, field, want string }{
		{app, Version, "~> 1.2:true, 1.2.3:false"},
		{app, Revision, "~> 1.2:true, 1.2.3:false, 1.x:true"},
		{chart, Version, "6.x:true"},
		{release, Version, ">=1:true"},
		{gitSemver, Revision, "1.2:true"},
		{gitTag, Revision, "1.2:false"},
		{set, Version, "~1.0:true, 1.0.0:false"},
	} {
		hs, err := Read(docs(t, c.src)[0], c.field)
		if got := ranged(hs); err != nil || got != c.want {
			t.Errorf("%q %s: got %q, %v, want %q", c.src, c.field, got, err, c.want)
		}
	}
	for text, want := range map[string]bool{
		"1.2.3": false, "v1.2.3": false, "0.10.0": false, "1.2.3-rc.1": false, "10.20.30-0": false,
		"1.2": true, "1": true, "=1.2.3": true, "1.2.3+b": true, "01.2.3": true, "1.02.3": true, "1.2.03": true,
		"1.2.3 ": true, " 1.2.3": true, "1.2.3 || 2.0.0": true, "1.x.0": true, "1.2.3-": true, "1.2.3-r c": true,
		"1.2.3-01": true, "1.2.3-rc.01": true, "1.2.3-rc..1": true, "1.2.3-.rc": true, "1.2.3-rc.": true,
		"1.2.3-0a": false, "1.2.3-rc-1.x-y": false, "1.2.3-0.10": false,
	} {
		h := Hit{Node: &core.Node{Text: text}, Constraint: true}
		if got := h.Ranged(); got != want {
			t.Errorf("Ranged(%q) = %v, want %v", text, got, want)
		}
	}
	if (Hit{Node: &core.Node{Text: "1.x"}}).Ranged() {
		t.Error("a value that is no constraint is ranged")
	}
}

// tagged lists the targetRevision hits of the Argo CD Application or
// ApplicationSet in src as "text:Ranged", a ! after a not literal one.
func tagged(t *testing.T, src string) string {
	t.Helper()
	hs, err := Read(docs(t, src)[0], Revision)
	if err != nil {
		return "error: " + err.Error()
	}
	var out []string
	for _, h := range hs {
		mark := ""
		if h.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s%s:%v", h.Node.Text, mark, h.Ranged()))
	}
	return strings.Join(out, ", ")
}

// Argo CD resolves the targetRevision of a source with no chart through
// versions.MaxVersion: a text Masterminds reads as a version is taken as
// written, and one it reads as a constraint and not as a version is the
// highest tag it admits, so it is ranged. An empty one is HEAD. A text
// both refuse, such as a branch or 1.2.3-01, is taken as written. Planted
// breaks: Tagged not asked, the version not tried first, a range a - b
// not rewritten, a group after || not checked, the empty text taken.
func TestTagConstraints(t *testing.T) {
	for text, want := range map[string]bool{
		"main": false, "HEAD": false, "feature/x": false, "release-1.x": false, "0123abcd": false,
		"1": false, "1.2": false, "v1.0.0": false, "1.2.3-rc.1+b": false, "01.2.3": false, "1.2.3-01": false,
		"1.0 || main": false, "1.0 - main": false, "": true,
		"1.x": true, "v1.x": true, "*": true, "x": true, "~> 1.2": true, ">=1.0": true, "^1.2": true,
		"!=1.0": true, "1.2.3, <2": true, ">1 <2": true, "1.0 - 2.0": true, "1.0 - 2.0 || 3.x": true,
		"1.0.0 || 2.x": true, "=1.2.3": true, " 1.2.3": true,
	} {
		h := Hit{Node: &core.Node{Text: text}, Tagged: true}
		if got := h.Ranged(); got != want {
			t.Errorf("Ranged(%q) = %v, want %v", text, got, want)
		}
	}
}

// An Application's git source is Tagged, and so is the revision an
// ApplicationSet's list element fills in its template and a git
// generator's revision; a chart source is a Constraint instead. A source
// with a tagPrefix, which Argo CD puts before the version it resolves, is
// not literal, also where an element fills it; an empty one is no prefix.
// Planted breaks: the source's revision not Tagged, a filled value not
// keeping the template's marks, the git generator's revision not Tagged,
// the tagPrefix not asked, an empty tagPrefix taken for one.
func TestArgoRevisionsAreTagged(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec:\n  sources:\n"
	set := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nspec:\n"
	for _, c := range []struct{ src, want string }{
		{app + "  - {path: p, targetRevision: 1.x}\n  - {path: p, targetRevision: main}\n  - {chart: c, targetRevision: '1.2'}\n", "1.x:true, main:false, 1.2:true"},
		{app + "  - {path: p, targetRevision: 1.0.0, tagPrefix: v}\n  - {path: p, targetRevision: 1.0.0, tagPrefix: ''}\n  - {path: p, targetRevision: 1.0.0, tagPrefix: ~}\n", "1.0.0!:false, 1.0.0:false, 1.0.0:false"},
		{set + "  generators: [{list: {elements: [{v: 1.x}, {v: main}]}}]\n  template: {spec: {source: {path: p, targetRevision: '{{v}}'}}}\n", "1.x:true, main:false"},
		{set + "  generators: [{list: {elements: [{v: main}]}}]\n  template: {spec: {source: {path: p, tagPrefix: c/, targetRevision: '{{v}}'}}}\n", "main!:false"},
		{set + "  generators: [{git: {repoURL: r, revision: '~1.2'}}]\n", "~1.2:true"},
	} {
		if got := tagged(t, c.src); got != c.want {
			t.Errorf("%q:\ngot  %q\nwant %q", c.src, got, c.want)
		}
	}
}

// Flux reads a chart's version only from a HelmRepository: from a
// GitRepository or a Bucket it builds the chart its Chart.yaml writes, so
// the version, as Read and Charts give it, is not literal, and so is one
// with no sourceRef.kind. Planted breaks: the kind not asked in Read, in
// Charts.
func TestFluxVersionOnlyFromAHelmRepository(t *testing.T) {
	release := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nspec: {chart: {spec: {chart: c, version: 1.0.0, sourceRef: {kind: %s, name: s}}}}\n"
	chart := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: HelmChart\nspec: {chart: c, version: 1.0.0, sourceRef: {kind: %s, name: s}}\n"
	for _, c := range []struct{ src, kind, read, charts string }{
		{release, "HelmRepository", "1.0.0@3 spec.chart.spec.version", "c@spec.chart.spec.chart: 1.0.0@3 spec.chart.spec.version"},
		{release, "GitRepository", "1.0.0!@3 spec.chart.spec.version", "c@spec.chart.spec.chart: 1.0.0!@3 spec.chart.spec.version"},
		{release, "Bucket", "1.0.0!@3 spec.chart.spec.version", "c@spec.chart.spec.chart: 1.0.0!@3 spec.chart.spec.version"},
		{release, "~", "1.0.0!@3 spec.chart.spec.version", "c@spec.chart.spec.chart: 1.0.0!@3 spec.chart.spec.version"},
		{chart, "HelmRepository", "1.0.0@3 spec.version", "c@spec.chart: 1.0.0@3 spec.version"},
		{chart, "GitRepository", "1.0.0!@3 spec.version", "c@spec.chart: 1.0.0!@3 spec.version"},
		{chart, "Bucket", "1.0.0!@3 spec.version", "c@spec.chart: 1.0.0!@3 spec.version"},
	} {
		src := fmt.Sprintf(c.src, c.kind)
		if got := readAll(t, src, Version); got != c.read {
			t.Errorf("%q Read: got %q, want %q", src, got, c.read)
		}
		if got := chartsOf(t, src); got != c.charts {
			t.Errorf("%q Charts: got %q, want %q", src, got, c.charts)
		}
	}
}

// NotLiteralIn holds every mark a reader gives a hit: the hit's own, the
// parser's on its node, a range, a computed text, and in YAML alone a
// text YAML 1.1 reads as no string. Planted breaks: each of the five left
// out, the YAML 1.1 reading asked of JSON.
func TestNotLiteralIn(t *testing.T) {
	str := func(s string) *core.Node { return &core.Node{Shape: core.Scalar, Text: s} }
	for _, c := range []struct {
		name string
		h    Hit
		yaml bool
		want bool
	}{
		{"plain", Hit{Node: str("main")}, true, false},
		{"hit", Hit{Node: str("main"), NotLiteral: true}, false, true},
		{"node", Hit{Node: &core.Node{Shape: core.Scalar, Text: "main", NotLiteral: true}}, false, true},
		{"range", Hit{Node: str("1.x"), Constraint: true}, false, true},
		{"computed", Hit{Node: str("${v}")}, false, true},
		{"yaml on", Hit{Node: str("on")}, true, true},
		{"json on", Hit{Node: str("on")}, false, false},
		{"yaml quoted", Hit{Node: str("a: b")}, true, false},
	} {
		if got := c.h.NotLiteralIn(c.yaml); got != c.want {
			t.Errorf("%s: NotLiteralIn(%v) = %v, want %v", c.name, c.yaml, got, c.want)
		}
	}
}

// A list the file only computes, such as one under a tag errata does not
// know, that holds no item is refused in each walk over a list: an
// Application's sources, a list of scalars, an ApplicationSet's generators
// and a list generator's elements, and an AppProject's destinations. A
// value read in such a list that holds items is not literal. Planted
// breaks: computedEmpty always nil, its call in add dropped.
func TestComputedListsRefuse(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n"
	set := "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nmetadata: {name: a}\nspec:\n  template: {spec: {source: {repoURL: '{{r}}'}}}\n"
	refused := " is a list the file only computes and holds no item, which the program that loads the file may fill; errata cannot tell, so it refuses rather than read none"
	for _, c := range []struct{ src, field, want string }{
		{app + "  sources: !Ref []\n  source: {repoURL: a}\n", Source, "error: line 5: spec.sources" + refused},
		{app + "  syncPolicy: {syncOptions: !Ref []}\n", SyncOptions, "error: line 5: spec.syncPolicy.syncOptions" + refused},
		{set + "  generators: !Ref []\n", Source, "error: line 6: spec.generators" + refused},
		{set + "  generators: [{list: {elements: !Ref []}}]\n", Source, "error: line 6: spec.generators[0].list.elements" + refused},
		{"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nspec:\n  destinations: !Ref []\n", Namespace, "error: line 4: spec.destinations" + refused},
	} {
		if got := readAll(t, c.src, c.field); got != c.want {
			t.Errorf("%q %s: got %q, want %q", c.src, c.field, got, c.want)
		}
	}
	for _, c := range []struct{ src, field string }{
		{app + "  sources: !If [{repoURL: a}]\n", Source},
		{set + "  generators: [{list: {elements: !If [{r: a}]}}]\n", Source},
	} {
		hs, err := Read(docs(t, c.src)[0], c.field)
		if err != nil || len(hs) != 1 || !hs[0].NotLiteralIn(true) {
			t.Errorf("%q %s: got %s, %v; want one value, not literal", c.src, c.field, hits(hs), err)
		}
	}
}
