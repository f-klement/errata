package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// noFieldManager is the refusal of a predict whose settings name no field
// manager. The predict has no default: a server-side apply under the
// reconciler's own manager is what shows the fields another manager keeps,
// and one under another reconciler's keeps the fields the reconciler's
// apply would remove, so a default the user's reconciler does not apply as
// would give every rule a wrong value, silently.
const noFieldManager = "the predict names no field_manager; set field_manager, the manager the reconciler applies as, under the entry's predict: argocd-controller for Argo CD, kustomize-controller for a Flux Kustomization, helm-controller for a Flux HelmRelease"

// lastApplied is the annotation a client-side apply writes on the object
// it applies: the configuration its next three-way merge starts from.
const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// apiServices is the resource of apiregistration's APIService, which says
// of each group and version whether kube-apiserver serves it itself or
// proxies it to an aggregated API server.
var apiServices = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}

// PredictSpec is what a predict reads, as a predict request's spec writes
// it: its settings, in the config's order. It reads three: field_manager,
// the manager the dry run applies under, which is required; namespace, the
// namespace of a namespaced object that names none, as a reconciler's
// destination namespace is; and force, "true" when the reconciler deletes
// and recreates an object it cannot apply (Flux's spec.force, Argo CD's
// Replace=true, helm --force), so that a refusal of the apply says nothing
// of the object (recreated). Render, set when the objects are
// a render's, holds that render's settings: a chart is applied in the
// namespace it is rendered for, so a predict that names no namespace takes
// the render's (the render refuses two that disagree). A namespaced object
// that names no namespace, sent with neither, is refused: errata does not
// guess where a reconciler would apply it.
type PredictSpec struct {
	Settings []Setting `json:"settings"`
	Render   []Setting `json:"render,omitempty"`
}

// Setting is one of a predict's settings.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// predictSettings are a predict's settings, from its spec.
type predictSettings struct {
	fieldManager, namespace string
	force                   bool
}

// parsePredictSpec reads a predict request's spec strictly, refusing a
// member the spec does not define, a setting it does not read, one given
// twice or empty, a force that is neither true nor false, and a spec that
// names no field manager (noFieldManager).
func parsePredictSpec(raw json.RawMessage) (predictSettings, error) {
	var s PredictSpec
	if err := wire.DecodeSpec(raw, &s); err != nil {
		return predictSettings{}, err
	}
	out, err := readSettings(s.Settings)
	if err != nil {
		return predictSettings{}, err
	}
	if out.fieldManager == "" {
		return predictSettings{}, errors.New(noFieldManager)
	}
	if out.namespace == "" {
		out.namespace = renderNamespace(s.Render)
	}
	return out, nil
}

// readSettings reads a predict's settings, refusing one it does not read and
// one given twice or empty.
func readSettings(settings []Setting) (predictSettings, error) {
	var out predictSettings
	seen := map[string]bool{}
	for _, st := range settings {
		if err := out.set(st); err != nil {
			return predictSettings{}, err
		}
		if seen[st.Key] || st.Value == "" {
			return predictSettings{}, fmt.Errorf("setting %q is given twice or empty", st.Key)
		}
		seen[st.Key] = true
	}
	return out, nil
}

// set takes st, one of a predict's settings, into p, and refuses a key it
// does not read and a force that is neither true nor false, written so.
func (p *predictSettings) set(st Setting) error {
	switch st.Key {
	case "field_manager":
		p.fieldManager = st.Value
	case "namespace":
		p.namespace = st.Value
	case "force":
		force, err := strconv.ParseBool(st.Value)
		if err != nil || st.Value != strconv.FormatBool(force) {
			return fmt.Errorf("setting force is %q; write true or false", st.Value)
		}
		p.force = force
	default:
		return fmt.Errorf("setting %q is none of field_manager, namespace and force", st.Key)
	}
	return nil
}

// renderNamespace is the namespace setting of render, a render's settings,
// or "" when it names none.
func renderNamespace(render []Setting) string {
	for _, st := range render {
		if st.Key == "namespace" {
			return st.Value
		}
	}
	return ""
}

