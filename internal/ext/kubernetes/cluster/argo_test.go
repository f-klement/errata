package cluster

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// applications are Argo CD's Applications, as its CRD serves them.
var applications = clustertest.Resource{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application", Plural: "applications", Namespaced: true}

// The commits the Applications of these tests applied, last operated on,
// applied before and compared with at the last refresh.
const (
	applied  = "1111111111111111111111111111111111111111"
	operated = "2222222222222222222222222222222222222222"
	charted  = "3333333333333333333333333333333333333333"
	before   = "4444444444444444444444444444444444444444"
	compared = "5555555555555555555555555555555555555555"
)

// trackedDeployment is a Deployment in prod named name, with annotations and labels.
func trackedDeployment(name string, annotations, labels map[string]any) map[string]any {
	o := obj("prod", name, map[string]any{"spec": map[string]any{"replicas": 3}})
	meta := o["metadata"].(map[string]any)
	if annotations != nil {
		meta["annotations"] = annotations
	}
	if labels != nil {
		meta["labels"] = labels
	}
	return o
}

// guestbook is an Application in argocd as Argo CD v3 writes one of a
// source: automated with prune and selfHeal, refreshed to compared, with
// a history of two syncs whose newest applied applied, the StatefulSet
// prod/api Synced and the Deployment prod/api OutOfSync in its resources,
// and a last operation that succeeded for operated.
func guestbook() map[string]any {
	return obj("argocd", "guestbook", map[string]any{
		"spec": map[string]any{
			"project":     "default",
			"source":      map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "guestbook", "targetRevision": "HEAD"},
			"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": "prod"},
			"syncPolicy":  map[string]any{"automated": map[string]any{"prune": true, "selfHeal": true}},
		},
		"status": map[string]any{
			"sync": map[string]any{"status": "OutOfSync", "revision": compared, "comparedTo": map[string]any{"source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git"}}},
			"history": []any{
				map[string]any{"id": int64(1), "source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "guestbook", "targetRevision": "HEAD"}, "revision": before, "deployedAt": "2026-12-01T10:00:00Z"},
				map[string]any{"id": int64(2), "source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "guestbook", "targetRevision": "HEAD"}, "revision": applied, "deployedAt": "2026-12-02T10:00:00Z"},
			},
			"resources": []any{
				map[string]any{"group": "apps", "version": "v1", "kind": "StatefulSet", "namespace": "prod", "name": "api", "status": "Synced"},
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "api", "status": "OutOfSync", "health": map[string]any{"status": "Healthy"}},
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "web", "status": "Synced"},
			},
			"operationState": map[string]any{
				"phase":      "Succeeded",
				"operation":  map[string]any{"sync": map[string]any{"revision": operated}},
				"syncResult": map[string]any{"revision": operated, "source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "guestbook", "targetRevision": "HEAD"}},
			},
		},
	})
}

// web is an Application in team of two sources, a chart and the values
// repository, as Argo CD v3 writes one, with automated sync turned off by
// enabled: false, a history whose newest sync applied applied, and a last
// operation that failed.
func web() map[string]any {
	return obj("team", "web", map[string]any{
		"spec": map[string]any{
			"sources":    webSources(),
			"syncPolicy": map[string]any{"automated": map[string]any{"enabled": false, "selfHeal": true}},
		},
		"status": map[string]any{
			"sync": map[string]any{"status": "Synced", "revisions": []any{"1.2.0", compared}, "comparedTo": map[string]any{"sources": webSources()}},
			"history": []any{
				map[string]any{"id": int64(3), "revisions": []any{"1.1.0", before}, "sources": webSources()},
				map[string]any{"id": int64(4), "revisions": []any{"1.2.0", applied}, "sources": webSources()},
			},
			"resources": []any{map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "api", "status": "Synced"}},
			"operationState": map[string]any{
				"phase":      "Failed",
				"syncResult": map[string]any{"revisions": []any{"1.2.0", charted}, "sources": webSources()},
			},
		},
	})
}

// webSources are web's sources, a chart and the values repository, which
// Argo CD copies into each record of a sync or a comparison.
func webSources() []any {
	return []any{
		map[string]any{"repoURL": "https://charts.example.com", "chart": "web", "targetRevision": "1.2.0"},
		map[string]any{"repoURL": "git@gitlab.com:team/deploy.git", "targetRevision": "main", "ref": "values"},
	}
}

