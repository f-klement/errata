// Package json is the json extractor: it reads a path in a JSON file, from
// the tree of core.Node the file parses into.
package json

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads a path in a JSON file, File, or in each file Files names, a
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

// Kind is the json kind, which a rule writes under the key json.
var Kind = core.Kind[Spec]{Key: "json", Place: Place, Resolve: Resolve, Describe: Describe, Steps: func(s *Spec) *[]core.Embedded { return &s.Embedded }}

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
	return core.DescribeSteps(check.Description{Label: "json", NotLiteral: core.EmbedsYAML(s.Embedded), Shape: shape, Fields: fields}, s.Embedded)
}

// Build checks s and returns its extractor, which reads the documents
// embedded names with p.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	return core.BuildTree(Kind.Key, core.Tree{Where: s.Where, Path: s.Path, Embedded: s.Embedded, As: s.As, Fields: s.Fields}, core.JSONFormat, Parse, p)
}

// Parse reads one JSON value into a tree. encoding/json's Decoder.Token
// gives the tokens and InputOffset the byte after each one, which is enough to
// find where every value starts. A number keeps the text the file wrote, so
// 1e3 stays 1e3. An object that repeats a key is an error, since JSON readers
// disagree on which of the two counts. So are a byte that is not UTF-8 and a
// \u escape of half a surrogate pair with no other half: encoding/json reads
// either as U+FFFD, where Python and Node keep U+D800 for "\ud800" and Python
// refuses the byte, so U+FFFD would be a value no reader of the file sees.
func Parse(data []byte) (*core.Node, error) {
	if err := characters(data); err != nil {
		return nil, err
	}
	r := jsonReader{dec: json.NewDecoder(bytes.NewReader(data)), data: data, lines: core.NewLineCursor(data)}
	r.dec.UseNumber()
	root, err := r.value(0)
	if err != nil {
		return nil, err
	}
	if _, err := r.dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("line %d: data after the top-level value", r.lines.At(r.start()))
	}
	return root, nil
}

type jsonReader struct {
	dec   *json.Decoder
	data  []byte
	lines *core.LineCursor // every offset it is asked comes after the one before
}

// start returns the offset of the next token: the decoder's offset after the
// previous token, past the white space and the , or : that separate tokens.
func (r *jsonReader) start() int {
	i := int(r.dec.InputOffset())
	for i < len(r.data) {
		switch r.data[i] {
		case ' ', '\t', '\n', '\r', ',', ':':
			i++
		default:
			return i
		}
	}
	return i
}

// token is the decoder's next token. The file ending before a value is
// complete is an error here, since parseJSON reads only the one value.
func (r *jsonReader) token() (json.Token, error) {
	tok, err := r.dec.Token()
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errors.New("the file ends before the JSON value is complete")
	}
	return tok, err
}

func (r *jsonReader) value(depth int) (*core.Node, error) {
	line := r.lines.At(r.start())
	if depth > core.MaxDepth {
		return nil, core.TooDeep(line)
	}
	tok, err := r.token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			return r.object(line, depth)
		}
		return r.array(line, depth)
	case string:
		return &core.Node{Text: t, Line: line}, nil
	case json.Number:
		return &core.Node{Type: core.TypeNumber, Text: string(t), Line: line}, nil
	case bool:
		return &core.Node{Type: core.TypeBool, Text: strconv.FormatBool(t), Line: line}, nil
	default: // nil, the JSON null
		return &core.Node{Type: core.TypeNull, Text: "null", Line: line}, nil
	}
}

func (r *jsonReader) object(line, depth int) (*core.Node, error) {
	n := core.NewMapping(line)
	for r.dec.More() {
		keyLine := r.lines.At(r.start())
		tok, err := r.token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string) // Token returns only a string in key position
		if _, dup := n.Field[key]; dup {
			return nil, fmt.Errorf("line %d: key %s is repeated", keyLine, core.Quote(key))
		}
		v, err := r.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Set(key, v)
	}
	_, err := r.token() // the closing }
	return n, err
}

func (r *jsonReader) array(line, depth int) (*core.Node, error) {
	n := &core.Node{Shape: core.Sequence, Line: line}
	for r.dec.More() {
		v, err := r.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, v)
	}
	_, err := r.token() // the closing ]
	return n, err
}

// characters refuses data that is not UTF-8, or that holds a \u escape of a
// lone surrogate, naming the line of the first.
func characters(data []byte) error {
	reason, at := core.NotUTF8, invalidAt(data)
	if at < 0 {
		reason, at = core.LoneHalf, loneSurrogate(data)
	}
	if at < 0 {
		return nil
	}
	return fmt.Errorf("line %d: %s", core.NewLineCursor(data).At(at), reason)
}

// invalidAt is the offset of the first byte of data that is not UTF-8, or
// -1 when it is all UTF-8.
func invalidAt(data []byte) int {
	if utf8.Valid(data) {
		return -1
	}
	for i := 0; i < len(data); {
		c, size := utf8.DecodeRune(data[i:])
		if c == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

// loneSurrogate is the offset of the first \u escape in text of a surrogate
// that is not a high half followed at once by a \u escape of a low half, or
// -1 when there is none. A backslash appears in valid JSON only inside a
// string, where it starts an escape, so text is read escape by escape; text
// that is not JSON is the parser's to refuse.
func loneSurrogate(text []byte) int {
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		at, lone := i, false
		if i, lone = pastEscape(text, i); lone {
			return at
		}
	}
	return -1
}

// pastEscape reads the escape that the backslash at text[i] starts. It
// returns the offset of the escape's last byte, and whether the escape is a
// surrogate that no other half pairs with: a low half, or a high half that
// no \u escape of a low half follows at once.
func pastEscape(text []byte, i int) (int, bool) {
	u, ok := escapeAt(text, i)
	switch {
	case !ok:
		return i + 1, false // past the escaped byte, which may be a backslash
	case 0xDC00 <= u && u <= 0xDFFF:
		return i + 5, true
	case u < 0xD800 || u > 0xDBFF:
		return i + 5, false
	}
	low, ok := escapeAt(text, i+6)
	return i + 11, !ok || low < 0xDC00 || low > 0xDFFF
}

// escapeAt is the code unit of the \uXXXX escape at text[i], and false when
// no such escape starts there.
func escapeAt(text []byte, i int) (uint64, bool) {
	if i+6 > len(text) || text[i] != '\\' || text[i+1] != 'u' {
		return 0, false
	}
	u, err := strconv.ParseUint(string(text[i+2:i+6]), 16, 32)
	return u, err == nil
}
