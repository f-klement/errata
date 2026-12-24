package cue

import (
	"encoding/json"
	"fmt"
	"slices"

	gocue "cuelang.org/go/cue"

	"github.com/f-klement/errata/internal/ext/evaltree"
)

// node is a place of the evaluated value: the value at it, which CUE
// evaluates as far as a method needs, and what the methods read of it
// once: its exported fields, or its items.
type node struct {
	v      gocue.Value
	up     *node
	fields []string
	held   bool
	items  []gocue.Value
	listed bool
}

var _ evaltree.Node = (*node)(nil)

// concrete is the node's value as the cue command exports it: its default
// when it has one.
func (n *node) concrete() gocue.Value {
	d, _ := n.v.Default()
	return d
}

// kinds are the kinds of a concrete value.
var kinds = map[gocue.Kind]evaltree.Kind{
	gocue.StructKind: evaltree.Object,
	gocue.ListKind:   evaltree.Array,
	gocue.StringKind: evaltree.String,
	gocue.BytesKind:  evaltree.String,
	gocue.IntKind:    evaltree.Number,
	gocue.FloatKind:  evaltree.Number,
	gocue.NumberKind: evaltree.Number,
	gocue.BoolKind:   evaltree.Boolean,
	gocue.NullKind:   evaltree.Null,
}

// Kind is what the node is, as `cue export -e <path>` reads it: the
// command builds the path as an expression in the package's scope, so a
// top-level field is reached by its name alone, and every step below it
// evaluates the value it selects from. A value that fails, or that CUE
// cannot finish (a comprehension, an if or a dynamic field over a value
// that is not concrete), is an error, and so is a struct or a list one of
// whose values fails, as CUE carries that error up to it. So only the root
// is read lazily: a path into one of its fields reads that field when
// another fails, as the command does. A value that is not concrete is an
// error, as `cue export` fails on it. Bytes are a string, as JSON prints
// them in base64.
func (n *node) Kind() (evaltree.Kind, error) {
	d := n.concrete()
	if k, ok := kinds[d.Kind()]; ok {
		return k, nil
	}
	if n.up == nil {
		if _, err := n.names(); err == nil {
			return evaltree.Object, nil
		}
	}
	if err := d.Err(); err != nil {
		return 0, err
	}
	return 0, fmt.Errorf("%s: %v is not concrete, and the cue command exports only a concrete value", d.Pos(), d)
}

// Fields are the object's fields the cue command exports, in its order:
// neither a definition, a hidden field nor an optional one. An object
// whose value fails, which only the root can be here (Kind), has none to
// list: the fields CUE could not finish are missing from it, and a
// wildcard over the rest would read a part as the whole.
func (n *node) Fields() ([]string, error) {
	if err := n.concrete().Err(); err != nil {
		return nil, err
	}
	return n.names()
}

// names are the object's fields the cue command exports, read once.
func (n *node) names() ([]string, error) {
	if n.held {
		return n.fields, nil
	}
	it, err := n.concrete().Fields()
	if err != nil {
		return nil, err
	}
	var out []string
	for it.Next() {
		out = append(out, it.Selector().Unquoted())
	}
	n.fields, n.held = out, true
	return out, nil
}

// Field is the object's exported field name. A name the object does not
// hold is absent only when its value has no error. Only the root, which
// Kind reads lazily, gets here with one: a comprehension or an if at the
// top that CUE could not finish might add the name, so the root's error is
// the answer. A field of the root that fails sets that error as well, and
// the cue command fails on such a name too.
func (n *node) Field(name string) (evaltree.Node, bool, error) {
	names, err := n.names()
	if err != nil {
		return nil, false, err
	}
	for _, f := range names {
		if f == name {
			return &node{v: n.concrete().LookupPath(gocue.MakePath(gocue.Str(name))), up: n}, true, nil
		}
	}
	if err := n.concrete().Err(); err != nil {
		return nil, false, err
	}
	return nil, false, nil
}

// list reads the list's items once, or the error that stops CUE listing
// them.
func (n *node) list() error {
	if n.listed {
		return nil
	}
	it, err := n.concrete().List()
	if err != nil {
		return err
	}
	var out []gocue.Value
	for it.Next() {
		out = append(out, it.Value())
	}
	n.items, n.listed = out, true
	return nil
}

// Len is the number of the list's items, as the cue command exports it:
// an open list's items alone.
func (n *node) Len() (int, error) {
	if err := n.list(); err != nil {
		return 0, err
	}
	return len(n.items), nil
}

// Item is the list's item i.
func (n *node) Item(i int) evaltree.Node { return &node{v: n.items[i], up: n} }

// way is the values on the way to the node, the root first.
func (n *node) way() []gocue.Value {
	var out []gocue.Value
	for m := n; m != nil; m = m.up {
		out = append(out, m.v)
	}
	slices.Reverse(out)
	return out
}

// Text is the scalar as the cue command prints it in JSON, a string
// without its quotes.
func (n *node) Text() (string, error) {
	out, err := n.concrete().MarshalJSON()
	if err != nil {
		return "", err
	}
	if len(out) > 0 && out[0] == '"' {
		var s string
		if err := json.Unmarshal(out, &s); err != nil {
			return "", fmt.Errorf("cue printed %.200s for a string: %w", out, err)
		}
		return s, nil
	}
	return string(out), nil
}
