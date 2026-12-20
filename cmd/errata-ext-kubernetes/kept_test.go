package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
)

// keptConfig holds the rule docs/reference.md gives for the fields git
// cannot remove: the applied entry reads them, and the rule holds when the
// controller manager alone keeps each, named kube-controller-manager or,
// on k3s, k3s, since a controller writes such fields by design and no
// chart writes them. flags reads a manifest as the repository holds it,
// which no render rewrites, so its plain key on reaches errata and the
// plugin as written and each must read it as YAML 1.1 does, the key
// "true".
const keptConfig = `checks:
  - id: removable
    reason: git can remove every field of the chart's objects that no controller writes
    scope: applied
    provider: kubernetes
    extract:
      kept: {applied: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller}, kept: true}}
    allow_empty: [kept]
    assert: kept.all(k, k.managers.all(m, m.name in ['k3s', 'kube-controller-manager']))
  - id: flags
    reason: git can remove every field of the flags
    scope: applied
    provider: kubernetes
    extract:
      kept: {applied: {provider: kubernetes, files: [deploy/flags.yaml], predict: {field_manager: argocd-controller}, kept: true}}
    allow_empty: [kept]
    assert: kept.size() == 0
`

// flagsManifest is a ConfigMap whose plain key on YAML 1.1 reads as
// "true", the key the API server stores.
const flagsManifest = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: flags, namespace: prod}\ndata:\n  on: \"1\"\n"

// claimTemplate is the chart's claims, which write no annotation,
// finalizer or volumeName: the controller writes those when it binds a
// claim.
const claimTemplate = "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {name: data}\nspec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}\n" +
	"---\napiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {name: cache}\nspec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}\n"

// hpaTemplate is the chart's autoscaler, in autoscaling/v1.
const hpaTemplate = "apiVersion: autoscaling/v1\nkind: HorizontalPodAutoscaler\nmetadata: {name: api}\nspec: {scaleTargetRef: {apiVersion: apps/v1, kind: Deployment, name: api}, maxReplicas: 5, targetCPUUtilizationPercentage: 80}\n"

// managedEntry is a managedFields entry of manager by operation in
// version, as the API server writes one, owning fields.
func managedEntry(manager, operation, version string, fields map[string]any) map[string]any {
	return map[string]any{"manager": manager, "operation": operation, "apiVersion": version, "time": "2026-11-28T09:00:00Z", "fieldsType": "FieldsV1", "fieldsV1": fields}
}

// statusEntry is managedEntry written through the status subresource.
func statusEntry(manager, version string, fields map[string]any) map[string]any {
	e := managedEntry(manager, "Update", version, fields)
	e["subresource"] = "status"
	return e
}

// set is a fieldsV1 node holding each of keys as a leaf.
func set(keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		out[k] = map[string]any{}
	}
	return out
}

// boundClaim is the claim name in prod as the API server holds it once
// manager, the controller manager, bound it: one Update entry, with no
// subresource, owns the binding annotations and spec.volumeName, as on a
// cluster, and a status entry owns the phase. The pvc-protection
// finalizer has no owner, since admission adds it after the field manager
// has run.
func boundClaim(name, manager string) map[string]any {
	annotations := map[string]any{
		"pv.kubernetes.io/bind-completed":               "yes",
		"pv.kubernetes.io/bound-by-controller":          "yes",
		"volume.kubernetes.io/selected-node":            "node-1",
		"volume.kubernetes.io/storage-provisioner":      "local",
		"volume.beta.kubernetes.io/storage-provisioner": "local",
	}
	keys := []string{"."}
	for k := range annotations {
		keys = append(keys, "f:"+k)
	}
	return map[string]any{
		"metadata": map[string]any{
			"name": name, "namespace": "prod", "annotations": annotations, "finalizers": []any{"kubernetes.io/pvc-protection"},
			"managedFields": []any{
				managedEntry("argocd-controller", "Apply", "v1", map[string]any{"f:spec": map[string]any{"f:accessModes": map[string]any{}, "f:resources": map[string]any{"f:requests": set("f:storage")}}}),
				managedEntry(manager, "Update", "v1", map[string]any{"f:metadata": map[string]any{"f:annotations": set(keys...)}, "f:spec": set("f:volumeName")}),
				statusEntry(manager, "v1", map[string]any{"f:status": set("f:phase")}),
			},
		},
		"spec":   map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}, "volumeName": "pvc-" + name},
		"status": map[string]any{"phase": "Bound"},
	}
}

