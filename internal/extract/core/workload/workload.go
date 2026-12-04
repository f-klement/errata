// Package workload is the walk from a Kubernetes object, as core's tree
// holds it, to the containers of its pod spec: the pod spec of a Pod, of a
// CronJob's job template, of a PodTemplate, and of every other kind under
// spec.template, the workload kinds (Deployment, StatefulSet, DaemonSet,
// ReplicaSet, Job, ReplicationController) and any custom resource built the
// same way. It also holds what a manifest file is made of: which name
// parses as JSON, and the objects of its documents and of the Lists among
// them, how its bytes parse (Parse), and which of the values read from a
// template file the template computes (MarkTemplated). Readers of
// Kubernetes manifests share it, since no reader imports another. It reads
// the bytes or the tree a reader hands it and opens no file.
package workload

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Group is a list of a pod spec's containers, by the key it is written
// under.
type Group uint8

// The groups of a pod spec, in the order Of walks them.
const (
	Regular   Group = iota // containers
	Init                   // initContainers
	Ephemeral              // ephemeralContainers
)

// groups are the keys of the groups, by Group.
var groups = [...]string{Regular: "containers", Init: "initContainers", Ephemeral: "ephemeralContainers"}

// Key is the key g is written under in a pod spec, such as initContainers.
func (g Group) Key() string { return groups[g] }

// groupNames are how an origin names a container of each group.
var groupNames = [...]string{Regular: "container", Init: "init container", Ephemeral: "ephemeral container"}

