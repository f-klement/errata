package proto

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// The kinds of a token.
const (
	tIdent  = iota + 1 // a name: a letter or _, then letters, digits and _
	tInt               // a decimal, octal or hex integer, as protoc reads one
	tFloat             // a number with a point or an exponent
	tString            // a string in double or single quotes, escapes not yet read
	tSymbol            // one printable ASCII character that is none of the above
)

// token is one token of a file: its kind and the bytes [off, end) it takes.
// Comments and blanks make no token.
type token struct {
	kind     byte
	off, end int
}

// src is one file being read: its path, its bytes and where each of its
// lines starts, as errata counts lines.
type src struct {
	path   string
	data   []byte
	starts []int
}

// newSrc is a file to read.
func newSrc(path string, data []byte) *src {
	return &src{path: path, data: data, starts: lineend.Starts(data)}
}

// line is the line, counted from 1 as errata counts lines, that holds byte
// off.
func (s *src) line(off int) int {
	n, _ := slices.BinarySearch(s.starts, min(off, len(s.data))+1)
	return n
}

// errorf is an error naming the file and the line of byte off.
func (s *src) errorf(off int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", s.path, s.line(off), fmt.Sprintf(format, args...))
}

// text is the bytes of t.
func (s *src) text(t token) string { return string(s.data[t.off:t.end]) }

// bom is the UTF-8 byte order mark, which a file may start with and which
// protoc and text/scanner both skip.
const bom = "\xef\xbb\xbf"

// lexer reads a file into tokens as protoc's tokenizer does. It refuses
// the tokens protoc's tokenizer refuses, though not every file protoc's
// parser and compiler refuse after it: a number written as Go writes one,
// such as 1_000, 0o7 or 0b1, a byte outside ASCII or a control character
// outside a string or a comment, a NUL byte in a string or a comment, and
// an escape protoc does not read. It refuses too what text/scanner, which
// emicklei/proto reads the file with, would read another way: a backquote,
// and a vertical tab or a form feed, which protoc takes as a blank and
// text/scanner does not. It counts
// each token and comment against limit, and each bracket against maxDepth,
// and refuses brackets that do not pair.
type lexer struct {
	*src
	limit int
	toks  []token
	open  []int // the offsets of the brackets open now, innermost last
	n     int   // tokens and comments so far
}

// lex reads s into tokens, refusing it past limit tokens and comments.
func lex(s *src, limit int) ([]token, error) {
	l := &lexer{src: s, limit: limit}
	i := 0
	if len(s.data) >= len(bom) && string(s.data[:len(bom)]) == bom {
		i = len(bom)
	}
	for {
		next, err := l.blank(i)
		if err != nil || next == len(s.data) {
			return l.toks, l.end(err)
		}
		t, err := l.scan(next)
		if err == nil {
			err = l.add(t)
		}
		if err != nil {
			return nil, err
		}
		i = t.end
	}
}

// end is err, or when there is none, an error for a bracket the file
// leaves open.
func (l *lexer) end(err error) error {
	if err == nil && len(l.open) > 0 {
		at := l.open[len(l.open)-1]
		return l.errorf(at, "the %c here is never closed", l.data[at])
	}
	return err
}

// count counts one token or comment at off against the limit.
func (l *lexer) count(off int) error {
	if l.n++; l.n > l.limit {
		return l.errorf(off, "the file makes more than %d tokens and comments, the limit, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", l.limit, bytesPerToken)
	}
	return nil
}

// add appends t, counted, and pairs it when it is a bracket.
func (l *lexer) add(t token) error {
	if err := l.count(t.off); err != nil {
		return err
	}
	l.toks = append(l.toks, t)
	if t.kind != tSymbol {
		return nil
	}
	return l.pair(t.off)
}

// closers are the brackets that close each opening bracket.
var closers = map[byte]byte{'(': ')', '[': ']', '{': '}'}

// pair opens the bracket at off, or closes the one open now, which it must
// pair with; a file nested more than maxDepth brackets deep is refused.
func (l *lexer) pair(off int) error {
	c := l.data[off]
	switch c {
	case '(', '[', '{':
		if l.open = append(l.open, off); len(l.open) > maxDepth {
			return l.errorf(off, "nested more than %d brackets deep, the limit", maxDepth)
		}
	case ')', ']', '}':
		if len(l.open) == 0 || closers[l.data[l.open[len(l.open)-1]]] != c {
			return l.errorf(off, "the %c here closes no bracket of its kind", c)
		}
		l.open = l.open[:len(l.open)-1]
	}
	return nil
}

// blank skips the blanks and comments from byte i and returns the offset
// after them, counting each comment.
func (l *lexer) blank(i int) (int, error) {
	for i < len(l.data) {
		switch {
		case isSpace(l.data[i]):
			i++
		case l.data[i] == '/' && (l.at(i+1) == '/' || l.at(i+1) == '*'):
			next, err := l.comment(i)
			if err != nil {
				return i, err
			}
			i = next
		default:
			return i, nil
		}
	}
	return i, nil
}

// comment skips the comment at byte i, counted, and refuses a NUL byte in
// it, which protoc reads as the file's end.
func (l *lexer) comment(i int) (int, error) {
	if err := l.count(i); err != nil {
		return i, err
	}
	end, err := l.commentEnd(i)
	if err != nil {
		return i, err
	}
	if k := bytes.IndexByte(l.data[i:end], 0); k >= 0 {
		return i, l.errorf(i+k, "a NUL byte in a comment, which protoc refuses")
	}
	return end, nil
}

