package dotenv

import (
	"strings"
	"unicode/utf8"
)

// Each loader's language has its own white space, which its regular
// expressions' \s and its trim read. Each set below was listed from the
// language itself, every code point tested against \s, on 2026-11-28:
// node 24.10.0, Python 3.13.5 and Ruby 3.3.14.

// isJSSpace reports whether r is white space to JavaScript: \s in a regular
// expression and String.prototype.trim read the same set.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// isPySpace reports whether r is white space to Python: \s in a str
// pattern, and str.isspace, which rstrip strips.
func isPySpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', 0x1c, 0x1d, 0x1e, 0x1f, ' ', 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// isPyInlineSpace is [^\S\r\n]: white space to Python that ends no line.
func isPyInlineSpace(r rune) bool { return r != '\n' && r != '\r' && isPySpace(r) }

// isRubySpace reports whether b is white space to Ruby's \s, which is ASCII
// alone.
func isRubySpace(b byte) bool {
	switch b {
	case '\t', '\n', '\v', '\f', '\r', ' ':
		return true
	}
	return false
}

// isWord is \w in JavaScript and Ruby, which is ASCII alone in both.
func isWord(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// isNodeKey is a byte of dotenv's key, [\w.-].
func isNodeKey(b byte) bool { return isWord(b) || b == '.' || b == '-' }

// isRubyKey is a byte of ruby's dotenv's key, [\w.].
func isRubyKey(b byte) bool { return isWord(b) || b == '.' }

// isPythonUnquotedKeyStop is a character python-dotenv's unquoted key,
// [^=\#\s]+, cannot hold.
func isPythonUnquotedKeyStop(r rune) bool { return r == '=' || r == '#' || isPySpace(r) }

// skipRunes is the offset of the first rune at or after i in s that is not
// one is accepts.
func skipRunes(s string, i int, is func(rune) bool) int {
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if !is(r) {
			return i
		}
		i += n
	}
	return i
}

// lineEnd is the offset of the LF that ends the line i is on, or len(s).
func lineEnd(s string, i int) int {
	if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(s)
}
