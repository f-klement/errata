package cluster

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The Flux kinds the plugin reads, each in the stable version its CRD
// serves: Kustomization from kustomize-controller's api/v1, HelmRelease
// from helm-controller's api/v2, GitRepository and OCIRepository from
// source-controller's api/v1.
var (
	kustomizations = clustertest.Resource{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Kind: "Kustomization", Plural: "kustomizations", Namespaced: true}
	helmReleases   = clustertest.Resource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Kind: "HelmRelease", Plural: "helmreleases", Namespaced: true}
	gitRepos       = clustertest.Resource{Group: "source.toolkit.fluxcd.io", Version: "v1", Kind: "GitRepository", Plural: "gitrepositories", Namespaced: true}
)

// fluxRevision is a revision of a git source as Flux v2 writes it in a
// Kustomization's status, <branch>@sha1:<commit> (kustomize-controller's
// docs, "Applied revision: master@sha1:450796dd...").
func fluxRevision(commit string) string { return "main@sha1:" + commit }

// fluxLabels are the labels kustomize-controller writes on each object it
// applies for the Kustomization flux-system/apps.
func fluxLabels() map[string]any {
	return map[string]any{kustomizationNameLabel: "apps", kustomizationNamespaceLabel: "flux-system"}
}

// ready is a Ready condition of status and reason, as Flux writes it in
// status.conditions (metav1.Condition).
func ready(status, reason string) map[string]any {
	return map[string]any{"type": "Ready", "status": status, "reason": reason, "message": "m", "lastTransitionTime": "2026-12-02T10:00:00Z", "observedGeneration": int64(1)}
}

// entry is an inventory entry of the object prod/name of group and kind,
// as Flux writes it: id <namespace>_<name>_<group>_<kind>, and v its
// version.
func entry(name, group, kind string) map[string]any {
	return map[string]any{"id": "prod_" + name + "_" + group + "_" + kind, "v": "v1"}
}

// apps is the Kustomization flux-system/apps as kustomize-controller v1
// writes one that applied applied and last attempted it, Ready with
// ReconciliationSucceeded: from the GitRepository flux-system, every
// 10m0s, with prune, and an inventory that lists the Deployment prod/api
// and the HelmRelease prod/api.
func apps() map[string]any {
	return obj("flux-system", "apps", map[string]any{
		"spec": map[string]any{
			"interval":  "10m0s",
			"path":      "./apps",
			"prune":     true,
			"sourceRef": map[string]any{"kind": "GitRepository", "name": "flux-system"},
		},
		"status": map[string]any{
			"observedGeneration":    int64(1),
			"conditions":            []any{ready("True", "ReconciliationSucceeded")},
			"lastAppliedRevision":   fluxRevision(applied),
			"lastAttemptedRevision": fluxRevision(applied),
			"inventory": map[string]any{"entries": []any{
				entry("api", "apps", "Deployment"),
				entry("api", "helm.toolkit.fluxcd.io", "HelmRelease"),
			}},
		},
	})
}

// gitSource is the GitRepository flux-system/flux-system as flux bootstrap
// writes one, of the repository url.
func gitSource(url string) map[string]any {
	return obj("flux-system", "flux-system", map[string]any{
		"spec":   map[string]any{"interval": "1m0s", "url": url, "ref": map[string]any{"branch": "main"}},
		"status": map[string]any{"artifact": map[string]any{"revision": fluxRevision(applied)}},
	})
}

