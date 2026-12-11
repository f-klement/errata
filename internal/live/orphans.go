package live

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/provider"
)

// Orphans names the reconciler whose orphans an entry lists: the objects
// it tracks in the live system that the checked commit no longer holds.
// Application is an Argo CD Application, as <namespace>/<name>.
// Kustomization and HelmRelease name a Flux reconciler the same way, which
// the entry skips: Flux keeps no list of its orphans to read.
type Orphans struct {
	Application   string `json:"application,omitempty"`
	Kustomization string `json:"kustomization,omitempty"`
	HelmRelease   string `json:"helmrelease,omitempty"`
}

// applicationVersion is the group and version of Argo CD's Application.
const applicationVersion = "argoproj.io/v1alpha1"

// syncOptions is the annotation in which an object tells Argo CD how to
// sync it; Prune=false in it keeps the object when git no longer holds it,
// and Prune=confirm keeps it until someone confirms the prune.
const syncOptions = "argocd.argoproj.io/sync-options"

// buildOrphans is the extractor of a spec with orphans, which reads p.
func buildOrphans(s Spec, p provider.Provider) (check.Extractor, error) {
	o := *s.Orphans
	switch {
	case selectsBeside(s):
		return nil, fmt.Errorf("%s: orphans lists the objects its reconciler tracks itself; leave out object, path, container, port, volume and pinned", Key)
	case named(o) != 1:
		return nil, fmt.Errorf("%s: orphans names one reconciler: application, kustomization or helmrelease", Key)
	case o.Kustomization != "":
		return &orphansExtractor{s: s, flux: "Kustomization " + o.Kustomization, provider: p}, nil
	case o.HelmRelease != "":
		return &orphansExtractor{s: s, flux: "HelmRelease " + o.HelmRelease, provider: p}, nil
	}
	ns, name, ok := strings.Cut(o.Application, "/")
	if !ok || ns == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("%s: orphans.application is %q; write the Application as <namespace>/<name>, such as argocd/shop", Key, o.Application)
	}
	return &orphansExtractor{s: s, namespace: ns, name: name, provider: p}, nil
}

// selectsBeside reports whether s selects objects or values beside its
// orphans, which an entry with orphans may not.
func selectsBeside(s Spec) bool {
	return s.Path != "" || s.Container != "" || s.Port != "" || s.Volume != "" || len(s.Object) > 0 || s.Pinned != nil
}

// named is how many reconcilers o names.
func named(o Orphans) int {
	n := 0
	for _, v := range []string{o.Application, o.Kustomization, o.HelmRelease} {
		if v != "" {
			n++
		}
	}
	return n
}

// orphansExtractor runs one entry with orphans: of the Application
// namespace/name, or of the Flux reconciler flux names, read through
// provider.
type orphansExtractor struct {
	s               Spec
	namespace, name string
	flux            string
	provider        provider.Provider
}

// Extract is ExtractWith: the extractor reads no other extractor's values.
func (x *orphansExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return x.ExtractWith(ctx, root, nil)
}

