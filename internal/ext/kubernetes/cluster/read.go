package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Spec is what a read selects, as a read request's spec writes it: the
// objects of Kind, of the group and version APIVersion names when it is
// set, in Namespace, every namespace when it is "", and Name alone when it
// is set. They are the k8s reader's object fields, so errata sends the
// selector a rule wrote. Orphans asks instead for the Argo CD Application
// the spec names and the objects it lists as orphans (readOrphans).
type Spec struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name,omitempty"`
	Orphans    bool   `json:"orphans,omitempty"`
}

// ParseSpec reads a read request's spec strictly: kind is required, and a
// member the spec does not define is refused, as the protocol asks.
func ParseSpec(raw json.RawMessage) (Spec, error) {
	var s Spec
	if err := wire.DecodeSpec(raw, &s); err != nil {
		return Spec{}, err
	}
	if s.Kind == "" {
		return Spec{}, errors.New("kind is required: write the kind of the objects to read, such as Deployment")
	}
	return s, nil
}

// pageSize is how many objects one list request asks for: a cluster with
// many objects of a kind answers in pages, each small enough to bound. It
// is a variable so a test can page a few objects.
var pageSize int64 = 500

// Read answers a read request within Deadline: the objects req's spec
// selects, one file each (pathOf), as JSON as the server holds them but
// for metadata.managedFields, and in protocol 4 the reconciler of each
// that an Argo CD Application or a Flux Kustomization or HelmRelease
// applies (reconcilers). A cluster that cannot be reached at all is the gap (Unreached); any other failure is the reply's error. An
// object that does not exist, or a list with no item, is a reply with no
// file.
func Read(ctx context.Context, req wire.ProviderRequest) wire.ProviderReply {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	files, recs, err := read(ctx, req)
	r := replyOf(files, err)
	if r.Files != nil {
		r.Reconcilers = recs
	}
	return r
}

// replyOf is the reply of a read that returned files and err.
func replyOf(files []wire.File, err error) wire.ProviderReply {
	var u *Unreached
	var r *Refused
	switch {
	case errors.As(err, &u):
		return wire.ProviderReply{Gap: &u.Why}
	case errors.As(err, &r):
		return wire.ProviderReply{Refused: r.Objects}
	case err != nil:
		msg := err.Error()
		return wire.ProviderReply{Error: &msg}
	}
	if files == nil {
		files = []wire.File{}
	}
	return wire.ProviderReply{Files: files}
}

// read is the files of the objects req selects, and their reconcilers when
// req is written in protocol 4. An errata that chose 2 reads no reconciler,
// so the read reads no Application.
func read(ctx context.Context, req wire.ProviderRequest) ([]wire.File, []wire.Reconciler, error) {
	spec, err := ParseSpec(req.Spec)
	if err != nil {
		return nil, nil, err
	}
	if spec.Orphans {
		return readOrphans(ctx, req.Protocol, spec, req.MaxBytes)
	}
	c, err := Connect(ctx, ReadOnly)
	if err != nil {
		return nil, nil, err
	}
	ri, one, err := c.selection(spec)
	if err != nil {
		return nil, nil, err
	}
	out := &files{max: req.MaxBytes}
	if one {
		err = out.get(ctx, ri, spec.Name)
	} else {
		err = out.list(ctx, ri, spec.Name)
	}
	if err != nil {
		return nil, nil, Classify(c.Host, err)
	}
	var recs []wire.Reconciler
	if req.Protocol >= wire.Protocol4 {
		recs = out.reconcilers(ctx, c)
	}
	return out.files, recs, out.fits(recs)
}

// reconcilersMember is what the reconcilers member costs a reply besides
// its value, which errata counts toward max_bytes with the files.
const reconcilersMember = int64(len(`,"reconcilers":`))

// fits refuses recs when, with f's files, they take the reply past
// max_bytes, as errata counts them: the member and its value as Go writes
// them.
func (f *files) fits(recs []wire.Reconciler) error {
	if recs == nil {
		return nil
	}
	data, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	if f.bytes+reconcilersMember+int64(len(data)) > f.max {
		return fmt.Errorf("the live objects and their reconcilers come to more than max_bytes, %d; raise max_bytes to read them", f.max)
	}
	return nil
}

