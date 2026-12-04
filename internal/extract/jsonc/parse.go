package jsonc

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
)

// ParseJSONC reads one JSONC value into a tree: JSON with // and /* */
// comments and a comma after the last member of an object or the last item
// of an array, as TypeScript reads tsconfig.json and VS Code its settings.
// Every other byte is read as JSON: strings in double quotes with JSON's
// escapes, and JSON's numbers, each keeping the text the file wrote.
func ParseJSONC(data []byte) (*core.Node, error) { return parse(data, false) }

// ParseJSON5 reads one JSON5 value into a tree, as the JSON5 specification
// 1.0.0 defines it: JSONC, and keys written as ECMAScript identifiers,
// strings in single quotes with the escapes of ECMAScript 5.1 and a
// backslash that continues a string on the next line, numbers with a sign,
// a leading or trailing point, in hexadecimal, Infinity and NaN, and the
// white space of Unicode's Zs category. A number keeps the text the file
// wrote, so 0x1F stays 0x1F.
func ParseJSON5(data []byte) (*core.Node, error) { return parse(data, true) }

// parse reads data in JSONC, or in JSON5 when json5 is set. An object that
// repeats a key is an error in both, as it is for the json reader, since
// readers disagree on which of the two counts; in JSON5 a key is the same
// key however it is quoted or escaped.
func parse(data []byte, json5 bool) (*core.Node, error) {
	r := &reader{data: data, json5: json5, lines: core.NewLineCursor(data)}
	if !json5 && bytes.HasPrefix(data, []byte(core.BOM)) {
		// JSON5 reads U+FEFF as white space anywhere; JSONC only a mark at
		// the start, as TypeScript drops it when it reads the file.
		r.i = len(core.BOM)
	}
	if err := r.space(); err != nil {
		return nil, err
	}
	if r.i == len(data) {
		return nil, r.fail("the file holds no value")
	}
	root, err := r.value(0)
	if err != nil {
		return nil, err
	}
	if err := r.space(); err != nil {
		return nil, err
	}
	if r.i < len(data) {
		return nil, r.fail("data after the top-level value")
	}
	return root, nil
}

type reader struct {
	data  []byte
	i     int
	json5 bool
	lines *core.LineCursor
	// quote is the offset of the quote that opens the string being read,
	// where a string the file does not close is refused.
	quote int
}

// unclosed is the refusal of a string the file ends inside, at the line
// its quote opens on, as an unclosed /* comment is refused at its own.
func (r *reader) unclosed() error {
	r.i = r.quote
	return r.fail("the string that opens here is not closed")
}

// fail is an error at the reader's offset, naming its line.
func (r *reader) fail(format string, args ...any) error {
	return fmt.Errorf("line %d: %s", r.lines.At(r.i), fmt.Sprintf(format, args...))
}

// found names the character at the reader's offset in a message.
func (r *reader) found() string {
	if r.i >= len(r.data) {
		return "the end of the file"
	}
	c, _ := utf8.DecodeRune(r.data[r.i:])
	return fmt.Sprintf("%q", c)
}

// space skips white space and comments. A /* comment not closed is an
// error at the line it opens on.
func (r *reader) space() error {
	for r.i < len(r.data) {
		c := r.data[r.i]
		// The order of the cases matters: comment and json5Space read past
		// what they find, so json5Space runs only on what is neither JSON's
		// space nor a /.
		switch {
		case jsonSpace(c):
			r.i++
		case c == '/':
			if read, err := r.comment(); !read || err != nil {
				return err
			}
		case !r.json5Space():
			return nil
		}
	}
	return nil
}

// jsonSpace reports whether c is white space in JSON.
func jsonSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// comment skips the comment that starts at the reader's offset, at a /, and
// reports whether one starts there.
func (r *reader) comment() (bool, error) {
	if r.i+1 >= len(r.data) {
		return false, nil
	}
	switch r.data[r.i+1] {
	case '/':
		r.i += 2
		for r.i < len(r.data) && !r.lineEnd() {
			r.i++
		}
	case '*':
		end := bytes.Index(r.data[r.i+2:], []byte("*/"))
		if end < 0 {
			return false, r.fail("the comment that opens here is not closed")
		}
		r.i += 2 + end + 2
	default:
		return false, nil
	}
	return true, nil
}

// json5Space reads the white space JSON5 adds to JSON's at the reader's
// offset, and reports whether there is any.
func (r *reader) json5Space() bool {
	if !r.json5 {
		return false
	}
	if c := r.data[r.i]; c == '\v' || c == '\f' {
		r.i++
		return true
	}
	if r.data[r.i] < utf8.RuneSelf {
		return false
	}
	ru, size := utf8.DecodeRune(r.data[r.i:])
	if !json5SpaceRune(ru) {
		return false
	}
	r.i += size
	return true
}

