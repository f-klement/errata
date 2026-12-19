package meson

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// The kinds of a token, as mesonbuild/mparser.py's Lexer names them.
const (
	tEOF = iota
	tEOL
	tName
	tKeyword
	tString
	tFString
	tNumber
	tPunct
)

// keywords are the names Meson's lexer reads as keywords and never as an
// identifier. testcase and endtestcase are keywords only in Meson's own
// unit tests.
var keywords = map[string]bool{
	"true": true, "false": true, "if": true, "else": true, "elif": true, "endif": true,
	"and": true, "or": true, "not": true, "foreach": true, "endforeach": true, "in": true,
	"continue": true, "break": true,
}

// puncts are the operators of two bytes and then of one, in the order the
// lexer tries them.
var puncts = []string{"+=", "==", "!=", "<=", ">=", "(", ")", "[", "]", "{", "}", ",", ".", "+", "-", "*", "%", "/", ":", "=", "<", ">", "?"}

// token is one token of a file: its kind, the bytes it spans and its text.
// For a string the text is its value, with the escapes Meson decodes
// decoded, and literal says whether errata decoded every one; for a
// number it is the number in decimal; for a keyword, a name or an
// operator, the token as written.
type token struct {
	kind    int
	lo, hi  int
	text    string
	literal bool
	// escaped says the string holds an escape outside modelledEscape,
	// which makes no value of the file literal.
	escaped bool
}

// errAt is an error at an offset of the file, which read names by its
// line.
type errAt struct {
	off int
	msg string
}

func (e *errAt) Error() string { return e.msg }

func errorAt(off int, format string, args ...any) error {
	return &errAt{off, fmt.Sprintf(format, args...)}
}

// lex is the tokens of data, ending in tEOF, as Meson's lexer reads them,
// or an error where the lexer stops. A CR, alone or before a LF, is a line
// end, since Meson reads the file with Python's universal newlines. Like
// Meson's, it drops a line end inside parentheses, brackets or braces,
// counting each kind apart, so a count a closer took below 0 drops none.
func lex(data []byte) ([]token, error) {
	var out []token
	open := map[string]int{}
	for i := 0; i < len(data); {
		t, err := next(data, i)
		if err != nil {
			return nil, err
		}
		i = t.hi
		if t.kind == tPunct {
			countBracket(open, t.text)
		}
		if t.kind < 0 || t.kind == tEOL && (open["("] > 0 || open["["] > 0 || open["{"] > 0) {
			continue
		}
		out = append(out, t)
	}
	return append(out, token{kind: tEOF, lo: len(data), hi: len(data)}), nil
}

// next is the token at i, or one of kind -1 for the blanks, comments and
// continued line ends Meson's lexer drops.
func next(data []byte, i int) (token, error) {
	switch data[i] {
	case ' ', '\t':
		return token{kind: -1, lo: i, hi: i + 1}, nil
	case '\n', '\r':
		return token{kind: tEOL, lo: i, hi: lineend.Next(data, i)}, nil
	case '#':
		return token{kind: -1, lo: i, hi: lineEnd(data, i)}, nil
	case '\\':
		return continued(data, i)
	case '\'':
		return str(data, i)
	case '"':
		return token{}, errorAt(i, "a double quote, which Meson does not read as a string")
	}
	return word(data, i)
}

// word is the f-string, name, number or punctuation at i.
func word(data []byte, i int) (token, error) {
	c := data[i]
	switch {
	case c == 'f' && i+1 < len(data) && data[i+1] == '\'':
		return fstring(data, i)
	case isNameStart(c):
		return name(data, i), nil
	case isDigit(c):
		return number(data, i), nil
	}
	for _, p := range puncts {
		if strings.HasPrefix(string(data[i:min(i+2, len(data))]), p) {
			return token{kind: tPunct, lo: i, hi: i + len(p), text: p}, nil
		}
	}
	r, _ := utf8.DecodeRune(data[i:])
	return token{}, errorAt(i, "%s, which Meson's lexer does not read outside a string", strconv.QuoteRune(r))
}

