package kustomize

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// kfile is what one kustomization file states that the read needs: its
// kind, the resources and components it names, the statements of the
// field the spec reads and of the fields that decide which object a value
// lands on, and which of its steps errata does not read.
type kfile struct {
	kind       string
	resources  []ref
	components []ref
	// namespace, prefix and suffix are the file's namespace, namePrefix and
	// nameSuffix, nil when it states none.
	namespace, prefix, suffix *check.Value
	// images are its images entries and then its imageTags entries, the
	// order kustomize's FixKustomization appends them in.
	images []image
	// charts are the versions of its helmCharts entries of the spec's name.
	charts []check.Value
	// generators are its configMapGenerator entries, every name.
	generators []generator
	unread     unread
	// walks are the builtin transformers it runs that walk field specs.
	walks walks
	// helm and configMaps say whether the file inflates a chart, and
	// whether it generates a ConfigMap or a Secret.
	helm, configMaps bool
	// psm and patches are its patchesStrategicMerge and patches entries,
	// made its configMapGenerator and secretGenerator entries, replicas
	// the names its replicas entries give, sources the paths its
	// generators read, and plugins its generators, transformers and
	// validators entries, for every read (matched).
	psm      []ref
	patches  []patchEntry
	made     []madeEntry
	replicas []ref
	sources  []ref
	plugins  []pluginRef
}

// unread is which steps of a file's build errata does not read, each of
// which may change any field: before is patchesStrategicMerge and patches,
// which kustomize runs before namespace; middle is labels with fields of
// their own and patchesJson6902, after nameSuffix; after is replacements
// and transformers, after images; generators is generators, after the
// file's own generators; whole is vars, configurations and crds, which
// bear on the whole build. fails is a vars, replacements or
// patchesJson6902 entry (failing), a labels entry with fields of its
// own, which may fail the build where errata does not tell: kustomize
// refuses a field spec whose path meets a scalar, and errata does not
// read the fields it walks, or one that states
// includeVolumeClaimTemplates, which kustomize v5.8.1 refuses. schema is an openapi field,
// whose schema may scope a kind other than kustomize's builtin one does,
// so errata cannot tell which objects share a namespace. adds is a
// transformers entry, which, as a plugin, may add objects errata cannot
// see.
type unread struct{ before, middle, after, generators, whole, fails, schema, adds bool }

// failing are the fields whose entries kustomize refuses the build on
// where errata cannot tell: a var whose objref names no object of it, a
// replacement whose source selects none, a patchesJson6902 patch that does
// not apply to its object, whose fields errata does not read, or holds no
// operation.
var failing = []string{"replacements", "vars", "patchesJson6902"}

// take is what errata does with a field of a kustomization file.
type take int

const (
	// modelled is a field errata reads and works out the effect of.
	modelled take = iota
	// inert is a field that changes no field errata reads.
	inert
	// before, middle, after and generators are a step errata does not
	// read, where kustomize runs it (unread).
	before
	middle
	after
	generators
	// whole is a field that may change any object of the whole build:
	// kustomize resolves vars over every object at the end, and merges
	// configurations and crds into the transformer configuration of every
	// file above.
	whole
)

// fields is what errata does with each field of kustomize api v0.21.3's
// types.Kustomization, by its key, which kustomizationKeys holds with its
// shape. The fields an inert
// entry names act on no field errata reads with kustomize's builtin
// configuration, and configurations, which could widen them, is whole:
// metadata and buildMetadata name the build or annotate its objects,
// openapi is the schema of the patches errata already does not read,
// commonLabels, commonAnnotations and generatorOptions set labels,
// annotations and a generated name's hash, replicas sets spec/replicas,
// sortOptions orders the output, helmGlobals says where charts are kept,
// and validators may not change an object. labels is middle only for an
// entry with fields of its own, which may name any path.
var fields = map[string]take{
	"apiVersion": inert, "kind": modelled, "metadata": inert, "openapi": inert,
	"namePrefix": modelled, "nameSuffix": modelled, "namespace": modelled,
	"commonLabels": inert, "labels": inert, "commonAnnotations": inert,
	"patchesStrategicMerge": before, "patchesJson6902": middle, "patches": before,
	"images": modelled, "imageTags": modelled, "replacements": after, "replicas": inert,
	"vars": whole, "sortOptions": inert,
	"resources": modelled, "components": modelled, "crds": whole, "bases": modelled,
	"configMapGenerator": modelled, "secretGenerator": modelled,
	"helmGlobals": inert, "helmCharts": modelled, "helmChartInflationGenerator": modelled,
	"generatorOptions": inert, "configurations": whole,
	"generators": generators, "transformers": after, "validators": inert, "buildMetadata": inert,
}

