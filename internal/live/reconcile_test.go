package live

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
)

// gitIn runs git with args in dir, failing the test when it fails, and
// returns its output trimmed.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitRepo is a repository of two commits, first and head, whose remote
// origin is url, and returns its root and the two.
func gitRepo(t *testing.T, url string) (root, first, head string) {
	t.Helper()
	root = t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		return gitIn(t, root, args...)
	}
	git("init", "-q")
	if url != "" {
		git("remote", "add", "origin", url)
	}
	git("commit", "-q", "--allow-empty", "-m", "first")
	first = git("rev-parse", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "head")
	return root, first, git("rev-parse", "HEAD")
}

// tracked is a Deployment name whose reconciler is Application argocd/web,
// syncing from repository at revision, automated and self-healing, which
// reports the object sync.
func tracked(name, repository, revision, sync string) provider.Object {
	o := deployment(name, "api:1", 1)
	o.Reconciler = &provider.Reconciler{Kind: "Application", Namespace: "argocd", Name: "web", Sources: []provider.ReconcilerSource{{Repository: repository, Revision: revision}}, Automated: true, SelfHeals: true, Sync: sync}
	return o
}

// Each object of a read meets its own row of the verdict table. An object
// no reconciler applies, or one its reconciler will not repair, is settled
// and stays out of objects, which holds the drift of each other object by
// its file; the read's state says each unsettled object's state once, and
// becomes is the furthest from false of them. A read with no unsettled
// object, or whose unsettled object shares its file with a settled one, is
// a zero judgement. Two unsettled objects of one file take the furthest
// drift of the two. Planted breaks: reconcile settling the whole read on
// one settled object, as before the set aside; a settled object put in
// objects; settled not set; joining a state twice; keeping the last
// object's becomes; the shared file left unsettled; two unsettled objects
// of one file taking the last object's drift, not the furthest.
func TestEachObjectOfAReadIsJudgedAlone(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	other := tracked("db", "https://gitlab.com/team/other.git", first, "OutOfSync")
	behind := "Application argocd/web applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"
	elsewhere := "Application argocd/web syncs from https://gitlab.com/team/other.git, and none of them is this repository, " + repo
	shared := deployment("api", "api:2", 2)
	api := "apps/v1/Deployment/prod/api.json"
	for name, c := range map[string]struct {
		objs []provider.Object
		want judgement
	}{
		"one untracked": {[]provider.Object{tracked("api", repo, first, "OutOfSync"), deployment("web", "web:1", 1)},
			judgement{state: behind, objects: map[string]check.Drift{api: check.DriftPending}, settled: true}},
		"one Synced": {[]provider.Object{tracked("api", repo, first, "OutOfSync"), tracked("web", repo, head, "Synced")},
			judgement{state: behind, objects: map[string]check.Drift{api: check.DriftPending}, settled: true}},
		"both behind": {[]provider.Object{tracked("api", repo, first, "OutOfSync"), tracked("web", repo, first, "OutOfSync")},
			judgement{state: behind, objects: map[string]check.Drift{api: check.DriftPending, "apps/v1/Deployment/prod/web.json": check.DriftPending}}},
		"behind and elsewhere": {[]provider.Object{other, tracked("api", repo, first, "OutOfSync")},
			judgement{state: elsewhere + "; " + behind, becomes: check.DriftSkipped, objects: map[string]check.Drift{"apps/v1/Deployment/prod/db.json": check.DriftSkipped, api: check.DriftPending}}},
		"two unsettled objects of one file": {[]provider.Object{tracked("api", "https://gitlab.com/team/other.git", first, "OutOfSync"), tracked("api", repo, first, "OutOfSync")},
			judgement{state: elsewhere + "; " + behind, becomes: check.DriftSkipped, objects: map[string]check.Drift{api: check.DriftSkipped}}},
		"all settled":      {[]provider.Object{deployment("web", "web:1", 1), tracked("api", repo, head, "Synced")}, judgement{}},
		"a shared file":    {[]provider.Object{tracked("api", repo, first, "OutOfSync"), shared}, judgement{}},
		"no object at all": {nil, judgement{}},
	} {
		j := reconcile(t.Context(), root, c.objs)
		if j.state != c.want.state || j.becomes != c.want.becomes || j.settled != c.want.settled || !maps.Equal(j.objects, c.want.objects) {
			t.Errorf("%s: %+v; want %+v", name, j, c.want)
		}
	}
}

