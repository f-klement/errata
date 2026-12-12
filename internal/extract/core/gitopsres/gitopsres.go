// Package gitopsres reads the fields of the GitOps resources Argo CD and
// Flux reconcile, as core's tree holds them: where each kind writes its
// source, its revision, its chart and the chart's version, its path, its
// destination, its sync options and its interval. An object is one of
// them by its kind and its API group, so Flux's Kustomization is told
// apart from kustomize's own. An ApplicationSet's template is read with
// the elements of its list generators put in for a placeholder that is
// the whole value; any other placeholder, and one another generator
// fills, is not literal. Each rule follows the controller's code, cited
// where it is applied: the sources Argo CD syncs from, the one ref Flux
// checks out, the elements as the list generator types them. It reads a
// tree a reader parsed, opens no file
// and fetches nothing a source names. Readers of GitOps resources share
// it, since no reader imports another: the gitops extractor reads every
// field, and the dependency extractor reads the chart versions.
package gitopsres

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// The fields a rule reads, by the name it writes.
const (
	Source      = "source"
	Revision    = "revision"
	Chart       = "chart"
	Version     = "version"
	Path        = "path"
	Destination = "destination"
	Namespace   = "namespace"
	SyncOptions = "sync_options"
	Interval    = "interval"
	ValueFiles  = "value_files"
)

// Hit is one value a field reads in an object.
type Hit struct {
	// Node is the scalar the value is.
	Node *core.Node
	// At is where Node stands in the object, such as
	// spec.sources[1].repoURL, for a report.
	At string
	// NotLiteral marks a placeholder of an ApplicationSet's template that
	// no list element fills, every value of a template a templatePatch
	// or a generator's own template may override, a Flux chart's version
	// the controller ignores (fluxVersion), and the targetRevision of an
	// Argo CD source with a tagPrefix.
	NotLiteral bool
	// Constraint marks a value the controller reads as a constraint of
	// Masterminds/semver: a chart's version, and a Flux source's semver
	// ref. Ranged says when errata cannot vouch for it.
	Constraint bool
	// Tagged marks the targetRevision of an Argo CD source that names no
	// chart, which Argo CD resolves against the repository's tags when
	// Masterminds/semver reads it as a constraint (tagConstraint), and as
	// HEAD when it is empty. Ranged says when errata cannot vouch for it.
	Tagged bool
	// Repository and Path place a value file (ValueFiles) as Argo CD reads
	// it: the repoURL of the source whose repository holds it, and its
	// path from that repository's top, cleaned, which a ../ starts when
	// it climbs above the top. Both are "" for any other value, and for a
	// value file errata cannot place, which is NotLiteral.
	Repository, Path string
	// Why is the cause of a NotLiteral value file that the file does not
	// compute, for the rule's message (check.Value.NotLiteralWhy): a URL,
	// and an entry of a source that names a chart. It is "" for any other
	// value.
	Why string
}

// Ranged reports whether errata cannot vouch for h as the value the
// controller takes, so a reader marks it not literal: a constraint
// (Constraint) other than one exact version, such as 1.2.3 or
// v1.2.3-rc.1, and a Tagged revision that is empty or that Argo CD
// resolves as a constraint. Argo CD and Flux read a constraint as
// Masterminds/semver reads one, which errata's semver reads otherwise in
// places (~> 1.2 is below 1.3 there, below 2.0 in RubyGems' reading).
func (h Hit) Ranged() bool {
	switch {
	case h.Constraint:
		return !core.ChartRelease(h.Node.Text)
	case h.Tagged:
		return h.Node.Text == "" || tagConstraint(h.Node.Text)
	}
	return false
}

// NotLiteralIn reports whether a reader marks h not literal, read from a
// YAML file when yaml is set and from a JSON one otherwise: a mark the
// field or the parser gave it, a value errata cannot vouch for (Ranged),
// one a template or Flux computes (Computed), and in YAML one the
// controllers may read as no string (Retyped).
func (h Hit) NotLiteralIn(yaml bool) bool {
	t := h.Node.Text
	return h.NotLiteral || h.Node.NotLiteral || h.Ranged() || Computed(t) || yaml && Retyped(t)
}

