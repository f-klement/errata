package gradle

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// tnode is a node of a TOML file: a table, with its keys in the order
// written, or a value, a string's content in str or another value's text
// as the file writes it in text, at the line it starts on.
type tnode struct {
	keys  []string
	field map[string]*tnode
	str   *string
	text  string
	line  int
	// dotted is a table made by a dotted key, which only another dotted
	// key may extend; table is a table at all.
	dotted, table bool
}

// get is the node at key in t, nil for none or a t that is no table.
func (t *tnode) get(key string) *tnode { return t.field[key] }

// newTable is an empty table at line.
func newTable(line int, dotted bool) *tnode {
	return &tnode{field: map[string]*tnode{}, line: line, table: true, dotted: dotted}
}

// set adds child at key in t.
func (t *tnode) set(key string, child *tnode) {
	t.keys = append(t.keys, key)
	t.field[key] = child
}

// parseTOML reads a TOML file into a tree with go-toml's unstable parser,
// which gives each value's offset, and refuses a key or a table defined
// twice, which TOML refuses and so Gradle's tomlj with it. An array of
// tables is refused too: no table of a catalog holds one.
func parseTOML(data []byte) (*tnode, error) {
	b := &tomlBuilder{data: data, starts: lineend.Starts(data), root: newTable(1, false)}
	b.table = b.root
	var p unstable.Parser
	p.Reset(data)
	for p.NextExpression() {
		if err := b.expression(p.Expression()); err != nil {
			return nil, err
		}
	}
	if err := p.Error(); err != nil {
		return nil, b.parseError(err)
	}
	return b.root, nil
}

type tomlBuilder struct {
	data   []byte
	starts []int
	root   *tnode
	table  *tnode // the table the last header opened
}

// at is the line that holds byte off.
func (b *tomlBuilder) at(off int) int {
	n, _ := slices.BinarySearch(b.starts, min(off, len(b.data))+1)
	return n
}

func (b *tomlBuilder) line(n *unstable.Node) int { return b.at(int(n.Raw.Offset)) }

// parseError names the line of a syntax error, from the bytes go-toml's
// ParserError marks with Highlight, a slice of the input.
func (b *tomlBuilder) parseError(err error) error {
	var perr *unstable.ParserError
	if !errors.As(err, &perr) || perr.Highlight == nil {
		return err
	}
	off := min(max(cap(b.data)-cap(perr.Highlight), 0), len(b.data))
	return fmt.Errorf("line %d: %w", b.at(off), err)
}

func (b *tomlBuilder) expression(e *unstable.Node) error {
	switch e.Kind {
	case unstable.Table:
		return b.header(e.Key())
	case unstable.ArrayTable:
		k := e.Key()
		k.Next()
		return fmt.Errorf("line %d: an array of tables, which no table of a version catalog holds", b.line(k.Node()))
	case unstable.KeyValue:
		return b.keyValue(b.table, e)
	default:
		return nil
	}
}

// header walks a [table] header from the root and makes its table the
// current one, refusing a table defined before.
func (b *tomlBuilder) header(keys unstable.Iterator) error {
	t := b.root
	for keys.Next() {
		k := keys.Node()
		key, line := string(k.Data), b.line(k)
		child := t.field[key]
		switch {
		case child == nil:
			child = newTable(line, false)
			t.set(key, child)
		case !child.table || child.dotted || keys.IsLast():
			return fmt.Errorf("line %d: %s is already defined", line, strconv.Quote(key))
		}
		t = child
	}
	b.table = t
	return nil
}

// keyValue sets a possibly dotted key = value in table t. A dotted key
// extends only a table another dotted key made.
func (b *tomlBuilder) keyValue(t *tnode, kv *unstable.Node) error {
	keys := kv.Key()
	for keys.Next() {
		k := keys.Node()
		key, line := string(k.Data), b.line(k)
		child := t.field[key]
		switch {
		case child != nil && (keys.IsLast() || !child.dotted):
			return fmt.Errorf("line %d: %s is already defined", line, strconv.Quote(key))
		case keys.IsLast():
			v, err := b.value(kv.Value(), line)
			if err != nil {
				return err
			}
			t.set(key, v)
		case child == nil:
			child = newTable(line, true)
			t.set(key, child)
		}
		t = child
	}
	return nil
}

// value converts a value node at the line of its key: an inline table, or
// any other value as its text, a string's content in str.
func (b *tomlBuilder) value(v *unstable.Node, line int) (*tnode, error) {
	switch v.Kind {
	case unstable.InlineTable:
		t := newTable(line, false)
		for it := v.Children(); it.Next(); {
			if err := b.keyValue(t, it.Node()); err != nil {
				return nil, err
			}
		}
		t.dotted = false
		return t, nil
	case unstable.String:
		s := string(v.Data)
		return &tnode{str: &s, text: s, line: line}, nil
	default:
		return &tnode{text: string(v.Data), line: line}, nil
	}
}