// identifier is a kind an origin writes bare: letters and digits, a
// letter first, and 63 bytes at most, the longest kind a CustomResource
// Definition takes. Every kind Kubernetes defines is one.
var identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,62}$`)

// Origin names the object obj and its container c, as a value that holds
// for the container names them: Deployment "prod/api" container "web". A
// kind that is no identifier is quoted and clipped, as the name is, since
// an origin is written as it is and the file's text could otherwise put a
// line break or an escape sequence into the report.
func Origin(obj *core.Node, c Container) string {
	kind := text(obj, "kind")
	switch {
	case kind == "":
		kind = "object"
	case !identifier.MatchString(kind):
		kind = core.Quote(kind)
	}
	meta := mapping(obj, "metadata")
	name := text(meta, "name")
	if ns := text(meta, "namespace"); ns != "" && name != "" {
		name = ns + "/" + name
	}
	if name != "" {
		kind += " " + core.Quote(name)
	}
	return kind + " " + groupNames[c.Group] + " " + core.Quote(c.Name)
}

// Container is one container of a pod spec.
type Container struct {
	Group Group
	// Name is the text of the container's name, "" when it has none or
	// its name is not a scalar. Kubernetes holds a name unique across
	// the three groups of a pod, but the walk does not: two containers of
	// one name are both returned.
	Name string
	// Line is where the container's item starts, counted from 1.
	Line int
	// Node is the container's mapping, whose keys, such as image, env or
	// ports, a reader selects from.
	Node *core.Node
}

// PodSpec is the pod spec of obj, or nil when obj has none: the mapping at
// spec of a Pod, at template.spec of a PodTemplate, at
// spec.jobTemplate.spec.template.spec of a CronJob, and at
// spec.template.spec of any other kind. A Pod and a PodTemplate are of the
// core group, whose apiVersion has no group before a slash, and a CronJob
// of the batch group; a kind of that name in another group, a custom
// resource, is read as any other kind is. A List has none: kubectl applies
// its items and nothing else of it, so a pod spec it writes beside them is
// no pod's.
func PodSpec(obj *core.Node) *core.Node {
	if isList(obj) {
		return nil
	}
	return mapping(obj, specPath(obj)...)
}

// PodSpecs is every mapping of obj that may be its pod spec: PodSpec's, or,
// when the file only computes obj's kind or apiVersion (computed), the
// mapping at the place of each kind's pod spec, since the program that
// loads the file may make obj any of those kinds. A reader that marks what
// the kubelet changes in a pod spec marks each, so a path read through obj
// finds no such value literal at whichever place the kind turns out to put
// it.
func PodSpecs(obj *core.Node) []*core.Node {
	if !computed(obj) {
		if spec := PodSpec(obj); spec != nil {
			return []*core.Node{spec}
		}
		return nil
	}
	var out []*core.Node
	for _, p := range specPaths {
		if m := mapping(obj, p...); m != nil {
			out = append(out, m)
		}
	}
	return out
}

// specPaths are the keys from an object to its pod spec, by its kind: a
// Pod's, a PodTemplate's, a CronJob's, and any other kind's.
var specPaths = [...][]string{
	{"spec"},
	{"template", "spec"},
	{"spec", "jobTemplate", "spec", "template", "spec"},
	{"spec", "template", "spec"},
}

// specPath is the keys from obj to its pod spec, by its kind and group.
func specPath(obj *core.Node) []string {
	kind, group := text(obj, "kind"), apiGroup(text(obj, "apiVersion"))
	switch {
	case kind == "Pod" && group == "":
		return specPaths[0]
	case kind == "PodTemplate" && group == "":
		return specPaths[1]
	case kind == "CronJob" && group == "batch":
		return specPaths[2]
	}
	return specPaths[3]
}

// computed reports whether the file only computes the kind or the
// apiVersion of obj, which choose where its pod spec is: either is under a
// tag errata does not know, or obj is, which may write either. The text
// such a field holds is the tag's, not the kind the program that loads the
// file writes there.
func computed(obj *core.Node) bool {
	return kindComputed(obj) || notLiteral(obj.Member("apiVersion"))
}

// kindComputed reports whether the file only computes obj's kind.
func kindComputed(obj *core.Node) bool {
	return obj.NotLiteral || notLiteral(obj.Member("kind"))
}

// notLiteral reports whether n is a node the file only computes.
func notLiteral(n *core.Node) bool { return n != nil && n.NotLiteral }

// Uncertain is a refusal of obj when the file only computes its kind or
// apiVersion (computed) and a place of some kind's pod spec in it holds a
// list of containers or of volumes: errata cannot tell which of them, if
// any, is its pod's, so reading by the tag's text could pass over the
// containers or volumes the object has, or read another kind's. nil for any
// other obj.
func Uncertain(obj *core.Node) error {
	if !computed(obj) {
		return nil
	}
	p := guessed(obj)
	if p == nil {
		return nil
	}
	return fmt.Errorf("the object at line %d holds containers or volumes at %s, but the file only computes its kind or apiVersion, which choose where Kubernetes reads a pod spec; errata cannot tell whether they are its pod's, so it refuses", obj.Line, strings.Join(p, "."))
}

// podKeys are the keys of a pod spec whose lists a reader selects from:
// each group of containers, and the volumes.
var podKeys = slices.Concat(groups[:], []string{"volumes"})

// guessed is the first path of specPaths at which obj holds a mapping with
// a list of containers of some group or of volumes, or nil for none.
func guessed(obj *core.Node) []string {
	for _, p := range specPaths {
		if m := mapping(obj, p...); m != nil && slices.ContainsFunc(podKeys, func(k string) bool { return m.Field[k] != nil }) {
			return p
		}
	}
	return nil
}

// apiGroup is the group of an apiVersion, the part before its slash: ""
// for the core group's v1, and "apps" for apps/v1.
func apiGroup(apiVersion string) string {
	group, _, _ := strings.Cut(apiVersion, "/")
	if group == apiVersion {
		return ""
	}
	return group
}

// Of is every container of obj's pod spec, in the order of Group and, in
// each group, of the file: an item that is not a mapping is passed over.
// An object with no pod spec has none.
func Of(obj *core.Node) []Container {
	spec := PodSpec(obj)
	if spec == nil {
		return nil
	}
	var out []Container
	for g := range groups {
		list := spec.Field[groups[g]]
		if list == nil || list.Shape != core.Sequence {
			continue
		}
		for _, item := range list.Items {
			if item.Shape == core.Mapping {
				out = append(out, Container{Group: Group(g), Name: text(item, "name"), Line: item.Line, Node: item})
			}
		}
	}
	return out
}

// mapping is the mapping at keys from n, or nil when a step is missing or
// not a mapping.
func mapping(n *core.Node, keys ...string) *core.Node {
	for _, k := range keys {
		if n == nil || n.Shape != core.Mapping {
			return nil
		}
		n = n.Field[k]
	}
	if n == nil || n.Shape != core.Mapping {
		return nil
	}
	return n
}

// text is the text of the scalar under key in the mapping n, or "". A
// null is "", as the k8s kind's scalar reads it and the API server reads a
// field left out, so an origin names no "null/" namespace.
func text(n *core.Node, key string) string {
	if n == nil || n.Shape != core.Mapping {
		return ""
	}
	v := n.Field[key]
	if v == nil || v.Shape != core.Scalar || v.Type == core.TypeNull {
		return ""
	}
	return v.Text
}

// JSON reports whether a manifest file named file parses as JSON: its
// name ends in .json once a template suffix comes off (core.Untemplated).
// So deploy.json and deploy.json.j2, which the engine renders to
// deploy.json, read as JSON, and any other name reads as YAML: .yaml,
// .yml, a .yaml.tmpl, and also .JSON and .json5, whose case and extension
// kubectl's own list of manifest extensions (.json, .yaml, .yml) does not
// hold. A reader that parses a JSON name with YAML refuses what only JSON
// writes, such as the escape \/.
func JSON(file string) bool {
	return path.Ext(core.Untemplated(file)) == ".json"
}

// Parse is the documents of data, the bytes of the manifest src reads,
// with parsers, the ones the facade hands the reader: the one a JSON file
// (JSON) holds, or every document of any other file, parsed as YAML,
// starting the count of the nodes aliases add at what the files of a set
// read before it spent. A file that does not parse is an error, so its
// rule is unknown.
func Parse(src core.Source, parsers core.Parsers, data []byte, spent *core.Spent) ([]*core.Node, error) {
	if JSON(src.File) {
		if err := src.CheckNodes(data, core.JSONFormat); err != nil {
			return nil, err
		}
		doc, err := parsers.JSON(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src.File, err)
		}
		return []*core.Node{doc}, nil
	}
	if err := src.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, err
	}
	docs, expanded, err := parsers.YAML(data, spent.Expanded)
	spent.Expanded = expanded
	if err != nil {
		return nil, spent.SharedAliases(fmt.Errorf("%s: %w", src.File, err))
	}
	return docs, nil
}

// MarkTemplated marks not literal each of vs, read from file, whose bytes
// are data, that a template file computes: one holding its engine's tags,
// or inside one of its blocks, such as {% if %}, which the rendered file
// may not hold. Any other file's values are vs.
func MarkTemplated(file string, data []byte, vs []check.Value) ([]check.Value, error) {
	test := core.TemplateNotLiteral(file, nil)
	if test == nil {
		return vs, nil
	}
	blocks, err := core.TemplateBlocks(file, data, core.NewMeter(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for i, v := range vs {
		in, err := blocks.Holds(v.At.Line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		vs[i].NotLiteral = v.NotLiteral || in || test(&core.Entry{Value: []byte(v.Text)})
	}
	return vs, nil
}

// Objects is every object of docs, the documents a reader parsed from one
// manifest, in the file's order: each document that is a mapping, and after
// a List the items it holds, each read as an object in turn, so a List
// inside a List is walked too. A List is what kubectl reads as one: an
// object whose kind ends in List, such as v1 List or DeploymentList, and
// whose items are a sequence. The List itself is an object of the result,
// and an item that is not a mapping is passed over. The walk ends, since
// a parsed tree holds no cycle: the yaml reader refuses an alias inside
// its own anchor.
func Objects(docs []*core.Node) []*core.Node {
	return objects(docs, nil)
}

// objects appends to out every mapping of nodes and, after each List, its
// items in turn.
func objects(nodes []*core.Node, out []*core.Node) []*core.Node {
	for _, n := range nodes {
		if n.Shape != core.Mapping {
			continue
		}
		out = append(out, n)
		if isList(n) {
			out = objects(n.Field["items"].Items, out)
		}
	}
	return out
}

// Hidden is a refusal of docs, the documents a reader parsed from one
// manifest, when one of them, a List's items or one of its items is a node
// the file only computes that is no object errata can read: under a tag
// errata does not know and no mapping, such as --- !Include pods.yaml, or a
// List's tagged items that are no sequence or hold no item. The program
// that loads the file may make an object of it, so passing over it would
// leave out values errata cannot vouch for; nil when docs hold none. A
// tagged mapping is an object a reader reads, its fields marked.
//
// It refuses too an object that holds items and whose kind the file only
// computes, such as kind: !Ref K: the program may make it a List, whose
// items are objects, or another kind, whose items are no object, and errata
// cannot tell which.
func Hidden(docs []*core.Node) error {
	if i := slices.IndexFunc(docs, opaque); i >= 0 {
		return computedNode(docs[i])
	}
	for _, obj := range Objects(docs) {
		if err := hiddenIn(obj); err != nil {
			return err
		}
	}
	return nil
}

// hiddenIn is Hidden's refusal of obj, an object of the file: one that
// holds items under a kind the file only computes, or a List's items or
// item that hiddenItem names; nil when obj is neither.
func hiddenIn(obj *core.Node) error {
	if obj.Field["items"] != nil && kindComputed(obj) {
		return fmt.Errorf("the object at line %d holds items, but the file only computes its kind, so the program that loads the file may read it as a List whose items are objects; errata cannot tell, so it refuses", obj.Line)
	}
	if n := hiddenItem(obj); n != nil {
		return computedNode(n)
	}
	return nil
}

// computedNode is Hidden's refusal of n, a node the file only computes that
// is no object errata can read.
func computedNode(n *core.Node) error {
	what := "the value " + core.Quote(n.Text)
	if n.Shape != core.Scalar {
		what = n.Shape.String()
	}
	return fmt.Errorf("%s at line %d is a node the file only computes, which the program that loads the file may read as an object; errata cannot tell, so it refuses rather than leave it out", what, n.Line)
}

// hiddenItem is the items of obj, an object whose kind ends in List, when
// the file only computes them and they are no sequence or hold no item, or
// else the first of them that is opaque; nil for any other obj.
func hiddenItem(obj *core.Node) *core.Node {
	items := obj.Field["items"]
	if items == nil || !strings.HasSuffix(text(obj, "kind"), "List") {
		return nil
	}
	if items.NotLiteral && (items.Shape != core.Sequence || len(items.Items) == 0) {
		return items
	}
	if i := slices.IndexFunc(items.Items, opaque); i >= 0 {
		return items.Items[i]
	}
	return nil
}

// opaque reports whether n is a node the file only computes that is no
// mapping, so no object errata can read.
func opaque(n *core.Node) bool { return n.NotLiteral && n.Shape != core.Mapping }

// isList reports whether n is a List as kubectl reads one: a mapping whose
// kind ends in List and whose items are a sequence.
func isList(n *core.Node) bool {
	if !strings.HasSuffix(text(n, "kind"), "List") {
		return false
	}
	items := n.Field["items"]
	return items != nil && items.Shape == core.Sequence
}

// Expands reports whether the kubelet may change text when it expands the
// variable references of a container's command, args, env value or volume
// mount's subPathExpr: text holds $$, which it reads as one $, or a
// $(NAME) with a name in it, a reference it replaces with the variable's
// value when the container defines it. A value that holds either is not the text the container
// sees, so a reader marks it not literal. A $( with no ) after it, a $()
// with no name, and a $ before any other character, stay as written.
func Expands(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '$' {
			continue
		}
		switch text[i+1] {
		case '$':
			return true
		case '(':
			if strings.IndexByte(text[i+2:], ')') > 0 {
				return true
			}
		}
	}
	return false
}
