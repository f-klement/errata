package aspnetcore

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// kind is what a JSON value is.
type kind uint8

const (
	kindObject kind = iota
	kindArray
	kindString
	kindNumber
	kindTrue
	kindFalse
	kindNull
)

// node is one JSON value as System.Text.Json's JsonDocument holds it: an
// object's members in the file's order, a name written twice kept twice,
// as JsonDocument keeps them; an array's items; or a scalar's text, a
// string unescaped and a number as the file writes it. line is the line
// the value starts on; commented is set on an object that holds a comment
// anywhere between its braces, which dotnet run refuses in a launch
// profile.
type node struct {
	kind      kind
	text      string
	line      int
	members   []member
	items     []*node
	commented bool
}

// member is one name and value of an object, at the line of its name.
type member struct {
	name  string
	line  int
	value *node
}

// maxDepth is the deepest nesting of objects and arrays JsonDocument
// reads by default (JsonReaderOptions.MaxDepth 0, which is 64): a value
// inside 64 open objects or arrays is read, one inside 65 refused.
const maxDepth = 64

// bom is UTF-8's byte order mark.
const bom = "\xef\xbb\xbf"

// parseJSON reads data as Microsoft.Extensions.Configuration.Json 10.0
// reads a file: a StreamReader, which drops one UTF-8 byte order mark,
// then JsonDocument with comments skipped and trailing commas allowed
// (JsonConfigurationFileParser). JSON's white space is space, tab, LF and
// CR alone; a // comment ends at a LF, a CR, U+2028 or U+2029, as
// Utf8JsonReader ends one; a /* comment that does not close is refused, and
// so is a comment between a name and its colon, a second comma, and a comma
// with nothing before it. A string holds no control character but escaped,
// and an escape \u of a surrogate that does not pair is refused, as
// JsonElement.GetString refuses it. A file that is not UTF-8 is refused,
// where the StreamReader would read each bad byte as U+FFFD, and so is a
// byte order mark of UTF-16 or UTF-32, which it would decode: errata reads
// UTF-8 alone, and a refusal is never a wrong value.
func parseJSON(data []byte) (*node, error) { return parse(data, true) }

// parseLaunch reads data as dotnet run 10.0.404 reads launchSettings.json:
// as parseJSON does, but a trailing comma is refused, as JsonDocument's
// default options refuse one ("The JSON object contains a trailing
// comma").
func parseLaunch(data []byte) (*node, error) { return parse(data, false) }

// parse is parseJSON, which takes a trailing comma when trailing is set.
func parse(data []byte, trailing bool) (*node, error) {
	if err := checkEncoding(data); err != nil {
		return nil, err
	}
	p := &jsonReader{data: data, starts: lineend.Starts(data), trailing: trailing}
	if bytes.HasPrefix(data, []byte(bom)) {
		p.i = len(bom)
	}
	if err := p.space(); err != nil {
		return nil, err
	}
	if p.i == len(data) {
		return nil, p.fail("the file holds no JSON value")
	}
	root, err := p.value(0)
	if err == nil {
		err = p.space()
	}
	if err == nil && p.i < len(data) {
		err = p.fail("%s after the top-level value", p.found())
	}
	return root, err
}

// checkEncoding refuses data that is not UTF-8, or that starts with the
// byte order mark of UTF-16 or UTF-32.
func checkEncoding(data []byte) error {
	for _, mark := range [][]byte{{0xFF, 0xFE}, {0xFE, 0xFF}, {0, 0, 0xFE, 0xFF}} {
		if bytes.HasPrefix(data, mark) {
			return errors.New("the file starts with a byte order mark of UTF-16 or UTF-32; errata reads a configuration file in UTF-8")
		}
	}
	if !utf8.Valid(data) {
		return &lineError{line: lineend.Line(data, invalidAt(data)), msg: "the file is not UTF-8, and errata reads a configuration file in UTF-8"}
	}
	return nil
}

// invalidAt is the offset of the first byte of data that is not UTF-8.
func invalidAt(data []byte) int {
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return len(data)
}

// lineError is a refusal at a line of a file, from 1.
type lineError struct {
	line int
	msg  string
}

func (e *lineError) Error() string { return "line " + strconv.Itoa(e.line) + ": " + e.msg }