// json5SpaceRune reports whether ru, no ASCII, is white space in JSON5.
func json5SpaceRune(ru rune) bool {
	return ru == '\ufeff' || ru == '\u2028' || ru == '\u2029' || unicode.Is(unicode.Zs, ru)
}

// lineEnd reports whether a line terminator starts at the reader's offset:
// \n or \r, and in JSON5 LS and PS too.
func (r *reader) lineEnd() bool {
	c := r.data[r.i]
	if c == '\n' || c == '\r' {
		return true
	}
	return r.json5 && c == 0xe2 && r.i+2 < len(r.data) && r.data[r.i+1] == 0x80 && (r.data[r.i+2] == 0xa8 || r.data[r.i+2] == 0xa9)
}

// endsEarly is the refusal of a file that ends inside a value.
const endsEarly = "the file ends before the value is complete"

func (r *reader) value(depth int) (*core.Node, error) {
	line := r.lines.At(r.i)
	if depth > core.MaxDepth {
		return nil, core.TooDeep(line)
	}
	if r.i >= len(r.data) {
		return nil, r.fail(endsEarly)
	}
	switch r.data[r.i] {
	case '{':
		return r.object(line, depth)
	case '[':
		return r.array(line, depth)
	}
	return r.scalar(line)
}

// scalar reads a string, a number, true, false or null.
func (r *reader) scalar(line int) (*core.Node, error) {
	c := r.data[r.i]
	if r.opensString(c) {
		s, err := r.str()
		if err != nil {
			return nil, err
		}
		return &core.Node{Text: s, Line: line}, nil
	}
	if r.opensNumber(c) {
		text, err := r.number()
		if err != nil {
			return nil, err
		}
		return &core.Node{Type: core.TypeNumber, Text: text, Line: line}, nil
	}
	return r.literal(line)
}

// opensString reports whether c opens a string: ", and in JSON5 ' too.
func (r *reader) opensString(c byte) bool { return c == '"' || (r.json5 && c == '\'') }

// opensNumber reports whether c starts a number: a minus or a digit, and in
// JSON5 a plus, a point, Infinity or NaN too.
func (r *reader) opensNumber(c byte) bool {
	return c == '-' || (c >= '0' && c <= '9') || (r.json5 && (c == '+' || c == '.' || c == 'I' || c == 'N'))
}

// literal reads true, false or null.
func (r *reader) literal(line int) (*core.Node, error) {
	for _, w := range []struct {
		word string
		typ  core.ScalarType
	}{{"true", core.TypeBool}, {"false", core.TypeBool}, {"null", core.TypeNull}} {
		if r.word(w.word) {
			return &core.Node{Type: w.typ, Text: w.word, Line: line}, nil
		}
	}
	return nil, r.fail("a value cannot start with %s", r.found())
}

// word reads w at the reader's offset when the file holds it there, and no
// character of a name follows it.
func (r *reader) word(w string) bool {
	end := r.i + len(w)
	if end > len(r.data) || string(r.data[r.i:end]) != w {
		return false
	}
	if end < len(r.data) {
		if c, _ := utf8.DecodeRune(r.data[end:]); identPart(c) || c == '\\' {
			return false
		}
	}
	r.i = end
	return true
}

func (r *reader) object(line, depth int) (*core.Node, error) {
	n := core.NewMapping(line)
	r.i++ // the {
	for {
		if err := r.space(); err != nil {
			return nil, err
		}
		if r.consume('}') {
			return n, nil
		}
		key, err := r.memberKey(n)
		if err != nil {
			return nil, err
		}
		v, err := r.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Set(key, v)
		if done, err := r.next('}'); done || err != nil {
			return n, err
		}
	}
}

// memberKey reads a member's key, no key n holds already, and the : after
// it, through the space that follows.
func (r *reader) memberKey(n *core.Node) (string, error) {
	keyLine := r.lines.At(r.i)
	key, err := r.key()
	if err != nil {
		return "", err
	}
	if _, dup := n.Field[key]; dup {
		return "", fmt.Errorf("line %d: key %s is repeated", keyLine, core.Quote(key))
	}
	if err := r.space(); err != nil {
		return "", err
	}
	if r.i >= len(r.data) || r.data[r.i] != ':' {
		return "", r.fail("a key is followed by :, not %s", r.found())
	}
	r.i++
	return key, r.space()
}