// reader reads one field of an object.
type reader func(obj *core.Node) ([]Hit, error)

// kind is one GitOps kind: the API group its apiVersion names, and its
// fields.
type kind struct {
	group  string
	fields map[string]reader
}

// The API groups of the kinds.
const (
	argoGroup      = "argoproj.io"
	fluxSource     = "source.toolkit.fluxcd.io"
	fluxHelm       = "helm.toolkit.fluxcd.io"
	fluxKustomize  = "kustomize.toolkit.fluxcd.io"
	appSpec        = "spec"
	appSetTemplate = "spec.template.spec"
)

// kinds are the GitOps kinds, by the kind an object writes.
var kinds = map[string]kind{
	"Application":    {argoGroup, appFields(application)},
	"ApplicationSet": {argoGroup, appSetFields()},
	"AppProject": {argoGroup, map[string]reader{
		Source:      items("spec.sourceRepos"),
		Destination: projectDestinations("server", "name"),
		Namespace:   projectDestinations("namespace"),
	}},
	"GitRepository": {fluxSource, map[string]reader{
		Source: scalars("spec.url"),
		// The ref the controller checks out: the first of these written,
		// in the order of the switch in fluxcd/pkg git/gogit Client.clone,
		// which tries tag before semver where the API's comments say the
		// reverse.
		Revision: first("spec.ref.commit", "spec.ref.name", "spec.ref.tag", "spec.ref.semver", "spec.ref.branch"),
		Interval: scalars("spec.interval"),
	}},
	"OCIRepository": {fluxSource, map[string]reader{
		Source: scalars("spec.url"),
		// As OCIRepositoryReconciler.getArtifactRef takes them.
		Revision: first("spec.ref.digest", "spec.ref.semver", "spec.ref.tag"),
		Interval: scalars("spec.interval"),
	}},
	"HelmRepository": {fluxSource, map[string]reader{
		Source:   scalars("spec.url"),
		Interval: scalars("spec.interval"),
	}},
	"HelmChart": {fluxSource, map[string]reader{
		Source:   scalars("spec.sourceRef.name"),
		Chart:    scalars("spec.chart"),
		Version:  fluxVersion("spec"),
		Interval: scalars("spec.interval"),
	}},
	"HelmRelease": {fluxHelm, map[string]reader{
		Source:    scalars("spec.chart.spec.sourceRef.name", "spec.chartRef.name"),
		Chart:     scalars("spec.chart.spec.chart"),
		Version:   fluxVersion("spec.chart.spec"),
		Namespace: scalars("spec.targetNamespace"),
		Interval:  scalars("spec.interval"),
	}},
	"Kustomization": {fluxKustomize, map[string]reader{
		Source:    scalars("spec.sourceRef.name"),
		Path:      scalars("spec.path"),
		Namespace: scalars("spec.targetNamespace"),
		Interval:  scalars("spec.interval"),
	}},
}

// Kinds are the GitOps kinds, sorted.
func Kinds() []string { return slices.Sorted(maps.Keys(kinds)) }

// Fields are the fields of the GitOps kind k, sorted, or nil when k is
// none.
func Fields(k string) []string {
	if _, ok := kinds[k]; !ok {
		return nil
	}
	return slices.Sorted(maps.Keys(kinds[k].fields))
}

// KindOf is the GitOps kind obj is, or "" when it is none: the kind it
// writes, when its apiVersion names that kind's group, at any version.
func KindOf(obj *core.Node) string {
	k := text(obj, "kind")
	info, ok := kinds[k]
	if !ok {
		return ""
	}
	group, _, found := strings.Cut(text(obj, "apiVersion"), "/")
	if !found || group != info.group {
		return ""
	}
	return k
}

// Name is obj's metadata.name, or "" when it writes no scalar there.
func Name(obj *core.Node) string { return text(member(obj, "metadata"), "name") }

// Read is the values of field in obj, an object of a GitOps kind (KindOf),
// in the order the kind's table lists their places. A field the kind has
// not, or an object of no GitOps kind, reads none. A place that holds a
// mapping or a list where the kind writes a scalar, or a scalar where it
// writes a list, is an error: the controller refuses such an object.
func Read(obj *core.Node, field string) ([]Hit, error) {
	return ReadAs(obj, KindOf(obj), field)
}

