package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// argoRepo is a repository with the fake plugin installed as kubernetes,
// speaking protocol 4 as the fake argo does, and three commits: first, then head, which is
// HEAD, and later, a child of head that HEAD no longer reaches, as a
// commit pushed after the checkout is. Its remote origin is the repository
// the Applications below sync from, written as an scp-like address in
// another case, and its remote ci the same as a CI checkout writes it,
// with the job's token.
func argoRepo(t *testing.T) (root, first, head, later string) {
	t.Helper()
	kube := fakeKubernetes(t, t.TempDir(), "4")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root = t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("remote", "add", "origin", "git@GitLab.com:team/deploy.git")
	git("remote", "add", "ci", "https://gitlab-ci-token:"+jobToken+"@gitlab.com/team/deploy.git")
	git("commit", "-q", "--allow-empty", "-m", "first")
	first = git("rev-parse", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "head")
	head = git("rev-parse", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "later")
	later = git("rev-parse", "HEAD")
	git("reset", "-q", "--hard", head)
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", kube}, &out, &errs); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, errs.String())
	}
	return root, first, head, later
}

// application is the reconciler the fake's Tracked objects carry, as
// FAKE_KUBE holds it: Argo CD's Application argocd/web, syncing from
// repository, which applied revision and last operated on it, with the
// rest of its facts in rest.
func application(repository, revision, rest string) string {
	return operatedAt(repository, revision, revision, rest)
}

// operatedAt is application, whose last operation ran for operated.
func operatedAt(repository, revision, operated, rest string) string {
	return `{"file": "", "kind": "Application", "namespace": "argocd", "name": "web", "sources": [{"repository": "` + repository + `", "revision": "` + revision + `", "operated": "` + operated + `"}], "any_revision": false` + rest + `}`
}

// The repository the Applications sync from, as Argo CD writes it.
const deployRepo = "https://gitlab.com/team/deploy.git"

// jobToken is the CI job token the remote ci holds.
const jobToken = "glcbt-s3cr3t"

// writeCheck writes into root a config whose rule replicas compares the
// live replicas of the object of kind prod/api, read through the plugin
// installed as kubernetes, with want, and returns the args of a check of
// it.
func writeCheck(t *testing.T, root, kind, want string) []string {
	t.Helper()
	config := "checks:\n  - id: replicas\n    reason: r\n    scope: live\n    provider: kubernetes\n    extract:\n" +
		"      running: {live: {provider: kubernetes, object: {kind: " + kind + ", namespace: prod, name: api}, path: spec.replicas}}\n" +
		"      want: {yaml: {file: want.yaml, path: replicas}}\n    agree: [running, want]\n"
	for name, text := range map[string]string{"want.yaml": "replicas: " + want + "\n", "errata.yaml": config} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"check", "--root", root, "--config", filepath.Join(root, "errata.yaml")}
}

