package encrypted

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
)

// The annotations of a SealedSecret's metadata that widen its scope, as
// sealed-secrets 0.36's v1alpha1 names them. The controller decrypts with
// the label the SealedSecret's own metadata gives (unseal's labelFor), so
// those are the annotations read here, not the template's.
const (
	clusterWide   = "sealedsecrets.bitnami.com/cluster-wide"
	namespaceWide = "sealedsecrets.bitnami.com/namespace-wide"
)

// object is one Kubernetes object of a manifest, as the kind reads it:
// the object's node, and its kind and name as text. computed marks an
// object whose kind or apiVersion the file only computes, which may be the
// kind it is read as, so what is read of it is not literal. unsure marks
// one an entry's name keeps because the file only computes the object's
// name, which may be that name or another, so what is read of it is not
// literal either.
type object struct {
	node     *core.Node
	kind     string
	computed bool
	unsure   bool // kept by an entry's name though the file only computes the object's
}

// field is the node under key in the mapping n, or nil.
func field(n *core.Node, keys ...string) *core.Node {
	for _, k := range keys {
		if n == nil || n.Shape != core.Mapping {
			return nil
		}
		n = n.Field[k]
	}
	return n
}

// text is the text of the scalar n, "" for null, a container or none.
func text(n *core.Node) string {
	if n == nil || n.Shape != core.Scalar || n.Type == core.TypeNull {
		return ""
	}
	return n.Text
}

// notLiteral reports whether the file only computes any of ns.
func notLiteral(ns ...*core.Node) bool {
	for _, n := range ns {
		if n != nil && n.NotLiteral {
			return true
		}
	}
	return false
}

// objectsOf is each object of docs that is a SealedSecret, a Secret, or,
// when its kind or apiVersion is computed, holds what one holds: the
// SealedSecret's spec.encryptedData or a Secret's data or stringData. A
// SealedSecret is of the API group bitnami.com, v1alpha1, and a Secret of
// the core group, v1.
func objectsOf(docs []*core.Node) []object {
	var out []object
	for _, n := range workload.Objects(docs) {
		computed := notLiteral(n, field(n, "kind"), field(n, "apiVersion"))
		kind, version := text(field(n, "kind")), text(field(n, "apiVersion"))
		switch {
		case kind == "SealedSecret" && version == "bitnami.com/v1alpha1",
			computed && field(n, "spec", "encryptedData") != nil:
			out = append(out, object{node: n, kind: "SealedSecret", computed: computed})
		case kind == "Secret" && version == "v1",
			computed && (field(n, "data") != nil || field(n, "stringData") != nil):
			out = append(out, object{node: n, kind: "Secret", computed: computed})
		}
	}
	return out
}

// name is the text of the object's metadata.name.
func (o object) name() string { return text(field(o.node, "metadata", "name")) }

// secret is how a value's text names the Secret the object makes: its
// namespace and name, as prod/db, when its metadata writes a namespace,
// and its name alone otherwise (secretName).
func (o object) secret() string { return secretName(o.node, o.name()) }

// secretName is name as a value's text names a Secret, with the namespace
// obj's metadata writes before it when it writes one: the namespace the
// Secret is made in, or the one a workload reads it from. A rule then
// matches a reference with a Secret by the namespace when both write one,
// and by name alone when either leaves it to a kustomization or to kubectl
// (docs/reference.md, The encrypted plugin).
func secretName(obj *core.Node, name string) string {
	if ns := text(field(obj, "metadata", "namespace")); ns != "" {
		return ns + "/" + name
	}
	return name
}

// origin names the object as a value's condition does: its kind, and its
// namespace and name when it writes them, as in SealedSecret "prod/db".
// A name or namespace the file only computes, such as one sops encrypted,
// is left out.
func (o object) origin() string {
	if o.idNotLiteral() {
		return o.kind
	}
	return named(o.kind, o.node)
}

// named is kind and the namespace and name obj's metadata writes, quoted
// and clipped as workload.Origin writes them.
func named(kind string, obj *core.Node) string {
	meta := field(obj, "metadata")
	name := text(field(meta, "name"))
	if ns := text(field(meta, "namespace")); ns != "" && name != "" {
		name = ns + "/" + name
	}
	if name == "" {
		return kind
	}
	return kind + " " + core.Quote(name)
}

