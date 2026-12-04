package dependency

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// gitOpsManifests is an Argo CD Application of two sources, one of them
// the chart podinfo, an ApplicationSet whose list fills its chart's
// version, a Flux HelmRepository, HelmChart and HelmRelease of podinfo,
// and a HelmRelease of another chart.
const gitOpsManifests = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  sources:
  - repoURL: https://git.example.com/a.git
    path: web
    targetRevision: main
  - repoURL: https://stefanprodan.github.io/podinfo
    chart: podinfo
    targetRevision: 6.5.0
---
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata: {name: fleet}
spec:
  generators:
  - list:
      elements:
      - {cluster: dev, version: 6.4.0}
      - {cluster: prod}
  template:
    spec:
      source: {repoURL: https://stefanprodan.github.io/podinfo, chart: podinfo, targetRevision: '{{version}}'}
---
apiVersion: source.toolkit.fluxcd.io/v1
kind: HelmChart
metadata: {name: podinfo}
spec: {chart: podinfo, version: 6.x}
---
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata: {name: podinfo}
spec:
  chart:
    spec:
      chart: podinfo
      version: ">=6.0.0 <7.0.0"
---
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata: {name: redis}
spec:
  chart:
    spec: {chart: redis, version: '${redis_version}'}
`

// Any other YAML file that holds an Argo CD or Flux object is read for
// the chart versions of its GitOps resources, each a range: an
// Application's or an ApplicationSet's source's targetRevision, filled
// from the list elements, and a Flux HelmChart's or HelmRelease's
// version. A placeholder an element does not fill, a variable Flux
// substitutes and a range other than one exact version, which Masterminds
// reads, are not literal. Planted breaks: the name not compared, the rows
// dropped, the ApplicationSet's placeholder not marked, Computed not
// asked, only: resolved keeping a range, Ranged not asked.
func TestGitOpsChartVersions(t *testing.T) {
	files := map[string]string{"apps/podinfo.yaml": gitOpsManifests, "apps/redis.yml": gitOpsManifests}
	want := `6.5.0@apps/podinfo.yaml:11 [gitops Application "web" spec.sources[1].targetRevision (range)]; ` +
		`6.4.0@apps/podinfo.yaml:20 [gitops ApplicationSet "fleet" spec.generators[0].list.elements[0].version (range)]; ` +
		`{{version}}!@apps/podinfo.yaml:24 [gitops ApplicationSet "fleet" spec.template.spec.source.targetRevision (range)]; ` +
		`6.x!@apps/podinfo.yaml:29 [gitops HelmChart "podinfo" spec.version (range)]; ` +
		`>=6.0.0 <7.0.0!@apps/podinfo.yaml:38 [gitops HelmRelease "podinfo" spec.chart.spec.version (range)]`
	if got := values(t, files, of("podinfo", "apps/podinfo.yaml")); got != want {
		t.Errorf("podinfo:\ngot  %s\nwant %s", got, want)
	}
	if got := values(t, files, of("redis", "apps/*.yml")); got != `${redis_version}!@apps/redis.yml:45 [gitops HelmRelease "redis" spec.chart.spec.version (range)]` {
		t.Errorf("redis: %s", got)
	}
	if got := values(t, files, Spec{Name: "podinfo", Files: []string{"apps/*.yaml"}, Only: Resolved}); got != "" {
		t.Errorf("only resolved: %s", got)
	}
}

// Flux builds a chart from a GitRepository or a Bucket at the version its
// Chart.yaml writes, so a HelmRelease's or a HelmChart's version there is
// not literal; from a HelmRepository it is the version asked for. Planted
// break: the source's kind not asked.
func TestGitOpsChartFromGitIsNotLiteral(t *testing.T) {
	body := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: r}\nspec: {chart: {spec: {chart: redis, version: 1.0.0, sourceRef: {kind: %s, name: s}}}}\n" +
		"---\napiVersion: source.toolkit.fluxcd.io/v1\nkind: HelmChart\nmetadata: {name: c}\nspec: {chart: redis, version: 2.0.0, sourceRef: {kind: %s, name: s}}\n"
	for kind, want := range map[string]string{
		"HelmRepository": `1.0.0@h.yaml:4 [gitops HelmRelease "r" spec.chart.spec.version (range)]; 2.0.0@h.yaml:9 [gitops HelmChart "c" spec.version (range)]`,
		"GitRepository":  `1.0.0!@h.yaml:4 [gitops HelmRelease "r" spec.chart.spec.version (range)]; 2.0.0!@h.yaml:9 [gitops HelmChart "c" spec.version (range)]`,
		"Bucket":         `1.0.0!@h.yaml:4 [gitops HelmRelease "r" spec.chart.spec.version (range)]; 2.0.0!@h.yaml:9 [gitops HelmChart "c" spec.version (range)]`,
	} {
		files := map[string]string{"h.yaml": fmt.Sprintf(body, kind, kind)}
		if got := values(t, files, of("redis", "h.yaml")); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", kind, got, want)
		}
	}
}

// A chart version that is no string, a source that is no mapping, a file
// over the node limit, and one that does not parse, make the rule unknown.
// Planted breaks: each refusal dropped.
func TestGitOpsRefusals(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\n"
	for _, c := range []struct{ body, want string }{
		{app + "spec: {source: {chart: x, targetRevision: 1.5}}\n", "a.yaml: line 4: spec.source.targetRevision is a number, not a string"},
		{app + "spec: {source: x}\n", "a.yaml: line 4: spec.source is not a mapping"},
		{"a: [", "a.yaml: "},
	} {
		if got := refusal(t, map[string]string{"a.yaml": c.body}, of("x", "a.yaml")); !hasPrefix(got, c.want) {
			t.Errorf("%q: got %s, want %s", c.body, got, c.want)
		}
	}
	dense := Spec{Name: "x", Files: []string{"a.yaml"}, MaxBytes: 21}
	if got := refusal(t, map[string]string{"a.yaml": "x: [a,a,a,a,a,a,a,a]\n"}, dense); !hasPrefix(got, "a.yaml: the file can hold up to") {
		t.Errorf("dense: %s", got)
	}
}

// A YAML file that holds no Argo CD or Flux object is no file the gitops
// rows read: named alone or matched by a glob, it is refused as a file
// errata does not read, not read as one that names no version. A file of
// a GitOps object that names another chart gives nothing. Planted breaks:
// the file claimed whatever it holds, a kind of no GitOps group taken for
// a claim.
func TestGitOpsClaimsOnlyItsFiles(t *testing.T) {
	files := map[string]string{
		"values.yaml": "redis: {version: 1.0.0}\n",
		"k.yaml":      "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n",
		"empty.yml":   "",
		"repo.yaml":   "apiVersion: source.toolkit.fluxcd.io/v1\nkind: GitRepository\nmetadata: {name: r}\n",
	}
	for _, s := range []Spec{of("redis", "values.yaml"), of("redis", "*.yaml"), of("redis", "k.yaml"), of("redis", "empty.yml")} {
		got := refusal(t, files, s)
		if !hasPrefix(got, "dependency: errata does not know how ") || !strings.Contains(got, "names a package's version: it holds no Argo CD or Flux object; it reads go.mod") {
			t.Errorf("%v: %s", s.Files, got)
		}
	}
	if got := values(t, files, of("redis", "repo.yaml")); got != "" {
		t.Errorf("a GitRepository: %s", got)
	}
}

// A file the gitops row declines goes to the next row its name matches,
// so a row for one name, such as a later one for later.yaml, reads its
// files wherever it stands below the gitops rows. Chart.yaml's own row
// stands above them, so the test's row takes a name no row reads. Planted break: the first row's refusal
// final.
func TestGitOpsLeavesAFileToTheNextRow(t *testing.T) {
	saved := readers
	t.Cleanup(func() { readers = saved })
	later := &reader{name: "later.yaml", pattern: "later.yaml", fold: exact, read: func(rd *reading, _ []byte) error {
		return rd.add(found{text: "1.0.0", line: 1})
	}}
	readers = append(slices.Clone(saved), later)
	files := map[string]string{"later.yaml": "apiVersion: v2\nname: x\n", "app.yaml": gitOpsManifests}
	if got := values(t, files, of("podinfo", "later.yaml", "app.yaml")); !strings.HasPrefix(got, "1.0.0@later.yaml:1 [later.yaml]; 6.5.0@app.yaml:11 [gitops ") {
		t.Errorf("got %s", got)
	}
}

// hasPrefix reports whether s starts with prefix.
func hasPrefix(s, prefix string) bool { return strings.HasPrefix(s, prefix) }

// A file only a glob matches that holds Kubernetes objects, none of them
// an Argo CD or Flux object, holds no dependency, so a glob over a Flux
// tree of plain manifests loads; a null document (~) beside them is
// passed over, as kubectl passes it over. A glob's file that is not
// Kubernetes objects (a document without apiVersion or kind, no document
// at all, a parse error) is refused, and so is a file an entry names outright,
// even when a glob matches it too. Planted breaks: the glob not asked,
// an entry naming it outright not asked, the objects not checked, kind
// not asked, a null document refused, a scalar document passed over, a
// file of no document accepted.
func TestGitOpsGlobReadsOtherKubernetesFiles(t *testing.T) {
	release := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: r}\nspec: {chart: {spec: {chart: redis, version: 1.0.0, sourceRef: {kind: HelmRepository, name: s}}}}\n"
	ns := "---\napiVersion: v1\nkind: Namespace\nmetadata: {name: apps}\n---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\n---\n"
	nullDoc := ns + "~\n---\n"
	want := `1.0.0@clusters/prod/release.yaml:4 [gitops HelmRelease "r" spec.chart.spec.version (range)]`
	files := map[string]string{"clusters/prod/release.yaml": release, "clusters/prod/ns.yaml": nullDoc}
	if got := values(t, files, of("redis", "clusters/**/*.yaml")); got != want {
		t.Errorf("a mixed tree: %s", got)
	}
	for _, c := range []struct {
		name, body string
		spec       Spec
	}{
		{"named", ns, of("redis", "clusters/prod/ns.yaml")},
		{"named and globbed", ns, of("redis", "clusters/**/*.yaml", "clusters/prod/ns.yaml")},
		{"no kind", "apiVersion: v1\nmetadata: {name: a}\n", of("redis", "clusters/**/*.yaml")},
		{"no apiVersion", "kind: Namespace\n", of("redis", "clusters/**/*.yaml")},
		{"one document of no object", ns + "replicas: 2\n", of("redis", "clusters/**/*.yaml")},
		{"a values file", "redis: {version: 2.0.0}\n", of("redis", "clusters/**/*.yaml")},
		{"no document", "# nothing\n", of("redis", "clusters/**/*.yaml")},
		{"a list", "- a\n", of("redis", "clusters/**/*.yaml")},
		{"a scalar document beside objects", ns + "x\n", of("redis", "clusters/**/*.yaml")},
		{"a null document alone", "~\n", of("redis", "clusters/**/*.yaml")},
	} {
		files := map[string]string{"clusters/prod/release.yaml": release, "clusters/prod/ns.yaml": c.body}
		got := refusal(t, files, c.spec)
		if !strings.Contains(got, `errata does not know how "clusters/prod/ns.yaml" names a package's version: it holds no Argo CD or Flux object`) {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	bad := map[string]string{"clusters/prod/ns.yaml": "kind: [", "clusters/prod/release.yaml": release}
	if got := refusal(t, bad, of("redis", "clusters/**/*.yaml")); !hasPrefix(got, "clusters/prod/ns.yaml: ") {
		t.Errorf("a parse error: %s", got)
	}
}

