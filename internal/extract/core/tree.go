package core

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Shape is what a node holds: one scalar, a mapping from keys to nodes, or a
// sequence of nodes. It is a byte, so that Node keeps room for KeyLine.
type Shape uint8

// The shapes of a node.
const (
	Scalar Shape = iota
	Mapping
	Sequence
)

// String names a container shape in a message.
func (s Shape) String() string {
	if s == Mapping {
		return "a mapping"
	}
	return "a sequence"
}

// ScalarType is what a scalar is, as its file's format types it, which a
// filter compares by. A YAML timestamp, a !!binary, a scalar of a tag
// errata does not know and a TOML date or time are strings of the text the
// file wrote; Form tells a date, a time and binary data apart.
type ScalarType uint8

// The types of a scalar.
const (
	TypeString ScalarType = iota
	TypeNumber
	TypeBool
	TypeNull
)

// Form is what a string scalar's text is, where the file's format types
// it apart from text: a YAML timestamp or a TOML date or time, or a YAML
// !!binary. A filter compares each as the string the file wrote, while an
// embedded step reads a document only in a string of FormText, as it
// reads none in a number. One form is a number's: FormClojure.
type Form uint8

// The forms of a scalar.
const (
	FormText Form = iota
	FormDateTime
	FormBinary
	// FormClojure is a number, not a string: one an EDN reader wrote as
	// EDN writes it, 42N and 1.50M among them, which a filter compares as
	// Clojure's = and == do (clojureEquals). Every other number is
	// FormText, and reads as numberOf reads it, a suffix as no number.
	FormClojure
)

// Node is one value of a parsed YAML, JSON or TOML file. All three formats
// are read into this tree, so one path evaluator serves them.
type Node struct {
	Shape Shape
	Type  ScalarType
	// Form is a string scalar's Form, FormClojure for a number an EDN
	// reader marks, and FormText for any other node. It
	// sits in a byte the alignment of Block leaves free.
	Form Form
	// NotLiteral marks a node the file only computes, such as a call or
	// an expression in a file the literal reader reads: its Text is what
	// the file wrote, and the value it makes is check.Value.NotLiteral. A
	// filter refuses to compare it. A mapping or a sequence is marked when
	// what it holds is not the file's, such as one under a YAML tag errata
	// does not know: a path that steps into it and selects nothing there
	// refuses (missed), since an empty selection would be a value too. It
	// sits in the byte after Form.
	NotLiteral bool
	// Block is the line of the | of a YAML literal block scalar whose lines
	// are the file's lines from the line after it on, so line k of a
	// document the string holds is line Block+k of the file; 0 for any
	// other node. It is not always Line, which is where an anchor or a tag
	// written on the line above the | stands. The yaml reader sets it on a
	// scalar written with |, unless it holds an LS or a PS, which yaml.v3
	// breaks the file's lines on and keeps in the text. An int32 sits beside
	// Type in the space Text's alignment leaves, so the node is no larger.
	Block int32
	// KeyLine is the line of the key the value stands under, counted from
	// 1, where Line is the line the value starts on: for a mapping written
	// below its key they differ. The yaml reader sets it on every value of
	// a mapping, and an alias keeps its anchor's, as it keeps its Line. It
	// is 0 for a document, an item, a key, and every node of a JSON or TOML
	// file, whose readers leave it unset. Shape, Type, Form, Block and KeyLine
	// fit in the 16 bytes before Text, so the node stays 128 bytes.
	KeyLine int32
	Text    string // the scalar's string form
	Line    int    // where the value starts, counted from 1
	Keys    []string
	Field   map[string]*Node
	Vals    []*Node // field's values in the order of keys
	Items   []*Node
	num     *number // a number scalar's value, once a filter has compared it
}

// LineOfKey is the line of the key n stands under, KeyLine, or the line n
// starts on when it has none, as a node of JSON or TOML, an item or a
// document does.
func (n *Node) LineOfKey() int {
	if n.KeyLine > 0 {
		return int(n.KeyLine)
	}
	return n.Line
}