// argoFleet is a server with deployments, Applications, and objs, reached
// through KUBECONFIG; with no Application kind when withArgo is false.
func argoFleet(t *testing.T, withArgo bool, apps []map[string]any, objs ...map[string]any) *clustertest.Server {
	t.Helper()
	resources := []clustertest.Resource{clustertest.Deployments}
	if withArgo {
		resources = append(resources, applications)
	}
	s := clustertest.New(t, resources...)
	for _, a := range apps {
		s.Add(applications, a)
	}
	for _, o := range objs {
		s.Add(clustertest.Deployments, o)
	}
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return s
}

// reconcilersOf reads the Deployment prod/api and returns the reply's
// reconcilers, failing on a reply that holds no files.
func reconcilersOf(t *testing.T) []wire.Reconciler {
	t.Helper()
	r := readOf(t, `{"kind":"Deployment","namespace":"prod","name":"api"}`, 1<<20)
	if r.Files == nil {
		t.Fatalf("read api: %v", paths(r))
	}
	return r.Reconcilers
}

// The plugin reads the reconciler of an object Argo CD tracks by its
// annotation, as v3 does by default, from the Application the annotation
// names: a name alone is found in whatever namespace holds it. The facts
// are the Application's source, the revision its newest completed sync
// applied and the one its last operation ran for, its automated sync, and
// the object's own sync status among its resources, the entry of its
// kind beside a StatefulSet of its group and name, and the revision it
// last compared, status.sync's. Planted breaks: the operation's
// revision taken from status.sync; the applied revision taken from
// status.sync; the oldest entry of the history taken; syncOf ignoring the
// kind.
func TestTheAnnotationNamesTheApplication(t *testing.T) {
	ann := map[string]any{trackingAnnotation: "guestbook:apps/Deployment:prod/api"}
	argoFleet(t, true, []map[string]any{guestbook()}, trackedDeployment("api", ann, nil))
	want := []wire.Reconciler{{
		File: "apps/v1/Deployment/prod/api.json", Kind: "Application", Namespace: "argocd", Name: "guestbook",
		Sources:   []wire.ReconcilerSource{{Repository: "https://gitlab.com/team/deploy.git", Revision: applied, Operated: operated, Compared: compared}},
		Automated: true, SelfHeal: true, Prune: true, Sync: "OutOfSync", Phase: "Succeeded", AnyRevision: new(false),
	}}
	if got := reconcilersOf(t); !reflect.DeepEqual(got, want) {
		t.Errorf("reconcilers\n%+v\nwant\n%+v", got, want)
	}
}

// The plugin reads the reconciler of an object Argo CD tracks by its
// label, as v2 did by default, of an Application in another namespace than
// Argo CD's, <namespace>_<name>, which another Application of its name
// beside it does not hide, of two sources, each with its own revisions;
// enabled: false turns automated sync off whatever selfHeal says.
// Planted breaks: the label's namespace dropped; the revisions of sources
// read from the history's revision; enabled ignored; selfHeal read as
// prune.
func TestTheLabelNamesTheApplication(t *testing.T) {
	argoFleet(t, true, []map[string]any{web(), obj("argocd", "web", nil)}, trackedDeployment("api", nil, map[string]any{instanceLabel: "team_web"}))
	want := []wire.Reconciler{{
		File: "apps/v1/Deployment/prod/api.json", Kind: "Application", Namespace: "team", Name: "web",
		Sources: []wire.ReconcilerSource{
			{Repository: "https://charts.example.com", Revision: "1.2.0", Operated: "1.2.0", Compared: "1.2.0"},
			{Repository: "git@gitlab.com:team/deploy.git", Revision: applied, Operated: charted, Compared: compared},
		},
		SelfHeal: true, Sync: "Synced", Phase: "Failed", AnyRevision: new(false),
	}}
	if got := reconcilersOf(t); !reflect.DeepEqual(got, want) {
		t.Errorf("reconcilers\n%+v\nwant\n%+v", got, want)
	}
}

