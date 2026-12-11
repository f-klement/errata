package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// extractor is an extractor plugin of this repository that reads rendered
// objects, built once, when a test first needs it, as its release builds
// it: its name, the package of its main, the package whose Version the
// release sets, and the build's path and sum.
type extractor struct {
	name, main, versioned string
	once                  sync.Once
	path, sum             string
	err                   error
}

var (
	istio      = &extractor{name: "istio", main: "../errata-ext-istio", versioned: "github.com/f-klement/errata/internal/ext/istio"}
	prometheus = &extractor{name: "prometheus", main: "../errata-ext-prometheus", versioned: "github.com/f-klement/errata/internal/ext/prometheus"}
)

// built is x's build, made on the first call.
func (x *extractor) built(t *testing.T) (path, sum string) {
	t.Helper()
	x.once.Do(func() {
		x.path = filepath.Join(work, "errata-ext-"+x.name)
		build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", "-X "+x.versioned+".Version="+version, "-o", x.path, x.main)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			x.err = fmt.Errorf("building errata-ext-%s: %w\n%s", x.name, err, out)
			return
		}
		x.sum, x.err = sha256Of(x.path)
	})
	if x.err != nil {
		t.Fatal(x.err)
	}
	return x.path, x.sum
}

// repoWith is repo, with x vendored beside the kubernetes plugin and
// pinned in errata.lock too.
func repoWith(t *testing.T, files map[string]string, x *extractor) string {
	t.Helper()
	path, s := x.built(t)
	root := repo(t, files)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), x.name, version, plugin.Platform(), s), string(data), 0o755)
	lock, err := os.ReadFile(filepath.Join(root, plugin.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, plugin.LockFile), string(lock)+x.name+" "+version+" "+plugin.Platform()+" sha256:"+s+"\n", 0o644)
	if err := git(t.Context(), root, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	return root
}

// meshConfig holds the istio plugin's ready-made subsets rule, read from
// the mesh chart as production renders it.
const meshConfig = `checks:
  - id: subsets-exist
    reason: a route to a subset no DestinationRule defines fails at run time and not at apply
    scope: repo
    extract:
      named: {istio: {files: ["mesh/**", prod.yaml], render: {provider: kubernetes, dir: mesh, settings: {release: shop, namespace: shop, values: prod.yaml}}, names: route_subsets}}
      defined: {istio: {files: ["mesh/**", prod.yaml], render: {provider: kubernetes, dir: mesh, settings: {release: shop, namespace: shop, values: prod.yaml}}, names: resolved_subsets}}
    allow_empty: [named, defined]
    assert: named.all(s, s in defined)
`

// mesh is a chart whose VirtualService routes to the subset its values
// name, and whose DestinationRule defines v1 and v2, with production's
// values beside it.
func mesh() map[string]string {
	return map[string]string{
		"mesh/Chart.yaml":  "apiVersion: v2\nname: mesh\nversion: 0.1.0\n",
		"mesh/values.yaml": "subset: v1\n",
		"mesh/templates/vs.yaml": `apiVersion: networking.istio.io/v1
kind: VirtualService
metadata: {name: reviews, namespace: {{ .Release.Namespace }}}
spec:
  hosts: [reviews]
  http:
  - route:
    - destination: {host: reviews, subset: {{ .Values.subset }}}
`,
		"mesh/templates/dr.yaml": `apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata: {name: reviews, namespace: {{ .Release.Namespace }}}
spec:
  host: reviews
  subsets:
  - {name: v1, labels: {version: v1}}
  - {name: v2, labels: {version: v2}}
`,
		"prod.yaml":   "subset: v2\n",
		"errata.yaml": meshConfig,
	}
}

