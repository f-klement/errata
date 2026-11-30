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
// it: its settings, in the config's order. It reads two: field_manager, the
// manager the dry run applies under, which is required; and
// namespace, the namespace of a namespaced object that names none, as a
// reconciler's destination namespace is. Render, set when the objects are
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
}

// parsePredictSpec reads a predict request's spec strictly, refusing a
// member the spec does not define, a setting it does not read, one given
// twice or empty, and a spec that names no field manager (noFieldManager).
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
		switch st.Key {
		case "field_manager":
			out.fieldManager = st.Value
		case "namespace":
			out.namespace = st.Value
		default:
			return predictSettings{}, fmt.Errorf("setting %q is none of field_manager and namespace", st.Key)
		}
		if seen[st.Key] || st.Value == "" {
			return predictSettings{}, fmt.Errorf("setting %q is given twice or empty", st.Key)
		}
		seen[st.Key] = true
	}
	return out, nil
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
// are the gap (Unreached); any other failure is the reply's error.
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
	out := predicted{max: req.MaxBytes}
	served := servedBy{}
	for _, o := range objs {
		stored, err := c.dryRunApply(ctx, o, set, served)
		if err != nil {
			return nil, err
		}
		if err := out.add(o.source, stored); err != nil {
			return nil, err
		}
	}
	return out.files, nil
}

// dryRunApply is what the server would store for o, applied under set's
// field manager, in set's namespace when o is namespaced and names none. A
// kind kube-apiserver does not serve itself is refused before the patch
// (servedBy), and so is an object the live copy shows a client-side apply
// of (clientSide), since the prediction is a server-side apply's.
func (c *Client) dryRunApply(ctx context.Context, o appliedObject, set predictSettings, served servedBy) (*unstructured.Unstructured, error) {
	m, err := c.Mapping(o.obj.GetAPIVersion(), o.obj.GetKind())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o, err)
	}
	if err := served.check(ctx, c, o, m); err != nil {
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
	if err := classifyApply(c.Host, o, m, err); err != nil {
		return nil, err
	}
	if how := clientSide(stored, set.fieldManager); how != "" {
		return nil, fmt.Errorf("%s: the live object shows a client-side apply, %s, and a prediction is a server-side apply's, which keeps what a client-side apply would delete or replace; apply it server side (Argo CD's ServerSideApply=true, as Flux always does) to predict it. An object a past client-side apply left keeps both signs after the switch: once the reconciler applies it server side, remove the %s annotation and the %s Update entry of metadata.managedFields", o, how, lastApplied, set.fieldManager)
	}
	return stored, nil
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
// APIService: nil when kube-apiserver serves it, and otherwise why errata
// does not send it a dry run.
type servedBy map[schema.GroupVersion]error

// check refuses m's kind unless kube-apiserver serves it itself. Kubernetes
// holds a dry run to dryRun for the kinds kube-apiserver serves, built in
// and custom, admission included; a kind an APIService names a service for
// is proxied to an aggregated API server, whose own code decides whether
// it honours dryRun. So errata reads the APIService of m's group and
// version, a GET, and refuses the kind when it names a service. A read
// that fails, refused or not, is an error too: errata cannot vouch for the
// dry run without it.
func (s servedBy) check(ctx context.Context, c *Client, o appliedObject, m *meta.RESTMapping) error {
	gv := m.Resource.GroupVersion()
	err, seen := s[gv]
	if !seen {
		err = aggregated(ctx, c, gv)
		s[gv] = err
	}
	if err != nil {
		return fmt.Errorf("%s: %w", o, err)
	}
	return nil
}

// aggregated is why errata does not send a dry run to gv: its APIService
// names a service, or the APIService could not be read. It is nil when
// kube-apiserver serves gv itself.
func aggregated(ctx context.Context, c *Client, gv schema.GroupVersion) error {
	name := gv.Version + "." + gv.Group
	svc, err := c.Dynamic.Resource(apiServices).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("errata reads the APIService %s to tell that kube-apiserver serves %s itself, and so holds a dry run to dryRun, and the read failed: %w", name, gv, err)
	}
	ref, _, _ := unstructured.NestedMap(svc.Object, "spec", "service")
	if ref == nil {
		return nil
	}
	ns, _, _ := unstructured.NestedString(ref, "namespace")
	n, _, _ := unstructured.NestedString(ref, "name")
	return fmt.Errorf("%s is served by the aggregated API server of the service %s/%s, which kube-apiserver does not hold to dryRun, so errata sends it no apply, even a dry run", gv, ns, n)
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

// classifyApply is err, from the dry run of o, of m's resource, at host, as
// Classify makes it, but for a 403. A 403 the authorizer gives, that the
// credentials may not patch or create m's resource (rbacRefusal), is the
// gap: the credentials may read and not apply, even as a dry run. Every
// other 403, such as an admission webhook's or a policy's denial, an
// exceeded quota or a namespace being terminated, says a reconciler's
// apply would be refused too, so it is an error that keeps the server's
// message. Any other error names o.
func classifyApply(host string, o appliedObject, m *meta.RESTMapping, err error) error {
	switch {
	case rbacRefusal(err, m, o.obj.GetName()):
		return &Unreached{Why: "no permission to apply " + o.String() + ", even as a dry run: " + err.Error()}
	case apierrors.IsForbidden(err):
		return fmt.Errorf("%s: the server refused the apply: %w", o, err)
	}
	var u *Unreached
	if err = Classify(host, err); err == nil || errors.As(err, &u) {
		return err
	}
	return fmt.Errorf("%s: %w", o, err)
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

// appliedObject is one object an apply would send, decoded, and the file it
// came from.
type appliedObject struct {
	source string
	index  int
	obj    *unstructured.Unstructured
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