// An Application whose newest history entry gives a source no revision
// applied it at its last operation's revision when that operation
// succeeded as a sync of every resource and no dry run, since it completed
// a sync, and at none otherwise: the history is empty under
// revisionHistoryLimit 0 and before the first sync, and an entry written
// for sources gives no revision to the one source the spec now holds.
// Planted breaks: appliedAt without the operation; appliedAt taking the
// operation whatever its phase; a dry run, a sync of some resources, or a
// dryRun or resources of another shape read as a whole sync; a false
// dryRun or an empty list read as no whole sync.
func TestAnApplicationWithNoHistoryOfTheSource(t *testing.T) {
	status := func(app map[string]any) map[string]any { return app["status"].(map[string]any) }
	op := func(app map[string]any) map[string]any { return status(app)["operationState"].(map[string]any) }
	sync := func(app map[string]any) map[string]any {
		return op(app)["operation"].(map[string]any)["sync"].(map[string]any)
	}
	for name, c := range map[string]struct {
		change  func(app map[string]any)
		applied string
	}{
		"empty history, operation Succeeded": {func(app map[string]any) { delete(status(app), "history") }, operated},
		"empty history, operation Failed": {func(app map[string]any) {
			delete(status(app), "history")
			op(app)["phase"] = "Failed"
		}, ""},
		"empty history, operation Running": {func(app map[string]any) {
			status(app)["history"] = []any{}
			op(app)["phase"] = "Running"
		}, ""},
		"empty history, no operation": {func(app map[string]any) {
			delete(status(app), "history")
			delete(status(app), "operationState")
		}, ""},
		"an entry of sources": {func(app map[string]any) {
			status(app)["history"] = []any{map[string]any{"id": int64(5), "revisions": []any{before}}}
		}, operated},
		"a revision of no string": {func(app map[string]any) {
			status(app)["history"] = []any{map[string]any{"id": int64(5), "revision": int64(7)}}
		}, operated},
		"empty history, a dry run Succeeded": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["dryRun"] = true
		}, ""},
		"empty history, a dry run false": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["dryRun"] = false
		}, operated},
		"empty history, a dry run of no bool": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["dryRun"] = "true"
		}, ""},
		"empty history, a sync of some resources Succeeded": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["resources"] = []any{map[string]any{"group": "apps", "kind": "Deployment", "name": "api"}}
		}, ""},
		"empty history, an empty list of resources": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["resources"] = []any{}
		}, operated},
		"empty history, resources of no list": {func(app map[string]any) {
			delete(status(app), "history")
			sync(app)["resources"] = "api"
		}, ""},
		"empty history, an operation of no sync": {func(app map[string]any) {
			delete(status(app), "history")
			delete(op(app), "operation")
		}, ""},
	} {
		app := guestbook()
		c.change(app)
		var rc wire.Reconciler
		facts(&rc, app)
		if len(rc.Sources) != 1 || rc.Sources[0].Revision != c.applied {
			t.Errorf("%s: sources %+v, want one that applied %q", name, rc.Sources, c.applied)
		}
	}
}

// The plugin reports that an Application's auto-sync may count its last
// operation as one of any revision where Argo CD v3.7.0 does: under the
// annotation manifest-generate-paths with a path, and after an operation
// that completed, Succeeded, Failed or Error, with no syncResult, or one of
// a shape Argo CD never writes. An empty annotation, which Argo CD does
// not read, an operation still running, and none at all report nothing.
// Planted breaks: anyRevision reading an empty annotation; anyRevision
// ignoring the annotation; a missing syncResult taken whatever the phase;
// Error left out; a syncResult of the wrong shape read as one.
func TestAnApplicationThatMayCountAnyRevision(t *testing.T) {
	status := func(app map[string]any) map[string]any { return app["status"].(map[string]any) }
	op := func(app map[string]any) map[string]any { return status(app)["operationState"].(map[string]any) }
	annotate := func(value string) func(map[string]any) {
		return func(app map[string]any) {
			app["metadata"].(map[string]any)["annotations"] = map[string]any{generatePaths: value}
		}
	}
	unresulted := func(phase string) func(map[string]any) {
		return func(app map[string]any) {
			delete(op(app), "syncResult")
			op(app)["phase"] = phase
		}
	}
	for name, c := range map[string]struct {
		change func(app map[string]any)
		want   bool
	}{
		"as it is":                 {func(map[string]any) {}, false},
		"the annotation":           {annotate("."), true},
		"the annotation, empty":    {annotate(""), false},
		"no syncResult, Succeeded": {unresulted("Succeeded"), true},
		"no syncResult, Failed":    {unresulted("Failed"), true},
		"no syncResult, Error":     {unresulted("Error"), true},
		"no syncResult, Running":   {unresulted("Running"), false},
		"a syncResult of no map":   {func(app map[string]any) { op(app)["syncResult"] = "done" }, true},
		"no operation at all":      {func(app map[string]any) { delete(status(app), "operationState") }, false},
		"an empty syncResult":      {func(app map[string]any) { op(app)["syncResult"] = map[string]any{} }, false},
	} {
		app := guestbook()
		c.change(app)
		var rc wire.Reconciler
		facts(&rc, app)
		if rc.AnyRevision == nil || *rc.AnyRevision != c.want {
			t.Errorf("%s: any_revision %v, want %t", name, rc.AnyRevision, c.want)
		}
	}
}

