package live

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
)

// deployRepo is the repository the Applications of these tests sync from.
const deployRepo = "https://gitlab.com/team/deploy.git"

// shopApp is the Application argocd/shop as a read of its orphans
// returns it first, with facts: syncing from deployRepo, the revision it
// applied, and the one it compared, automated, pruning when prunes, and
// OutOfSync, as an Application with an orphan is. Its status.resources
// lists the Deployment prod/api, which git holds, and prod/old-api, which
// requires pruning.
func shopApp(applied, compared string, prunes bool) provider.Object {
	return provider.Object{
		File: "argoproj.io/v1alpha1/Application/argocd/shop.json", APIVersion: "argoproj.io/v1alpha1", Kind: "Application", Namespace: "argocd", Name: "shop",
		Doc: map[string]any{
			"metadata": map[string]any{"name": "shop", "namespace": "argocd"},
			"spec":     map[string]any{"syncPolicy": map[string]any{"automated": map[string]any{"selfHeal": true, "prune": prunes}}},
			"status": map[string]any{"resources": []any{
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "api", "status": "Synced"},
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "old-api", "status": "OutOfSync", "requiresPruning": true},
			}},
		},
		Reconciler: &provider.Reconciler{
			Kind: "Application", Namespace: "argocd", Name: "shop",
			Sources:   []provider.ReconcilerSource{{Repository: deployRepo, Revision: applied, Compared: compared}},
			Automated: true, SelfHeals: true, Prunes: prunes, Sync: "OutOfSync", Phase: "Succeeded",
		},
	}
}

// orphan is the Deployment prod/name the Application lists as an orphan,
// with the sync options options, none for "".
func orphan(name, options string) provider.Object {
	o := deployment(name, "api:1", 1)
	if options != "" {
		o.Doc["metadata"].(map[string]any)["annotations"] = map[string]any{syncOptions: options}
	}
	return o
}

// withApp is o with its document changed by change.
func withApp(o provider.Object, change func(doc map[string]any)) provider.Object {
	change(o.Doc)
	return o
}

// policyOf is the spec.syncPolicy of doc, an Application's document.
func policyOf(doc map[string]any) map[string]any {
	return doc["spec"].(map[string]any)["syncPolicy"].(map[string]any)
}

// prunes is the entry of status.resources for the Deployment prod/name,
// which requires pruning.
func prunes(name string) map[string]any {
	return map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": name, "status": "OutOfSync", "requiresPruning": true}
}

// orphansOf runs an entry of the orphans of argocd/shop in root over a
// read that returns objs, and returns its values, the query it sent, and
// the error it failed with.
func orphansOf(t *testing.T, root string, objs ...provider.Object) ([]check.Value, provider.Query, error) {
	t.Helper()
	var q provider.Query
	x, err := Build(Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "argocd/shop"}}, fake{objs: objs, got: &q})
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(t.Context(), root)
	return vs, q, err
}

// texts are the texts of vs.
func texts(vs []check.Value) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Text
	}
	return out
}

