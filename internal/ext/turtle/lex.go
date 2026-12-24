package turtle

import (
	"strings"
	"unicode/utf8"
)

// The terminals of RDF 1.1 Turtle (W3C Recommendation, 2014-02-25, section
// 6.5), each read from the parser's place. A reader returns the text the
// terminal stands for, escapes decoded, and leaves the place after it; a
// terminal the bytes break is an error at the byte that breaks it.

// span is a range of code points, both ends included.
type span struct{ lo, hi rune }

// pnCharsBase is PN_CHARS_BASE, rule [163s].
var pnCharsBase = []span{
	{'A', 'Z'}, {'a', 'z'}, {0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D},
	{0x37F, 0x1FFF}, {0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF},
	{0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF},
}

// pnCharsExtra are what PN_CHARS, rule [166s], adds to PN_CHARS_U besides
// '-' and the digits.
var pnCharsExtra = []span{{0xB7, 0xB7}, {0x300, 0x36F}, {0x203F, 0x2040}}

func inSpans(r rune, spans []span) bool {
	for _, s := range spans {
		if r >= s.lo && r <= s.hi {
			return true
		}
	}
	return false
}

func isBase(r rune) bool { return inSpans(r, pnCharsBase) }

// isCharsU is PN_CHARS_U, rule [164s].
func isCharsU(r rune) bool { return r == '_' || isBase(r) }

// isChars is PN_CHARS, rule [166s].
func isChars(r rune) bool {
	return isCharsU(r) || r == '-' || isDigit(r) || inSpans(r, pnCharsExtra)
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isHex(c byte) bool {
	return isDigit(rune(c)) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// localEscapes are the characters PN_LOCAL_ESC, rule [172s], escapes with a
// backslash, which the name drops.
const localEscapes = "_~.-!$&'()*+,;=/?#@%"

// notInIRI are the characters IRIREF, rule [18], refuses besides those up
// to U+0020, written or escaped alike.
const notInIRI = "<>\"{}|^`\\"

// peek is the code point at the place, and its size; 0 at the end.
func (p *parser) peek() (rune, int) {
	if p.pos >= len(p.data) {
		return 0, 0
	}
	return utf8.DecodeRune(p.data[p.pos:])
}

// at says whether the byte at the place is c.
func (p *parser) at(c byte) bool { return p.pos < len(p.data) && p.data[p.pos] == c }

// atOffset says whether the byte i bytes past the place is c.
func (p *parser) atOffset(i int, c byte) bool {
	return p.pos+i < len(p.data) && p.data[p.pos+i] == c
}

// skipSpace passes white space, WS of rule [161s], and comments, which run
// from # to the end of the line.
func (p *parser) skipSpace() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		case '#':
			for p.pos < len(p.data) && p.data[p.pos] != '\n' && p.data[p.pos] != '\r' {
				p.pos++
			}
		default:
			return
		}
	}
}