// consume reads c when it is at the reader's offset, and reports whether it
// is.
func (r *reader) consume(c byte) bool {
	if r.i < len(r.data) && r.data[r.i] == c {
		r.i++
		return true
	}
	return false
}

func (r *reader) array(line, depth int) (*core.Node, error) {
	n := &core.Node{Shape: core.Sequence, Line: line}
	r.i++ // the [
	for {
		if err := r.space(); err != nil {
			return nil, err
		}
		if r.consume(']') {
			return n, nil
		}
		v, err := r.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, v)
		if done, err := r.next(']'); done || err != nil {
			return n, err
		}
	}
}

// next reads what follows a member or an item: close, which ends the
// collection, or a comma, after which close may follow too.
func (r *reader) next(close byte) (bool, error) {
	if err := r.space(); err != nil {
		return false, err
	}
	switch {
	case r.i >= len(r.data):
		return false, r.fail(endsEarly)
	case r.data[r.i] == close:
		r.i++
		return true, nil
	case r.data[r.i] == ',':
		r.i++
		return false, nil
	}
	return false, r.fail("expected , or %c, found %s", close, r.found())
}

// key reads an object's key: a string, or in JSON5 an identifier name.
func (r *reader) key() (string, error) {
	if r.i >= len(r.data) {
		return "", r.fail(endsEarly)
	}
	if r.opensString(r.data[r.i]) {
		return r.str()
	}
	if r.json5 {
		if name, ok, err := r.ident(); ok || err != nil {
			return name, err
		}
	}
	return "", r.fail("a key cannot start with %s", r.found())
}

// ident reads an ECMAScript 5.1 IdentifierName: a letter, $ or _, then
// those, digits, combining marks, connector punctuation, ZWNJ and ZWJ, any
// of them written as a \u escape. ok is false when none starts here.
func (r *reader) ident() (string, bool, error) {
	var b strings.Builder
	for first := true; r.i < len(r.data); first = false {
		c, ok, err := r.identChar(first)
		if err != nil || (!ok && first) {
			return "", false, err
		}
		if !ok {
			break
		}
		b.WriteRune(c)
	}
	return b.String(), true, nil
}

// identChar reads the next character of a name, first or not, written or
// escaped. ok is false, and nothing read, when the character there is no
// character of a name and no escape.
func (r *reader) identChar(first bool) (rune, bool, error) {
	c, size := utf8.DecodeRune(r.data[r.i:])
	if c == '\\' {
		u, err := r.identEscape(first)
		return u, err == nil, err
	}
	if !identFits(c, first) {
		return 0, false, nil
	}
	r.i += size
	return c, true, nil
}

// identEscape reads the \u escape of a character of a name at the reader's
// offset.
func (r *reader) identEscape(first bool) (rune, error) {
	at := r.i
	if r.i+1 >= len(r.data) || r.data[r.i+1] != 'u' {
		return 0, r.fail("a name holds \\ only before u and four hex digits")
	}
	r.i += 2
	u, ok := r.hex(4)
	if !ok {
		return 0, r.fail("\\u takes four hex digits")
	}
	if !identFits(u, first) {
		r.i = at
		return 0, r.fail("the escape \\u%04X is no character of a name", u)
	}
	return u, nil
}

// identFits reports whether c may be the first character of a name, or a
// later one.
func identFits(c rune, first bool) bool {
	if first {
		return identStart(c)
	}
	return identPart(c)
}

func identStart(c rune) bool {
	return c == '$' || c == '_' || unicode.In(c, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Lm, unicode.Lo, unicode.Nl)
}

func identPart(c rune) bool {
	return identStart(c) || c == '\u200c' || c == '\u200d' || unicode.In(c, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc)
}

// hex reads n hex digits at the reader's offset.
func (r *reader) hex(n int) (rune, bool) {
	if r.i+n > len(r.data) {
		return 0, false
	}
	var v rune
	for _, c := range r.data[r.i : r.i+n] {
		d, ok := hexDigit(c)
		if !ok {
			return 0, false
		}
		v = v<<4 | d
	}
	r.i += n
	return v, true
}