// DryRunOnly lets through a GET, for discovery, and a PATCH whose query
// asks for dryRun=All and nothing else: a predict asks what an apply would
// store and never applies, so a request that would change the cluster is
// refused before it leaves the process, whatever the code above asks for.
// Either one is refused when it upgrades the connection, watches or
// follows, or reaches past the objects of a resource (refuseStreams).
func DryRunOnly(r *http.Request) error {
	if err := refuseStreams(r); err != nil {
		return err
	}
	switch {
	case r.Method == http.MethodGet:
		return nil
	case r.Method == http.MethodPatch && slices.Equal(r.URL.Query()["dryRun"], []string{metav1.DryRunAll}):
		return nil
	}
	return fmt.Errorf("errata-ext-kubernetes predicts and never applies: it refused a %s of %s without dryRun=All", r.Method, r.URL.Path)
}

// dryRun is the options of every patch a predict sends, and the one place
// that builds patch options: a server-side apply with dryRun=All under
// fieldManager, forcing conflicts, as a reconciler's apply does, so the
// reply is what the reconciler's apply would store rather than a conflict.
// A test of the package fails on patch options built anywhere else.
func dryRun(fieldManager string) metav1.PatchOptions {
	force := true
	return metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, FieldManager: fieldManager, Force: &force}
}

// Predict answers a predict request within Deadline: for each object of
// req's files, the objects an apply would send, the object the server would
// store if it were applied, by a server-side apply dry run (dryRun). The
// reply holds one file for each file an object came from, under its path,
// each object the server returned as a JSON document after a --- line, in
// the order of the file. A predict never renders: errata sends it a
// render's reply, or manifests. A cluster that cannot be reached at all, a
// refusal of the credentials, and the authorizer's refusal of the apply
// are the gap (Unreached); the server's refusal of an apply for a reason
// that is the apply's is the reply's refusal (Refused); any other failure
// is the reply's error.
func Predict(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	files, err := predict(ctx, req)
	return replyOf(files, err)
}

// predict is the files of what the server would store for req's objects.
func predict(ctx context.Context, req wire.ProviderRequest) ([]wire.File, error) {
	set, err := parsePredictSpec(req.Spec)
	if err != nil {
		return nil, err
	}
	objs, err := appliedObjects(req.Files)
	if err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, nil
	}
	c, err := Connect(ctx, DryRunOnly)
	if err != nil {
		return nil, err
	}
	return c.predictAll(ctx, objs, set, req.MaxBytes)
}

// predictAll is the files of what the server would store for objs, held to
// max, each object applied in turn (dryRunApply). An object the server
// refuses for a reason that is the apply's does not stop the others, so
// the refusal names every such object of the request; a refusal is the
// result, even beside a later failure, since the apply cannot succeed
// whatever errata could not tell of the rest.
func (c *Client) predictAll(ctx context.Context, objs []appliedObject, set predictSettings, max int64) ([]wire.File, error) {
	out := predicted{max: max}
	served := servedBy{}
	var refused []wire.Refusal
	for _, o := range objs {
		stored, err := c.dryRunApply(ctx, o, set, served)
		var r *Refused
		if errors.As(err, &r) {
			refused = append(refused, r.Objects...)
			continue
		}
		if err == nil {
			err = out.add(o.source, stored)
		}
		if err != nil {
			return nil, refusedOr(refused, err)
		}
	}
	return out.files, refusedOr(refused, nil)
}

// refusedOr is the Refused of refused, or err when there are none.
func refusedOr(refused []wire.Refusal, err error) error {
	if len(refused) == 0 {
		return err
	}
	return &Refused{Objects: refused}
}

// Refused is the server's refusal of the apply of Objects, on their dry
// runs, each kube-apiserver's own refusal of a change to an immutable field
// (validationRefusal) against a live copy that stands (standing). The reply
// carries it as its refusal, which makes false a rule that selects one of
// those objects: a reconciler's apply of them would be refused too.
type Refused struct{ Objects []wire.Refusal }

// Error names each refused object, one a line, with the server's message.
func (r *Refused) Error() string {
	lines := make([]string, len(r.Objects))
	for i, o := range r.Objects {
		lines[i] = fmt.Sprintf("%s: object %d, %s %s: the server refuses the apply: %s", o.File, o.Index, o.Kind, o.Name, o.Message)
	}
	return strings.Join(lines, "\n")
}

