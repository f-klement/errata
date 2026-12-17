package kubernetes

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

const chartYAML = "apiVersion: v2\nname: web\nversion: 0.1.0\n"

// tree is files from a map of path to text.
func tree(m map[string]string) []wire.File {
	var out []wire.File
	for p, d := range m {
		out = append(out, wire.File{Path: p, Data: []byte(d)})
	}
	return out
}

// render is Render of spec over m with the default bound, failing the test
// on an error.
func render(t *testing.T, spec Spec, m map[string]string) map[string]string {
	t.Helper()
	got, err := Render(spec, tree(m), 32<<20, wire.Protocol4)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range got {
		out[f.Path] = string(f.Data)
	}
	return out
}

// refused is the error of Render of spec over m, failing the test when it
// does not contain want.
func refused(t *testing.T, spec Spec, m map[string]string, want string) {
	t.Helper()
	_, err := Render(spec, tree(m), 32<<20, wire.Protocol4)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Render = %v, want an error containing %q", err, want)
	}
}

// A chart renders with its values, a values file over them, the release's
// name and namespace, and each object comes from its template.
func TestHelmRendersAChart(t *testing.T) {
	got := render(t, Spec{Dir: "deploy/web", Settings: []Setting{{"release", "api"}, {"namespace", "prod"}, {"values", "deploy/prod.yaml"}, {"values", "deploy/last.yaml"}}}, map[string]string{
		"deploy/web/Chart.yaml":            chartYAML,
		"deploy/web/values.yaml":           "image: {repo: web, tag: \"1.0\"}\nreplicas: 1\n",
		"deploy/web/templates/deploy.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: {{ .Release.Name }}, namespace: {{ .Release.Namespace }}}\nspec:\n  replicas: {{ .Values.replicas }}\n  image: {{ .Values.image.repo }}:{{ .Values.image.tag }}\n",
		"deploy/web/templates/cm.yaml":     "{{- if .Values.config }}\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: cm}\n{{- end }}\n---\napiVersion: v1\nkind: Service\nmetadata: {name: svc}\n",
		"deploy/web/templates/NOTES.txt":   "installed {{ .Release.Name }}\n",
		"deploy/prod.yaml":                 "image: {tag: \"2.0\"}\nreplicas: 3\n",
		"deploy/last.yaml":                 "replicas: 5\n",
	})
	deploy := got["deploy/web/templates/deploy.yaml"]
	for _, want := range []string{"name: api", "namespace: prod", "replicas: 5", "image: web:2.0"} {
		if !strings.Contains(deploy, want) {
			t.Errorf("deploy.yaml renders\n%s\nwithout %q", deploy, want)
		}
	}
	if cm := got["deploy/web/templates/cm.yaml"]; strings.Count(cm, "---\n") != 1 || !strings.Contains(cm, "kind: Service") {
		t.Errorf("cm.yaml renders %q, want the Service alone", cm)
	}
	if len(got) != 2 {
		t.Errorf("Render returns %d files, want 2, without NOTES.txt: %v", len(got), got)
	}
}