// nameNotLiteral reports whether the object's name, which an entry's name
// keeps it by, is one the file only computes.
func (o object) nameNotLiteral() bool {
	return o.computed || notLiteral(field(o.node, "metadata"), field(o.node, "metadata", "name"))
}

// idNotLiteral reports whether the object's name or namespace, which a
// Secret's key is named by, is one the file only computes.
func (o object) idNotLiteral() bool {
	return o.nameNotLiteral() || notLiteral(field(o.node, "metadata", "namespace"))
}

// mappingAt is the mapping under keys in the object, nil when it is
// missing or null, and a refusal of anything else: kubectl refuses such
// an object, so errata cannot say what it holds.
func (o object) mappingAt(file string, keys ...string) (*core.Node, error) {
	n := field(o.node, keys...)
	if n == nil || n.Shape == core.Scalar && n.Type == core.TypeNull {
		return nil, nil
	}
	if n.Shape != core.Mapping {
		return nil, fmt.Errorf("%s:%d: the %s's %s is %s, not a mapping, which Kubernetes refuses", file, n.Line, o.kind, strings.Join(keys, "."), shapeOf(n))
	}
	return n, nil
}

// keyLine is the line of the key the value v stands under: the line YAML
// writes it on, or v's own line in JSON, whose reader sets no key line.
func keyLine(v *core.Node) int {
	if v.KeyLine > 0 {
		return int(v.KeyLine)
	}
	return v.Line
}

// v1Data refuses a SealedSecret that seals the whole Secret in the
// deprecated spec.data: its keys are in the ciphertext. A null spec.data
// is none, as the controller reads it.
func (o object) v1Data(file string) error {
	if d := field(o.node, "spec", "data"); d != nil && (d.Shape != core.Scalar || d.Type != core.TypeNull) {
		return fmt.Errorf("%s:%d: the SealedSecret seals the whole Secret in spec.data, the form before encryptedData, whose keys only the controller's key can read; reseal it with kubeseal", file, d.Line)
	}
	return nil
}

// sealedKeys is a value for each key of the SealedSecret's encryptedData.
func (o object) sealedKeys(file string) ([]check.Value, error) {
	if err := o.v1Data(file); err != nil {
		return nil, err
	}
	data, err := o.mappingAt(file, "spec", "encryptedData")
	if err != nil || data == nil {
		return nil, err
	}
	out := make([]check.Value, len(data.Keys))
	for i, k := range data.Keys {
		out[i] = check.Value{Text: k, At: check.Location{File: file, Line: keyLine(data.Vals[i])}, NotLiteral: o.computed || o.unsure || data.NotLiteral || templated(k), Key: k, HasKey: true, Condition: o.origin()}
	}
	return out, nil
}

// markComputed marks not literal all the object holds when the file only
// computes its kind or apiVersion, which may make it another kind.
func (o object) markComputed() {
	if o.computed {
		markAll(o.node)
	}
}

// sealedText is the text a value of a SealedSecret's encryptedData or
// spec.data is read as, in place of its ciphertext, which would otherwise
// reach errata's output: a rule's message, SARIF and the CI log.
const sealedText = "<sealed>"

// hideSealed marks not literal each value of a SealedSecret of docs that
// the controller holds encrypted, every value of encryptedData and
// spec.data, and puts sealedText in place of its ciphertext. The mapping
// of encryptedData stays as the file writes it, so its keys are literal.
func hideSealed(docs []*core.Node) {
	for _, o := range objectsOf(docs) {
		if o.kind != "SealedSecret" {
			continue
		}
		for _, keys := range [][]string{{"spec", "encryptedData"}, {"spec", "data"}} {
			switch n := field(o.node, keys...); {
			case n == nil:
			case n.Shape == core.Mapping:
				for _, v := range n.Vals {
					seal(v)
				}
			default:
				seal(n)
			}
		}
	}
}

// seal marks n and every node under it not literal, and puts sealedText
// in place of the text of each scalar that is not null.
func seal(n *core.Node) {
	n.NotLiteral = true
	if n.Shape == core.Scalar && n.Type != core.TypeNull {
		n.Text = sealedText
	}
	for _, v := range n.Vals {
		seal(v)
	}
	for _, it := range n.Items {
		seal(it)
	}
}