func hexDigit(c byte) (rune, bool) {
	switch {
	case c >= '0' && c <= '9':
		return rune(c - '0'), true
	case c >= 'a' && c <= 'f':
		return rune(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return rune(c-'A') + 10, true
	}
	return 0, false
}

// str reads a string and returns its decoded text. A byte that is not
// UTF-8, and a \u escape of half a surrogate pair with no other half, are
// refused, as the json reader refuses them: encoding/json reads either as
// U+FFFD, Node and the json5 package keep U+D800 for "\ud800", and Python
// refuses the byte, so no value read from them is the one a reader sees.
func (r *reader) str() (string, error) {
	quote := r.data[r.i]
	r.quote = r.i
	r.i++
	var b strings.Builder
	for {
		if r.i >= len(r.data) {
			return "", r.unclosed()
		}
		if r.consume(quote) {
			return b.String(), nil
		}
		if err := r.strChar(&b); err != nil {
			return "", err
		}
	}
}

// strChar reads the character or escape of a string at the reader's offset
// into b.
func (r *reader) strChar(b *strings.Builder) error {
	switch c := r.data[r.i]; {
	case c == '\\':
		return r.escape(b)
	case c == '\n' || c == '\r':
		return r.fail("a string does not hold a line end; write \\n")
	case c < 0x20 && !r.json5:
		return r.fail("a string does not hold the control character %q; write it as an escape", c)
	case c < utf8.RuneSelf:
		b.WriteByte(c)
		r.i++
	default:
		return r.char(b)
	}
	return nil
}

// char reads the character at the reader's offset into b, or refuses a
// byte there that is not UTF-8.
func (r *reader) char(b *strings.Builder) error {
	ru, size := utf8.DecodeRune(r.data[r.i:])
	if ru == utf8.RuneError && size == 1 {
		return r.fail("%s", core.NotUTF8)
	}
	b.WriteRune(ru)
	r.i += size
	return nil
}

// escape reads the escape at the reader's offset into b.
func (r *reader) escape(b *strings.Builder) error {
	r.i++ // the backslash
	if r.i >= len(r.data) {
		return r.unclosed()
	}
	c := r.data[r.i]
	if single, ok := singleEscape(c, r.json5); ok {
		b.WriteByte(single)
		r.i++
		return nil
	}
	if c == 'u' {
		return r.unicodeEscape(b)
	}
	if !r.json5 {
		return r.fail("\\%c is no escape of JSON", c)
	}
	return r.json5Escape(b, c)
}

// unicodeEscape reads a \u escape, whose u is at the reader's offset, into
// b, with the low surrogate escape after it when it is a high one.
func (r *reader) unicodeEscape(b *strings.Builder) error {
	r.i++
	u, ok := r.hex(4)
	if !ok {
		return r.fail("\\u takes four hex digits")
	}
	if utf16.IsSurrogate(u) {
		var ok bool
		if u, ok = r.lowHalf(u); !ok {
			return r.fail("%s", core.LoneHalf)
		}
	}
	b.WriteRune(u)
	return nil
}

// json5Escape reads an escape of JSON5's own, c, at the reader's offset,
// into b: \x, \0, a line continuation, or any other character escaped,
// which is itself.
func (r *reader) json5Escape(b *strings.Builder, c byte) error {
	switch {
	case c == 'x':
		return r.hexEscape(b)
	case c == '0':
		return r.nulEscape(b)
	case c >= '1' && c <= '9':
		return r.fail("\\%c is no escape of JSON5", c)
	case r.lineEnd():
		r.lineContinuation(c)
		return nil
	}
	return r.char(b)
}

// hexEscape reads a \x escape, whose x is at the reader's offset, into b.
func (r *reader) hexEscape(b *strings.Builder) error {
	r.i++
	u, ok := r.hex(2)
	if !ok {
		return r.fail("\\x takes two hex digits")
	}
	b.WriteRune(u)
	return nil
}

// nulEscape reads a \0 escape, whose 0 is at the reader's offset, into b.
func (r *reader) nulEscape(b *strings.Builder) error {
	r.i++
	if r.i < len(r.data) && r.data[r.i] >= '0' && r.data[r.i] <= '9' {
		return r.fail("\\0 is not followed by a digit")
	}
	b.WriteByte(0)
	return nil
}

// lineContinuation reads past the line end c starts at the reader's
// offset, which is no part of the string.
func (r *reader) lineContinuation(c byte) {
	if c == '\r' && r.i+1 < len(r.data) && r.data[r.i+1] == '\n' {
		r.i++
	}
	_, size := utf8.DecodeRune(r.data[r.i:])
	r.i += size
}

// singleEscape is the character a one character escape stands for: JSON's,
// and in JSON5 \' and \v too. JSON5 has no \/ of its own, but a character
// escaped is itself there, so / reads the same.
func singleEscape(c byte, json5 bool) (byte, bool) {
	switch c {
	case '"', '\\', '/':
		return c, true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case '\'':
		return c, json5
	case 'v':
		return '\v', json5
	}
	return 0, false
}

// lowHalf is the character the surrogate hi and a \u escape of a low
// surrogate after it make, read past that escape, and false when none
// follows. In JSON5 one or more line continuations may stand between the
// two halves: the json5 package builds a string of UTF-16 code units, so it
// reads the halves as their pair, and a refusal there would refuse a file it
// reads. A hi of DC00 or above, a low half, pairs with nothing:
// utf16.DecodeRune gives U+FFFD for it, and the offset goes back to at.
func (r *reader) lowHalf(hi rune) (rune, bool) {
	at := r.i
	r.pastContinuations()
	if r.i+1 < len(r.data) && r.data[r.i] == '\\' && r.data[r.i+1] == 'u' {
		r.i += 2
		if lo, ok := r.hex(4); ok {
			if ru := utf16.DecodeRune(hi, lo); ru != utf8.RuneError {
				return ru, true
			}
		}
	}
	r.i = at
	return 0, false
}

// pastContinuations reads past the JSON5 line continuations at the reader's
// offset, each a backslash and a line end, which are no part of the string.
func (r *reader) pastContinuations() {
	for r.json5 && r.i+1 < len(r.data) && r.data[r.i] == '\\' {
		r.i++
		if !r.lineEnd() {
			r.i--
			return
		}
		r.lineContinuation(r.data[r.i])
	}
}

// number reads a number and returns the text the file wrote: JSON's
// grammar, or in JSON5 ECMAScript 5.1's numeric literals with a sign.
func (r *reader) number() (string, error) {
	start := r.i
	if c := r.data[r.i]; c == '-' || (r.json5 && c == '+') {
		r.i++
	}
	if !r.unsigned() {
		return "", r.fail("a number cannot hold %s here", r.found())
	}
	if r.joinedToNumber() {
		return "", r.fail("a number cannot be followed by %s", r.found())
	}
	return string(r.data[start:r.i]), nil
}

// unsigned reads a number after its sign, and reports whether one is there.
func (r *reader) unsigned() bool {
	if r.json5 {
		return r.word("Infinity") || r.word("NaN") || r.hexNumber() || r.decimal5()
	}
	return r.decimal()
}

// joinedToNumber reports whether the character after a number would join
// it: a character of a name, a \ or a point.
func (r *reader) joinedToNumber() bool {
	if r.i >= len(r.data) {
		return false
	}
	c, _ := utf8.DecodeRune(r.data[r.i:])
	return identPart(c) || c == '\\' || c == '.'
}

// digits reads decimal digits and reports how many it read.
func (r *reader) digits() int {
	start := r.i
	for r.i < len(r.data) && r.data[r.i] >= '0' && r.data[r.i] <= '9' {
		r.i++
	}
	return r.i - start
}

// integer reads 0, or a digit other than 0 and the digits after it.
func (r *reader) integer() bool {
	if r.i < len(r.data) && r.data[r.i] == '0' {
		r.i++
		return true
	}
	return r.digits() > 0
}

// exponent reads an exponent when one starts here, and reports whether
// what it read is whole.
func (r *reader) exponent() bool {
	if r.i >= len(r.data) || (r.data[r.i] != 'e' && r.data[r.i] != 'E') {
		return true
	}
	r.i++
	if r.i < len(r.data) && (r.data[r.i] == '+' || r.data[r.i] == '-') {
		r.i++
	}
	return r.digits() > 0
}

// decimal reads JSON's number after its sign.
func (r *reader) decimal() bool {
	if !r.integer() {
		return false
	}
	if r.i < len(r.data) && r.data[r.i] == '.' {
		r.i++
		if r.digits() == 0 {
			return false
		}
	}
	return r.exponent()
}

// decimal5 reads ECMAScript 5.1's DecimalLiteral: JSON's, with a point
// that may lead or end it.
func (r *reader) decimal5() bool {
	whole := r.integer()
	if r.i < len(r.data) && r.data[r.i] == '.' {
		r.i++
		if r.digits() == 0 && !whole {
			return false
		}
	} else if !whole {
		return false
	}
	return r.exponent()
}

// hexNumber reads 0x and hex digits, and reads nothing when no digit
// follows the x.
func (r *reader) hexNumber() bool {
	if r.i+1 >= len(r.data) || r.data[r.i] != '0' || (r.data[r.i+1] != 'x' && r.data[r.i+1] != 'X') {
		return false
	}
	end := r.i + 2
	for end < len(r.data) {
		if _, ok := hexDigit(r.data[end]); !ok {
			break
		}
		end++
	}
	if end == r.i+2 {
		return false
	}
	r.i = end
	return true
}
