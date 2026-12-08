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

// orphansSpec is the spec errata sends for the orphans of the Application
// argocd/shop.
const orphansSpec = `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","namespace":"argocd","name":"shop","orphans":true}`

// shop is an Application in argocd as Argo CD v3 writes one of a source
// after the commit compared dropped three objects from git: its
// status.resources lists each object it tracks as a ResourceStatus
// (argo-cd pkg/apis/application/v1alpha1/types.go), with requiresPruning
// true on the Deployment prod/old-api, the cluster scoped Namespace legacy,
// which writes no namespace, and the ConfigMap prod/gone, and left out on
// the Deployment prod/api, which git still holds, and the Job prod/migrate,
// a PreSync hook's last run, which Argo CD marks requiresPruning too and
// never prunes. Its comparedTo is its spec. Automated without prune, so
// the objects stay.
func shop() map[string]any {
	return obj("argocd", "shop", map[string]any{
		"spec": map[string]any{
			"project":     "default",
			"source":      map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"},
			"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": "prod"},
			"syncPolicy":  map[string]any{"automated": map[string]any{"selfHeal": true}},
		},
		"status": map[string]any{
			"sync": map[string]any{"status": "OutOfSync", "revision": compared, "comparedTo": map[string]any{
				"source":      map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"},
				"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": "prod"},
			}},
			"history": []any{
				map[string]any{"id": int64(1), "revision": applied, "source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"}, "deployedAt": "2026-12-02T10:00:00Z"},
			},
			"resources": []any{
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "api", "status": "Synced", "health": map[string]any{"status": "Healthy"}},
				map[string]any{"group": "apps", "version": "v1", "kind": "Deployment", "namespace": "prod", "name": "old-api", "status": "OutOfSync", "health": map[string]any{"status": "Healthy"}, "requiresPruning": true},
				map[string]any{"version": "v1", "kind": "Namespace", "name": "legacy", "status": "OutOfSync", "requiresPruning": true},
				map[string]any{"version": "v1", "kind": "ConfigMap", "namespace": "prod", "name": "gone", "status": "OutOfSync", "requiresPruning": true},
				map[string]any{"group": "batch", "version": "v1", "kind": "Job", "namespace": "prod", "name": "migrate", "hook": true, "requiresPruning": true},
			},
			"operationState": map[string]any{
				"phase":      "Succeeded",
				"syncResult": map[string]any{"revision": applied, "source": map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"}},
			},
		},
	})
}

// orphanFleet is a server with shop, or app when it is set, and the
// objects shop lists but the ConfigMap prod/gone, which was pruned
// since Argo CD listed it, reached through KUBECONFIG.
func orphanFleet(t *testing.T, app map[string]any) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Namespaces, clustertest.ConfigMaps, clustertest.Deployments, applications)
	if app == nil {
		app = shop()
	}
	s.Add(applications, app)
	s.Add(clustertest.Deployments, obj("prod", "api", nil))
	s.Add(clustertest.Deployments, obj("prod", "old-api", nil))
	s.Add(clustertest.Namespaces, obj("", "legacy", nil))
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return s
}

