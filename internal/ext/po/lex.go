package po

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The lexer follows gettext 0.23.1's po-lex.c as msgfmt was measured to
// read (oracle_test.go has the corpus, the files in testdata/oracle the
// cases). What it reads and refuses:
//
//   - Every byte is read as lex_getc reads it: a backslash that a LF
//     follows is dropped with its LF wherever it stands, in a string, a
//     comment or a keyword and between the digits of an escape. So
//     "msg\" LF "id" is the keyword msgid, a comment that ends in a
//     backslash runs on over the next line, and "\10\" LF "1" is the
//     escape \101. A backslash before a CRLF joins nothing (join).
//   - Blanks between tokens are space, tab, LF, CR, form feed and vertical
//     tab. A no-break space is no blank: msgfmt calls it a syntax error.
//   - '#' starts a comment to the end of its line. "#~" marks the tokens
//     after it on that line obsolete and "#|" marks them previous; "#~|"
//     does both. Any other comment is one token, its text after the '#'.
//   - A string is between double quotes on one line. Its escapes are C's
//     \a \b \f \n \r \t \v \\ \", an octal escape of one to three digits,
//     and \x and every hex digit after it; an octal or hex escape gives the
//     low byte of its value, as msgfmt writes "\x4142" as "B" and "\777" as
//     0xff. \' \? \e \u and any other escape are refused, as msgfmt
//     refuses them.
//   - A keyword is letters, digits and '_' after a letter or '_': msgctxt,
//     msgid, msgid_plural and msgstr. msgfmt refuses any other but domain,
//     which starts a second catalog in the file; errata refuses it too,
//     since a msgid would then name a message in either.
//   - '[' and ']' and a number of digits make a plural form's index.

// token kinds.
const (
	tEOF = iota
	tKeyword
	tString
	tComment
	tOpen   // [
	tClose  // ]
	tNumber // the index of a plural form
)

// token is one token of a file: its kind and its text (a keyword's name, a
// string's text after its escapes, a comment's text after the '#', a
// number's digits), the offset and line it starts at, and whether a "#~" or
// a "#|" before it on its line marks it obsolete or previous.
type token struct {
	kind     int
	text     string
	off      int
	line     int
	obsolete bool
	previous bool
}

// lexer reads the tokens of a source. line counts the LFs of data before
// pos, so each LF ends a line, and here adds the pairs dropped before pos,
// so the line count is the file's as errata counts it.
type lexer struct {
	source
	path     string
	pos      int
	line     int
	obsolete bool // a "#~" before pos on its line
	previous bool // a "#|" before pos on its line
}

// errAt is the error of the file at line, as path:line: what.
func (l *lexer) errAt(line int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: "+format, append([]any{l.path, line}, args...)...)
}

// here is the line of the file that holds the byte at pos.
func (l *lexer) here() int { return l.line + l.joined(l.pos) }

// next is the next token, or an error naming its line.
func (l *lexer) next() (token, error) {
	for l.skipBlanks() {
		if t, ok, err := l.one(); ok || err != nil {
			return t, err
		}
	}
	return token{kind: tEOF, off: l.pos, line: l.here()}, nil
}

// skipBlanks skips the blanks at pos, a LF ending its line's mode, and
// reports whether a byte is left.
func (l *lexer) skipBlanks() bool {
	for l.pos < len(l.data) {
		switch l.data[l.pos] {
		case '\n':
			l.pos++
			l.line++
			l.obsolete, l.previous = false, false
		case ' ', '\t', '\r', '\f', '\v':
			l.pos++
		default:
			return true
		}
	}
	return false
}

// one reads the token at pos, which is no blank, or a "#~" or "#|" mark,
// which is no token (ok false).
func (l *lexer) one() (token, bool, error) {
	c := l.data[l.pos]
	switch {
	case c == '#':
		t, ok := l.hash()
		return t, ok, nil
	case c == '"':
		t, err := l.str()
		return t, true, err
	case c == '[' || c == ']':
		return l.single(c), true, nil
	case isDigit(c):
		return l.number(), true, nil
	case isWordStart(c):
		t, err := l.keyword()
		return t, true, err
	}
	return token{}, false, l.errAt(l.here(), "a syntax error: %s starts no token of a PO file", strconv.Quote(firstRune(l.data[l.pos:])))
}

// hash reads a '#' at pos: a "#~" or "#|" mark, which sets its line's mode
// and is no token, or a comment to the end of its line.
func (l *lexer) hash() (token, bool) {
	rest := l.data[l.pos+1:]
	switch {
	case strings.HasPrefix(rest, "~|"):
		l.pos += 3
		l.obsolete, l.previous = true, true
		return token{}, false
	case strings.HasPrefix(rest, "~"):
		l.pos += 2
		l.obsolete = true
		return token{}, false
	case strings.HasPrefix(rest, "|"):
		l.pos += 2
		l.previous = true
		return token{}, false
	}
	end := strings.IndexByte(rest, '\n')
	if end < 0 {
		end = len(rest)
	}
	t := l.token(tComment, strings.TrimSuffix(rest[:end], "\r"))
	l.pos += 1 + end
	return t, true
}

// token is a token of kind and text at pos, in the line's mode.
func (l *lexer) token(kind int, text string) token {
	return token{kind: kind, text: text, off: l.pos, line: l.here(), obsolete: l.obsolete, previous: l.previous}
}

// single reads the bracket c.
func (l *lexer) single(c byte) token {
	kind := tOpen
	if c == ']' {
		kind = tClose
	}
	t := l.token(kind, string(c))
	l.pos++
	return t
}

// number reads the digits at pos.
func (l *lexer) number() token {
	end := l.pos
	for end < len(l.data) && isDigit(l.data[end]) {
		end++
	}
	t := l.token(tNumber, l.data[l.pos:end])
	l.pos = end
	return t
}

