package cluster

import (
	"context"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/repourl"
)

// The marks by which Argo CD tracks the objects an Application applies:
// the annotation it writes by default since v3, <app>:<group>/<kind>:
// <namespace>/<name>, and the label it wrote by default before, whose
// value is the app alone. An app in a namespace other than Argo CD's own
// is written <namespace>_<name> in either.
const (
	trackingAnnotation = "argocd.argoproj.io/tracking-id"
	instanceLabel      = "app.kubernetes.io/instance"
)

// applicationVersion is the group and version of Argo CD's Application.
const applicationVersion = "argoproj.io/v1alpha1"

// generatePaths is the annotation of an Application that names the paths
// whose changes are its own. Argo CD v3.7.0 then asks whether the commits
// from the revision it last compared to the new one change those paths,
// and where they do not, its auto-sync compares the last operation's
// source alone, not its revision (controller/state.go,
// evaluateRevisionChanges; controller/appcontroller.go,
// alreadyAttemptedSync).
const generatePaths = "argocd.argoproj.io/manifest-generate-paths"

// tracked is the Application an object's marks name: its namespace, ""
// when the marks do not say, and its name. annotated says the tracking
// annotation named it; the label is Helm's too, as the release's name, so
// an app the label alone names counts only when it lists the object among
// its resources.
type tracked struct {
	namespace, name string
	annotated       bool
}

// trackingOf is the Application obj's marks name, and whether they name
// one: its tracking annotation when that names obj itself, else its
// instance label. An annotation that names another object was copied
// onto obj, and Argo CD does not count obj as its app's.
func trackingOf(obj *unstructured.Unstructured) (tracked, bool) {
	if app, ok := annotated(obj); ok {
		t := appOf(app)
		t.annotated = true
		return t, true
	}
	if app := obj.GetLabels()[instanceLabel]; app != "" {
		return appOf(app), true
	}
	return tracked{}, false
}

// annotated is the app obj's tracking annotation names, when it is well
// formed and names obj: its group, kind, namespace and name.
func annotated(obj *unstructured.Unstructured) (string, bool) {
	parts := strings.SplitN(obj.GetAnnotations()[trackingAnnotation], ":", 3)
	if len(parts) != 3 || parts[0] == "" {
		return "", false
	}
	gv, err := schema.ParseGroupVersion(obj.GetAPIVersion())
	if err != nil {
		return "", false
	}
	return parts[0], parts[1] == gv.Group+"/"+obj.GetKind() && parts[2] == obj.GetNamespace()+"/"+obj.GetName()
}

// appOf is the Application app names: <namespace>_<name>, or a name alone,
// in Argo CD's own namespace, which the object does not say.
func appOf(app string) tracked {
	if ns, name, ok := strings.Cut(app, "_"); ok {
		return tracked{namespace: ns, name: name}
	}
	return tracked{name: app}
}

// argoReader reads the Applications the objects of one read name, each once.
type argoReader struct {
	c    *Client
	apps dynamic.NamespaceableResourceInterface
	// none is why the cluster serves no Application, "" when it does.
	none string
	read map[tracked]found
}

// found is what argoReader found of the Applications one mark names: each
// Application of that name, or why it could not read them, unread, and
// absent, set when the cluster holds no such Application or none at all.
type found struct {
	apps   []application
	unread string
	absent bool
}

// application is what argoReader read of one Application: the reconciler of
// its facts, and the entries of its status.resources, from which each
// object takes its own sync status.
type application struct {
	rc        wire.Reconciler
	resources []map[string]any
}

// newArgo is the reader of c's Applications.
func newArgo(c *Client) *argoReader {
	a := &argoReader{c: c, read: map[tracked]found{}}
	m, err := c.Mapping(applicationVersion, "Application")
	if err != nil {
		a.none = "the cluster at " + c.Host + " serves no Argo CD Application: " + err.Error()
		return a
	}
	a.apps = c.Dynamic.Resource(m.Resource)
	return a
}

// reconcilers are the reconciler of each of f's objects that one applies,
// an Argo CD Application or a Flux Kustomization or HelmRelease
// (fluxOrArgo), each naming the file of its object.
func (f *files) reconcilers(ctx context.Context, c *Client) []wire.Reconciler {
	a, fl := newArgo(c), newFlux(c)
	var out []wire.Reconciler
	for i, obj := range f.objs {
		if rc, ok := fluxOrArgo(ctx, fl, a, obj); ok {
			rc.File = f.files[i].Path
			out = append(out, rc)
		}
	}
	return out
}