// dryRunApply is what the server would store for o, applied under set's
// field manager, in set's namespace when o is namespaced and names none. A
// kind an aggregated API server serves is refused before the patch
// (servedBy), and so is an object the live copy shows a client-side apply
// of (clientSide), since the prediction is a server-side apply's, whether
// the server stores it or refuses it (standing).
func (c *Client) dryRunApply(ctx context.Context, o appliedObject, set predictSettings, served servedBy) (*unstructured.Unstructured, error) {
	m, err := c.Mapping(o.obj.GetAPIVersion(), o.obj.GetKind())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o, err)
	}
	builtIn, err := served.check(ctx, c, o, m)
	if err != nil {
		return nil, err
	}
	target, err := c.target(o, m, set)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(o.obj.Object)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o, err)
	}
	stored, err := target.Patch(ctx, o.obj.GetName(), types.ApplyPatchType, data, dryRun(set.fieldManager))
	err = classifyApply(c.Host, o, m, applyOf{builtIn: builtIn, recreated: recreated(o, set)}, err)
	if r := (*Refused)(nil); errors.As(err, &r) {
		err = standing(ctx, target, o, set.fieldManager, r)
	}
	if err != nil {
		return nil, err
	}
	if how := clientSide(stored, set.fieldManager); how != "" {
		return nil, fmt.Errorf("%s: the live object shows a client-side apply, %s, and a prediction is a server-side apply's, which keeps what a client-side apply would delete or replace; apply it server side (Argo CD's ServerSideApply=true, as Flux always does) to predict it. An object a past client-side apply left keeps both signs after the switch: once the reconciler applies it server side, remove the %s annotation and the %s Update entry of metadata.managedFields", o, how, lastApplied, set.fieldManager)
	}
	return stored, nil
}

// standing is r, the server's refusal of o, when the live copy it was
// refused against will meet the reconciler's apply as it met the dry run,
// and an error otherwise, read by a GET of the live copy. A live copy that
// shows a client-side apply (clientSide) is applied by a three-way merge,
// which deletes fields the dry run's server-side apply keeps, and those
// fields may be what the server refused. A live copy that goes away by
// itself (passing) is gone when the reconciler retries, which then creates
// the object. A read that fails is an error too, since errata cannot tell
// the refusal stands without it. Each error quotes r and does not wrap
// it, since a wrapped Refused is still the reply's refusal (predictAll).
func standing(ctx context.Context, target dynamic.ResourceInterface, o appliedObject, manager string, r *Refused) error {
	live, err := target.Get(ctx, o.obj.GetName(), metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("%s: the server refuses the apply, and errata reads the live object to tell the refusal stands, and the read failed: %w", o, err)
	}
	if how := clientSide(live, manager); how != "" {
		return fmt.Errorf("%s: the server refuses the apply, and the live object shows a client-side apply, %s, whose three-way merge deletes fields a server-side apply keeps, so the reconciler's apply may not meet the refusal: %s", o, how, r.Error())
	}
	if why := passing(live); why != "" {
		return fmt.Errorf("%s: the server refuses the apply, and the live object %s, so the reconciler's apply after it creates the object, which errata does not predict: %s", o, why, r.Error())
	}
	return r
}

// passing is how live, an object's live copy, shows it goes away by
// itself, or "" when it does not: a deletionTimestamp, set while its
// finalizers are pending, or spec.ttlSecondsAfterFinished, by which the
// TTL controller deletes a finished Job. The field is read on every kind,
// since only a Job among the built-in kinds has it.
func passing(live *unstructured.Unstructured) string {
	if live.GetDeletionTimestamp() != nil {
		return "is being deleted (metadata.deletionTimestamp is set)"
	}
	if _, ttl, _ := unstructured.NestedFieldNoCopy(live.Object, "spec", "ttlSecondsAfterFinished"); ttl {
		return "sets spec.ttlSecondsAfterFinished, by which the TTL controller deletes it once it finishes"
	}
	return ""
}

