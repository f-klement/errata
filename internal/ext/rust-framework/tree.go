package rustframework

import (
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// shape is what a node of a merged configuration holds.
type shape uint8

const (
	scalar shape = iota
	list
	table
	// meeting is where a TOML date and a table merge: the toml crate
	// hands serde a date as a table of a key of its own, so figment and
	// Tauri's merge patch merge the two key by key and keep the table's
	// keys beside the date, where errata reads a date as a scalar. A key
	// that reaches one is refused with its err; any other key is read.
	meeting
)

// node is a configuration as a framework merges its files: a table of keys
// in the order they are first set, a list, or a scalar. Each node keeps the
// file it came from, so a merged value is still at the file and line that
// set it. A scalar is the core.Node errata's reader of its file made.
type node struct {
	shape shape
	file  string
	line  int
	n     *core.Node // a scalar's node
	items []*node
	keys  []string
	field map[string]*node
	err   error // a meeting's
}

// fromCore is n, read from file, as a node of a merged configuration.
func fromCore(file string, n *core.Node) *node {
	switch n.Shape {
	case core.Mapping:
		t := newTable(file, n.Line)
		for _, k := range n.Keys {
			t.set(k, fromCore(file, n.Field[k]))
		}
		return t
	case core.Sequence:
		l := &node{shape: list, file: file, line: n.Line, items: make([]*node, len(n.Items))}
		for i, item := range n.Items {
			l.items[i] = fromCore(file, item)
		}
		return l
	case core.Scalar:
	}
	return &node{shape: scalar, file: file, line: n.Line, n: n}
}

func newTable(file string, line int) *node {
	return &node{shape: table, file: file, line: line, field: map[string]*node{}}
}

// set sets key in t to v, keeping the order keys are first set in.
func (t *node) set(key string, v *node) {
	if _, ok := t.field[key]; !ok {
		t.keys = append(t.keys, key)
	}
	t.field[key] = v
}

// drop removes key from t.
func (t *node) drop(key string) {
	if _, ok := t.field[key]; !ok {
		return
	}
	delete(t.field, key)
	for i, k := range t.keys {
		if k == key {
			t.keys = append(t.keys[:i:i], t.keys[i+1:]...)
			return
		}
	}
}

// null reports whether n is JSON's or JSON5's null.
func (n *node) null() bool { return n.shape == scalar && n.n.Type == core.TypeNull }

// merged is b merged over a as figment merges two providers' values: two
// tables merge key by key, and anything else is b's, a list included.
// Either may be nil, for a value no provider sets. A TOML date that meets
// a table is a meeting (meets).
func merged(a, b *node) *node {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if m := meets(a, b, "figment"); m != nil {
		return m
	}
	if a.shape != table || b.shape != table {
		return b
	}
	return mergedTables(a, b)
}

// mergedTables is the table b merged over the table a, key by key.
func mergedTables(a, b *node) *node {
	out := newTable(b.file, b.line)
	for _, k := range a.keys {
		out.set(k, merged(a.field[k], b.field[k]))
	}
	for _, k := range b.keys {
		if _, ok := a.field[k]; !ok {
			out.set(k, b.field[k])
		}
	}
	return out
}

// patched is target with patch applied as a JSON merge patch (RFC 7396),
// as Tauri merges a platform's file over its configuration: a table
// patches a table key by key, a null removes its key, and anything else
// replaces what it patches. target may be nil, for no value. A TOML date
// that meets a table is a meeting (meets).
func patched(target, patch *node) *node {
	if target != nil {
		if m := meets(target, patch, "Tauri"); m != nil {
			return m
		}
	}
	if patch.shape != table {
		return patch
	}
	out := newTable(patch.file, patch.line)
	if target != nil && target.shape == table {
		for _, k := range target.keys {
			out.set(k, target.field[k])
		}
	}
	patchKeys(out, patch)
	return out
}

// patchKeys applies each key of the table patch to out, which holds the
// target's keys.
func patchKeys(out, patch *node) {
	for _, k := range patch.keys {
		if v := patch.field[k]; v.null() {
			out.drop(k)
		} else {
			out.set(k, patched(out.field[k], v))
		}
	}
}

// meets is the meeting b merged over a makes, or nil for none: a date and
// a table, either over the other, or a meeting under a table or a date,
// which serde merges with it key by key and so keeps. Anything else over
// a meeting replaces it, and a meeting over anything is still one, as the
// callers already return b when it is no table.
func meets(a, b *node, merger string) *node {
	switch {
	case a.shape == meeting && (b.shape == table || b.date()):
		return a
	case a.date() && b.shape == table, b.date() && a.shape == table:
		return &node{shape: meeting, file: b.file, line: b.line, err: fmt.Errorf("%s and %s merge a date with a table: the toml crate hands a date to serde as a table of a key of its own, so %s merges the two key by key, and errata does not follow it", a.where(), b.where(), merger)}
	}
	return nil
}

// date reports whether n is a TOML date or time.
func (n *node) date() bool { return n.shape == scalar && n.n.Form == core.FormDateTime }

// index is the item of a list that part names, when part is an index
// written as a number with no sign and no leading zero, and the list holds
// that many items.
func (n *node) index(part string) (*node, bool) {
	if part != "0" && (part[0] < '1' || part[0] > '9') {
		return nil, false
	}
	i, err := strconv.Atoi(part)
	if err != nil || i >= len(n.items) {
		return nil, false
	}
	return n.items[i], true
}

// values are the values of n, the node a key selects: a scalar's own, or
// each scalar of a list at its line. A table, and a list that holds one or
// a list, is an error naming where it starts, since a rule compares
// scalars. A TOML date or time is marked not literal: every framework
// here reads one through serde as a table of its own, never as the string
// the file wrote.
func values(key string, n *node) ([]wire.Value, error) {
	switch n.shape {
	case meeting:
		return nil, n.err
	case table:
		return nil, fmt.Errorf("%s:%d: %s selects a table; name a key in it", n.file, n.line, strconv.Quote(key))
	case list:
		out := make([]wire.Value, 0, len(n.items))
		for _, item := range n.items {
			if item.shape != scalar {
				return nil, fmt.Errorf("%s:%d: %s selects a list that holds a table or a list; name one item, such as %s.0", item.file, item.line, strconv.Quote(key), key)
			}
			out = append(out, value(item))
		}
		return out, nil
	case scalar:
	}
	return []wire.Value{value(n)}, nil
}

// value is the scalar n as a value, at its file and line.
func value(n *node) wire.Value {
	text := n.n.Text
	return wire.Value{Text: &text, File: n.file, Line: n.line, NotLiteral: n.n.NotLiteral || n.n.Form == core.FormDateTime}
}

// where names n for a message: its file and line.
func (n *node) where() string { return n.file + ":" + strconv.Itoa(n.line) }

// shown is n for a message: a scalar's text, quoted, or its shape.
func (n *node) shown() string {
	if n.shape == scalar {
		return strconv.Quote(n.n.Text)
	}
	return n.what()
}

// what is n's shape as a message names it.
func (n *node) what() string {
	switch n.shape {
	case table:
		return "a table"
	case list:
		return "a list"
	case meeting:
		return "a date merged with a table"
	case scalar:
	}
	return "a scalar"
}