// A pending read awaits the reconciler of each of its objects, with the
// checked commit, and an object no reconciler applies awaits nothing,
// whoever passes it. Planted break: awaited naming the reconciler of every
// object.
func TestAReadAwaitsOnlyAReconciler(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	for name, c := range map[string]struct {
		objs []provider.Object
		want []check.Awaited
	}{
		"tracked":         {[]provider.Object{tracked("api", repo, first, "OutOfSync")}, []check.Awaited{{Reconciler: "Application argocd/web", Commit: head + " (HEAD)"}}},
		"tracked and not": {[]provider.Object{deployment("web", "web:1", 1), tracked("api", repo, first, "OutOfSync")}, []check.Awaited{{Reconciler: "Application argocd/web", Commit: head + " (HEAD)"}}},
		"no reconciler":   {[]provider.Object{deployment("web", "web:1", 1)}, nil},
	} {
		ctx, told := check.WithAwaits(t.Context())
		awaited(ctx, root, c.objs)
		if got := told(); !slices.Equal(got, c.want) {
			t.Errorf("%s: awaits %v, want %v", name, got, c.want)
		}
	}
}

// A read of orphans its Application will prune awaits the Application,
// with the checked commit, and one whose Application does not prune
// awaits nothing. Planted break: the orphans' check.Await call dropped.
func TestAReadOfOrphansAwaitsItsApplication(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	for name, c := range map[string]struct {
		app  provider.Object
		want []check.Awaited
	}{
		"pending":  {shopApp(first, head, true), []check.Awaited{{Reconciler: "Application argocd/shop", Commit: head + " (HEAD)"}}},
		"no prune": {shopApp(first, head, false), nil},
	} {
		x, err := Build(Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "argocd/shop"}}, fake{objs: []provider.Object{c.app, orphan("old-api", "")}, got: new(provider.Query)})
		if err != nil {
			t.Fatal(err)
		}
		ctx, told := check.WithAwaits(t.Context())
		if _, err := x.Extract(ctx, root); err != nil && !errors.As(err, new(*check.Unsettled)) {
			t.Fatalf("%s: %v", name, err)
		}
		if got := told(); !slices.Equal(got, c.want) {
			t.Errorf("%s: awaits %v, want %v", name, got, c.want)
		}
	}
}

// A revision errata cannot place is no ancestor: one the checkout does not
// have, as a shallow clone leaves old commits out, and one that is no
// commit sha are skipped, saying so; a repository errata cannot read, a
// diff base it cannot compare with, or no revision at all, which may be
// the checked commit or an ancestor of it, makes the drift unknown.
// A checkout with no remote is no repository a reconciler syncs from.
// Planted breaks: ancestor passing a revision that is no sha to git;
// readRepository taking HEAD when the run has a base; byRevision passing
// no revision on to ancestor; readRepository reading a checkout with no
// remote as a failing git.
func TestARevisionErrataCannotPlace(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	noRemote, _, _ := gitRepo(t, "")
	missing := strings.Repeat("f", 40)
	for name, c := range map[string]struct {
		root, base, revision string
		state                string
		becomes              check.Drift
	}{
		"not in the checkout": {root, "", missing, "applied " + missing + ", which is neither the checked commit " + head + " (HEAD) nor an ancestor of it, and this checkout does not have it", check.DriftSkipped},
		"no sha":              {root, "", "--all", "applied --all, which is neither the checked commit " + head + " (HEAD) nor an ancestor of it: the cluster runs", check.DriftSkipped},
		"no revision":         {root, "", "", "Application argocd/web reports no revision it applied from this repository, so errata cannot place it against the checked commit " + head + " (HEAD)", check.DriftUnknown},
		"no repository":       {t.TempDir(), "", first, "and errata cannot read the checked commit: ", check.DriftUnknown},
		"no remote":           {noRemote, "", first, "and none of them is this repository, no repository", check.DriftSkipped},
		"the diff base":       {root, first, first, "applied the checked commit " + first + " (the diff base)", check.DriftPending},
		"a base not here":     {root, missing, first, "and errata cannot tell whether it is an ancestor of the checked commit " + missing + " (the diff base)", check.DriftUnknown},
	} {
		ctx := t.Context()
		if c.base != "" {
			ctx = check.WithBase(ctx, c.base)
		}
		j := reconcile(ctx, c.root, []provider.Object{tracked("api", repo, c.revision, "OutOfSync")})
		if !strings.Contains(j.state, c.state) || j.becomes != c.becomes {
			t.Errorf("%s: %q, %d; want one holding %q, %d", name, j.state, j.becomes, c.state, c.becomes)
		}
	}
}

