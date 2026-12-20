package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
)

// pinnedConfig holds three live rules over the pods of prod, one for each
// directory under deploy: each pod runs the image digest the manifests
// there pin for it. One errata run reads all three, so the test starts
// the plugin once for each step, not three times over, which a loaded node
// took past the plugin's bound of 10 s.
var pinnedConfig = `checks:
` + pinnedRule("holds") + pinnedRule("another-digest") + pinnedRule("tag-alone")

// pinnedRule is the rule id of pinnedConfig, over deploy/<id>.
func pinnedRule(id string) string {
	return `  - id: ` + id + `
    reason: every pod in prod runs the digest git pins for it
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Pod, namespace: prod}, pinned: {files: ["deploy/` + id + `/*.yaml"]}}}
    allow_empty: [running]
    assert: size(running) == 0
`
}

// The resources a pinned read reaches: the pods, and the ReplicaSets
// between them and their Deployment.
var (
	pods        = clustertest.Resource{Version: "v1", Kind: "Pod", Plural: "pods", Namespaced: true}
	replicaSets = clustertest.Resource{Group: "apps", Version: "v1", Kind: "ReplicaSet", Plural: "replicasets", Namespaced: true}
)

// digest is the sha256 digest of 64 times the hex digit c.
func digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }

// running is a cluster whose Deployment api in prod has the ReplicaSet
// api-7d, whose pod api-7d-x runs the container api from image.
func running(t *testing.T, image string) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, pods, replicaSets)
	s.Add(replicaSets, map[string]any{"metadata": map[string]any{"name": "api-7d", "namespace": "prod", "uid": "rs",
		"ownerReferences": []any{map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "api", "uid": "d", "controller": true}}}})
	s.Add(pods, map[string]any{
		"metadata": map[string]any{"name": "api-7d-x", "namespace": "prod",
			"ownerReferences": []any{map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "api-7d", "uid": "rs", "controller": true}}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": image}}},
		"status": map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{
			"name": "api", "image": image, "imageID": "docker.io/library/" + image,
		}}},
	})
	return s
}

// pinnedRepo is a repository of pinnedConfig whose deploy/<id>/api.yaml
// pins images[id] for the container api of the Deployment api in prod, on
// line 9, with the environment naming the cluster at server.
func pinnedRepo(t *testing.T, server string, images map[string]string) string {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
	files := map[string]string{"errata.yaml": pinnedConfig}
	for id, image := range images {
		files["deploy/"+id+"/api.yaml"] = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec:\n  template:\n    spec:\n" +
			"      containers:\n      - name: api\n        image: \"" + image + "\"\n"
	}
	return plug.Repo(t, files)
}

// errata reads the pods through the plugin, follows each to the
// Deployment above its ReplicaSet, and holds when the pod runs the digest
// the Deployment's manifest pins. When it runs another, the erratum names
// the pod, the container, both digests and the manifest's file and line;
// a pin of a tag alone is reported as unpinned. The three are three rules
// of one run (pinnedConfig), and the one that holds is no unknown. Planted
// breaks: the ReplicaSet not read, so no pod was pinned; the mismatch's
// origin dropped; a pod that runs its pin reported; a pod that runs its
// pin refused, so its rule is unknown.
func TestErrataReportsARunningImageThatIsNotThePin(t *testing.T) {
	s := running(t, "nginx@"+digest("b"))
	code, out := plug.Check(t, pinnedRepo(t, s.URL, map[string]string{
		"holds": "nginx@" + digest("b"), "another-digest": "nginx:1.27@" + digest("a"), "tag-alone": "nginx:1.27",
	}))
	if code != cli.ExitErrata || !strings.Contains(out, "2 errata, 0 unknown. Coverage: ran 3, skipped 0") {
		t.Fatalf("exit %d, want 1 with the three rules run, two errata and no unknown:\n%s", code, out)
	}
	for _, want := range []string{
		`"nginx:1.27@` + digest("a") + `" at deploy/another-digest/api.yaml:9 from pod "prod/api-7d-x" container "api", whose spec names ` + digest("b") + ` where git pins ` + digest("a") + `, as the runtime confirms; ` + digest("b") + ` may be another image, or one platform's manifest of the index ` + digest("a"),
		`"nginx:1.27" at deploy/tag-alone/api.yaml:9 from pod "prod/api-7d-x" container "api", which runs the image the runtime holds as ` + digest("b") + `; the pin names a tag and no digest: unpinned`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want\n%s\nin:\n%s", want, out)
		}
	}
	if strings.Contains(out, "deploy/holds/") {
		t.Errorf("the pod that runs its pin is reported:\n%s", out)
	}
	for _, r := range s.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("request %s, want a GET alone", r)
		}
	}
}