// number is the value of a number scalar, and whether it has one.
type number struct {
	d     decimal
	ok    bool
	class numClass // for a number of FormClojure, its class and double
	f     float64
}

// NewMapping is an empty mapping that starts at line.
func NewMapping(line int) *Node {
	return &Node{Shape: Mapping, Line: line, Field: map[string]*Node{}}
}

// Set adds key to a mapping, keeping the order keys were first written in.
// The readers never set a key twice, since each refuses a repeated key, so
// replacing a value takes a search through the keys.
func (n *Node) Set(key string, v *Node) {
	if _, ok := n.Field[key]; ok {
		n.Vals[slices.Index(n.Keys, key)] = v
	} else {
		n.Keys = append(n.Keys, key)
		n.Vals = append(n.Vals, v)
	}
	n.Field[key] = v
}

// Lines maps a byte offset in a file to its line, from an index of every
// line's start. TOML uses it, since the node limit counts each newline of a
// TOML file as a node; JSON and regex use a lineCursor.
type Lines []int

// LineIndex is the index of the lines of data, which end as lineend says.
func LineIndex(data []byte) Lines {
	return Lines(lineend.Starts(data))
}

// At returns the line, counted from 1, that holds byte offset off.
func (l Lines) At(off int) int {
	return sort.SearchInts(l, off+1)
}

// Values evaluates p on roots and turns the nodes it selects into values. A
// path that selects a mapping or a sequence is an error: its string form says
// nothing a rule can compare, and returning nothing would let allow_empty
// hide a wrong path. So is a path that selects more than maxValues nodes, and
// one whose values hold more bytes in all than the extractor's max_bytes,
// since every value is copied, normalised and quoted downstream. A value is
// mostly a part of the file, so an ordinary file never meets that limit.
// Two things can make the values longer than the file: YAML aliases and
// merge keys, which repeat a value without the file growing, and decoding,
// which can lengthen one: an escape such as YAML's \L, two bytes for a
// character of three, or a byte of invalid UTF-8 that becomes U+FFFD.
func (s Source) Values(p Path, roots ...*Node) ([]check.Value, error) {
	return s.SharedValues(p, &Spent{}, roots...)
}

// SharedValues is Values with the filter work of spent, the work the files
// of a set read before spent: a set's filters share MaxFilterBytes.
func (s Source) SharedValues(p Path, spent *Spent, roots ...*Node) ([]check.Value, error) {
	return s.EmbeddedValues(p, Embedding{}, Reading{}, spent, roots...)
}

// LastLine is the line data ends on, counted from 1 as errata counts a
// file's lines (lineend).
func LastLine(data []byte) int {
	return lineend.Line(data, len(data))
}

// LineOf is the line, counted from 1, that holds byte offset off of data.
func LineOf(data []byte, off int) int { return lineend.Line(data, off) }

// LineStart is the offset where the line that holds off starts.
func LineStart(data []byte, off int) int { return lineend.Start(data, off) }

// NextLine is the offset past the end of the line that holds off, its line
// end included, or len(data) when no line end closes it.
func NextLine(data []byte, off int) int { return lineend.Next(data, off) }

// LineFeeds is data with every line end read as one LF, a CRLF and a lone
// CR alike, so a reader that builds its text from the file keeps the lines
// errata numbers. Data with no CR is data itself.
func LineFeeds(data []byte) []byte { return lineend.Fold(data) }

// values turns the nodes a reading selected into values, each at the line
// of the file its lineMap gives, as Values says. Their bytes are held to
// the reading's limit: the file's max_bytes, or its set's, since a set
// holds all its files' values to max_bytes, not each to the bytes the
// files before it left.
func (r *reading) values(nodes []*Node, at []lineMap) ([]check.Value, error) {
	var total int64
	for i, n := range nodes {
		if n.Shape != Scalar {
			return nil, fmt.Errorf("%s: %s selects %s at line %d, not a scalar; add [*] to take its members", r.File, r.chain, n.Shape, r.line(at[i], n.Line))
		}
		if total += int64(len(n.Text)); total > r.limit {
			return nil, fmt.Errorf("%s: the values the path selects hold more than %d bytes in all, the extractor's max_bytes; aliases can repeat a value and decoding can lengthen one, so narrow the path, or set max_bytes: higher", r.File, r.limit)
		}
	}
	out := make([]check.Value, 0, len(nodes))
	for i, n := range nodes {
		out = append(out, check.Value{Text: n.Text, At: check.Location{File: r.File, Line: r.line(at[i], n.Line)}, NotLiteral: n.NotLiteral})
	}
	return out, nil
}