// A history entry that records its sources pairs its revisions with
// them, not with the spec's, which may have changed since that sync, and
// so does an entry of one source. Planted breaks: sourcesOf taking the
// spec's; sourceOf taking the spec's first.
func TestAHistoryEntryNamesItsOwnSources(t *testing.T) {
	app := guestbook()
	app["spec"].(map[string]any)["sources"] = []any{map[string]any{"repoURL": "https://gitlab.com/team/deploy.git"}}
	app["status"].(map[string]any)["history"] = []any{map[string]any{"id": int64(5), "revisions": []any{"1.0.0", applied}, "sources": []any{
		map[string]any{"repoURL": "https://charts.example.com"}, map[string]any{"repoURL": "https://gitlab.com/team/deploy.git"},
	}}}
	var rc wire.Reconciler
	facts(&rc, app)
	if len(rc.Sources) != 2 || rc.Sources[1].Repository != "https://gitlab.com/team/deploy.git" || rc.Sources[1].Revision != applied {
		t.Errorf("sources %+v, want deploy.git's to have applied %q", rc.Sources, applied)
	}
	app["spec"].(map[string]any)["sources"] = []any{map[string]any{"repoURL": "https://charts.example.com"}, map[string]any{"repoURL": "https://gitlab.com/team/values.git"}}
	app["status"].(map[string]any)["history"] = []any{map[string]any{"id": int64(5), "revisions": []any{"1.0.0"}, "sources": []any{map[string]any{"repoURL": "https://charts.example.com"}}}}
	rc = wire.Reconciler{}
	facts(&rc, app)
	if len(rc.Sources) != 2 || rc.Sources[1].Repository != "https://gitlab.com/team/values.git" || rc.Sources[1].Revision != "" {
		t.Errorf("sources %+v, want values.git, added since the sync, with no revision", rc.Sources)
	}
	app = guestbook()
	app["spec"].(map[string]any)["source"] = map[string]any{"repoURL": "https://gitlab.com/team/moved.git"}
	rc = wire.Reconciler{}
	facts(&rc, app)
	if len(rc.Sources) != 1 || rc.Sources[0].Repository != "https://gitlab.com/team/deploy.git" || rc.Sources[0].Revision != applied {
		t.Errorf("sources %+v, want the entry's deploy.git at %q, not the spec's moved.git", rc.Sources, applied)
	}
}

// An object whose marks name no Application the plugin can read: the
// annotation's is a reconciler it cannot read, which says why; the label
// is Helm's too, so one it names that the cluster lacks is none, while
// one it may not read is unread. An annotation copied from another object
// names nothing, and the label is read instead. Planted breaks:
// reconcilerOf dropping an absent annotated app; keeping an absent
// labelled one; annotated ignoring the object the annotation names.
func TestAnObjectsApplicationTheReadCannotFind(t *testing.T) {
	gone := map[string]any{trackingAnnotation: "gone:apps/Deployment:prod/api"}
	copied := map[string]any{trackingAnnotation: "guestbook:apps/Deployment:prod/other"}
	helm := map[string]any{instanceLabel: "release"}
	for _, c := range []struct {
		name     string
		withArgo bool
		obj      map[string]any
		forbid   string
		want     string
	}{
		{"annotation, gone", true, trackedDeployment("api", gone, nil), "", "Application gone: the cluster at "},
		{"annotation, no Argo CD", false, trackedDeployment("api", gone, nil), "", "Application gone: the cluster at "},
		{"label, gone", true, trackedDeployment("api", nil, helm), "", ""},
		{"label, no Argo CD", false, trackedDeployment("api", nil, helm), "", ""},
		{"label, forbidden", true, trackedDeployment("api", nil, helm), "/apis/argoproj.io/v1alpha1/applications", "Application release: no permission to read it"},
		{"copied annotation", true, trackedDeployment("api", copied, nil), "", ""},
		{"copied annotation, label", true, trackedDeployment("api", copied, map[string]any{instanceLabel: "guestbook"}), "", "Application guestbook: "},
		{"no marks", true, trackedDeployment("api", nil, nil), "", ""},
	} {
		s := argoFleet(t, c.withArgo, []map[string]any{guestbook()}, c.obj)
		if c.forbid != "" {
			s.FailPath(c.forbid, http.StatusForbidden)
		}
		got := reconcilersOf(t)
		said := make([]string, len(got))
		for i, rc := range got {
			said[i] = rc.Kind + " " + rc.Name + ": " + rc.Unread
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: reconcilers %+v, want none", c.name, got)
		case c.want != "" && (len(got) != 1 || !strings.HasPrefix(said[0], c.want)):
			t.Errorf("%s: reconcilers %q, want one starting %q", c.name, said, c.want)
		}
	}
}

