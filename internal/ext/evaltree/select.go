package evaltree

import (
	"fmt"
)

// Kind is what a node of an evaluated value is.
type Kind int

// The kinds of node: the four scalars, which a filter compares by kind as
// RFC 9535 does, and the two containers.
const (
	String  Kind = iota // a string, whose text is without its quotes
	Number              // a number, whose text is as the tool prints it
	Boolean             // true or false
	Null                // null
	Object              // fields by name
	Array               // items by index
)

// Scalar reports whether k is a string, a number, a boolean or null.
func (k Kind) Scalar() bool { return k != Object && k != Array }

// Node is one place of an evaluated value, as an evaluator hands it over:
// on demand, so a selection evaluates only the nodes its path passes
// through. Each method may fail with the evaluator's error, which ends the
// selection.
type Node interface {
	// Kind is what the node is.
	Kind() (Kind, error)
	// Fields are an object's fields the tool prints, in the order it
	// prints them.
	Fields() ([]string, error)
	// Field is an object's field the tool prints, and whether it has one
	// of that name.
	Field(name string) (Node, bool, error)
	// Len is the number of a list's items.
	Len() (int, error)
	// Item is a list's item i, from 0, below Len.
	Item(i int) Node
	// Text is a scalar's text as the tool prints it in JSON, a string's
	// without its quotes.
	Text() (string, error)
}

// Batcher is a Node that can evaluate many nodes together more cheaply
// than one by one. Select hands it each set of nodes it is about to ask
// the kind of, all of which it asks, so a Batcher evaluates nothing a
// selection one node at a time would not. After Prepare, the nodes'
// methods may answer from what it evaluated. Its error ends the
// selection, as a method's does.
type Batcher interface {
	Prepare(nodes []Node) error
}

// NumberEqualer is a Node whose evaluator decides when one of its numbers
// equals a filter's number literal, as the tool's own == does: an
// evaluator of doubles reads the literal as a double, so 0.1 equals the
// 0.1 it prints as 0.10000000000000001. A node without it compares the
// literal's exact decimal with the text it prints (sameNumber), which
// suits an evaluator of exact numbers.
type NumberEqualer interface {
	// SameNumber reports whether the node, a number, equals lit, a JSON
	// number.
	SameNumber(lit string) (bool, error)
}

// Match is one place a path selects: its concrete path, its node, and
// whether a wildcard or a filter chose it, so it holds only on the
// condition of its path.
type Match struct {
	Path []Seg
	Node Node
	Wild bool
}

// Select is the places sel selects in root, in the order of the value:
// fields in the order the tool prints them, items by index. A step that
// finds nothing ends that branch. More than max places is an error, as
// errata holds every extractor to a bound of values.
//
// When root is a Batcher, Select prepares each set of nodes before it asks
// their kinds: the places each step starts from, the children a filter
// tests and the fields it compares, and the places it selects.
func (sel Selector) Select(root Node, max int) ([]Match, error) {
	b, _ := root.(Batcher)
	cur := []Match{{Node: root}}
	for _, st := range sel.Steps {
		if err := prepare(b, cur); err != nil {
			return nil, err
		}
		var next []Match
		for _, m := range cur {
			got, err := step(m, st, b)
			if err != nil {
				return nil, err
			}
			next = append(next, got...)
			if len(next) > max {
				return nil, fmt.Errorf("the path selects more than %d values", max)
			}
		}
		cur = next
	}
	if err := prepare(b, cur); err != nil {
		return nil, err
	}
	return cur, nil
}

// prepare hands b the nodes of ms, when there is a b and a node.
func prepare(b Batcher, ms []Match) error {
	if b == nil || len(ms) == 0 {
		return nil
	}
	nodes := make([]Node, len(ms))
	for i, m := range ms {
		nodes[i] = m.Node
	}
	return b.Prepare(nodes)
}