// The orphan rows of the reconciler model's table: an orphan whose
// Application prunes is pending until it applies the checked commit, and
// once it has, pending while it self heals, which syncs again with prune,
// and false otherwise, a failed operation of the checked commit among
// them, which Argo CD never retries; one whose Application does not prune,
// or whose auto-sync never runs, is false, before or after it applied the
// checked commit: one it reports Synced, or one whose every resource
// requires pruning without allowEmpty. So is one a Prune
// option keeps, Prune=false or Prune=confirm, the first in its annotation
// or else the first in the Application's sync options, and a kept orphan
// settles the read beside one that waits on the prune, as one settled
// object settles a read. Each value names the object and why it stays, at
// its reply path. The entry reads the Application alone, asking the plugin
// for its orphans. Planted breaks: orphanState ignoring the annotation;
// keptBy ignoring the Application's options, or taking them over the
// object's; keeps leaving out confirm; reading prune off as pending;
// reading the checked commit applied as false under self heal, or as
// pending without it, or as pending after a failed operation of it; the
// applied row ahead of autoSyncHalted; autoSyncHalted ignoring
// the sync status, the resources or allowEmpty; orphanValues taking the
// last orphan's judgement; keptBy reading only the whole annotation; the
// failed row skipped before the checked commit was applied; no applied
// revision read as false.
func TestAnOrphanIsPendingUntilItsApplicationPrunesIt(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	ancestor := "Application argocd/shop applied " + first + ", an ancestor of the checked commit " + head + " (HEAD)"
	for name, c := range map[string]struct {
		app     provider.Object
		orphans []provider.Object
		texts   []string
		state   string
	}{
		"prune, before the sync": {shopApp(first, head, true), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and has not applied the checked commit"},
			ancestor},
		"prune, before the sync, its sync failed": {func() provider.Object {
			o := shopApp(first, head, true)
			o.Reconciler.Phase = "Failed"
			o.Reconciler.Sources[0].Operated = head
			return o
		}(), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and has not applied the checked commit"}, ""},
		"prune, after the sync, self heals": {shopApp(head, head, true), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and left it when it applied the checked commit"},
			"Application argocd/shop applied the checked commit " + head + " (HEAD) and self-heals, and the object is out of sync"},
		"prune, after the sync, no self heal": {func() provider.Object { o := shopApp(head, head, true); o.Reconciler.SelfHeals = false; return o }(), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and left it when it applied the checked commit"}, ""},
		"prune, after the sync, self heals, its sync failed": {func() provider.Object {
			o := shopApp(head, head, true)
			o.Reconciler.Phase = "Failed"
			o.Reconciler.Sources[0].Operated = head
			return o
		}(), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and left it when it applied the checked commit"}, ""},
		"prune, after the sync, self heals, every resource requires pruning": {withApp(shopApp(head, head, true), func(doc map[string]any) { doc["status"].(map[string]any)["resources"] = []any{prunes("old-api")} }),
			[]provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and its auto-sync does not run: every object it tracks requires pruning, and without allowEmpty it never syncs away all it tracks"}, ""},
		"prune, after the sync, self heals, reports Synced": {func() provider.Object { o := shopApp(head, head, true); o.Reconciler.Sync = "Synced"; return o }(), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and its auto-sync does not run: it reports Synced, and syncs on its own only when OutOfSync"}, ""},
		"no prune": {shopApp(first, head, false), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application does not prune"}, ""},
		"kept by its annotation": {shopApp(first, head, true), []provider.Object{orphan("old-api", "ServerSideApply=true, Prune=false"), orphan("old-web", "")},
			[]string{"Deployment prod/old-api: its annotation argocd.argoproj.io/sync-options: Prune=false keeps it", "Deployment prod/old-web: the Application prunes, and has not applied the checked commit"}, ancestor},
		"waiting on a confirmation": {shopApp(first, head, true), []provider.Object{orphan("old-api", "Prune=confirm")},
			[]string{"Deployment prod/old-api: its annotation argocd.argoproj.io/sync-options: Prune=confirm keeps it"}, ""},
		"the Application's Prune=false": {withApp(shopApp(first, head, true), func(doc map[string]any) { policyOf(doc)["syncOptions"] = []any{"CreateNamespace=true", "Prune=false"} }),
			[]provider.Object{orphan("old-api", "")}, []string{"Deployment prod/old-api: the Application's sync option Prune=false keeps it"}, ""},
		"the Application's Prune=confirm": {withApp(shopApp(first, head, true), func(doc map[string]any) { policyOf(doc)["syncOptions"] = []any{"Prune=confirm", "Prune=true"} }),
			[]provider.Object{orphan("old-api", "")}, []string{"Deployment prod/old-api: the Application's sync option Prune=confirm keeps it"}, ""},
		"the object's Prune=true over the Application's": {withApp(shopApp(first, head, true), func(doc map[string]any) { policyOf(doc)["syncOptions"] = []any{"Prune=false"} }),
			[]provider.Object{orphan("old-api", "Prune=true, Prune=false")}, []string{"Deployment prod/old-api: the Application prunes, and has not applied the checked commit"}, ancestor},
		"the Application's Prune=true": {withApp(shopApp(first, head, true), func(doc map[string]any) { policyOf(doc)["syncOptions"] = []any{"Prune=true"} }),
			[]provider.Object{orphan("old-api", "")}, []string{"Deployment prod/old-api: the Application prunes, and has not applied the checked commit"}, ancestor},
		"reports Synced": {func() provider.Object { o := shopApp(first, head, true); o.Reconciler.Sync = "Synced"; return o }(), []provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and its auto-sync does not run: it reports Synced, and syncs on its own only when OutOfSync"}, ""},
		"every resource requires pruning": {withApp(shopApp(first, head, true), func(doc map[string]any) { doc["status"].(map[string]any)["resources"] = []any{prunes("old-api")} }),
			[]provider.Object{orphan("old-api", "")},
			[]string{"Deployment prod/old-api: the Application prunes, and its auto-sync does not run: every object it tracks requires pruning, and without allowEmpty it never syncs away all it tracks"}, ""},
		"every resource requires pruning, allowEmpty": {withApp(shopApp(first, head, true), func(doc map[string]any) {
			doc["status"].(map[string]any)["resources"] = []any{prunes("old-api")}
			policyOf(doc)["automated"].(map[string]any)["allowEmpty"] = true
		}), []provider.Object{orphan("old-api", "")}, []string{"Deployment prod/old-api: the Application prunes, and has not applied the checked commit"}, ancestor},
	} {
		vs, q, err := orphansOf(t, root, append([]provider.Object{c.app}, c.orphans...)...)
		var u *check.Unsettled
		if errors.As(err, &u) {
			vs = u.Values
		}
		switch {
		case c.state == "" && err != nil:
			t.Errorf("%s: %v, want the values as they are", name, err)
		case c.state != "" && (u == nil || u.State != c.state || u.Becomes != check.DriftPending):
			t.Errorf("%s: %v, want pending on %q", name, err, c.state)
		case strings.Join(texts(vs), "\n") != strings.Join(c.texts, "\n"):
			t.Errorf("%s: values\n%v\nwant\n%v", name, texts(vs), c.texts)
		}
		if len(vs) > 0 && (vs[0].At.File != "apps/v1/Deployment/prod/old-api.json" || !vs[0].At.Missing) {
			t.Errorf("%s: the value is at %+v, want the orphan's reply path", name, vs[0].At)
		}
		if want := (provider.Query{APIVersion: "argoproj.io/v1alpha1", Kind: "Application", Namespace: "argocd", Name: "shop", Orphans: true, MaxBytes: q.MaxBytes}); q != want || q.MaxBytes < 1 {
			t.Errorf("%s: the query %+v, want %+v", name, q, want)
		}
	}
	_, _, err := orphansOf(t, root, shopApp("", head, true), orphan("old-api", ""))
	var u *check.Unsettled
	state := "Application argocd/shop reports no revision it applied from this repository, so errata cannot place it against the checked commit " + head + " (HEAD)"
	if !errors.As(err, &u) || u.State != state || u.Becomes != check.DriftUnknown || strings.Join(texts(u.Values), "\n") != "Deployment prod/old-api: the Application prunes, and has not applied the checked commit" {
		t.Errorf("no applied revision: %v, want unknown on %q", err, state)
	}
}

// An orphan a Prune option keeps stays an erratum beside one its
// Application will prune: the read is settled in part, and sets aside the
// other orphan's value alone, by its file, as a read of several objects
// does. Planted break: orphanValues settling the whole read when one
// orphan is kept.
func TestAKeptOrphanSetsAsideOnlyTheOthers(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	_, _, err := orphansOf(t, root, shopApp(first, head, true), orphan("old-api", "Prune=false"), orphan("old-web", ""))
	var u *check.Unsettled
	want := map[string]check.Drift{"apps/v1/Deployment/prod/old-web.json": check.DriftPending}
	if !errors.As(err, &u) || !u.Settled || !maps.Equal(u.Objects, want) {
		t.Errorf("%+v, want settled in part, setting aside %v", err, want)
	}
}

// An Application that compared the checked commit and lists no orphan is
// no value: the rule's allow_empty decides. Planted break: comparedChecked
// refusing the checked commit.
func TestAnApplicationThatComparedTheCheckedCommitWithNoOrphans(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	vs, _, err := orphansOf(t, root, shopApp(first, head, true))
	if err != nil || len(vs) != 0 {
		t.Errorf("%v, %v; want no value", vs, err)
	}
}

// A list of orphans errata cannot place against the checked commit is
// never read as the checked commit's, with or without orphans, since a list
// of another commit may lack an orphan of this one and no value would pass
// the rule: an Application that compared an ancestor, which Argo CD has
// not compared yet, that names no revision it compared or no repository,
// whose comparison did not finish, or that the plugin names no facts of,
// as one of protocol 2 does, or names those of another Application, makes
// the rule unknown; one that compared a
// commit this checkout lacks, or that syncs from another repository, skips
// it. Planted breaks: comparedChecked taking the applied revision; reading
// an ancestor compared as the checked commit; factsOf passing a sync of
// Unknown, or facts of another Application; listed passing a reconciler
// of nil.
func TestAListOfAnotherCommitIsNeverNoOrphans(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	absent := strings.Repeat("9", 40)
	with := func(o provider.Object, change func(r *provider.Reconciler)) provider.Object {
		r := *o.Reconciler
		r.Sources = append([]provider.ReconcilerSource(nil), r.Sources...)
		change(&r)
		o.Reconciler = &r
		return o
	}
	for name, c := range map[string]struct {
		app     provider.Object
		unknown string
		gap     string
		awaits  bool
	}{
		"compared an ancestor": {app: shopApp(head, first, true), unknown: "last compared " + first + ", an ancestor of the checked commit " + head + " (HEAD)", awaits: true},
		"no revision compared": {app: shopApp(head, "", true), unknown: "reports no revision it compared from this repository"},
		"no repository": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Sources[0].Repository = "" }),
			unknown: "reports no repository for what it syncs from"},
		"comparison failed": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Sync = "Unknown" }),
			unknown: `reports the sync status "Unknown", neither Synced nor OutOfSync`},
		"no sync status": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Sync = "" }), unknown: `reports the sync status ""`},
		"unread": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Unread = "no permission" }),
			unknown: "Application argocd/shop cannot be read: no permission"},
		"no facts": {app: func() provider.Object { o := shopApp(head, head, true); o.Reconciler = nil; return o }(),
			unknown: "the read names no facts of Application argocd/shop"},
		"facts of another Application": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Name = "root" }),
			unknown: "the read names the facts of Application argocd/root for Application argocd/shop"},
		"facts of another namespace": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Namespace = "apps" }),
			unknown: "the read names the facts of Application apps/shop"},
		"facts of another kind": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Kind = "Kustomization" }),
			unknown: "the read names the facts of Kustomization argocd/shop"},
		"compared a commit the checkout lacks": {app: shopApp(head, absent, true), gap: "compared " + absent + ", which is neither the checked commit"},
		"another repository": {app: with(shopApp(head, head, true), func(r *provider.Reconciler) { r.Sources[0].Repository = "https://gitlab.com/team/other.git" }),
			gap: "syncs from https://gitlab.com/team/other.git, and none of them is this repository"},
	} {
		for _, objs := range [][]provider.Object{{c.app}, {c.app, orphan("old-api", "")}} {
			_, _, err := orphansOf(t, root, objs...)
			var gap *check.Unreached
			var u *check.Unsettled
			switch {
			case err == nil || errors.As(err, &u):
				t.Errorf("%s, %d orphans: %v, want the rule unknown or skipped whatever the values", name, len(objs)-1, err)
			case c.gap != "" && (!errors.As(err, &gap) || !strings.Contains(gap.Gap, c.gap)):
				t.Errorf("%s: %v, want the skip %q", name, err, c.gap)
			case c.unknown != "" && (errors.As(err, &gap) || !strings.Contains(err.Error(), c.unknown)):
				t.Errorf("%s: %v, want unknown on %q", name, err, c.unknown)
			}
			var a *check.Awaiting
			if errors.As(err, &a) != c.awaits || c.awaits && a.Awaited != (check.Awaited{Reconciler: "Application argocd/shop", Commit: head + " (HEAD)"}) {
				t.Errorf("%s: %v awaits %+v, want it to await the Application: %t", name, err, a, c.awaits)
			}
		}
	}
}

