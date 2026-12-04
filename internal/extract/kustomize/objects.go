package kustomize

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// id is an object's id as kustomize api v0.21.3's resid.ResId holds it:
// the group, version and kind of its apiVersion and kind, its name, and
// its namespace as the object states it.
type id struct{ group, version, kind, name, namespace string }

// resource is an object of the build as errata follows it: its id as it
// stands, and the ids it had before, which kustomize's StorePreviousId
// keeps and its GetMatchingResourcesByAnyId matches by too, and the
// builtin transformers whose walk kustomize refuses on it.
type resource struct {
	cur    id
	prev   []id
	breaks walks
}

// noNamespace is the namespace kustomize's EffectiveNamespace gives a
// cluster scoped object, which no namespace a file states equals.
const noNamespace = "\x00cluster"

// space is the namespace of i as kustomize's EffectiveNamespace reads it:
// none for a cluster scoped kind, default for none or default.
func (i id) space() string {
	switch {
	case clusterScoped[i.apiVersion()+" "+i.kind]:
		return noNamespace
	case i.namespace == "":
		return "default"
	}
	return i.namespace
}

// where is the namespace of i for a message, none for a cluster scoped
// kind.
func (i id) where() string {
	if s := i.space(); s != noNamespace {
		return " in the namespace " + core.Quote(s)
	}
	return ""
}

// apiVersion is the apiVersion of i's group and version.
func (i id) apiVersion() string {
	if i.group == "" {
		return i.version
	}
	return i.group + "/" + i.version
}

// equals reports whether i and o are one id, as kustomize's ResId.Equals
// compares them: the group, version, kind and name, and the namespace
// each is effectively in.
func (i id) equals(o id) bool {
	return i.group == o.group && i.version == o.version && i.kind == o.kind && i.name == o.name && i.space() == o.space()
}

// key is i as two objects of one id share it: its namespace as
// EffectiveNamespace reads it.
func (i id) key() id {
	i.namespace = i.space()
	return i
}

// distinct refuses two objects of ss with one id as they stand at file,
// as kustomize's Append refuses an id it holds already and its
// NamespaceTransformer an ID conflict. Where something errata does not
// read may have renamed one of the two, it cannot tell, and the values of
// neither are literal. Where an openapi field may scope a kind otherwise
// (unread.schema), two objects that differ in their namespace alone may
// be one, and no value is literal.
func (w *walk) distinct(file string, ss []*stream) error {
	seen := map[id]*stream{}
	spaces := map[id]string{}
	schema := w.holds(func(u unread) bool { return u.schema })
	for _, s := range ss {
		if err := w.spend(file, len(s.objs)); err != nil {
			return err
		}
		for _, o := range s.objs {
			if err := once(file, seen, s, o.cur); err != nil {
				return err
			}
			w.loose = w.loose || schema && scopedApart(spaces, o.cur)
		}
	}
	return nil
}

// once notes i, an id of an object of s, in seen, and refuses it when an
// object of seen has it already. Where something errata does not read
// may have renamed either, it marks both unsure instead.
func once(file string, seen map[id]*stream, s *stream, i id) error {
	t, ok := seen[i.key()]
	switch {
	case !ok:
		seen[i.key()] = s
	case t.idUnsure || s.idUnsure:
		unsure([]*stream{t, s})
	default:
		return fmt.Errorf("%s: the build holds the %s %s of %s%s twice, which kustomize refuses", file, i.kind, core.Quote(i.name), i.apiVersion(), i.where())
	}
	return nil
}

// scopedApart notes i in spaces, by its id with no namespace, and reports
// whether an object noted before differs from it in its namespace alone.
func scopedApart(spaces map[id]string, i id) bool {
	bare := i
	bare.namespace = ""
	was, ok := spaces[bare]
	if !ok {
		spaces[bare] = i.space()
	}
	return ok && was != i.space()
}

// ids are the ids o has had and has, which kustomize matches an entry by.
func (o resource) ids() []id { return append(slices.Clip(o.prev), o.cur) }

// store keeps the id o has before a step changes it, as StorePreviousId
// does, with its namespace as EffectiveNamespace reads it.
func (o *resource) store() {
	was := o.cur
	if was.namespace == "" {
		was.namespace = "default"
	}
	o.prev = append(slices.Clip(o.prev), was)
}