// Each row of the verdict table gets its verdict through the plugin's read
// reply, with no key of the config naming the reconciler: the live value,
// 3 replicas, differs from the files' 2, and the reconciler that applies
// the object decides what the false becomes. The pending message names
// the Application, the revision it applied and the checked commit, and
// each gap names what the cluster runs. A live value that agrees with the
// files is true whatever the reconciler's state; with a diff base, the
// checked commit is the base. A failed operation makes the drift false
// only when it ran for the checked commit, and it does so even when the
// newest sync that completed applied an ancestor. Planted breaks:
// byRevision taking an ancestor as the checked commit; atChecked ignoring
// Synced, automated or selfHeal; the failed operation counted whatever
// commit it ran for; the failed operation tested after the ancestor;
// judge ignoring Unread; source matching any repository; readRepository
// ignoring the diff base.
func TestEachRowOfTheVerdictTable(t *testing.T) {
	root, first, head, later := argoRepo(t)
	const selfHeals = `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Succeeded"`
	for _, c := range []struct {
		name, kind, reconciler, want, base string
		code                               int
		says                               string
	}{
		{"no reconciler", "Deployment", "", "2", "", ExitErrata, "FALSE replicas (live)"},
		{"an ancestor applied", "Tracked", application(deployRepo, first, selfHeals), "2", "", ExitOK,
			"PENDING replicas (live)\n  why:  r\n  said: extractor \"running\" read drift the reconciler has not settled: Application argocd/web applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"},
		{"applied, Synced", "Tracked", application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "Synced"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, the operation failed", "Tracked", application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Failed"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, the operation erred", "Tracked", application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Error"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, an operation for an older commit failed", "Tracked", operatedAt(deployRepo, head, first, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Failed"`), "2", "", ExitOK,
			"read drift the reconciler has not settled: Application argocd/web applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync"},
		{"an ancestor applied, the operation for the checked commit failed", "Tracked", operatedAt(deployRepo, first, head, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Failed"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, no self-heal", "Tracked", application(deployRepo, head, `, "automated": true, "sync": "OutOfSync"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, no automated sync", "Tracked", application(deployRepo, head, `, "self_heal": true, "sync": "OutOfSync"`), "2", "", ExitErrata, "FALSE replicas (live)"},
		{"applied, self-heals", "Tracked", application(deployRepo, head, selfHeals), "2", "", ExitOK,
			"read drift the reconciler has not settled: Application argocd/web applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync"},
		{"a later commit applied", "Tracked", application(deployRepo, later, selfHeals), "2", "", ExitOK,
			"skipped replicas (live): extractor \"running\" read drift this run cannot judge: Application argocd/web applied " + later + ", which is neither the checked commit " + head + " (HEAD) nor an ancestor of it: the cluster runs a later or an unrelated commit"},
		{"another repository", "Tracked", application("https://gitlab.com/team/other.git", head, selfHeals), "2", "", ExitOK,
			"skipped replicas (live): extractor \"running\" read drift this run cannot judge: Application argocd/web syncs from https://gitlab.com/team/other.git, and none of them is this repository, GitLab.com:team/deploy.git, https://gitlab.com/team/deploy.git"},
		{"unread", "Tracked", `{"file": "", "kind": "Application", "namespace": "argocd", "name": "web", "unread": "no permission to read it"}`, "2", "", ExitErrata,
			"UNKNOWN replicas (live)\n  why:  r\n  said: extractor \"running\" read drift errata cannot judge: Application argocd/web, which Tracked api names as its reconciler, cannot be read: no permission to read it"},
		{"agrees, unread", "Tracked", `{"file": "", "kind": "Application", "namespace": "argocd", "name": "web", "unread": "gone"}`, "3", "", ExitOK, "0 errata, 0 unknown. Coverage: ran 1, skipped 0."},
		{"agrees, an ancestor applied", "Tracked", application(deployRepo, first, selfHeals), "3", "", ExitOK, "0 errata, 0 unknown. Coverage: ran 1, skipped 0."},
		{"the diff base applied", "Tracked", application(deployRepo, first, selfHeals), "2", first, ExitOK,
			"Application argocd/web applied the checked commit " + first + " (the diff base) and self-heals, and the object is out of sync"},
	} {
		t.Setenv("FAKE_KUBE", c.reconciler)
		args := writeCheck(t, root, c.kind, c.want)
		if c.base != "" {
			args = append(args, "--base", c.base)
		}
		var out bytes.Buffer
		if code := Execute(t.Context(), args, &out, &out); code != c.code || !strings.Contains(out.String(), c.says) {
			t.Errorf("%s: exit %d, want %d and %q:\n%s", c.name, code, c.code, c.says, out.String())
		}
	}
}

// No report names the token a remote's URL holds: the gap of an
// Application that syncs from another repository names this one's remotes
// with their users and passwords removed, in the text report and in the
// JUnit and SARIF reports, which CI keeps and uploads. Planted break:
// repositories printing the URLs as they are.
func TestASkipGapNamesNoCredential(t *testing.T) {
	root, _, head, _ := argoRepo(t)
	t.Setenv("FAKE_KUBE", application("https://gitlab.com/team/other.git", head, ""))
	junit, sarif := filepath.Join(t.TempDir(), "r.xml"), filepath.Join(t.TempDir(), "r.sarif")
	args := append(writeCheck(t, root, "Tracked", "2"), "--output", "junit="+junit, "--output", "sarif="+sarif)
	var out bytes.Buffer
	if code := Execute(t.Context(), args, &out, &out); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	reports := map[string]string{"text": out.String()}
	for name, path := range map[string]string{"junit": junit, "sarif": sarif} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		reports[name] = string(data)
	}
	for name, report := range reports {
		if strings.Contains(report, jobToken) || strings.Contains(report, "gitlab-ci-token") {
			t.Errorf("the %s report names the remote's credential:\n%s", name, report)
		}
		if !strings.Contains(report, "this repository, GitLab.com:team/deploy.git, https://gitlab.com/team/deploy.git") {
			t.Errorf("the %s report does not name the remotes:\n%s", name, report)
		}
	}
}

// An errata of protocol 4 reading through a plugin of protocol 2, which
// predates the reconciler model, gets no reconciler, so drift is false as
// it was before. Planted break: the fake kube sending reconcilers in
// protocol 2, which errata refuses, making the rule unknown.
func TestAPluginOfProtocol2JudgesDriftAsBefore(t *testing.T) {
	// Built before argoRepo moves XDG_CACHE_HOME, which would move go's
	// build cache with it.
	kube := fakeKubernetes(t, t.TempDir(), "")
	root, first, _, _ := argoRepo(t)
	var out bytes.Buffer
	if code := Execute(t.Context(), []string{"plugin", "install", "--root", root, "--file", kube, "--replace"}, &out, &out); code != ExitOK {
		t.Fatalf("install: exit %d: %s", code, out.String())
	}
	t.Setenv("FAKE_KUBE", application(deployRepo, first, `, "automated": true, "self_heal": true, "sync": "OutOfSync"`))
	out.Reset()
	if code := Execute(t.Context(), writeCheck(t, root, "Tracked", "2"), &out, &out); code != ExitErrata || !strings.Contains(out.String(), "FALSE replicas (live)") {
		t.Errorf("exit %d, want %d and a false:\n%s", code, ExitErrata, out.String())
	}
}