// closers are the bracket each closing one closes.
var closers = map[string]string{")": "(", "]": "[", "}": "{"}

// countBracket counts an opening bracket up and a closing one down.
func countBracket(open map[string]int, p string) {
	if o, ok := closers[p]; ok {
		open[o]--
	} else if p == "(" || p == "[" || p == "{" {
		open[p]++
	}
}

// lineEnd is the offset of the line end at or after i, or the file's end.
func lineEnd(data []byte, i int) int {
	for i < len(data) && data[i] != '\n' && data[i] != '\r' {
		i++
	}
	return i
}

// continued reads a \ that continues the line: blanks and a comment may
// stand between it and the line end, which the lexer drops with it.
func continued(data []byte, i int) (token, error) {
	j := i + 1
	for j < len(data) && (data[j] == ' ' || data[j] == '\t') {
		j++
	}
	if j < len(data) && data[j] == '#' {
		j = lineEnd(data, j)
	}
	if j == len(data) || data[j] != '\n' && data[j] != '\r' {
		return token{}, errorAt(i, `a \ that continues no line: only blanks and a comment may follow it on its line`)
	}
	return token{kind: -1, lo: i, hi: lineend.Next(data, j)}, nil
}

// name reads an identifier or a keyword.
func name(data []byte, i int) token {
	j := i + 1
	for j < len(data) && isNameByte(data[j]) {
		j++
	}
	t := token{kind: tName, lo: i, hi: j, text: string(data[i:j])}
	if keywords[t.text] {
		t.kind = tKeyword
	}
	return t
}

// number reads a number as Meson's lexer does: 0, a decimal that starts
// with another digit, or 0b, 0o or 0x and digits of that base. A 0 before
// another digit is a number of its own. The text is the number in decimal;
// one past int64 is not literal.
func number(data []byte, i int) token {
	if data[i] != '0' {
		return digits(data, i, i, 10)
	}
	base := prefixBase(data, i)
	if base == 10 || !isDigitOf(data[i+2], base) {
		return token{kind: tNumber, lo: i, hi: i + 1, text: "0", literal: true}
	}
	return digits(data, i, i+2, base)
}

// prefixBase is the base a 0 at i and the letter after it name, b, o or x
// in either case, when a byte follows the letter; 10 otherwise.
func prefixBase(data []byte, i int) int {
	if i+2 >= len(data) {
		return 10
	}
	switch data[i+1] | 0x20 {
	case 'b':
		return 2
	case 'o':
		return 8
	case 'x':
		return 16
	}
	return 10
}

// digits reads the number written from i whose digits of base start at
// from.
func digits(data []byte, i, from, base int) token {
	j := from
	for j < len(data) && isDigitOf(data[j], base) {
		j++
	}
	n, err := strconv.ParseInt(string(data[from:j]), base, 64)
	if err != nil {
		return token{kind: tNumber, lo: i, hi: j, text: string(data[i:j])}
	}
	return token{kind: tNumber, lo: i, hi: j, text: strconv.FormatInt(n, 10), literal: true}
}

// isDigitOf reports whether c is a digit of base 2, 8, 10 or 16.
func isDigitOf(c byte, base int) bool {
	switch base {
	case 2:
		return c == '0' || c == '1'
	case 8:
		return c >= '0' && c <= '7'
	case 16:
		return isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'f'
	}
	return isDigit(c)
}

// fstring reads an f-string, which Meson formats from variables and so is
// never literal: one between single quotes or a multiline one.
func fstring(data []byte, i int) (token, error) {
	if hasTriple(data, i+1) {
		t, err := triple(data, i+1)
		t.lo, t.kind, t.literal = i, tFString, false
		return t, err
	}
	t, err := str(data, i+1)
	t.lo, t.kind, t.literal = i, tFString, false
	return t, err
}

