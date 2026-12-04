package gemspec

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// quote is how a quoted literal reads: its delimiters, which nest when
// open differs from close, whether #{} interpolates in it and escapes are
// a double quoted string's, whether it is a list of words, whether a
// regex's letters follow it, and the kind of its token.
type quote struct {
	open, close byte
	interp      bool
	words       bool
	flags       bool
	kind        kind
}

// dquote is a quote that reads as "" does: %Q, %W, a regex, a command.
func dquote(k kind, open, close byte) quote {
	return quote{open: open, close: close, interp: true, kind: k}
}

// squote is a quote that reads as ” does: %q, %w, %i, %s.
func squote(k kind, open, close byte) quote { return quote{open: open, close: close, kind: k} }

// quoted lexes the literal at start, whose content starts skip bytes after
// it, up to its closing delimiter within limit, and keeps the value of a
// string or a list of words.
func (l *lexer) quoted(q quote, start, skip, limit int) error {
	l.pos = start
	idx := l.emit(q.kind, start)
	l.pos = start + skip
	b := builder{words: q.words, literal: true, at: -1}
	depth := 0
	for done := false; !done; {
		if l.pos >= limit {
			return refuse(start, "the string that starts here is never closed")
		}
		var err error
		if done, err = l.quoteByte(q, &b, &depth, limit); err != nil {
			return err
		}
	}
	if q.flags {
		if err := l.regexEnd(start, l.data[start+skip:l.pos-1]); err != nil {
			return err
		}
	}
	l.toks[idx].end = offset(l.pos)
	if q.kind == kString || q.kind == kWords {
		l.strs = append(l.strs, b.value(start))
		l.toks[idx].str = offset(len(l.strs))
	}
	return nil
}

// quoteByte reads the byte of a literal at l.pos, and reports whether it
// closed the literal.
func (l *lexer) quoteByte(q quote, b *builder, depth *int, limit int) (bool, error) {
	c := l.data[l.pos]
	switch {
	case c == '\\':
		return false, l.quoteEscape(q, b, limit)
	case c == q.close && *depth == 0:
		l.pos++
		return true, nil
	case c == '#' && q.interp:
		return false, l.hash(b, limit)
	case c == '\n' && len(l.pending) > 0:
		return false, refuse(l.pos, "a string crosses the line end of a heredoc's opener, after which the heredoc's body starts")
	}
	if q.open != q.close {
		*depth += nests(c, q)
	}
	b.add(c, l.pos)
	l.pos++
	return false, nil
}

// regexEnd passes over the letters after a regular expression that
// starts at start, and refuses one whose text, body, Onigmo refuses for
// its ( and ) or its [ and ] (paired). Ruby compiles a regular expression
// without #{} when it reads the file, so it refuses the whole file. With
// the letter x, # starts a comment in which a bracket is itself, and the
// reader passes the expression.
func (l *lexer) regexEnd(start int, body []byte) error {
	from := l.pos
	l.pos = identEnd(l.data, l.pos)
	if bytes.IndexByte(l.data[from:l.pos], 'x') >= 0 || paired(body) {
		return nil
	}
	return refuse(start, "the ( and ) or the [ and ] of a regular expression do not pair, so Ruby refuses the file")
}

// paired reports whether the ( and ) and the [ and ] of a regular
// expression's text pair, or the text interpolates, so that Ruby builds
// the expression only when the file runs. A backslash escapes the byte
// after it.
func paired(body []byte) bool {
	var r regexScan
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c == '\\':
			i++
			r.fresh, r.caret = false, false
		case c == '#' && i+1 < len(body) && strings.IndexByte("{@$", body[i+1]) >= 0:
			return true
		case !r.see(c):
			return false
		}
	}
	return r.parens == 0 && r.class == 0
}

// regexScan is how far a pass over a regular expression's text is: the (
// and the [ still open, and whether the byte before opened a [, after
// which ] is itself (fresh), and ^ too when it comes first (caret).
type regexScan struct {
	parens, class int
	fresh, caret  bool
}

// see moves r past c, and reports false for a ) that closes nothing.
// Inside [] a ( or ) is itself.
func (r *regexScan) see(c byte) bool {
	if r.class > 0 {
		r.inClass(c)
		return true
	}
	switch c {
	case '[':
		r.open()
	case '(':
		r.parens++
	case ')':
		r.parens--
	}
	return r.parens >= 0
}