// release is the HelmRelease prod/api as helm-controller v2 writes one at
// generation 3 that it released, Ready with UpgradeSucceeded: a chart
// from a HelmRepository, drift detection enabled, every 5m, its history's
// newest snapshot deployed, an inventory that lists the Deployment
// prod/api, and the labels of the Kustomization flux-system/apps that
// applied it.
func release() map[string]any {
	o := obj("prod", "api", map[string]any{
		"spec": map[string]any{
			"interval":       "5m",
			"chart":          map[string]any{"spec": map[string]any{"chart": "api", "version": "1.2.x", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "charts"}}},
			"driftDetection": map[string]any{"mode": "enabled"},
		},
		"status": map[string]any{
			"observedGeneration":      int64(3),
			"lastAttemptedGeneration": int64(3),
			"lastAttemptedRevision":   "1.2.3",
			"conditions":              []any{ready("True", "UpgradeSucceeded")},
			"history":                 []any{map[string]any{"name": "api", "namespace": "prod", "version": int64(4), "status": "deployed", "chartName": "api", "chartVersion": "1.2.3", "configDigest": "sha256:" + strings.Repeat("a", 64)}},
			"inventory":               map[string]any{"entries": []any{entry("api", "apps", "Deployment")}},
		},
	})
	meta := o["metadata"].(map[string]any)
	meta["generation"] = int64(3)
	meta["labels"] = fluxLabels()
	return o
}

// releaseLabels are the labels helm-controller writes on each object of
// the release prod/api.
func releaseLabels() map[string]any {
	return map[string]any{helmReleaseNameLabel: "api", helmReleaseNamespaceLabel: "prod"}
}

// fluxFleet is a server with deployments and Flux's kinds, holding ks, hrs,
// repos and objs, reached through KUBECONFIG.
func fluxFleet(t *testing.T, ks, hrs, repos []map[string]any, objs ...map[string]any) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Deployments, kustomizations, helmReleases, gitRepos)
	for r, items := range map[clustertest.Resource][]map[string]any{kustomizations: ks, helmReleases: hrs, gitRepos: repos, clustertest.Deployments: objs} {
		for _, o := range items {
			s.Add(r, o)
		}
	}
	t.Setenv("KUBECONFIG", s.Kubeconfig(t))
	return s
}

// The Kustomization whose labels mark an object is its reconciler, with
// the facts kustomize-controller writes: its GitRepository's url, the
// commit of its lastAppliedRevision and of its lastAttemptedRevision, not
// suspended, so it syncs and repairs a hand edit at each interval, its
// prune, Ready as the phase, and the interval in seconds. Flux reports no
// sync status of its own, so the object is OutOfSync. Planted breaks: the applied revision taken from
// lastAttemptedRevision; the interval left out; SelfHeal read as Prune;
// the sourceRef's namespace not defaulted to the Kustomization's.
func TestAKustomizationIsTheReconciler(t *testing.T) {
	ks := apps()
	ks["status"].(map[string]any)["lastAttemptedRevision"] = fluxRevision(operated)
	ks["spec"].(map[string]any)["prune"] = false
	fluxFleet(t, []map[string]any{ks}, nil, []map[string]any{gitSource("ssh://git@gitlab.com/team/deploy")}, trackedDeployment("api", nil, fluxLabels()))
	want := []wire.Reconciler{{
		File: "apps/v1/Deployment/prod/api.json", Kind: "Kustomization", Namespace: "flux-system", Name: "apps",
		Sources:   []wire.ReconcilerSource{{Repository: "ssh://git@gitlab.com/team/deploy", Revision: applied, Operated: operated}},
		Automated: true, SelfHeal: true, Sync: "OutOfSync", Phase: "Succeeded", Interval: 600, AnyRevision: new(false),
	}}
	if got := reconcilersOf(t); !reflect.DeepEqual(got, want) {
		t.Errorf("reconcilers\n%+v\nwant\n%+v", got, want)
	}
}

// Each Flux object is read once a read, the Kustomization and its
// GitRepository alike, however many of the read's objects it applies.
// Planted break: get reading the object again for each.
func TestAFluxObjectIsReadOnceARead(t *testing.T) {
	ks := apps()
	ks["status"].(map[string]any)["inventory"] = map[string]any{"entries": []any{entry("api", "apps", "Deployment"), entry("web", "apps", "Deployment")}}
	s := fluxFleet(t, []map[string]any{ks}, nil, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, fluxLabels()), trackedDeployment("web", nil, fluxLabels()))
	if r := readOf(t, `{"kind":"Deployment","namespace":"prod"}`, 1<<20); len(r.Reconcilers) != 2 {
		t.Fatalf("reconcilers %+v, want two", r.Reconcilers)
	}
	for _, kind := range []string{"/kustomizations/", "/gitrepositories/"} {
		n := 0
		for _, req := range s.Requests() {
			if strings.Contains(req, kind) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d reads of %s, want 1: %v", n, kind, s.Requests())
		}
	}
}