// A chart a predict applies next is rendered for the namespace the
// predict applies in: its own namespace setting, or the predict's when it
// names none. Two that disagree, and neither, are refused, so a template
// that writes .Release.Namespace never names a namespace the predict does
// not apply in. A chart read as rendered takes default, as helm template
// does, and a kustomization renders as it is. Planted breaks: the
// predict's namespace not taken (D1, the chart rendered for default); two
// that disagree let through; neither rendered for default.
func TestAChartAPredictFollowsIsRenderedWhereItIsApplied(t *testing.T) {
	chart := map[string]string{
		"c/Chart.yaml":            chartYAML,
		"c/templates/deploy.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: {{ .Release.Namespace }}}\n",
	}
	in := func(ns string) []Setting { return []Setting{{"field_manager", "flux"}, {"namespace", ns}} }
	for _, tc := range []struct {
		name     string
		settings []Setting
		predict  *Next
		want     string
	}{
		{"the predict's", nil, &Next{Settings: in("prod")}, "namespace: prod"},
		{"its own", []Setting{{"namespace", "prod"}}, &Next{Settings: in("prod")}, "namespace: prod"},
		{"its own, the predict naming none", []Setting{{"namespace", "prod"}}, &Next{}, "namespace: prod"},
		{"no predict", nil, nil, "namespace: default"},
	} {
		if got := render(t, Spec{Dir: "c", Settings: tc.settings, Predict: tc.predict}, chart)["c/templates/deploy.yaml"]; !strings.Contains(got, tc.want) {
			t.Errorf("%s: deploy.yaml renders %q, want %q", tc.name, got, tc.want)
		}
	}
	refused(t, Spec{Dir: "c", Settings: []Setting{{"namespace", "prod"}}, Predict: &Next{Settings: in("staging")}}, chart,
		"settings render for the namespace prod and predict applies in staging; a chart is applied in the namespace it is rendered for, so name it once")
	refused(t, Spec{Dir: "c", Predict: &Next{Settings: []Setting{{"field_manager", "flux"}}}}, chart,
		"the chart's objects are applied in its release's namespace, and neither settings nor predict names one")
	k := render(t, Spec{Dir: "k", Predict: &Next{Settings: in("prod")}}, map[string]string{
		"k/kustomization.yaml": "resources: [cm.yaml]\n",
		"k/cm.yaml":            "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cm}\n",
	})["k/cm.yaml"]
	if strings.Contains(k, "namespace") {
		t.Errorf("the kustomization renders %q, with a namespace it does not write", k)
	}
}

// Guard: a chart that calls lookup does not render. Without the override,
// lookup returns an empty map and the chart renders as if the cluster
// held nothing. Planted break: offline without lookup.
func TestLookupFailsTheRender(t *testing.T) {
	refused(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":       chartYAML,
		"c/templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\ndata: {k: {{ (lookup \"v1\" \"Secret\" \"ns\" \"s\").data | quote }}}\n",
	}, "lookup reads objects from a cluster, and a render reads no cluster")
}

// Guard: a dependency Chart.yaml names and charts/ does not hold is
// refused, also in a vendored subchart; Helm itself would render without
// it. The refusal says to commit the archive helm dependency build
// writes, since the rendered kind refuses a file git does not track. A
// vendored one renders, each object from the subchart's template.
// Planted breaks: checkVendored returning nil; the advice to vendor the
// archive without committing it.
func TestDependencyNotVendoredIsRefused(t *testing.T) {
	deps := chartYAML + "dependencies:\n- {name: redis, version: 1.0.0, repository: https://charts.example.com}\n"
	refused(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":       deps,
		"c/templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n",
	}, "c/Chart.yaml names the dependency redis from https://charts.example.com, which c/charts does not hold; errata fetches nothing and reads only files git tracks, so commit the archive helm dependency build writes to c/charts, with git add -f where .gitignore leaves it out, and list it in files")
	refused(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":              deps,
		"c/charts/redis/Chart.yaml": "apiVersion: v2\nname: redis\nversion: 1.0.0\ndependencies:\n- {name: common, version: 2.0.0, repository: oci://r.example.com}\n",
	}, "c/charts/redis/Chart.yaml names the dependency common")
	got := render(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":                      deps,
		"c/charts/redis/Chart.yaml":         "apiVersion: v2\nname: redis\nversion: 1.0.0\n",
		"c/charts/redis/templates/sts.yaml": "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: redis}\n",
	})
	if !strings.Contains(got["c/charts/redis/templates/sts.yaml"], "kind: StatefulSet") {
		t.Errorf("the vendored subchart's object is not under its template: %v", got)
	}
}