// LineCursor gives the line of an offset in data by counting the line ends
// (lineend) between it and the offset asked before, so offsets in file order take one
// pass over the file and no memory for each line.
type LineCursor struct {
	data []byte
	off  int // the offset asked before
	line int // its line, counted from 1
}

// NewLineCursor is a cursor at the start of data, on line 1.
func NewLineCursor(data []byte) *LineCursor {
	return &LineCursor{data: data, line: 1}
}

// At returns the line, counted from 1, that holds byte offset off. An
// offset before the one asked before counts back.
func (c *LineCursor) At(off int) int {
	if off >= c.off {
		c.line += lineend.Count(c.data, c.off, off)
	} else {
		c.line -= lineend.Count(c.data, off, c.off)
	}
	c.off = off
	return c.line
}

// newline is a line break, as bytes.Count takes it.
var newline = []byte("\n")

// treeExtractor reads a path in a JSON or TOML file.
type treeExtractor struct {
	Source
	path     Path
	embedded Embedding
	format   *Format
	parse    func([]byte) (*Node, error)
	maps     bool
	fields   []Field
}

// Tree is what a JSON or TOML spec says of where it reads: its file or its
// files with its max_bytes (Where), its path and its embedded steps, and
// what it hands over: each scalar, with As map each mapping whole, or with
// As record a record of Fields for each node.
type Tree struct {
	Where
	Path     string
	Embedded []Embedded
	As       string
	Fields   map[string]string
}

// BuildTree checks t, the spec of a JSON or TOML extractor of kind, and
// returns its extractor: one that refuses a file denser than f allows, then
// parses it with parse, evaluates the path on the tree and reads each
// embedded step, in the format it names, with parsers, for the file or for
// each of the files (BuildOneOrSet).
func BuildTree(kind string, t Tree, f *Format, parse func([]byte) (*Node, error), parsers Parsers) (check.Extractor, error) {
	return BuildOneOrSet(kind, t.Where, func(src Source, _ bool) (FileReader, error) {
		parsed, err := CheckPath(kind, t.Path)
		if err != nil {
			return nil, err
		}
		embedded, err := CheckEmbedded(kind, t.Embedded, t.As, parsers)
		if err != nil {
			return nil, err
		}
		maps, err := CheckAs(kind, t.As)
		if err != nil {
			return nil, err
		}
		fields, err := CheckFields(kind, t.As, t.Fields)
		if err != nil {
			return nil, err
		}
		return treeExtractor{Source: src, path: parsed, embedded: embedded, format: f, parse: parse, maps: maps, fields: fields}, nil
	})
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e treeExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract reads the file under root and returns every scalar its path selects.
func (e treeExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return ExtractOne(ctx, root, e.Source, e)
}

// FromData returns the values in data, the bytes of the file, as Extract
// does once it has read them.
func (e treeExtractor) FromData(data []byte) ([]check.Value, error) {
	return e.FromShared(data, &Spent{})
}

// FromShared is FromData with the filter work the files of a set read
// before it have spent.
func (e treeExtractor) FromShared(data []byte, spent *Spent) ([]check.Value, error) {
	if err := e.CheckNodes(data, e.format); err != nil {
		return nil, err
	}
	tree, err := e.parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	vs, err := e.EmbeddedValues(e.path, e.embedded, Reading{Last: LastLine(data), Maps: e.maps, Fields: e.fields}, spent, tree)
	return vs, spent.SharedAliases(err)
}
