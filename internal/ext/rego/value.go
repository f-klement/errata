package rego

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// match is how a rule's head relates to the rule a spec names.
type match int

const (
	unrelated match = iota
	exact           // the head defines the rule named, or an element or entry of it
	member          // the head defines one key of the rule named, p.k := v
	overlaps        // the head defines part of the rule named, or a rule that may hold it
)

// headName is the name of a rule's head, the strings its ref starts with,
// and the rest of the ref after them: a partial object's key, or more.
func headName(h *ast.Head) ([]string, ast.Ref) {
	ref := h.Ref()
	name := []string{string(ref[0].Value.(ast.Var))}
	for i, t := range ref[1:] {
		s, ok := t.Value.(ast.String)
		if !ok {
			return name, ref[1+i:]
		}
		name = append(name, string(s))
	}
	return name, nil
}

// relate is how the rule r relates to the rule named want: exact when its
// head's name is want; member when its name is want and one key more, and
// it gives that key a value, as p.k := v and p["k"] := v do; overlaps
// otherwise when one name is a prefix of the other: want a shorter prefix
// of its name, so it defines part of want, or its name a shorter prefix
// of want, so its value may hold want, as p := {"q": 1} holds p.q.
func relate(r *ast.Rule, want []string) match {
	name, rest := headName(r.Head)
	n := min(len(name), len(want))
	switch {
	case !slices.Equal(name[:n], want[:n]):
		return unrelated
	case len(name) == len(want):
		return exact
	case len(name) == len(want)+1 && len(rest) == 0 && r.Head.RuleKind() == ast.SingleValue:
		return member
	}
	return overlaps
}

// item is one value a definition contributes: its text, its line, the key
// it is set under, whether it is literal, and for a partial object's
// entry its key and value, which the checks of a whole rule compare.
type item struct {
	text    string
	line    int
	key     string
	literal bool
	term    *ast.Term // a partial object's value, nil otherwise
	entry   *ast.Term // a partial object's key, nil otherwise
}

// form is the shape of what a definition defines.
type form int

const (
	formOther    form = iota // a function, an overlap, or a head the plugin does not read
	formComplete             // a complete rule, p := v
	formSet                  // a partial set, p contains x
	formObject               // a partial object, p[k] := v
)

// definition is what one rule of a module contributes to the rule named:
// its form, its items, and for a complete rule whose value is a constant,
// that value whole, which may hold no item.
type definition struct {
	form  form
	items []item
	value *ast.Term
}

// define is what rule r of module m contributes when it relates as rel;
// key is the key its items are set under when the value is no object.
func define(m *module, r *ast.Rule, rel match, key string) definition {
	h := r.Head
	at := m.lineOf(offsetOf(r.Location))
	switch {
	case rel == overlaps || len(h.Args) > 0:
		return definition{items: []item{notLiteral(m, valueTerm(h), at, key)}}
	case h.RuleKind() == ast.MultiValue:
		return definition{form: formSet, items: []item{m.element(h.Key, key, constantBody(r))}}
	case rel == member:
		ref := h.Ref()
		return definition{form: formObject, items: []item{m.entry(ref[len(ref)-1], h.Value, constantBody(r))}}
	}
	_, rest := headName(h)
	switch len(rest) {
	case 0:
		if !constantBody(r) || !constant(h.Value) {
			return definition{form: formComplete, items: []item{notLiteral(m, h.Value, at, key)}}
		}
		return definition{form: formComplete, items: m.elements(h.Value, key), value: h.Value}
	case 1:
		return definition{form: formObject, items: []item{m.entry(rest[0], h.Value, constantBody(r))}}
	}
	return definition{items: []item{notLiteral(m, h.Value, at, key)}}
}

// valueTerm is the term a head gives, its value or a partial set's key.
func valueTerm(h *ast.Head) *ast.Term {
	if h.Value != nil {
		return h.Value
	}
	return h.Key
}