// A reconciler that reports no repository for a source, or no source,
// may sync from this one, so its drift is unknown and never the skip; a
// source of another repository beside this one's does not hide it, and a
// failed operation for the checked commit is false before a missing
// revision is unknown. Planted breaks: judge leaving unnamed out;
// unnamed reading only an empty list; byRevision testing the revision
// before the failed operation.
func TestAReconcilerThatReportsNoRepositoryOrRevision(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	with := func(srcs ...provider.ReconcilerSource) provider.Object {
		o := tracked("api", repo, first, "OutOfSync")
		o.Reconciler.Sources = srcs
		return o
	}
	failed := tracked("api", repo, "", "OutOfSync")
	failed.Reconciler.Sources[0].Operated, failed.Reconciler.Phase = head, "Failed"
	const unnamed = "Application argocd/web reports no repository for what it syncs from, so errata cannot tell whether it applies this one"
	for name, c := range map[string]struct {
		obj     provider.Object
		state   string
		becomes check.Drift
	}{
		"no source":                 {with(), unnamed, check.DriftUnknown},
		"a source of no repository": {with(provider.ReconcilerSource{Revision: first}), unnamed, check.DriftUnknown},
		"beside another repository": {with(provider.ReconcilerSource{Repository: "https://gitlab.com/team/other.git", Revision: first}, provider.ReconcilerSource{Revision: first}), unnamed, check.DriftUnknown},
		"beside this repository":    {with(provider.ReconcilerSource{Revision: first}, provider.ReconcilerSource{Repository: repo, Revision: first}), "Application argocd/web applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)", check.DriftPending},
		"failed, no revision":       {failed, "", 0},
	} {
		j := reconcile(t.Context(), root, []provider.Object{c.obj})
		if j.state != c.state || j.state != "" && j.becomes != c.becomes {
			t.Errorf("%s: %q, %d; want %q, %d", name, j.state, j.becomes, c.state, c.becomes)
		}
	}
}

// A message names each repository without the user and password its URL
// holds, such as the job token of a CI checkout's remote, in a URL and in
// an scp-like address; an @ in the path stays. Planted break: repositories
// printing the URLs as they are.
func TestAMessageNamesNoCredential(t *testing.T) {
	for url, want := range map[string]string{
		"https://gitlab-ci-token:s3cr3t@gitlab.com/team/deploy.git": "https://gitlab.com/team/deploy.git",
		"https://user@gitlab.com/team/deploy.git":                   "https://gitlab.com/team/deploy.git",
		"ssh://git:pw@gitlab.com:22/team/deploy":                    "ssh://gitlab.com:22/team/deploy",
		"git@gitlab.com:team/deploy.git":                            "gitlab.com:team/deploy.git",
		"https://gitlab.com/team/a@b.git":                           "https://gitlab.com/team/a@b.git",
		"gitlab.com:team/a@b.git":                                   "gitlab.com:team/a@b.git",
		"gitlab.com:a@b.git":                                        "gitlab.com:a@b.git",
		"/srv/git/deploy.git":                                       "/srv/git/deploy.git",
	} {
		if got := repositories([]string{url}); got != want {
			t.Errorf("%s: %s, want %s", url, got, want)
		}
	}
}