type jsonReader struct {
	data     []byte
	i        int
	starts   []int
	trailing bool // a comma may come before a closing bracket
	comments int  // how many comments the reader has skipped
}

// line is the line of the byte at off, from 1, by the line starts.
func (p *jsonReader) line(off int) int {
	i, found := slices.BinarySearch(p.starts, off)
	if found {
		return i + 1
	}
	return i
}

func (p *jsonReader) fail(format string, args ...any) error {
	return &lineError{line: p.line(p.i), msg: fmt.Sprintf(format, args...)}
}

// found names what is at the reader's offset, for a message.
func (p *jsonReader) found() string {
	if p.i >= len(p.data) {
		return "the end of the file"
	}
	r, _ := utf8.DecodeRune(p.data[p.i:])
	return strconv.QuoteRune(r)
}

// at reports whether the byte at the reader's offset is c.
func (p *jsonReader) at(c byte) bool { return p.i < len(p.data) && p.data[p.i] == c }

// jsonSpace reports whether c is white space in JSON.
func jsonSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// space skips white space and comments.
func (p *jsonReader) space() error {
	for p.i < len(p.data) {
		switch c := p.data[p.i]; {
		case jsonSpace(c):
			p.i++
		case c == '/':
			if err := p.comment(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// blank skips white space, and no comment.
func (p *jsonReader) blank() {
	for p.i < len(p.data) && jsonSpace(p.data[p.i]) {
		p.i++
	}
}

// lineCommentEnds are what ends a // comment in Utf8JsonReader.
var lineCommentEnds = []string{"\n", "\r", " ", " "}

// comment skips the comment at the reader's offset, at a /.
func (p *jsonReader) comment() error {
	rest := p.data[p.i:]
	switch {
	case bytes.HasPrefix(rest, []byte("//")):
		end := len(rest)
		for _, stop := range lineCommentEnds {
			if k := bytes.Index(rest[2:], []byte(stop)); k >= 0 {
				end = min(end, k+2)
			}
		}
		p.i += end
	case bytes.HasPrefix(rest, []byte("/*")):
		k := bytes.Index(rest[2:], []byte("*/"))
		if k < 0 {
			return p.fail("the comment that opens here is not closed")
		}
		p.i += 2 + k + 2
	default:
		return p.fail("a / that starts no comment")
	}
	p.comments++
	return nil
}

// value reads the value at the reader's offset, inside depth open objects
// and arrays.
func (p *jsonReader) value(depth int) (*node, error) {
	line := p.line(p.i)
	switch {
	case p.i >= len(p.data):
		return nil, p.fail("a value is missing at the end of the file")
	case p.at('{') || p.at('['):
		return p.container(line, depth)
	case p.at('"'):
		s, err := p.str()
		return &node{kind: kindString, text: s, line: line}, err
	case p.at('-') || p.data[p.i] >= '0' && p.data[p.i] <= '9':
		return p.number(line)
	}
	return p.word(line)
}

// words are the literals JSON writes as words.
var words = []struct {
	word string
	kind kind
}{{"true", kindTrue}, {"false", kindFalse}, {"null", kindNull}}

// word reads true, false or null.
func (p *jsonReader) word(line int) (*node, error) {
	for _, w := range words {
		if bytes.HasPrefix(p.data[p.i:], []byte(w.word)) {
			p.i += len(w.word)
			return &node{kind: w.kind, text: w.word, line: line}, p.delimited()
		}
	}
	return nil, p.fail("%s where a value starts", p.found())
}

// container reads the object or the array at the reader's offset, inside
// depth open ones.
func (p *jsonReader) container(line, depth int) (*node, error) {
	if depth == maxDepth {
		return nil, p.fail("the values nest more than %d deep, the most JsonDocument reads", maxDepth)
	}
	if p.at('{') {
		return p.object(line, depth+1)
	}
	return p.array(line, depth+1)
}

// delimited refuses a literal or a number that runs into what cannot
// follow a value: Utf8JsonReader takes only white space, a comment's /, a
// comma, a closing bracket or the end after one.
func (p *jsonReader) delimited() error {
	if p.i == len(p.data) || bytes.IndexByte([]byte(" \t\r\n/,]}"), p.data[p.i]) >= 0 {
		return nil
	}
	return p.fail("%s right after a value", p.found())
}

// object reads an object, at its {, and marks it commented when a comment
// lies between its braces.
func (p *jsonReader) object(line, depth int) (*node, error) {
	before := p.comments
	n, err := p.objectBody(line, depth)
	if n != nil {
		n.commented = p.comments > before
	}
	return n, err
}

// objectBody reads an object's members and its closing brace, at its {.
func (p *jsonReader) objectBody(line, depth int) (*node, error) {
	n := &node{kind: kindObject, line: line, members: []member{}}
	p.i++
	if err := p.space(); err != nil || p.at('}') {
		p.i++
		return n, err
	}
	for {
		m, err := p.member(depth)
		if err != nil {
			return nil, err
		}
		n.members = append(n.members, m)
		if done, err := p.after('}'); err != nil || done {
			return n, err
		}
	}
}

// member reads one name and value of an object, at the name's quote.
func (p *jsonReader) member(depth int) (member, error) {
	if !p.at('"') {
		return member{}, p.fail("%s where a property name in double quotes starts", p.found())
	}
	m := member{line: p.line(p.i)}
	var err error
	if m.name, err = p.str(); err != nil {
		return member{}, err
	}
	// Utf8JsonReader skips comments everywhere but between a property name
	// and its colon, where it takes white space alone.
	p.blank()
	if !p.at(':') {
		return member{}, p.fail("%s where the : after a property name goes, and a comment may not stand before it", p.found())
	}
	p.i++
	if err := p.space(); err != nil {
		return member{}, err
	}
	m.value, err = p.value(depth)
	return m, err
}

// array reads an array, at its [.
func (p *jsonReader) array(line, depth int) (*node, error) {
	n := &node{kind: kindArray, line: line, items: []*node{}}
	p.i++
	if err := p.space(); err != nil || p.at(']') {
		p.i++
		return n, err
	}
	for {
		item, err := p.value(depth)
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, item)
		if done, err := p.after(']'); err != nil || done {
			return n, err
		}
	}
}

// after reads what follows a member or an item: the closing bracket,
// which ends the container (done), or a comma and what follows it, a
// closing bracket after a trailing comma included.
func (p *jsonReader) after(closing byte) (bool, error) {
	if err := p.space(); err != nil {
		return false, err
	}
	switch {
	case p.at(closing):
		p.i++
		return true, nil
	case p.at(','):
		p.i++
		return p.afterComma(closing)
	}
	return false, p.fail("%s where a comma or %q goes", p.found(), closing)
}

// afterComma reads what follows a comma: a second comma is refused, and a
// closing bracket is a trailing comma, which ends the container where the
// reader takes one.
func (p *jsonReader) afterComma(closing byte) (bool, error) {
	if err := p.space(); err != nil {
		return false, err
	}
	switch {
	case p.at(','):
		return false, p.fail("a second comma")
	case !p.at(closing):
		return false, nil
	case !p.trailing:
		return false, p.fail("a comma before %q, which dotnet run refuses in launchSettings.json", closing)
	}
	p.i++
	return true, nil
}

// number reads a number as JSON writes one, and keeps its text.
func (p *jsonReader) number(line int) (*node, error) {
	start := p.i
	if p.at('-') {
		p.i++
	}
	if err := p.integer(); err != nil {
		return nil, err
	}
	if err := p.fraction(); err != nil {
		return nil, err
	}
	if err := p.exponent(); err != nil {
		return nil, err
	}
	return &node{kind: kindNumber, text: string(p.data[start:p.i]), line: line}, p.delimited()
}

// integer reads a number's integer part: 0, or digits that start with no 0.
func (p *jsonReader) integer() error {
	if p.at('0') {
		p.i++
		return nil
	}
	if p.digits() == 0 {
		return p.fail("a number with no digit")
	}
	return nil
}

// fraction reads a number's point and the digits after it, if it has one.
func (p *jsonReader) fraction() error {
	if !p.at('.') {
		return nil
	}
	p.i++
	if p.digits() == 0 {
		return p.fail("a number with no digit after its point")
	}
	return nil
}

// exponent reads a number's exponent, if it has one.
func (p *jsonReader) exponent() error {
	if !p.at('e') && !p.at('E') {
		return nil
	}
	p.i++
	if p.at('+') || p.at('-') {
		p.i++
	}
	if p.digits() == 0 {
		return p.fail("a number with no digit in its exponent")
	}
	return nil
}

// digits skips a run of ASCII digits and returns how many.
func (p *jsonReader) digits() int {
	n := 0
	for p.i < len(p.data) && p.data[p.i] >= '0' && p.data[p.i] <= '9' {
		p.i++
		n++
	}
	return n
}

// str reads a string at its quote and returns it unescaped.
func (p *jsonReader) str() (string, error) {
	open := p.i
	p.i++
	var b strings.Builder
	for {
		if p.i >= len(p.data) {
			p.i = open
			return "", p.fail("the string that opens here is not closed")
		}
		switch c := p.data[p.i]; {
		case c == '"':
			p.i++
			return b.String(), nil
		case c < 0x20:
			return "", p.fail("a control character, %s, inside a string, where JSON takes it escaped alone", strconv.QuoteRune(rune(c)))
		case c == '\\':
			if err := p.escape(&b); err != nil {
				return "", err
			}
		default:
			b.WriteByte(c)
			p.i++
		}
	}
}

// simpleEscapes are JSON's escapes of one character, by the character
// after the \.
var simpleEscapes = map[byte]byte{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// escape reads the escape at the reader's offset, at its \, into b.
func (p *jsonReader) escape(b *strings.Builder) error {
	p.i++
	if p.i >= len(p.data) {
		return p.fail("a string ends inside an escape")
	}
	c := p.data[p.i]
	if r, ok := simpleEscapes[c]; ok {
		b.WriteByte(r)
		p.i++
		return nil
	}
	if c != 'u' {
		return p.fail("the escape \\%c, which JSON does not define", c)
	}
	r, err := p.utf16Escape()
	b.WriteRune(r)
	return err
}

// utf16Escape reads an escape \u at its u, and the escape of the low
// surrogate after it when it is a high one.
func (p *jsonReader) utf16Escape() (rune, error) {
	r, err := p.hex4(p.i + 1)
	if err != nil {
		return 0, err
	}
	p.i += 5
	switch {
	case r < 0xD800 || r > 0xDFFF:
		return r, nil
	case r >= 0xDC00:
		return 0, p.fail("the escape \\u%04X, a low surrogate with no high one before it, which no string can hold", r)
	}
	lo, err := p.low()
	return ((r-0xD800)<<10 | (lo - 0xDC00)) + 0x10000, err
}

// low reads the \u escape of the low surrogate that must follow a high one.
func (p *jsonReader) low() (rune, error) {
	const missing = "a high surrogate escaped with no low surrogate after it, which no string can hold"
	if !bytes.HasPrefix(p.data[p.i:], []byte(`\u`)) {
		return 0, p.fail(missing)
	}
	lo, err := p.hex4(p.i + 2)
	if err != nil {
		return 0, err
	}
	if lo < 0xDC00 || lo > 0xDFFF {
		return 0, p.fail(missing)
	}
	p.i += 6
	return lo, nil
}

// hex4 reads the four hexadecimal digits at off.
func (p *jsonReader) hex4(off int) (rune, error) {
	if off+4 > len(p.data) {
		p.i = min(off, len(p.data))
		return 0, p.fail("an escape \\u with fewer than four hexadecimal digits")
	}
	var r rune
	for _, c := range p.data[off : off+4] {
		d, ok := hexDigits[c]
		if !ok {
			p.i = off
			return 0, p.fail("an escape \\u with fewer than four hexadecimal digits")
		}
		r = r<<4 | d
	}
	return r, nil
}

// hexDigits are the hexadecimal digits, each with its value.
var hexDigits = map[byte]rune{'0': 0, '1': 1, '2': 2, '3': 3, '4': 4, '5': 5, '6': 6, '7': 7, '8': 8, '9': 9, 'a': 10, 'b': 11, 'c': 12, 'd': 13, 'e': 14, 'f': 15, 'A': 10, 'B': 11, 'C': 12, 'D': 13, 'E': 14, 'F': 15}