// reconcilerOf is the Application that applies obj, and whether one does:
// of the Applications its marks name, the one that lists obj in its
// status.resources (owns). One the annotation names that the plugin
// cannot read, or that the cluster does not hold, is a reconciler with
// Unread set; so is one the label names that it may not read. The label
// is Helm's too, so an Application it names counts only when it lists obj:
// one the cluster does not hold, a cluster that serves no Application, or
// an Application of that name that does not list obj, is none.
func (a *argoReader) reconcilerOf(ctx context.Context, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	t, ok := trackingOf(obj)
	if !ok {
		return wire.Reconciler{}, false
	}
	f, seen := a.read[t]
	if !seen {
		f = a.find(ctx, t)
		a.read[t] = f
	}
	if f.unread != "" {
		return wire.Reconciler{Kind: "Application", Namespace: t.namespace, Name: t.name, Unread: f.unread}, t.annotated || !f.absent
	}
	return f.owner(t, obj)
}

// owner is the Application of f, which t names, that applies obj, and
// whether one does: the one that lists obj, else for an annotation the
// one Application it names, and none for a label; several that list it,
// or for an annotation several of which none does, make a reconciler the
// plugin cannot read.
func (f found) owner(t tracked, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	var owners []application
	for _, app := range f.apps {
		if _, ok := entryOf(app.resources, obj); ok {
			owners = append(owners, app)
		}
	}
	switch {
	case len(owners) == 1:
		rc := owners[0].rc
		rc.Sync = syncOf(owners[0].resources, obj)
		return rc, true
	case !t.annotated && len(owners) == 0:
		return wire.Reconciler{}, false
	case len(f.apps) == 1:
		return f.apps[0].rc, true
	}
	unread := wire.Reconciler{Kind: "Application", Namespace: t.namespace, Name: t.name}
	unread.Unread = fmt.Sprintf("%d Applications are named %s, in the namespaces %s, and %d of them list the object", len(f.apps), t.name, strings.Join(namespacesOf(f.apps), ", "), len(owners))
	return unread, true
}

// find is each Application t names, and the facts the plugin reads from
// it: the one in t's namespace when t says, else every one of t's name.
func (a *argoReader) find(ctx context.Context, t tracked) found {
	if a.none != "" {
		return found{unread: a.none, absent: true}
	}
	items, err := a.get(ctx, t)
	switch {
	case apierrors.IsNotFound(err) || err == nil && len(items) == 0:
		return found{unread: "the cluster at " + a.c.Host + " holds no Application " + nameOfApp(t), absent: true}
	case apierrors.IsForbidden(err):
		return found{unread: "no permission to read it: " + err.Error()}
	case err != nil:
		return found{unread: err.Error()}
	}
	var out found
	for _, item := range items {
		app := application{rc: wire.Reconciler{Kind: "Application", Namespace: item.GetNamespace(), Name: t.name}}
		facts(&app.rc, item.Object)
		app.resources = maps(item.Object, "status", "resources")
		out.apps = append(out.apps, app)
	}
	return out
}

