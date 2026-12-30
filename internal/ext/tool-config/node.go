package toolconfig

import (
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

// shape is what a node of a parsed file holds.
type shape uint8

const (
	scalar shape = iota
	list
	table
)

// node is a parsed file, or a part of one, as every syntax the plugin reads
// gives it: a table of keys in the file's order, a list, or a scalar's text.
// Each node is at the line it starts on, as errata counts lines, and keeps
// the file it came from, which a merge of several files needs.
type node struct {
	shape shape
	line  int
	file  string
	text  string
	keys  []string
	field map[string]*node
	items []*node
	// computed marks a scalar whose text is not the value the tool reads:
	// one its parser turns into another value, such as YAML's 0x10, or one
	// the tool expands, such as PHPStan's %rootDir%.
	computed bool
	// null marks a scalar the file writes as null, ~ or nothing.
	null bool
	// made is how TOML made a table, which decides what may extend it.
	made made
	// kind is a TOML scalar's type, which Cargo checks; Invalid, the zero
	// kind, for a table, a list and every other syntax.
	kind unstable.Kind
}

func newTable(line int) *node { return &node{shape: table, line: line, field: map[string]*node{}} }

// set sets key in t to v, keeping the order keys are first set in.
func (t *node) set(key string, v *node) {
	if _, ok := t.field[key]; !ok {
		t.keys = append(t.keys, key)
	}
	t.field[key] = v
}

// at is the node at path below t, nil when a part is missing or a node on
// the way is not a table.
func (t *node) at(path ...string) *node {
	for _, p := range path {
		if t == nil || t.shape != table {
			return nil
		}
		t = t.field[p]
	}
	return t
}

// stamp sets file on n and every node below it.
func (n *node) stamp(file string) {
	n.file = file
	for _, c := range n.items {
		c.stamp(file)
	}
	for _, k := range n.keys {
		n.field[k].stamp(file)
	}
}

// lists is how a merge of two files treats a list both set.
type lists uint8

const (
	listsReplace lists = iota // the later file's list replaces the earlier's
	listsJoin                 // the earlier file's items, then the later's
)

// merge is over laid on base, as the tools that layer configuration files
// merge them: two tables merge key by key, two lists as how says, and any
// other pair takes over's node. Neither argument changes; the result
// shares their nodes.
func merge(base, over *node, how lists) *node {
	switch {
	case base == nil:
		return over
	case base.shape == table && over.shape == table:
		return mergeTables(base, over, how)
	case base.shape == list && over.shape == list && how == listsJoin:
		out := &node{shape: list, line: over.line, file: over.file}
		out.items = append(slices.Clone(base.items), over.items...)
		return out
	default:
		return over
	}
}

// mergeTables is merge of two tables: base's keys, each merged with over's
// node for it, then the keys over alone sets.
func mergeTables(base, over *node, how lists) *node {
	out := newTable(over.line)
	out.file = over.file
	for _, k := range base.keys {
		out.set(k, base.field[k])
	}
	for _, k := range over.keys {
		out.set(k, merge(out.field[k], over.field[k], how))
	}
	return out
}

// lines finds the line of a byte offset from a file's line starts, as
// lineend.Starts gives them.
type lines []int

// of is the line, from 1, that holds offset off.
func (l lines) of(off int) int {
	i, _ := slices.BinarySearch(l, off+1)
	return i
}

// splitDots splits a key at its dots, a part written in quotes, '...' or
// "...", keeping its dots: target.'cfg(unix)'.rustflags is three parts.
// ok is false for a quote that never closes, or a part that is empty.
func splitDots(key string) ([]string, bool) {
	var parts []string
	for key != "" {
		part, rest, ok := nextPart(key)
		if !ok || part == "" {
			return nil, false
		}
		parts = append(parts, part)
		key = rest
	}
	return parts, len(parts) > 0
}

// nextPart is the first part of key and the rest after its dot. ok is false
// for a quote that never closes or is not followed by a dot, and for a key
// that ends in a dot.
func nextPart(key string) (part, rest string, ok bool) {
	if q := key[0]; q == '\'' || q == '"' {
		end := strings.IndexByte(key[1:], q)
		if end < 0 {
			return "", "", false
		}
		part, rest = key[1:end+1], key[end+2:]
		if rest != "" && rest[0] != '.' {
			return "", "", false
		}
	} else {
		i := strings.IndexByte(key, '.')
		if i < 0 {
			i = len(key)
		}
		part, rest = key[:i], key[i:]
	}
	if rest == "" {
		return part, "", true
	}
	rest = rest[1:]
	return part, rest, rest != ""
}