// An orphan of an Application that may count its last operation as one of
// any revision is unknown where it would be pending: Argo CD never syncs
// again on its own after an operation of an ancestor that failed, or
// that succeeded without self heal, and errata cannot tell whether it
// counts it so. Its list is of the checked commit, so the unknown awaits
// no one. Under self heal, or after an operation of the checked commit,
// it stays pending. Planted break: orphanState judging the orphan past
// byRevision's rows.
func TestAnOrphanOfAnApplicationThatMayCountAnyRevision(t *testing.T) {
	root, first, head := gitRepo(t, deployRepo)
	app := func(operated, phase string, selfHeals bool) provider.Object {
		o := shopApp(first, head, true)
		o.Reconciler.AnyRevision, o.Reconciler.Phase, o.Reconciler.SelfHeals = true, phase, selfHeals
		o.Reconciler.Sources[0].Operated = operated
		return o
	}
	for name, c := range map[string]struct {
		app     provider.Object
		becomes check.Drift
	}{
		"failed at an ancestor":           {app(first, "Failed", true), check.DriftUnknown},
		"succeeded, no self heal":         {app(first, "Succeeded", false), check.DriftUnknown},
		"succeeded, self heals":           {app(first, "Succeeded", true), check.DriftPending},
		"the checked commit's, succeeded": {app(head, "Succeeded", false), check.DriftPending},
	} {
		_, _, err := orphansOf(t, root, c.app, orphan("old-api", ""))
		var u *check.Unsettled
		if !errors.As(err, &u) || u.Becomes != c.becomes || u.Awaits {
			t.Errorf("%s: %+v, want the orphan set aside at %d, awaiting no one", name, err, c.becomes)
		}
	}
}

