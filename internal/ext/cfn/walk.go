package cfn

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// shortTags are the short forms of CloudFormation's intrinsic functions,
// each with the long form's key. A scalar or a list under any other tag
// that is not one of YAML's own is a value errata does not know, and not
// literal (owner, 2026-11-28).
var shortTags = map[string]string{
	"!Ref": "Ref", "!Condition": "Condition",
	"!Base64": "Fn::Base64", "!Cidr": "Fn::Cidr", "!FindInMap": "Fn::FindInMap", "!GetAtt": "Fn::GetAtt",
	"!GetAZs": "Fn::GetAZs", "!ImportValue": "Fn::ImportValue", "!Join": "Fn::Join", "!Select": "Fn::Select",
	"!Split": "Fn::Split", "!Sub": "Fn::Sub", "!Transform": "Fn::Transform",
	"!And": "Fn::And", "!Equals": "Fn::Equals", "!If": "Fn::If", "!Not": "Fn::Not", "!Or": "Fn::Or",
}

// intrinsicOf is the function n calls and its argument, or "" when n calls
// none: a short form tag, or a mapping of one key that is Ref, Condition
// or starts with Fn::, as CloudFormation and SAM tell a function apart,
// but for a loop of the language extensions, which is a key of a section.
func intrinsicOf(n *node) (string, *node) {
	if fn, ok := shortTags[n.tag]; ok {
		arg := *n
		arg.tag = ""
		return fn, &arg
	}
	if n.tag != "" || n.kind != mappingNode || len(n.keys) != 1 {
		return "", nil
	}
	if k := n.keys[0].text; k == "Ref" || k == "Condition" || strings.HasPrefix(k, "Fn::") && !isForEach(n.keys[0]) {
		return k, n.vals[0]
	}
	return "", nil
}

// override is a parameter's value a parameter file sets: the node and its
// file, or a value the stack keeps from its last deploy.
type override struct {
	n        *node
	file     string
	previous bool
}

// doc is one file a spec reads values from: a template, or a buildspec,
// which calls no intrinsic function.
type doc struct {
	file      string
	root      *node
	template  bool
	sam       bool // the template has the SAM transform
	transform bool // the template has a transform, which may make resources it does not declare
	opaque    bool // a transform errata does not know may rewrite any value
	overrides map[string]override
}

// knownTransforms are the transforms whose effect errata knows: SAM's, whose
// Globals it applies, and the language extensions, which change no value a
// template writes.
var knownTransforms = map[string]bool{"AWS::Serverless-2016-10-31": true, "AWS::LanguageExtensions": true}

// newDoc is the file of path with its tree root, read as a template, with
// the parameter values overrides, or as a buildspec.
func newDoc(path string, root *node, template bool, overrides map[string]override) *doc {
	d := &doc{file: path, root: root, template: template, overrides: overrides}
	tr, ok := child(root, "Transform")
	if !template || !ok {
		return d
	}
	d.transform = true
	names := []*node{tr}
	if tr.kind == sequenceNode && tr.tag == "" {
		names = tr.vals
	}
	for _, n := range names {
		name, lit := literalText(n)
		d.opaque = d.opaque || !lit || !knownTransforms[name]
		d.sam = d.sam || name == "AWS::Serverless-2016-10-31"
	}
	return d
}

// literalText is n's text and whether it is a literal scalar.
func literalText(n *node) (string, bool) {
	return n.text, n.kind == scalarNode && scalarLiteral(n)
}

// child is the value of the key name in the mapping n, merged as SAM merges
// a global when n is a merge, and whether n has it. A key whose text is not
// what CloudFormation reads, such as a plain yes, names nothing.
func child(n *node, name string) (*node, bool) {
	if n.merged != nil {
		g, inG := child(n.merged[0], name)
		l, inL := child(n.merged[1], name)
		if inG && inL {
			return mergeNodes(g, l), true
		}
		return pick(inL, l, g), inG || inL
	}
	if n.kind != mappingNode || n.tag != "" {
		return nil, false
	}
	i, ok := n.index[name]
	if !ok || !scalarLiteral(n.keys[i]) {
		return nil, false
	}
	return n.vals[i], true
}

// pick is a when first holds, else b.
func pick(first bool, a, b *node) *node {
	if first {
		return a
	}
	return b
}