// hasTriple reports whether three single quotes start at i.
func hasTriple(data []byte, i int) bool {
	return strings.HasPrefix(string(data[i:min(i+3, len(data))]), "'''")
}

// str reads a string at i: a multiline one when three single quotes start there, else one
// between single quotes, with Meson's escapes. Meson reads a file with
// Python's universal newlines, so a line end in the string is a LF.
func str(data []byte, i int) (token, error) {
	if hasTriple(data, i) {
		return triple(data, i)
	}
	var b strings.Builder
	literal := true
	for j := i + 1; ; {
		if j == len(data) {
			return token{}, errorAt(i, "a string that no ' closes")
		}
		if data[j] == '\'' {
			return token{kind: tString, lo: i, hi: j + 1, text: b.String(), literal: literal, escaped: !literal}, nil
		}
		n, ok, err := strByte(data, j, &b)
		if err != nil {
			return token{}, err
		}
		literal = literal && ok
		j += n
	}
}

// strByte writes what the string's text at j stands for to b and returns
// its length and whether errata decoded it as Meson does: a line end as
// a LF, an escape, or the byte itself.
func strByte(data []byte, j int, b *strings.Builder) (int, bool, error) {
	switch data[j] {
	case '\n', '\r':
		b.WriteByte('\n')
		return lineend.Next(data, j) - j, true, nil
	case '\\':
		return escape(data, j, b)
	}
	b.WriteByte(data[j])
	return 1, true, nil
}

// triple reads a multiline string, which Meson reads as written, escapes
// and all, with each line end as a LF.
func triple(data []byte, i int) (token, error) {
	end := strings.Index(string(data[i+3:]), "'''")
	if end < 0 {
		return token{}, errorAt(i, "a ''' that no ''' closes")
	}
	hi := i + 3 + end + 3
	return token{kind: tString, lo: i, hi: hi, text: string(lineend.Fold(data[i+3 : hi-3])), literal: true}, nil
}

// simpleEscapes are the escapes of one byte after \ that Meson decodes,
// each with the byte it stands for.
var simpleEscapes = map[byte]byte{'\\': '\\', '\'': '\'', 'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}

// escape writes the escape at j to b and returns its length and whether
// errata decoded it as Meson does, which it does for the escapes of the
// model alone: \\, \', \a, \b, \f, \n, \r, \t and \v, which Meson 1.7.0 and
// 1.12.1 decode alike, and a \ before any byte that starts no escape of
// theirs, which both keep with the byte after it. Python's numeric and
// named escapes, \x, \u, \U, \N and an octal, are outside the model: Meson
// decodes them with Python's codec, which refuses some, such as \N{NOPE}
// or \U00110000, and fails the whole file, so such an escape makes no
// value of it literal (escapesWhy). A \ before the line end or the file's
// end is an error, which Meson's lexer gives too.
func escape(data []byte, j int, b *strings.Builder) (int, bool, error) {
	if j+1 == len(data) || data[j+1] == '\n' || data[j+1] == '\r' {
		return 0, false, errorAt(j, "a \\ before the end of its line in a string, which Meson refuses")
	}
	c := data[j+1]
	if d, ok := simpleEscapes[c]; ok {
		b.WriteByte(d)
		return 2, true, nil
	}
	if numericEscape(c) {
		b.WriteString(`\`)
		return 1, false, nil
	}
	_, size := utf8.DecodeRune(data[j+1:])
	b.Write(data[j : j+1+size])
	return 1 + size, true, nil
}

// numericEscape reports whether \ and c start an escape of Python's that
// names a character by its number or name: \x, \u, \U, \N or an octal,
// each outside the model.
func numericEscape(c byte) bool {
	return strings.IndexByte("xuUN01234567", c) >= 0
}

func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
func isNameStart(c byte) bool { return c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z' }
func isNameByte(c byte) bool  { return isNameStart(c) || isDigit(c) }
