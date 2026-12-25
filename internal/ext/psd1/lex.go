package psd1

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// refusal is why a file is not read: the byte it stops at and the reason.
// designed marks a construct PowerShell may load that errata does not
// read, such as a number with a type suffix; any other refusal is a file
// PowerShell's parser refuses too, as the oracle measured.
type refusal struct {
	off      int
	why      string
	designed bool
}

func (r *refusal) Error() string { return r.why }

// scanner reads data from pos on. Outside strings and comments it reads
// ASCII alone, so a byte is a character there.
type scanner struct {
	data []byte
	pos  int
}

// refuse is a refusal at off of a file PowerShell refuses too.
func refuse(off int, why string) *refusal { return &refusal{off: off, why: why} }

// decline is a refusal at off of a construct errata does not read.
func decline(off int, why string) *refusal { return &refusal{off: off, why: why, designed: true} }

// at reports whether the bytes from pos start with s.
func (s *scanner) at(prefix string) bool {
	return strings.HasPrefix(string(s.data[s.pos:min(len(s.data), s.pos+len(prefix))]), prefix)
}

// peek is the byte at pos, or 0 at the end.
func (s *scanner) peek() byte {
	if s.pos < len(s.data) {
		return s.data[s.pos]
	}
	return 0
}

// rune is the character at off and its size, utf8.RuneError with size 0
// at the end.
func (s *scanner) rune(off int) (rune, int) {
	if off >= len(s.data) {
		return utf8.RuneError, 0
	}
	return utf8.DecodeRune(s.data[off:])
}

// newlineAt is the size of the line end at off: 2 for a CRLF, 1 for a LF
// or a lone CR, 0 for none.
func (s *scanner) newlineAt(off int) int {
	switch {
	case off >= len(s.data):
		return 0
	case s.data[off] == '\r' && off+1 < len(s.data) && s.data[off+1] == '\n':
		return 2
	case s.data[off] == '\r' || s.data[off] == '\n':
		return 1
	}
	return 0
}

// isBlank reports whether c is a blank PowerShell reads between tokens
// that errata reads too: space, tab, form feed and vertical tab.
func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\f' || c == '\v' }