// field is the value at keys from n, each a key of a mapping, or nil.
func field(n *node, keys ...string) *node {
	for _, k := range keys {
		var ok bool
		if n, ok = child(n, k); !ok {
			return nil
		}
	}
	return n
}

// member is a key of a mapping and its value.
type member struct {
	key *node
	val *node
}

// members are n's keys and values in order: for a merge, the global's
// keys, each merged with the local value of that key, then the keys only
// the local mapping has, as SAM merges a dictionary.
func members(n *node) []member {
	if n.merged == nil {
		out := make([]member, len(n.keys))
		for i, k := range n.keys {
			out[i] = member{k, n.vals[i]}
		}
		return out
	}
	g, l := members(n.merged[0]), members(n.merged[1])
	inG := map[string]bool{}
	out := make([]member, 0, len(g)+len(l))
	for _, m := range g {
		inG[m.key.text] = true
		if v, ok := child(n.merged[1], m.key.text); ok {
			m.val = mergeNodes(m.val, v)
		}
		out = append(out, m)
	}
	for _, m := range l {
		if !inG[m.key.text] {
			out = append(out, m)
		}
	}
	return out
}

// items are n's items: for a merge, the global's then the local's, as SAM
// merges a list.
func items(n *node) []*node {
	if n.merged == nil {
		return n.vals
	}
	return append(slices.Clip(items(n.merged[0])), items(n.merged[1])...)
}

// samToken is how SAM's Globals merge treats n: a dictionary, a list, or
// a primitive, which an intrinsic function is too.
func samToken(n *node) nodeKind {
	if fn, _ := intrinsicOf(n); fn != "" || n.tag != "" {
		return scalarNode
	}
	return n.kind
}

// mergeNodes is what SAM makes of the global value g under the resource's
// value l: l when they differ in kind or are primitives, else a merge of
// the two mappings or lists, into which a snippet may be spliced when it
// may be spliced into either.
func mergeNodes(g, l *node) *node {
	k := samToken(g)
	if k != samToken(l) || k == scalarNode {
		return l
	}
	return &node{kind: k, line: l.line, merged: &[2]*node{g, l}, transformed: hasTransform(g) || hasTransform(l)}
}

// withGlobals is the template's top with SAM's Globals applied to each
// AWS::Serverless resource: Globals.Function to an AWS::Serverless::Function
// and so on, merged into the resource's Properties.
func (d *doc) withGlobals() *node {
	i, ok := d.root.index["Resources"]
	if !ok || d.root.vals[i].kind != mappingNode || d.root.vals[i].tag != "" {
		return d.root
	}
	resources := d.root.vals[i]
	vals := slices.Clone(resources.vals)
	for j, r := range vals {
		vals[j] = d.globalised(r)
	}
	top := slices.Clone(d.root.vals)
	top[i] = newMapping(resources.line, resources.keys, vals)
	return newMapping(d.root.line, d.root.keys, top)
}

// globalised is the resource r with the global of its type merged into its
// Properties, or r when no global applies.
func (d *doc) globalised(r *node) *node {
	typ, lit := literalText(nodeOr(field(r, "Type")))
	if !lit || !strings.HasPrefix(typ, "AWS::Serverless::") {
		return r
	}
	g := d.global(strings.TrimPrefix(typ, "AWS::Serverless::"))
	if g == nil {
		return r
	}
	keys, vals := slices.Clone(r.keys), slices.Clone(r.vals)
	if i, ok := r.index["Properties"]; ok {
		vals[i] = mergeNodes(g, vals[i])
	} else {
		keys, vals = append(keys, &node{text: "Properties", line: g.line}), append(vals, g)
	}
	return newMapping(r.line, keys, vals)
}

// global is the entry of Globals for the section name, or nil for none.
// When a snippet may set it, because Globals holds Fn::Transform beside
// other keys, or Globals or the entry is a function, it is an empty
// mapping a snippet may be spliced into, so nothing merged with it is
// literal.
func (d *doc) global(name string) *node {
	gs := field(d.root, "Globals")
	if gs == nil {
		return nil
	}
	g := field(gs, name)
	if samToken(gs) != mappingNode || hasTransform(gs) || g != nil && samToken(g) != mappingNode {
		g = newMapping(gs.line, nil, nil)
		g.transformed = true
	}
	return g
}

// nodeOr is n, or an empty scalar for nil.
func nodeOr(n *node) *node {
	if n == nil {
		return &node{plain: true}
	}
	return n
}