// The istio plugin reads the VirtualService and the DestinationRule a Helm
// chart renders, so subsets-exist agrees with the render: it holds when
// production's values name a subset the rule defines, and fails, naming
// the template, when they name one it does not. As committed, the route's
// subset is {{ .Values.subset }}, which no read of the files decides.
// Planted breaks: the istio plugin describing protocol 1 alone, which
// refused render; sources sending the chart's own files.
func TestIstioReadsAChartsRender(t *testing.T) {
	if code, out := check(t, repoWith(t, mesh(), istio)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f := mesh()
	f["prod.yaml"] = "subset: v3\n"
	code, out := check(t, repoWith(t, f, istio))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE subsets-exist") || !strings.Contains(out, "subset v3\" at mesh/templates/vs.yaml when") {
		t.Fatalf("exit %d, want subsets-exist false at the template:\n%s", code, out)
	}
}

// A chart whose render fails makes the rule unknown with the plugin's
// message, never true or false. Planted break: sources returning no
// files for a render that failed, which let allow_empty hold the rule.
func TestAChartThatDoesNotRenderMakesTheRuleUnknown(t *testing.T) {
	f := mesh()
	f["mesh/templates/vs.yaml"] = "kind: VirtualService\nmetadata: {name: {{ .Values.subset }\n"
	code, out := check(t, repoWith(t, f, istio))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN subsets-exist") || !strings.Contains(out, "istio: kubernetes could not render mesh") || strings.Contains(out, "FALSE") {
		t.Fatalf("exit %d, want subsets-exist unknown naming the render:\n%s", code, out)
	}
}

// rulesConfig compares the wait of the alert Down, as the overlay renders
// its PrometheusRule, with the wait production wants.
const rulesConfig = `checks:
  - id: alert-wait
    reason: production waits as long as it means to before it pages
    scope: repo
    extract:
      wait: {prometheus: {files: ["base/**", "overlay/**"], render: {provider: kubernetes, dir: overlay}, alert: Down, key: for}}
      want: {yaml: {file: want.yaml, path: wait}}
    agree: [wait, want]
`

// rules are a base whose PrometheusRule waits 5m, and an overlay that
// patches it to 10m.
func rules() map[string]string {
	return map[string]string{
		"base/kustomization.yaml": "resources: [rules.yaml]\n",
		"base/rules.yaml": `apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata: {name: node}
spec:
  groups:
  - name: node
    rules:
    - {alert: Down, expr: up == 0, for: 5m}
`,
		"overlay/kustomization.yaml": "resources: [../base]\npatches:\n- target: {kind: PrometheusRule, name: node}\n  patch: |-\n    - op: replace\n      path: /spec/groups/0/rules/0/for\n      value: 10m\n",
		"want.yaml":                  "wait: 10m\n",
		"errata.yaml":                rulesConfig,
	}
}

// The prometheus plugin reads the PrometheusRule a kustomization renders,
// through the same render member: the overlay's patch is in the wait it
// reads, and a wait production does not want fails, naming the base's
// file. Planted break: the prometheus plugin describing protocol 1 alone.
func TestPrometheusReadsAKustomizationsRender(t *testing.T) {
	if code, out := check(t, repoWith(t, rules(), prometheus)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f := rules()
	f["want.yaml"] = "wait: 5m\n"
	code, out := check(t, repoWith(t, f, prometheus))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE alert-wait") || !strings.Contains(out, `"10m" at base/rules.yaml key "for" (wait)`) {
		t.Fatalf("exit %d, want alert-wait false at the base's file:\n%s", code, out)
	}
}

// A kustomization that needs the network makes the rule unknown with the
// render's word, and errata fetches nothing.
func TestARenderThatNeedsTheNetworkMakesTheRuleUnknown(t *testing.T) {
	f := rules()
	f["overlay/kustomization.yaml"] = "resources: [../base, \"https://github.com/kubernetes-sigs/kustomize//examples/helloWorld?ref=v5.0.0\"]\n"
	code, out := check(t, repoWith(t, f, prometheus))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN alert-wait") || !strings.Contains(out, "a URL, which Kustomize would fetch; errata fetches nothing") || strings.Contains(out, "FALSE") {
		t.Fatalf("exit %d, want alert-wait unknown naming the remote base:\n%s", code, out)
	}
}