// open opens a [, inside or outside another.
func (r *regexScan) open() {
	r.class++
	r.fresh, r.caret = true, true
}

// inClass moves r past c inside []: a ] closes the innermost [ unless it
// comes right after [ or [^, and a [ opens one more, as [[:alpha:]] does.
func (r *regexScan) inClass(c byte) {
	fresh, caret := r.fresh, r.caret
	r.fresh, r.caret = false, false
	switch {
	case c == '^' && caret:
		r.fresh = true
	case c == ']' && fresh:
	case c == '[':
		r.open()
	case c == ']':
		r.class--
	}
}

// nests is how c moves the depth of brackets in a literal q delimits.
func nests(c byte, q quote) int {
	switch c {
	case q.open:
		return 1
	case q.close:
		return -1
	}
	return 0
}

// hash reads a # in a literal that interpolates: #{ starts code, and #@
// and #$ interpolate a variable, either of which makes the literal one the
// file computes.
func (l *lexer) hash(b *builder, limit int) error {
	d := l.data[:limit]
	if at(d, l.pos+1, '{') {
		b.literal = false
		return l.interpolation(limit)
	}
	if at(d, l.pos+1, '@') || at(d, l.pos+1, '$') {
		b.literal = false
	}
	b.add('#', l.pos)
	l.pos++
	return nil
}

// quoteEscape reads the escape at l.pos in a literal q delimits.
func (l *lexer) quoteEscape(q quote, b *builder, limit int) error {
	if !q.interp {
		l.rawEscape(q, b, limit)
		return nil
	}
	if l.pos+1 >= limit {
		// A backslash that ends the literal's text escapes nothing: a
		// string goes on to say it is never closed, and a heredoc's body
		// is not one the reader vouches for.
		b.literal = false
		l.pos = limit
		return nil
	}
	end, ok := escapeEnd(l.data[:limit], l.pos)
	if !ok {
		return refuse(l.pos, "an escape Ruby does not read")
	}
	if text, ok := decodeEscape(l.data[l.pos:end], q.words); ok {
		b.keep(text, l.pos)
	} else {
		b.literal = false
	}
	l.pos = end
	return nil
}