// Guard: every location a kustomization names, in it or a kustomization
// it reaches, must be a file or directory errata sent, so a URL, a git
// address, a file not sent and a path out of the root are refused before
// Kustomize could fetch them. Planted breaks: checkKustomizations returning
// nil; locations leaving out resources; sources leaving out file sources.
func TestKustomizationNamesOnlyWhatWasSent(t *testing.T) {
	base := map[string]string{"base/kustomization.yaml": "resources: [cm.yaml]\n", "base/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n"}
	cases := map[string]string{
		"a URL":                "resources: [https://example.com/cm.yaml]\n",
		"a git address":        "resources: [\"github.com/example/repo//deploy?ref=v1\"]\n",
		"a file not sent":      "resources: [missing.yaml]\n",
		"a path out of root":   "resources: [../../elsewhere]\n",
		"a remote patch":       "resources: [../base]\npatches: [{path: \"https://example.com/p.yaml\"}]\n",
		"a remote file source": "resources: [../base]\nconfigMapGenerator: [{name: g, files: [\"k=https://example.com/f\"]}]\n",
		"a remote env file":    "resources: [../base]\nconfigMapGenerator: [{name: g, envs: [\"https://example.com/e.env\"]}]\n",
		"a remote component":   "resources: [../base]\ncomponents: [\"https://example.com/c\"]\n",
		"an old remote patch":  "resources: [../base]\npatchesJson6902: [{path: \"https://example.com/p.yaml\", target: {kind: ConfigMap, name: a}}]\n",
	}
	for name, k := range cases {
		t.Run(name, func(t *testing.T) {
			m := map[string]string{"overlay/kustomization.yaml": k}
			for p, d := range base {
				m[p] = d
			}
			refused(t, Spec{Dir: "overlay"}, m, "errata fetches nothing")
		})
	}
	t.Run("in a base", func(t *testing.T) {
		refused(t, Spec{Dir: "overlay"}, map[string]string{
			"overlay/kustomization.yaml": "resources: [../base]\n",
			"base/kustomization.yaml":    "resources: [https://example.com/cm.yaml]\n",
		}, "base/kustomization.yaml names \"https://example.com/cm.yaml\"")
	})
	t.Run("a Helm chart", func(t *testing.T) {
		refused(t, Spec{Dir: "k"}, map[string]string{"k/kustomization.yaml": "helmCharts: [{name: redis, repo: https://charts.example.com}]\n"}, "inflates a Helm chart")
		refused(t, Spec{Dir: "k"}, map[string]string{"k/kustomization.yaml": "helmChartInflationGenerator: [{chartName: redis, chartRepoUrl: https://charts.example.com}]\n"}, "inflates a Helm chart")
		refused(t, Spec{Dir: "k"}, map[string]string{"k/kustomization.yaml": "helmGlobals: {chartHome: charts}\n"}, "inflates a Helm chart")
	})
}

// Each document of a reply file follows a --- line and ends in one line
// end, added when the render left it out, and an empty one stays empty.
func TestWriteDocs(t *testing.T) {
	var b strings.Builder
	if err := writeDocs(&b, [][]byte{[]byte("a: 1"), []byte("b: 2\n"), {}}); err != nil {
		t.Fatal(err)
	}
	if want := "---\na: 1\n---\nb: 2\n---\n"; b.String() != want {
		t.Errorf("writeDocs = %q, want %q", b.String(), want)
	}
}

// An overlay renders over its base, each object from the file Kustomize
// read it from and a generated one from the kustomization that configured
// it, without the origin annotation the render asked for; a kustomization
// that asks for it itself keeps it.
func TestKustomizeRendersAnOverlay(t *testing.T) {
	m := map[string]string{
		"base/kustomization.yaml":    "resources: [cm.yaml]\n",
		"base/cm.yaml":               "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n",
		"overlay/kustomization.yaml": "resources: [../base]\nnamePrefix: p-\nconfigMapGenerator: [{name: g, literals: [k=v]}]\n",
	}
	got := render(t, Spec{Dir: "overlay"}, m)
	if a := got["base/cm.yaml"]; !strings.Contains(a, "name: p-a") || strings.Contains(a, originKey) {
		t.Errorf("base/cm.yaml renders %q, want p-a without the origin annotation", a)
	}
	if g := got["overlay/kustomization.yaml"]; !strings.Contains(g, "name: p-g-") {
		t.Errorf("the generated ConfigMap is not under the overlay's kustomization: %v", got)
	}
	m["overlay/kustomization.yaml"] += "buildMetadata: [originAnnotations]\n"
	if a := render(t, Spec{Dir: "overlay"}, m)["base/cm.yaml"]; !strings.Contains(a, originKey) {
		t.Errorf("base/cm.yaml renders %q, without the origin annotation its kustomization asks for", a)
	}
}