// clusterScoped are the kinds, by apiVersion and kind, that kyaml
// v0.21.3's openapi.IsCertainlyClusterScoped takes as cluster scoped with
// kustomize's builtin schema (its precomputedIsNamespaceScoped): a
// namespace a file sets passes over them, and two of them are in one
// namespace whatever they state. A kind of another apiVersion, such as a
// custom resource's, is namespaced to kustomize. A file whose openapi
// field gives its own schema may scope them otherwise (whole).
//
// The supported releases differ in two kinds. kyaml v0.21.1, in kustomize
// v5.8.1, has no ValidatingAdmissionPolicy or
// ValidatingAdmissionPolicyBinding of admissionregistration.k8s.io/v1 in
// its table or its schema, so it takes both as namespaced; v0.21.3, in
// v5.8.3, takes them as cluster scoped. errata follows v0.21.3, which only
// refuses more: two of them that differ only in namespace are one object
// and refused, though v5.8.1 builds them; and a namespace read is the
// file's value whether v5.8.1 writes it into one or not.
var clusterScoped = func() map[string]bool {
	out := map[string]bool{}
	for _, k := range strings.Split(clusterKinds, ";") {
		out[k] = true
	}
	return out
}()

// clusterKinds are the kinds of clusterScoped, each its apiVersion and
// kind, apart by a semicolon.
const clusterKinds = "admissionregistration.k8s.io/v1 MutatingWebhookConfiguration;admissionregistration.k8s.io/v1 ValidatingWebhookConfiguration;" +
	"admissionregistration.k8s.io/v1beta1 MutatingWebhookConfiguration;admissionregistration.k8s.io/v1beta1 ValidatingWebhookConfiguration;" +
	"admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy;admissionregistration.k8s.io/v1 ValidatingAdmissionPolicyBinding;" +
	"apiextensions.k8s.io/v1 CustomResourceDefinition;apiextensions.k8s.io/v1beta1 CustomResourceDefinition;" +
	"apiregistration.k8s.io/v1 APIService;apiregistration.k8s.io/v1beta1 APIService;" +
	"certificates.k8s.io/v1 CertificateSigningRequest;certificates.k8s.io/v1beta1 CertificateSigningRequest;" +
	"flowcontrol.apiserver.k8s.io/v1beta1 FlowSchema;flowcontrol.apiserver.k8s.io/v1beta1 PriorityLevelConfiguration;" +
	"networking.k8s.io/v1 IngressClass;networking.k8s.io/v1beta1 IngressClass;node.k8s.io/v1 RuntimeClass;node.k8s.io/v1beta1 RuntimeClass;" +
	"policy/v1beta1 PodSecurityPolicy;rbac.authorization.k8s.io/v1 ClusterRole;rbac.authorization.k8s.io/v1 ClusterRoleBinding;" +
	"rbac.authorization.k8s.io/v1beta1 ClusterRole;rbac.authorization.k8s.io/v1beta1 ClusterRoleBinding;" +
	"scheduling.k8s.io/v1 PriorityClass;scheduling.k8s.io/v1beta1 PriorityClass;" +
	"storage.k8s.io/v1 CSIDriver;storage.k8s.io/v1 CSINode;storage.k8s.io/v1 StorageClass;storage.k8s.io/v1 VolumeAttachment;" +
	"storage.k8s.io/v1beta1 CSIDriver;storage.k8s.io/v1beta1 CSINode;storage.k8s.io/v1beta1 StorageClass;storage.k8s.io/v1beta1 VolumeAttachment;" +
	"v1 ComponentStatus;v1 Namespace;v1 Node;v1 NodeProxyOptions;v1 PersistentVolume"

// renameObjects runs k's namespace, namePrefix and nameSuffix over the
// objects of s as kustomize's NamespaceTransformer, PrefixTransformer and
// SuffixTransformer do: the namespace goes on every object but a cluster
// scoped one, and is the name of a Namespace of apiVersion v1; a prefix
// and a suffix go on every name but a CustomResourceDefinition's, a
// Namespace's and an APIService's of apiregistration.k8s.io. Each keeps
// the id the object had.
func (s *stream) renameObjects(k *kfile) {
	for i := range s.objs {
		o := &s.objs[i]
		if k.namespace != nil {
			o.store()
			o.setNamespace(k.namespace.Text)
		}
		if k.prefix != nil && !keepsName(o.cur) {
			o.store()
			o.cur.name = k.prefix.Text + o.cur.name
		}
		if k.suffix != nil && !keepsName(o.cur) {
			o.store()
			o.cur.name += k.suffix.Text
		}
	}
}