// unvouched reports whether a parameter of the type typ has a value errata
// cannot vouch for from the template: one CloudFormation looks up in
// Systems Manager when it deploys, or a list, which a Ref gives as a list
// rather than the text written.
func unvouched(typ string) bool {
	return strings.HasPrefix(typ, "AWS::SSM::Parameter::Value<") || strings.HasPrefix(typ, "List<") || typ == "CommaDelimitedList"
}

// resolveRef is the value a Ref of arg gives, when the template alone says
// it: a parameter's value from a parameter file, else its Default, with the
// file it is in; nil for a resource, a pseudo parameter, a parameter of a
// type unvouched names, one a deploy keeps from the last, one with
// neither, and one a snippet may set.
func (d *doc) resolveRef(arg *node) (*node, string) {
	name, lit := literalText(arg)
	p := plainField(d.root, "Parameters", name)
	if !lit || p == nil || hasTransform(p) {
		return nil, ""
	}
	typ, lit := literalText(nodeOr(field(p, "Type")))
	if !lit || unvouched(typ) {
		return nil, ""
	}
	if o, ok := d.overrides[name]; ok {
		return pick(!o.previous, o.n, nil), o.file
	}
	def := field(p, "Default")
	if def == nil || def.kind != scalarNode {
		return nil, ""
	}
	return def, d.file
}

// findInMap is the entry a FindInMap of arg gives, when each of its three
// keys is literal or a Ref the template resolves to a literal and no
// snippet may set it; else nil.
func (d *doc) findInMap(arg *node) *node {
	if arg.kind != sequenceNode || arg.tag != "" || len(arg.vals) != 3 {
		return nil
	}
	keys := []string{"Mappings"}
	for _, k := range arg.vals {
		text, ok := d.mapKey(k)
		if !ok {
			return nil
		}
		keys = append(keys, text)
	}
	return plainField(d.root, keys...)
}

// plainField is the value at keys from n, as field finds it, or nil when
// n or a mapping on the way holds Fn::Transform beside other keys: the
// snippet AWS::Include splices in may set what the keys lead to.
func plainField(n *node, keys ...string) *node {
	for _, k := range keys {
		if hasTransform(n) {
			return nil
		}
		var ok bool
		if n, ok = child(n, k); !ok {
			return nil
		}
	}
	return n
}

// mapKey is the text of a key of a FindInMap, and whether it is literal.
func (d *doc) mapKey(k *node) (string, bool) {
	if fn, arg := intrinsicOf(k); fn == "Ref" {
		r, _ := d.resolveRef(arg)
		if r == nil {
			return "", false
		}
		k = r
	}
	return literalText(k)
}

// hasTransform reports whether the mapping n holds a key Fn::Transform
// beside others: AWS::Include splices a snippet into it, which may set any
// of them. A merge of SAM's Globals has no keys of its own, and holds one
// when either half does.
func hasTransform(n *node) bool {
	if n.transformed {
		return true
	}
	_, ok := n.index["Fn::Transform"]
	return ok && len(n.keys) > 1
}

// isForEach reports whether k is the key of a loop of the language
// extensions, Fn::ForEach::Name, inside which a name may be the loop's
// identifier and a value is made once for each item.
func isForEach(k *node) bool { return strings.HasPrefix(k.text, "Fn::ForEach::") }

// walk is one spec's read: the values found so far, what they may still
// spend, and the first error, after which it stops.
type walk struct {
	s      spec
	d      *doc
	values []wire.Value
	bytes  int64 // what the values' text, keys and conditions may still spend of max_bytes
	visits int64 // the nodes the walk may still visit
	err    error
}

// along is where a walk stands: the file the next value is in, the key it
// is set under, the steps taken, whether a value below is one only
// computing gives, whether it was reached through a Ref or a FindInMap,
// below which nothing resolves again, and whether a $ makes it not literal.
type along struct {
	file     string
	key      string
	keyless  bool
	taken    *trail
	computed bool
	resolved bool
	dollar   bool
}

// into is a, one key further down.
func (a along) into(key string, computed bool) along {
	a.key, a.computed = key, a.computed || computed
	a.taken = a.taken.then(nameStep(key))
	return a
}