// A shallow clone that has the revision the cluster runs and the checked
// commit, but not the history between them, cannot say the revision is a
// later or an unrelated commit, and says why instead; a git that fails
// while errata looks for the revision, as a cancelled run's does, is an
// error, which makes the drift unknown, and never a checkout without the
// commit. Planted breaks: the shallow check left out; has reading every
// failure as a missing commit.
func TestAShallowCloneAndAFailingGit(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	src, first, head := gitRepo(t, repo)
	gitIn(t, src, "branch", "old", first)
	clone := t.TempDir()
	gitIn(t, clone, "clone", "-q", "--depth", "1", "--no-single-branch", "file://"+src, ".")
	gitIn(t, clone, "remote", "set-url", "origin", repo)
	j := reconcile(t.Context(), clone, []provider.Object{tracked("api", repo, first, "OutOfSync")})
	want := "applied " + first + ", which is neither the checked commit " + head + " (HEAD) nor an ancestor of it, as far as this checkout shows: it is a shallow clone"
	if !strings.Contains(j.state, want) || j.becomes != check.DriftSkipped {
		t.Errorf("a shallow clone: %q, %d; want one holding %q, skipped", j.state, j.becomes, want)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, why, err := (repository{commit: head}).ancestor(ctx, src, first); err == nil {
		t.Errorf("a cancelled git: %v, %q, no error", ok, why)
	}
}

// A run places a revision against the checked commit once, however many
// objects of a read the reconciler applied from it, and a read repeated
// in the run asks git nothing more: one cat-file for each revision, and
// one merge-base for each the checkout has. Each revision is placed for
// itself. The git on PATH counts each call and runs the real one. Planted
// breaks: byRevision calling ancestor for each object, as before the run
// shared it; the key leaving out the revision.
func TestARunPlacesEachRevisionOnce(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, _ := gitRepo(t, repo)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >>" + calls + "\nexec " + gitPath + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	missing := strings.Repeat("ab", 20)
	objs := []provider.Object{tracked("api", repo, first, "OutOfSync"), tracked("web", repo, first, "OutOfSync"), tracked("db", repo, first, "OutOfSync"), tracked("cache", repo, missing, "OutOfSync")}
	want := map[string]check.Drift{"api": check.DriftPending, "web": check.DriftPending, "db": check.DriftPending, "cache": check.DriftSkipped}
	ctx := check.WithRun(t.Context())
	for range 2 {
		j := reconcile(ctx, root, objs)
		for name, d := range want {
			if got := j.objects["apps/v1/Deployment/prod/"+name+".json"]; got != d {
				t.Fatalf("%s: drift %d, want %d (%+v)", name, got, d, j)
			}
		}
	}
	out, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for line := range strings.Lines(string(out)) {
		for _, sub := range []string{"cat-file", "merge-base"} {
			if strings.Contains(line, " "+sub+" ") {
				count[sub]++
			}
		}
	}
	if count["cat-file"] != 2 || count["merge-base"] != 1 {
		t.Errorf("git ran %v for two reads of three objects at one revision and one at a revision the checkout lacks; want two cat-file and one merge-base\n%s", count, out)
	}
}

// A read awaits the reconciler of each object whose own drift is
// pending, alone: not an object no reconciler applies beside it (whose
// Reconciler is nil), and not an unread one, even when the read's
// furthest drift is unknown. Planted break: #338's call kept as it was,
// awaiting every object of a read whose furthest drift is pending.
func TestAReadAwaitsEachPendingObjectAlone(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, _ := gitRepo(t, repo)
	unread := deployment("db", "db:1", 1)
	unread.Reconciler = &provider.Reconciler{Kind: "Application", Namespace: "argocd", Name: "gone", Unread: "not found"}
	for name, objs := range map[string][]provider.Object{
		"beside an untracked": {tracked("api", repo, first, "OutOfSync"), deployment("web", "web:1", 1)},
		"beside an unread":    {tracked("api", repo, first, "OutOfSync"), unread},
	} {
		ctx, got := check.WithAwaits(t.Context())
		reconcile(ctx, root, objs)
		if a := got(); len(a) != 1 || a[0].Reconciler != "Application argocd/web" {
			t.Errorf("%s: awaits %v, want Application argocd/web alone", name, a)
		}
	}
}

// A reconciler that may count its last operation as one of any revision
// (provider.Reconciler.AnyRevision), as Argo CD does under
// manifest-generate-paths or for an operation that completed with no
// result, never syncs again on its own after that operation failed, or
// succeeded without self heal: its drift is unknown, where it would be
// pending, at an ancestor and once it applied the checked commit. While it
// has not compared the checked commit, its last comparison an ancestor,
// the unknown awaits it, and the read tells the check of it. An operation
// still running, none at all, one that succeeded under self heal, one of
// the checked commit, and a reconciler that does not count so, stay as
// they were. Planted breaks: the ancestor row ignoring lastCounts;
// atChecked ignoring it; lastCounts ignoring AnyRevision, the operation of
// the checked commit, Error, or self heal; counted awaiting whatever
// was compared; reconcile not awaiting a row that awaits.
func TestALastOperationThatMayCountForAnyRevision(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	app := func(applied, operated, compared, phase string, selfHeals, any bool) provider.Object {
		o := tracked("api", repo, applied, "OutOfSync")
		o.Reconciler.Sources[0].Operated, o.Reconciler.Sources[0].Compared = operated, compared
		o.Reconciler.Phase, o.Reconciler.SelfHeals, o.Reconciler.AnyRevision = phase, selfHeals, any
		return o
	}
	ancestor := "Application argocd/web applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"
	const counts = "which it may count as an operation of the checked commit and then not sync again on its own, so errata cannot tell whether it will"
	const notYet = "; it last compared "
	web := []check.Awaited{{Reconciler: "Application argocd/web", Commit: head + " (HEAD)"}}
	for name, c := range map[string]struct {
		obj     provider.Object
		state   string
		becomes check.Drift
		awaits  bool
	}{
		"failed at an ancestor":            {app(first, first, head, "Failed", true, true), ancestor + ", and its last operation, for " + first + ", failed, " + counts, check.DriftUnknown, false},
		"an error at an ancestor":          {app(first, first, head, "Error", true, true), ancestor + ", and its last operation, for " + first + ", failed, " + counts, check.DriftUnknown, false},
		"failed, not compared yet":         {app(first, first, first, "Failed", true, true), ancestor + ", and its last operation, for " + first + ", failed, " + counts + notYet + first + ", and has not compared the checked commit yet", check.DriftUnknown, true},
		"succeeded, no self heal":          {app(first, first, head, "Succeeded", false, true), ancestor + ", and its last operation, for " + first + ", succeeded, and it does not self-heal, " + counts, check.DriftUnknown, false},
		"no result, failed":                {app(first, "", head, "Failed", true, true), ancestor + ", and its last operation failed, " + counts, check.DriftUnknown, false},
		"succeeded, self heals":            {app(first, first, head, "Succeeded", true, true), ancestor, check.DriftPending, false},
		"running":                          {app(first, first, head, "Running", false, true), ancestor, check.DriftPending, false},
		"no operation":                     {app(first, "", head, "", false, true), ancestor, check.DriftPending, false},
		"failed, counts by revision":       {app(first, first, head, "Failed", true, false), ancestor, check.DriftPending, false},
		"the checked commit's, succeeded":  {app(first, head, head, "Succeeded", false, true), ancestor, check.DriftPending, false},
		"the checked commit applied":       {app(head, first, head, "Failed", true, true), "Application argocd/web applied the checked commit " + head + " (HEAD) and self-heals, and its last operation, for " + first + ", failed, " + counts, check.DriftUnknown, false},
		"the checked commit applied, kept": {app(head, head, head, "Succeeded", true, true), "Application argocd/web applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync", check.DriftPending, false},
	} {
		ctx, told := check.WithAwaits(t.Context())
		j := reconcile(ctx, root, []provider.Object{c.obj})
		if j.state != c.state || j.becomes != c.becomes || j.awaits != c.awaits {
			t.Errorf("%s: %q, %d, awaits %t; want %q, %d, awaits %t", name, j.state, j.becomes, j.awaits, c.state, c.becomes, c.awaits)
		}
		if want := c.awaits || c.becomes == check.DriftPending; slices.Equal(told(), web) != want {
			t.Errorf("%s: the read awaits %v, want it to await the Application: %t", name, told(), want)
		}
	}
}

// A read awaits its reconcilers when each of its unknown objects does, and
// not when one of them is unknown for good. Planted break: combined
// awaiting when any unknown row awaits.
func TestAReadAwaitsWhenEachUnknownObjectDoes(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, _ := gitRepo(t, repo)
	counted := tracked("api", repo, first, "OutOfSync")
	counted.Reconciler.Sources[0].Operated, counted.Reconciler.Sources[0].Compared = first, first
	counted.Reconciler.Phase, counted.Reconciler.AnyRevision = "Failed", true
	unread := tracked("web", repo, first, "OutOfSync")
	unread.Reconciler.Unread = "no permission"
	if j := reconcile(t.Context(), root, []provider.Object{counted, tracked("db", repo, first, "OutOfSync")}); !j.awaits || j.becomes != check.DriftUnknown {
		t.Errorf("beside a pending object: %+v, want unknown, awaiting", j)
	}
	if j := reconcile(t.Context(), root, []provider.Object{counted, unread}); j.awaits || j.becomes != check.DriftUnknown {
		t.Errorf("beside an unread reconciler: %+v, want unknown, awaiting no one", j)
	}
}
