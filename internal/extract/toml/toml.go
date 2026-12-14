// Package toml is the toml extractor: it reads a path in a TOML file, from
// the tree of core.Node the file parses into.
package toml

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads a path in a TOML file, File, or in each file Files names, a
// file or a glob (core.Files). Embedded reads a path in the document each
// string the path selects holds, and so on, step by step, as core.Embedded
// says.
type Spec struct {
	core.Where
	Path     string          `json:"path"`
	Embedded []core.Embedded `json:"embedded,omitempty"`
	// As is map to hand assert each mapping the path selects whole, or
	// record to read Fields from each node it selects into one, as
	// core.CheckAs says; "" for each scalar.
	As string `json:"as,omitempty"`
	// Fields names each path read from a selected node into its record,
	// for as: record, as core.CheckFields says.
	Fields map[string]string `json:"fields,omitempty"`
}

// Kind is the toml kind, which a rule writes under the key toml.
var Kind = core.Kind[Spec]{Key: "toml", Place: Place, Resolve: Resolve, Describe: Describe, Steps: func(s *Spec) *[]core.Embedded { return &s.Embedded }}

// Place is s with only what decides where it reads: its where part as
// core.Where.Place writes it.
func Place(s Spec) Spec {
	s.Where = s.Place()
	return s
}

// Resolve is s with its max_bytes written out, and its files, embedded
// steps and fields copied, for errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	s.Embedded, s.Fields = slices.Clone(s.Embedded), maps.Clone(s.Fields)
	return s
}

// Describe is what s's extractor returns: literal values, each flat, a
// mapping or a record as its as key says, but where an embedded step reads
// YAML (core.EmbedsYAML).
func Describe(s Spec) check.Description {
	shape, fields := core.TreeShape(s.As, s.Fields)
	return core.DescribeSteps(check.Description{Label: "toml", NotLiteral: core.EmbedsYAML(s.Embedded), Shape: shape, Fields: fields}, s.Embedded)
}

// Build checks s and returns its extractor, which reads the documents
// embedded names with p.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	return core.BuildTree(Kind.Key, core.Tree{Where: s.Where, Path: s.Path, Embedded: s.Embedded, As: s.As, Fields: s.Fields}, core.TOMLFormat, Parse, p)
}