// constantBody reports whether the rule r always holds: every expression
// of its body is true, with no with and no not. A rule written with no
// body has the body true, and an else after a body that always holds is
// never reached.
func constantBody(r *ast.Rule) bool {
	for _, e := range r.Body {
		t, ok := e.Terms.(*ast.Term)
		if !ok || e.Negated || len(e.With) > 0 || !ast.Boolean(true).Equal(t.Value) {
			return false
		}
	}
	return len(r.Body) > 0
}

// constant reports whether t is a constant: a scalar, or an array, a set
// or an object of constants. A variable, a reference to input or data, a
// call, a comprehension and a template string are not, and nor is an
// object that writes a key twice: OPA keeps one entry for keys equal by
// value, such as 1 and 1.0, with the first key and the last value, where
// the parse keeps both.
func constant(t *ast.Term) bool {
	switch v := t.Value.(type) {
	case ast.Null, ast.Boolean, ast.Number, ast.String:
		return true
	case *ast.Array:
		return allConstant(v)
	case ast.Set:
		return allConstant(v)
	case ast.Object:
		return constantObject(v)
	}
	return false
}

// allConstant reports whether every element of an array or a set is a
// constant.
func allConstant(v interface{ Foreach(func(*ast.Term)) }) bool {
	ok := true
	v.Foreach(func(e *ast.Term) { ok = ok && constant(e) })
	return ok
}

// constantObject reports whether every key and value of v is a constant,
// and no key is written twice.
func constantObject(v ast.Object) bool {
	ok := true
	v.Foreach(func(k, e *ast.Term) { ok = ok && constant(k) && constant(e) })
	return ok && !repeats(v.Keys())
}

// repeats reports whether two of keys are equal by value, as OPA compares
// them.
func repeats(keys []*ast.Term) bool {
	sorted := slices.Clone(keys)
	slices.SortFunc(sorted, func(a, b *ast.Term) int { return ast.Compare(a, b) })
	for i := 1; i < len(sorted); i++ {
		if ast.Compare(sorted[i-1], sorted[i]) == 0 {
			return true
		}
	}
	return false
}

// elements are the items of a complete rule's constant value: one for each
// element of a set or an array, one for each entry of an object, keyed by
// the entry's key, and one for a scalar, each at its own line and in the
// order the file writes them.
func (m *module) elements(t *ast.Term, key string) []item {
	var out []item
	switch v := t.Value.(type) {
	case *ast.Array:
		v.Foreach(func(e *ast.Term) { out = append(out, m.literal(e, key)) })
	case ast.Set:
		v.Foreach(func(e *ast.Term) { out = append(out, m.literal(e, key)) })
		sortWritten(out, v.Slice())
	case ast.Object:
		var ks []*ast.Term
		v.Foreach(func(k, e *ast.Term) {
			out = append(out, m.literal(e, textOf(k)))
			ks = append(ks, k)
		})
		sortWritten(out, ks)
	default:
		return []item{m.literal(t, key)}
	}
	return out
}

// sortWritten puts items in the order the file writes the terms they come
// from, by offset: OPA keeps a set's and an object's members sorted by
// value.
func sortWritten(items []item, terms []*ast.Term) {
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return offsetOf(terms[a].Location) - offsetOf(terms[b].Location) })
	sorted := make([]item, len(items))
	for i, j := range idx {
		sorted[i] = items[j]
	}
	copy(items, sorted)
}

// element is the item of a partial set's element t, literal when t is a
// constant and the body always holds.
func (m *module) element(t *ast.Term, key string, always bool) item {
	if !always || !constant(t) {
		return notLiteral(m, t, m.lineOf(offsetOf(t.Location)), key)
	}
	return m.literal(t, key)
}

// entry is the item of a partial object's entry k: v, keyed by k, literal
// when both are constants and the body always holds.
func (m *module) entry(k, v *ast.Term, always bool) item {
	if !always || !constant(k) || !constant(v) {
		return notLiteral(m, v, m.lineOf(offsetOf(v.Location)), written(k))
	}
	it := m.literal(v, textOf(k))
	it.term, it.entry = v, k
	return it
}