// fluxReconciler is the reconciler the fake's Tracked objects carry, as
// errata-ext-kubernetes reports a Flux kind, namespace and name: syncing
// from repository, which applied revision and last attempted operated,
// OutOfSync, since Flux reports no sync status of an object, with the
// rest of its facts in rest.
func fluxReconciler(kind, ns, name, revision, operated, rest string) string {
	return `{"file": "", "kind": "` + kind + `", "namespace": "` + ns + `", "name": "` + name + `", "sources": [{"repository": "` + deployRepo + `", "revision": "` + revision + `", "operated": "` + operated + `"}], "sync": "OutOfSync", "any_revision": false, "interval": 600` + rest + `}`
}

// Each row of the verdict table that Flux meets, for a Kustomization and a
// HelmRelease as the plugin reports them: applied the checked commit and
// not suspended is pending, since Flux applies again at each interval;
// not yet applied, an ancestor, is pending; failed for the checked
// commit, Ready False with ReconciliationFailed or InstallFailed, is
// false; suspended is false; a HelmRelease whose release has not caught
// up with its spec reports no revision, which is unknown, and one that
// does not repair drift is false at the checked commit. Planted breaks:
// atChecked ignoring self-heal; byRevision leaving the failed operation
// out; byRevision passing no revision on to ancestor.
func TestEachRowOfTheVerdictTableForFlux(t *testing.T) {
	root, first, head, _ := argoRepo(t)
	const heals = `, "automated": true, "self_heal": true, "prune": true`
	ok, failed := `, "phase": "Succeeded"`, `, "phase": "Failed"`
	for _, c := range []struct {
		name, reconciler string
		code             int
		says             string
	}{
		{"Kustomization, applied", fluxReconciler("Kustomization", "flux-system", "apps", head, head, heals+ok), ExitOK,
			"Kustomization flux-system/apps applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync"},
		{"Kustomization, not yet applied", fluxReconciler("Kustomization", "flux-system", "apps", first, first, heals+ok), ExitOK,
			"Kustomization flux-system/apps applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"},
		{"Kustomization, ReconciliationFailed", fluxReconciler("Kustomization", "flux-system", "apps", first, head, heals+failed), ExitErrata, "FALSE replicas (live)"},
		{"Kustomization, suspended", fluxReconciler("Kustomization", "flux-system", "apps", head, head, ok), ExitErrata, "FALSE replicas (live)"},
		{"HelmRelease, released", fluxReconciler("HelmRelease", "prod", "api", head, head, heals+ok), ExitOK,
			"HelmRelease prod/api applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync"},
		{"HelmRelease, not yet applied", fluxReconciler("HelmRelease", "prod", "api", first, first, heals+ok), ExitOK,
			"HelmRelease prod/api applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"},
		{"HelmRelease, InstallFailed", fluxReconciler("HelmRelease", "prod", "api", "", head, heals+failed), ExitErrata, "FALSE replicas (live)"},
		{"HelmRelease, suspended", fluxReconciler("HelmRelease", "prod", "api", head, head, ok), ExitErrata, "FALSE replicas (live)"},
		{"HelmRelease, no drift detection", fluxReconciler("HelmRelease", "prod", "api", head, head, `, "automated": true`+ok), ExitErrata, "FALSE replicas (live)"},
		{"HelmRelease, releasing", fluxReconciler("HelmRelease", "prod", "api", "", "", heals+`, "phase": "Running"`), ExitErrata,
			"UNKNOWN replicas (live)\n  why:  r\n  said: extractor \"running\" read drift errata cannot judge: HelmRelease prod/api reports no revision it applied from this repository"},
		{"HelmRelease, unread", `{"file": "", "kind": "HelmRelease", "namespace": "prod", "name": "api", "unread": "no Kustomization's labels mark it, so no commit of a repository names its spec"}`, ExitErrata,
			"HelmRelease prod/api, which Tracked api names as its reconciler, cannot be read: no Kustomization's labels mark it"},
	} {
		t.Setenv("FAKE_KUBE", c.reconciler)
		args := writeCheck(t, root, "Tracked", "2")
		var out bytes.Buffer
		if code := Execute(t.Context(), args, &out, &out); code != c.code || !strings.Contains(out.String(), c.says) {
			t.Errorf("%s: exit %d, want %d and %q:\n%s", c.name, code, c.code, c.says, out.String())
		}
	}
}