// Each Application is read once for a read of the objects it applies,
// each object takes its own sync status from its resources, and one they
// do not list has none. Planted breaks: reconcilerOf reading the
// Application for each object; every object given one status.
func TestAnApplicationIsReadOnceARead(t *testing.T) {
	ann := func(name string) map[string]any {
		return map[string]any{trackingAnnotation: "argocd_guestbook:apps/Deployment:prod/" + name}
	}
	s := argoFleet(t, true, []map[string]any{guestbook()}, trackedDeployment("api", ann("api"), nil), trackedDeployment("web", ann("web"), nil), trackedDeployment("db", ann("db"), nil))
	r := readOf(t, `{"kind":"Deployment","namespace":"prod"}`, 1<<20)
	sync := map[string]string{}
	for _, rc := range r.Reconcilers {
		sync[rc.File] = rc.Sync
	}
	want := map[string]string{"apps/v1/Deployment/prod/api.json": "OutOfSync", "apps/v1/Deployment/prod/web.json": "Synced", "apps/v1/Deployment/prod/db.json": ""}
	if !reflect.DeepEqual(sync, want) {
		t.Errorf("sync %v, want %v", sync, want)
	}
	n := 0
	for _, req := range s.Requests() {
		if strings.Contains(req, "/applications") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d reads of Applications, want 1: %v", n, s.Requests())
	}
}

// The reconcilers count toward max_bytes with the files, as errata counts
// them, so a reply errata would refuse is the plugin's error. Planted
// break: fits leaving the reconcilers out.
func TestTheReconcilersCountTowardMaxBytes(t *testing.T) {
	ann := map[string]any{trackingAnnotation: "guestbook:apps/Deployment:prod/api"}
	argoFleet(t, true, []map[string]any{guestbook()}, trackedDeployment("api", ann, nil))
	r := readOf(t, `{"kind":"Deployment","namespace":"prod","name":"api"}`, 1<<20)
	data, _ := json.Marshal(r.Reconcilers)
	cost := int64(len(r.Files[0].Path)+len(r.Files[0].Data)) + reconcilersMember + int64(len(data))
	if r := readOf(t, `{"kind":"Deployment","namespace":"prod","name":"api"}`, cost); r.Files == nil {
		t.Errorf("a reply of %d bytes at max_bytes %d: %v", cost, cost, paths(r))
	}
	if r := readOf(t, `{"kind":"Deployment","namespace":"prod","name":"api"}`, cost-1); r.Error == nil || !strings.Contains(*r.Error, "the live objects and their reconcilers come to more than max_bytes") {
		t.Errorf("a reply a byte past max_bytes: %v", paths(r))
	}
}

// lister is an Application in namespace ns named web that lists the
// Deployments prod/<each of deployments> among its resources, Synced,
// applied at applied.
func lister(ns string, deployments ...string) map[string]any {
	resources := make([]any, len(deployments))
	for i, d := range deployments {
		resources[i] = map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": d, "status": "Synced"}
	}
	return obj(ns, "web", map[string]any{
		"spec": map[string]any{"source": map[string]any{"repoURL": "https://gitlab.com/" + ns + "/deploy.git"}},
		"status": map[string]any{
			"history":   []any{map[string]any{"id": int64(1), "revision": applied}},
			"resources": resources,
		},
	})
}