// setNamespace sets ns on o as the NamespaceTransformer sets it.
func (o *resource) setNamespace(ns string) {
	if o.cur.kind == "Namespace" && o.cur.apiVersion() == "v1" {
		o.cur.name = ns
	}
	if !clusterScoped[o.cur.apiVersion()+" "+o.cur.kind] {
		o.cur.namespace = ns
	}
}

// keepsName reports whether kustomize's prefix and suffix transformers
// pass over the object of id i (prefixFieldSpecsToSkip).
func keepsName(i id) bool {
	return i.kind == "CustomResourceDefinition" || i.kind == "Namespace" || i.kind == "APIService" && i.group == "apiregistration.k8s.io"
}

// tally counts the objects of ss with an id match takes, and reports
// whether errata knows every id there: no stream holds objects errata
// cannot read or ids something it does not read may have changed. Each
// object is a step of the work at file.
func (w *walk) tally(file string, ss []*stream, match func(id) bool) (n int, known bool, err error) {
	known = !w.holds(func(u unread) bool { return u.whole || u.schema })
	for _, s := range ss {
		if err := w.spend(file, len(s.objs)); err != nil {
			return 0, false, err
		}
		if s.opaque || s.idUnsure {
			known = false
			continue
		}
		for _, o := range s.objs {
			if slices.ContainsFunc(o.ids(), match) {
				n++
			}
		}
	}
	return n, known, nil
}

// manifest is what errata reads of a manifest file: its objects, and
// whether it holds any errata cannot read.
type manifest struct {
	objs   []resource
	opaque bool
}

// manifest is the manifest file p, read once in a read. A file over the
// limits, one that does not parse, and a document whose id errata cannot
// read hold objects it cannot read.
func (w *walk) manifest(p string) (manifest, error) {
	if m, ok := w.manifests[p]; ok {
		return m, nil
	}
	data, ok, err := w.readObjects(p)
	if err != nil || !ok || core.TemplateNotLiteral(p, nil) != nil {
		return manifest{opaque: true}, err
	}
	m := w.objectsOf(p, data)
	w.manifests[p] = m
	return m, nil
}

// objectsOf is what errata reads of data, the manifest p: the objects of
// its documents, and whether it holds one errata cannot read, or more
// than core.MaxValues. A manifest that writes one of kustomize's internal
// annotations, such as previousNames, has ids errata does not follow, so
// its objects stand as they are but their match is never known.
func (w *walk) objectsOf(p string, data []byte) manifest {
	docs, r := w.docs(p, data)
	m := manifest{opaque: r == nil}
	for _, d := range docs {
		o, held, readable := r.objectOf(d)
		m.opaque = m.opaque || !readable || len(m.objs) >= core.MaxValues
		if held && !m.opaque {
			m.objs = append(m.objs, o)
		}
	}
	m.opaque = m.opaque || keyed(docs, internal)
	return m
}