// ExtractWith returns a value for each orphan of the Application: its
// kind, namespace and name, and why it stays, at its reply path. A Flux
// reconciler skips the rule, since Flux keeps no list of its orphans.
//
// The Application's list is of the revision it last compared, so it is
// read as the checked commit's only when that is the checked commit; an
// Application errata cannot place against the checked commit makes the
// rule unknown or skipped (listed) whatever its values, since a list of
// another commit may lack an orphan of this one, and no orphans would pass
// the rule. The values come with check.Unsettled when an orphan's
// Application will prune it on its own (orphanState), which sets aside
// those orphans' values alone, so a rule they make false is pending,
// skipped or unknown as the reconciler model's table says (ADR 0034), and
// the check awaits the Application while it is pending (check.Await).
func (x *orphansExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	if err := unwitnessed(ctx, "orphans"); err != nil {
		return nil, err
	}
	if x.flux != "" {
		return nil, &check.Unreached{Gap: x.flux + " is Flux's, which deletes an orphan at its next apply when it prunes and otherwise drops it from its inventory, so no list errata can read names it; errata lists the orphans of an Argo CD Application alone"}
	}
	r, why := readerOf(x.provider)
	if why != "" {
		return nil, fmt.Errorf("%s: %s", Key, why)
	}
	rd := reads{r: r, name: x.provider.Name(), namespace: x.namespace, maxBytes: core.MaxBytes(x.s.MaxBytes)}
	objs, err := rd.read(ctx, provider.Query{APIVersion: applicationVersion, Kind: "Application", Namespace: x.namespace, Name: x.name, Orphans: true})
	if err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, fmt.Errorf("%s: %s returned no Application %s/%s", Key, rd.name, x.namespace, x.name)
	}
	repo, src, err := listed(ctx, root, objs[0])
	if err != nil {
		return nil, err
	}
	vs, j := orphanValues(ctx, root, repo, objs[0], src, objs[1:])
	if j.state == "" {
		return vs, nil
	}
	// No row here awaits a comparison: listed passed only an Application
	// that compared the checked commit.
	if j.becomes == check.DriftPending {
		check.Await(ctx, check.Awaited{Reconciler: nameOf(objs[0].Reconciler), Commit: repo.checked()})
	}
	return nil, &check.Unsettled{Values: vs, State: j.state, Becomes: j.becomes, Objects: j.objects, Settled: j.settled}
}

// orphanValues is a value for each of orphans, which the Application app
// tracks, and the judgement of them all, as reconcile joins a read's: each
// orphan gets its own row (orphanState), at its own file, so one a Prune
// option keeps or whose Application will not prune it stays, an erratum,
// and the rule sets aside only the others (combined, check.Unsettled).
func orphanValues(ctx context.Context, root string, repo repository, app provider.Object, src provider.ReconcilerSource, orphans []provider.Object) ([]check.Value, judgement) {
	vs := make([]check.Value, len(orphans))
	rows := make([]judgement, len(orphans))
	kept := map[string]bool{}
	for i, o := range orphans {
		why, j := orphanState(ctx, root, repo, app, src, o)
		vs[i] = check.Value{Text: objectName(o) + ": " + why, At: check.Location{File: o.File, Missing: true}}
		rows[i] = j
		if j.state == "" {
			kept[o.File] = true
		}
	}
	return vs, combined(orphans, rows, kept)
}

// listed is the checked repository and the source of app, the Application
// whose orphans were read, that is this repository, when app's list of
// orphans is the checked commit's: the revision it last compared from that
// source is the checked commit. Otherwise it is why not, as an error that
// makes the rule unknown, or a check.Unreached that skips it (factsOf,
// thisSource, comparedChecked).
func listed(ctx context.Context, root string, app provider.Object) (repository, provider.ReconcilerSource, error) {
	r, err := factsOf(app)
	if err != nil {
		return repository{}, provider.ReconcilerSource{}, err
	}
	repo, err := check.Shared(ctx, repoKey{root, check.Base(ctx)}, func() (repository, error) { return readRepository(ctx, root) })
	if err != nil {
		return repository{}, provider.ReconcilerSource{}, fmt.Errorf("%s: errata cannot read the checked commit, so it cannot tell whether %s compared it: %w", Key, nameOf(r), err)
	}
	src, err := thisSource(repo, r)
	if err == nil {
		err = comparedChecked(ctx, root, repo, r, src)
	}
	return repo, src, err
}

// factsOf is the facts the read names of app, or why errata cannot judge
// its orphans by them, which makes the rule unknown: none, as a plugin of
// protocol 2 or 3 names; facts of another reconciler, as a selector's read
// of a child Application names its parent; a reconciler the plugin could
// not read; or a sync status of neither Synced nor OutOfSync, which a
// comparison that failed leaves, and its list of resources with it.
func factsOf(app provider.Object) (*provider.Reconciler, error) {
	r := app.Reconciler
	switch {
	case r == nil:
		return nil, fmt.Errorf("%s: the read names no facts of Application %s/%s, so errata cannot tell which commit its orphans are of; a plugin of protocol 4 names them", Key, app.Namespace, app.Name)
	case r.Kind != app.Kind || r.Namespace != app.Namespace || r.Name != app.Name:
		return nil, fmt.Errorf("%s: the read names the facts of %s for %s %s/%s, so errata cannot tell which commit its orphans are of", Key, nameOf(r), app.Kind, app.Namespace, app.Name)
	case r.Unread != "":
		return nil, fmt.Errorf("%s: %s cannot be read: %s", Key, nameOf(r), r.Unread)
	case r.Sync != "Synced" && r.Sync != "OutOfSync":
		return nil, fmt.Errorf("%s: %s reports the sync status %q, neither Synced nor OutOfSync, so its last comparison did not finish and its orphans are not known", Key, nameOf(r), r.Sync)
	}
	return r, nil
}

