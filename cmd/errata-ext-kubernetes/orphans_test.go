package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
)

// orphansConfig holds the rule docs/reference.md gives for orphans: the
// Application argocd/shop tracks no object the checked commit no
// longer holds.
const orphansConfig = `checks:
  - id: no-orphans
    reason: the cluster runs nothing of shop's that git no longer holds
    scope: live
    provider: kubernetes
    extract:
      orphans: {live: {provider: kubernetes, orphans: {application: argocd/shop}}}
    allow_empty: [orphans]
    assert: size(orphans) == 0
`

// applicationsResource is Argo CD's Application, as its CRD serves it.
var applicationsResource = clustertest.Resource{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application", Plural: "applications", Namespaced: true}

// orphansRepo is a repository of two commits holding orphansConfig, whose
// origin is the repository shop syncs from, and its two commits.
func orphansRepo(t *testing.T) (root, first, head string) {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	root = repo(t, map[string]string{"errata.yaml": orphansConfig})
	if err := git(t.Context(), root, "remote", "add", "origin", "https://gitlab.com/team/deploy.git"); err != nil {
		t.Fatal(err)
	}
	commit := func(args ...string) string {
		t.Helper()
		if err := git(t.Context(), root, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q"}, args...)...); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD")
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	first = commit("-m", "first")
	return root, first, commit("--allow-empty", "-m", "head")
}

// shopCluster is a cluster whose Application argocd/shop compared
// head with the spec it holds and applied applied, pruning when prune,
// and lists the Deployment prod/api, which git holds, and prod/old-api,
// which the cluster holds, with requiresPruning true when orphan, as Argo
// CD v3 writes status.resources (argo-cd
// pkg/apis/application/v1alpha1/types.go, ResourceStatus).
func shopCluster(t *testing.T, head, applied string, prune, orphan bool) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Deployments, applicationsResource)
	entry := map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "old-api", "status": "Synced"}
	if orphan {
		entry["status"], entry["requiresPruning"] = "OutOfSync", true
	}
	source := map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"}
	s.Add(applicationsResource, map[string]any{
		"metadata": map[string]any{"name": "shop", "namespace": "argocd"},
		"spec": map[string]any{
			"source":     map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"},
			"syncPolicy": map[string]any{"automated": map[string]any{"prune": prune}},
		},
		"status": map[string]any{
			"sync": map[string]any{"status": "OutOfSync", "revision": head, "comparedTo": map[string]any{
				"source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"},
			}},
			"history":        []any{map[string]any{"id": int64(1), "revision": applied, "source": source}},
			"resources":      []any{map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "api", "status": "Synced"}, entry},
			"operationState": map[string]any{"phase": "Succeeded", "syncResult": map[string]any{"revision": applied, "source": source}},
		},
	})
	s.Add(clustertest.Deployments, map[string]any{"metadata": map[string]any{"name": "old-api", "namespace": "prod"}})
	return s
}

// The reference's orphans rule, run by errata through the built plugin:
// false on a Deployment the Application left in prod after it applied the
// checked commit without prune, naming the object and why it stays;
// pending while an Application that prunes has not applied it; true when
// the Application lists no orphan. Planted breaks: read leaving orphans
// to the selector's read; the orphans' values left out of Unsettled.
func TestTheReferencesOrphansRule(t *testing.T) {
	root, first, head := orphansRepo(t)
	for name, c := range map[string]struct {
		applied string
		prune   bool
		orphan  bool
		code    int
		want    string
	}{
		"kept":    {head, false, true, cli.ExitErrata, "Deployment prod/old-api: the Application does not prune"},
		"pending": {first, true, true, cli.ExitOK, "PENDING no-orphans"},
		"none":    {head, false, false, cli.ExitOK, "ran 1, skipped 0"},
	} {
		cluster := shopCluster(t, head, c.applied, c.prune, c.orphan)
		t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, cluster.URL))
		code, out := check(t, root)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d naming %q:\n%s", name, code, c.code, c.want, out)
		}
	}
}