// keptCluster is a k3s cluster that runs api in prod with 3 replicas,
// which the reconciler applied with paused before the chart dropped it,
// the claims data, which k3s bound, and cache, which a cluster whose
// controller manager runs as its own binary bound, and the autoscaler
// api. The controllers write what they write on every such cluster: the
// Deployment's revision annotation through the status subresource, which
// errata leaves out, the claims' binding, and the autoscaler's status in
// autoscaling/v2, which is no version of the object's but adds no field.
// With patched, kubectl patch and a second applier own paused as well, so
// the field outlives the reconciler's claim.
func keptCluster(t *testing.T, patched bool) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Deployments, clustertest.PersistentVolumeClaims, clustertest.HorizontalPodAutoscalers, clustertest.ConfigMaps, clustertest.APIServices)
	s.Register("", clustertest.Deployments, clustertest.PersistentVolumeClaims, clustertest.HorizontalPodAutoscalers, clustertest.ConfigMaps)
	const revision = "deployment.kubernetes.io/revision"
	entries := []any{
		managedEntry("argocd-controller", "Apply", "apps/v1", map[string]any{"f:spec": set("f:replicas", "f:paused")}),
		statusEntry("k3s", "apps/v1", map[string]any{"f:metadata": map[string]any{"f:annotations": set(".", "f:"+revision)}, "f:status": set("f:replicas")}),
	}
	if patched {
		paused := map[string]any{"f:spec": set("f:paused")}
		entries = append(entries, managedEntry("kubectl-patch", "Update", "apps/v1", paused), managedEntry("rollout-guard", "Apply", "apps/v1", paused))
	}
	s.Add(clustertest.Deployments, map[string]any{
		"metadata": map[string]any{"name": "api", "namespace": "prod", "annotations": map[string]any{revision: "4"}, "managedFields": entries},
		"spec":     map[string]any{"replicas": 3, "paused": true},
		"status":   map[string]any{"replicas": 3},
	})
	s.Add(clustertest.PersistentVolumeClaims, boundClaim("data", "k3s"))
	s.Add(clustertest.PersistentVolumeClaims, boundClaim("cache", "kube-controller-manager"))
	s.Add(clustertest.HorizontalPodAutoscalers, map[string]any{
		"metadata": map[string]any{"name": "api", "namespace": "prod", "managedFields": []any{
			managedEntry("argocd-controller", "Apply", "autoscaling/v1", map[string]any{"f:spec": set("f:maxReplicas", "f:scaleTargetRef", "f:targetCPUUtilizationPercentage")}),
			statusEntry("k3s", "autoscaling/v2", map[string]any{"f:status": set("f:currentMetrics", "f:currentReplicas")}),
		}},
		"spec":   map[string]any{"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "api"}, "maxReplicas": 5, "targetCPUUtilizationPercentage": 80},
		"status": map[string]any{"currentReplicas": 3},
	})
	return s
}

// keptRepo is a repository holding keptConfig, the chart, whose
// Deployment writes replicas and no paused, beside the claims and the
// autoscaler, and the flags, and errata check's environment naming the
// cluster at server.
func keptRepo(t *testing.T, server string) string {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
	f := files()
	f["errata.yaml"] = keptConfig
	f["deploy/web/templates/pvc.yaml"] = claimTemplate
	f["deploy/web/templates/hpa.yaml"] = hpaTemplate
	f["deploy/flags.yaml"] = flagsManifest
	return plug.Repo(t, f)
}

// The chart dropped paused, and the dry run shows that kubectl patch and
// rollout-guard keep it, which git cannot remove: the rule fails on the
// field, naming the object, both managers and when each claim ends, at
// the template the object came from. What the controller manager alone
// keeps, under either name, passes the rule, and so does the flags'
// key, which errata and the plugin read alike. Once only the reconciler
// owned paused, its apply drops it and the rules hold, the autoscaler's
// status of another version refused nowhere. Nothing the run sent was
// more than a dry run. Planted breaks: the fake's entry for the apply
// added beside the reconciler's old one, which then still owned paused;
// kept read as a path; the managers left out of the finding; a status
// entry held to the object's version; the files read in YAML 1.2, by
// errata or by the plugin.
func TestErrataReportsAFieldKubectlPatchKeeps(t *testing.T) {
	s := keptCluster(t, true)
	code, out := plug.Check(t, keptRepo(t, s.URL))
	want := `{"managers": [{"name": "kubectl-patch", "operation": "Update", "subresource": ""}, {"name": "rollout-guard", "operation": "Apply", "subresource": ""}], "path": "spec.paused"} at deploy/web/templates/deploy.yaml from Deployment prod/api, kept by ` +
		`kubectl-patch, which wrote it by an update: the field stays until kubectl-patch no longer writes it and it is deleted from the live object, such as with kubectl edit; ` +
		`rollout-guard, which applied it: the field stays until rollout-guard applies again without it, as kubectl apply --server-side does with --field-manager naming it`
	if code != cli.ExitErrata || !strings.Contains(out, "the all is false for 1 of the 5 values of kept:\n") || !strings.Contains(out, "kept[0] = "+want) {
		t.Fatalf("exit %d, want 1 with spec.paused alone of 5 kept fields:\n%s", code, out)
	}
	for _, w := range s.Writes() {
		if !strings.HasPrefix(w, "PATCH ") || !strings.Contains(w, "dryRun=All") {
			t.Errorf("the run sent %s, which is no dry run", w)
		}
	}
	if held := s.Objects(clustertest.Deployments); len(held) != 1 || len(held[0]["metadata"].(map[string]any)["managedFields"].([]any)) != 4 {
		t.Errorf("the cluster changed: %v", held)
	}
	code, out = plug.Check(t, keptRepo(t, keptCluster(t, false).URL))
	if code != cli.ExitOK || !strings.Contains(out, "ran 2, skipped 0") {
		t.Errorf("only the reconciler owning paused: exit %d, want 0:\n%s", code, out)
	}
}