// target is where o is applied: m's resource, in o's namespace, or in set's
// when o is namespaced and names none. A namespaced object with neither,
// and a cluster scoped one that names a namespace, are refused.
func (c *Client) target(o appliedObject, m *meta.RESTMapping, set predictSettings) (dynamic.ResourceInterface, error) {
	ri := c.Dynamic.Resource(m.Resource)
	switch namespaced := m.Scope.Name() == meta.RESTScopeNameNamespace; {
	case namespaced && o.obj.GetNamespace() == "" && set.namespace == "":
		return nil, fmt.Errorf("%s: the kind %s is namespaced and the object names no namespace; set namespace, the one a reconciler applies it in, under the entry's predict", o, o.obj.GetKind())
	case namespaced && o.obj.GetNamespace() == "":
		o.obj.SetNamespace(set.namespace)
		return ri.Namespace(set.namespace), nil
	case namespaced:
		return ri.Namespace(o.obj.GetNamespace()), nil
	case o.obj.GetNamespace() != "":
		return nil, fmt.Errorf("%s: the kind %s is cluster scoped, so it has no namespace; leave metadata.namespace out", o, o.obj.GetKind())
	}
	return ri, nil
}

// servedBy is what a predict has learnt of each group and version from its
// APIService.
type servedBy map[schema.GroupVersion]served

// served is what an APIService says of its group and version: err, why
// errata sends it no dry run, nil when kube-apiserver serves it; and
// builtIn, whether kube-apiserver serves it as one of its own groups
// rather than a CustomResourceDefinition's.
type served struct {
	builtIn bool
	err     error
}

// check refuses m's kind unless kube-apiserver serves it itself, and
// reports whether it serves it as one of its own (served). Kubernetes
// holds a dry run to dryRun for the kinds kube-apiserver serves, built in
// and custom, admission included; a kind an APIService names a service for
// is proxied to an aggregated API server, whose own code decides whether
// it honours dryRun. So errata reads the APIService of m's group and
// version, a GET, and refuses the kind when it names a service. A read
// that fails, refused or not, is an error too: errata cannot vouch for the
// dry run without it.
func (s servedBy) check(ctx context.Context, c *Client, o appliedObject, m *meta.RESTMapping) (bool, error) {
	gv := m.Resource.GroupVersion()
	sv, seen := s[gv]
	if !seen {
		sv = aggregated(ctx, c, gv)
		s[gv] = sv
	}
	if sv.err != nil {
		return false, fmt.Errorf("%s: %w", o, sv.err)
	}
	return sv.builtIn, nil
}

// automanaged is the label kube-apiserver sets on each APIService it
// registers for a group it serves, and onStart its value for one of its own
// groups, which it registers as it starts. The APIService of a
// CustomResourceDefinition's group holds "true" instead.
const (
	automanaged = "kube-aggregator.kubernetes.io/automanaged"
	onStart     = "onstart"
)

// aggregated is what the APIService of gv says (served): why errata does
// not send gv a dry run, when the APIService names a service or could not
// be read, and otherwise whether kube-apiserver registered it as one of its
// own groups, by its automanaged label.
func aggregated(ctx context.Context, c *Client, gv schema.GroupVersion) served {
	name := gv.Version + "." + gv.Group
	svc, err := c.Dynamic.Resource(apiServices).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return served{err: fmt.Errorf("errata reads the APIService %s to tell that kube-apiserver serves %s itself, and so holds a dry run to dryRun, and the read failed: %w", name, gv, err)}
	}
	ref, _, _ := unstructured.NestedMap(svc.Object, "spec", "service")
	if ref == nil {
		return served{builtIn: svc.GetLabels()[automanaged] == onStart}
	}
	ns, _, _ := unstructured.NestedString(ref, "namespace")
	n, _, _ := unstructured.NestedString(ref, "name")
	return served{err: fmt.Errorf("%s is served by the aggregated API server of the service %s/%s, which kube-apiserver does not hold to dryRun, so errata sends it no apply, even a dry run", gv, ns, n)}
}