// selection is the resource of c that spec reads, in its namespace when it
// names one, and whether spec names one object, which a get reads: a name
// with a namespace, or a name of a cluster scoped kind. A name with no
// namespace of a namespaced kind is a list, of that name in every
// namespace.
func (c *Client) selection(spec Spec) (dynamic.ResourceInterface, bool, error) {
	m, err := c.Mapping(spec.APIVersion, spec.Kind)
	if err != nil {
		return nil, false, err
	}
	namespaced := m.Scope.Name() == meta.RESTScopeNameNamespace
	if spec.Namespace != "" && !namespaced {
		return nil, false, fmt.Errorf("the kind %s is cluster scoped, so it has no namespace: leave object.namespace out", spec.Kind)
	}
	var ri dynamic.ResourceInterface = c.Dynamic.Resource(m.Resource)
	if spec.Namespace != "" {
		ri = c.Dynamic.Resource(m.Resource).Namespace(spec.Namespace)
	}
	return ri, spec.Name != "" && (spec.Namespace != "" || !namespaced), nil
}

// files are the files of a reply as they are added, held to max, the
// request's max_bytes, and to wire.MaxFiles, and objs the object of each.
type files struct {
	files []wire.File
	objs  []*unstructured.Unstructured
	bytes int64
	max   int64
}

// get adds the object name, or nothing when there is none.
func (f *files) get(ctx context.Context, ri dynamic.ResourceInterface, name string) error {
	obj, err := ri.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.add(obj)
}

// list adds every object ri lists, of the name name when it is set, page
// by page.
func (f *files) list(ctx context.Context, ri dynamic.ResourceInterface, name string) error {
	opts := metav1.ListOptions{Limit: pageSize}
	if name != "" {
		opts.FieldSelector = "metadata.name=" + name
	}
	for {
		l, err := ri.List(ctx, opts)
		if err != nil {
			return err
		}
		for i := range l.Items {
			if err := f.add(&l.Items[i]); err != nil {
				return err
			}
		}
		if opts.Continue = l.GetContinue(); opts.Continue == "" {
			return nil
		}
	}
}

// add adds obj without metadata.managedFields. Its apiVersion and kind are
// the server's: a get's object writes them, and client-go sets a list's
// items' from the list, since the server writes them on no item. It
// refuses the file that takes the reply past max or wire.MaxFiles.
func (f *files) add(obj *unstructured.Unstructured) error {
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	p, err := pathOf(obj)
	if err != nil {
		return err
	}
	data, err := json.Marshal(obj.Object)
	if err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	f.bytes += int64(len(p) + len(data))
	switch {
	case f.bytes > f.max:
		return fmt.Errorf("the live objects come to more than max_bytes, %d; raise max_bytes to read them", f.max)
	case len(f.files) == wire.MaxFiles:
		return fmt.Errorf("the live objects are more than %d, the most a reply holds; select fewer with object.namespace or object.name", wire.MaxFiles)
	}
	f.files = append(f.files, wire.File{Path: p, Data: data})
	f.objs = append(f.objs, obj)
	return nil
}

// pathOf is the path of obj's file in the reply:
// <apiVersion>/<kind>/<namespace>/<name>.json, without the namespace for
// a cluster scoped object. A namespace or name the path cannot hold as
// one name, empty, . or .., or with a / or \, is refused: the API server
// allows none, so a reply that holds one is no cluster's.
func pathOf(obj *unstructured.Unstructured) (string, error) {
	names := []string{obj.GetKind(), obj.GetName()}
	if ns := obj.GetNamespace(); ns != "" {
		names = []string{obj.GetKind(), ns, obj.GetName()}
	}
	for _, n := range names {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\`) {
			return "", fmt.Errorf("the server returned a %s named %q in the namespace %q, which no path can hold", obj.GetKind(), obj.GetName(), obj.GetNamespace())
		}
	}
	return path.Join(append([]string{obj.GetAPIVersion()}, names...)...) + ".json", nil
}