// space skips blanks, comments and line continuations, and no line end.
// A comment that is not closed, and a backtick that continues no line,
// are refused.
func (s *scanner) space() error {
	for s.pos < len(s.data) {
		switch c := s.data[s.pos]; {
		case isBlank(c):
			s.pos++
		case c == '#':
			s.lineComment()
		case s.at("<#"):
			if err := s.blockComment(); err != nil {
				return err
			}
		case c == '`':
			if err := s.continuation(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// lineComment skips the # comment at pos, up to its line end.
func (s *scanner) lineComment() {
	for s.pos < len(s.data) && s.newlineAt(s.pos) == 0 {
		s.pos++
	}
}

// continuation skips the backtick at pos and the line end after it, and
// declines a backtick any other character follows.
func (s *scanner) continuation() error {
	n := s.newlineAt(s.pos + 1)
	if n == 0 {
		return decline(s.pos, "a backtick outside a string continues a line only when the line ends right after it")
	}
	s.pos += 1 + n
	return nil
}

// blockComment skips the <# #> comment at pos.
func (s *scanner) blockComment() error {
	end := bytes.Index(s.data[s.pos+2:], []byte("#>"))
	if end < 0 {
		return refuse(s.pos, "the comment <# is not closed by #>")
	}
	s.pos += 2 + end + 2
	return nil
}

// lines skips space and line ends, and reports whether it skipped a line
// end.
func (s *scanner) lines() (bool, error) {
	skipped := false
	for {
		if err := s.space(); err != nil {
			return skipped, err
		}
		n := s.newlineAt(s.pos)
		if n == 0 {
			return skipped, nil
		}
		s.pos += n
		skipped = true
	}
}

// separators skips space, line ends and semicolons, and reports whether it
// skipped a line end or a semicolon, which end a statement.
func (s *scanner) separators() (bool, error) {
	ended := false
	for {
		skipped, err := s.lines()
		ended = ended || skipped
		if err != nil {
			return ended, err
		}
		if s.peek() != ';' {
			return ended, nil
		}
		s.pos++
		ended = true
	}
}

// isSingle reports whether r is one of the characters PowerShell reads as
// a single quote: ' and the curly single quotes.
func isSingle(r rune) bool { return r == '\'' || r >= '‘' && r <= '‛' }

// isDouble reports whether r is one of the characters PowerShell reads as
// a double quote: " and the curly double quotes.
func isDouble(r rune) bool { return r == '"' || r >= '“' && r <= '„' }

// str is a string read from the file: its text, whether errata can vouch
// for it, and where it starts and ends.
type str struct {
	text    string
	literal bool
	off     int
}

// singleQuoted reads the string quoted at pos with a single quote: two
// single quotes stand for the second of them, and nothing else is
// escaped.
func (s *scanner) singleQuoted() (str, error) {
	start := s.pos
	_, size := s.rune(s.pos)
	s.pos += size
	var b strings.Builder
	for {
		r, size := s.rune(s.pos)
		switch {
		case size == 0:
			return str{}, refuse(start, "the string is not closed by a single quote")
		case isSingle(r):
			next, nsize := s.rune(s.pos + size)
			if nsize == 0 || !isSingle(next) {
				s.pos += size
				return str{text: b.String(), literal: true, off: start}, nil
			}
			b.WriteRune(next)
			s.pos += size + nsize
		default:
			b.WriteRune(r)
			s.pos += size
		}
	}
}

// doubleQuoted reads the string quoted at pos with a double quote: two
// double quotes stand for the second of them, a backtick escapes the
// character after it, and a $ that expands makes the string not literal.
func (s *scanner) doubleQuoted() (str, error) {
	start := s.pos
	_, size := s.rune(s.pos)
	s.pos += size
	e := expander{s: s}
	for {
		r, size := s.rune(s.pos)
		switch {
		case size == 0:
			return str{}, refuse(start, "the string is not closed by a double quote")
		case isDouble(r):
			next, nsize := s.rune(s.pos + size)
			if nsize == 0 || !isDouble(next) {
				s.pos += size
				return e.result(start), nil
			}
			e.b.WriteRune(next)
			s.pos += size + nsize
		default:
			if err := e.step(r, size); err != nil {
				return str{}, err
			}
		}
	}
}

// expander builds the text of a double quoted string or here-string.
// expanded marks one whose text errata does not vouch for: a $ expands in
// it, or it holds a lone surrogate, which UTF-8 cannot carry.
type expander struct {
	s        *scanner
	b        strings.Builder
	expanded bool
}

// result is the string read, from start to pos: its text, or the text the
// file wrote when it is expanded.
func (e *expander) result(start int) str {
	if e.expanded {
		return str{text: string(e.s.data[start:e.s.pos]), off: start}
	}
	return str{text: e.b.String(), literal: true, off: start}
}

// step reads the character r of size at pos inside the string: an escape,
// a $, or itself.
func (e *expander) step(r rune, size int) error {
	switch r {
	case '`':
		return e.escape()
	case '$':
		return e.dollar()
	}
	e.b.WriteRune(r)
	e.s.pos += size
	return nil
}

// escapes are the characters a backtick turns into another inside a double
// quoted string; a backtick before any other character, a line end
// included, is that character.
var escapes = map[rune]rune{'0': 0, 'a': '\a', 'b': '\b', 'e': 0x1b, 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}

// escape reads the backtick at pos and what it escapes.
func (e *expander) escape() error {
	s := e.s
	r, size := s.rune(s.pos + 1)
	switch {
	case size == 0:
		return refuse(s.pos, "the string ends in a backtick, which escapes its closing quote")
	case r == 'u':
		return e.unicodeEscape()
	}
	if to, ok := escapes[r]; ok {
		r = to
	}
	e.b.WriteRune(r)
	s.pos += 1 + size
	return nil
}

// unicodeEscape reads `u{X}, one to six hexadecimal digits naming a code
// point up to U+10FFFF. A surrogate makes the string not literal: PowerShell
// holds it as a UTF-16 unit, alone or joined with the next into another
// character, as `u{D800}`u{DC00} is U+10000, and UTF-8 has neither.
func (e *expander) unicodeEscape() error {
	s := e.s
	start := s.pos
	if !strings.HasPrefix(string(s.data[s.pos+2:min(len(s.data), s.pos+3)]), "{") {
		return refuse(start, "`u is followed by {, one to six hexadecimal digits and }")
	}
	end := strings.IndexByte(string(s.data[s.pos+3:min(len(s.data), s.pos+11)]), '}')
	if end < 1 || end > 6 {
		return refuse(start, "`u{} holds one to six hexadecimal digits")
	}
	cp, err := strconv.ParseUint(string(s.data[s.pos+3:s.pos+3+end]), 16, 32)
	if err != nil || cp > utf8.MaxRune {
		return refuse(start, "`u{} names a code point up to 10FFFF in hexadecimal digits")
	}
	e.b.WriteRune(rune(cp))
	e.expanded = e.expanded || cp >= 0xD800 && cp <= 0xDFFF
	s.pos += 3 + end + 1
	return nil
}

// dollar reads the $ at pos. It stands for itself before a blank, a line
// end, a backtick, a closing quote and the characters PowerShell was seen
// to leave alone; before ( it opens a sub-expression, which errata does
// not read; before : it names a variable only when a name or a : follows,
// and PowerShell's parser refuses it otherwise; before any other
// character it names a variable, and the string is not literal.
func (e *expander) dollar() error {
	s := e.s
	r, size := s.rune(s.pos + 1)
	switch {
	case size == 0 || isDouble(r) || r == '`' || strings.ContainsRune(" \t\r\n-&'.@[", r):
		e.b.WriteByte('$')
		s.pos++
		return nil
	case r == '(':
		return decline(s.pos, "a double quoted string holds a sub-expression $( ), which runs a command; errata reads no command")
	case r == '{':
		return e.braced()
	case r == ':':
		return e.colon()
	}
	e.expanded = true
	s.pos++
	return nil
}

// colon reads the $: at pos: a variable, so the string is not literal,
// when a name or a second : follows, and else refused.
func (e *expander) colon() error {
	r, _ := e.s.rune(e.s.pos + 2)
	if r == ':' || r == '_' || r >= '0' && r <= '9' || unicode.IsLetter(r) {
		e.expanded = true
		e.s.pos++
		return nil
	}
	return refuse(e.s.pos, "$: in a double quoted string names no variable unless a name follows it")
}

// braced reads the variable ${...} at pos, which makes the string not
// literal. One whose name holds a quote, a backtick, a brace or a line
// end is refused, since where it ends depends on PowerShell's tokenizer.
func (e *expander) braced() error {
	s := e.s
	start := s.pos
	for i := s.pos + 2; i < len(s.data); {
		r, size := s.rune(i)
		switch {
		case r == '}' && i > s.pos+2:
			e.expanded = true
			s.pos = i + 1
			return nil
		case isDouble(r) || isSingle(r) || strings.ContainsRune("`{}\r\n", r):
			return decline(start, "a variable ${...} in a string holds a quote, a backtick, a brace or a line end, or nothing")
		}
		i += size
	}
	return refuse(start, "the variable ${ is not closed by }")
}

// hereString reads the here-string at pos, @' or @" with any quote of its
// class: what stands between the line after its opening and the line end
// before its closing quote and @, which start a line; a line with blanks
// before them is text of the here-string. A single quoted
// here-string holds its text as written; a double quoted one reads
// backtick escapes and $ as a double quoted string does, and its quotes
// as written.
func (s *scanner) hereString() (str, error) {
	start := s.pos
	q, qsize := s.rune(s.pos + 1)
	s.pos += 1 + qsize
	if err := s.hereOpening(start); err != nil {
		return str{}, err
	}
	body := s.pos
	end, after, err := s.hereClosing(start, isDouble(q))
	if err != nil {
		return str{}, err
	}
	if !isDouble(q) {
		s.pos = after
		return str{text: string(s.data[body:end]), literal: true, off: start}, nil
	}
	return s.expandHere(start, body, end, after)
}

// hereOpening reads what follows a here-string's quote on its line: blanks
// and the line end.
func (s *scanner) hereOpening(start int) error {
	for s.pos < len(s.data) && (s.data[s.pos] == ' ' || s.data[s.pos] == '\t') {
		s.pos++
	}
	n := s.newlineAt(s.pos)
	if n == 0 {
		return refuse(start, "a here-string's opening quote ends its line; its text starts on the line after")
	}
	s.pos += n
	return nil
}

// hereClosing finds the closing quote and @ of the here-string opened at
// start, of the double class or the single: the end of its text, the line
// end before the closing excluded, and the byte after the @.
func (s *scanner) hereClosing(start int, double bool) (int, int, error) {
	for line := s.pos; line >= 0; line = s.lineAfter(line) {
		if after, ok := s.closesHere(line, double); ok {
			return s.textEnd(s.pos, line), after, nil
		}
	}
	return 0, 0, refuse(start, "the here-string is not closed by a quote and @ at the start of a line")
}

// lineAfter is where the line after the one that starts at off starts, or
// -1 when that line is the last.
func (s *scanner) lineAfter(off int) int {
	for off < len(s.data) && s.newlineAt(off) == 0 {
		off++
	}
	if off == len(s.data) {
		return -1
	}
	return off + s.newlineAt(off)
}

// closesHere reports whether the line at off starts with a quote of the
// class and @, and the byte after the @.
func (s *scanner) closesHere(off int, double bool) (int, bool) {
	r, size := s.rune(off)
	if size == 0 || double != isDouble(r) || !double && !isSingle(r) || off+size >= len(s.data) || s.data[off+size] != '@' {
		return 0, false
	}
	return off + size + 1, true
}

// textEnd is where a here-string's text ends when its closing stands at
// line: before the line end that ends the line above, or at body when the
// closing is on the line right after the opening.
func (s *scanner) textEnd(body, line int) int {
	switch {
	case line == body:
		return body
	case line >= 2 && s.data[line-2] == '\r' && s.data[line-1] == '\n':
		return line - 2
	}
	return line - 1
}

// expandHere reads the text of a double quoted here-string from body to
// end as a double quoted string reads its characters, and moves past the
// here-string. A backtick before a line end is refused, since whether it
// escapes that line end or the closing is PowerShell's tokenizer's.
func (s *scanner) expandHere(start, body, end, after int) (str, error) {
	e := expander{s: s}
	s.pos = body
	for s.pos < end {
		if s.data[s.pos] == '`' && (s.pos+1 >= end || s.newlineAt(s.pos+1) > 0) {
			return str{}, decline(s.pos, "a backtick ends a line of a here-string")
		}
		r, size := s.rune(s.pos)
		if err := e.step(r, size); err != nil {
			return str{}, err
		}
	}
	if s.pos > end {
		return str{}, decline(end, "an escape reaches past the end of a here-string")
	}
	s.pos = after
	return e.result(start), nil
}