// iriRef reads IRIREF, rule [18], at a <, and returns the IRI as written,
// its \u and \U escapes decoded.
func (p *parser) iriRef() (string, error) {
	start := p.pos
	p.pos++
	var b strings.Builder
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch {
		case c == '>':
			p.pos++
			return b.String(), nil
		case c == '\\':
			r, err := p.iriEscape(start)
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		case notIRIChar(rune(c)):
			return "", p.errAt(p.pos, "an IRI holds %q, which an IRI may not hold", c)
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
	return "", p.errAt(start, "an IRI opens with < and no > closes it")
}

// iriEscape reads a UCHAR in the IRI that opens at start, which may not
// escape a character the IRI may not hold written.
func (p *parser) iriEscape(start int) (rune, error) {
	r, err := p.uchar()
	if err == nil && notIRIChar(r) {
		return 0, p.errAt(start, "an IRI holds the escape of %q, which an IRI may not hold", r)
	}
	return r, err
}

// notIRIChar says whether an IRIREF may not hold r.
func notIRIChar(r rune) bool { return r <= ' ' || strings.ContainsRune(notInIRI, r) }

// uchar reads UCHAR, rule [26], at a backslash: \u and four hex digits or
// \U and eight. The code point must be a character: not a surrogate, and
// at most U+10FFFF.
func (p *parser) uchar() (rune, error) {
	start := p.pos
	n := 0
	switch {
	case p.atOffset(1, 'u'):
		n = 4
	case p.atOffset(1, 'U'):
		n = 8
	default:
		return 0, p.errAt(start, "a backslash here starts \\u or \\U and four or eight hex digits")
	}
	var r rune
	for i := range n {
		if p.pos+2+i >= len(p.data) || !isHex(p.data[p.pos+2+i]) {
			return 0, p.errAt(start, "\\%c takes %d hex digits", p.data[p.pos+1], n)
		}
		r = r<<4 | rune(hexValue(p.data[p.pos+2+i]))
	}
	if !utf8.ValidRune(r) {
		return 0, p.errAt(start, "the escape names U+%X, which is no character", r)
	}
	p.pos += 2 + n
	return r, nil
}

func hexValue(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// echar is what ECHAR, rule [159s], escapes: the character after the
// backslash, or 0 for one it does not.
func echar(c byte) rune {
	switch c {
	case 't':
		return '\t'
	case 'b':
		return '\b'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 'f':
		return '\f'
	case '"', '\'', '\\':
		return rune(c)
	}
	return 0
}

// escape reads an escape in a string, ECHAR or UCHAR, at a backslash.
func (p *parser) escape() (rune, error) {
	if r := echar(p.byteAfter()); r != 0 {
		p.pos += 2
		return r, nil
	}
	return p.uchar()
}

// byteAfter is the byte after the place, or 0 at the end.
func (p *parser) byteAfter() byte {
	if p.pos+1 < len(p.data) {
		return p.data[p.pos+1]
	}
	return 0
}

// str reads a string at a quote, rules [22] to [25]: one quote, or three
// of them for a long string, which may hold line ends.
func (p *parser) str() (string, error) {
	q := p.data[p.pos]
	if p.atOffset(1, q) && p.atOffset(2, q) {
		return p.longStr(q)
	}
	return p.shortStr(q)
}

// shortStr reads STRING_LITERAL_QUOTE or STRING_LITERAL_SINGLE_QUOTE.
func (p *parser) shortStr(q byte) (string, error) {
	start := p.pos
	p.pos++
	var b strings.Builder
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch c {
		case q:
			p.pos++
			return b.String(), nil
		case '\n', '\r':
			return "", p.errAt(start, "a string in single quotes holds a line end; write \\n, or three quotes for a long string")
		case '\\':
			r, err := p.escape()
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
	return "", p.errAt(start, "a string opens with %c and nothing closes it", q)
}

// longStr reads STRING_LITERAL_LONG_QUOTE or
// STRING_LITERAL_LONG_SINGLE_QUOTE. Three quotes end it wherever they
// stand, as the rule reads: a quote before them is a fourth that starts
// the next terminal.
func (p *parser) longStr(q byte) (string, error) {
	start := p.pos
	p.pos += 3
	var b strings.Builder
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch {
		case c == q && p.atOffset(1, q) && p.atOffset(2, q):
			p.pos += 3
			return b.String(), nil
		case c == '\\':
			r, err := p.escape()
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
	return "", p.errAt(start, "a long string opens with %s and nothing closes it", strings.Repeat(string(q), 3))
}

// langTag reads LANGTAG, rule [144s], after its @: letters, then any
// number of parts of a - and letters or digits.
func (p *parser) langTag() (string, error) {
	start := p.pos
	p.pos++
	if !p.letters(false) {
		return "", p.errAt(start, "a language tag starts with a letter after its @")
	}
	for p.at('-') {
		p.pos++
		if !p.letters(true) {
			return "", p.errAt(start, "a part of a language tag after - holds a letter or a digit")
		}
	}
	return string(p.data[start+1 : p.pos]), nil
}

// letters passes ASCII letters, and digits too when digits is set, and
// says whether there was one.
func (p *parser) letters(digits bool) bool {
	from := p.pos
	for p.pos < len(p.data) && (isLetter(p.data[p.pos]) || (digits && isDigit(rune(p.data[p.pos])))) {
		p.pos++
	}
	return p.pos > from
}

// number reads INTEGER, DECIMAL or DOUBLE, rules [19] to [21], and returns
// its text as written and its datatype. A . that no digit or exponent
// follows ends the statement, not the number.
func (p *parser) number() (string, string, error) {
	start := p.pos
	if p.at('+') || p.at('-') {
		p.pos++
	}
	whole := p.digits()
	dt := p.fraction(whole)
	if n := p.exponentAt(p.pos); n > 0 && (whole || dt == xsdDecimal) {
		p.pos += n
		dt = xsdDouble
	}
	if !whole && dt == xsdInteger {
		return "", "", p.errAt(start, "a number has no digit")
	}
	return string(p.data[start:p.pos]), dt, nil
}

// fraction passes a number's . and the digits after it, and says
// xsdDecimal when it did: a . that an exponent follows after digits, as in
// 1.e3, is passed too and leaves the number xsdInteger until its exponent.
func (p *parser) fraction(whole bool) string {
	if p.at('.') && p.pos+1 < len(p.data) && isDigit(rune(p.data[p.pos+1])) {
		p.pos++
		p.digits()
		return xsdDecimal
	}
	if whole && p.at('.') && p.exponentAt(p.pos+1) > 0 {
		p.pos++
	}
	return xsdInteger
}

// digits passes [0-9]* and says whether there was one.
func (p *parser) digits() bool {
	from := p.pos
	for p.pos < len(p.data) && isDigit(rune(p.data[p.pos])) {
		p.pos++
	}
	return p.pos > from
}

// exponentAt is the size of EXPONENT, rule [154s], at i: an e or E, a sign
// or none, and digits; 0 where none is.
func (p *parser) exponentAt(i int) int {
	if i >= len(p.data) || (p.data[i] != 'e' && p.data[i] != 'E') {
		return 0
	}
	j := i + 1
	if j < len(p.data) && (p.data[j] == '+' || p.data[j] == '-') {
		j++
	}
	k := p.digitsAt(j)
	if k == j {
		return 0
	}
	return k - i
}

// digitsAt is the index after the digits at k.
func (p *parser) digitsAt(k int) int {
	for k < len(p.data) && isDigit(rune(p.data[k])) {
		k++
	}
	return k
}

// prefix reads PN_PREFIX, rule [167s], or nothing: a PN_CHARS_BASE, then
// PN_CHARS and dots, never ending on a dot. It returns the text, which a
// colon after it makes a prefix and anything else a bare word such as a.
func (p *parser) prefix() string {
	start := p.pos
	if r, n := p.peek(); n == 0 || !isBase(r) {
		return ""
	}
	end := p.pos
	for {
		r, n := p.peek()
		if n == 0 || !isChars(r) && r != '.' {
			break
		}
		p.pos += n
		if r != '.' {
			end = p.pos
		}
	}
	p.pos = end
	return string(p.data[start:end])
}

// local reads PN_LOCAL, rule [168s], after a prefixed name's colon, or
// nothing, and returns the name with its PN_LOCAL_ESC escapes dropped and
// its %XX kept. It never ends on a dot that is not escaped.
func (p *parser) local() (string, error) {
	var b []byte
	end, kept := p.pos, 0
	for first := true; ; first = false {
		r, n := p.peek()
		ok, err := p.localChar(r, n, first)
		if err != nil || !ok {
			p.pos = end
			return string(b[:kept]), err
		}
		if r == '\\' {
			b = append(b, p.data[p.pos+1])
			p.pos += 2
		} else {
			b = append(b, p.data[p.pos:p.pos+n]...)
			p.pos += n
		}
		if r != '.' {
			end, kept = p.pos, len(b)
		}
	}
}

// localChar says whether r, of size n, goes on a PN_LOCAL, first when it
// would be its first character. A backslash must escape one of
// localEscapes, and a % takes two hex digits.
func (p *parser) localChar(r rune, n int, first bool) (bool, error) {
	switch {
	case n == 0:
		return false, nil
	case r == '\\':
		return p.localEscape()
	case r == '%':
		return p.percent()
	case r == ':' || isCharsU(r) || isDigit(r):
		return true, nil
	}
	return !first && (r == '.' || isChars(r)), nil
}

// localEscape checks PN_LOCAL_ESC, rule [172s], at a backslash.
func (p *parser) localEscape() (bool, error) {
	if !strings.ContainsRune(localEscapes, rune(p.byteAfter())) {
		return false, p.errAt(p.pos, "a backslash in a name escapes one of %s", localEscapes)
	}
	return true, nil
}

// percent checks PERCENT, rule [170s], at a %.
func (p *parser) percent() (bool, error) {
	if p.pos+2 >= len(p.data) || !isHex(p.data[p.pos+1]) || !isHex(p.data[p.pos+2]) {
		return false, p.errAt(p.pos, "a %% in a name takes two hex digits")
	}
	return true, nil
}

// blankLabel reads BLANK_NODE_LABEL, rule [141s], at _: and returns the
// label after the colon.
func (p *parser) blankLabel() (string, error) {
	start := p.pos
	p.pos += 2
	if r, n := p.peek(); n == 0 || !isCharsU(r) && !isDigit(r) {
		return "", p.errAt(start, "a blank node label starts with a letter, a digit or _ after _:")
	}
	end := p.pos
	for {
		r, n := p.peek()
		if n == 0 || !isChars(r) && r != '.' {
			break
		}
		p.pos += n
		if r != '.' {
			end = p.pos
		}
	}
	p.pos = end
	return string(p.data[start+2 : end]), nil
}