// An Application counts as an object's reconciler only when it lists the
// object among its resources, so a Helm release whose label names an
// Application that deploys elsewhere has none. Of two Applications of
// the bare name a mark names, the one that lists the object is its
// reconciler, by the label or the annotation; when both list it, or
// neither does for the annotation, the plugin cannot tell which, and says
// so. Planted breaks: the label's Application taken whether it lists the
// object or not; the first of two Applications of one name taken.
func TestAnApplicationCountsWhenItListsTheObject(t *testing.T) {
	label := map[string]any{instanceLabel: "web"}
	ann := map[string]any{trackingAnnotation: "web:apps/Deployment:prod/api"}
	for _, c := range []struct {
		name string
		apps []map[string]any
		obj  map[string]any
		want string
	}{
		{"label, not listed", []map[string]any{lister("argocd", "other")}, trackedDeployment("api", nil, label), ""},
		{"label, listed", []map[string]any{lister("argocd", "api")}, trackedDeployment("api", nil, label), "argocd/web: Synced"},
		{"label, two, the second lists it", []map[string]any{lister("argocd", "other"), lister("team", "api")}, trackedDeployment("api", nil, label), "team/web: Synced"},
		{"label, two, the first lists it", []map[string]any{lister("argocd", "api"), lister("team", "other")}, trackedDeployment("api", nil, label), "argocd/web: Synced"},
		{"label, two, neither lists it", []map[string]any{lister("argocd"), lister("team")}, trackedDeployment("api", nil, label), ""},
		{"label, two, both list it", []map[string]any{lister("argocd", "api"), lister("team", "api")}, trackedDeployment("api", nil, label),
			"/web: unread 2 Applications are named web, in the namespaces argocd, team, and 2 of them list the object"},
		{"annotation, two, the second lists it", []map[string]any{lister("argocd"), lister("team", "api")}, trackedDeployment("api", ann, nil), "team/web: Synced"},
		{"annotation, not listed", []map[string]any{lister("argocd")}, trackedDeployment("api", ann, nil), "argocd/web: "},
		{"annotation, two, neither lists it", []map[string]any{lister("argocd"), lister("team")}, trackedDeployment("api", ann, nil),
			"/web: unread 2 Applications are named web, in the namespaces argocd, team, and 0 of them list the object"},
	} {
		argoFleet(t, true, c.apps, c.obj)
		got := reconcilersOf(t)
		said := make([]string, len(got))
		for i, rc := range got {
			said[i] = rc.Namespace + "/" + rc.Name + ": " + rc.Sync
			if rc.Unread != "" {
				said[i] = rc.Namespace + "/" + rc.Name + ": unread " + rc.Unread
			}
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: reconcilers %q, want none", c.name, said)
		case c.want != "" && (len(got) != 1 || said[0] != c.want):
			t.Errorf("%s: reconcilers %q, want %q", c.name, said, c.want)
		}
	}
}

// A read in protocol 2, from an errata that offers no protocol 4, names no
// reconciler and reads no Application: that errata would refuse the
// member. Planted break: read naming the reconcilers in every protocol.
func TestAReadInProtocol2NamesNoReconciler(t *testing.T) {
	ann := map[string]any{trackingAnnotation: "guestbook:apps/Deployment:prod/api"}
	s := argoFleet(t, true, []map[string]any{guestbook()}, trackedDeployment("api", ann, nil))
	r := Read(t.Context(), wire.ProviderRequest{Protocol: wire.Protocol2, Op: wire.OpRead, Spec: json.RawMessage(`{"kind":"Deployment","namespace":"prod","name":"api"}`), Files: []wire.File{}, MaxBytes: 1 << 20})
	if len(r.Files) != 1 || r.Reconcilers != nil {
		t.Fatalf("files %v, reconcilers %+v; want one file and no reconciler", paths(r), r.Reconcilers)
	}
	for _, req := range s.Requests() {
		if strings.Contains(req, "/applications") {
			t.Errorf("a read in protocol 2 read an Application: %s", req)
		}
	}
}

// record is what one record of an Application of sources holds, as Argo CD
// v3.7.0 writes it: its sources, and the revisions it pairs with them by
// index. A nil field is one the record leaves out.
type record struct {
	sources, revisions []any
}

// ofSources is an Application of the sources spec whose newest history
// entry is entry, whose last operation, of phase Failed, has the
// syncResult result, and whose status.sync is compared, with its sources
// under comparedTo.
func ofSources(spec []any, entry, result, compared record) map[string]any {
	put := func(m map[string]any, r record) map[string]any {
		if r.sources != nil {
			m["sources"] = r.sources
		}
		if r.revisions != nil {
			m["revisions"] = r.revisions
		}
		return m
	}
	sync := put(map[string]any{"status": "Synced"}, record{revisions: compared.revisions})
	if compared.sources != nil {
		sync["comparedTo"] = map[string]any{"sources": compared.sources}
	}
	return obj("team", "web", map[string]any{
		"spec": map[string]any{"sources": spec},
		"status": map[string]any{
			"sync":           sync,
			"history":        []any{put(map[string]any{"id": int64(4)}, entry)},
			"operationState": map[string]any{"phase": "Failed", "syncResult": put(map[string]any{}, result)},
		},
	})
}