// A row that matches the name of a file of Kubernetes objects below the
// gitops rows, such as kustomization.yaml, reads it before a glob's match
// is taken for one holding no dependency. Planted break: the glob's
// match given nothing before the rows after gitops are asked.
func TestGitOpsLeavesKubernetesFilesToTheNextRow(t *testing.T) {
	saved := readers
	t.Cleanup(func() { readers = saved })
	later := &reader{name: "kustomization.yaml", pattern: "kustomization.yaml", fold: exact, read: func(rd *reading, _ []byte) error {
		return rd.add(found{text: "2.0.0", line: 1})
	}}
	readers = append(slices.Clone(saved), later)
	files := map[string]string{"apps/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"}
	if got := values(t, files, of("x", "apps/*.yaml")); got != "2.0.0@apps/kustomization.yaml:1 [kustomization.yaml]" {
		t.Errorf("got %s", got)
	}
}

// A chart version under a tag errata does not know is not literal, through
// the parser's node mark alone (finding I of the gitops review); so is
// every version of a chart whose name the file only computes, which is
// read whatever its text, since the program that loads the file may make
// it the package. A document the file only computes that may be an
// object, such as --- !Include apps.yaml, is refused. Planted breaks: the
// node mark dropped from NotLiteralIn, the computed name passed over or
// its versions left literal, workload.Hidden not asked.
func TestGitOpsComputedNodes(t *testing.T) {
	app := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: a}\nspec:\n  source: {repoURL: https://charts.example.com, chart: %s, targetRevision: %s}\n"
	for _, c := range []struct{ chart, rev, want string }{
		{"podinfo", "!Ref 6.5.0", `6.5.0!@a.yaml:5 [gitops Application "a" spec.source.targetRevision (range)]`},
		{"!Ref other", "6.5.0", `6.5.0!@a.yaml:5 [gitops Application "a" spec.source.targetRevision (range)]`},
		{"other", "6.5.0", ""},
	} {
		files := map[string]string{"a.yaml": fmt.Sprintf(app, c.chart, c.rev)}
		if got := values(t, files, of("podinfo", "a.yaml")); got != c.want {
			t.Errorf("chart %s, targetRevision %s: got %s, want %s", c.chart, c.rev, got, c.want)
		}
	}
	files := map[string]string{"a.yaml": fmt.Sprintf(app, "podinfo", "6.5.0") + "--- !Include apps.yaml\n"}
	if got := refusal(t, files, of("podinfo", "a.yaml")); !strings.Contains(got, "is a node the file only computes, which the program that loads the file may read as an object") {
		t.Errorf("a computed document: %s", got)
	}
}