// clientSide is how stored, the object a dry run returns, which keeps the
// live copy's metadata, shows that it was applied client side: the
// last-applied-configuration annotation a client-side apply writes, or an
// Update entry of manager in its managed fields, which a client-side apply
// records and a server-side apply under the same name does not own. It is
// "" for neither.
func clientSide(stored *unstructured.Unstructured, manager string) string {
	if _, ok := stored.GetAnnotations()[lastApplied]; ok {
		return "its " + lastApplied + " annotation"
	}
	for _, f := range stored.GetManagedFields() {
		if f.Manager == manager && f.Operation == metav1.ManagedFieldsOperationUpdate {
			return "an Update entry of " + manager + " in its managedFields"
		}
	}
	return ""
}

// applyOf is what errata knows of how the object of a dry run is applied:
// whether kube-apiserver serves its kind as one of its own (served), and
// how the reconciler recreates it rather than applies it, or ""
// (recreated).
type applyOf struct {
	builtIn   bool
	recreated string
}

// classifyApply is err, from the dry run of o, of m's resource, at host, as
// Classify makes it, but for the server's refusals. A 403 the authorizer
// gives, that the credentials may not patch or create m's resource
// (rbacRefusal), is the gap: the credentials may read and not apply, even
// as a dry run. kube-apiserver's own refusal of a change to an immutable
// field of a kind it serves as one of its own (a.builtIn,
// validationRefusal) is Refused: a reconciler's apply would be refused too,
// unless the live copy says otherwise, which the caller reads (standing).
// It is an error instead when o is recreated rather than applied
// (a.recreated): a delete and a create are other requests, which the
// server may let through. Every other 403, such as a webhook's denial or
// a namespace being terminated, is an error that keeps the server's
// message, and so is any other error, which names o.
func classifyApply(host string, o appliedObject, m *meta.RESTMapping, a applyOf, err error) error {
	refused := a.builtIn && validationRefusal(err, m.GroupVersionKind.GroupKind(), o.obj.GetName())
	switch {
	case rbacRefusal(err, m, o.obj.GetName()):
		return &Unreached{Why: "no permission to apply " + o.String() + ", even as a dry run: " + err.Error()}
	case refused && a.recreated != "":
		return fmt.Errorf("%s: the server refuses the apply, and %s, so the reconciler deletes and recreates it, which errata does not predict: %w", o, a.recreated, err)
	case refused:
		return &Refused{Objects: []wire.Refusal{o.refusal(err.Error())}}
	case apierrors.IsForbidden(err):
		return fmt.Errorf("%s: the server refused the apply: %w", o, err)
	}
	var u *Unreached
	if err = Classify(host, err); err == nil || errors.As(err, &u) {
		return err
	}
	return fmt.Errorf("%s: %w", o, err)
}

// The annotations by which a reconciler recreates one object it cannot
// apply: Flux's force, and Argo CD's sync options; and those that make an
// object a hook, which Helm and Argo CD run rather than apply, deleting
// the last run's object and creating a new one by default
// (before-hook-creation, BeforeHookCreation).
const (
	fluxForce   = "kustomize.toolkit.fluxcd.io/force"
	argoOptions = "argocd.argoproj.io/sync-options"
	helmHook    = "helm.sh/hook"
	argoHook    = "argocd.argoproj.io/hook"
)

// recreated is how a reconciler is told to delete and recreate o when it
// cannot apply it, such as for a change to an immutable field, or "" when
// it is not: set's force, which says the reconciler recreates every such
// object (Flux's spec.force, Argo CD's Replace=true sync option, helm
// --force); Flux's annotation fluxForce set to enabled; or Argo CD's
// argoOptions holding Replace=true or Force=true; or either hook
// annotation, helmHook or argoHook, holding any value. Each is read in any
// case, since a wrong refusal is worse than an unknown.
func recreated(o appliedObject, set predictSettings) string {
	notes := o.obj.GetAnnotations()
	switch {
	case set.force:
		return "the entry's predict sets force"
	case strings.EqualFold(strings.TrimSpace(notes[fluxForce]), "enabled"):
		return "it carries " + fluxForce + ": enabled"
	case strings.TrimSpace(notes[helmHook]) != "":
		return "it is a Helm hook, by " + helmHook
	case strings.TrimSpace(notes[argoHook]) != "":
		return "it is an Argo CD hook, by " + argoHook
	}
	for opt := range strings.SplitSeq(notes[argoOptions], ",") {
		if opt = strings.TrimSpace(opt); strings.EqualFold(opt, "Replace=true") || strings.EqualFold(opt, "Force=true") {
			return "its " + argoOptions + " hold " + opt
		}
	}
	return ""
}