// markTemplated marks not literal each scalar of n that holds {{: a Helm
// chart's template, or a SealedSecret template's data, which the
// controller renders as a Go template. Either text is not what the cluster
// gets, as the gitops kind reads a manifest.
func markTemplated(n *core.Node) {
	if n.Shape == core.Scalar && templated(n.Text) {
		n.NotLiteral = true
	}
	for _, v := range n.Vals {
		markTemplated(v)
	}
	for _, it := range n.Items {
		markTemplated(it)
	}
}

// templated reports whether text holds {{, which a template renders.
func templated(text string) bool { return strings.Contains(text, "{{") }

// markAll marks n and every node under it not literal.
func markAll(n *core.Node) {
	n.NotLiteral = true
	for _, v := range n.Vals {
		markAll(v)
	}
	for _, it := range n.Items {
		markAll(it)
	}
}

// scope is the SealedSecret's sealing scope, which says where its Secret
// may be unsealed: cluster-wide or namespace-wide when its metadata's
// annotation of that name is the text true, as the controller compares it,
// and strict otherwise, at the line of the annotation that decides it or
// of the object. Kubernetes takes only a string as an annotation's value,
// so one that is not, such as true unquoted, is refused.
func (o object) scope(file string) (check.Value, error) {
	ann, err := o.mappingAt(file, "metadata", "annotations")
	if err != nil {
		return check.Value{}, err
	}
	v := check.Value{Text: "strict", At: check.Location{File: file, Line: o.node.Line}, Condition: o.origin(),
		NotLiteral: o.computed || o.unsure || notLiteral(field(o.node, "metadata"), ann)}
	return annotatedScope(file, ann, v)
}

// annotatedScope is v, the strict scope, changed to the scope the first of
// the two annotations of ann that is the text true names.
func annotatedScope(file string, ann *core.Node, v check.Value) (check.Value, error) {
	for _, a := range []struct{ key, scope string }{{clusterWide, "cluster-wide"}, {namespaceWide, "namespace-wide"}} {
		n := field(ann, a.key)
		if n == nil {
			continue
		}
		if n.Shape != core.Scalar || n.Type != core.TypeString && !n.NotLiteral {
			return check.Value{}, fmt.Errorf("%s:%d: the annotation %s is %s, and Kubernetes takes only a string as an annotation's value; quote it", file, n.Line, a.key, shapeOf(n))
		}
		v.NotLiteral = v.NotLiteral || n.NotLiteral
		if n.Text == "true" || n.NotLiteral {
			v.Text, v.At.Line = a.scope, n.Line
			return v, nil
		}
	}
	return v, nil
}

// shapeOf names what n is in a message: a mapping, a list, or the value
// of a scalar, quoted.
func shapeOf(n *core.Node) string {
	switch n.Shape {
	case core.Mapping:
		return "a mapping"
	case core.Sequence:
		return "a list"
	case core.Scalar:
	}
	return "the value " + core.Quote(n.Text)
}

// secretKeys is a value for each key of the Secret the object makes, its
// text the Secret's name and the key, as name/key. A Secret's keys are
// those of its data and stringData, each once. A SealedSecret's are those of
// its encryptedData and of its template's data, but a key whose template
// value is null, which the controller removes.
func (o object) secretKeys(file string) ([]check.Value, error) {
	groups := [][]string{{"data"}, {"stringData"}}
	if o.kind == "SealedSecret" {
		if err := o.v1Data(file); err != nil {
			return nil, err
		}
		groups = [][]string{{"spec", "encryptedData"}, {"spec", "template", "data"}}
	}
	out, err := o.groupKeys(file, groups)
	if err != nil {
		return nil, err
	}
	if o.kind == "SealedSecret" {
		out = o.removed(out)
	}
	return out, nil
}

// groupKeys is a value for each key of the mappings at groups, each key
// once, in their order.
func (o object) groupKeys(file string, groups [][]string) ([]check.Value, error) {
	var out []check.Value
	seen := map[string]bool{}
	for _, g := range groups {
		m, err := o.mappingAt(file, g...)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		for i, k := range m.Keys {
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, check.Value{Text: o.secret() + "/" + k, At: check.Location{File: file, Line: keyLine(m.Vals[i])}, NotLiteral: o.idNotLiteral() || o.unsure || m.NotLiteral || templated(k), Key: k, HasKey: true, Condition: o.origin()})
		}
	}
	return out, nil
}