// trail is the steps a walk took to a node: the last, after the trail to
// the node above. A step down adds one link and copies nothing, so a walk
// of a deep file costs the nodes it visits, not their depth times as much;
// the path is written out only for a value.
type trail struct {
	up   *trail
	last step
}

// then is t one step further down.
func (t *trail) then(st step) *trail { return &trail{up: t, last: st} }

// steps are t's steps from the top.
func (t *trail) steps() []step {
	var out []step
	for ; t != nil; t = t.up {
		out = append(out, t.last)
	}
	slices.Reverse(out)
	return out
}

// visit counts one node the walk visits, and stops it past the budget.
// Without SAM's merges the walk visits each node of the file at most once;
// a merge with every logical id can visit a global's nodes once for each
// resource, which the budget bounds.
func (w *walk) visit(n *node) bool {
	if w.visits--; w.visits < 0 {
		w.err = fmt.Errorf("%s:%d: the walk visits more nodes than max_bytes allows, one for each byte; raise max_bytes, or narrow the selector or the key", w.d.file, n.line)
	}
	return w.err == nil
}

// at walks steps from n.
func (w *walk) at(n *node, steps []step, a along) {
	if !w.visit(n) {
		return
	}
	if fn, arg := intrinsicOf(n); fn != "" && w.d.template {
		w.intrinsic(n, fn, arg, steps, a)
		return
	}
	switch {
	case n.tag != "" && !standardTags[n.tag]:
		w.add(n, render(n, w.d.template), false, a)
	case n.kind == mappingNode:
		w.mapping(n, steps, a)
	case n.kind == sequenceNode:
		w.sequence(n, steps, a)
	case len(steps) == 0:
		w.scalar(n, a)
	}
}

// intrinsic walks steps from n, which calls fn with arg: a Ref or a
// FindInMap the template resolves goes on at what it gives; any other call
// is the value the path means, as the file wrote it, not literal.
func (w *walk) intrinsic(n *node, fn string, arg *node, steps []step, a along) {
	if !a.resolved && !a.computed && !w.d.opaque {
		var to *node
		file := a.file
		switch fn {
		case "Ref":
			to, file = w.d.resolveRef(arg)
		case "Fn::FindInMap":
			to = w.d.findInMap(arg)
		}
		if to != nil {
			a.file, a.resolved = file, true
			w.at(to, steps, a)
			return
		}
	}
	w.add(n, render(n, w.d.template), false, a)
}

// mapping walks steps into n's keys: the key the first step names, or
// every key for [*].
func (w *walk) mapping(n *node, steps []step, a along) {
	if len(steps) == 0 {
		w.fail(n, "selects a mapping, which is no value to compare; name one of its keys, or add [*] for every value")
		return
	}
	computed := w.d.template && hasTransform(n)
	switch st := steps[0]; st.kind {
	case stepName:
		if v, ok := child(n, st.name); ok {
			w.at(v, steps[1:], a.into(st.name, computed || w.loop(st.name)))
		}
	case stepAll:
		w.everyMember(n, steps[1:], a, computed)
	default: // an index selects nothing in a mapping
	}
}

// everyMember walks steps from each value of the mapping n, below a key
// that is not literal or a loop's as one only computing gives.
func (w *walk) everyMember(n *node, steps []step, a along, computed bool) {
	for _, m := range members(n) {
		if w.visit(m.key) {
			w.at(m.val, steps, a.into(m.key.text, computed || !scalarLiteral(m.key) || w.loop(m.key.text)))
		}
	}
}

// loop reports whether key, in a template, is a loop of the language
// extensions, whose values are made once for each item.
func (w *walk) loop(key string) bool {
	return w.d.template && strings.HasPrefix(key, "Fn::ForEach::")
}

// sequence walks steps into n's items: the one the first step indexes, or
// every item for [*]. The items keep the key of their list.
func (w *walk) sequence(n *node, steps []step, a along) {
	if len(steps) == 0 {
		w.fail(n, "selects a list, which is no value to compare; add [*] for every item, or an index such as [0]")
		return
	}
	for i, item := range items(n) {
		if st := steps[0]; st.kind == stepAll || st.kind == stepIndex && st.index == i {
			b := a
			b.taken = a.taken.then(step{kind: stepIndex, index: i})
			w.at(item, steps[1:], b)
		}
	}
}

