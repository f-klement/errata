package cmake

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// maxJSONDepth is how deep the objects and arrays of a presets file may
// nest before the plugin refuses it, so a hostile file cannot overflow the
// parser's stack. A real one nests four or five levels.
const maxJSONDepth = 64

// jnode is a JSON value of a presets file, with the line it starts on: a
// string, a literal (a number, true, false or null, as the file wrote
// it), an object with its keys in order, or an array.
type jnode struct {
	line  int
	kind  byte // 's' string, 'l' literal, 'o' object, 'a' array
	text  string
	keys  []string
	vals  []*jnode
	items []*jnode
}

// member is the value of key in n, nil when n is no object or holds no key.
func (n *jnode) member(key string) *jnode {
	if n == nil || n.kind != 'o' {
		return nil
	}
	for i, k := range n.keys {
		if k == key {
			return n.vals[i]
		}
	}
	return nil
}

// parseJSON reads data as JSON, token by token with encoding/json, so each
// value keeps the line it starts on, as the openapi plugin's reader does.
// It refuses what JSON does not allow, which CMake's reader, jsoncpp with
// its defaults, takes: a comment, text after the value. It refuses a key
// written twice in one object too, which jsoncpp keeps the last of without
// a word. So a file it reads is read as CMake reads it.
func parseJSON(data []byte) (*jnode, error) {
	if !json.Valid(data) {
		var v any
		err := json.Unmarshal(data, &v)
		if se := (*json.SyntaxError)(nil); errors.As(err, &se) {
			return nil, fmt.Errorf("line %d: the file is not JSON: %s", lineend.Line(data, int(se.Offset)), se.Error())
		}
		return nil, fmt.Errorf("the file is not JSON: %w", err)
	}
	p := &jparser{data: data, dec: json.NewDecoder(bytes.NewReader(data)), starts: lineend.Starts(data)}
	p.dec.UseNumber()
	return p.value(0)
}

// jparser reads a JSON file that json.Valid holds JSON into a tree. starts
// are the offsets the file's lines start at, and line the line of the
// last token, from which the next token's line is counted on: the
// offsets only grow, so the file's lines are counted once, not once for
// each token from the file's start, which made a file of 65,536 cache
// variables take 17.7 s.
type jparser struct {
	data   []byte
	dec    *json.Decoder
	starts []int
	line   int
}

// next is the next token and the line it starts on: the first byte past
// the last token that is no white space, comma or colon.
func (p *jparser) next() (json.Token, int, error) {
	off := int(p.dec.InputOffset())
	for off < len(p.data) && strings.IndexByte(" \t\r\n,:", p.data[off]) >= 0 {
		off++
	}
	for p.line+1 < len(p.starts) && p.starts[p.line+1] <= off {
		p.line++
	}
	tok, err := p.dec.Token()
	return tok, p.line + 1, err
}

// value reads the value whose first token is next, at depth.
func (p *jparser) value(depth int) (*jnode, error) {
	tok, line, err := p.next()
	if err != nil {
		return nil, fmt.Errorf("line %d: %w", line, err)
	}
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("line %d: nested more than %d levels deep, the limit", line, maxJSONDepth)
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			return p.object(line, depth)
		}
		return p.array(line, depth)
	case string:
		return &jnode{line: line, kind: 's', text: t}, nil
	case json.Number:
		return &jnode{line: line, kind: 'l', text: string(t)}, nil
	case bool:
		return &jnode{line: line, kind: 'l', text: strconv.FormatBool(t)}, nil
	}
	return &jnode{line: line, kind: 'l', text: "null"}, nil
}

// object reads the members of an object that starts at line, refusing a
// key it repeats, which it finds in a set of the keys so far.
func (p *jparser) object(line, depth int) (*jnode, error) {
	n := &jnode{line: line, kind: 'o'}
	seen := map[string]bool{}
	for p.dec.More() {
		k, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		if seen[k.text] {
			return nil, fmt.Errorf("line %d: the key %s is written twice in one object, and CMake keeps the last without a word", k.line, strconv.Quote(k.text))
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.keys, n.vals = append(n.keys, k.text), append(n.vals, v)
		seen[k.text] = true
	}
	_, _, err := p.next()
	return n, err
}

// array reads the items of an array that starts at line.
func (p *jparser) array(line, depth int) (*jnode, error) {
	n := &jnode{line: line, kind: 'a'}
	for p.dec.More() {
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, v)
	}
	_, _, err := p.next()
	return n, err
}