// step is what st selects from m's node; bt, when not nil, prepares the
// nodes a filter tests.
func step(m Match, st Step, bt Batcher) ([]Match, error) {
	k, err := m.Node.Kind()
	if err != nil {
		return nil, err
	}
	if st.Kind == Name {
		return named(m, k, st.Name)
	}
	if st.Kind == Index {
		return indexed(m, k, st.Index)
	}
	children, err := each(m, k)
	if err != nil || st.Kind == All {
		return children, err
	}
	return filtered(children, st, bt)
}

// filtered is the children the filter st passes: those that are objects
// with the field st.Field, whose value is a scalar equal to the filter's
// literal. bt, when not nil, prepares the children, then their fields.
func filtered(children []Match, st Step, bt Batcher) ([]Match, error) {
	if err := prepare(bt, children); err != nil {
		return nil, err
	}
	var held, compared []Match
	for _, c := range children {
		f, ok, err := fieldOf(c.Node, st.Field)
		if err != nil {
			return nil, err
		}
		if ok {
			held = append(held, c)
			compared = append(compared, Match{Node: f})
		}
	}
	if err := prepare(bt, compared); err != nil {
		return nil, err
	}
	var out []Match
	for i, c := range held {
		ok, err := st.equals(compared[i].Node)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// named is the field name of m's node, of kind k, when it is an object
// that prints one.
func named(m Match, k Kind, name string) ([]Match, error) {
	if k != Object {
		return nil, nil
	}
	n, ok, err := m.Node.Field(name)
	if err != nil || !ok {
		return nil, err
	}
	return []Match{m.child(Seg{Name: name}, n, false)}, nil
}

// indexed is item i of m's node, of kind k, when it is a list that long.
func indexed(m Match, k Kind, i int) ([]Match, error) {
	if k != Array {
		return nil, nil
	}
	n, err := m.Node.Len()
	if err != nil || i >= n {
		return nil, err
	}
	return []Match{m.child(Seg{Index: i, IsIndex: true}, m.Node.Item(i), false)}, nil
}

// each is every field or item of m's node, of kind k, each chosen by a
// wildcard.
func each(m Match, k Kind) ([]Match, error) {
	if k == Object {
		return fields(m)
	}
	if k == Array {
		return items(m)
	}
	return nil, nil
}

// fields is every field of m's node, an object.
func fields(m Match) ([]Match, error) {
	names, err := m.Node.Fields()
	if err != nil {
		return nil, err
	}
	var out []Match
	for _, name := range names {
		n, ok, err := m.Node.Field(name)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, m.child(Seg{Name: name}, n, true))
		}
	}
	return out, nil
}

// items is every item of m's node, a list.
func items(m Match) ([]Match, error) {
	n, err := m.Node.Len()
	if err != nil {
		return nil, err
	}
	out := make([]Match, 0, n)
	for i := range n {
		out = append(out, m.child(Seg{Index: i, IsIndex: true}, m.Node.Item(i), true))
	}
	return out, nil
}

// fieldOf is n's field name, when n is an object that prints one.
func fieldOf(n Node, name string) (Node, bool, error) {
	k, err := n.Kind()
	if err != nil || k != Object {
		return nil, false, err
	}
	return n.Field(name)
}

// equals reports whether n is a scalar equal to the filter's literal, as
// RFC 9535 compares: of the literal's kind, a string or a boolean of the
// same text, a number of the same value (NumberEqualer, else
// sameNumber), null to null.
func (st Step) equals(n Node) (bool, error) {
	k, err := n.Kind()
	if err != nil || k != st.Literal {
		return false, err
	}
	if k == Null {
		return true, nil
	}
	if ne, ok := n.(NumberEqualer); ok && k == Number {
		return ne.SameNumber(st.Value)
	}
	text, err := n.Text()
	if err != nil {
		return false, err
	}
	if k == Number {
		return sameNumber(text, st.Value), nil
	}
	return text == st.Value, nil
}

// child is the match one step below m, at seg, wild when m was or when a
// wildcard or filter chose it.
func (m Match) child(seg Seg, n Node, wild bool) Match {
	path := make([]Seg, len(m.Path), len(m.Path)+1)
	copy(path, m.Path)
	return Match{Path: append(path, seg), Node: n, Wild: m.Wild || wild}
}