// keysOf are the keys fields gives t, sorted.
func keysOf(t take) []string {
	var out []string
	for key, v := range fields {
		if v == t {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// shape is the JSON shape of a field of one of kustomize api v0.21.3's
// structs, by its Go type. kustomize's Unmarshal turns the file into JSON
// and decodes it into types.Kustomization, which refuses the whole file on
// a value of another shape, at any depth.
type shape uint8

const (
	// aString, aBool and anInt are a string, a bool and an int64.
	aString shape = iota
	aBool
	anInt
	// strs is a list of strings.
	strs
	// strMap is a map of strings, such as a label's pairs.
	strMap
	// freeMap is a map whose values are free, such as a chart's
	// valuesInline.
	freeMap
	// aStruct is one struct, and structs a list of them.
	aStruct
	structs
)

// shapes are the node each shape takes, and its name for a message.
var shapes = [...]struct {
	node core.Shape
	name string
}{
	aString: {core.Scalar, "a string"}, aBool: {core.Scalar, "a boolean"}, anInt: {core.Scalar, "an integer"},
	strs: {core.Sequence, "a list"}, strMap: {core.Mapping, "a mapping"}, freeMap: {core.Mapping, "a mapping"},
	aStruct: {core.Mapping, "a mapping"}, structs: {core.Sequence, "a list"},
}

// field is the shape of a field, and for a struct or a list of them, the
// struct's keys.
type field struct {
	shape shape
	keys  object
}

// object is the JSON keys of one of kustomize api v0.21.3's structs, each
// with its field.
type object map[string]field

// The fields of the shapes that hold no struct.
var (
	fString    = field{shape: aString}
	fBool      = field{shape: aBool}
	fInt       = field{shape: anInt}
	fStrings   = field{shape: strs}
	fStringMap = field{shape: strMap}
	fFreeMap   = field{shape: freeMap}
)

// one is a field of the struct o, and many a list of them.
func one(o object) field  { return field{shape: aStruct, keys: o} }
func many(o object) field { return field{shape: structs, keys: o} }

// The structs a kustomization file holds, with the JSON keys and Go types
// kustomize api v0.21.3 gives them: types.Image, types.ConfigMapArgs and
// types.SecretArgs (GeneratorArgs and its inline KvPairSources),
// types.GeneratorOptions, types.HelmChart, types.Label and types.FieldSpec
// (with its inline resid.Gvk), which errata reads; and types.ObjectMeta,
// types.Replica, types.SortOptions with its LegacySortOptions,
// types.HelmGlobals, types.HelmChartArgs, types.Patch with its Selector
// (resid.ResId and its Gvk inline) and PatchArgs, types.Var with its
// Target and FieldSelector, and types.ReplacementField with its inline
// Replacement, SourceSelector, TargetSelector and FieldOptions, which
// errata does not read, but whose unknown keys and shapes kustomize
// refuses the file on all the same.
var (
	imageKeys  = object{"name": fString, "newName": fString, "tagSuffix": fString, "newTag": fString, "digest": fString}
	optionKeys = object{"labels": fStringMap, "annotations": fStringMap, "disableNameSuffixHash": fBool, "immutable": fBool}
	configKeys = object{
		"namespace": fString, "name": fString, "behavior": fString, "literals": fStrings, "files": fStrings, "envs": fStrings,
		"env": fString, "options": one(optionKeys),
	}
	secretKeys = with(configKeys, "type")
	chartKeys  = object{
		"name": fString, "version": fString, "repo": fString, "releaseName": fString, "namespace": fString,
		"additionalValuesFiles": fStrings, "valuesFile": fString, "valuesInline": fFreeMap, "valuesMerge": fString,
		"includeCRDs": fBool, "skipHooks": fBool, "apiVersions": fStrings, "kubeVersion": fString, "nameTemplate": fString,
		"skipTests": fBool, "debug": fBool, "devel": fBool,
	}
	fieldSpecKeys = object{"group": fString, "version": fString, "kind": fString, "path": fString, "create": fBool}
	labelKeys     = object{
		"pairs": fStringMap, "includeSelectors": fBool, "includeTemplates": fBool, "includeVolumeClaimTemplates": fBool,
		"fields": many(fieldSpecKeys),
	}
	metaKeys      = object{"name": fString, "namespace": fString, "labels": fStringMap, "annotations": fStringMap}
	replicaKeys   = object{"name": fString, "count": fInt}
	sortKeys      = object{"order": fString, "legacySortOptions": one(object{"orderFirst": fStrings, "orderLast": fStrings})}
	globalKeys    = object{"chartHome": fString, "configHome": fString}
	chartArgsKeys = with(object{"valuesLocal": fFreeMap, "extraArgs": fStrings}, "chartName", "chartVersion", "chartRepoUrl",
		"chartHome", "chartRepoName", "helmBin", "helmHome", "values", "valuesMerge", "releaseName", "releaseNamespace")
	selectorKeys = with(object{}, "group", "version", "kind", "name", "namespace", "annotationSelector", "labelSelector")
	gvkKeys      = with(object{}, "group", "version", "kind")
	varKeys      = object{
		"name": fString, "objref": one(with(gvkKeys, "apiVersion", "name", "namespace")),
		"fieldref": one(object{"fieldPath": fString}),
	}
	fieldOptionKeys = object{"delimiter": fString, "index": fInt, "encoding": fString, "create": fBool}
	replacementKeys = object{
		"path": fString, "sourceValue": fString,
		"source":  one(with(object{"options": one(fieldOptionKeys)}, "group", "version", "kind", "name", "namespace", "fieldPath")),
		"targets": many(object{"select": one(selectorKeys), "reject": many(selectorKeys), "fieldPaths": fStrings, "options": one(fieldOptionKeys)}),
	}
	patchKeys = object{
		"path": fString, "patch": fString, "target": one(selectorKeys),
		"options": one(object{"allowNameChange": fBool, "allowKindChange": fBool}),
	}
	// kustomizationKeys are the fields of types.Kustomization, with its
	// inline TypeMeta. A key not here is refused, as kustomize's Unmarshal
	// refuses an unknown field; fields says what errata does with each.
	kustomizationKeys = object{
		"apiVersion": fString, "kind": fString, "metadata": one(metaKeys), "openapi": fStringMap,
		"namePrefix": fString, "nameSuffix": fString, "namespace": fString,
		"commonLabels": fStringMap, "labels": many(labelKeys), "commonAnnotations": fStringMap,
		"patchesStrategicMerge": fStrings, "patchesJson6902": many(patchKeys), "patches": many(patchKeys),
		"images": many(imageKeys), "imageTags": many(imageKeys), "replacements": many(replacementKeys), "replicas": many(replicaKeys),
		"vars": many(varKeys), "sortOptions": one(sortKeys),
		"resources": fStrings, "components": fStrings, "crds": fStrings, "bases": fStrings,
		"configMapGenerator": many(configKeys), "secretGenerator": many(secretKeys),
		"helmGlobals": one(globalKeys), "helmCharts": many(chartKeys), "helmChartInflationGenerator": many(chartArgsKeys),
		"generatorOptions": one(optionKeys), "configurations": fStrings,
		"generators": fStrings, "transformers": fStrings, "validators": fStrings, "buildMetadata": fStrings,
	}
)

// with is o and the keys more, each a string.
func with(o object, more ...string) object {
	out := maps.Clone(o)
	for _, key := range more {
		out[key] = fString
	}
	return out
}

// known refuses top where kustomize's decoder refuses it: a key that is no
// field of the struct it is in, with DisallowUnknownFields, and a value
// whose shape is not its field's. It refuses a key that is a field only in
// another case too: Go's encoding/json, which kustomize decodes with,
// reads it as that field, and errata reads each field by its own key. It
// refuses a replicas entry that names nothing as well.
func (r *reading) known(top *core.Node) error {
	if err := r.knownIn(top, kustomizationKeys, kustomization); err != nil {
		return err
	}
	return replicasNamed(top.Field["replicas"])
}

// kustomization is what the top of the file is, for a message.
const kustomization = "Kustomization"

// knownIn refuses a key of the mapping n that o, the keys of what, does
// not hold, and a value whose shape is not its key's.
func (r *reading) knownIn(n *core.Node, o object, what string) error {
	for _, key := range slices.Sorted(maps.Keys(n.Field)) {
		v := n.Field[key]
		f, ok := o[key]
		if !ok {
			return unknown(int(v.KeyLine), key, o, what)
		}
		label := key
		if what != kustomization {
			label = key + " of " + what
		}
		if err := r.fits(v, f, label); err != nil {
			return err
		}
	}
	return nil
}

// fits refuses n, which label names for a message, where its shape is not
// f's, or what it holds does not fit. Null fits any shape: kustomize
// decodes it as the field left out.
func (r *reading) fits(n *core.Node, f field, label string) error {
	if null(n) {
		return nil
	}
	if want := shapes[f.shape]; n.Shape != want.node {
		return core.LineError(n.Line, "%s is %s, where kustomize reads %s", label, describe(n), want.name)
	}
	return r.inside(n, f, label)
}

// inside refuses what n, a node of f's shape, holds where it does not fit.
func (r *reading) inside(n *core.Node, f field, label string) error {
	switch f.shape {
	case aString, aBool, anInt:
		return r.scalarFits(n, f.shape, label)
	case strs:
		return r.itemsFit(n, label)
	case strMap:
		return r.valuesFit(n, label)
	case freeMap:
		return r.finite(n, label)
	case aStruct:
		return r.knownIn(n, f.keys, label)
	case structs:
		return r.structsFit(n, f.keys, label)
	}
	return nil
}

// itemsFit refuses an item of the list of strings n that is no string.
func (r *reading) itemsFit(n *core.Node, label string) error {
	for _, item := range n.Items {
		if err := r.fits(item, fString, "an item of "+label); err != nil {
			return err
		}
	}
	return nil
}

// valuesFit refuses a value of the map of strings n that is no string,
// and a key YAML 1.1 may type as no string: kustomize's label and
// annotation transformers write the key back without its quotes, read it
// again as a number or a boolean, and refuse the build, quoted or not.
func (r *reading) valuesFit(n *core.Node, label string) error {
	for _, key := range slices.Sorted(maps.Keys(n.Field)) {
		v := n.Field[key]
		if yaml11Typed(key) {
			return core.LineError(int(v.KeyLine), "the key %s in %s, quoted or not, is one kustomize writes back as no string and refuses", core.Quote(key), label)
		}
		if err := r.fits(v, fString, "the value of "+core.Quote(key)+" in "+label); err != nil {
			return err
		}
	}
	return nil
}

// structsFit refuses an item of the list n that is neither null nor a
// mapping, and checks each mapping against o.
func (r *reading) structsFit(n *core.Node, o object, label string) error {
	for _, item := range n.Items {
		if err := r.fits(item, one(o), "an item of "+label); err != nil {
			return err
		}
	}
	return nil
}

// scalarFits refuses the scalar n where kustomize's decoder may refuse it
// as no string, bool or int64 s. Where a bool or an int goes, it takes
// only a plain scalar or one of its tag (scalarTags) whose text YAML 1.1
// reads as one; 2.0 and 1e3, which kustomize builds as an int, are
// refused. Where a string goes, see stringFits.
func (r *reading) scalarFits(n *core.Node, s shape, label string) error {
	info := r.info[n]
	if s == aString {
		return stringFits(n, info, label)
	}
	want := scalarTags[s]
	switch {
	case !info.plain && (info.tag == "" || info.tag == "!!str"):
		return core.LineError(n.Line, "%s is the string %s, where kustomize reads %s", label, core.Quote(n.Text), shapes[s].name)
	case !info.plain && info.tag != want.tag:
		return core.LineError(n.Line, "%s is %s tagged %s, where kustomize reads %s", label, core.Quote(n.Text), core.Clip(info.tag), shapes[s].name)
	case !want.reads(n.Text):
		return core.LineError(n.Line, "%s is %s, which kustomize's YAML 1.1 loader does not read as %s", label, core.Quote(n.Text), shapes[s].name)
	}
	return nil
}

// scalarTags are, for a bool and an int, the tag that types a scalar so,
// and whether YAML 1.1's loader reads a text as one.
var scalarTags = map[shape]struct {
	tag   string
	reads func(string) bool
}{
	aBool: {"!!bool", func(text string) bool { return yaml11Bools[text] }},
	anInt: {"!!int", yaml11Int},
}

// stringFits refuses the scalar n, which the parse noted info of, where a
// string goes and kustomize's loader types it as none: a plain scalar YAML
// 1.1 types as a number or a boolean, and a tag that types it so. A
// timestamp, !!binary or a tag of the file's own builds, and the read
// takes it as not literal.
func stringFits(n *core.Node, info scalarInfo, label string) error {
	switch {
	case info.plain && yaml11Typed(n.Text) && !yaml11Time.MatchString(n.Text):
		return core.LineError(n.Line, "%s is %s, which kustomize's YAML 1.1 loader reads as a number or a boolean, where kustomize reads a string; write it in quotes", label, core.Quote(n.Text))
	case typing[info.tag]:
		return core.LineError(n.Line, "%s is %s tagged %s, which kustomize reads as no string, where it reads a string", label, core.Quote(n.Text), info.tag)
	}
	return nil
}

// nullKey refuses a key of the map n that YAML 1.1 reads as null, which
// sigs.k8s.io/yaml cannot turn into JSON, so kustomize refuses the file.
// errata keeps no key's quotes, so it refuses a quoted "~" too, which
// kustomize takes as a string.
func nullKey(n *core.Node, label string) error {
	for _, key := range n.Keys {
		if yaml11Nulls[key] {
			return core.LineError(int(n.Field[key].KeyLine), "%s holds the key %s, quoted or not, which unquoted is null, no key kustomize takes, and refuses", label, core.Quote(key))
		}
	}
	return nil
}

// typing are the tags that type a scalar as no string.
var typing = map[string]bool{"!!int": true, "!!float": true, "!!bool": true, "!!null": true}

// finite refuses a float of the free map n, at any depth, that is no JSON
// number: kustomize turns the file into JSON before it decodes it, which
// fails on an infinity or a NaN. It refuses a null key at any depth too
// (nullKey).
func (r *reading) finite(n *core.Node, label string) error {
	if n.Shape == core.Scalar {
		if info := r.info[n]; yaml11NonFinite[n.Text] && (info.plain || info.tag == "!!float") {
			return core.LineError(n.Line, "%s holds %s, a float kustomize cannot write as JSON, and refuses", label, core.Quote(n.Text))
		}
		return nil
	}
	if err := nullKey(n, label); err != nil {
		return err
	}
	for _, nodes := range [][]*core.Node{n.Items, n.Vals} {
		for _, v := range nodes {
			if err := r.finite(v, label); err != nil {
				return err
			}
		}
	}
	return nil
}

// replicasNamed refuses an entry of the replicas list n that names no
// object: kustomize's ReplicaCountTransformer refuses an entry that
// matches no object, and every object has a name.
func replicasNamed(n *core.Node) error {
	if n == nil {
		return nil
	}
	for _, item := range n.Items {
		if !stated(item.Field["name"]) {
			return core.LineError(item.Line, "an item of replicas names no object, which kustomize refuses as matching none")
		}
	}
	return nil
}

// null reports whether n is a null scalar.
func null(n *core.Node) bool {
	return n.Shape == core.Scalar && n.Type == core.TypeNull
}

// unknown is the refusal of key, at line, which o, the keys of what, does
// not hold: as the field it is in another case, or as no field.
func unknown(line int, key string, o object, what string) error {
	for _, name := range slices.Sorted(maps.Keys(o)) {
		if strings.EqualFold(name, key) {
			return core.LineError(line, "%s is kustomize's field %s of %s, which it reads in any case; errata reads it only as %s", core.Quote(key), name, what, name)
		}
	}
	return core.LineError(line, "kustomize knows no field %s of %s and refuses the file", core.Quote(key), what)
}

// The kinds a kustomization file may be, and the apiVersion each takes.
const (
	kindKustomization    = "Kustomization"
	kindComponent        = "Component"
	versionKustomization = "kustomize.config.k8s.io/v1beta1"
	versionComponent     = "kustomize.config.k8s.io/v1alpha1"
)

// loadable refuses top where kustomize's KustTarget.Load refuses it, and
// returns its kind, a Kustomization when it states none, as
// FixKustomization gives it. CheckEmpty refuses a file that states
// nothing but its apiVersion and kind, and EnforceFields a kind other than
// Kustomization or Component, in that case, and an apiVersion other than
// the one of its kind.
func loadable(top *core.Node) (string, error) {
	if empty(top) {
		return "", core.LineError(1, "the kustomization file states nothing but its apiVersion and kind, which kustomize refuses as empty")
	}
	kind := kindKustomization
	if n := top.Field["kind"]; stated(n) {
		kind = text(n)
	}
	want := versionKustomization
	switch kind {
	case kindKustomization:
	case kindComponent:
		want = versionComponent
	default:
		return "", core.LineError(top.Field["kind"].Line, "the kind is %s; kustomize reads only %s or %s", core.Quote(kind), kindKustomization, kindComponent)
	}
	if n := top.Field["apiVersion"]; stated(n) && text(n) != want {
		return "", core.LineError(n.Line, "the apiVersion is %s; kustomize reads a %s only as %s", core.Quote(text(n)), kind, want)
	}
	return kind, nil
}

// empty reports whether top is what kustomize's CheckEmpty takes as empty
// once FixKustomization has run: every field but apiVersion and kind left
// out, null or the empty string, or an empty list under a field
// FixKustomization appends to another and clears.
func empty(top *core.Node) bool {
	for key, n := range top.Field {
		switch {
		case key == "apiVersion" || key == "kind" || !stated(n):
		case n.Shape == core.Sequence && len(n.Items) == 0 && slices.Contains(folded, key):
		default:
			return false
		}
	}
	return true
}

// folded are the fields FixKustomization appends to another and clears:
// an empty list under one leaves the other nil.
var folded = []string{"bases", "imageTags", "helmChartInflationGenerator"}

// labelFields reports whether a labels entry of top names fields of its
// own, which may be any path of an object.
func labelFields(top *core.Node) bool {
	n := top.Field["labels"]
	if !stated(n) {
		return false
	}
	return slices.ContainsFunc(n.Items, func(item *core.Node) bool { return holdsAny(item, []string{"fields"}) })
}

// mayFail reports whether top states an entry kustomize may refuse the
// build on where errata cannot tell (unread.fails): one of failing, a
// labels entry with fields of its own, or one that states
// includeVolumeClaimTemplates.
func mayFail(top *core.Node) bool {
	return holdsAny(top, failing) || labelFields(top) || claimTemplatesFlag(top)
}

// claimTemplatesFlag reports whether a labels entry of top states
// includeVolumeClaimTemplates, at any value, null too: kustomize v5.8.1
// (api v0.21.1) refuses the key as a field it does not know, where v5.8.3
// (api v0.21.3) takes it.
func claimTemplatesFlag(top *core.Node) bool {
	return slices.ContainsFunc(list(top.Field["labels"]), func(item *core.Node) bool { return item.Field["includeVolumeClaimTemplates"] != nil })
}

// image is one images entry: the name kustomize matches as a regular
// expression, whether errata can tell the name (no template computes it
// and YAML does not retype it), and the fields it sets, nil for one it
// leaves out.
type image struct {
	name                               string
	pattern                            *regexp.Regexp
	nameKnown                          bool
	newName, newTag, digest, tagSuffix *check.Value
}

// ref is a path a kustomization file names, as written, with its line,
// and whether a template computes it.
type ref struct {
	text       string
	line       int
	notLiteral bool
}

// generator is one configMapGenerator entry: the ConfigMap it makes or
// changes, by name and namespace, its behavior, the values its literals
// give the spec's key, the files whose text the key takes, and its env
// files.
type generator struct {
	name, namespace, behavior string
	line                      int
	literals                  []check.Value
	files                     []ref
	envs                      []ref
}

// scalarInfo is what the parse noted of a scalar: the tag written on it,
// and whether it is plain.
type scalarInfo struct {
	tag   string
	plain bool
}

// reading is one kustomization file being read: its name, the spec, what
// the parse noted, and its template's test and blocks.
type reading struct {
	file   string
	spec   Spec
	info   map[*core.Node]scalarInfo
	test   func(*core.Entry) bool
	blocks *core.Blocks
}

// parseFile reads data, the bytes of the kustomization file file, into
// what it states of the spec's field, starting the count of the nodes
// aliases add at what the files before spent. A file that does not parse,
// holds more than one document, or is no mapping, is refused, and so is a
// key kustomize's decoder does not know, a list, a mapping or a scalar
// where it reads another, and a scalar whose type surely is not the one
// it reads (known).
func (x extractor) parseFile(file string, data []byte, spent *core.Spent) (*kfile, error) {
	src := core.Source{File: file, Limit: x.Limit}
	if err := src.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, err
	}
	r := &reading{file: file, spec: x.spec, info: map[*core.Node]scalarInfo{}, test: core.TemplateNotLiteral(file, nil)}
	docs, expanded, err := x.parse(data, spent.Expanded, func(n *core.Node, tag string, plain bool) {
		if n.Shape == core.Scalar {
			r.info[n] = scalarInfo{tag, plain}
		}
	})
	spent.Expanded = expanded
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if r.blocks, err = core.TemplateBlocks(file, data, core.NewMeter(len(data))); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	top, err := topOf(docs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	k, err := r.state(top)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return k, nil
}

// topOf is the mapping a kustomization file holds: an empty one for a file
// with no document or a null one, which kustomize reads as an empty
// kustomization.
func topOf(docs []*core.Node) (*core.Node, error) {
	switch {
	case len(docs) > 1:
		return nil, core.LineError(docs[1].Line, "a kustomization file holds one document, and this one holds more")
	case len(docs) == 0 || docs[0].Shape == core.Scalar && docs[0].Type == core.TypeNull:
		return core.NewMapping(1), nil
	case docs[0].Shape != core.Mapping:
		return nil, core.LineError(docs[0].Line, "a kustomization file is a mapping of keys, and this one is not")
	}
	return docs[0], nil
}

// state is what top, the file's mapping, states: its kind, its resources
// and components, which steps it holds that errata does not read, and the
// statements the spec's read needs.
func (r *reading) state(top *core.Node) (*kfile, error) {
	if err := r.known(top); err != nil {
		return nil, err
	}
	kind, err := loadable(top)
	if err != nil {
		return nil, err
	}
	k := &kfile{kind: kind}
	for _, key := range []string{"resources", "bases"} {
		if k.resources, err = r.refs(k.resources, top.Field[key], key); err != nil {
			return nil, err
		}
	}
	if k.components, err = r.refs(nil, top.Field["components"], "components"); err != nil {
		return nil, err
	}
	k.unread = unread{
		before:     holdsAny(top, keysOf(before)),
		middle:     holdsAny(top, keysOf(middle)) || labelFields(top),
		after:      holdsAny(top, keysOf(after)),
		generators: holdsAny(top, keysOf(generators)),
		whole:      holdsAny(top, keysOf(whole)),
		fails:      mayFail(top),
		schema:     holdsAny(top, []string{"openapi"}),
		adds:       holdsAny(top, []string{"transformers"}),
	}
	k.walks = walked(top)
	k.helm = holdsAny(top, []string{readCharts, "helmChartInflationGenerator"})
	k.configMaps = holdsAny(top, []string{readConfigMap, "secretGenerator"})
	if err := r.matched(k, top); err != nil {
		return nil, err
	}
	return k, r.statements(k, top)
}

// refs is out with the paths of the list n, the value of key, after it:
// none for a list left out or null.
func (r *reading) refs(out []ref, n *core.Node, key string) ([]ref, error) {
	for _, item := range list(n) {
		s := item.Text
		if s == "" {
			return nil, core.LineError(item.Line, "an item of %s names no path, which kustomize refuses", key)
		}
		nl, err := r.computed(item)
		if err != nil {
			return nil, err
		}
		out = append(out, ref{text: s, line: item.Line, notLiteral: nl})
	}
	return out, nil
}

// holdsAny reports whether top holds any of keys with something in it: a
// key left out, null, or an empty list or mapping, kustomize reads as
// nothing.
func holdsAny(top *core.Node, keys []string) bool {
	return slices.ContainsFunc(keys, func(key string) bool {
		n := top.Field[key]
		return stated(n) && (n.Shape == core.Scalar || len(n.Items) > 0 || len(n.Field) > 0)
	})
}

// statements notes in k what top states that the spec's read needs: the
// namespace, name prefix and suffix, which the read may be and which name
// the objects, so tell when two of them clash, and the field itself.
func (r *reading) statements(k *kfile, top *core.Node) error {
	if err := r.names(k, top); err != nil {
		return err
	}
	switch r.spec.Read {
	case readImages:
		for _, key := range []string{readImages, "imageTags"} {
			if err := r.images(k, top.Field[key]); err != nil {
				return err
			}
		}
	case readCharts:
		if n := top.Field["helmChartInflationGenerator"]; holdsAny(top, []string{"helmChartInflationGenerator"}) {
			return core.LineError(int(n.KeyLine), "errata does not read the older helmChartInflationGenerator, which kustomize reads as helmCharts; write its charts under helmCharts")
		}
		return r.charts(k, top.Field[readCharts])
	case readConfigMap:
		return r.configMaps(k, top.Field[readConfigMap])
	}
	return nil
}

// names notes in k its namespace, name prefix and suffix.
func (r *reading) names(k *kfile, top *core.Node) error {
	var err error
	if k.namespace, err = r.top(top, readNamespace); err != nil {
		return err
	}
	if k.prefix, err = r.top(top, readPrefix); err != nil {
		return err
	}
	k.suffix, err = r.top(top, "nameSuffix")
	return err
}

// top is the value of key at the top of the file, nil when it states none.
func (r *reading) top(top *core.Node, key string) (*check.Value, error) {
	return r.value(top.Field[key])
}

// value is the value of n, or nil when n states none.
func (r *reading) value(n *core.Node) (*check.Value, error) {
	if !stated(n) {
		return nil, nil
	}
	v, err := r.add(n)
	return &v, err
}

// images notes each entry of the list n that names an image: kustomize
// compiles the name into a regular expression, which matches nothing when
// it does not compile.
func (r *reading) images(k *kfile, n *core.Node) error {
	return r.entries(n, func(item *core.Node) error {
		name, err := r.value(item.Field["name"])
		if err != nil || name == nil {
			return err
		}
		e := image{name: name.Text, nameKnown: !name.NotLiteral}
		e.pattern, _ = regexp.Compile("^" + name.Text + imageTail)
		for _, f := range []struct {
			key string
			to  **check.Value
		}{{"newName", &e.newName}, {"newTag", &e.newTag}, {"digest", &e.digest}, {"tagSuffix", &e.tagSuffix}} {
			if *f.to, err = r.value(item.Field[f.key]); err != nil {
				return err
			}
		}
		k.images = append(k.images, e)
		return nil
	})
}

// charts adds the version of each helmCharts entry of the spec's name. An
// entry with a repo and no version is refused: helm pulls the chart's
// latest release, which errata cannot know. One with no repo renders the
// chart directory the repository holds and never reads its version, so a
// version there is not literal, and an entry with neither states nothing.
// A version other than one release is a range helm resolves, and not
// literal, and so is the version of an entry whose name the file only
// computes.
func (r *reading) charts(k *kfile, n *core.Node) error {
	return r.each(n, func(item *core.Node, computed bool) error {
		v, repo := item.Field["version"], stated(item.Field["repo"])
		switch {
		case !stated(v) && repo:
			return core.LineError(item.Line, "the chart %s states no version, so helm pulls its latest release, which errata cannot know", core.Quote(r.spec.Name))
		case !stated(v):
			return nil
		}
		got, err := r.add(v)
		if err != nil {
			return err
		}
		got.NotLiteral = got.NotLiteral || computed || !repo || !core.ChartRelease(got.Text)
		k.charts = append(k.charts, got)
		return nil
	})
}

// configMaps notes each configMapGenerator entry: the ConfigMap it makes,
// its behavior, the values its literals give the spec's key, the files
// that set it, and its env files, which the walk reads when the entry
// bears on the read. An entry whose name, namespace or behavior errata
// cannot tell is refused, since errata then cannot tell which ConfigMap
// it changes.
func (r *reading) configMaps(k *kfile, n *core.Node) error {
	return r.entries(n, func(item *core.Node) error {
		g := generator{line: item.Line}
		for _, f := range []struct {
			key string
			to  *string
		}{{"name", &g.name}, {"namespace", &g.namespace}, {"behavior", &g.behavior}} {
			v, err := r.value(item.Field[f.key])
			switch {
			case err != nil:
				return err
			case v != nil && v.NotLiteral:
				return core.LineError(v.At.Line, "the %s of a ConfigMap generator is %s, which errata cannot read as the text kustomize reads, so it cannot tell which ConfigMap the generator changes", f.key, core.Quote(v.Text))
			case v != nil:
				*f.to = v.Text
			}
		}
		return r.generator(k, item, g)
	})
}

// generator notes g, the entry item, with its literals, files and env
// files.
func (r *reading) generator(k *kfile, item *core.Node, g generator) error {
	var err error
	if g.literals, err = r.literals(item.Field["literals"]); err != nil {
		return err
	}
	g.files = r.fileKeys(item.Field["files"])
	if g.envs, err = r.refs(nil, item.Field["envs"], "envs"); err != nil {
		return err
	}
	if env := item.Field["env"]; stated(env) {
		nl, err := r.computed(env)
		if err != nil {
			return err
		}
		g.envs = append(g.envs, ref{text: env.Text, line: env.Line, notLiteral: nl})
	}
	k.generators = append(k.generators, g)
	return nil
}

// literals are the values the literals list n gives the spec's key: the
// text after the first = of each KEY=VALUE item of the key, with one pair
// of quotes around it taken off, as kustomize's parseLiteralSource does.
// An item with no = before its value is refused, as kustomize refuses it.
func (r *reading) literals(n *core.Node) ([]check.Value, error) {
	var out []check.Value
	for _, item := range list(n) {
		s := item.Text
		key, value, ok := strings.Cut(s, "=")
		if !ok || key == "" {
			return nil, core.LineError(item.Line, "the literal %s is not KEY=VALUE, which kustomize refuses", core.Quote(s))
		}
		if key != r.spec.Key {
			continue
		}
		nl, err := r.notLiteral(item)
		if err != nil {
			return nil, err
		}
		out = append(out, check.Value{Text: unquote(value), At: check.Location{File: r.file, Line: item.Line}, NotLiteral: nl, Key: key, HasKey: true})
	}
	return out, nil
}

// unquote is v with the quotes around it taken off when it starts and ends
// with one kind of quote, as kustomize's removeQuotes does.
func unquote(v string) string {
	if len(v) >= 2 && v[0] == v[len(v)-1] && (v[0] == '"' || v[0] == '\'') {
		return v[1 : len(v)-1]
	}
	return v
}

// fileKeys are the items of the files list n that set the spec's key: an
// item KEY=PATH of the key, or a PATH whose base name is the key.
func (r *reading) fileKeys(n *core.Node) []ref {
	var out []ref
	for _, item := range list(n) {
		s := item.Text
		key, _, ok := strings.Cut(s, "=")
		if !ok {
			key = path.Base(s)
		}
		if key == r.spec.Key {
			out = append(out, ref{text: s, line: item.Line})
		}
	}
	return out
}

// each calls f with each entry of the list n whose name is the spec's, or
// one the file only computes, as under a tag errata does not know, which
// f is told so that it reads the entry not literal.
func (r *reading) each(n *core.Node, f func(item *core.Node, computed bool) error) error {
	return r.entries(n, func(item *core.Node) error {
		if name := item.Field["name"]; name != nil && name.Shape == core.Scalar && (name.NotLiteral || name.Text == r.spec.Name) {
			return f(item, name.NotLiteral)
		}
		return nil
	})
}

// entries calls f with each entry of the list n that is no null, each a
// mapping, as known has checked.
func (r *reading) entries(n *core.Node, f func(*core.Node) error) error {
	for _, item := range list(n) {
		if null(item) {
			continue
		}
		if err := f(item); err != nil {
			return err
		}
	}
	return nil
}

// add is the value of the scalar n.
func (r *reading) add(n *core.Node) (check.Value, error) {
	nl, err := r.notLiteral(n)
	if err != nil {
		return check.Value{}, err
	}
	return check.Value{Text: n.Text, At: check.Location{File: r.file, Line: n.Line}, NotLiteral: nl}, nil
}

// notLiteral reports whether n is not the text kustomize reads: a scalar
// a template computes, one with a tag other than !!str or below a
// collection with one (the parse marks it), or a plain one that YAML 1.1,
// which kustomize's loader reads, types as no string.
func (r *reading) notLiteral(n *core.Node) (bool, error) {
	if n.NotLiteral {
		return true, nil
	}
	if c, err := r.computed(n); c || err != nil {
		return c, err
	}
	info := r.info[n]
	switch info.tag {
	case "":
		return info.plain && yaml11Typed(n.Text), nil
	case "!!str":
		return false, nil
	}
	return true, nil
}

// computed reports whether n is a scalar a template computes: one that
// holds its engine's tags, or is inside one of its blocks.
func (r *reading) computed(n *core.Node) (bool, error) {
	if r.test == nil {
		return false, nil
	}
	in, err := r.blocks.Holds(n.Line)
	if err != nil {
		return false, err
	}
	return r.test(&core.Entry{Value: []byte(n.Text), InBlock: in}), nil
}

// list is the items of the list n: none for n left out or null, which
// known has let through as the only nodes other than a list.
func list(n *core.Node) []*core.Node {
	if n == nil {
		return nil
	}
	return n.Items
}

// describe names what n is, for a message.
func describe(n *core.Node) string {
	if n.Shape == core.Scalar {
		return "a scalar"
	}
	return n.Shape.String()
}

// stated reports whether n states a value: it is there, not null and not
// empty, which kustomize reads as the field left out.
func stated(n *core.Node) bool {
	return n != nil && (n.Shape != core.Scalar || n.Type != core.TypeNull && n.Text != "")
}

// text is the text of the scalar n, or "".
func text(n *core.Node) string {
	if n == nil || n.Shape != core.Scalar {
		return ""
	}
	return n.Text
}

// kustomize reads a kustomization file with sigs.k8s.io/yaml, whose YAML
// 1.1 loader types a plain scalar by its text before it becomes JSON: yes
// and off are booleans, 010 and 1_000 numbers, and 2024-01-02 a time,
// which a string field then refuses or holds as other text. The words and
// patterns are that loader's (goyaml.v2's resolve).
var (
	yaml11Nulls = map[string]bool{"~": true, "null": true, "Null": true, "NULL": true}
	yaml11Bools = map[string]bool{
		"y": true, "Y": true, "yes": true, "Yes": true, "YES": true, "n": true, "N": true, "no": true, "No": true, "NO": true,
		"true": true, "True": true, "TRUE": true, "false": true, "False": true, "FALSE": true,
		"on": true, "On": true, "ON": true, "off": true, "Off": true, "OFF": true,
	}
	yaml11NonFinite = map[string]bool{
		".inf": true, ".Inf": true, ".INF": true, "+.inf": true, "+.Inf": true, "+.INF": true,
		"-.inf": true, "-.Inf": true, "-.INF": true, ".nan": true, ".NaN": true, ".NAN": true,
	}
	yaml11Float = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$`)
	yaml11Time  = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}`)
)

// yaml11Typed reports whether YAML 1.1's loader types the plain scalar
// text as something other than a string.
func yaml11Typed(text string) bool {
	if yaml11Nulls[text] || yaml11Bools[text] || yaml11NonFinite[text] || yaml11Time.MatchString(text) || yaml11Int(text) {
		return true
	}
	plain := strings.ReplaceAll(text, "_", "")
	if _, err := strconv.ParseUint(plain, 0, 64); err == nil {
		return true
	}
	return yaml11Float.MatchString(plain)
}

// yaml11Int reports whether YAML 1.1's loader reads text as an integer
// that an int64 holds. YAML 1.1 drops every underscore, and ParseInt
// refuses a doubled one: without the strip, -0x1__0 reads as text where
// kustomize reads an integer.
func yaml11Int(text string) bool {
	_, err := strconv.ParseInt(strings.ReplaceAll(text, "_", ""), 0, 64)
	return err == nil
}