// ReadAs is Read of obj as an object of the GitOps kind k, whatever kind
// it writes: a reader that chose obj by a kind the file only computes,
// such as kind: !Ref K, reads it as the kind it chose.
func ReadAs(obj *core.Node, k, field string) ([]Hit, error) {
	r := kinds[k].fields[field]
	if r == nil {
		return nil, nil
	}
	return r(obj)
}

// Computed reports whether a controller or an engine computes text rather
// than taking it as written: it holds {{, a template's tag, as a Helm
// chart's template or an ApplicationSet's placeholder writes it, or a ${
// before a name and a }, which Flux's post-build substitution replaces,
// as in ${cluster} or ${region:=eu}.
func Computed(text string) bool {
	return strings.Contains(text, "{{") || FluxVariable(text)
}

// FluxVariable reports whether text holds a ${ before a name and a },
// which Flux's post-build substitution replaces.
func FluxVariable(text string) bool {
	parts := strings.Split(text, "${")
	for _, rest := range parts[1:] {
		if substituted(rest) {
			return true
		}
	}
	return false
}

// Retyped reports whether kubectl, Argo CD or Flux may read the string
// text of a YAML file as no string: they load YAML 1.1 with
// sigs.k8s.io/yaml, which reads a plain on as a boolean and 0b1 as a
// number, where errata's YAML 1.2 tree holds text, and the API server
// refuses either where the field is a string. The tree does not say
// whether the file quoted text, so a quoted "on" is retyped too, which
// errs toward not literal; a text the loader cannot read as one plain
// scalar, such as a: b, was quoted, and is no string of another kind.
func Retyped(text string) bool {
	kept, ok := yaml11.String(text)
	return ok && !kept
}

// substituted reports whether rest, the text after a ${, is a variable
// Flux's substitution reads: a letter, an _ or the # of a length first,
// and a } after it.
func substituted(rest string) bool {
	if rest == "" || !strings.Contains(rest, "}") {
		return false
	}
	c := rest[0]
	return c == '_' || c == '#' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// text is the text of the scalar under key in the mapping n, or "".
func text(n *core.Node, key string) string {
	v := member(n, key)
	if v == nil || v.Shape != core.Scalar {
		return ""
	}
	return v.Text
}

// member is the node at the dotted path keys below n, or nil when a step is
// missing or not a mapping.
func member(n *core.Node, keys string) *core.Node {
	for k := range strings.SplitSeq(keys, ".") {
		if n == nil || n.Shape != core.Mapping {
			return nil
		}
		n = n.Field[k]
	}
	return n
}

// scalar adds to out the scalar at key below n, whose place in the object
// is at, when it is there and not null; a mapping or a list there is an
// error.
func scalar(out []Hit, n *core.Node, at, key string) ([]Hit, error) {
	v := member(n, key)
	if v == nil || null(v) {
		return out, nil
	}
	where := join(at, key)
	if v.Shape != core.Scalar {
		return nil, core.LineError(v.Line, "%s is %s, not a scalar", where, v.Shape)
	}
	if v.Type != core.TypeString {
		return nil, core.LineError(v.Line, "%s is %s, not a string, which the resource's schema refuses", where, typeName(v.Type))
	}
	return append(out, Hit{Node: v, At: where}), nil
}

// typeName names a scalar type other than a string, for a message.
func typeName(t core.ScalarType) string {
	if t == core.TypeBool {
		return "a boolean"
	}
	return "a number"
}

// scalars reads the scalar at each of the dotted paths below the object.
func scalars(paths ...string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		var out []Hit
		var err error
		for _, p := range paths {
			if out, err = scalar(out, obj, "", p); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
}

// first reads the first scalar there and not empty of those at the dotted
// paths below the object, each checked, as a controller takes the first
// ref of its order of precedence: Client.clone and getArtifactRef test
// each ref with != "", so an empty one is the ref left out. A semver ref
// is a constraint (Hit.Constraint).
func first(paths ...string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		out, err := scalars(paths...)(obj)
		if err != nil {
			return nil, err
		}
		for _, h := range out {
			if h.Node.Text != "" {
				h.Constraint = strings.HasSuffix(h.At, ".semver")
				return []Hit{h}, nil
			}
		}
		return nil, nil
	}
}

// fluxVersion reads the version of the chart whose spec is at the dotted
// path at, a constraint (Hit.Constraint). Flux takes it only from a
// HelmRepository: a chart from a GitRepository or a Bucket has the version
// its Chart.yaml writes (builder_local.go, result.Version), and the API
// types say the version is ignored there, so any sourceRef.kind but
// HelmRepository makes it not literal.
func fluxVersion(at string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		out, err := constraints(at + ".version")(obj)
		return ignored(obj, at, out), err
	}
}

