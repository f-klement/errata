package gitops

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	ejson "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parsers are the yaml and json readers' parsers, as the facade hands them.
var parsers = core.Parsers{
	YAML: func(data []byte, expanded int) ([]*core.Node, int, error) {
		return yaml.ParseNoted(data, expanded, nil)
	},
	JSON: ejson.Parse,
}

// build is Build with those parsers.
func build(s Spec) (check.Extractor, error) { return Build(s, parsers) }

// values lists the values as "text@line", with a ! after a not literal
// value and the file in brackets after one not in m.yaml.
func values(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		if v.At.File != "m.yaml" {
			mark += "(" + v.At.File + ")"
		}
		out = append(out, fmt.Sprintf("%s%s@%d", v.Text, mark, v.At.Line))
	}
	return strings.Join(out, " ")
}

// run reads s, with file m.yaml when it names none, in a repository of
// files, and fails t on an error.
func run(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	if s.File == "" && s.Files == nil {
		s.File = "m.yaml"
	}
	return values(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
}

// manifests are two Applications of one name in two namespaces, one with
// none written, an ApplicationSet, kustomize's own Kustomization, and a
// List holding a Flux Kustomization.
const manifests = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web, namespace: argocd}
spec:
  source: {repoURL: https://git.example.com/a.git, targetRevision: v1.0.0, path: web}
  syncPolicy: {syncOptions: [CreateNamespace=true]}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  source: {repoURL: https://git.example.com/a.git, targetRevision: '{{ .Values.rev }}'}
---
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata: {name: web}
spec:
  template: {spec: {source: {targetRevision: v2.0.0}}}
---
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
metadata: {name: apps}
spec: {path: not-flux}
---
apiVersion: v1
kind: List
items:
- apiVersion: kustomize.toolkit.fluxcd.io/v1
  kind: Kustomization
  metadata: {name: apps, namespace: flux-system}
  spec: {path: './apps/${cluster}', interval: 10m}
`

// Objects are selected by kind, in its API group, by namespace and by
// name, across documents and the items of a List; a namespace left out
// matches every one, and default one that writes none. A value a
// template's tag or Flux's substitution computes is not literal. Planted
// breaks: the name not compared, the default namespace dropped, the List
// not walked, Computed not asked.
func TestObjectsAreSelected(t *testing.T) {
	files := map[string]string{"m.yaml": manifests}
	for _, c := range []struct {
		obj         Object
		field, want string
	}{
		{Object{Kind: "Application"}, "revision", "v1.0.0@5 {{ .Values.rev }}!@12"},
		{Object{Kind: "Application", Name: "web", Namespace: "argocd"}, "revision", "v1.0.0@5"},
		{Object{Kind: "Application", Namespace: "default"}, "revision", "{{ .Values.rev }}!@12"},
		{Object{Kind: "Application", Name: "api"}, "path", ""},
		{Object{Kind: "Application"}, "sync_options", "CreateNamespace=true@6"},
		{Object{Kind: "ApplicationSet", Name: "web"}, "revision", "v2.0.0@18"},
		{Object{Kind: "Kustomization"}, "path", "./apps/${cluster}!@31"},
		{Object{Kind: "Kustomization", Namespace: "flux-system", Name: "apps"}, "interval", "10m@31"},
	} {
		s := Spec{Where: core.Where{Files: []string{"m.yaml"}}, Object: c.obj, Field: c.field}
		if got := run(t, files, s); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.obj, c.field, got, c.want)
		}
	}
}

// Each value's origin names the kind, the object and the place the value
// stands in it. Planted break: the place left out.
func TestOriginNamesTheObjectAndPlace(t *testing.T) {
	got := extracttest.MustRun(t, build, Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Application", Namespace: "argocd"}, Field: "source"}, extracttest.Tracked(t, map[string]string{"m.yaml": manifests}))
	if len(got) != 1 || got[0].Origin != `Application "web" spec.source.repoURL` {
		t.Errorf("got %+v", got)
	}
}

// files: reads every manifest a glob names, YAML and JSON alike, and a
// file with no object the selector matches adds none; with file:, such a
// file is refused. Planted breaks: a .json file parsed as YAML, which
// refuses JSON's escape \/, a file of a set with no match refused.
func TestAcrossFilesAndJSON(t *testing.T) {
	files := map[string]string{
		"apps/a.yaml": "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {destination: {namespace: a}}\n",
		"apps/b.json": "{\n\t\"apiVersion\": \"argoproj.io/v1alpha1\", \"kind\": \"Application\",\n\t\"metadata\": {\"annotations\": {\"u\": \"a\\/b\"}},\n\t\"spec\": {\"destination\": {\"namespace\": \"b\"}}\n}\n",
		"apps/c.yaml": "kind: ConfigMap\n",
	}
	got := run(t, files, Spec{Where: core.Where{Files: []string{"apps/*"}}, Object: Object{Kind: "Application"}, Field: "namespace"})
	if want := "a(apps/a.yaml)@3 b(apps/b.json)@4"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	_, err := extracttest.Run(t, build, Spec{Where: core.Where{File: "apps/c.yaml"}, Object: Object{Kind: "Application", Name: "x"}, Field: "path"}, extracttest.Tracked(t, files))
	extracttest.WantError(t, err, `apps/c.yaml: no object is of kind "Application", name "x"`)
}

// A spec with no kind, a kind errata does not read, no field, a field the
// kind does not write, or a name over the limit does not load, and the
// message names what it reads. Planted breaks: each case's check left
// out.
func TestBuildRefuses(t *testing.T) {
	long := strings.Repeat("a", maxName+1)
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Field: "source"}, "gitops: object.kind is required"},
		{Spec{Object: Object{Kind: "Deployment"}, Field: "source"}, `gitops: object.kind "Deployment" is no kind errata reads; it reads AppProject, Application, ApplicationSet, GitRepository`},
		{Spec{Object: Object{Kind: "HelmRelease"}}, "gitops: field is required; a HelmRelease writes chart, interval, namespace, source, version"},
		{Spec{Object: Object{Kind: "AppProject"}, Field: "interval"}, `gitops: an AppProject writes no field "interval"; it writes destination, namespace, source`},
		{Spec{Object: Object{Kind: "Application", Name: long}, Field: "source"}, "gitops: object.name"},
		{Spec{Object: Object{Kind: "Application", Namespace: long}, Field: "source"}, "gitops: object.namespace"},
	} {
		c.s.File = "m.yaml"
		_, err := build(c.s)
		extracttest.WantError(t, err, c.want)
	}
	s := Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Application", Name: strings.Repeat("a", maxName)}, Field: "source"}
	if _, err := build(s); err != nil {
		t.Errorf("a name at the limit: %v", err)
	}
}

// A file that does not parse, a place of the wrong shape, and a value past
// the limits, are errors, so the rule is unknown. Planted breaks: the
// parse error dropped, the shape error dropped, the count of values not
// checked, the bytes of values not checked.
func TestExtractRefuses(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\n"
	for _, c := range []struct {
		file, src, field string
		max              int64
		want             string
	}{
		{"m.yaml", "a: [", "source", 0, "m.yaml: "},
		{"m.json", "{", "source", 0, "m.json: "},
		{"m.yaml", app + "spec: {source: {repoURL: [a]}}\n", "source", 0, "m.yaml: line 3: spec.source.repoURL is a sequence, not a scalar"},
		{"m.yaml", app + "x: &a " + strings.Repeat("y", 400) + "\nspec: {syncPolicy: {syncOptions: [*a, *a, *a]}}\n", "sync_options", 1000, "m.yaml: the values of sync_options hold more bytes than the extractor's max_bytes"},
		{"m.yaml", "x: [a,a,a,a,a,a,a,a]\n", "source", 21, "m.yaml: the file can hold up to"},
	} {
		s := Spec{Where: core.Where{File: c.file, MaxBytes: c.max}, Object: Object{Kind: "Application"}, Field: c.field}
		_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, map[string]string{c.file: c.src}))
		extracttest.WantError(t, err, c.want)
	}
}

// The extractor returns at most its value limit across the objects of a
// file, and refuses past it, naming core.MaxValues. Planted break: the
// bound one more.
func TestValueLimit(t *testing.T) {
	x, err := build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Application"}, Field: "sync_options"})
	if err != nil {
		t.Fatal(err)
	}
	e := x.(extractor)
	e.valueLimit = 2
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {syncPolicy: {syncOptions: [a]}}\n---\n"
	if vs, err := e.FromShared([]byte(strings.Repeat(app, 2)), &core.Spent{}); err != nil || len(vs) != 2 {
		t.Errorf("2 values under a limit of 2: %d, %v", len(vs), err)
	}
	_, err = e.FromShared([]byte(strings.Repeat(app, 3)), &core.Spent{})
	extracttest.WantError(t, err, fmt.Sprintf("m.yaml: the objects hold more than %d values of sync_options, the limit", core.MaxValues))
}

// Values of exactly max_bytes load, and one byte more is refused. Planted
// break: the bound one less.
func TestValueBytesBound(t *testing.T) {
	x, err := build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Application"}, Field: "sync_options"})
	if err != nil {
		t.Fatal(err)
	}
	e := x.(extractor)
	src := []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {syncPolicy: {syncOptions: [" + strings.Repeat("a", 200) + "]}}\n")
	e.Limit = 200
	if vs, err := e.FromShared(src, &core.Spent{}); err != nil || len(vs) != 1 {
		t.Errorf("200 bytes under a limit of 200: %d, %v", len(vs), err)
	}
	e.Limit = 199
	_, err = e.FromShared(src, &core.Spent{})
	extracttest.WantError(t, err, "m.yaml: the values of sync_options hold more bytes than the extractor's max_bytes")
}

// In a template file a value with the engine's tags, or inside one of its
// blocks, is not literal; outside them it stays literal. Planted break:
// the blocks not asked.
func TestTemplateFile(t *testing.T) {
	src := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec:\n  source:\n    # {% if prod %}\n    targetRevision: v2\n    # {% endif %}\n    path: web\n    repoURL: '{{ repo }}'\n"
	files := map[string]string{"app.yaml.j2": src}
	for field, want := range map[string]string{"revision": "v2!(app.yaml.j2)@6", "path": "web(app.yaml.j2)@8", "source": "{{ repo }}!(app.yaml.j2)@9"} {
		got := run(t, files, Spec{Where: core.Where{File: "app.yaml.j2"}, Object: Object{Kind: "Application"}, Field: field})
		if got != want {
			t.Errorf("%s: got %q, want %q", field, got, want)
		}
	}
	_, err := extracttest.Run(t, build, Spec{Where: core.Where{File: "bad.yaml.j2"}, Object: Object{Kind: "Application"}, Field: "path"},
		extracttest.Tracked(t, map[string]string{"bad.yaml.j2": "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec: {source: {path: a}}\n# {% if x %}\n"}))
	if err != nil {
		t.Errorf("an open block marks the file: %v", err)
	}
}

// Place keeps where the spec reads and drops max_bytes; Resolve writes
// max_bytes out; Describe says some values are not literal.
func TestPlaceResolveDescribe(t *testing.T) {
	s := Spec{Where: core.Where{File: "./m.yaml", MaxBytes: 5}, Object: Object{Kind: "Application"}, Field: "source"}
	if p := Place(s); p.File != "m.yaml" || p.MaxBytes != 0 || p.Field != "source" {
		t.Errorf("Place: %+v", p)
	}
	if r := Resolve(Spec{Where: core.Where{File: "m.yaml"}}); r.MaxBytes != core.MaxBytes(0) {
		t.Errorf("Resolve: %+v", r)
	}
	if d := Describe(s); d.Label != "gitops" || !d.NotLiteral {
		t.Errorf("Describe: %+v", d)
	}
}

// A chart's version or a Flux semver ref other than one exact version is
// not literal: Argo CD and Flux read it as Masterminds/semver reads a
// constraint, and errata's semver reads ~> 1.2 otherwise. So is a git
// source's revision Argo CD resolves against the tags, such as 1.x, and a
// Flux chart's version from a GitRepository, which Flux ignores. A
// version with a build names no one release. Planted breaks: Ranged not
// asked; a version with a build taken as one release.
func TestConstraintsAreNotLiteral(t *testing.T) {
	src := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n  sources:\n  - {chart: c, targetRevision: '~> 1.2'}\n  - {chart: d, targetRevision: 1.2.3}\n  - {path: p, targetRevision: 1.x}\n  - {path: p, targetRevision: main}\n"
	s := Spec{Where: core.Where{Files: []string{"a.yaml"}}, Object: Object{Kind: "Application"}, Field: "version"}
	if got := run(t, map[string]string{"a.yaml": src}, s); got != "~> 1.2!(a.yaml)@6 1.2.3(a.yaml)@7" {
		t.Errorf("got %q", got)
	}
	s.Field = "revision"
	if got := run(t, map[string]string{"a.yaml": src}, s); got != "~> 1.2!(a.yaml)@6 1.2.3(a.yaml)@7 1.x!(a.yaml)@8 main(a.yaml)@9" {
		t.Errorf("revision: got %q", got)
	}
	build := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: b}\nspec:\n  source: {chart: c, targetRevision: 1.2.3+b}\n"
	s.Field = "version"
	if got := run(t, map[string]string{"a.yaml": build}, s); got != "1.2.3+b!(a.yaml)@5" {
		t.Errorf("build: got %q", got)
	}
	release := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: r}\nspec: {chart: {spec: {chart: c, version: 1.0.0, sourceRef: {kind: GitRepository, name: g}}}}\n"
	s = Spec{Where: core.Where{Files: []string{"r.yaml"}}, Object: Object{Kind: "HelmRelease"}, Field: "version"}
	if got := run(t, map[string]string{"r.yaml": release}, s); got != "1.0.0!(r.yaml)@4" {
		t.Errorf("release from git: got %q", got)
	}
}

// A YAML file's string that kubectl, Argo CD and Flux load as a boolean or
// a number, such as a plain on, is not literal; the same text in a JSON
// file, which quotes every string, is literal. Planted breaks: the YAML
// 1.1 reading not asked, the JSON file asked too.
func TestYAML11RetypedIsNotLiteral(t *testing.T) {
	files := map[string]string{
		"apps/a.yaml": "apiVersion: argoproj.io/v1alpha1\nkind: Application\nspec:\n  source: {targetRevision: on}\n---\napiVersion: argoproj.io/v1alpha1\nkind: Application\nspec:\n  source: {targetRevision: main}\n",
		"apps/b.json": "{\"apiVersion\": \"argoproj.io/v1alpha1\", \"kind\": \"Application\",\n\"spec\": {\"source\": {\"targetRevision\": \"on\"}}}\n",
	}
	got := run(t, files, Spec{Where: core.Where{Files: []string{"apps/*"}}, Object: Object{Kind: "Application"}, Field: "revision"})
	if want := "on!(apps/a.yaml)@4 main(apps/a.yaml)@9 on(apps/b.json)@2"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// An object chosen by a field the file only computes, its kind or
// apiVersion or the name or namespace the selector names, may not be the
// object the program that fills the tag in reads, so it is read, as the
// kind the selector names, its values not literal; a tagged field the
// selector does not choose by changes nothing. A document the file only
// computes that may be an object, such as --- !Include apps.yaml, is
// refused. Planted breaks: Object.computed always false, a computed field
// compared as text, the object read as the kind it writes, the name read
// whether the selector names it or not, workload.Hidden not asked.
func TestChosenByAComputedField(t *testing.T) {
	doc := func(api, kind, name, ns string) string {
		return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata: {name: " + name + ", namespace: " + ns + "}\nspec: {source: {path: web}}\n"
	}
	app := Object{Kind: "Application", Name: "web", Namespace: "argocd"}
	for _, c := range []struct {
		name, data string
		obj        Object
		want       string
	}{
		{"plain", doc("argoproj.io/v1", "Application", "web", "argocd"), app, "web@4"},
		{"kind", doc("argoproj.io/v1", "!Ref Other", "web", "argocd"), app, "web!@4"},
		{"apiVersion", doc("!Ref v1", "Application", "web", "argocd"), app, "web!@4"},
		{"name", doc("argoproj.io/v1", "Application", "!Ref api", "argocd"), app, "web!@4"},
		{"namespace", doc("argoproj.io/v1", "Application", "web", "!Ref ns"), app, "web!@4"},
		{"name not chosen by", doc("argoproj.io/v1", "Application", "!Ref api", "argocd"), Object{Kind: "Application"}, "web@4"},
		{"another name", doc("argoproj.io/v1", "Application", "api", "!Ref ns"), app, ""},
	} {
		s := Spec{Where: core.Where{Files: []string{"m.yaml"}}, Object: c.obj, Field: "path"}
		if got := run(t, map[string]string{"m.yaml": c.data}, s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	hidden := doc("argoproj.io/v1", "Application", "web", "argocd") + "--- !Include apps.yaml\n"
	_, err := extracttest.Run(t, build, Spec{Where: core.Where{File: "m.yaml"}, Object: app, Field: "path"}, extracttest.Tracked(t, map[string]string{"m.yaml": hidden}))
	if err == nil || !strings.Contains(err.Error(), "m.yaml: the value \"apps.yaml\" at line 5 is a node the file only computes") {
		t.Errorf("a computed document: %v", err)
	}
}
