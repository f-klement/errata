package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
)

// liveConfig holds a live rule: production runs as many replicas of api
// as want.yaml sets, read from the cluster through the plugin.
const liveConfig = `checks:
  - id: running
    reason: production runs as many replicas as the release sets
    scope: live
    provider: kubernetes
    extract:
      running: {live: {provider: kubernetes, object: {kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
      want: {yaml: {file: want.yaml, path: replicas}}
    agree: [running, want]
`

// liveRepo is a repository holding liveConfig with want.yaml's replicas,
// and the environment of errata check naming the cluster at server, or
// none for "".
func liveRepo(t *testing.T, server, replicas string) string {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", t.TempDir()+"/absent")
	if server != "" {
		t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
	}
	return plug.Repo(t, map[string]string{"errata.yaml": liveConfig, "want.yaml": "replicas: " + replicas + "\n"})
}

// prod is a cluster that runs api in prod with 3 replicas.
func prod(t *testing.T) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Deployments)
	s.Add(clustertest.Deployments, map[string]any{"metadata": map[string]any{"name": "api", "namespace": "prod"}, "spec": map[string]any{"replicas": 3}})
	return s
}

// errata reads a live object through the plugin, with the kubeconfig the
// lock lets the read have, and a live rule holds when the cluster runs what
// the repository says and fails naming the object when it does not.
// Planted breaks: main handing Main no Read; the lock's env left out, so
// the read got no KUBECONFIG.
func TestErrataReadsALiveObjectThroughThePlugin(t *testing.T) {
	s := prod(t)
	code, out := plug.Check(t, liveRepo(t, s.URL, "3"))
	if code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
		t.Fatalf("exit %d, want 0 with the rule run:\n%s", code, out)
	}
	code, out = plug.Check(t, liveRepo(t, s.URL, "2"))
	if code != cli.ExitErrata || !strings.Contains(out, `"3" at apps/v1/Deployment/prod/api.json (running)`) {
		t.Fatalf("exit %d, want 1 naming the live object:\n%s", code, out)
	}
}

// No cluster, and a cluster that refuses the read, skip the live rule with
// the plugin's gap: the run lacked the system, so the rule is neither
// unknown nor an erratum. Planted breaks: Classify leaving 403 as it is;
// the rule making the gap an unknown.
func TestNoClusterOrNoPermissionSkipsTheLiveRule(t *testing.T) {
	code, out := plug.Check(t, liveRepo(t, "", "3"))
	if code != cli.ExitOK || !strings.Contains(out, "skipped running (live): ") || !strings.Contains(out, "no cluster: no kubeconfig names one") {
		t.Errorf("no cluster: exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
	s := prod(t)
	s.Fail(http.StatusForbidden)
	code, out = plug.Check(t, liveRepo(t, s.URL, "3"))
	if code != cli.ExitOK || !strings.Contains(out, "skipped running (live): ") || !strings.Contains(out, "no permission to read") {
		t.Errorf("403: exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
}

// A selector that matches no live object makes the rule unknown: the
// cluster was reached, and the object the claim names is not there.
// Planted break: zero objects returning no value, so the rule went by
// allow_empty.
func TestALiveSelectorThatMatchesNothingIsUnknown(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	code, out := plug.Check(t, liveRepo(t, s.URL, "3"))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN running") || !strings.Contains(out, `holds no object of kind "Deployment", namespace "prod", name "api"`) {
		t.Errorf("exit %d, want 1 with the rule unknown:\n%s", code, out)
	}
}