// A Kustomization's state sets the facts the table reads: Ready False,
// whatever its reason, is a failed operation for the commit it last
// attempted; suspend turns automated sync and self-heal off; an object
// whose reconcile is disabled Flux leaves alone, and one whose ssa is
// IfNotPresent or Ignore it does not repair; Ready Unknown is an
// operation still running. Planted breaks: readyPhase reading False as
// Succeeded; suspend ignored; the ssa mark ignored; the reconcile mark
// ignored.
func TestAKustomizationsState(t *testing.T) {
	status := func(ks map[string]any) map[string]any { return ks["status"].(map[string]any) }
	for _, c := range []struct {
		name   string
		change func(ks map[string]any)
		labels map[string]any
		want   string
	}{
		{"applied", func(map[string]any) {}, nil, "Succeeded " + applied + " " + applied + " automated self-heal"},
		{"not yet applied", func(ks map[string]any) {
			status(ks)["lastAppliedRevision"] = fluxRevision(before)
			status(ks)["lastAttemptedRevision"] = fluxRevision(before)
		}, nil, "Succeeded " + before + " " + before + " automated self-heal"},
		{"failed, ReconciliationFailed", func(ks map[string]any) {
			status(ks)["conditions"] = []any{ready("False", "ReconciliationFailed")}
			status(ks)["lastAttemptedRevision"] = fluxRevision(operated)
		}, nil, "Failed " + applied + " " + operated + " automated self-heal"},
		{"failed, HealthCheckFailed", func(ks map[string]any) {
			status(ks)["conditions"] = []any{ready("False", "HealthCheckFailed")}
		}, nil, "Failed " + applied + " " + applied + " automated self-heal"},
		{"reconciling", func(ks map[string]any) {
			status(ks)["conditions"] = []any{map[string]any{"type": "Reconciling", "status": "True", "reason": "Progressing"}, ready("Unknown", "Progressing")}
		}, nil, "Running " + applied + " " + applied + " automated self-heal"},
		{"no conditions", func(ks map[string]any) { delete(status(ks), "conditions") }, nil, " " + applied + " " + applied + " automated self-heal"},
		{"suspended", func(ks map[string]any) { ks["spec"].(map[string]any)["suspend"] = true }, nil, "Succeeded " + applied + " " + applied},
		{"ssa IfNotPresent", func(map[string]any) {}, map[string]any{ssaMark: "IfNotPresent"}, "Succeeded " + applied + " " + applied + " automated"},
		{"ssa Ignore", func(map[string]any) {}, map[string]any{ssaMark: "ignore"}, "Succeeded " + applied + " " + applied + " automated"},
		{"ssa Merge", func(map[string]any) {}, map[string]any{ssaMark: "Merge"}, "Succeeded " + applied + " " + applied + " automated self-heal"},
		{"reconcile disabled", func(map[string]any) {}, map[string]any{reconcileMark: "disabled"}, "Succeeded " + applied + " " + applied},
	} {
		ks := apps()
		c.change(ks)
		labels := fluxLabels()
		for k, v := range c.labels {
			labels[k] = v
		}
		fluxFleet(t, []map[string]any{ks}, nil, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, labels))
		if got := said(reconcilersOf(t)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// said is the one reconciler of recs as its phase, applied and operated
// revisions and whether it is automated and self-heals, or its unread
// reason, or "none".
func said(recs []wire.Reconciler) string {
	switch {
	case len(recs) == 0:
		return "none"
	case len(recs) > 1:
		return "several"
	case recs[0].Unread != "":
		return "unread " + recs[0].Unread
	case len(recs[0].Sources) != 1:
		return "sources " + recs[0].Phase
	}
	rc := recs[0]
	out := rc.Phase + " " + rc.Sources[0].Revision + " " + rc.Sources[0].Operated
	if rc.Automated {
		out += " automated"
	}
	if rc.SelfHeal {
		out += " self-heal"
	}
	return out
}

// A revision Flux writes names a commit only in the forms of a git
// source: <ref>@sha1:<commit> or sha1:<commit> since Flux v2.0, sha256
// for a repository of SHA-256 objects, and <ref>/<commit> before. Any
// other, a chart version, a short or an empty one, names none, which the
// table reads as unknown, and so does a legacy form whose ref holds an @,
// which Flux v2 would have written with its algorithm. Planted breaks:
// commitOf taking the text after the @ as it is; commitOf dropping the
// legacy form; hexOf not checking the length; the legacy form's guard
// against an @ dropped.
func TestAFluxRevisionsCommit(t *testing.T) {
	sha256 := strings.Repeat("ab", 32)
	for revision, want := range map[string]string{
		"main@sha1:" + applied:           applied,
		"sha1:" + applied:                applied,
		"refs/heads/a@b@sha1:" + applied: applied,
		"main@sha256:" + sha256:          sha256,
		"main/" + applied:                applied,
		"":                               "",
		"1.2.3":                          "",
		"main@sha1:1111111":              "",
		"main@sha1:" + applied + "0":     "",
		"main@md5:" + applied:            "",
		"main/" + applied + "@sha1:zz":   "",
		applied:                          "",
		"main/" + applied[:39] + "g":     "",
		"a@b/" + applied:                 "",
	} {
		if got := commitOf(revision); got != want {
			t.Errorf("commitOf(%q) = %q, want %q", revision, got, want)
		}
	}
}

// A Flux mark that names an object the plugin cannot read, or cannot tell
// which, is a reconciler it cannot read, which says why: no Flux in the
// cluster, a Kustomization that is gone or forbidden, a name without its
// namespace or an empty name, the marks of a Kustomization and a
// HelmRelease, or of Flux and Argo CD's annotation, and a GitRepository it
// cannot read. A sourceRef with no name is a source with no repository.
// An owner whose inventory does not list the object is not its
// reconciler. Planted breaks: fetch reading a missing Kustomization as
// none; fluxMarks taking a name without its namespace; fluxMarks reading
// an empty name as no label; lists passing every object; source reading a
// missing GitRepository as no repository.
func TestAFluxObjectTheReadCannotRead(t *testing.T) {
	repo := []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}
	labelled := func(extra map[string]any) map[string]any {
		labels := fluxLabels()
		for k, v := range extra {
			labels[k] = v
		}
		return trackedDeployment("api", nil, labels)
	}
	withSource := func(ref map[string]any) []map[string]any {
		ks := apps()
		ks["spec"].(map[string]any)["sourceRef"] = ref
		return []map[string]any{ks}
	}
	unlisted := apps()
	unlisted["status"].(map[string]any)["inventory"] = map[string]any{"entries": []any{entry("web", "apps", "Deployment")}}
	noInventory := apps()
	delete(noInventory["status"].(map[string]any), "inventory")
	for _, c := range []struct {
		name     string
		ks       []map[string]any
		repos    []map[string]any
		obj      map[string]any
		forbid   string
		withFlux bool
		want     string
	}{
		{"no Flux", nil, nil, labelled(nil), "", false, "unread the cluster at "},
		{"gone", nil, repo, labelled(nil), "", true, "unread the cluster at "},
		{"forbidden", []map[string]any{apps()}, repo, labelled(nil), "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations/apps", true, "unread no permission to read it"},
		{"empty name", []map[string]any{apps()}, repo, labelled(map[string]any{kustomizationNameLabel: ""}), "", true, "unread the object's labels name a Kustomization with an empty name"},
		{"no namespace", []map[string]any{apps()}, repo, labelled(map[string]any{kustomizationNamespaceLabel: ""}), "", true, "unread the object's labels name Kustomization apps without its namespace"},
		{"two marks", []map[string]any{apps()}, repo, labelled(releaseLabels()), "", true, "unread the object carries the labels of Kustomization apps and of HelmRelease api"},
		{"Flux and Argo CD", []map[string]any{apps()}, repo, trackedDeployment("api", map[string]any{trackingAnnotation: "guestbook:apps/Deployment:prod/api"}, fluxLabels()), "", true,
			"unread the object carries the labels of Kustomization flux-system/apps and Argo CD's tracking annotation of Application guestbook"},
		{"no GitRepository", []map[string]any{apps()}, nil, labelled(nil), "", true, "unread its source GitRepository flux-system/flux-system cannot be read: the cluster at "},
		{"no sourceRef", withSource(nil), repo, labelled(nil), "", true, "sources Succeeded"},
		{"not listed", []map[string]any{unlisted}, repo, labelled(nil), "", true, "none"},
		{"no inventory", []map[string]any{noInventory}, repo, labelled(nil), "", true, "Succeeded " + applied + " " + applied + " automated self-heal"},
	} {
		var s *clustertest.Server
		if c.withFlux {
			s = fluxFleet(t, c.ks, nil, c.repos, c.obj)
		} else {
			s = argoFleet(t, false, nil, c.obj)
		}
		if c.forbid != "" {
			s.FailPath(c.forbid, http.StatusForbidden)
		}
		got := said(reconcilersOf(t))
		if c.name == "no sourceRef" {
			recs := reconcilersOf(t)
			if len(recs) != 1 || len(recs[0].Sources) != 1 || recs[0].Sources[0].Repository != "" {
				t.Errorf("%s: %+v, want one source with no repository", c.name, recs)
			}
			continue
		}
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want one starting %q", c.name, got, c.want)
		}
	}
}