// rbacRefusal reports whether err is the authorizer's refusal to apply the
// object name to m's resource, by the Status it carries: reason Forbidden,
// details naming m's group and resource and no cause, and the message the
// authorizer's refusal writes (authorizerMessage). An admission plugin's
// refusal of the same shape, such as Pod Security's or a quota's, writes
// another message.
func rbacRefusal(err error, m *meta.RESTMapping, name string) bool {
	var api apierrors.APIStatus
	if !errors.As(err, &api) {
		return false
	}
	st := api.Status()
	d := st.Details
	return st.Reason == metav1.StatusReasonForbidden && d != nil && len(d.Causes) == 0 &&
		d.Group == m.Resource.Group && d.Kind == m.Resource.Resource && authorizerMessage(st.Message, m.Resource.GroupResource(), name)
}

// authorizerMessage reports whether msg is the message of the authorizer's
// refusal to patch, or create, the object name of gr, as kube-apiserver
// writes it: NewForbidden's "<resource> "<name>" is forbidden: " before
// the authorizer's "User "<user>" cannot patch resource "<resource>" in
// API group "<group>"". An apply of an object the cluster does not hold
// asks create too. The message is read from its start, so a webhook's,
// which starts "admission webhook", is not one even when it quotes the
// authorizer's words.
func authorizerMessage(msg string, gr schema.GroupResource, name string) bool {
	rest, ok := strings.CutPrefix(msg, gr.String()+" "+strconv.Quote(name)+" is forbidden: User ")
	user, err := strconv.QuotedPrefix(rest)
	if !ok || err != nil {
		return false
	}
	rest = rest[len(user):]
	res := " resource " + strconv.Quote(gr.Resource) + " in API group " + strconv.Quote(gr.Group)
	return strings.HasPrefix(rest, " cannot patch"+res) || strings.HasPrefix(rest, " cannot create"+res)
}

// validationRefusal reports whether err is kube-apiserver's own
// validation refusing a change to an immutable field of the object name of
// gk, by the Status the server wrote (apimachinery's api/errors at the
// version go.mod pins): reason Invalid, details that name the object and
// causes that are each an immutable field's (immutableCauses), and the
// message NewInvalid writes for the object, "<kind>.<group> "<name>" is
// invalid: ". Any other validation refusal is none (owner, 2026-11-30): a
// check of a value, or across fields, may read what a mutation wrote
// before it, such as LimitRanger's default limits, and another apply may
// change that; an immutable field's refusal compares the object with its
// live copy alone. kube-apiserver v1.36 and older refuse a change to a
// StatefulSet's spec as one field.Forbidden in other words ("updates to
// statefulset spec for fields other than ..."), which is none either;
// v1.37 refuses each field as immutable, which is one. The message read
// from its start leaves out an admission webhook's denial, which the
// dispatcher writes with the webhook's own reason and details after
// "admission webhook "<name>" denied the request", and a
// ValidatingAdmissionPolicy's. An allocator's refusal of a port or an IP
// is none, since another object may give it up: its one cause carries the
// allocator's words, never an immutable field's (immutableCauses). A
// Status client-go made up for a reply that held none is none, since its
// one cause is UnexpectedServerResponse, no field error: the server did
// not say why. The caller holds it to a kind kube-apiserver serves as
// one of its own: a custom resource's schema is its CRD's, which another
// apply may change.
func validationRefusal(err error, gk schema.GroupKind, name string) bool {
	var api apierrors.APIStatus
	if !errors.As(err, &api) {
		return false
	}
	st := api.Status()
	return st.Reason == metav1.StatusReasonInvalid && immutableCauses(st.Details, name) &&
		strings.HasPrefix(st.Message, gk.String()+" "+strconv.Quote(name)+" is invalid: ")
}

// immutableCauses reports whether d names the object name and holds a
// cause, each an immutable field's (immutableCause), as NewInvalid writes
// the errors validation gives that object.
func immutableCauses(d *metav1.StatusDetails, name string) bool {
	return d != nil && d.Name == name && len(d.Causes) > 0 && !slices.ContainsFunc(d.Causes, func(c metav1.StatusCause) bool { return !immutableCause(c) })
}