// Parse reads a TOML file into a tree. go-toml's unstable parser gives
// each value's byte range, which BurntSushi/toml does not expose, and the
// tree is built from its expressions the way TOML scopes them: a key belongs
// to the last table header above it. That parser checks only syntax, and
// decoding the file would check the rest, but the decode's repeated key check
// scans every key and table defined so far for each key it reads. So errata
// never decodes the file: the builder refuses what the decode refuses, a key
// or a table defined twice and a number or a date out of range, with the
// tree's hash maps.
//
// Every scalar keeps the text the file wrote: an integer 0x1F or 1_000, a
// float 1e3 or inf, a datetime 1979-05-27T07:32:00Z. A string is its content
// without quotes and with its escapes resolved.
func Parse(data []byte) (*core.Node, error) {
	b := &tomlBuilder{lines: core.LineIndex(data), root: core.NewMapping(1), size: cap(data), made: map[*core.Node]tomlKind{}}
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

// tomlKind is how a table or an array of tables was made, which decides what
// may extend it, as go-toml's decode decides. A node absent from made is a
// value: a scalar, an array, or an inline table, which nothing extends.
type tomlKind uint8

const (
	tomlValue    tomlKind = iota
	tomlImplicit          // named only as a parent in a header, as a is by [a.b]
	tomlHeader            // defined by its own header
	tomlDotted            // made by a dotted key, as a is by a.b = 1
	tomlArray             // an array of tables
)

func (k tomlKind) String() string {
	switch k {
	case tomlImplicit, tomlHeader:
		return "a table"
	case tomlDotted:
		return "a table by a dotted key"
	case tomlArray:
		return "an array of tables"
	default:
		return "a value"
	}
}

type tomlBuilder struct {
	lines core.Lines
	size  int // the capacity of the input, against which Highlight is found
	root  *core.Node
	table *core.Node // the table the last header opened
	depth int        // the depth of table
	made  map[*core.Node]tomlKind
}

// parseError names the line of a syntax error. go-toml's ParserError marks
// the bytes it is about with Highlight, a slice of the input, but its message
// has no line.
func (b *tomlBuilder) parseError(err error) error {
	var perr *unstable.ParserError
	if !errors.As(err, &perr) {
		return err
	}
	off := b.size - cap(perr.Highlight)
	// A Highlight from another buffer could put off anywhere, so the range
	// is checked. off > b.size cannot hold, since no capacity is negative,
	// and off == b.size only for an empty Highlight at the end of the
	// buffer's capacity, which go-toml v2.4.3 never returns: NextExpression
	// widens an empty Highlight at the end of the input to the last byte.
	// TestGoTOMLWidensAnErrorAtTheEnd pins that, so a go-toml that stops
	// widening fails a test rather than reaching this guard unseen.
	if perr.Highlight == nil || off < 0 || off > b.size {
		return fmt.Errorf("toml: %w", err)
	}
	return fmt.Errorf("toml: line %d: %w", b.lines.At(off), err)
}

func (b *tomlBuilder) line(n *unstable.Node) int {
	return b.lines.At(int(n.Raw.Offset))
}

// add sets key in t to v, made as kind, and returns v.
func (b *tomlBuilder) add(t *core.Node, key string, v *core.Node, kind tomlKind) *core.Node {
	t.Set(key, v)
	b.made[v] = kind
	return v
}

func (b *tomlBuilder) expression(e *unstable.Node) error {
	switch e.Kind {
	case unstable.Table, unstable.ArrayTable:
		return b.header(e.Key(), e.Kind == unstable.ArrayTable)
	case unstable.KeyValue:
		return b.keyValue(b.table, b.depth, e)
	default:
		return nil
	}
}

// header walks a [table] or [[array table]] header from the root and makes
// its table the current one. A key that names an array of tables continues
// in its last table, as TOML says; that table is one level deeper.
func (b *tomlBuilder) header(keys unstable.Iterator, array bool) error {
	t, depth := b.root, 0
	for keys.Next() {
		k := keys.Node()
		name, line := string(k.Data), b.line(k)
		if depth++; depth > core.MaxDepth {
			return core.TooDeep(line)
		}
		if keys.IsLast() && array {
			return b.arrayTable(t, t.Field[name], name, line, depth)
		}
		var err error
		if t, depth, err = b.headerKey(t, name, line, depth, keys.IsLast()); err != nil {
			return err
		}
	}
	b.table, b.depth = t, depth
	return nil
}

// headerKey is the table the key name of a [table] header names in t, at
// depth, and its depth: made when there is none, the header's own when last,
// else implicit. It refuses a table defined before, by a header or as a
// value, and goes on in the last table of an array of tables.
func (b *tomlBuilder) headerKey(t *core.Node, name string, line, depth int, last bool) (*core.Node, int, error) {
	child := t.Field[name]
	if child == nil {
		kind := tomlImplicit
		if last {
			kind = tomlHeader
		}
		return b.add(t, name, core.NewMapping(line), kind), depth, nil
	}
	switch kind := b.made[child]; {
	case last && kind == tomlImplicit:
		b.made[child] = tomlHeader
	case last || kind == tomlValue:
		return nil, 0, fmt.Errorf("line %d: %s is already defined, as %s", line, core.Clip(name), kind)
	case kind == tomlArray:
		return child.Items[len(child.Items)-1], depth + 1, nil
	}
	return child, depth, nil
}

// arrayTable adds a table to the array of tables name in t, or makes the
// array, and makes the new table the current one.
func (b *tomlBuilder) arrayTable(t, array *core.Node, name string, line, depth int) error {
	switch kind := b.made[array]; {
	case array == nil:
		array = b.add(t, name, &core.Node{Shape: core.Sequence, Line: line}, tomlArray)
	case kind != tomlArray:
		return fmt.Errorf("line %d: %s is already defined, as %s", line, core.Clip(name), kind)
	}
	if depth+1 > core.MaxDepth {
		return core.TooDeep(line)
	}
	b.table, b.depth = core.NewMapping(line), depth+1
	array.Items = append(array.Items, b.table)
	return nil
}

// keyValue sets a possibly dotted key = value in table t, at depth. A
// dotted key extends only a table another dotted key made.
func (b *tomlBuilder) keyValue(t *core.Node, depth int, kv *unstable.Node) error {
	keys := kv.Key()
	for keys.Next() {
		k := keys.Node()
		name, line := string(k.Data), b.line(k)
		if depth++; depth > core.MaxDepth {
			return core.TooDeep(line)
		}
		child := t.Field[name]
		switch {
		case child != nil && (keys.IsLast() || b.made[child] != tomlDotted):
			return fmt.Errorf("line %d: %s is already defined, as %s", line, core.Clip(name), b.made[child])
		case keys.IsLast():
			v, err := b.value(kv.Value(), line, depth)
			if err != nil {
				return err
			}
			t.Set(name, v)
		case child == nil:
			child = b.add(t, name, core.NewMapping(line), tomlDotted)
		}
		t = child
	}
	return nil
}

// value converts a value node at depth. An array has no byte range of its
// own, so it takes keyLine, the line of the key it is assigned to.
func (b *tomlBuilder) value(v *unstable.Node, keyLine, depth int) (*core.Node, error) {
	if depth > core.MaxDepth {
		return nil, core.TooDeep(keyLine)
	}
	switch v.Kind {
	case unstable.Array:
		return b.array(v, keyLine, depth)
	case unstable.InlineTable:
		return b.inlineTable(v, depth)
	default:
		return b.scalar(v)
	}
}

// array converts an array at depth, at keyLine, each item one level deeper.
func (b *tomlBuilder) array(v *unstable.Node, keyLine, depth int) (*core.Node, error) {
	n := &core.Node{Shape: core.Sequence, Line: keyLine}
	it := v.Children()
	for it.Next() {
		item, err := b.value(it.Node(), keyLine, depth+1)
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, item)
	}
	return n, nil
}