// Each of an Application's three records, its newest history entry, its
// last operation's syncResult and status.sync with comparedTo, pairs its
// revisions with its own sources, which Argo CD v3.7.0 writes at its own
// time (argo-cd controller/state.go, persistRevisionHistory and
// CompareAppState; controller/sync.go, newSyncOperationResult): once the
// spec's sources are reordered, a sync that failed and the refresh after
// it hold them in the new order while the history holds the old. A source
// is found by its repository, and by its path, chart or ref where either
// list holds two of that repository, and a repository by the form Argo
// CD compares, so one spelled with .git in one record and without it in
// another is the same. A record with no sources, or with revisions of
// another length in either direction, as a comparison whose manifests
// failed writes, and a source two of a record's are alike, have no
// revision, never one taken by index. Planted breaks: the records paired
// by index; compared or operated paired with the history entry's sources;
// the lengths checked one way only; a second match taken; a repository's
// other source in either list not looked at; path, chart or ref not
// compared; repositories counted, compared or added to the entry's
// sources by spelling.
func TestEachRecordPairsItsRevisionsWithItsOwnSources(t *testing.T) {
	chart := map[string]any{"repoURL": "https://charts.example.com", "chart": "web", "targetRevision": "1.2.0"}
	values := map[string]any{"repoURL": "git@gitlab.com:team/deploy.git", "targetRevision": "main", "ref": "values"}
	two := func(key, a, b string) (map[string]any, map[string]any) {
		return map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", key: a}, map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", key: b}
	}
	src := func(repo, revision, operated, compared string) wire.ReconcilerSource {
		return wire.ReconcilerSource{Repository: repo, Revision: revision, Operated: operated, Compared: compared}
	}
	type row struct {
		app  map[string]any
		want []wire.ReconcilerSource
	}
	rows := map[string]row{
		"sources reordered since the sync": {ofSources([]any{values, chart},
			record{[]any{chart, values}, []any{"1.2.0", applied}},
			record{[]any{values, chart}, []any{charted, "1.3.0"}},
			record{[]any{values, chart}, []any{compared, "1.3.0"}}),
			[]wire.ReconcilerSource{src("https://charts.example.com", "1.2.0", "1.3.0", "1.3.0"), src("git@gitlab.com:team/deploy.git", applied, charted, compared)}},
		"a comparison whose manifests failed": {ofSources([]any{chart, values},
			record{[]any{chart, values}, []any{"1.2.0", applied}},
			record{[]any{chart, values}, []any{"1.2.0", charted}},
			record{[]any{chart, values}, nil}),
			[]wire.ReconcilerSource{src("https://charts.example.com", "1.2.0", "1.2.0", ""), src("git@gitlab.com:team/deploy.git", applied, charted, "")}},
		"revisions of no list": {ofSources([]any{chart, values},
			record{[]any{chart, values}, []any{"1.2.0", applied}},
			record{[]any{chart, values}, []any{"1.2.0", charted}},
			record{[]any{chart, values}, nil}),
			[]wire.ReconcilerSource{src("https://charts.example.com", "1.2.0", "1.2.0", ""), src("git@gitlab.com:team/deploy.git", applied, charted, "")}},
		"records with no sources": {ofSources([]any{chart, values},
			record{[]any{chart, values}, []any{"1.2.0", applied}},
			record{nil, []any{"1.2.0", charted}},
			record{nil, []any{"1.2.0", compared}}),
			[]wire.ReconcilerSource{src("https://charts.example.com", "1.2.0", "", ""), src("git@gitlab.com:team/deploy.git", applied, "", "")}},
		"more revisions than sources": {ofSources([]any{chart, values},
			record{[]any{chart, values}, []any{"1.2.0", applied}},
			record{[]any{chart, values}, []any{"1.2.0", charted, operated}},
			record{[]any{chart, values}, []any{"1.2.0", compared, operated}}),
			[]wire.ReconcilerSource{src("https://charts.example.com", "1.2.0", "", ""), src("git@gitlab.com:team/deploy.git", applied, "", "")}},
		"two sources alike": {ofSources([]any{values, values},
			record{[]any{values, values}, []any{applied, before}},
			record{[]any{values, values}, []any{charted, operated}},
			record{[]any{values, values}, []any{compared, operated}}),
			[]wire.ReconcilerSource{src("git@gitlab.com:team/deploy.git", "", "", ""), src("git@gitlab.com:team/deploy.git", "", "", "")}},
	}
	for _, key := range []string{"path", "chart", "ref"} {
		a, b := two(key, "a", "b")
		rows["two of one repository by "+key] = row{ofSources([]any{b, a},
			record{[]any{a, b}, []any{applied, before}},
			record{[]any{b, a}, []any{charted, operated}},
			record{[]any{b, a}, []any{compared, "1.3.0"}}),
			[]wire.ReconcilerSource{src("https://gitlab.com/team/deploy.git", applied, operated, "1.3.0"), src("https://gitlab.com/team/deploy.git", before, charted, compared)}}
	}
	a, b := two("path", "a", "b")
	rows["one of two of a repository removed since the sync"] = row{ofSources([]any{a},
		record{[]any{a, b}, []any{applied, before}},
		record{[]any{a}, []any{charted}},
		record{[]any{a}, []any{compared}}),
		[]wire.ReconcilerSource{src("https://gitlab.com/team/deploy.git", applied, charted, compared), src("https://gitlab.com/team/deploy.git", before, "", "")}}
	rows["a second of a repository added since the sync"] = row{ofSources([]any{b, a},
		record{[]any{a}, []any{applied}},
		record{[]any{b, a}, []any{charted, operated}},
		record{[]any{b, a}, []any{compared, "1.3.0"}}),
		[]wire.ReconcilerSource{src("https://gitlab.com/team/deploy.git", applied, operated, "1.3.0")}}
	bare, dotGit := "https://gitlab.com/team/deploy", "https://gitlab.com/team/deploy.git"
	at := func(repo, path string) map[string]any { return map[string]any{"repoURL": repo, "path": path} }
	rows["two spellings of one repository swapped"] = row{ofSources([]any{at(bare, "a"), at(dotGit, "b")},
		record{[]any{at(dotGit, "a"), at(bare, "b")}, []any{applied, before}},
		record{[]any{at(bare, "a"), at(dotGit, "b")}, []any{charted, operated}},
		record{[]any{at(bare, "a"), at(dotGit, "b")}, []any{compared, "1.3.0"}}),
		[]wire.ReconcilerSource{src(dotGit, applied, charted, compared), src(bare, before, operated, "1.3.0")}}
	rows["a source respelled and a second of its repository added in the old spelling"] = row{ofSources([]any{at(bare, "a"), at(dotGit, "b")},
		record{[]any{at(dotGit, "a")}, []any{applied}},
		record{[]any{at(bare, "a"), at(dotGit, "b")}, []any{charted, operated}},
		record{[]any{at(bare, "a"), at(dotGit, "b")}, []any{compared, "1.3.0"}}),
		[]wire.ReconcilerSource{src(dotGit, applied, charted, compared)}}
	for name, r := range rows {
		if name == "revisions of no list" {
			r.app["status"].(map[string]any)["sync"].(map[string]any)["revisions"] = compared
		}
		var rc wire.Reconciler
		facts(&rc, r.app)
		if !reflect.DeepEqual(rc.Sources, r.want) {
			t.Errorf("%s: sources\n%+v\nwant\n%+v", name, rc.Sources, r.want)
		}
	}
}

