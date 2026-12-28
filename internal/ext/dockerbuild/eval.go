package dockerbuild

import (
	"errors"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

// value is a bake value once evaluated: a scalar, a list, a map, or null.
// A scalar that is not literal holds the text the file writes, and so does
// a list or a map the file computes as a whole, which is a scalar here.
type value struct {
	kind    valueKind
	text    string
	literal bool
	items   []*value
	keys    []string
	vals    []*value
	// env is the environment variables that replace the value when docker
	// buildx bake runs: each variable block's name the value was read
	// through, sorted.
	env []string
	at
}

// valueKind is what a value is.
type valueKind int

const (
	scalar valueKind = iota
	sequence
	object
	null
)

// computed is the value, not literal, of what the file writes as text at a.
func computed(text string, a at) *value {
	return &value{kind: scalar, text: text, at: a}
}

// evaluator evaluates a definition's expressions as buildx does, as far as
// they are literal: a string, a number, true, false and null; a template
// whose parts are those or interpolate a variable; and a variable's name.
// A variable's value is its default, which holds unless the environment
// bake runs in replaces it (overrides): each value records the variables
// it was read through that the environment may replace. Anything else, such as a function's call, a condition, a for
// expression, a directive of a template or a reference to a target, is
// not literal. So is a variable with no default, which only the
// environment sets, and one bake itself sets (builtins).
type evaluator struct {
	d *definition
	// budget is the bytes of text the evaluation may still build: a
	// template that interpolates a variable twice, whose default does the
	// same with another, doubles with each, so the text built is counted
	// against max_bytes.
	budget int64
	vars   map[string]*varState
	// reads is the environment variables that replace what the evaluation
	// under way has read so far (reading).
	reads []string
}

// varState is a variable's evaluation: its value, whether that is
// literal, and whether it is done or under way.
type varState struct {
	v          cty.Value
	ok         bool
	env        []string // the environment variables that replace v
	busy, done bool
}

// newEvaluator is the evaluator of d, whose text may take maxBytes.
func newEvaluator(d *definition, maxBytes int64) *evaluator {
	return &evaluator{d: d, budget: maxBytes, vars: map[string]*varState{}}
}

// spend counts n bytes of text built against the budget.
func (ev *evaluator) spend(n int) error {
	if ev.budget -= int64(n); ev.budget < 0 {
		return errors.New("the values the bake files interpolate take more than max_bytes to build; raise max_bytes to read them")
	}
	return nil
}

// leaf is the value of e and whether it is literal, as buildx evaluates
// e. An error is a variable that refers to itself, which buildx refuses,
// or the budget spent.
func (ev *evaluator) leaf(e hclsyntax.Expression) (cty.Value, bool, error) {
	switch e := e.(type) {
	case *hclsyntax.LiteralValueExpr:
		return e.Val, true, nil
	case *hclsyntax.TemplateWrapExpr:
		return ev.leaf(e.Wrapped)
	case *hclsyntax.ParenthesesExpr:
		return ev.leaf(e.Expression)
	case *hclsyntax.ScopeTraversalExpr:
		return ev.traversal(e)
	case *hclsyntax.UnaryOpExpr:
		return negated(e)
	case *hclsyntax.TemplateExpr:
		return ev.template(e)
	}
	return cty.NilVal, false, nil
}

// traversal is the value of a bare variable name; an attribute or an
// index of one is not literal.
func (ev *evaluator) traversal(e *hclsyntax.ScopeTraversalExpr) (cty.Value, bool, error) {
	if len(e.Traversal) != 1 {
		return cty.NilVal, false, nil
	}
	return ev.variable(e.Traversal.RootName())
}

// negated is -n for a number the file writes; any other operation is not
// literal.
func negated(e *hclsyntax.UnaryOpExpr) (cty.Value, bool, error) {
	if lit, ok := e.Val.(*hclsyntax.LiteralValueExpr); ok && e.Op == hclsyntax.OpNegate && lit.Val.Type() == cty.Number {
		return lit.Val.Negate(), true, nil
	}
	return cty.NilVal, false, nil
}

// template is t's text, each part a literal string or the string a
// variable's scalar converts to, as HCL converts it in a template: a
// number as its shortest decimal, true and false as words. A part that is
// null, a list, a map, or not literal makes the template not literal.
func (ev *evaluator) template(t *hclsyntax.TemplateExpr) (cty.Value, bool, error) {
	var b strings.Builder
	for _, p := range t.Parts {
		v, ok, err := ev.leaf(p)
		if err != nil || !ok {
			return cty.NilVal, false, err
		}
		if v.IsNull() {
			return cty.NilVal, false, errNullInTemplate
		}
		s, ok := text(v)
		if !ok {
			return cty.NilVal, false, nil
		}
		if err := ev.spend(len(s)); err != nil {
			return cty.NilVal, false, err
		}
		b.WriteString(s)
	}
	return cty.StringVal(b.String()), true, nil
}

// errNullInTemplate is a template that holds a null, which HCL refuses:
// a variable with a type and no default is null to bake when the
// environment does not set it.
var errNullInTemplate = errors.New("bake refuses a null in a string template, which a variable with a type and no default is unless the environment sets it")

// placed is err at n's line, when it is errNullInTemplate, which has none.
func (n *node) placed(err error) error {
	if errors.Is(err, errNullInTemplate) {
		return n.errorf("%v", err)
	}
	return err
}

// text is v as a string, as HCL converts a scalar in a template and bake's
// decode converts one for an attribute of strings, and false for null, a
// list or a map.
func text(v cty.Value) (string, bool) {
	if v.IsNull() || !v.IsKnown() || !v.Type().IsPrimitiveType() {
		return "", false
	}
	s, err := convert.Convert(v, cty.String)
	if err != nil {
		return "", false
	}
	return s.AsString(), true
}

// variable is the value of the variable name and whether it is literal:
// its default, converted to its type when it names string, number or bool.
// A variable bake sets, one the files do not declare, one with no
// default and one of a type the kind does not read are not literal.
func (ev *evaluator) variable(name string) (cty.Value, bool, error) {
	v := ev.d.vars[name]
	if builtins[name] || v == nil {
		return cty.NilVal, false, nil
	}
	st := ev.vars[name]
	if st == nil {
		st = &varState{}
		ev.vars[name] = st
	}
	switch {
	case st.done:
		ev.reads = union(ev.reads, st.env)
		return st.v, st.ok, nil
	case st.busy:
		return cty.NilVal, false, v.defined.errorf("the variable %s refers to itself through its default, which bake refuses", name)
	}
	st.busy = true
	var val cty.Value
	var ok bool
	env, err := ev.reading(func() (e error) { val, ok, e = ev.defaultOf(v); return e })
	st.env = union(env, ev.d.overrides(name))
	ev.reads = union(ev.reads, st.env)
	st.v, st.ok, st.done = val, ok, err == nil
	return val, ok, err
}

// reading runs f and returns the environment variables that replace what
// f read, which the evaluation f is a part of has read too.
func (ev *evaluator) reading(f func() error) ([]string, error) {
	saved := ev.reads
	ev.reads = nil
	err := f()
	got := ev.reads
	ev.reads = union(saved, got)
	return got, err
}

// union is the names in a or b, sorted, each once.
func union(a, b []string) []string {
	switch {
	case len(b) == 0:
		return a
	case len(a) == 0:
		return b
	}
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// defaultOf is v's default, converted to its type as bake converts it,
// and whether it is literal. A variable with a type and no default is
// null, as bake has it when the environment does not set it. A type the
// plugin does not read leaves it not literal; a default that does not
// convert is refused, as bake refuses it.
func (ev *evaluator) defaultOf(v *variable) (cty.Value, bool, error) {
	switch {
	case v.def == nil && v.typed:
		return cty.NullVal(v.typ), true, nil
	case v.def == nil || v.unread:
		return cty.NilVal, false, nil
	}
	val, ok, err := ev.ctyOf(v.def)
	if err != nil || !ok || !v.typed {
		return val, ok, err
	}
	out, cerr := convert.Convert(val, v.typ)
	if cerr != nil {
		return cty.NilVal, false, v.defined.errorf("the default of the variable %s is no %s, which bake refuses", v.name, v.typ.FriendlyName())
	}
	return out, true, nil
}

// ctyOf is the value of n and whether all of it is literal.
func (ev *evaluator) ctyOf(n *node) (cty.Value, bool, error) {
	switch {
	case n.kind == leaf && n.expr != nil:
		v, ok, err := ev.leaf(n.expr)
		return v, ok, n.placed(err)
	case n.kind == list:
		return ev.ctyList(n)
	case n.kind == mapping && !n.computed:
		return ev.ctyMap(n)
	}
	return cty.NilVal, false, nil
}

// ctyList is the list n as a tuple, and whether all of it is literal.
func (ev *evaluator) ctyList(n *node) (cty.Value, bool, error) {
	items, ok, err := ev.ctyParts(n.items)
	if err != nil || !ok {
		return cty.NilVal, false, err
	}
	return cty.TupleVal(items), true, nil
}

// ctyMap is the map n as an object, and whether all of it is literal.
func (ev *evaluator) ctyMap(n *node) (cty.Value, bool, error) {
	vals, ok, err := ev.ctyParts(n.vals)
	if err != nil || !ok {
		return cty.NilVal, false, err
	}
	attrs := make(map[string]cty.Value, len(n.keys))
	for i, k := range n.keys {
		attrs[k] = vals[i]
	}
	return cty.ObjectVal(attrs), true, nil
}

// ctyParts is the value of each of parts, and whether all are literal.
func (ev *evaluator) ctyParts(parts []*node) ([]cty.Value, bool, error) {
	out := make([]cty.Value, 0, len(parts))
	for _, part := range parts {
		v, ok, err := ev.ctyOf(part)
		if err != nil || !ok {
			return nil, false, err
		}
		out = append(out, v)
	}
	return out, true, nil
}

// value is n evaluated, each part that is literal on its own literal: a
// list's items and a map's values each by itself, so a tag the file
// computes leaves the others literal.
func (ev *evaluator) value(n *node) (*value, error) {
	switch {
	case n.kind == list:
		items, err := ev.values(n.items)
		return &value{kind: sequence, literal: true, at: n.at, items: items}, err
	case n.kind == mapping && !n.computed:
		vals, err := ev.values(n.vals)
		return &value{kind: object, literal: true, at: n.at, keys: slices.Clone(n.keys), vals: vals}, err
	case n.kind == leaf && n.expr != nil:
		var v cty.Value
		var ok bool
		env, err := ev.reading(func() (e error) { v, ok, e = ev.leaf(n.expr); return e })
		if err != nil || !ok {
			return computed(n.text, n.at).under(env), n.placed(err)
		}
		return fromCty(v, n).under(env), nil
	}
	return computed(n.text, n.at), nil
}

// under is v with names among the environment variables that replace it
// and every part of it.
func (v *value) under(names []string) *value {
	if v == nil || len(names) == 0 {
		return v
	}
	out := *v
	out.env = union(v.env, names)
	out.items, out.vals = underAll(v.items, names), underAll(v.vals, names)
	return &out
}

// underAll is each of parts under names.
func underAll(parts []*value, names []string) []*value {
	if parts == nil {
		return nil
	}
	out := make([]*value, len(parts))
	for i, p := range parts {
		out[i] = p.under(names)
	}
	return out
}

// envOf is the environment variables that replace v, or a part of it.
func envOf(v *value) []string {
	if v == nil {
		return nil
	}
	env := v.env
	for _, p := range slices.Concat(v.items, v.vals) {
		env = union(env, envOf(p))
	}
	return env
}

// values is each of parts evaluated.
func (ev *evaluator) values(parts []*node) ([]*value, error) {
	out := make([]*value, 0, len(parts))
	for _, part := range parts {
		v, err := ev.value(part)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// fromCty is v, the value of n, as a value at n's line, every part of it
// literal: a scalar as its string, a list or a tuple as a list, and a map
// or an object as a map in the order of its keys' bytes, as cty keeps
// them. A part n writes as an item of its own is at that item's line; a
// set, which orders its items by value, is at n's.
func fromCty(v cty.Value, n *node) *value {
	t := v.Type()
	switch {
	case v.IsNull():
		return &value{kind: null, text: n.text, literal: true, at: n.at}
	case t.IsPrimitiveType():
		s, _ := text(v)
		return &value{kind: scalar, text: s, literal: true, at: n.at}
	case t.IsListType() || t.IsTupleType() || t.IsSetType():
		out := &value{kind: sequence, literal: true, at: n.at}
		for i, it := 0, v.ElementIterator(); it.Next(); i++ {
			_, e := it.Element()
			out.items = append(out.items, fromCty(e, n.item(i, t.IsSetType())))
		}
		return out
	}
	out := &value{kind: object, literal: true, at: n.at}
	for it := v.ElementIterator(); it.Next(); {
		k, e := it.Element()
		out.keys, out.vals = append(out.keys, k.AsString()), append(out.vals, fromCty(e, n.member(k.AsString())))
	}
	return out
}

// item is the node n writes as its i'th item, or n where it writes none or
// the value is a set.
func (n *node) item(i int, set bool) *node {
	if set || n.kind != list || i >= len(n.items) {
		return n
	}
	return n.items[i]
}

// member is the node n writes at key, or n where it writes none.
func (n *node) member(key string) *node {
	if i := slices.Index(n.keys, key); n.kind == mapping && i >= 0 {
		return n.vals[i]
	}
	return n
}
