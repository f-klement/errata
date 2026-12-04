package proto

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// item is a value a file writes: its text as errata returns it, the offset
// it starts at, whether it is literal, and for an option's value the kind
// of its token.
type item struct {
	text    string
	off     int
	literal bool
	kind    byte
}

// simpleEscapes are the escapes of one letter protoc reads in a string,
// each with the byte it stands for.
var simpleEscapes = map[byte]byte{
	'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v',
	'\\': '\\', '?': '?', '\'': '\'', '"': '"',
}

// escapeLen is how many bytes of rest, the bytes after a backslash in a
// string, the escape takes, or why protoc refuses it or errata does not
// read it: one letter of simpleEscapes, one to three octal digits up to
// \377, x and one or two hex digits, u and four, U and eight. A \u or \U
// that names a head surrogate and a \u right after it that names a trail
// surrogate are one escape, one character, as protoc's tokenizer joins
// them.
func escapeLen(rest []byte) (int, error) {
	if len(rest) == 0 {
		return 0, errors.New("a backslash ends the file")
	}
	c := rest[0]
	switch {
	case simpleEscapes[c] != 0:
		return 1, nil
	case isOctal(c):
		n := digits(rest, 0, 3, isOctal)
		if v, _ := strconv.ParseUint(string(rest[:n]), 8, 32); v > 0o377 {
			return 0, errors.New("an octal escape past \\377")
		}
		return n, nil
	case c == 'x' || c == 'X':
		return hexEscape(rest, 1, 2)
	case c == 'u':
		return codeEscape(rest, 4)
	case c == 'U':
		return codeEscape(rest, 8)
	}
	return 0, errors.New("an escape protoc does not read: \\" + strconv.QuoteRune(rune(c)))
}

// digits is how many bytes of rest from at on, at most most, are in.
func digits(rest []byte, at, most int, in func(byte) bool) int {
	n := at
	for n < len(rest) && n-at < most && in(rest[n]) {
		n++
	}
	return n
}

// hexEscape is the length of the escape in rest, its letter and from least
// to most hex digits.
func hexEscape(rest []byte, least, most int) (int, error) {
	n := digits(rest, 1, most, isHex)
	if n-1 < least {
		return 0, errors.New("the escape \\" + string(rest[0]) + " wants " + strconv.Itoa(least) + " hex digits")
	}
	return n, nil
}

// The surrogates of UTF-16: a head and then a trail make one character.
const (
	headSurrogate  = 0xd800
	trailSurrogate = 0xdc00
	pastSurrogates = 0xe000
)

// codeEscape is the length of the code point escape in rest, its letter
// and size hex digits, and of the trail surrogate's \u after it when it
// names a head surrogate. A surrogate with no partner, or a code point past
// U+10FFFF, is refused: protoc writes it as bytes that are not UTF-8.
func codeEscape(rest []byte, size int) (int, error) {
	n, err := hexEscape(rest, size, size)
	if err != nil {
		return 0, err
	}
	v, _ := strconv.ParseUint(string(rest[1:n]), 16, 64)
	if v >= headSurrogate && v < trailSurrogate && trailAt(rest[n:]) {
		return n + 6, nil
	}
	if v > utf8.MaxRune || v >= headSurrogate && v < pastSurrogates {
		return 0, errors.New("the escape \\" + string(rest[:n]) + " names no character UTF-8 can write, as a surrogate with no partner or a code point past U+10FFFF")
	}
	return n, nil
}

// trailAt reports whether rest starts with \u and four hex digits that
// name a trail surrogate.
func trailAt(rest []byte) bool {
	if len(rest) < 6 || rest[0] != '\\' || rest[1] != 'u' || digits(rest, 2, 4, isHex) != 6 {
		return false
	}
	v, _ := strconv.ParseUint(string(rest[2:6]), 16, 32)
	return v >= trailSurrogate && v < pastSurrogates
}

// unquote is the text of a string token as protoc reads it, its escapes
// read: lex has checked each escape already.
func unquote(t string) string {
	body := t[1 : len(t)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		n, _ := escapeLen([]byte(body[i+1:]))
		writeEscape(&b, body[i+1:i+1+n])
		i += n
	}
	return b.String()
}

// writeEscape writes what the escape e, the bytes after its backslash,
// stands for.
func writeEscape(b *strings.Builder, e string) {
	switch {
	case simpleEscapes[e[0]] != 0:
		b.WriteByte(simpleEscapes[e[0]])
	case isOctal(e[0]):
		v, _ := strconv.ParseUint(e, 8, 8)
		b.WriteByte(byte(v))
	case e[0] == 'x' || e[0] == 'X':
		v, _ := strconv.ParseUint(e[1:], 16, 8)
		b.WriteByte(byte(v))
	default:
		b.WriteRune(codePoint(e))
	}
}

// codePoint is the character the escape e, u or U and its hex digits,
// names: with the \u of a trail surrogate after them, the character the
// two surrogates make.
func codePoint(e string) rune {
	size := 5
	if e[0] == 'U' {
		size = 9
	}
	v, _ := strconv.ParseUint(e[1:size], 16, 32)
	if len(e) > size {
		t, _ := strconv.ParseUint(e[size+2:], 16, 32)
		v = 0x10000 + (v-headSurrogate)<<10 + (t - trailSurrogate)
	}
	return rune(v) //nolint:gosec // 32 bits at most, and the lexer refused one past U+10FFFF
}

// intValue is the value of an integer token, read as protoc reads it: hex
// after 0x, octal after a 0, decimal otherwise.
func intValue(t string) (uint64, error) {
	switch {
	case len(t) > 1 && (t[1] == 'x' || t[1] == 'X'):
		return strconv.ParseUint(t[2:], 16, 64)
	case len(t) > 1 && t[0] == '0':
		return strconv.ParseUint(t[1:], 8, 64)
	}
	return strconv.ParseUint(t, 10, 64)
}

// signed is the integer i, after a minus sign when neg, in decimal; -0 is 0.
func signed(i uint64, neg bool) string {
	s := strconv.FormatUint(i, 10)
	if neg && i != 0 {
		return "-" + s
	}
	return s
}