// commentEnd is the offset after the comment at byte i: a // comment up to
// the LF that ends it, which a lone CR does not, as protoc reads it, or a
// /* comment up to its */.
func (l *lexer) commentEnd(i int) (int, error) {
	if l.data[i+1] == '/' {
		for i < len(l.data) && l.data[i] != '\n' {
			i++
		}
		return i, nil
	}
	for j := i + 2; j+1 < len(l.data); j++ {
		if l.data[j] == '*' && l.data[j+1] == '/' {
			return j + 2, nil
		}
	}
	return i, l.errorf(i, "the /* here is never closed")
}

// at is the byte at i, or 0 past the file's end.
func (l *lexer) at(i int) byte {
	if i >= len(l.data) {
		return 0
	}
	return l.data[i]
}

// scan reads the token at byte i.
func (l *lexer) scan(i int) (token, error) {
	c := l.data[i]
	switch {
	case isLetter(c):
		return token{kind: tIdent, off: i, end: l.run(i, isWord)}, nil
	case isDigit(c) || c == '.' && isDigit(l.at(i+1)):
		return l.number(i)
	case c == '"' || c == '\'':
		return l.str(i)
	case isSymbol(c):
		return token{kind: tSymbol, off: i, end: i + 1}, nil
	}
	return token{}, l.errorf(i, "the byte %#02x stands outside a string or a comment, where protoc takes none", c)
}

// run is the offset of the first byte from i on that is not in.
func (l *lexer) run(i int, in func(byte) bool) int {
	for i < len(l.data) && in(l.data[i]) {
		i++
	}
	return i
}

// number reads the number at byte i: an integer in decimal, in octal after
// a 0, or in hex after 0x, or a float with a point, an exponent or both. A
// letter, a digit, _ or a point right after it is refused, as protoc
// refuses one.
func (l *lexer) number(i int) (token, error) {
	t := token{kind: tInt, off: i}
	switch {
	case l.data[i] == '0' && (l.at(i+1) == 'x' || l.at(i+1) == 'X'):
		if t.end = l.run(i+2, isHex); t.end == i+2 {
			return t, l.errorf(i, "0x is followed by no hex digit")
		}
	case l.data[i] == '0' && isDigit(l.at(i+1)):
		t.end = l.run(i+1, isOctal)
	default:
		t = l.fraction(token{kind: tInt, off: i, end: l.run(i, isDigit)})
	}
	return t, l.runsInto(t)
}

// runsInto refuses the number t when a letter, a digit, _ or a point
// follows it.
func (l *lexer) runsInto(t token) error {
	if next := l.at(t.end); isWord(next) || next == '.' {
		return l.errorf(t.off, "a number runs into %q; protoc reads an integer that starts with 0 as octal, and wants a blank between a number and a name", next)
	}
	return nil
}

// fraction is t, an integer's digits, with the point, the digits after it
// and the exponent that follow it, which make it a float.
func (l *lexer) fraction(t token) token {
	if l.at(t.end) == '.' {
		t.kind, t.end = tFloat, l.run(t.end+1, isDigit)
	}
	if e := l.at(t.end); e == 'e' || e == 'E' {
		return l.exponent(t)
	}
	return t
}

// exponent is t with the exponent at its end, an e and a sign or none,
// when digits follow them; with none, the e is not t's.
func (l *lexer) exponent(t token) token {
	j := t.end + 1
	if s := l.at(j); s == '+' || s == '-' {
		j++
	}
	if end := l.run(j, isDigit); end > j {
		t.kind, t.end = tFloat, end
	}
	return t
}

// str reads the string at byte i, up to the quote that closes it, and
// checks its escapes. A line end in it is refused, as protoc refuses one,
// and so is a ", a backquote or a backslash in single quotes:
// emicklei/proto reads a string in single quotes again token by token, and
// would read those another way.
func (l *lexer) str(i int) (token, error) {
	q := l.data[i]
	for j := i + 1; j < len(l.data); j++ {
		if l.data[j] == q {
			return token{kind: tString, off: i, end: j + 1}, nil
		}
		n, err := l.inString(i, j, q)
		if err != nil {
			return token{}, err
		}
		j += n
	}
	return token{}, l.errorf(i, "the string here is never closed")
}

// inString checks byte j of the string at byte i, quoted by q, and
// returns the bytes of the escape it starts, if any, after its backslash.
func (l *lexer) inString(i, j int, q byte) (int, error) {
	c := l.data[j]
	switch {
	case c == '\n':
		return 0, l.errorf(i, "a string runs past the end of its line")
	case c == 0:
		return 0, l.errorf(j, "a NUL byte in a string, which protoc refuses; write it \\0")
	case q == '\'' && (c == '"' || c == '`' || c == '\\'):
		return 0, l.errorf(i, "a string in single quotes holds %q, which errata does not read; write the string in double quotes", c)
	case c == '\\':
		n, err := escapeLen(l.data[j+1:])
		if err != nil {
			return 0, l.errorf(j, "%v", err)
		}
		return n, nil
	}
	return 0, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isOctal(c byte) bool  { return c >= '0' && c <= '7' }
func isWord(c byte) bool   { return isLetter(c) || isDigit(c) }
func isSpace(c byte) bool  { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// isSymbol reports whether c is a printable ASCII byte protoc takes as a
// symbol: any but a blank, a letter, a digit, a quote and a backquote,
// which scan has read before it asks.
func isSymbol(c byte) bool { return c > ' ' && c < 0x7f && c != '`' }
func isHex(c byte) bool    { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