// scalar adds n, where the path ends, as a value: literal when
// CloudFormation reads it as its text and nothing above it is computed. A
// dynamic reference, {{resolve:...}}, is looked up when the stack deploys.
func (w *walk) scalar(n *node, a along) {
	dollar := a.dollar && strings.Contains(n.text, "$")
	dynamic := w.d.template && strings.Contains(n.text, "{{resolve:")
	w.add(n, n.text, scalarLiteral(n) && !a.computed && !dollar && !dynamic, a)
}

// add appends the value of n with text, at n's line, unless the values
// already hold wire.MaxValues or spent max_bytes. A template whose
// transform errata does not know has no literal value.
func (w *walk) add(n *node, text string, literal bool, a along) {
	if len(w.values) == wire.MaxValues {
		w.err = fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the selector or the key", a.file, n.line, wire.MaxValues)
		return
	}
	v := wire.Value{Text: &text, File: a.file, Line: n.line, NotLiteral: !literal || w.d.opaque}
	if !a.keyless {
		v.Key = &a.key
	}
	if w.s.fans() {
		cond := pathText(a.taken.steps())
		v.Condition = &cond
		w.bytes -= int64(len(cond))
	}
	if w.bytes -= int64(len(text) + len(a.key)); w.bytes < 0 {
		w.err = fmt.Errorf("%s:%d: the values pass max_bytes in all, the limit errata holds them to; raise max_bytes, or narrow the selector or the key", a.file, n.line)
		return
	}
	w.values = append(w.values, v)
}

// fail stops the walk with what the spec selects at n.
func (w *walk) fail(n *node, why string) {
	w.err = fmt.Errorf("%s:%d: %s %s", w.d.file, n.line, w.s.what(), why)
}

// render is n as errata writes a value it cannot vouch for: in JSON's
// form, whichever form the file wrote it in, so a template in YAML and the
// same template in JSON give one text. A function is written in its long
// form, {"Ref": "Name"} for !Ref Name, and a GetAtt of Resource.Attribute
// as of [Resource, Attribute]. A scalar is a JSON string unless the file
// wrote it plain as a number, true or false, and a tag that is no
// function's stands before what it tags.
func render(n *node, functions bool) string {
	var b strings.Builder
	writeNode(&b, n, functions)
	return b.String()
}

// writeNode writes n to b as render does, reading a function as one only
// when functions is set: in a template, and not in a buildspec.
func writeNode(b *strings.Builder, n *node, functions bool) {
	if fn, arg := intrinsicOf(n); fn != "" && functions {
		b.WriteString("{" + strconv.Quote(fn) + ": ")
		writeNode(b, longArg(fn, arg), functions)
		b.WriteString("}")
		return
	}
	if n.tag != "" {
		b.WriteString(n.tag + " ")
	}
	switch n.kind {
	case mappingNode:
		writeMapping(b, n, functions)
	case sequenceNode:
		writeList(b, n, functions)
	default:
		writeScalar(b, n)
	}
}

// writeMapping writes the mapping n to b as a JSON object.
func writeMapping(b *strings.Builder, n *node, functions bool) {
	b.WriteString("{")
	for i, m := range members(n) {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(m.key.text) + ": ")
		writeNode(b, m.val, functions)
	}
	b.WriteString("}")
}

// writeList writes the list n to b as a JSON array.
func writeList(b *strings.Builder, n *node, functions bool) {
	b.WriteString("[")
	for i, item := range items(n) {
		if i > 0 {
			b.WriteString(", ")
		}
		writeNode(b, item, functions)
	}
	b.WriteString("]")
}

// longArg is the argument of fn as its long form writes it: a GetAtt's
// Resource.Attribute as [Resource, Attribute], each other one as it is.
func longArg(fn string, arg *node) *node {
	before, after, dotted := strings.Cut(arg.text, ".")
	if fn != "Fn::GetAtt" || arg.kind != scalarNode || !dotted {
		return arg
	}
	return &node{kind: sequenceNode, line: arg.line, vals: []*node{{text: before, line: arg.line}, {text: after, line: arg.line}}}
}

// writeScalar writes a scalar: bare when the file wrote it plain as a
// number, true or false, and as a JSON string otherwise.
func writeScalar(b *strings.Builder, n *node) {
	if n.plain && (n.text == "true" || n.text == "false" || decimalInt.MatchString(n.text) || shortFloat.MatchString(n.text)) {
		b.WriteString(n.text)
		return
	}
	b.WriteString(strconv.Quote(n.text))
}