// A source of another kind than GitRepository names no repository the
// plugin can read: an OCIRepository, a Bucket or an ExternalArtifact may
// hold an artifact built from any repository, this one included (flux
// push artifact), so the Kustomization syncs from a source with no
// repository, which the table reads as unknown and never as the skip.
// Planted breaks: source reading every kind as a GitRepository; source
// naming the kind and name of a source of another kind.
func TestASourceOfAnotherKindNamesNoRepository(t *testing.T) {
	for _, kind := range []string{"OCIRepository", "Bucket", "ExternalArtifact"} {
		ks := apps()
		ks["spec"].(map[string]any)["sourceRef"] = map[string]any{"kind": kind, "name": "manifests", "namespace": "sources"}
		ks["status"].(map[string]any)["lastAppliedRevision"] = "latest@sha256:" + strings.Repeat("c", 64)
		fluxFleet(t, []map[string]any{ks}, nil, nil, trackedDeployment("api", nil, fluxLabels()))
		recs := reconcilersOf(t)
		if len(recs) != 1 || recs[0].Unread != "" || len(recs[0].Sources) != 1 || recs[0].Sources[0].Repository != "" {
			t.Errorf("%s: reconcilers %+v, want one source with no repository", kind, recs)
		}
	}
}

// A Kustomization prunes what git drops when its spec.prune is true,
// unless the object is marked prune: disabled, or reconcile: disabled,
// which Flux neither applies nor deletes. Planted breaks: prune never
// reported; the prune mark ignored.
func TestAKustomizationsPrune(t *testing.T) {
	for _, c := range []struct {
		name   string
		prune  any
		labels map[string]any
		want   bool
	}{
		{"prune", true, nil, true},
		{"no prune", false, nil, false},
		{"prune unset", nil, nil, false},
		{"prune disabled", true, map[string]any{pruneMark: "disabled"}, false},
		{"reconcile disabled", true, map[string]any{reconcileMark: "Disabled"}, false},
	} {
		ks := apps()
		ks["spec"].(map[string]any)["prune"] = c.prune
		labels := fluxLabels()
		for k, v := range c.labels {
			labels[k] = v
		}
		fluxFleet(t, []map[string]any{ks}, nil, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, labels))
		if recs := reconcilersOf(t); len(recs) != 1 || recs[0].Prune != c.want {
			t.Errorf("%s: reconcilers %+v, want prune %v", c.name, recs, c.want)
		}
	}
}