func TestSettings(t *testing.T) {
	chart := map[string]string{"c/Chart.yaml": chartYAML}
	refused(t, Spec{Dir: "c", Settings: []Setting{{"set", "a=b"}}}, chart, `setting "set" is none of release, namespace and values`)
	refused(t, Spec{Dir: "c", Settings: []Setting{{"release", "a"}, {"release", "b"}}}, chart, `setting "release" is given twice`)
	refused(t, Spec{Dir: "c", Settings: []Setting{{"values", "v.yaml"}}}, chart, "the values file v.yaml is not among the files errata sent")
	refused(t, Spec{Dir: "k", Settings: []Setting{{"release", "a"}}}, map[string]string{"k/kustomization.yaml": "resources: []\n"}, "a kustomization takes no setting")
	refused(t, Spec{Dir: "x"}, map[string]string{"x/a.yaml": "a: 1\n"}, "x holds neither Chart.yaml nor a kustomization file")
}

func TestParseSpec(t *testing.T) {
	s, err := ParseSpec(json.RawMessage(`{"dir": "deploy/web", "settings": [{"key": "release", "value": "api"}]}`))
	if err != nil || s.Dir != "deploy/web" || len(s.Settings) != 1 {
		t.Fatalf("ParseSpec = %+v, %v", s, err)
	}
	if s, err := ParseSpec(json.RawMessage(`{"dir": "c", "settings": [], "predict": {"settings": [{"key": "namespace", "value": "prod"}]}}`)); err != nil || s.Predict == nil || len(s.Predict.Settings) != 1 {
		t.Fatalf("ParseSpec with predict = %+v, %v", s, err)
	}
	for _, raw := range []string{`{"dir": "a", "settings": [], "predict": {"settings": [], "x": 1}}`, `{"dir": "/abs", "settings": []}`, `{"dir": "../up", "settings": []}`, `{"dir": "a/../b", "settings": []}`, `{"dir": "", "settings": []}`, `{"dir": "..", "settings": []}`, `{"dir": "a", "settings": [], "x": 1}`} {
		if _, err := ParseSpec(json.RawMessage(raw)); err == nil {
			t.Errorf("ParseSpec(%s) succeeds", raw)
		}
	}
}

// The rendered files hold at most max_bytes in paths and bytes together.
// Planted break: the comparison against maxBytes removed.
func TestRenderHoldsItsReplyToMaxBytes(t *testing.T) {
	m := map[string]string{"c/Chart.yaml": chartYAML, "c/templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n"}
	full, err := Render(Spec{Dir: "c"}, tree(m), 1<<20, wire.Protocol4)
	if err != nil || len(full) != 1 {
		t.Fatalf("Render = %v, %v", full, err)
	}
	size := int64(len(full[0].Path) + len(full[0].Data))
	if _, err := Render(Spec{Dir: "c"}, tree(m), size, wire.Protocol4); err != nil {
		t.Errorf("a reply of exactly max_bytes is refused: %v", err)
	}
	if _, err := Render(Spec{Dir: "c"}, tree(m), size-1, wire.Protocol4); err == nil || !strings.Contains(err.Error(), "more than max_bytes") {
		t.Errorf("a reply past max_bytes: %v", err)
	}
}

// Offline leaves no PATH and points every proxy variable at the closed
// port. Planted break: PATH left out of Offline's map.
func TestOfflineTakesThePathAndTheProxy(t *testing.T) {
	for _, k := range []string{"PATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		t.Setenv(k, "x")
	}
	Offline()
	if p := os.Getenv("PATH"); p != "" {
		t.Errorf("PATH is %q after Offline", p)
	}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		if v := os.Getenv(k); v != closedProxy {
			t.Errorf("%s is %q after Offline", k, v)
		}
	}
	if v := os.Getenv("NO_PROXY") + os.Getenv("no_proxy"); v != "" {
		t.Errorf("NO_PROXY is %q after Offline", v)
	}
}

