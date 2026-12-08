package cluster

import (
	"context"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The labels by which Flux marks the objects it applies: kustomize-
// controller writes the Kustomization's name and namespace on each object
// of its build, and helm-controller the HelmRelease's on each object of a
// release, through its origin labels post renderer
// (helm-controller internal/postrender/build.go, NewOriginLabels).
const (
	kustomizationNameLabel      = "kustomize.toolkit.fluxcd.io/name"
	kustomizationNamespaceLabel = "kustomize.toolkit.fluxcd.io/namespace"
	helmReleaseNameLabel        = "helm.toolkit.fluxcd.io/name"
	helmReleaseNamespaceLabel   = "helm.toolkit.fluxcd.io/namespace"
)

// The marks an object carries, as a label or an annotation, that change
// what Flux does to it: kustomize-controller applies no object whose
// reconcile is disabled, and overwrites no field of one whose ssa is
// IfNotPresent or Ignore; it deletes no object whose prune is disabled;
// helm-controller repairs no drift in one whose driftDetection is
// disabled.
const (
	reconcileMark      = "kustomize.toolkit.fluxcd.io/reconcile"
	ssaMark            = "kustomize.toolkit.fluxcd.io/ssa"
	pruneMark          = "kustomize.toolkit.fluxcd.io/prune"
	driftDetectionMark = "helm.toolkit.fluxcd.io/driftDetection"
)

// The Flux kinds the plugin reads, each in its stable version: a cluster
// that serves none of that version holds no reconciler the plugin can
// read.
var fluxVersions = map[string]string{
	"Kustomization": "kustomize.toolkit.fluxcd.io/v1",
	"HelmRelease":   "helm.toolkit.fluxcd.io/v2",
	"GitRepository": "source.toolkit.fluxcd.io/v1",
}

// fluxRef names one Flux object: its kind, namespace and name.
type fluxRef struct {
	kind, namespace, name string
}

// String names r in a message.
func (r fluxRef) String() string { return r.kind + " " + r.namespace + "/" + r.name }

// fluxReader reads the Flux objects the objects of one read name, each
// once.
type fluxReader struct {
	c    *Client
	read map[fluxRef]fluxFound
}

// fluxFound is one Flux object as the reader got it, or why it could not.
type fluxFound struct {
	obj    *unstructured.Unstructured
	unread string
}

// newFlux is the reader of c's Flux objects.
func newFlux(c *Client) *fluxReader {
	return &fluxReader{c: c, read: map[fluxRef]fluxFound{}}
}

// fluxMarks is the Flux object obj's labels name, and whether they name
// one; why, when set, is why the plugin cannot tell which: a name label
// with no name, a name without its namespace, or the marks of both a
// Kustomization and a HelmRelease, one of which was copied onto obj.
func fluxMarks(obj *unstructured.Unstructured) (ref fluxRef, marked bool, why string) {
	labels := obj.GetLabels()
	k, isK := labels[kustomizationNameLabel]
	h, isH := labels[helmReleaseNameLabel]
	switch {
	case !isK && !isH:
		return fluxRef{}, false, ""
	case isK && isH:
		return fluxRef{kind: "HelmRelease", namespace: labels[helmReleaseNamespaceLabel], name: h}, true,
			"the object carries the labels of Kustomization " + k + " and of HelmRelease " + h + ", and only one of them applies it"
	case isH:
		ref = fluxRef{kind: "HelmRelease", namespace: labels[helmReleaseNamespaceLabel], name: h}
	default:
		ref = fluxRef{kind: "Kustomization", namespace: labels[kustomizationNamespaceLabel], name: k}
	}
	switch {
	case ref.name == "":
		return ref, true, "the object's labels name a " + ref.kind + " with an empty name"
	case ref.namespace == "":
		return ref, true, "the object's labels name " + ref.kind + " " + ref.name + " without its namespace"
	}
	return ref, true, ""
}

// reconcilerOf is the Flux object that applies obj, and whether one does.
// A mark that names one the plugin cannot read, or cannot tell, is a
// reconciler with Unread set: Flux's labels are its own, so unlike Argo
// CD's instance label they name no Helm release. An object whose owner
// keeps an inventory that does not list it is applied by none, as an
// object left behind with its labels when git dropped it under prune:
// false.
func (f *fluxReader) reconcilerOf(ctx context.Context, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	ref, marked, why := fluxMarks(obj)
	if !marked {
		return wire.Reconciler{}, false
	}
	if why == "" {
		if app, ok := annotated(obj); ok {
			why = "the object carries the labels of " + ref.String() + " and Argo CD's tracking annotation of Application " + app + ", and only one of them applies it"
		}
	}
	if why != "" {
		return unreadFlux(ref, why), true
	}
	if ref.kind == "HelmRelease" {
		return f.helmRelease(ctx, ref, obj)
	}
	return f.kustomization(ctx, ref, obj)
}

// unreadFlux is ref as a reconciler the plugin cannot read, for why.
func unreadFlux(ref fluxRef, why string) wire.Reconciler {
	return wire.Reconciler{Kind: ref.kind, Namespace: ref.namespace, Name: ref.name, Unread: why}
}

// kustomization is the Kustomization ref, the one obj's labels name, as
// obj's reconciler, and whether it applies obj (lists).
func (f *fluxReader) kustomization(ctx context.Context, ref fluxRef, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	got := f.get(ctx, ref)
	if got.unread != "" {
		return unreadFlux(ref, got.unread), true
	}
	ks := got.obj.Object
	switch listed, why := lists(ks, obj); {
	case why != "":
		return unreadFlux(ref, why), true
	case !listed:
		return wire.Reconciler{}, false
	}
	rc := wire.Reconciler{Kind: ref.kind, Namespace: ref.namespace, Name: ref.name, AnyRevision: new(false)}
	repository, why := f.source(ctx, ref.namespace, valueAt(ks, "spec", "sourceRef"))
	if why != "" {
		return unreadFlux(ref, why), true
	}
	rc.Sources = []wire.ReconcilerSource{{
		Repository: repository,
		Revision:   commitOf(str(ks, "status", "lastAppliedRevision")),
		Operated:   commitOf(str(ks, "status", "lastAttemptedRevision")),
	}}
	rc.Phase = readyPhase(ks)
	suspended := valueAt(ks, "spec", "suspend") == true
	disabled := marked(obj, reconcileMark, "disabled")
	rc.Automated = !suspended && !disabled
	rc.SelfHeal = rc.Automated && !marked(obj, ssaMark, "IfNotPresent", "Ignore")
	rc.Prune = valueAt(ks, "spec", "prune") == true && !disabled && !marked(obj, pruneMark, "disabled")
	rc.Sync = "OutOfSync"
	rc.Interval = intervalOf(ks)
	return rc, true
}

// helmRelease is the HelmRelease ref, the one obj's labels name, as obj's
// reconciler, and whether it applies obj (lists). A release's objects come
// from its spec, the chart and values it names, and the commit of a
// repository that spec comes from is the one the Kustomization that
// applies the HelmRelease applied: the facts of a HelmRelease are that
// Kustomization's (kustomization), read for the HelmRelease object, with
// the release's own state on top (releaseFacts). A HelmRelease no
// Kustomization applies, as one applied by hand, comes from no commit the
// plugin can name, and is a reconciler it cannot read.
func (f *fluxReader) helmRelease(ctx context.Context, ref fluxRef, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	got := f.get(ctx, ref)
	if got.unread != "" {
		return unreadFlux(ref, got.unread), true
	}
	switch listed, why := lists(got.obj.Object, obj); {
	case why != "":
		return unreadFlux(ref, why), true
	case !listed:
		return wire.Reconciler{}, false
	}
	ksRef, marked, why := fluxMarks(got.obj)
	switch {
	case !marked:
		return unreadFlux(ref, "no Kustomization's labels mark it, so no commit of a repository names its spec"), true
	case why != "":
		return unreadFlux(ref, why), true
	case ksRef.kind != "Kustomization":
		return unreadFlux(ref, "its labels name "+ksRef.String()+", and a HelmRelease that another release applies names no commit of a repository"), true
	}
	ks, ok := f.kustomization(ctx, ksRef, got.obj)
	switch {
	case !ok:
		return unreadFlux(ref, ksRef.String()+", which its labels name, does not list it in its inventory"), true
	case ks.Unread != "":
		return unreadFlux(ref, ksRef.String()+", which applies it, cannot be read: "+ks.Unread), true
	}
	return releaseFacts(ref, got.obj, ks, obj), true
}

// releaseFacts are the facts of the HelmRelease hr, named ref, that
// applies obj, whose spec the Kustomization ks applied. The release
// applied ks's revision once helm-controller has attempted hr's current
// generation and it is Ready; while it has not, or after it failed, the
// release runs an older spec, of a commit no status names, and so its
// revision is "". So is the revision of a release whose chart comes from
// a git repository or a bucket (chartFromSource): source-controller
// rebuilds such a chart only when its version changes, so a commit that
// changes its templates alone is never released, at any generation. A
// failed Kustomization is the failure of the chain, for the commit it
// last attempted, before the release's own. helm-controller
// repairs drift only with spec.driftDetection.mode enabled, and an ignore
// rule there may leave any field alone, so a release with one does not
// self-heal.
func releaseFacts(ref fluxRef, hr *unstructured.Unstructured, ks wire.Reconciler, obj *unstructured.Unstructured) wire.Reconciler {
	rc := wire.Reconciler{Kind: ref.kind, Namespace: ref.namespace, Name: ref.name, AnyRevision: new(false)}
	attempted := hr.GetGeneration() > 0 && intAt(hr.Object, "status", "lastAttemptedGeneration") == hr.GetGeneration()
	src := wire.ReconcilerSource{Repository: ks.Sources[0].Repository}
	rc.Phase = readyPhase(hr.Object)
	if attempted {
		src.Operated = ks.Sources[0].Revision
		if rc.Phase == "Succeeded" && !chartFromSource(hr.Object) {
			src.Revision = ks.Sources[0].Revision
		}
	}
	if ks.Phase == "Failed" {
		rc.Phase, src.Operated = "Failed", ks.Sources[0].Operated
	}
	rc.Sources = []wire.ReconcilerSource{src}
	suspended := valueAt(hr.Object, "spec", "suspend") == true
	rc.Automated = ks.Automated && !suspended
	rc.SelfHeal = rc.Automated && repairsDrift(hr.Object, obj)
	rc.Prune = true // a Helm upgrade deletes what the chart no longer renders
	rc.Sync = "OutOfSync"
	rc.Interval = intervalOf(hr.Object)
	return rc
}

// repairsDrift reports whether the HelmRelease hr repairs drift in obj:
// spec.driftDetection.mode enabled, no ignore rule, and obj not marked
// driftDetection: disabled.
func repairsDrift(hr map[string]any, obj *unstructured.Unstructured) bool {
	return str(hr, "spec", "driftDetection", "mode") == "enabled" &&
		valueAt(hr, "spec", "driftDetection", "ignore") == nil && !marked(obj, driftDetectionMark, "disabled")
}

// chartFromSource reports whether the HelmRelease hr's chart is built from
// a source's files: spec.chart.spec.sourceRef a GitRepository or a Bucket,
// or spec.chartRef a HelmChart, whose source the plugin does not read. A
// chart from a HelmRepository or an OCIRepository is a released version,
// and the commit names the version hr asks for.
func chartFromSource(hr map[string]any) bool {
	switch str(hr, "spec", "chart", "spec", "sourceRef", "kind") {
	case "GitRepository", "Bucket":
		return true
	}
	return str(hr, "spec", "chartRef", "kind") == "HelmChart"
}

// source is the repository the source sourceRef names, a Kustomization's
// spec.sourceRef in the namespace ns: a GitRepository's spec.url. A source
// of another kind, an OCIRepository, a Bucket or an ExternalArtifact, may
// hold an artifact built from any repository, this one included (flux push
// artifact), so it gives "", a source with no repository, as does a
// sourceRef with no kind or no name, or a GitRepository with no url. why
// is why the plugin cannot read the GitRepository.
func (f *fluxReader) source(ctx context.Context, ns string, sourceRef any) (repository, why string) {
	m, _ := sourceRef.(map[string]any)
	ref := fluxRef{kind: str(m, "kind"), namespace: str(m, "namespace"), name: str(m, "name")}
	if ref.namespace == "" {
		ref.namespace = ns
	}
	if ref.kind != "GitRepository" || ref.name == "" {
		return "", ""
	}
	got := f.get(ctx, ref)
	if got.unread != "" {
		return "", "its source " + ref.String() + " cannot be read: " + got.unread
	}
	return str(got.obj.Object, "spec", "url"), ""
}

// get is the Flux object ref, read once a read, or why the plugin could
// not read it.
func (f *fluxReader) get(ctx context.Context, ref fluxRef) fluxFound {
	if got, ok := f.read[ref]; ok {
		return got
	}
	got := f.fetch(ctx, ref)
	f.read[ref] = got
	return got
}

// fetch reads the Flux object ref from the cluster.
func (f *fluxReader) fetch(ctx context.Context, ref fluxRef) fluxFound {
	version := fluxVersions[ref.kind]
	m, err := f.c.Mapping(version, ref.kind)
	if err != nil {
		return fluxFound{unread: "the cluster at " + f.c.Host + " serves no " + ref.kind + " of " + version + ": " + err.Error()}
	}
	obj, err := f.c.Dynamic.Resource(m.Resource).Namespace(ref.namespace).Get(ctx, ref.name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return fluxFound{unread: "the cluster at " + f.c.Host + " holds no " + ref.String()}
	case apierrors.IsForbidden(err):
		return fluxFound{unread: "no permission to read it: " + err.Error()}
	case err != nil:
		return fluxFound{unread: err.Error()}
	}
	return fluxFound{obj: obj}
}

// lists reports whether owner, a Kustomization or a HelmRelease, applies
// obj by its status.inventory, whose entries Flux writes with the id
// <namespace>_<name>_<group>_<kind> of fluxcd/cli-utils'
// ObjMetadata.String, which writes each : of the name of an RBAC object as
// __ (inventoryID). An owner with no inventory, as one that has never
// applied, does not say, and is taken at its labels; one with no entries
// applies nothing. why, when set, is why the plugin cannot read the
// inventory: entries that are no list.
func lists(owner map[string]any, obj *unstructured.Unstructured) (listed bool, why string) {
	if valueAt(owner, "status", "inventory") == nil {
		return true, ""
	}
	entries := valueAt(owner, "status", "inventory", "entries")
	if _, ok := entries.([]any); entries != nil && !ok {
		return false, "its status.inventory holds no list of entries"
	}
	id := inventoryID(obj)
	for _, e := range maps(owner, "status", "inventory", "entries") {
		if str(e, "id") == id {
			return true, ""
		}
	}
	return false, ""
}

// rbacKinds are the kinds of rbac.authorization.k8s.io whose names
// fluxcd/cli-utils transcodes in an inventory id (RBACGroupKind).
var rbacKinds = map[string]bool{"Role": true, "ClusterRole": true, "RoleBinding": true, "ClusterRoleBinding": true}

// inventoryID is obj's id in a Flux inventory, as fluxcd/cli-utils'
// ObjMetadata.String writes it: <namespace>_<name>_<group>_<kind>, with
// each : of an RBAC object's name as __, since an RBAC name may hold a
// colon (system:metrics-server).
func inventoryID(obj *unstructured.Unstructured) string {
	gv, _ := schema.ParseGroupVersion(obj.GetAPIVersion())
	name := obj.GetName()
	if gv.Group == "rbac.authorization.k8s.io" && rbacKinds[obj.GetKind()] {
		name = strings.ReplaceAll(name, ":", "__")
	}
	return obj.GetNamespace() + "_" + name + "_" + gv.Group + "_" + obj.GetKind()
}

// readyPhase is the phase of the last operation of o, a Kustomization or a
// HelmRelease, as its Ready condition says: Succeeded when it is True,
// Failed when it is False, whatever the reason (ReconciliationFailed,
// HealthCheckFailed, InstallFailed, UpgradeFailed and the rest), Running
// when it is Unknown, as while Flux reconciles, and "" with no Ready
// condition.
func readyPhase(o map[string]any) string {
	for _, c := range maps(o, "status", "conditions") {
		if str(c, "type") != "Ready" {
			continue
		}
		switch str(c, "status") {
		case "True":
			return "Succeeded"
		case "False":
			return "Failed"
		}
		return "Running"
	}
	return ""
}

// commitOf is the commit a Flux revision of a git source names: the
// object name after sha1: or sha256: in <ref>@sha1:<sha> or sha1:<sha>, as
// Flux v2 writes a revision, or after the / of <ref>/<sha>, as Flux before
// v2.0 did. Any other revision, an empty one included, names no commit
// errata can place, and is "".
func commitOf(revision string) string {
	r := revision[strings.LastIndexByte(revision, '@')+1:]
	for algo, n := range map[string]int{"sha1:": 40, "sha256:": 64} {
		if sha, ok := strings.CutPrefix(r, algo); ok && hexOf(sha, n) {
			return sha
		}
	}
	if i := strings.LastIndexByte(revision, '/'); i >= 0 && !strings.Contains(revision, "@") && hexOf(revision[i+1:], 40) {
		return revision[i+1:]
	}
	return ""
}

// hexOf reports whether s is n hexadecimal digits.
func hexOf(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// marked reports whether obj carries key, as a label or an annotation, with
// one of values in any case: Flux reads either.
func marked(obj *unstructured.Unstructured, key string, values ...string) bool {
	for _, m := range []map[string]string{obj.GetLabels(), obj.GetAnnotations()} {
		if v, ok := m[key]; ok {
			for _, want := range values {
				if strings.EqualFold(v, want) {
					return true
				}
			}
		}
	}
	return false
}

// intervalOf is o's spec.interval in seconds, a Go duration as Flux writes
// it, 0 when it has none or none that parses.
func intervalOf(o map[string]any) int64 {
	d, err := time.ParseDuration(str(o, "spec", "interval"))
	if err != nil || d <= 0 {
		return 0
	}
	return int64(d / time.Second)
}

// intAt is the integer at path in m, 0 when there is none.
func intAt(m map[string]any, path ...string) int64 {
	switch v := valueAt(m, path...).(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	}
	return 0
}

// fluxOrArgo is the reconciler of obj: the Flux object its labels name
// when they name one, else the Argo CD Application its marks name.
func fluxOrArgo(ctx context.Context, fl *fluxReader, a *argoReader, obj *unstructured.Unstructured) (wire.Reconciler, bool) {
	if _, marked, _ := fluxMarks(obj); marked {
		return fl.reconcilerOf(ctx, obj)
	}
	return a.reconcilerOf(ctx, obj)
}