// keywords are the keywords of a message.
var keywords = map[string]bool{"msgctxt": true, "msgid": true, "msgid_plural": true, "msgstr": true}

// keyword reads the word at pos, refusing one that is no keyword of a
// message.
func (l *lexer) keyword() (token, error) {
	end := l.pos
	for end < len(l.data) && (isWordStart(l.data[end]) || isDigit(l.data[end])) {
		end++
	}
	t := l.token(tKeyword, l.data[l.pos:end])
	switch {
	case t.text == "domain":
		return token{}, l.errAt(l.here(), "a domain directive, which starts a second catalog in the file; errata reads a file of one catalog, so split the file by domain")
	case !keywords[t.text]:
		return token{}, l.errAt(l.here(), "keyword %q unknown, as msgfmt says; a message's keywords are msgctxt, msgid, msgid_plural and msgstr", t.text)
	}
	l.pos = end
	return t, nil
}

// str reads the string at pos, its escapes read.
func (l *lexer) str() (token, error) {
	t := l.token(tString, "")
	var b strings.Builder
	l.pos++
	for {
		if l.pos == len(l.data) {
			return token{}, l.errAt(l.here(), "the file ends within a string, which msgfmt refuses")
		}
		c := l.data[l.pos]
		switch c {
		case '"':
			l.pos++
			t.text = b.String()
			return t, nil
		case '\n':
			return token{}, l.errAt(l.here(), "end-of-line within string, as msgfmt says; end the string with \" and write the rest in a string of its own on the next line")
		case '\\':
			if err := l.escape(&b); err != nil {
				return token{}, err
			}
		default:
			b.WriteByte(c)
			l.pos++
		}
	}
}

// simple are the escapes of one letter and the byte each writes.
var simple = map[byte]byte{'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v', '\\': '\\', '"': '"'}

// octal reads the one to three octal digits at pos, as the low byte of
// their value.
func (l *lexer) octal() byte {
	var v int
	for n := 0; n < 3 && l.pos < len(l.data) && l.data[l.pos] >= '0' && l.data[l.pos] <= '7'; n++ {
		v = v*8 + int(l.data[l.pos]-'0')
		l.pos++
	}
	return byte(v)
}

// hex reads the x at pos and every hex digit after it, as the low byte of
// their value.
func (l *lexer) hex() byte {
	var v byte
	for l.pos++; l.pos < len(l.data) && isHex(l.data[l.pos]); l.pos++ {
		v = v<<4 | hexValue(l.data[l.pos])
	}
	return v
}

// escape reads the escape at pos, its backslash, into b.
func (l *lexer) escape(b *strings.Builder) error {
	at := l.here()
	l.pos++
	if l.pos == len(l.data) {
		return l.errAt(at, "the file ends within a string, which msgfmt refuses")
	}
	v, ok := l.escaped()
	switch {
	case !ok:
		return l.errAt(at, "invalid control sequence %s, as msgfmt says; a string's escapes are \\a \\b \\f \\n \\r \\t \\v \\\\ \\\", an octal escape and a \\x escape", strconv.Quote("\\"+firstRune(l.data[l.pos:])))
	case v == 0:
		return l.errAt(at, "an escape writes NUL, where msgfmt ends the string, so the text gettext uses is not the one the file writes")
	}
	b.WriteByte(v)
	return nil
}

// escaped reads the escape whose backslash is before pos: the byte it
// writes, and ok false for an escape msgfmt refuses.
func (l *lexer) escaped() (v byte, ok bool) {
	c := l.data[l.pos]
	switch {
	case simple[c] != 0:
		l.pos++
		return simple[c], true
	case c >= '0' && c <= '7':
		return l.octal(), true
	case c == 'x' && l.pos+1 < len(l.data) && isHex(l.data[l.pos+1]):
		return l.hex(), true
	}
	return 0, false
}

// newLexer is the lexer of file, the file path, at its first line.
func newLexer(path string, file []byte) lexer {
	return lexer{source: join(file), path: path, line: 1}
}

// source is a file's text as lex_getc reads it: data, the file with each
// backslash that a LF follows dropped with its LF, and joins, the offset in
// data of each pair dropped, in order. A pair dropped before the byte at
// an offset puts that byte a line further down the file.
type source struct {
	data  string
	joins []int
}

// join is the source of file, which holds no CR that no LF follows. A
// backslash pairs only with the byte after it, so of "\\" LF the second
// backslash goes with the LF and the first stays; a backslash before a CR
// stays, as lex_getc reads it, measured (oracle_test.go).
func join(file []byte) source {
	var b strings.Builder
	b.Grow(len(file))
	var joins []int
	for i := 0; i < len(file); i++ {
		if file[i] == '\\' && i+1 < len(file) && file[i+1] == '\n' {
			joins = append(joins, b.Len())
			i++
			continue
		}
		b.WriteByte(file[i])
	}
	return source{data: b.String(), joins: joins}
}

// joined is the number of pairs dropped before the byte at off of data.
func (s source) joined(off int) int {
	n, _ := slices.BinarySearch(s.joins, off+1)
	return n
}

// lineOf is the line of the file that holds the byte at off of data.
func (s source) lineOf(off int) int {
	return strings.Count(s.data[:off], "\n") + 1 + s.joined(off)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWordStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isHex(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// hexValue is the value of the hex digit c.
func hexValue(c byte) byte {
	switch {
	case isDigit(c):
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// firstRune is the character that starts s, which is not empty and is
// UTF-8.
func firstRune(s string) string {
	_, size := utf8.DecodeRuneInString(s)
	return s[:size]
}