// An entry of a Flux reconciler skips the rule with a gap that says Flux
// keeps no list of its orphans, and reads nothing. Planted break: the
// Flux entry reading the provider.
func TestAFluxEntryIsSkipped(t *testing.T) {
	for _, o := range []Orphans{{Kustomization: "flux-system/apps"}, {HelmRelease: "prod/web"}} {
		var q provider.Query
		x, err := Build(Spec{Provider: Kubernetes, Orphans: &o}, fake{err: errors.New("read"), got: &q})
		if err != nil {
			t.Fatal(err)
		}
		_, err = x.Extract(t.Context(), t.TempDir())
		var gap *check.Unreached
		if !errors.As(err, &gap) || !strings.Contains(gap.Gap, "is Flux's") || q.Kind != "" {
			t.Errorf("%+v: %v, query %+v; want the skip without a read", o, err, q)
		}
	}
}

// An entry with orphans names one reconciler, an Application as
// <namespace>/<name>, and selects nothing else. Planted breaks: the
// object let through beside orphans; two reconcilers let through; an
// application of no namespace let through.
func TestAnOrphansEntryIsRefused(t *testing.T) {
	app := &Orphans{Application: "argocd/shop"}
	for name, c := range map[string]struct {
		s    Spec
		want string
	}{
		"path":      {Spec{Provider: Kubernetes, Orphans: app, Path: "spec"}, "leave out object, path, container, port, volume and pinned"},
		"object":    {Spec{Provider: Kubernetes, Orphans: app, Object: json.RawMessage(`{"kind":"Deployment"}`)}, "leave out object"},
		"two":       {Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "argocd/shop", Kustomization: "flux-system/apps"}}, "orphans names one reconciler"},
		"none":      {Spec{Provider: Kubernetes, Orphans: &Orphans{}}, "orphans names one reconciler"},
		"bare name": {Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "shop"}}, `orphans.application is "shop"`},
		"three":     {Spec{Provider: Kubernetes, Orphans: &Orphans{Application: "a/b/c"}}, `orphans.application is "a/b/c"`},
	} {
		if _, err := Build(c.s, fake{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