// An Application of one source pairs a record's revision with the
// record's own source: after its spec moved to another repository, a
// sync of that one that failed and the refresh after it give the
// repository it applied no revision of theirs, and a record of sources,
// whose source Argo CD v3.7.0 fills with the first of them while its
// revision is still the operation's (argo-cd controller/sync.go,
// newSyncOperationResult), gives none either. Planted breaks: the
// repository not compared; a record of sources read as one of a source.
func TestARecordOfAnotherSourceGivesNoRevision(t *testing.T) {
	status := func(app map[string]any) map[string]any { return app["status"].(map[string]any) }
	op := func(app map[string]any) map[string]any { return status(app)["operationState"].(map[string]any) }
	deploy := map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "guestbook", "targetRevision": "HEAD"}
	moved := map[string]any{"repoURL": "https://gitlab.com/team/moved.git", "path": "guestbook", "targetRevision": "HEAD"}
	for name, c := range map[string]struct {
		change func(app map[string]any)
		want   wire.ReconcilerSource
	}{
		"the spec moved since the sync": {func(app map[string]any) {
			app["spec"].(map[string]any)["source"] = moved
			op(app)["phase"] = "Failed"
			op(app)["syncResult"] = map[string]any{"revision": operated, "source": moved}
			status(app)["sync"] = map[string]any{"status": "OutOfSync", "revision": compared, "comparedTo": map[string]any{"source": moved}}
		}, wire.ReconcilerSource{Repository: "https://gitlab.com/team/deploy.git", Revision: applied}},
		"an operation of sources": {func(app map[string]any) {
			op(app)["phase"] = "Running"
			op(app)["syncResult"] = map[string]any{"revision": operated, "source": deploy, "sources": []any{deploy, moved}}
		}, wire.ReconcilerSource{Repository: "https://gitlab.com/team/deploy.git", Revision: applied, Compared: compared}},
	} {
		app := guestbook()
		c.change(app)
		var rc wire.Reconciler
		facts(&rc, app)
		if len(rc.Sources) != 1 || rc.Sources[0] != c.want {
			t.Errorf("%s: sources %+v, want %+v", name, rc.Sources, c.want)
		}
	}
}