// rawEscape reads a backslash in a literal that reads as ” does: before a
// backslash or a delimiter, and in a list of words before white space, it
// is that byte; before anything else it is itself.
func (l *lexer) rawEscape(q quote, b *builder, limit int) {
	n := l.pos + 1
	if n < limit {
		if c := l.data[n]; c == '\\' || c == q.open || c == q.close || q.words && (isSpace(c) || c == '\n') {
			b.keep(string([]byte{c}), l.pos)
			l.pos = n + 1
			return
		}
	}
	b.keep(`\`, l.pos)
	l.pos++
}

// escapeEnd is the end of the escape whose backslash is at i in a literal
// that reads as "" does, and false for one Ruby refuses: \u without four
// hex digits or a closed {} of them, \x without one.
func escapeEnd(d []byte, i int) (int, bool) {
	j := i + 1
	if j >= len(d) {
		return len(d), true
	}
	switch d[j] {
	case 'u':
		return unicodeEnd(d, j+1)
	case 'x':
		return hexEnd(d, j+1, 1, 2)
	case 'c':
		return controlEnd(d, j+1)
	case 'C', 'M':
		if at(d, j+1, '-') {
			return controlEnd(d, j+2)
		}
	}
	return j + runeLen(d, j), true
}

// unicodeEnd is the end of a \u escape whose digits start at k.
func unicodeEnd(d []byte, k int) (int, bool) {
	if !at(d, k, '{') {
		return hexEnd(d, k, 4, 4)
	}
	e := k + 1
	for e < len(d) && (isHex(d[e]) || d[e] == ' ' || d[e] == '\t') {
		e++
	}
	return e + 1, at(d, e, '}')
}

// hexEnd is the end of the hex digits at k, from least to most of them.
func hexEnd(d []byte, k, least, most int) (int, bool) {
	e := k
	for e < len(d) && e-k < most && isHex(d[e]) {
		e++
	}
	return e, e-k >= least
}

func isHex(c byte) bool { return isDigit(c) || (c|0x20) >= 'a' && (c|0x20) <= 'f' }

// controlEnd is the end of a control or meta escape whose character starts
// at k: \c, \C- and \M- may follow one another before the character, which
// may itself be an escape.
func controlEnd(d []byte, k int) (int, bool) {
	for at(d, k, '\\') {
		switch {
		case at(d, k+1, 'c'):
			k += 2
		case (at(d, k+1, 'C') || at(d, k+1, 'M')) && at(d, k+2, '-'):
			k += 3
		default:
			return escapeEnd(d, k)
		}
	}
	return min(k+runeLen(d, k), len(d)), true
}

// simpleEscapes are the escapes of a letter Ruby reads as a character.
var simpleEscapes = map[byte]string{
	'a': "\a", 'b': "\b", 'e': "\x1b", 'f': "\f", 'n': "\n", 'r': "\r", 's': " ", 't': "\t", 'v': "\v",
}

// decodeEscape is the text of esc, an escape in a literal that reads as ""
// does, and false for one the reader does not decode: octal, hex, control
// and meta escapes, a backslash before a CR, and before a line end in a
// list of words. Before a line end in a string the backslash joins the
// lines; before any other character it is that character, so \q is q.
func decodeEscape(esc []byte, words bool) (string, bool) {
	c := esc[1]
	if s, ok := simpleEscapes[c]; ok {
		return s, true
	}
	switch {
	case c == 'u':
		return decodeUnicode(esc[2:])
	case c == '\n':
		return "", !words
	case c >= '0' && c <= '7', c == '\r', c == 'x', c == 'c', c == 'C', c == 'M':
		return "", false
	}
	return string(esc[1:]), true
}

// decodeUnicode is the text of a \u escape's digits, four hex digits or
// {} of them, and false for no code point or one that is not a character.
func decodeUnicode(digits []byte) (string, bool) {
	if digits[0] != '{' {
		return codePoint(string(digits))
	}
	var out []byte
	fields := 0
	for _, f := range splitBlanks(digits[1 : len(digits)-1]) {
		r, ok := codePoint(f)
		if !ok {
			return "", false
		}
		out = append(out, r...)
		fields++
	}
	return string(out), fields > 0
}

// splitBlanks splits d at spaces and tabs.
func splitBlanks(d []byte) []string {
	var out []string
	start := -1
	for i := 0; i <= len(d); i++ {
		blank := i == len(d) || d[i] == ' ' || d[i] == '\t'
		switch {
		case blank && start >= 0:
			out = append(out, string(d[start:i]))
			start = -1
		case !blank && start < 0:
			start = i
		}
	}
	return out
}

// codePoint is the character hex names, and false for none: more than six
// digits, past U+10FFFF, or a surrogate.
func codePoint(hex string) (string, bool) {
	n, err := strconv.ParseUint(hex, 16, 24)
	r := rune(n)
	if err != nil || len(hex) > 6 || !utf8.ValidRune(r) {
		return "", false
	}
	return string(r), true
}

// builder collects the value of a string or a list of words.
type builder struct {
	words   bool
	literal bool
	text    []byte
	at      int // where the word being read starts, -1 when none is
	parts   []part
}

// add adds the byte c, at offset at; in a list of words white space ends a
// word.
func (b *builder) add(c byte, at int) {
	if b.words && (isSpace(c) || c == '\n') {
		b.cut()
		return
	}
	b.keep(string([]byte{c}), at)
}

// keep adds text an escape at at gives, white space or not.
func (b *builder) keep(text string, at int) {
	if b.at < 0 {
		b.at = at
	}
	b.text = append(b.text, text...)
}

// cut ends the word being read.
func (b *builder) cut() {
	if b.at >= 0 {
		b.parts = append(b.parts, part{text: string(b.text), at: b.at})
		b.text, b.at = b.text[:0], -1
	}
}

// value is what b collected, for a literal that starts at start.
func (b *builder) value(start int) strval {
	switch {
	case !b.literal:
		return strval{}
	case b.words:
		b.cut()
		return strval{literal: true, parts: b.parts}
	}
	return strval{literal: true, parts: []part{{text: string(b.text), at: start}}}
}