// immutableField is the detail kube-apiserver's validation gives a change
// to a field that may not change: apimachinery's
// validation.FieldImmutableErrorMsg, which ValidateImmutableField writes,
// and the start of a ConfigMap's or Secret's "field is immutable when
// `immutable` is set".
const immutableField = "field is immutable"

// immutableCause reports whether c is validation's refusal of a change to
// an immutable field, by the body field.Error writes: a field.Invalid
// whose detail, after the value, is immutableField, or a field.Forbidden,
// which prints no value, whose detail starts with it. The detail is read
// at the end of an Invalid's body and at the start of a Forbidden's, so a
// value that quotes the words is no such cause.
func immutableCause(c metav1.StatusCause) bool {
	invalid := c.Type == metav1.CauseTypeFieldValueInvalid && strings.HasSuffix(c.Message, ": "+immutableField)
	forbidden := c.Type == metav1.CauseType(field.ErrorTypeForbidden) && strings.HasPrefix(c.Message, field.ErrorTypeForbidden.String()+": "+immutableField)
	return invalid || forbidden
}

// appliedObject is one object an apply would send, decoded, and the file it
// came from.
type appliedObject struct {
	source string
	index  int
	obj    *unstructured.Unstructured
}

// refusal is o refused, with msg, the server's message.
func (o appliedObject) refusal(msg string) wire.Refusal {
	return wire.Refusal{File: o.source, Index: o.index, APIVersion: o.obj.GetAPIVersion(), Kind: o.obj.GetKind(), Namespace: o.obj.GetNamespace(), Name: o.obj.GetName(), Message: msg}
}

// String names o in a message: its file, its place there, kind and name.
func (o appliedObject) String() string {
	return fmt.Sprintf("%s: object %d, %s %s", o.source, o.index, o.obj.GetKind(), o.obj.GetName())
}

// appliedObjects are the objects of files, each a stream of YAML or JSON
// documents, in their order. Each must be a mapping that names its
// apiVersion, kind and metadata.name, the three an apply needs; an empty
// document is left out.
func appliedObjects(files []wire.File) ([]appliedObject, error) {
	var out []appliedObject
	for _, f := range files {
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(f.Data), 4096)
		for n := 1; ; n++ {
			var doc map[string]any
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s: document %d is no object an apply sends: %w", f.Path, n, err)
			}
			if doc == nil {
				n--
				continue
			}
			o := appliedObject{source: f.Path, index: n, obj: &unstructured.Unstructured{Object: doc}}
			if !named(doc) {
				return nil, fmt.Errorf("%s: document %d names no apiVersion, kind or metadata.name, which an apply needs", f.Path, n)
			}
			out = append(out, o)
		}
	}
	return out, nil
}

// named reports whether doc names its apiVersion, kind and metadata.name,
// each a string that is not empty.
func named(doc map[string]any) bool {
	api, _ := doc["apiVersion"].(string)
	kind, _ := doc["kind"].(string)
	meta, _ := doc["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	return api != "" && kind != "" && name != ""
}

// predicted are the files of a predict's reply as objects are added, held
// to max, the request's max_bytes.
type predicted struct {
	files []wire.File
	bytes int64
	max   int64
}

// add adds obj to the file of source, a new one at the end the first time,
// and refuses the object that takes the reply past max.
func (p *predicted) add(source string, obj *unstructured.Unstructured) error {
	data, err := json.Marshal(obj.Object)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	doc := append(append([]byte("---\n"), data...), '\n')
	i := slices.IndexFunc(p.files, func(f wire.File) bool { return f.Path == source })
	if i < 0 {
		p.bytes += int64(len(source))
		p.files = append(p.files, wire.File{Path: source})
		i = len(p.files) - 1
	}
	p.bytes += int64(len(doc))
	if p.bytes > p.max {
		return fmt.Errorf("the predicted objects come to more than max_bytes, %d; raise max_bytes to predict them", p.max)
	}
	p.files[i].Data = append(p.files[i].Data, doc...)
	return nil
}