// A read of orphans replies with the Application first, then each object
// it lists with requiresPruning that the cluster still holds, a cluster
// scoped one among them, and names the Application's own facts for its
// file alone: its source with the revision it applied and the one it
// compared, its sync status and its policy. It gets each object by name
// and lists nothing, so it reads only what the Application tracks. A hook
// is no orphan, though Argo CD marks it requiresPruning, since a sync
// never prunes one. Planted breaks: orphanEntries keeping an entry without
// requiresPruning; orphanEntries keeping a hook; orphan reading a gone
// object as an error; the Application's sync status left out.
func TestAReadOfOrphansIsTheApplicationAndWhatItWouldPrune(t *testing.T) {
	s := orphanFleet(t, nil)
	r := readOf(t, orphansSpec, 1<<20)
	want := []string{"argoproj.io/v1alpha1/Application/argocd/shop.json", "apps/v1/Deployment/prod/old-api.json", "v1/Namespace/legacy.json"}
	if got := paths(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	wantRec := []wire.Reconciler{{
		File: want[0], Kind: "Application", Namespace: "argocd", Name: "shop",
		Sources:   []wire.ReconcilerSource{{Repository: "https://gitlab.com/team/deploy.git", Revision: applied, Operated: applied, Compared: compared}},
		Automated: true, SelfHeal: true, Sync: "OutOfSync", Phase: "Succeeded", AnyRevision: new(false),
	}}
	if !reflect.DeepEqual(r.Reconcilers, wantRec) {
		t.Errorf("reconcilers\n%+v\nwant\n%+v", r.Reconcilers, wantRec)
	}
	var objects []string
	for _, req := range s.Requests() {
		path, _, _ := strings.Cut(strings.TrimPrefix(req, "GET "), "?")
		if parts := strings.Split(strings.Trim(path, "/"), "/"); len(parts) > 3 {
			objects = append(objects, path)
		}
	}
	wantReqs := []string{
		"/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/shop",
		"/apis/apps/v1/namespaces/prod/deployments/old-api",
		"/api/v1/namespaces/legacy",
		"/api/v1/namespaces/prod/configmaps/gone",
	}
	if !reflect.DeepEqual(objects, wantReqs) {
		t.Errorf("requests for objects %v, want the gets %v", objects, wantReqs)
	}
}

// An Application that lists nothing it would prune is a reply of the
// Application alone, with its facts: no orphans, which errata judges by
// the revision the Application compared. So is one with no list or an
// empty one, since Argo CD leaves an empty list out and core tells one
// never compared by that revision, and one whose spec is its comparedTo
// but for zero values, which Argo CD's typed structs leave out of
// comparedTo. Planted breaks: readOrphans replying with no file when no
// entry requires pruning; orphanEntries reading no list as an error;
// comparedSpec comparing the zero values.
func TestAnApplicationWithNoOrphansIsItsFileAlone(t *testing.T) {
	status := func(change func(app, st map[string]any)) map[string]any {
		app := shop()
		change(app, app["status"].(map[string]any))
		return app
	}
	for name, app := range map[string]map[string]any{
		"no orphan":    status(func(_, st map[string]any) { st["resources"] = st["resources"].([]any)[:1] }),
		"no resources": status(func(_, st map[string]any) { delete(st, "resources") }),
		"empty":        status(func(_, st map[string]any) { st["resources"] = []any{} }),
		"no status":    obj("argocd", "shop", nil),
		"zero values": status(func(app, st map[string]any) {
			st["resources"] = st["resources"].([]any)[:1]
			src := app["spec"].(map[string]any)["source"].(map[string]any)
			src["directory"] = map[string]any{"recurse": false, "jsonnet": map[string]any{"libs": []any{}}}
			src["helm"] = map[string]any{"passCredentials": false, "valueFiles": []any{""}}
			ct := st["sync"].(map[string]any)["comparedTo"].(map[string]any)
			ct["source"].(map[string]any)["directory"] = map[string]any{}
			ct["sources"] = []any{map[string]any{"repoURL": ""}}
		}),
	} {
		orphanFleet(t, app)
		r := readOf(t, orphansSpec, 1<<20)
		if got := paths(r); len(got) != 1 || got[0] != "argoproj.io/v1alpha1/Application/argocd/shop.json" || len(r.Reconcilers) != 1 {
			t.Errorf("%s: files %v, reconcilers %+v; want the Application with its facts", name, got, r.Reconcilers)
		}
	}
}

// A read of orphans the plugin cannot finish is the reply's error, never
// a reply with fewer orphans: an Application whose spec is not the one it
// last compared, so its list is of another spec, one of a source
// hydrator, whose compared source is no spec.source, a list of resources or
// an entry of a shape Argo CD does not write, an Application the cluster
// does not hold, a cluster that serves no Application, an orphan the
// plugin may not read, which is no gap since the cluster answered, or
// whose get fails otherwise, a protocol whose reply carries no facts, and
// a spec that names no one Application of Argo CD's version. Planted
// breaks: orphanEntries reading a list of another shape as none; a
// requiresPruning or a hook of no bool skipped; an entry with no kind
// kept; comparedSpec dropped, comparing the source alone, or ignoring a
// source hydrator; the
// forbidden orphan left to Classify; a failed get read as gone; the
// protocol not checked; another apiVersion let through.
func TestAReadOfOrphansThePluginCannotFinishIsAnError(t *testing.T) {
	status := func(change func(st map[string]any)) map[string]any {
		app := shop()
		change(app["status"].(map[string]any))
		return app
	}
	entry := func(fields map[string]any) map[string]any {
		return status(func(st map[string]any) { st["resources"] = []any{fields} })
	}
	for name, c := range map[string]struct {
		app      map[string]any
		fail     string
		code     int
		protocol int
		spec     string
		want     string
	}{
		"no list": {app: status(func(st map[string]any) { st["resources"] = map[string]any{} }), want: "status.resources is no list"},
		"a moved path": {app: func() map[string]any {
			app := shop()
			app["spec"].(map[string]any)["source"].(map[string]any)["path"] = "new-shop"
			return app
		}(), want: "its spec.source is not the one it last compared, status.sync.comparedTo.source"},
		"another destination": {app: func() map[string]any {
			app := shop()
			app["spec"].(map[string]any)["destination"].(map[string]any)["namespace"] = "shop"
			return app
		}(), want: "its spec.destination is not the one it last compared"},
		"moved sources": {app: func() map[string]any {
			app := shop()
			app["spec"].(map[string]any)["sources"] = []any{map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "new-shop"}}
			app["status"].(map[string]any)["sync"].(map[string]any)["comparedTo"].(map[string]any)["sources"] = []any{map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop"}}
			return app
		}(), want: "its spec.sources is not the one it last compared"},
		"a source hydrator": {app: func() map[string]any {
			app := shop()
			spec := app["spec"].(map[string]any)
			delete(spec, "source")
			spec["sourceHydrator"] = map[string]any{
				"drySource":  map[string]any{"repoURL": "https://gitlab.com/team/deploy.git", "path": "shop", "targetRevision": "HEAD"},
				"syncSource": map[string]any{"targetBranch": "HEAD", "path": "shop"},
			}
			return app
		}(), want: "its spec.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read"},
		"a hook of no bool": {app: entry(map[string]any{"version": "v1", "kind": "ConfigMap", "namespace": "prod", "name": "x", "hook": "true", "requiresPruning": true}),
			want: "entry 1 of status.resources has a hook that is neither true nor false"},
		"an entry of no mapping": {app: status(func(st map[string]any) { st["resources"] = []any{"Deployment/prod/old-api"} }),
			want: "entry 1 of status.resources is no mapping"},
		"requiresPruning of no bool": {app: entry(map[string]any{"version": "v1", "kind": "ConfigMap", "namespace": "prod", "name": "x", "requiresPruning": "true"}),
			want: "requiresPruning that is neither true nor false"},
		"no kind": {app: entry(map[string]any{"version": "v1", "namespace": "prod", "name": "x", "requiresPruning": true}), want: "entry 1 of status.resources: it names no kind"},
		"a namespace of no string": {app: entry(map[string]any{"version": "v1", "kind": "ConfigMap", "namespace": int64(1), "name": "x", "requiresPruning": true}),
			want: "its namespace is no string"},
		"a namespaced kind with no namespace": {app: entry(map[string]any{"version": "v1", "kind": "ConfigMap", "name": "x", "requiresPruning": true}),
			want: "lists ConfigMap x as an orphan: the kind ConfigMap is namespaced"},
		"a kind the cluster does not serve": {app: entry(map[string]any{"group": "example.com", "version": "v1", "kind": "Widget", "namespace": "prod", "name": "x", "requiresPruning": true}),
			want: "lists Widget prod/x as an orphan"},
		"forbidden orphan":        {fail: "/apis/apps/v1/namespaces/prod/deployments/old-api", code: http.StatusForbidden, want: "lists Deployment prod/old-api as an orphan: no permission to read it"},
		"an orphan's get failing": {fail: "/apis/apps/v1/namespaces/prod/deployments/old-api", code: http.StatusInternalServerError, want: "lists Deployment prod/old-api as an orphan"},
		"no Application":          {spec: `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","namespace":"argocd","name":"other","orphans":true}`, want: "holds no Application argocd/other"},
		"protocol 2":              {protocol: wire.Protocol2, want: "orphans needs protocol 4"},
		"another kind":            {spec: `{"kind":"Deployment","namespace":"prod","name":"api","orphans":true}`, want: "orphans reads an Argo CD Application"},
		"another version":         {spec: `{"apiVersion":"argoproj.io/v1beta1","kind":"Application","namespace":"argocd","name":"shop","orphans":true}`, want: "orphans reads an Argo CD Application"},
		"no namespace":            {spec: `{"kind":"Application","name":"shop","orphans":true}`, want: "write its namespace and its name"},
	} {
		s := orphanFleet(t, c.app)
		if c.fail != "" {
			s.FailPath(c.fail, c.code)
		}
		req := wire.ProviderRequest{Protocol: wire.Protocol4, Op: wire.OpRead, Spec: json.RawMessage(orphansSpec), Files: []wire.File{}, MaxBytes: 1 << 20}
		if c.protocol != 0 {
			req.Protocol = c.protocol
		}
		if c.spec != "" {
			req.Spec = json.RawMessage(c.spec)
		}
		r := Read(t.Context(), req)
		if r.Error == nil || !strings.Contains(*r.Error, c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, paths(r), c.want)
		}
	}
}