// removed is vs without the keys the SealedSecret's template data sets to
// null, which unseal deletes from the Secret, even one encryptedData holds.
func (o object) removed(vs []check.Value) []check.Value {
	data := field(o.node, "spec", "template", "data")
	if data == nil || data.Shape != core.Mapping {
		return vs
	}
	out := vs[:0]
	for _, v := range vs {
		if n := data.Field[v.Key]; n == nil || n.Shape != core.Scalar || n.Type != core.TypeNull {
			out = append(out, v)
		}
	}
	return out
}

// ref is one reference of a workload to a key of a Secret: its value,
// the Secret's name as the file writes it, and whether the file only
// computes that name, which an entry's name then cannot tell apart.
type ref struct {
	value    check.Value
	name     string
	computed bool
}

// secretRefs is a reference for each key of a Secret that a workload of
// docs reads: an env entry's valueFrom.secretKeyRef, and an item of a
// secret volume or of a projected volume's secret source. Its text is the
// Secret's name and the key, as name/key, after the workload's namespace
// when it writes one, at the line of the key, its condition the container
// or the volume that reads it. A reference marked optional: true is left
// out: the pod starts without the key. A workload whose kind the file only
// computes and that holds containers or volumes at some kind's pod spec is
// refused, as the k8s kind refuses it, and so is one that holds a node the
// file only computes where a reference may be (opaque).
func secretRefs(file string, docs []*core.Node) ([]ref, error) {
	var out []ref
	for _, obj := range workload.Objects(docs) {
		if err := workload.Uncertain(obj, workload.Containers|workload.Volumes); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		rs, err := objectRefs(file, obj)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
	}
	return out, nil
}

// objectRefs is the references of obj's pod spec, from its containers'
// env and from its volumes.
func objectRefs(file string, obj *core.Node) ([]ref, error) {
	spec := workload.PodSpec(obj)
	if spec == nil {
		return nil, nil
	}
	for _, g := range []workload.Group{workload.Regular, workload.Init, workload.Ephemeral} {
		if err := opaqueList(file, g.Key(), spec.Field[g.Key()]); err != nil {
			return nil, err
		}
	}
	var out []ref
	for _, c := range workload.Of(obj) {
		rs, err := envRefs(file, obj, spec, c)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
	}
	rs, err := volumeRefs(file, obj, spec)
	return append(out, rs...), err
}

// opaque refuses n, a node where a reference to a Secret's key may be,
// when the file only computes it, whatever its shape, such as env: !Ref
// envs: the program that loads the file may make references of it, and
// reading none would let a rule pass on references errata never read.
// what names n in the message. A mapping under a tag is refused too, such
// as valueFrom: !Ref {}: the program may replace it, or add the very key
// that makes it a reference (pyyaml-include's !inc {urlpath: x}).
func opaque(file, what string, n *core.Node) error {
	if n == nil || !n.NotLiteral {
		return nil
	}
	return computedAt(file, what, n)
}

// computedAt is the refusal of n, named what, a node the file only
// computes where references to a Secret's keys may be.
func computedAt(file, what string, n *core.Node) error {
	return fmt.Errorf("%s:%d: the %s is a node the file only computes, so errata cannot tell which keys of a Secret it reads; it refuses rather than read no reference", file, n.Line, what)
}

// opaqueList refuses list, a list where references to a Secret's keys
// may be, when the file only computes it, whatever its shape: a tag may
// make a list of a mapping, or add items to a list. It refuses too an item
// of it that is opaque.
func opaqueList(file, what string, list *core.Node) error {
	if list == nil {
		return nil
	}
	if list.NotLiteral {
		return computedAt(file, what, list)
	}
	for _, it := range list.Items {
		if err := opaque(file, "item of "+what, it); err != nil {
			return err
		}
	}
	return nil
}