// An inventory lists an object by the id fluxcd/cli-utils'
// ObjMetadata.String writes, in kustomize-controller's inventory and in
// helm-controller's alike: an RBAC object's name with each : as __, as
// the ClusterRole system:metrics-server of the metrics-server chart, and
// every other name as it is. Entries that are no list say nothing, and
// the owner is then a reconciler the plugin cannot read; an inventory
// with no entries lists nothing. Planted breaks: the transcoding dropped;
// the transcoding applied to every group; entries of no list read as an
// empty one.
func TestAnInventoryListsAnObject(t *testing.T) {
	object := func(apiVersion, kind, ns, name string) *unstructured.Unstructured {
		meta := map[string]any{"name": name}
		if ns != "" {
			meta["namespace"] = ns
		}
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": meta}}
	}
	owner := func(entries any) map[string]any {
		inventory := map[string]any{}
		if entries != nil {
			inventory["entries"] = entries
		}
		return map[string]any{"status": map[string]any{"inventory": inventory}}
	}
	ids := func(ids ...string) []any {
		out := []any{}
		for _, id := range ids {
			out = append(out, map[string]any{"id": id, "v": "v1"})
		}
		return out
	}
	for _, c := range []struct {
		name    string
		obj     *unstructured.Unstructured
		entries any
		want    string
	}{
		{"ClusterRole of a colon", object("rbac.authorization.k8s.io/v1", "ClusterRole", "", "system:metrics-server"), ids("_system__metrics-server_rbac.authorization.k8s.io_ClusterRole"), "listed"},
		{"ClusterRole by its raw name", object("rbac.authorization.k8s.io/v1", "ClusterRole", "", "system:metrics-server"), ids("_system:metrics-server_rbac.authorization.k8s.io_ClusterRole"), "not listed"},
		{"ClusterRoleBinding", object("rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "", "metrics-server:system:auth-delegator"), ids("_metrics-server__system__auth-delegator_rbac.authorization.k8s.io_ClusterRoleBinding"), "listed"},
		{"Role", object("rbac.authorization.k8s.io/v1", "Role", "kube-system", "a:b"), ids("kube-system_a__b_rbac.authorization.k8s.io_Role"), "listed"},
		{"RoleBinding", object("rbac.authorization.k8s.io/v1", "RoleBinding", "kube-system", "a:b"), ids("kube-system_a__b_rbac.authorization.k8s.io_RoleBinding"), "listed"},
		{"a ClusterRole of another group", object("example.com/v1", "ClusterRole", "", "a:b"), ids("_a:b_example.com_ClusterRole"), "listed"},
		{"a ConfigMap", object("v1", "ConfigMap", "prod", "api"), ids("prod_api__ConfigMap"), "listed"},
		{"another object", object("v1", "ConfigMap", "prod", "api"), ids("prod_web__ConfigMap"), "not listed"},
		{"no entries", object("v1", "ConfigMap", "prod", "api"), nil, "not listed"},
		{"entries a string", object("v1", "ConfigMap", "prod", "api"), "prod_api__ConfigMap", "its status.inventory holds no list of entries"},
		{"entries a map", object("v1", "ConfigMap", "prod", "api"), map[string]any{"id": "prod_api__ConfigMap"}, "its status.inventory holds no list of entries"},
	} {
		listed, why := lists(owner(c.entries), c.obj)
		got := map[bool]string{true: "listed", false: "not listed"}[listed]
		if why != "" {
			got = why
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A Kustomization or a HelmRelease whose inventory's entries are no list
// is a reconciler the plugin cannot read, and says why. Planted break:
// the Kustomization reading such an inventory as one that omits the
// object.
func TestAnInventoryOfNoListIsUnread(t *testing.T) {
	ks := apps()
	ks["status"].(map[string]any)["inventory"] = map[string]any{"entries": "prod_api_apps_Deployment"}
	fluxFleet(t, []map[string]any{ks}, nil, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, fluxLabels()))
	if got, want := said(reconcilersOf(t)), "unread its status.inventory holds no list of entries"; got != want {
		t.Errorf("Kustomization: %q, want %q", got, want)
	}
	hr := release()
	hr["status"].(map[string]any)["inventory"] = map[string]any{"entries": map[string]any{}}
	fluxFleet(t, []map[string]any{apps()}, []map[string]any{hr}, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, releaseLabels()))
	if got, want := said(reconcilersOf(t)), "unread its status.inventory holds no list of entries"; got != want {
		t.Errorf("HelmRelease: %q, want %q", got, want)
	}
}

// The reconciler of an object a HelmRelease's labels mark is that
// HelmRelease, at the commit the Kustomization that applied it applied,
// once helm-controller has released its current generation: Ready True
// at lastAttemptedGeneration equal to the generation. Before, or after a
// failed release, the release runs an older spec of a commit no status
// names, so it reports no revision; a failed release is a failed
// operation for the Kustomization's commit, and a failed Kustomization
// for the commit it attempted. It self-heals only with driftDetection
// enabled and no ignore rule, and not for an object marked
// driftDetection: disabled; suspend on it or on its Kustomization turns
// automated sync off. A chart built from a GitRepository or a Bucket, or
// a chartRef to a HelmChart, is rebuilt only when its version changes, so
// a commit that changes its templates alone is never released, and the
// release reports no revision. Planted breaks: releaseFacts ignoring the
// generation; taking the revision of a failed release; ignoring
// driftDetection's mode; ignoring the Kustomization's failure;
// chartFromSource dropped; chartFromSource ignoring chartRef.
func TestAHelmReleaseIsTheReconciler(t *testing.T) {
	status := func(o map[string]any) map[string]any { return o["status"].(map[string]any) }
	spec := func(o map[string]any) map[string]any { return o["spec"].(map[string]any) }
	for _, c := range []struct {
		name     string
		change   func(hr, ks map[string]any)
		labels   map[string]any
		want     string
		interval int64
	}{
		{"released", func(_, _ map[string]any) {}, nil, "Succeeded " + applied + " " + applied + " automated self-heal", 300},
		{"not yet released", func(hr, _ map[string]any) {
			status(hr)["lastAttemptedGeneration"] = int64(2)
			status(hr)["conditions"] = []any{ready("Unknown", "Progressing")}
		}, nil, "Running   automated self-heal", 300},
		{"Kustomization behind", func(_, ks map[string]any) {
			status(ks)["lastAppliedRevision"] = fluxRevision(before)
			status(ks)["lastAttemptedRevision"] = fluxRevision(before)
		}, nil, "Succeeded " + before + " " + before + " automated self-heal", 300},
		{"InstallFailed", func(hr, _ map[string]any) {
			status(hr)["conditions"] = []any{ready("False", "InstallFailed")}
		}, nil, "Failed  " + applied + " automated self-heal", 300},
		{"UpgradeFailed", func(hr, _ map[string]any) {
			status(hr)["conditions"] = []any{ready("False", "UpgradeFailed")}
		}, nil, "Failed  " + applied + " automated self-heal", 300},
		{"Kustomization failed", func(_, ks map[string]any) {
			status(ks)["conditions"] = []any{ready("False", "ReconciliationFailed")}
			status(ks)["lastAttemptedRevision"] = fluxRevision(operated)
		}, nil, "Failed " + applied + " " + operated + " automated self-heal", 300},
		{"suspended", func(hr, _ map[string]any) { spec(hr)["suspend"] = true }, nil, "Succeeded " + applied + " " + applied, 300},
		{"Kustomization suspended", func(_, ks map[string]any) { spec(ks)["suspend"] = true }, nil, "Succeeded " + applied + " " + applied, 300},
		{"no drift detection", func(hr, _ map[string]any) { delete(spec(hr), "driftDetection") }, nil, "Succeeded " + applied + " " + applied + " automated", 300},
		{"drift warn", func(hr, _ map[string]any) { spec(hr)["driftDetection"] = map[string]any{"mode": "warn"} }, nil, "Succeeded " + applied + " " + applied + " automated", 300},
		{"an ignore rule", func(hr, _ map[string]any) {
			spec(hr)["driftDetection"] = map[string]any{"mode": "enabled", "ignore": []any{map[string]any{"paths": []any{"/spec/replicas"}}}}
		}, nil, "Succeeded " + applied + " " + applied + " automated", 300},
		{"object drift disabled", func(_, _ map[string]any) {}, map[string]any{driftDetectionMark: "disabled"}, "Succeeded " + applied + " " + applied + " automated", 300},
		{"no interval", func(hr, _ map[string]any) { spec(hr)["interval"] = "soon" }, nil, "Succeeded " + applied + " " + applied + " automated self-heal", 0},
		{"a chart from a GitRepository", func(hr, _ map[string]any) {
			spec(hr)["chart"] = map[string]any{"spec": map[string]any{"chart": "./charts/api", "sourceRef": map[string]any{"kind": "GitRepository", "name": "flux-system", "namespace": "flux-system"}}}
		}, nil, "Succeeded  " + applied + " automated self-heal", 300},
		{"a chart from a Bucket", func(hr, _ map[string]any) {
			spec(hr)["chart"] = map[string]any{"spec": map[string]any{"chart": "./charts/api", "sourceRef": map[string]any{"kind": "Bucket", "name": "charts"}}}
		}, nil, "Succeeded  " + applied + " automated self-heal", 300},
		{"a chartRef of a HelmChart", func(hr, _ map[string]any) {
			delete(spec(hr), "chart")
			spec(hr)["chartRef"] = map[string]any{"kind": "HelmChart", "name": "prod-api"}
		}, nil, "Succeeded  " + applied + " automated self-heal", 300},
		{"a chartRef of an OCIRepository", func(hr, _ map[string]any) {
			delete(spec(hr), "chart")
			spec(hr)["chartRef"] = map[string]any{"kind": "OCIRepository", "name": "api"}
		}, nil, "Succeeded " + applied + " " + applied + " automated self-heal", 300},
	} {
		hr, ks := release(), apps()
		c.change(hr, ks)
		labels := releaseLabels()
		for k, v := range c.labels {
			labels[k] = v
		}
		fluxFleet(t, []map[string]any{ks}, []map[string]any{hr}, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, labels))
		recs := reconcilersOf(t)
		if got := said(recs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
			continue
		}
		if rc := recs[0]; rc.Kind != "HelmRelease" || rc.Namespace != "prod" || rc.Name != "api" || rc.Sources[0].Repository != "https://gitlab.com/team/deploy.git" || rc.Interval != c.interval || rc.Sync != "OutOfSync" {
			t.Errorf("%s: %+v, want HelmRelease prod/api of the deploy repository, OutOfSync, interval %d", c.name, rc, c.interval)
		}
	}
}

// A HelmRelease no Kustomization applies names no commit of a repository,
// and so is a reconciler the plugin cannot read, as is one whose
// Kustomization does not list it or cannot be read. A HelmRelease whose
// inventory does not list the object is not its reconciler. Planted
// breaks: helmRelease reading an unmarked HelmRelease as applied by none;
// the Kustomization's listing of the HelmRelease ignored.
func TestAHelmReleaseOfNoCommit(t *testing.T) {
	unmarked := release()
	delete(unmarked["metadata"].(map[string]any), "labels")
	unlisted := apps()
	unlisted["status"].(map[string]any)["inventory"] = map[string]any{"entries": []any{entry("api", "apps", "Deployment")}}
	notOurs := release()
	notOurs["status"].(map[string]any)["inventory"] = map[string]any{"entries": []any{entry("web", "apps", "Deployment")}}
	for _, c := range []struct {
		name string
		ks   []map[string]any
		hr   map[string]any
		want string
	}{
		{"by hand", []map[string]any{apps()}, unmarked, "unread no Kustomization's labels mark it"},
		{"not in the Kustomization", []map[string]any{unlisted}, release(), "unread Kustomization flux-system/apps, which its labels name, does not list it"},
		{"Kustomization gone", nil, release(), "unread Kustomization flux-system/apps, which applies it, cannot be read: the cluster at "},
		{"not in the release", []map[string]any{apps()}, notOurs, "none"},
	} {
		fluxFleet(t, c.ks, []map[string]any{c.hr}, []map[string]any{gitSource("https://gitlab.com/team/deploy.git")}, trackedDeployment("api", nil, releaseLabels()))
		if got := said(reconcilersOf(t)); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want one starting %q", c.name, got, c.want)
		}
	}
}