// A cluster that serves no Application is the reply's error, as a read of
// an object whose annotation names an Application is unknown there, and a
// cluster that forbids the Application is the gap a read of a kind it may
// not read is. Planted break: readOrphans reading a cluster with no
// Application kind as one with no orphans.
func TestAReadOfOrphansWithoutTheApplication(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments)
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	if got := paths(readOf(t, orphansSpec, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], "serves no Argo CD Application") {
		t.Errorf("no Application kind: %v", got)
	}
	s = orphanFleet(t, nil)
	s.FailPath("/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/shop", http.StatusForbidden)
	if got := paths(readOf(t, orphansSpec, 1<<20)); len(got) != 1 || !strings.HasPrefix(got[0], "gap: no permission to read") {
		t.Errorf("a 403 on the Application: %v", got)
	}
}

// The Application and its orphans are held to max_bytes with its facts.
// Planted break: readOrphans leaving fits out.
func TestAReadOfOrphansIsBoundedByMaxBytes(t *testing.T) {
	orphanFleet(t, nil)
	whole := readOf(t, orphansSpec, 1<<20)
	var n int64
	for _, f := range whole.Files {
		n += int64(len(f.Path) + len(f.Data))
	}
	if got := paths(readOf(t, orphansSpec, n)); len(got) != 1 || !strings.Contains(got[0], "the live objects and their reconcilers come to more than max_bytes") {
		t.Errorf("at the files' size alone: %v", got)
	}
}