// readObjects reads p, a manifest or a patch, to the bytes and the count
// of files the manifests and patches before it left, max_bytes and
// core.MaxFiles, which they keep apart from the kustomization files'. One
// past them is not read, and ok is false.
func (w *walk) readObjects(p string) (data []byte, ok bool, err error) {
	if w.objFiles++; w.objFiles > core.MaxFiles {
		return nil, false, nil
	}
	data, err = w.reader.Read(core.Source{File: p, Limit: w.objLeft})
	switch {
	case errors.Is(err, core.ErrTooLarge):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	w.objLeft -= int64(len(data))
	return data, true, nil
}

// docs are the documents of data, the text of file or of a field of it,
// and what their parse noted; none when errata cannot parse them.
func (w *walk) docs(file string, data []byte) ([]*core.Node, *reading) {
	src := core.Source{File: file, Limit: w.x.Limit}
	if src.CheckNodes(data, core.YAMLFormat) != nil {
		return nil, nil
	}
	r := &reading{file: file, spec: w.x.spec, info: map[*core.Node]scalarInfo{}}
	docs, expanded, err := w.x.parse(data, w.spent.Expanded, func(n *core.Node, tag string, plain bool) {
		if n.Shape == core.Scalar {
			r.info[n] = scalarInfo{tag, plain}
		}
	})
	w.spent.Expanded = expanded
	if err != nil {
		return nil, nil
	}
	return docs, r
}

// objectOf is the object the document d states, and whether it states
// one, as kustomize's SliceFromBytes drops an empty document, and whether
// errata can read it: a mapping whose kind and metadata.name are stated,
// and no list, whose items kustomize takes as the objects.
func (r *reading) objectOf(d *core.Node) (o resource, held, readable bool) {
	if emptyDoc(d) {
		return resource{}, false, true
	}
	if d.Shape != core.Mapping {
		return resource{}, true, false
	}
	meta := d.Field["metadata"]
	if meta == nil || meta.Shape != core.Mapping {
		return resource{}, true, false
	}
	i, ok := idOf(d, meta)
	return resource{cur: i, breaks: breaks(d, i)}, true, ok && !strings.HasSuffix(i.kind, "List")
}

// idOf is the id the object d, of the metadata meta, states, and whether
// errata can read it: its kind and name stated, each field a scalar.
func idOf(d, meta *core.Node) (id, bool) {
	var i id
	var version string
	ok := true
	for _, f := range []struct {
		n    *core.Node
		to   *string
		need bool
	}{{d.Field["kind"], &i.kind, true}, {meta.Field["name"], &i.name, true}, {d.Field["apiVersion"], &version, false}, {meta.Field["namespace"], &i.namespace, false}} {
		text, read := scalarText(f.n, f.need)
		*f.to, ok = text, ok && read
	}
	i.group, i.version = groupVersion(version)
	return i, ok
}

// emptyDoc reports whether d is a document kustomize drops: null, or an
// empty mapping or list.
func emptyDoc(d *core.Node) bool {
	return null(d) || d.Shape != core.Scalar && len(d.Items) == 0 && len(d.Field) == 0
}

// scalarText is the text of n as kyaml's GetValue reads it, and whether
// errata can read it: a scalar, or with need false none at all. A null or
// empty one is none, as kyaml reads it.
func scalarText(n *core.Node, need bool) (string, bool) {
	switch {
	case !stated(n):
		return "", !need
	case n.Shape != core.Scalar || n.NotLiteral:
		return "", false
	}
	return n.Text, true
}

// groupVersion is the group and version of apiVersion, as resid's
// ParseGroupVersion splits it.
func groupVersion(apiVersion string) (group, version string) {
	if g, v, ok := strings.Cut(apiVersion, "/"); ok {
		return g, v
	}
	return "", apiVersion
}

// fileIn is the file r, a path the file of l names under key, names, and
// whether errata can read it: a URL kustomize fetches it cannot. A path a
// template computes, one outside the repository, one the repository does
// not hold, and one whose links lead out of l's directory are refused, as
// kustomize's loader refuses them.
func (w *walk) fileIn(l level, key string, r ref) (string, bool, error) {
	at := fmt.Sprintf("%s:%d: %s names %s", l.file, r.line, key, core.Quote(r.text))
	if httpFile(r.text) {
		return "", false, nil
	}
	p, err := local(at, l.dir, r)
	if err != nil {
		return "", false, err
	}
	if _, err := w.reader.Stat(core.Source{File: p}); err != nil {
		return "", false, w.missing(at, err)
	}
	return p, true, w.inDir(at, l, p)
}

// missing is the refusal of the path at names, which Stat answered err.
func (w *walk) missing(at string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s, which the repository does not hold; kustomize refuses it", at)
	}
	return fmt.Errorf("%s: %w", at, err)
}

// plugin checks r, an entry of key (generators, transformers or
// validators) in the file of l, as kustomize's
// configureExternalTransformers takes it: a document of its own when its
// text parses as objects, and else a path, which accumulateResources
// reads as it reads a resource.
func (w *walk) plugin(l level, key string, r ref) error {
	if !r.notLiteral && w.inline(l.file, r.text) {
		return nil
	}
	at := fmt.Sprintf("%s:%d: %s names %s", l.file, r.line, key, core.Quote(r.text))
	_, err := w.find(at, l, underResources, r)
	return err
}

// inline reports whether text, an entry of the file file, is a document
// kustomize's SliceFromBytes reads as objects, so takes as it is and not
// as a path: every document of it is a mapping that states a kind and a
// name, and it holds at least one.
func (w *walk) inline(file, text string) bool {
	docs, r := w.docs(file, []byte(text))
	if len(docs) == 0 {
		return false
	}
	for _, d := range docs {
		if _, held, readable := r.objectOf(d); !held || !readable {
			return false
		}
	}
	return true
}