// thisSource is r's source that is repo, as judge finds it: a source with
// no repository makes the rule unknown, and none that is repo skips it.
func thisSource(repo repository, r *provider.Reconciler) (provider.ReconcilerSource, error) {
	src, ok := repo.source(r.Sources)
	switch {
	case !ok && unnamed(r.Sources):
		return src, fmt.Errorf("%s: %s reports no repository for what it syncs from, so errata cannot tell whether its orphans are this repository's", Key, nameOf(r))
	case !ok:
		return src, &check.Unreached{Gap: fmt.Sprintf("%s syncs from %s, and none of them is this repository, %s", nameOf(r), repositories(sourcesOf(r.Sources)), repositories(repo.remotes))}
	}
	return src, nil
}

// comparedChecked is nil when r last compared src at the checked commit,
// so its list of orphans is that commit's. A list of another commit may
// lack an orphan of this one, so it is never read as the checked commit's:
// no revision compared, or an ancestor of the checked commit, which Argo
// CD has not compared yet, makes the rule unknown, and a revision that is
// neither the checked commit nor an ancestor of it skips it, as the
// table's row of such a revision does. The ancestor's unknown awaits r
// (check.Awaiting), since its next comparison may be of the checked
// commit.
func comparedChecked(ctx context.Context, root string, repo repository, r *provider.Reconciler, src provider.ReconcilerSource) error {
	switch {
	case src.Compared == "":
		return fmt.Errorf("%s: %s reports no revision it compared from this repository, so errata cannot tell which commit its orphans are of", Key, nameOf(r))
	case strings.EqualFold(src.Compared, repo.commit):
		return nil
	}
	ancestor, why, err := repo.ancestor(ctx, root, src.Compared)
	switch {
	case err != nil:
		return fmt.Errorf("%s: %s compared %s, and errata cannot tell whether it is an ancestor of the checked commit %s: %w", Key, nameOf(r), src.Compared, repo.checked(), err)
	case ancestor:
		return &check.Awaiting{
			Err:     fmt.Errorf("%s: %s last compared %s, an ancestor of the checked commit %s, so its orphans are of that commit, and errata cannot tell which the checked commit leaves until it compares that", Key, nameOf(r), src.Compared, repo.checked()),
			Awaited: check.Awaited{Reconciler: nameOf(r), Commit: repo.checked()},
		}
	}
	return &check.Unreached{Gap: fmt.Sprintf("%s compared %s, which is neither the checked commit %s nor an ancestor of it%s", nameOf(r), src.Compared, repo.checked(), why)}
}

