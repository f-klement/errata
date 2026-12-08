package pythontool

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// made is how a TOML table or array of tables was made, which decides what
// may extend it, as TOML 1.0 says and Python's tomllib, which every one of
// the tools reads TOML with, enforces. A node made by none is a value.
type made uint8

const (
	madeValue    made = iota
	madeImplicit      // named only as a parent in a header, as a is by [a.b]
	madeHeader        // defined by its own header
	madeDotted        // made by a dotted key, as a is by a.b = 1
	madeArray         // an array of tables
)

func (m made) String() string {
	switch m {
	case madeImplicit, madeHeader:
		return "a table"
	case madeDotted:
		return "a table by a dotted key"
	case madeArray:
		return "an array of tables"
	default:
		return "a value"
	}
}

// parseTOML reads a TOML file into a tree, with go-toml's unstable parser,
// which gives each value's byte range, the way internal/extract/toml does:
// a key belongs to the last table header above it, and the builder refuses
// what tomllib refuses past the syntax, a key or a table defined twice and
// a number or a date out of range. go-toml's parser refuses nesting past
// 10000 arrays and inline tables before it can overflow its stack. Every
// scalar keeps the text the file wrote, a string its content with its
// escapes resolved.
func parseTOML(data []byte) (*node, error) {
	b := &tomlBuilder{lines: lineend.Starts(data), root: newTable(1), size: cap(data)}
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
	lines lines
	size  int // the capacity of the input, against which Highlight is found
	root  *node
	table *node // the table the last header opened
}

// parseError names the line of a syntax error, from the bytes go-toml's
// ParserError marks with Highlight, a slice of the input.
func (b *tomlBuilder) parseError(err error) error {
	var perr *unstable.ParserError
	if !errors.As(err, &perr) || perr.Highlight == nil {
		return err
	}
	off := min(max(b.size-cap(perr.Highlight), 0), b.size)
	return fmt.Errorf("line %d: %w", b.lines.of(off), err)
}

func (b *tomlBuilder) line(n *unstable.Node) int { return b.lines.of(int(n.Raw.Offset)) }

func (b *tomlBuilder) expression(e *unstable.Node) error {
	switch e.Kind {
	case unstable.Table, unstable.ArrayTable:
		return b.header(e.Key(), e.Kind == unstable.ArrayTable)
	case unstable.KeyValue:
		return b.keyValue(b.table, e)
	default:
		return nil
	}
}

// header walks a [table] or [[array table]] header from the root and makes
// its table the current one. A key that names an array of tables continues
// in its last table, as TOML says.
func (b *tomlBuilder) header(keys unstable.Iterator, array bool) error {
	t := b.root
	for keys.Next() {
		k := keys.Node()
		name, line := string(k.Data), b.line(k)
		if keys.IsLast() && array {
			return b.arrayTable(t, name, line)
		}
		var err error
		if t, err = headerKey(t, name, line, keys.IsLast()); err != nil {
			return err
		}
	}
	b.table = t
	return nil
}

// headerKey is the table the key name of a [table] header names in t: made
// when there is none, the header's own when last, else implicit. It refuses
// a table defined before, by a header or as a value, and goes on in the
// last table of an array of tables.
func headerKey(t *node, name string, line int, last bool) (*node, error) {
	child := t.field[name]
	if child == nil {
		child = newTable(line)
		child.made = madeImplicit
		if last {
			child.made = madeHeader
		}
		t.set(name, child)
		return child, nil
	}
	switch {
	case last && child.made == madeImplicit:
		child.made = madeHeader
	case last || child.made == madeValue:
		return nil, fmt.Errorf("line %d: %s is already defined, as %s", line, strconv.Quote(name), child.made)
	case child.made == madeArray:
		return child.items[len(child.items)-1], nil
	}
	return child, nil
}

// arrayTable adds a table to the array of tables name in t, or makes the
// array, and makes the new table the current one.
func (b *tomlBuilder) arrayTable(t *node, name string, line int) error {
	array := t.field[name]
	switch {
	case array == nil:
		array = &node{shape: list, line: line, made: madeArray}
		t.set(name, array)
	case array.made != madeArray:
		return fmt.Errorf("line %d: %s is already defined, as %s", line, strconv.Quote(name), array.made)
	}
	b.table = newTable(line)
	array.items = append(array.items, b.table)
	return nil
}

// keyValue sets a possibly dotted key = value in table t. A dotted key
// extends only a table another dotted key made.
func (b *tomlBuilder) keyValue(t *node, kv *unstable.Node) error {
	keys := kv.Key()
	for keys.Next() {
		k := keys.Node()
		name, line := string(k.Data), b.line(k)
		child := t.field[name]
		switch {
		case child != nil && (keys.IsLast() || child.made != madeDotted):
			return fmt.Errorf("line %d: %s is already defined, as %s", line, strconv.Quote(name), child.made)
		case keys.IsLast():
			v, err := b.value(kv.Value(), line)
			if err != nil {
				return err
			}
			t.set(name, v)
		case child == nil:
			child = newTable(line)
			child.made = madeDotted
			t.set(name, child)
		}
		t = child
	}
	return nil
}