// A chart at dir ".", a chart repository's top, renders as helm template .
// renders it there: its values, its .helmignore, a subchart vendored as a
// directory, each object at its template, and one vendored as an archive,
// at the chart's Chart.yaml. A dependency the chart names and charts/ does
// not hold is refused with the paths written without a "./". Planted
// breaks: each join that wrote dir + "/" put back, and within without its
// case of ".".
func TestAChartAtTheRootRenders(t *testing.T) {
	deps := chartYAML + "dependencies:\n- {name: redis, version: 1.0.0, repository: https://charts.example.com}\n- {name: pg, version: 1.0.0, repository: https://charts.example.com}\n"
	m := map[string]string{
		"Chart.yaml":                      deps,
		"values.yaml":                     "replicas: 7\n",
		".helmignore":                     "templates/skip.yaml\n",
		"templates/a.yaml":                "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: a}\nspec: {replicas: {{ .Values.replicas }}}\n",
		"templates/skip.yaml":             "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: skip}\n",
		"charts/redis/Chart.yaml":         "apiVersion: v2\nname: redis\nversion: 1.0.0\n",
		"charts/redis/templates/sts.yaml": "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: redis}\n",
		"charts/pg-1.0.0.tgz": tgz(t, map[string]string{
			"pg/Chart.yaml":         "apiVersion: v2\nname: pg\nversion: 1.0.0\n",
			"pg/templates/svc.yaml": "apiVersion: v1\nkind: Service\nmetadata: {name: pg}\n",
		}),
	}
	got := render(t, Spec{Dir: "."}, m)
	want := map[string]string{
		"templates/a.yaml":                "replicas: 7",
		"charts/redis/templates/sts.yaml": "kind: StatefulSet",
		"Chart.yaml":                      "kind: Service",
	}
	for p, w := range want {
		if !strings.Contains(got[p], w) {
			t.Errorf("%s renders %q, want %q, as helm template . does", p, got[p], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("Render returns %d files, want %d, without templates/skip.yaml: %v", len(got), len(want), got)
	}
	delete(m, "charts/pg-1.0.0.tgz")
	_, err := Render(Spec{Dir: "."}, tree(m), 32<<20, wire.Protocol4)
	if err == nil || !strings.HasPrefix(err.Error(), "Chart.yaml names the dependency pg from https://charts.example.com, which charts does not hold") {
		t.Errorf("Render = %v, want a refusal that starts with Chart.yaml and names charts", err)
	}
}

// A kustomization at dir ".", a repository's top, renders as kubectl
// kustomize . renders it, through a base below it, each object at the
// file it came from. Planted break: kustomizationIn joining with "/".
// within's case of "." is TestAChartAtTheRootRenders's to witness: a
// kustomization below the top reaches the top only through a location of
// "..", which Kustomize refuses as a cycle, since the top holds it.
func TestAKustomizationAtTheRootRenders(t *testing.T) {
	got := render(t, Spec{Dir: "."}, map[string]string{
		"kustomization.yaml":      "resources: [cm.yaml, base]\nnamePrefix: p-\n",
		"cm.yaml":                 "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n",
		"base/kustomization.yaml": "resources: [b.yaml]\n",
		"base/b.yaml":             "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: b}\n",
	})
	if !strings.Contains(got["cm.yaml"], "name: p-a") || !strings.Contains(got["base/b.yaml"], "name: p-b") || len(got) != 2 {
		t.Errorf("Render = %v, want p-a at cm.yaml and p-b at base/b.yaml, as kubectl kustomize . renders", got)
	}
}

// Guard: a render resolves no name. getHostByName returns "" while the
// engine's EnableDNS is false, the field's zero value, which renderHelm
// relies on; with it true, "localhost" would render as an address.
// Planted break: the engine built with EnableDNS true.
func TestARenderResolvesNoName(t *testing.T) {
	got := render(t, Spec{Dir: "c"}, map[string]string{
		"c/Chart.yaml":       chartYAML,
		"c/templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\ndata: {ip: \"[{{ getHostByName \"localhost\" }}]\"}\n",
	})
	if a := got["c/templates/a.yaml"]; !strings.Contains(a, "ip: '[]'") {
		t.Errorf("a.yaml renders %q, want ip: '[]', no address", a)
	}
}