// literal is the item of the constant t, keyed by key.
func (m *module) literal(t *ast.Term, key string) item {
	return item{text: textOf(t), line: m.lineOf(offsetOf(t.Location)), key: key, literal: true}
}

// notLiteral is the item of a value the policy computes: its text as the
// file writes it, at its line, or at line at for one the parser made, such
// as the true of a rule written with no value.
func notLiteral(m *module, t *ast.Term, at int, key string) item {
	if t == nil || t.Location == nil {
		return item{text: "true", line: at, key: key}
	}
	return item{text: written(t), line: m.lineOf(t.Location.Offset), key: key}
}

// written is t as the file writes it, or as OPA prints it when the parser
// made it.
func written(t *ast.Term) string {
	if t.Location != nil && len(t.Location.Text) > 0 {
		return string(t.Location.Text)
	}
	return t.String()
}

// textOf is the text of the constant t: a string's characters, a number
// as the file writes it, true, false or null, and an array, a set or an
// object as opa eval prints it, as JSON with a set's elements in OPA's
// order.
func textOf(t *ast.Term) string {
	switch v := t.Value.(type) {
	case ast.String:
		return string(v)
	case ast.Number, ast.Boolean, ast.Null:
		return v.String()
	}
	j, err := ast.JSON(t.Value)
	if err != nil {
		return t.String()
	}
	out, err := json.Marshal(j)
	if err != nil {
		return t.String()
	}
	return string(out)
}

// offsetOf is the byte offset a location starts at, 0 for none.
func offsetOf(l *ast.Location) int {
	if l == nil {
		return 0
	}
	return l.Offset
}

// consistent reports whether the definitions of one rule of one package
// give it a value OPA would: one form across them; a complete rule's
// definitions all equal, since OPA refuses a complete rule with two
// values; and a partial object's definitions one value for each key.
func consistent(defs []definition) bool {
	if len(defs) == 0 {
		return true
	}
	f := defs[0].form
	for _, d := range defs {
		if d.form != f || d.form == formOther {
			return false
		}
	}
	switch f {
	case formComplete:
		return sameValue(defs)
	case formObject:
		return oneValuePerKey(defs)
	case formSet, formOther:
	}
	return true
}

// sameValue reports whether every complete definition holds one constant
// value.
func sameValue(defs []definition) bool {
	for _, d := range defs {
		if d.value == nil || ast.Compare(defs[0].value, d.value) != 0 {
			return false
		}
	}
	return true
}

// oneValuePerKey reports whether a partial object's definitions give each
// key one value. The entries are sorted by key, so a large object costs
// n log n comparisons and not one for each pair.
func oneValuePerKey(defs []definition) bool {
	var entries []item
	for _, d := range defs {
		for _, it := range d.items {
			if it.entry == nil {
				return false
			}
			entries = append(entries, it)
		}
	}
	slices.SortFunc(entries, func(a, b item) int { return ast.Compare(a.entry, b.entry) })
	for i := 1; i < len(entries); i++ {
		if ast.Compare(entries[i-1].entry, entries[i].entry) == 0 && ast.Compare(entries[i-1].term, entries[i].term) != 0 {
			return false
		}
	}
	return true
}

// valuesOf turns items into values of file, literal when lit: a rule is
// literal only when every one of its definitions is, so lit is the whole
// rule's.
func valuesOf(file string, items []item, lit bool) []wire.Value {
	out := make([]wire.Value, 0, len(items))
	for _, it := range items {
		text, key := it.text, it.key
		out = append(out, wire.Value{Text: &text, File: file, Line: it.line, Key: &key, NotLiteral: !lit})
	}
	return out
}

// packageOf is a module's package as its package line writes it, without
// the data. every package starts with.
func packageOf(m *ast.Module) string {
	return strings.TrimPrefix(m.Package.Path.String(), "data.")
}