// envRefs is a reference for each secretKeyRef of the env of c, a
// container of spec, obj's pod spec.
func envRefs(file string, obj, spec *core.Node, c workload.Container) ([]ref, error) {
	env := field(c.Node, "env")
	if err := opaqueList(file, "env", env); err != nil || env == nil {
		return nil, err
	}
	var out []ref
	for _, e := range env.Items {
		from := field(e, "valueFrom")
		if err := opaque(file, "valueFrom", from); err != nil {
			return nil, err
		}
		sk := field(from, "secretKeyRef")
		if err := opaque(file, "secretKeyRef", sk); err != nil {
			return nil, err
		}
		if sk != nil {
			out = append(out, keyRef(file, obj, sk, "name", field(sk, "key"), workload.Origin(obj, c), spec, c.Node, e, from)...)
		}
	}
	return out, nil
}

// volumeRefs is a reference for each item of a secret volume, or of a
// secret source of a projected volume, among the volumes of spec, obj's
// pod spec.
func volumeRefs(file string, obj, spec *core.Node) ([]ref, error) {
	volumes := spec.Field["volumes"]
	if err := opaqueList(file, "volumes", volumes); err != nil || volumes == nil {
		return nil, err
	}
	var out []ref
	for _, v := range volumes.Items {
		rs, err := volumeOf(file, obj, spec, v)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
	}
	return out, nil
}

// volumeOf is the references of the volume v of spec: its secret's items,
// and the items of each secret source of its projected sources.
func volumeOf(file string, obj, spec, v *core.Node) ([]ref, error) {
	where := named(text(field(obj, "kind")), obj) + " volume " + core.Quote(text(field(v, "name")))
	s, projected := field(v, "secret"), field(v, "projected")
	if err := opaque(file, "secret", s); err != nil {
		return nil, err
	}
	if err := opaque(file, "projected", projected); err != nil {
		return nil, err
	}
	out, err := itemRefs(file, obj, s, "secretName", where, spec, v)
	if err != nil {
		return nil, err
	}
	sources := field(projected, "sources")
	if err := opaqueList(file, "sources", sources); err != nil || sources == nil {
		return out, err
	}
	for _, src := range sources.Items {
		s := field(src, "secret")
		if err := opaque(file, "secret", s); err != nil {
			return nil, err
		}
		rs, err := itemRefs(file, obj, s, "name", where, spec, v, projected, src)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
	}
	return out, nil
}

// itemRefs is a reference for each key of the items of src, a secret
// volume or projection whose Secret's name is under nameKey; none when src
// is nil.
func itemRefs(file string, obj, src *core.Node, nameKey, where string, holders ...*core.Node) ([]ref, error) {
	items := field(src, "items")
	if err := opaqueList(file, "items", items); err != nil || items == nil {
		return nil, err
	}
	var out []ref
	for _, it := range items.Items {
		out = append(out, keyRef(file, obj, src, nameKey, field(it, "key"), where, append(holders, it)...)...)
	}
	return out, nil
}

// keyRef is the reference r of the workload obj names under nameKey, to
// the key key, and holders are the nodes between them, any of which the
// file may only compute. A reference with optional: true is none. An
// optional that is no bool, such as yes, which kubectl's YAML 1.1 reads as
// true and errata's YAML as text, leaves the value not literal.
func keyRef(file string, obj, r *core.Node, nameKey string, key *core.Node, where string, holders ...*core.Node) []ref {
	opt := field(r, "optional")
	if optional(opt) {
		return nil
	}
	name := field(r, nameKey)
	line := r.Line
	if key != nil {
		line = key.Line
	}
	meta := field(obj, "metadata")
	computed := notLiteral(append(holders, obj, r, name)...)
	nl := computed || notLiteral(meta, field(meta, "namespace"), key, opt) || notBool(opt)
	v := check.Value{Text: secretName(obj, text(name)) + "/" + text(key), At: check.Location{File: file, Line: line}, NotLiteral: nl, Key: text(key), HasKey: true, Condition: where}
	return []ref{{value: v, name: text(name), computed: computed}}
}

// optional reports whether opt, a reference's optional, is the bool true.
func optional(opt *core.Node) bool {
	return opt != nil && !opt.NotLiteral && opt.Type == core.TypeBool && opt.Text == "true"
}

// notBool reports whether opt, a reference's optional, is a scalar that
// is neither a bool nor null, such as yes, which kubectl reads otherwise.
func notBool(opt *core.Node) bool {
	return opt != nil && opt.Type != core.TypeBool && opt.Type != core.TypeNull
}