// inlineTable converts an inline table at depth, each of its key = value
// pairs as one in a table is.
func (b *tomlBuilder) inlineTable(v *unstable.Node, depth int) (*core.Node, error) {
	n := core.NewMapping(b.line(v))
	it := v.Children()
	for it.Next() {
		if err := b.keyValue(n, depth, it.Node()); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// scalar converts a scalar, refused when go-toml's decode would refuse it.
func (b *tomlBuilder) scalar(v *unstable.Node) (*core.Node, error) {
	if err := checkScalar(v.Kind, v.Data); err != nil {
		return nil, fmt.Errorf("line %d: %s is not a valid %s: %w", b.line(v), core.Clip(string(v.Data)), scalarNames[v.Kind], err)
	}
	return &core.Node{Type: tomlTypes[v.Kind], Form: tomlForms[v.Kind], Text: string(v.Data), Line: b.line(v)}, nil
}

// tomlTypes is the type a filter compares a TOML scalar as; a string, a date
// and a time are strings.
var tomlTypes = map[unstable.Kind]core.ScalarType{
	unstable.Integer: core.TypeNumber,
	unstable.Float:   core.TypeNumber,
	unstable.Bool:    core.TypeBool,
}

// tomlForms is the Form of a TOML scalar a filter compares as a string: a
// date or a time; a string is text.
var tomlForms = map[unstable.Kind]core.Form{
	unstable.LocalDate:     core.FormDateTime,
	unstable.LocalTime:     core.FormDateTime,
	unstable.LocalDateTime: core.FormDateTime,
	unstable.DateTime:      core.FormDateTime,
}

var scalarNames = map[unstable.Kind]string{
	unstable.Integer:       "integer",
	unstable.Float:         "float",
	unstable.LocalDate:     "local date",
	unstable.LocalTime:     "local time",
	unstable.LocalDateTime: "local datetime",
	unstable.DateTime:      "datetime",
}

// checkScalar refuses a number or a date that go-toml's decode refuses. Its
// parser checks the syntax of a number but only finds where a date ends, and
// leaves the rest to the decode: an integer outside 64 bits, a float out of
// range, and a date or a time that is malformed or does not exist.
func checkScalar(kind unstable.Kind, b []byte) error {
	switch kind {
	case unstable.Integer:
		return checkInteger(string(b))
	case unstable.Float:
		return checkFloat(string(b))
	case unstable.LocalDate:
		return new(toml.LocalDate).UnmarshalText(b)
	case unstable.LocalTime:
		return new(toml.LocalTime).UnmarshalText(b)
	case unstable.LocalDateTime:
		return new(toml.LocalDateTime).UnmarshalText(b)
	case unstable.DateTime:
		return checkDateTime(b)
	default: // a string or a bool, which the parser has read whole
		return nil
	}
}

var errRange = errors.New("it does not fit in 64 bits")

func checkInteger(s string) error {
	s = strings.ReplaceAll(s, "_", "")
	base := 10
	if len(s) > 2 && s[0] == '0' {
		base = map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]]
		s = s[2:]
	}
	if _, err := strconv.ParseInt(s, base, 64); err != nil {
		return errRange
	}
	return nil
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

// checkDateTime checks a datetime with an offset: a local datetime, then Z
// or an offset of the form +hh:mm. The parser has found a Z, a + or a -
// after the date, so b is at least seven bytes long.
func checkDateTime(b []byte) error {
	if z := b[len(b)-1]; z == 'Z' || z == 'z' {
		return new(toml.LocalDateTime).UnmarshalText(b[:len(b)-1])
	}
	local, offset := b[:len(b)-6], b[len(b)-6:]
	if !validOffset(offset) {
		return errors.New("the offset is not +hh:mm or -hh:mm")
	}
	return new(toml.LocalDateTime).UnmarshalText(local)
}

// validOffset reports whether the six bytes of offset are +hh:mm or -hh:mm,
// with hours to 23 and minutes to 59.
func validOffset(offset []byte) bool {
	hours, okH := twoDigits(offset[1:3])
	minutes, okM := twoDigits(offset[4:6])
	return (offset[0] == '+' || offset[0] == '-') && offset[3] == ':' && okH && okM && hours <= 23 && minutes <= 59
}

func twoDigits(b []byte) (int, bool) {
	ok := '0' <= b[0] && b[0] <= '9' && '0' <= b[1] && b[1] <= '9'
	return int(b[0]-'0')*10 + int(b[1]-'0'), ok
}
