package pythontool

import (
	"slices"
	"strings"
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
// Each node is at the line it starts on, as errata counts lines.
type node struct {
	shape    shape
	line     int
	text     string
	keys     []string
	field    map[string]*node
	items    []*node
	made     made     // how TOML made a table, which decides what may extend it
	restated bool     // a TOML number Python's str() writes otherwise (tomlRestated)
	kind     tomlKind // a TOML or JSON scalar's type, where the plugin needs it
}

// tomlKind is the type of a TOML or JSON scalar, as far as the plugin tells
// types apart; a JSON number is tomlOther.
type tomlKind uint8

const (
	tomlOther  tomlKind = iota // a float, a JSON number, or a scalar of a syntax without types
	tomlString                 // a string
	tomlBool                   // a boolean
	tomlDate                   // a date, a time or a datetime
	tomlInt                    // an integer
	tomlNull                   // JSON's null
)

// native reports whether n is a TOML boolean, date or time, which tomllib
// reads as a bool or a datetime.
func (n *node) native() bool { return n.kind == tomlBool || n.kind == tomlDate }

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

// lines finds the line of a byte offset from a file's line starts, as
// lineend.Starts gives them.
type lines []int

// of is the line, from 1, that holds offset off.
func (l lines) of(off int) int {
	i, _ := slices.BinarySearch(l, off+1)
	return i
}

// tablePath is a table's dotted name, such as tool.ruff, as its parts.
func tablePath(name string) []string {
	if name == "" {
		return nil
	}
	return strings.Split(name, ".")
}