// ignored is versions, each not literal unless the chart whose spec is at
// at in obj comes from a HelmRepository.
func ignored(obj *core.Node, at string, versions []Hit) []Hit {
	if text(obj, at+".sourceRef.kind") != "HelmRepository" {
		for i := range versions {
			versions[i].NotLiteral = true
		}
	}
	return versions
}

// constraints reads the scalar at each of the dotted paths below the
// object, each a constraint (Hit.Constraint).
func constraints(paths ...string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		out, err := scalars(paths...)(obj)
		for i := range out {
			out[i].Constraint = true
		}
		return out, err
	}
}

// items reads each item of the list at the dotted path below the object,
// which is a list of scalars.
func items(path string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		return list(nil, obj, "", path)
	}
}

// list adds to out each item of the list at key below n, whose place is at:
// a null item is passed over, and a list that is not one, or an item that
// is not a scalar, is an error.
func list(out []Hit, n *core.Node, at, key string) ([]Hit, error) {
	l, where, err := sequence(n, at, key)
	if l == nil || err != nil {
		return out, err
	}
	for i, item := range l.Items {
		if out, err = scalar(out, wrap(item), fmt.Sprintf("%s[%d]", where, i), ""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sequence is the list at key below n and its place, nil when it is not
// there or null, and an error when it is no list or an empty one the file
// only computes (computedEmpty).
func sequence(n *core.Node, at, key string) (*core.Node, string, error) {
	l := member(n, key)
	where := join(at, key)
	switch {
	case l == nil || null(l):
		return nil, where, nil
	case l.Shape != core.Sequence:
		return nil, where, core.LineError(l.Line, "%s is not a list", where)
	}
	return l, where, computedEmpty(l, where)
}

// computedEmpty refuses l, the list at where, when the file only computes
// it and it holds no item, such as one under a tag errata does not know:
// the program that loads the file may give it items, and reading none
// would be a value errata cannot vouch for. An item of a list the file
// computes is marked by the parser, so a value read there is not literal.
func computedEmpty(l *core.Node, where string) error {
	if !l.NotLiteral || len(l.Items) > 0 {
		return nil
	}
	return core.LineError(l.Line, "%s is a list the file only computes and holds no item, which the program that loads the file may fill; errata cannot tell, so it refuses rather than read none", where)
}

// null reports whether n is a null scalar, which the controller reads as
// the field left out.
func null(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// wrap is a mapping whose one key, "", holds n, so scalar reads an item as
// it reads a field.
func wrap(n *core.Node) *core.Node {
	return &core.Node{Shape: core.Mapping, Field: map[string]*core.Node{"": n}}
}

// join is the place of key below the place at: key alone at the top, at
// alone for the key "" of an item.
func join(at, key string) string {
	switch {
	case at == "":
		return key
	case key == "":
		return at
	}
	return at + "." + key
}

// projectDestinations reads the keys of each item of an AppProject's
// spec.destinations.
func projectDestinations(keys ...string) reader {
	return func(obj *core.Node) ([]Hit, error) {
		l, where, err := sequence(obj, "", "spec.destinations")
		if l == nil || err != nil {
			return nil, err
		}
		var out []Hit
		for i, d := range l.Items {
			for _, k := range keys {
				if out, err = scalar(out, d, fmt.Sprintf("%s[%d]", where, i), k); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	}
}