// orphanState is why o, an orphan of the Application app, stays, and the
// row of the table app's reconciler r meets for it. An orphan a Prune
// option keeps (keptBy), of an Application that does not prune on its own
// or whose auto-sync does not run (autoSyncHalted), stays: settled, an
// erratum. Any other is judged by the revision its Application applied, as
// drift is (byRevision): false after a failed operation of the checked
// commit, pending while it applied an ancestor, and once it applied the
// checked commit, pending while it self heals, whose next sync prunes it.
func orphanState(ctx context.Context, root string, repo repository, app provider.Object, src provider.ReconcilerSource, o provider.Object) (string, judgement) {
	r := *app.Reconciler
	if why, ok := keptBy(o, app.Doc); ok {
		return why, judgement{}
	}
	if !r.Automated || !r.Prunes {
		return "the Application does not prune", judgement{}
	}
	if why := autoSyncHalted(r, app.Doc); why != "" {
		return "the Application prunes, and its auto-sync does not run: " + why, judgement{}
	}
	// byRevision judges both: past its row for a failed operation of the
	// checked commit, which Argo CD's auto-sync never retries (argo-cd
	// controller/appcontroller.go, autoSync, alreadyAttempted), an orphan
	// left after the Application applied the checked commit is pending
	// while it reports OutOfSync and self heals, since Argo CD syncs again
	// with prune, as atChecked reads drift (owner, #340 Q1).
	why := "the Application prunes, and has not applied the checked commit"
	if strings.EqualFold(src.Revision, repo.commit) {
		why = "the Application prunes, and left it when it applied the checked commit"
	}
	return why, byRevision(ctx, root, repo, r, src)
}

// keptBy is why a Prune option keeps o from the prune, and whether one
// does: Prune=false, or Prune=confirm, which waits for someone to confirm
// it. As Argo CD reads it (gitops-engine pkg/sync/sync_context.go,
// isPruningDisabled), the first Prune option of o's annotation decides,
// so its Prune=true overrides the Application's, and otherwise the first
// of app's spec.syncPolicy.syncOptions, which Argo CD gives each sync.
func keptBy(o provider.Object, app map[string]any) (string, bool) {
	meta, _ := o.Doc["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	opts, _ := annotations[syncOptions].(string)
	var own []string
	for opt := range strings.SplitSeq(opts, ",") {
		own = append(own, strings.TrimSpace(opt))
	}
	if v, ok := pruneOption(own); ok {
		return "its annotation " + syncOptions + ": Prune=" + v + " keeps it", keeps(v)
	}
	list, _ := syncPolicy(app)["syncOptions"].([]any)
	appOpts := make([]string, len(list))
	for i, opt := range list {
		appOpts[i], _ = opt.(string)
	}
	v, ok := pruneOption(appOpts)
	return "the Application's sync option Prune=" + v + " keeps it", ok && keeps(v)
}

// pruneOption is the value of the first Prune option of opts, and whether
// there is one.
func pruneOption(opts []string) (string, bool) {
	for _, opt := range opts {
		if v, ok := strings.CutPrefix(opt, "Prune="); ok {
			return v, true
		}
	}
	return "", false
}

// keeps reports whether the Prune option v keeps an object from a prune.
func keeps(v string) bool {
	return v == "false" || v == "confirm"
}

// syncPolicy is app's spec.syncPolicy, nil when it has none.
func syncPolicy(app map[string]any) map[string]any {
	spec, _ := app["spec"].(map[string]any)
	policy, _ := spec["syncPolicy"].(map[string]any)
	return policy
}

// autoSyncHalted is why the auto-sync of r, which prunes, does not run, or
// "" when it may. Argo CD syncs on its own only an Application it reports
// OutOfSync, and, unless spec.syncPolicy.automated.allowEmpty is true,
// never one whose every entry of status.resources requires pruning, since
// that sync would delete all it tracks (argo-cd
// controller/appcontroller.go, autoSync).
func autoSyncHalted(r provider.Reconciler, app map[string]any) string {
	automated, _ := syncPolicy(app)["automated"].(map[string]any)
	status, _ := app["status"].(map[string]any)
	resources, _ := status["resources"].([]any)
	switch {
	case r.Sync != "OutOfSync":
		return "it reports " + r.Sync + ", and syncs on its own only when OutOfSync"
	case automated["allowEmpty"] == true:
		return ""
	case !slices.ContainsFunc(resources, func(e any) bool { m, _ := e.(map[string]any); return m["requiresPruning"] != true }):
		return "every object it tracks requires pruning, and without allowEmpty it never syncs away all it tracks"
	}
	return ""
}

// objectName names o in a value: its kind, namespace and name, or its kind
// and name when it has no namespace.
func objectName(o provider.Object) string {
	if o.Namespace == "" {
		return o.Kind + " " + o.Name
	}
	return o.Kind + " " + o.Namespace + "/" + o.Name
}
