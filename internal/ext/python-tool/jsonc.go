package pythontool

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// maxJSONDepth is how deep the objects and arrays of a pyrightconfig.json
// may nest before the plugin refuses it, so a hostile file cannot overflow
// the parser's stack. A real one nests three or four levels.
const maxJSONDepth = 1000

// parseJSONC reads a pyrightconfig.json as pyright parses it, with
// jsonc-parser's parse and allowTrailingComma (_parseJsonConfigFile in
// packages/pyright-internal/src/analyzer/service.ts): JSON with // and
// /* */ comments and a comma allowed after the last member or element. It
// refuses a file jsonc-parser reports an error in, a key written twice in
// one object, which jsonc-parser keeps the last of without a word, and
// nesting past maxJSONDepth. A string is its text with its escapes read, a
// number the text the file wrote.
func parseJSONC(data []byte) (*node, error) {
	if err := checkPythonText(data, false); err != nil {
		return nil, err
	}
	p := &jsoncParser{data: data, lines: lineend.Starts(data)}
	v, err := p.value(0)
	if err == nil {
		switch p.skip(); {
		case p.open:
			err = p.fail("a /* comment is never closed")
		case p.at < len(data):
			err = p.fail("text after the end of the JSON value")
		}
	}
	if err != nil {
		return nil, err
	}
	if v.shape != table {
		return nil, fmt.Errorf("line %d: the file holds no JSON object", v.line)
	}
	return v, nil
}

type jsoncParser struct {
	data   []byte
	at     int
	lines  lines
	open   bool // a /* comment runs to the end of the file
	openAt int  // where it starts
}

// fail is an error at p.at, or at the comment that is never closed when
// there is one, which is the error jsonc-parser reports.
func (p *jsoncParser) fail(what string) error {
	if p.open {
		return fmt.Errorf("line %d: a /* comment is never closed", p.lines.of(p.openAt))
	}
	return fmt.Errorf("line %d: %s", p.lines.of(p.at), what)
}

// skip moves past blanks, line ends and comments.
func (p *jsoncParser) skip() {
	for p.at < len(p.data) {
		switch c := p.data[p.at]; {
		case jsonBlank(c):
			p.at++
		case c == '/' && p.peek(1) == '/':
			p.lineComment()
		case c == '/' && p.peek(1) == '*':
			p.blockComment()
		default:
			return
		}
	}
}

// jsonBlank is whether c is a blank or a line end, which JSON skips.
func jsonBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// lineComment moves to the line end that closes a // comment.
func (p *jsoncParser) lineComment() {
	for p.at < len(p.data) && p.data[p.at] != '\n' && p.data[p.at] != '\r' {
		p.at++
	}
}

// blockComment moves past a /* */ comment, or to the end of a file that
// never closes it, which jsonc-parser reports as an error.
func (p *jsoncParser) blockComment() {
	p.openAt = p.at
	for p.at += 2; p.at < len(p.data); p.at++ {
		if p.data[p.at] == '*' && p.peek(1) == '/' {
			p.at += 2
			return
		}
	}
	p.open = true
}

func (p *jsoncParser) peek(k int) byte {
	if p.at+k < len(p.data) {
		return p.data[p.at+k]
	}
	return 0
}

var (
	jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?`)
	jsonWord   = regexp.MustCompile(`^(true|false|null)`)
	jsonString = regexp.MustCompile(`^"([^"\\]|\\.)*"`)
	// jsonWords are the kinds of jsonWord's matches, which pyright tells
	// apart from a string that writes the same text (pyrightTakes).
	jsonWords = map[string]tomlKind{"true": tomlBool, "false": tomlBool, "null": tomlNull}
)

// value reads the value at p.at, depth levels down.
func (p *jsoncParser) value(depth int) (*node, error) {
	if depth > maxJSONDepth {
		return nil, p.fail(fmt.Sprintf("the objects and arrays nest more than %d deep", maxJSONDepth))
	}
	p.skip()
	switch p.peek(0) {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		line := p.lines.of(p.at)
		text, err := p.str()
		return &node{shape: scalar, line: line, text: text, kind: tomlString}, err
	default:
		return p.literal()
	}
}

// literal reads a number, true, false or null at p.at.
func (p *jsoncParser) literal() (*node, error) {
	line, rest := p.lines.of(p.at), p.data[p.at:]
	m, kind := jsonNumber.Find(rest), tomlOther
	if m == nil {
		m = jsonWord.Find(rest)
		kind = jsonWords[string(m)]
	}
	if m == nil {
		return nil, p.fail("a value is missing or is not JSON")
	}
	p.at += len(m)
	return &node{shape: scalar, line: line, text: string(m), kind: kind}, nil
}

// str reads a string at p.at, with its escapes read as JSON reads them.
func (p *jsoncParser) str() (string, error) {
	m := jsonString.Find(p.data[p.at:])
	var s string
	if m == nil || json.Unmarshal(m, &s) != nil {
		return "", p.fail("a string that is not closed or not JSON")
	}
	p.at += len(m)
	return s, nil
}

// object reads an object at p.at, which may end in a comma.
func (p *jsoncParser) object(depth int) (*node, error) {
	t := newTable(p.lines.of(p.at))
	p.at++
	for {
		if p.skip(); p.peek(0) == '}' {
			p.at++
			return t, nil
		}
		if p.peek(0) != '"' {
			return nil, p.fail("a member's name is missing, or is not a string")
		}
		if err := p.member(t, depth); err != nil {
			return nil, err
		}
		if err := p.comma('}'); err != nil {
			return nil, err
		}
	}
}

// member reads name: value into t.
func (p *jsoncParser) member(t *node, depth int) error {
	name, err := p.str()
	if err != nil {
		return err
	}
	if t.field[name] != nil {
		return p.fail(fmt.Sprintf("the key %s is written twice in one object", strconv.Quote(name)))
	}
	if p.skip(); p.peek(0) != ':' {
		return p.fail("a : is missing after a member's name")
	}
	p.at++
	v, err := p.value(depth + 1)
	if err == nil {
		t.set(name, v)
	}
	return err
}

// comma moves past the comma after an item, or stops before close.
func (p *jsoncParser) comma(close byte) error {
	switch p.skip(); p.peek(0) {
	case ',':
		p.at++
		return nil
	case close:
		return nil
	}
	return p.fail("a , or a " + string(close) + " is missing")
}

// array reads an array at p.at, which may end in a comma.
func (p *jsoncParser) array(depth int) (*node, error) {
	n := &node{shape: list, line: p.lines.of(p.at)}
	p.at++
	for {
		if p.skip(); p.peek(0) == ']' {
			p.at++
			return n, nil
		}
		if p.at >= len(p.data) {
			return nil, errors.New("the file ends inside an array")
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, v)
		if err := p.comma(']'); err != nil {
			return nil, err
		}
	}
}
