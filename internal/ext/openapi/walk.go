package openapi

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// walk is one read of a path through a document.
type walk struct {
	rd    *reader
	fans  bool
	out   []wire.Value
	limit int
}

// at walks steps from p, adding each value they select.
func (w *walk) at(p place, steps []step) error {
	p, err := w.rd.arrive(p)
	if err != nil {
		return err
	}
	if len(steps) == 0 {
		return w.add(p)
	}
	st, rest := steps[0], steps[1:]
	switch p.n.kind {
	case mappingNode:
		return w.mapping(p, st, rest)
	case sequenceNode:
		return w.sequence(p, st, rest)
	case scalarNode: // past a scalar a path selects nothing
	}
	return nil
}

// mapping takes the step st, then rest, from the mapping at p.
func (w *walk) mapping(p place, st step, rest []step) error {
	switch st.kind {
	case stepName:
		if v := p.n.member(st.name); v != nil {
			return w.at(w.rd.child(p, st.name, v), rest)
		}
	case stepAll:
		for i, k := range p.n.keys {
			if err := w.at(w.rd.child(p, k.text, p.n.vals[i]), rest); err != nil {
				return err
			}
		}
	case stepIndex: // an index selects nothing in a mapping
	}
	return nil
}

// sequence takes the step st, then rest, from the list at p.
func (w *walk) sequence(p place, st step, rest []step) error {
	switch st.kind {
	case stepIndex:
		if st.index < len(p.n.vals) {
			return w.at(w.rd.item(p, st.index, p.n.vals[st.index]), rest)
		}
	case stepAll:
		for i, v := range p.n.vals {
			if err := w.at(w.rd.item(p, i, v), rest); err != nil {
				return err
			}
		}
	case stepName: // a key selects nothing in a list
	}
	return nil
}

// add adds the value at p, where the path ends: a scalar, with the key
// it is set under, and with the steps that reached it when the path
// fans. A Server Object's url that holds a {variable} is not literal,
// wherever the Server Object stands (shapes): a client sends it with the
// variable's value put in.
func (w *walk) add(p place) error {
	if p.n.kind != scalarNode {
		return fmt.Errorf("%s:%d: the path ends at a %s, which holds no value to compare; add a key, an index or [*]", p.f.path, p.n.line, kindName(p.n.kind))
	}
	if len(w.out) == w.limit {
		return fmt.Errorf("%s:%d: the path selects more than %d values, the limit", p.f.path, p.n.line, w.limit)
	}
	text := p.n.text
	v := wire.Value{Text: &text, File: p.f.path, Line: p.n.line, NotLiteral: p.n.odd || p.r.at == kindServerURL && strings.ContainsRune(text, '{')}
	if p.trail != nil && p.trail.last.kind == stepName {
		key := p.trail.last.name
		v.Key = &key
	}
	if w.fans {
		cond := p.trail.text()
		v.Condition = &cond
	}
	w.out = append(w.out, v)
	return nil
}

// kindName names a node's kind in a message.
func kindName(k nodeKind) string {
	if k == mappingNode {
		return "mapping"
	}
	return "list"
}
