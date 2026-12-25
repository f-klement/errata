package psd1

import (
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// file is one file read: its path, its bytes, where each line starts, and
// its top hashtable.
type file struct {
	path   string
	data   []byte
	starts []int
	root   *node
}

// line is the line, counted from 1, that holds byte off.
func (f *file) line(off int) int {
	i, found := slices.BinarySearch(f.starts, off)
	if found {
		return i + 1
	}
	return i
}

// read is the values the spec selects in f, at most room of them, or why
// f cannot be read: it is not UTF-8, PowerShell refuses it, or it holds
// what errata does not read. A file may hold one node for each 8 bytes of
// maxBytes.
func (s spec) read(f wire.File, room int, maxBytes int64) ([]wire.Value, error) {
	if !utf8.Valid(f.Data) {
		return nil, fmt.Errorf("%s: the file is not UTF-8, which errata reads a data file in", f.Path)
	}
	in := &file{path: f.Path, data: f.Data, starts: lineend.Starts(f.Data)}
	root, err := parseFile(f.Data, int(min(maxBytes/8, 1<<30)))
	if err != nil {
		var r *refusal
		errors.As(err, &r)
		return nil, fmt.Errorf("%s:%d: %s", f.Path, in.line(r.off), r.why)
	}
	in.root = root
	out := valueList{room: room}
	for _, m := range selectPath(root, s.steps) {
		if err := s.add(&out, in, m); err != nil {
			return nil, err
		}
	}
	return out.values, nil
}

// match is a node a path selects and the steps that reach it, each key as
// the file writes it.
type match struct {
	n     *node
	steps []pathstep.Step
}

// selectPath is the nodes steps select from root, in the file's order. A
// name matches a key in any ASCII case, as PowerShell matches keys; [*]
// takes every value of a hashtable and every item of an array, and a
// single value itself, as a manifest reads a lone value where it takes a
// list. A value errata cannot vouch for that the path would step into is
// selected itself, so it is returned not literal.
func selectPath(root *node, steps []pathstep.Step) []match {
	at := []match{{n: root}}
	for _, st := range steps {
		var next []match
		for _, m := range at {
			next = append(next, step(m, st)...)
		}
		at = next
	}
	return at
}

// step is what one step selects from m.
func step(m match, st pathstep.Step) []match {
	n := m.n
	if n.kind == scalar && (!n.literal || st.Kind == pathstep.All) {
		return []match{m}
	}
	switch st.Kind {
	case pathstep.All:
		return every(m)
	case pathstep.Index:
		if n.kind == array && st.Index < len(n.items) {
			return []match{m.then(n.items[st.Index], st)}
		}
	case pathstep.Name:
		return named(m, st.Name)
	}
	return nil
}

// every is what [*] selects from an array or a hashtable: each item, as
// [i], or each value, under its key as the file writes it.
func every(m match) []match {
	n := m.n
	if n.kind == array {
		out := make([]match, len(n.items))
		for i, it := range n.items {
			out[i] = m.then(it, pathstep.Step{Kind: pathstep.Index, Index: i})
		}
		return out
	}
	out := make([]match, len(n.pairs))
	for i, pr := range n.pairs {
		out[i] = m.then(pr.value, pathstep.Step{Kind: pathstep.Name, Name: pr.key})
	}
	return out
}

// named is the value of a hashtable's key that name names, under the key
// as the file writes it.
func named(m match, name string) []match {
	if m.n.kind != table {
		return nil
	}
	for _, pr := range m.n.pairs {
		if sameKey(pr.key, name) {
			return []match{m.then(pr.value, pathstep.Step{Kind: pathstep.Name, Name: pr.key})}
		}
	}
	return nil
}

// then is the match of n, reached from m by st.
func (m match) then(n *node, st pathstep.Step) match {
	return match{n: n, steps: append(slices.Clip(m.steps), st)}
}

// sameKey reports whether a path's name names key: equal with ASCII
// letters in any case. A key that differs from the name in the case of a
// letter outside ASCII is not matched, since errata cannot repeat the
// culture's comparison PowerShell makes there.
func sameKey(key, name string) bool {
	if len(key) != len(name) {
		return false
	}
	for i := range len(key) {
		if lowerASCII(key[i]) != lowerASCII(name[i]) {
			return false
		}
	}
	return true
}

// lowerASCII is c lowered when it is an ASCII capital.
func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// text is a scalar's text: its own, or the file's where it is an array
// errata cannot vouch for.
func (f *file) text(n *node) string {
	if n.end > 0 {
		return string(f.data[n.off:n.end])
	}
	return n.text
}

// valueList is the values of a read and how many more it may hold, each
// node of a record counted.
type valueList struct {
	values []wire.Value
	room   int
}

// take counts n more values, refusing past the room.
func (l *valueList) take(n int, path string, line int) error {
	if n > l.room {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit", path, line, wire.MaxValues)
	}
	l.room -= n
	return nil
}

// add adds the values of m: its value, or its module records.
func (s spec) add(out *valueList, f *file, m match) error {
	if s.module {
		return addModules(out, f, m)
	}
	if m.n.kind != scalar {
		return f.notAValue(m)
	}
	if err := out.take(1, f.path, f.line(m.n.off)); err != nil {
		return err
	}
	key, text := paths.Text(m.steps), f.text(m.n)
	out.values = append(out.values, wire.Value{Text: &text, File: f.path, Line: f.line(m.n.off), NotLiteral: !m.n.literal, Key: &key})
	return nil
}

// notAValue is the error of a path that selects an array or a hashtable
// where the entry reads single values.
func (f *file) notAValue(m match) error {
	what, of := "an array", "items"
	if m.n.kind == table {
		what, of = "a hashtable", "values"
	}
	return fmt.Errorf("%s: %s selects %s at line %d, not a single value; add [*] to take its %s", f.path, paths.Text(m.steps), what, f.line(m.n.off), of)
}