// value converts a value node. An array has no byte range of its own, so
// it takes keyLine, the line of the key it is assigned to.
func (b *tomlBuilder) value(v *unstable.Node, keyLine int) (*node, error) {
	switch v.Kind {
	case unstable.Array:
		n := &node{shape: list, line: keyLine}
		for it := v.Children(); it.Next(); {
			item, err := b.value(it.Node(), keyLine)
			if err != nil {
				return nil, err
			}
			n.items = append(n.items, item)
		}
		return n, nil
	case unstable.InlineTable:
		n := newTable(b.line(v))
		for it := v.Children(); it.Next(); {
			if err := b.keyValue(n, it.Node()); err != nil {
				return nil, err
			}
		}
		return n, nil
	default:
		return b.scalar(v)
	}
}

// scalar converts a scalar, refused when tomllib would refuse it.
func (b *tomlBuilder) scalar(v *unstable.Node) (*node, error) {
	if err := checkScalar(v.Kind, string(v.Data)); err != nil {
		return nil, fmt.Errorf("line %d: %s is not a valid %s: %w", b.line(v), strconv.Quote(string(v.Data)), v.Kind, err)
	}
	return &node{shape: scalar, line: b.line(v), text: string(v.Data), restated: tomlRestated(v.Kind, string(v.Data)), kind: tomlKindOf(v.Kind)}, nil
}

// tomlKindOf is the tomlKind of a scalar of kind. tomllib reads a boolean
// as a bool and a date or time as a datetime, which str() writes as True
// or as 1979-05-27 07:32:00+00:00, not as the file writes it.
func tomlKindOf(kind unstable.Kind) tomlKind {
	switch kind {
	case unstable.String:
		return tomlString
	case unstable.Bool:
		return tomlBool
	case unstable.LocalDate, unstable.LocalTime, unstable.LocalDateTime, unstable.DateTime:
		return tomlDate
	case unstable.Integer:
		return tomlInt
	default:
		return tomlOther
	}
}

// tomlRestated reports whether Python's str() writes a TOML number s
// otherwise than the file does, as a tool that reads tomllib's value as text
// gets it: every float (3.10 is 3.1), and an integer not written in plain
// decimal (1_00, 0x64 and +100 are 100). s is a number checkScalar passed.
func tomlRestated(kind unstable.Kind, s string) bool {
	switch kind {
	case unstable.Float:
		return true
	case unstable.Integer:
		v, _ := tomlInteger(s)
		return strconv.FormatInt(v, 10) != s
	default:
		return false
	}
}

var errRange = errors.New("it does not fit in 64 bits")

// checkScalar refuses a number or a date that tomllib refuses. go-toml's
// parser checks the syntax of a number but only finds where a date ends:
// an integer past 64 bits, which tomllib reads but no tool takes as a
// setting, a float out of range, and a date or a time that is malformed
// or does not exist are refused here.
func checkScalar(kind unstable.Kind, s string) error {
	switch kind {
	case unstable.Integer:
		return checkInteger(s)
	case unstable.Float:
		return checkFloat(s)
	case unstable.LocalDate, unstable.LocalTime, unstable.LocalDateTime, unstable.DateTime:
		return checkDate(s)
	default: // a string or a bool, which the parser has read whole
		return nil
	}
}

func checkInteger(s string) error {
	if _, err := tomlInteger(s); err != nil {
		return errRange
	}
	return nil
}

// tomlInteger is the value of a TOML integer s, whose syntax the parser
// has checked.
func tomlInteger(s string) (int64, error) {
	s = strings.ReplaceAll(s, "_", "")
	base := 10
	if len(s) > 2 && s[0] == '0' {
		base = map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]]
		s = s[2:]
	}
	return strconv.ParseInt(s, base, 64)
}

func checkFloat(s string) error {
	if t := strings.TrimLeft(s, "+-"); t == "inf" || t == "nan" {
		return nil
	}
	if _, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64); err != nil {
		return errRange
	}
	return nil
}

// dateLayouts are the forms of a TOML date, time and datetime, with the T
// between date and time that checkDate writes for a space.
var dateLayouts = []string{"2006-01-02", "15:04:05.999999999", "2006-01-02T15:04:05.999999999", time.RFC3339Nano}

// checkDate refuses a date or a time that does not exist, such as
// 2026-02-30 or 25:00:00, which go-toml's parser leaves to the decode. It
// parses in UTC: time.Parse looks an offset such as +02:00 up in
// time.Local, which reads $TZ and opens /etc/localtime, and the plugin
// opens no file.
func checkDate(s string) error {
	s = strings.ToUpper(s) // a t or a z reads as T or Z
	if len(s) > 10 && s[10] == ' ' {
		s = s[:10] + "T" + s[11:]
	}
	for _, layout := range dateLayouts {
		if _, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return nil
		}
	}
	return errors.New("no such date or time")
}