// chartPinnedConfig holds two live rules over the pods of prod whose pins
// are a chart's render: deploy/api, which renders, and deploy/broken,
// whose template the render cannot parse.
var chartPinnedConfig = `checks:
` + chartPinnedRule("chart-pin", "api") + chartPinnedRule("broken-chart", "broken") +
	strings.Replace(chartPinnedRule("other-renderer", "api"), "render: {provider: kubernetes", "render: {provider: helm", 1)

// chartPinnedRule is the rule id of chartPinnedConfig, over the chart at
// deploy/<dir> rendered as the release api in prod.
func chartPinnedRule(id, dir string) string {
	return `  - id: ` + id + `
    reason: every pod in prod runs the digest the chart pins for it
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Pod, namespace: prod}, pinned: {files: ["deploy/` + dir + `/**"], render: {provider: kubernetes, dir: deploy/` + dir + `, settings: {release: api, namespace: prod}}}}}
    allow_empty: [running]
    assert: size(running) == 0
`
}

// errata renders the chart through the plugin, reads the image its values
// pin from the rendered Deployment, which writes no namespace and so is in
// the release's, and reports the pod that runs another digest, naming the
// pod, the container, both digests and the template. A chart whose render
// fails makes its rule unknown, never true. Planted breaks: the render's
// objects read as manifests, so the template's text was the pin; a failed
// render read as no pin.
func TestErrataReportsARunningImageThatIsNotTheChartsPin(t *testing.T) {
	s := running(t, "nginx@"+digest("b"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, s.URL))
	deployment := "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: {{ .Release.Name }}}\nspec:\n  template:\n    spec:\n      containers:\n      - name: api\n        image: \"{{ .Values.image.repository }}@{{ .Values.image.digest }}\"\n"
	root := plug.Repo(t, map[string]string{
		"errata.yaml":                         chartPinnedConfig,
		"deploy/api/Chart.yaml":               "apiVersion: v2\nname: api\nversion: 0.1.0\n",
		"deploy/api/values.yaml":              "image: {repository: nginx, digest: \"" + digest("a") + "\"}\n",
		"deploy/api/templates/deploy.yaml":    deployment,
		"deploy/broken/Chart.yaml":            "apiVersion: v2\nname: broken\nversion: 0.1.0\n",
		"deploy/broken/values.yaml":           "image: {repository: nginx, digest: \"" + digest("b") + "\"}\n",
		"deploy/broken/templates/deploy.yaml": strings.Replace(deployment, "{{ .Release.Name }}", "{{ .Release.Name ", 1),
	})
	code, out := plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "1 erratum, 2 unknown. Coverage: ran 3, skipped 0") {
		t.Fatalf("exit %d, want 1 with one erratum and one unknown:\n%s", code, out)
	}
	for _, want := range []string{
		`"nginx@` + digest("a") + `" at deploy/api/templates/deploy.yaml from pod "prod/api-7d-x" container "api", whose spec names ` + digest("b") + ` where git pins ` + digest("a") + `, as the runtime confirms`,
		"broken-chart",
		"could not render deploy/broken",
		"other-renderer",
		"render: errata-ext-helm is not installed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want\n%s\nin:\n%s", want, out)
		}
	}
}