// get is the Applications t names: the one in its namespace when t says,
// else each of its name in any namespace.
func (a *argoReader) get(ctx context.Context, t tracked) ([]unstructured.Unstructured, error) {
	if t.namespace != "" {
		app, err := a.apps.Namespace(t.namespace).Get(ctx, t.name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return []unstructured.Unstructured{*app}, nil
	}
	l, err := a.apps.List(ctx, metav1.ListOptions{FieldSelector: "metadata.name=" + t.name})
	if err != nil {
		return nil, err
	}
	return l.Items, nil
}

// namespacesOf are the namespaces of apps, for a message.
func namespacesOf(apps []application) []string {
	out := make([]string, len(apps))
	for i, app := range apps {
		out[i] = app.rc.Namespace
	}
	return out
}

// nameOfApp names t in a message.
func nameOfApp(t tracked) string {
	if t.namespace == "" {
		return t.name
	}
	return t.namespace + "/" + t.name
}

// facts sets rc's facts from app, an Application as Argo CD v3 writes it:
// its sources; the revision it applied from each, which is the newest
// entry of status.history, since Argo CD adds an entry there only for a
// sync that completed, and status.sync's revision moves to a new commit at
// a refresh, before any sync; the revision its last operation ran for; its
// sync policy; its last operation's phase; and the revision it last
// compared the live objects with, status.sync's, of which its orphans are.
// A source the newest entry gives no revision, as in an empty history,
// takes its applied revision from the last operation when that succeeded
// as a whole sync (appliedAt). The sources are the entry's own when it
// records them, since the spec may have changed since that sync, and then
// a repository the spec added since has no revision. Each of the three
// records pairs its revisions with its own sources, not with these
// (alignedOf). Whether its auto-sync may count its last operation as one
// of any revision is anyRevision's.
func facts(rc *wire.Reconciler, app map[string]any) {
	var last map[string]any
	if history := maps(app, "status", "history"); len(history) > 0 {
		last = history[len(history)-1]
	}
	sources, several := sourcesOf(last, maps(app, "spec", "sources")), true
	if len(sources) == 0 {
		sources, several = sourceOf(last, app), false
	}
	result, _ := valueAt(app, "status", "operationState", "syncResult").(map[string]any)
	sync, _ := valueAt(app, "status", "sync").(map[string]any)
	comparedTo, _ := valueAt(sync, "comparedTo").(map[string]any)
	history, operated, compared := alignedOf(last, last, several), alignedOf(result, result, several), alignedOf(comparedTo, sync, several)
	rc.Phase = str(app, "status", "operationState", "phase")
	rc.AnyRevision = new(anyRevision(app, rc.Phase))
	synced := rc.Phase == "Succeeded" && wholeSync(app)
	for i, s := range sources {
		op := operated.revisionOf(sources, i)
		rc.Sources = append(rc.Sources, wire.ReconcilerSource{Repository: str(s, "repoURL"), Revision: appliedAt(history.revisionOf(sources, i), op, synced), Operated: op, Compared: compared.revisionOf(sources, i)})
	}
	if auto, ok := valueAt(app, "spec", "syncPolicy", "automated").(map[string]any); ok {
		rc.Automated = auto["enabled"] != false
		rc.SelfHeal, rc.Prune = auto["selfHeal"] == true, auto["prune"] == true
	}
}

// aligned is a record's sources and the revisions Argo CD v3.7.0 pairs
// with them by index: a history entry's sources and revisions
// (controller/state.go, persistRevisionHistory), syncResult's
// (controller/sync.go, newSyncOperationResult and SyncAppState), and
// status.sync.comparedTo's sources with status.sync's revisions
// (controller/state.go, CompareAppState). Each is written at its own time,
// so their orders differ once the spec's sources change between them.
type aligned struct {
	sources   []map[string]any
	revisions []string
}

// alignedOf is the aligned record of the sources of, and the revisions of
// revs: sources and revisions for an Application of several, else source
// and revision. An Application of one source pairs nothing with a record
// of several, whose source Argo CD fills with the first of them and pairs
// with no revision.
func alignedOf(of, revs map[string]any, several bool) aligned {
	if several {
		return aligned{maps(of, "sources"), strs(revs, "revisions")}
	}
	s, ok := valueAt(of, "source").(map[string]any)
	if !ok || len(maps(of, "sources")) > 0 {
		return aligned{}
	}
	return aligned{[]map[string]any{s}, []string{str(revs, "revision")}}
}

// revisionOf is the revision a records for own[i]: that of the one source
// of a's that is own[i] (sameSource), and "" when a's sources and
// revisions differ in length, or when none of its sources or more than one
// is own[i], since a revision paired by guess may be another
// repository's.
func (a aligned) revisionOf(own []map[string]any, i int) string {
	if len(a.sources) != len(a.revisions) {
		return ""
	}
	found := -1
	for j := range a.sources {
		if !sameSource(own, i, a.sources, j) {
			continue
		}
		if found >= 0 {
			return ""
		}
		found = j
	}
	if found < 0 {
		return ""
	}
	return a.revisions[found]
}

// sameSource reports whether theirs[j] is own[i]: of its repository, as
// Argo CD compares repositories (repourl.Normal), and where either list
// holds another source of that repository, of its path, chart and ref
// too, which tell two sources of one repository apart. A repository is
// compared in that form, never by spelling, so a URL respelled between
// two records, with or without .git, still counts as the source of the
// same repository it was.
func sameSource(own []map[string]any, i int, theirs []map[string]any, j int) bool {
	repo := repourl.Normal(str(own[i], "repoURL"))
	if repourl.Normal(str(theirs[j], "repoURL")) != repo {
		return false
	}
	if ofRepository(own, repo) == 1 && ofRepository(theirs, repo) == 1 {
		return true
	}
	for _, key := range []string{"path", "chart", "ref"} {
		if str(own[i], key) != str(theirs[j], key) {
			return false
		}
	}
	return true
}

// ofRepository is how many of sources are of the repository repo, which
// is in the form repourl.Normal writes.
func ofRepository(sources []map[string]any, repo string) int {
	n := 0
	for _, s := range sources {
		if repourl.Normal(str(s, "repoURL")) == repo {
			n++
		}
	}
	return n
}

// sourcesOf is the sources of an Application of sources whose newest
// history entry is last: the entry's own when it records them, with each
// of spec, the spec's, whose repository the entry lacks after them, else
// spec. A repository is compared as sameSource compares it.
func sourcesOf(last map[string]any, spec []map[string]any) []map[string]any {
	own := maps(last, "sources")
	if len(own) == 0 {
		return spec
	}
	for _, s := range spec {
		if ofRepository(own, repourl.Normal(str(s, "repoURL"))) == 0 {
			own = append(own, s)
		}
	}
	return own
}

// sourceOf is the source of an Application of one source, app, whose
// newest history entry is last: the entry's when it records one, else
// the spec's, and none when neither is a mapping.
func sourceOf(last, app map[string]any) []map[string]any {
	if s, ok := valueAt(last, "source").(map[string]any); ok {
		return []map[string]any{s}
	}
	if s, ok := valueAt(app, "spec", "source").(map[string]any); ok {
		return []map[string]any{s}
	}
	return nil
}

// anyRevision reports whether the auto-sync of app, whose last operation
// is of phase, may count that operation as one of any revision, as Argo
// CD v3.7.0 does in two cases. app sets generatePaths to a path, which
// Argo CD reads only when it is not empty. Or the operation completed,
// Succeeded, Failed or Error, with no syncResult: alreadyAttemptedSync
// then counts it attempted whatever the revision, a syncResult of the
// wrong shape too, since Argo CD could not have written one.
func anyRevision(app map[string]any, phase string) bool {
	if str(app, "metadata", "annotations", generatePaths) != "" {
		return true
	}
	if _, ok := valueAt(app, "status", "operationState", "syncResult").(map[string]any); ok {
		return false
	}
	return phase == "Succeeded" || phase == "Failed" || phase == "Error"
}

// appliedAt is the revision a source applied: history, the newest history
// entry's, else operated, the last operation's, when synced, that
// operation having completed a sync Argo CD records in the history
// (wholeSync); "" when neither gives one. The history is empty in an
// Application of revisionHistoryLimit 0 and in one never synced, and its
// newest entry gives no revision to a source added, or moved between
// source and sources, since that sync.
func appliedAt(history, operated string, synced bool) string {
	if history != "" || !synced {
		return history
	}
	return operated
}

// wholeSync reports whether app's last operation is a sync Argo CD v3.7.0
// records in status.history when it succeeds: no dry run, and of every
// resource, not of the ones operation.sync.resources names
// (controller/sync.go, SyncAppState, the guard before
// persistRevisionHistory). Such an operation applied its revision; a dry
// run applied nothing, and a sync of some resources applied it to those
// alone. Argo CD leaves out a false dryRun and an empty list of resources,
// so a value of another shape, or no operation.sync, is no whole sync.
func wholeSync(app map[string]any) bool {
	sync, ok := valueAt(app, "status", "operationState", "operation", "sync").(map[string]any)
	if !ok || sync["dryRun"] != nil && sync["dryRun"] != false {
		return false
	}
	resources, has := sync["resources"]
	l, isList := resources.([]any)
	return !has || isList && len(l) == 0
}

// syncOf is obj's own sync status among resources, an Application's
// status.resources: the status of obj's entry (entryOf), "" when there is
// none.
func syncOf(resources []map[string]any, obj *unstructured.Unstructured) string {
	e, _ := entryOf(resources, obj)
	return str(e, "status")
}

// entryOf is obj's entry among resources, an Application's
// status.resources: the one of obj's group, kind, namespace and name, and
// whether there is one.
func entryOf(resources []map[string]any, obj *unstructured.Unstructured) (map[string]any, bool) {
	gv, _ := schema.ParseGroupVersion(obj.GetAPIVersion())
	for _, r := range resources {
		if str(r, "group") == gv.Group && str(r, "kind") == obj.GetKind() && str(r, "namespace") == obj.GetNamespace() && str(r, "name") == obj.GetName() {
			return r, true
		}
	}
	return nil, false
}

// valueAt is the value at path in m, nil when a step is missing or no map.
func valueAt(m map[string]any, path ...string) any {
	var v any = m
	for _, p := range path {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = mm[p]
	}
	return v
}

// str is the string at path in m, "" when there is none.
func str(m map[string]any, path ...string) string {
	s, _ := valueAt(m, path...).(string)
	return s
}

// strs are the strings of the list at path in m, "" for an item that is
// no string.
func strs(m map[string]any, path ...string) []string {
	l, _ := valueAt(m, path...).([]any)
	out := make([]string, len(l))
	for i, v := range l {
		out[i], _ = v.(string)
	}
	return out
}

// maps are the maps of the list at path in m, an empty one for an item
// that is no map.
func maps(m map[string]any, path ...string) []map[string]any {
	l, _ := valueAt(m, path...).([]any)
	out := make([]map[string]any, len(l))
	for i, v := range l {
		out[i], _ = v.(map[string]any)
	}
	return out
}
