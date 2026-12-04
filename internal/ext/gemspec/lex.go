package gemspec

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// kind is what a token is.
type kind uint8

const (
	kLine    kind = iota // a line end, where a statement may end
	kIdent               // a name that starts lower case or with _, keywords among them, with its ? or ! after it
	kConst               // a name that starts upper case
	kVar                 // @x, @@x or $x
	kNumber              // a number
	kLabel               // name: in a hash or a call's arguments
	kString              // a string: '', "", %q, %Q and %()
	kWords               // a list of words: %w and %W
	kHeredoc             // the opener of a heredoc, such as <<~EOS; its body is not a token
	kOther               // a value the reader never reads: a symbol, a regex, a command, a character, %i, %I, %s, %r, %x
	kOp                  // an operator, a bracket, a comma or ;
)

// The flags of a token.
const (
	fSpace    = 1 << iota // white space comes before it
	fAfterDot             // it follows . or &., so a name is a method's
)

// token is one token of a file: its bytes, start to end, and for a string
// or a list of words the index after its value in lexer.strs (0 for
// none). level is 0 in the file's code and one more in each #{} the token
// sits in.
type token struct {
	start, end int32
	str        int32
	kind       kind
	level      uint8
	flags      uint8
}

// strval is the value of a string or a list of words. It is literal when
// the file writes it with no interpolation and with only escapes the
// reader decodes; parts is then its text, one part for a string and one
// for each word.
type strval struct {
	literal bool
	parts   []part
}

// part is the text of a string or a word, and the byte it starts at.
type part struct {
	text string
	at   int
}

// refusal is a file the reader refuses, at a byte of it.
type refusal struct {
	at  int
	msg string
}

func (r *refusal) Error() string { return r.msg }

// refuse is a refusal at byte at.
func refuse(at int, msg string) *refusal { return &refusal{at: at, msg: msg} }

// maxLevel is how deep #{} may nest, refused past it so a hostile file
// cannot recurse without bound.
const maxLevel = 32

// heredoc is a heredoc whose opener the current line holds and whose body
// starts on the next line.
type heredoc struct {
	id     string
	indent bool // <<- or <<~: the terminator may be indented
	interp bool // its body may hold #{}
	at     int  // its opener
}

// lexer reads a file's tokens as Ruby does.
type lexer struct {
	data    []byte
	pos     int
	level   uint8
	space   bool
	toks    []token
	strs    []strval
	prev    []int // the last token at each level, -1 for none
	last    []int // the last token at each level that is not a line end
	pending []heredoc
}

// lex reads the tokens of data, a gemspec, to its end or to __END__, or
// refuses it where Ruby would not read it, or where the reader cannot tell
// how Ruby reads it.
func lex(data []byte) ([]token, []strval, error) {
	if len(data) > maxOffset {
		return nil, nil, refuse(0, "the file is over 2 GiB, more than the reader counts offsets in")
	}
	l := &lexer{data: data, prev: []int{-1}, last: []int{-1}}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		l.pos = 3
	}
	if err := l.lineStart(); err != nil {
		return nil, nil, err
	}
	if err := l.code(len(data), false); err != nil {
		return nil, nil, err
	}
	if len(l.pending) > 0 {
		return nil, nil, refuse(l.pending[0].at, "the file ends on the line of a heredoc's opener, before its body")
	}
	return l.toks, l.strs, nil
}

// text is the bytes of t.
func (l *lexer) text(t token) string { return string(l.data[t.start:t.end]) }

// code lexes code up to limit, or for an interpolation up to the } that
// closes it, which it consumes.
func (l *lexer) code(limit int, interp bool) error {
	open := l.pos - 2
	braces := 0
	for l.pos < limit {
		done, err := l.step(limit, interp, &braces)
		if err != nil || done {
			return err
		}
	}
	if interp {
		return refuse(open, "#{ is never closed")
	}
	return nil
}

// step lexes what starts at l.pos: white space, a line end, a comment, the
// end of the script, the } that closes an interpolation, or a token.
func (l *lexer) step(limit int, interp bool, braces *int) (bool, error) {
	c := l.data[l.pos]
	switch {
	case isBlank(c):
		return false, l.blank(c, limit)
	case isEndOfScript(c):
		return l.endOfScript(limit)
	case c == '}' && interp && *braces == 0:
		l.pos++
		return true, nil
	}
	return false, l.token(limit, braces)
}

// isBlank reports whether c starts what is no token: white space, a
// backslash that joins lines, a line end or a comment.
func isBlank(c byte) bool { return isSpace(c) || strings.IndexByte("\\\n#", c) >= 0 }

// isEndOfScript reports whether c is NUL, ^D or ^Z, at which Ruby stops
// reading the file.
func isEndOfScript(c byte) bool { return strings.IndexByte("\x00\x04\x1a", c) >= 0 }

// blank lexes the blank that c, at l.pos, starts.
func (l *lexer) blank(c byte, limit int) error {
	switch c {
	case '\\':
		return l.continuation()
	case '\n':
		return l.newline()
	case '#':
		l.pos = lineEnd(l.data, l.pos, limit)
	default:
		l.pos++
		l.space = true
	}
	return nil
}

// isSpace reports whether c is white space within a line. Ruby reads a
// lone CR as a space.
func isSpace(c byte) bool { return strings.IndexByte(" \t\f\v\r", c) >= 0 }

// lineEnd is the LF that ends the line at i, or limit.
func lineEnd(d []byte, i, limit int) int {
	if n := bytes.IndexByte(d[i:limit], '\n'); n >= 0 {
		return i + n
	}
	return limit
}

// continuation reads a backslash at the end of a line, which joins the
// next line to it. Anywhere else in code Ruby refuses a backslash.
func (l *lexer) continuation() error {
	d, i := l.data, l.pos+1
	if i < len(d) && d[i] == '\r' {
		i++
	}
	if i >= len(d) || d[i] != '\n' {
		return refuse(l.pos, "a backslash in code that does not end its line")
	}
	if len(l.pending) > 0 {
		return refuse(l.pos, "a backslash joins the line of a heredoc's opener to the next, where its body starts")
	}
	l.pos = i + 1
	l.space = true
	return nil
}

// endOfScript reads NUL, ^D or ^Z, at which Ruby stops reading the file.
// Inside an interpolation Ruby refuses the file.
func (l *lexer) endOfScript(limit int) (bool, error) {
	if l.level > 0 {
		return false, refuse(l.pos, "the file ends inside #{}")
	}
	l.pos = limit
	return true, nil
}

// newline reads a line end: the token, then the body of each heredoc the
// line opened, then what Ruby reads at the start of a line.
func (l *lexer) newline() error {
	l.pos++
	l.emit(kLine, l.pos-1)
	if len(l.pending) > 0 {
		if l.level > 0 {
			return refuse(l.pending[0].at, "a line end inside #{} on the line of a heredoc's opener")
		}
		if err := l.bodies(); err != nil {
			return err
		}
	}
	if l.level > 0 {
		return nil
	}
	return l.lineStart()
}

// lineStart reads, at the start of a line of code, a comment =begin to
// =end, which it passes over, and __END__, after which Ruby reads no code.
func (l *lexer) lineStart() error {
	d := l.data[l.pos:]
	switch {
	case startsWord(d, "=begin"):
		return l.blockComment()
	case bytes.HasPrefix(d, []byte("__END__")) && lineIsEmpty(d[len("__END__"):]):
		l.pos = len(l.data)
	}
	return nil
}

// startsWord reports whether d starts with w and then white space, a line
// end or its end.
func startsWord(d []byte, w string) bool {
	return bytes.HasPrefix(d, []byte(w)) && (len(d) == len(w) || isSpace(d[len(w)]) || d[len(w)] == '\n')
}

// lineIsEmpty reports whether d starts with a line end, CR LF among them,
// or is empty.
func lineIsEmpty(d []byte) bool {
	return len(d) == 0 || d[0] == '\n' || bytes.HasPrefix(d, []byte("\r\n"))
}

// blockComment passes over =begin and the lines up to =end, leaving l.pos
// at the line end after =end.
func (l *lexer) blockComment() error {
	at := l.pos
	for i := lineEnd(l.data, l.pos, len(l.data)); i < len(l.data); i = lineEnd(l.data, i+1, len(l.data)) {
		if startsWord(l.data[i+1:], "=end") {
			l.pos = lineEnd(l.data, i+1, len(l.data))
			return nil
		}
	}
	return refuse(at, "=begin is never closed by =end")
}

// token lexes one token at l.pos.
func (l *lexer) token(limit int, braces *int) error {
	c := l.data[l.pos]
	switch {
	case identStart(c):
		l.word()
		return nil
	case isDigit(c):
		start := l.pos
		l.pos = numberEnd(l.data, l.pos)
		l.emit(kNumber, start)
		return nil
	}
	if ok, err := l.starter(c, limit); ok {
		return err
	}
	return l.operator(braces)
}

// starter lexes the token that starts with c when c may start a literal,
// and reports false for any other byte.
func (l *lexer) starter(c byte, limit int) (bool, error) {
	switch c {
	case '"':
		return true, l.quoted(dquote(kString, '"', '"'), l.pos, 1, limit)
	case '\'':
		return true, l.quoted(squote(kString, '\'', '\''), l.pos, 1, limit)
	case '`':
		return true, l.quoted(dquote(kOther, '`', '`'), l.pos, 1, limit)
	case '@':
		return true, l.variable()
	case '$':
		return true, l.global()
	}
	return l.marked(c, limit)
}

// marked lexes the token that starts with c when c is a byte that starts
// either a literal or an operator, and reports false for any other byte.
func (l *lexer) marked(c byte, limit int) (bool, error) {
	switch c {
	case ':':
		return true, l.colon(limit)
	case '?':
		return true, l.question(limit)
	case '%':
		return true, l.percent(limit)
	case '/':
		return true, l.slash(limit)
	case '<':
		return true, l.angle(limit)
	}
	return false, nil
}

// identStart reports whether c may start a name: a letter, _, or a byte
// of a character past ASCII, which Ruby reads as a letter.
func identStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// identEnd is the end of the name that starts at i.
func identEnd(d []byte, i int) int {
	for i < len(d) && (identStart(d[i]) || isDigit(d[i])) {
		i++
	}
	return i
}

// word lexes a name: a constant, a name with ? or ! after it, or a label.
func (l *lexer) word() {
	start, d := l.pos, l.data
	l.pos = nameEnd(d, l.pos)
	switch {
	case at(d, l.pos, ':') && !at(d, l.pos+1, ':'):
		l.pos++
		l.emit(kLabel, start)
	case d[start] >= 'A' && d[start] <= 'Z':
		l.emit(kConst, start)
	default:
		l.emit(kIdent, start)
	}
}

// nameEnd is the end of the name at i, with the ? or ! a method's name may
// end in, but not one an = follows, which is an operator.
func nameEnd(d []byte, i int) int {
	i = identEnd(d, i)
	if i < len(d) && (d[i] == '?' || d[i] == '!') && !at(d, i+1, '=') {
		i++
	}
	return i
}

// at reports whether byte i of d is c.
func at(d []byte, i int, c byte) bool { return i < len(d) && d[i] == c }

// numberEnd is the end of the number that starts at i: digits, letters
// and _ (a base, an exponent, a suffix), a sign after an exponent, and a
// fraction after a dot that a digit follows.
func numberEnd(d []byte, i int) int {
	for i < len(d) && numberByte(d, i) {
		i++
	}
	return i
}

// numberByte reports whether byte i of d, after a number's first, goes on
// with the number.
func numberByte(d []byte, i int) bool {
	switch c := d[i]; {
	case identStart(c) || isDigit(c):
		return true
	case c == '+' || c == '-':
		return (d[i-1] == 'e' || d[i-1] == 'E') && digitAt(d, i+1)
	case c == '.':
		return digitAt(d, i+1)
	}
	return false
}

// digitsEnd is the end of the digits at i.
func digitsEnd(d []byte, i int) int {
	for digitAt(d, i) {
		i++
	}
	return i
}

// digitAt reports whether byte i of d is a digit.
func digitAt(d []byte, i int) bool { return i < len(d) && isDigit(d[i]) }

// variable lexes @x or @@x.
func (l *lexer) variable() error {
	start, i := l.pos, l.pos+1
	if at(l.data, i, '@') {
		i++
	}
	if i >= len(l.data) || !identStart(l.data[i]) {
		return refuse(start, "an @ that names no variable")
	}
	l.pos = identEnd(l.data, i)
	l.emit(kVar, start)
	return nil
}

// globalMarks are the bytes that, after $, name one of Ruby's special
// globals, such as $0 or $~.
const globalMarks = "~*$?!@/\\;,.=:<>\"&`'+0123456789"

// global lexes a global variable: $ and a name, digits, - and a letter, or
// one of globalMarks.
func (l *lexer) global() error {
	start := l.pos
	end := globalEnd(l.data, l.pos+1)
	if end < 0 {
		return refuse(start, "a $ that names no global variable")
	}
	l.pos = end
	l.emit(kVar, start)
	return nil
}

// globalEnd is the end of the global variable whose name starts at i,
// after its $, or -1 for none.
func globalEnd(d []byte, i int) int {
	switch c := byteAt(d, i); {
	case identStart(c):
		return identEnd(d, i)
	case isDigit(c):
		return digitsEnd(d, i)
	case c == '-' && identStart(byteAt(d, i+1)):
		return i + 2
	case strings.IndexByte(globalMarks, c) >= 0:
		return i + 1
	}
	return -1
}

// ops are the operators, the longest first so the longest that matches is
// read.
var ops = []string{
	"**=", "<=>", "===", "...", "<<=", ">>=", "&&=", "||=",
	"**", "==", "!=", ">=", "<=", "&&", "||", "<<", ">>", "=~", "!~", "..", "::", "->", "=>",
	"+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "&.",
	"+", "-", "*", "/", "%", "=", "<", ">", "!", "&", "|", "^", "~", "?", ":", ",", ".", ";",
	"(", ")", "[", "]", "{", "}",
}

// operator lexes an operator, counting the braces an interpolation holds
// so that the } which closes it is told from one that closes a hash or a
// block.
func (l *lexer) operator(braces *int) error {
	rest := l.data[l.pos:]
	for _, op := range ops {
		if bytes.HasPrefix(rest, []byte(op)) {
			start := l.pos
			l.pos += len(op)
			l.emit(kOp, start)
			*braces += strings.Count(op, "{") - strings.Count(op, "}")
			return nil
		}
	}
	return refuse(l.pos, "a byte Ruby does not read in code")
}

// maxOffset is the largest offset a token holds, and lex refuses a file
// longer than it.
const maxOffset = 1<<31 - 1

// offset is n, an offset, a count of tokens or a depth in a file lex took,
// as a token holds it. None exceeds the file's length, which lex holds to
// maxOffset, so the conversion keeps n.
func offset(n int) int32 {
	return int32(n) //nolint:gosec // n is at most the file's length, which lex holds to maxOffset
}

// emit appends the token that starts at start and ends at l.pos.
func (l *lexer) emit(k kind, start int) int {
	t := token{start: offset(start), end: offset(l.pos), kind: k, level: l.level}
	if l.space {
		t.flags |= fSpace
	}
	if c := l.last[l.level]; k != kLine && c >= 0 && isDot(l.text(l.toks[c])) && l.toks[c].kind == kOp {
		t.flags |= fAfterDot
	}
	l.space = false
	l.toks = append(l.toks, t)
	n := len(l.toks) - 1
	l.prev[l.level] = n
	if k != kLine {
		l.last[l.level] = n
	}
	return n
}

// isDot reports whether s is . or &., after which a name is a method's,
// on the same line or the next.
func isDot(s string) bool { return s == "." || s == "&." }

// prevTok is the last token at the current level, or nil.
func (l *lexer) prevTok() *token {
	if i := l.prev[l.level]; i >= 0 {
		return &l.toks[i]
	}
	return nil
}

// nonValues are the keywords after which an expression starts, so that /,
// %, << and ? there start a literal.
var nonValues = map[string]bool{
	"and": true, "begin": true, "break": true, "case": true, "do": true, "else": true, "elsif": true,
	"ensure": true, "for": true, "if": true, "in": true, "next": true, "not": true, "or": true,
	"rescue": true, "return": true, "then": true, "unless": true, "until": true, "when": true,
	"while": true, "yield": true,
}

// isValue reports whether t ends a value, so that /, %, << and ? after it
// are operators.
func (l *lexer) isValue(t *token) bool {
	switch t.kind {
	case kLine, kLabel:
		return false
	case kOp:
		s := l.text(*t)
		return s == ")" || s == "]" || s == "}"
	case kIdent:
		return t.flags&fAfterDot != 0 || !nonValues[l.text(*t)]
	default:
		return true
	}
}

// startsLiteral reports whether the byte at l.pos, which starts either a
// literal or an operator (/, %, <<, ?), starts a literal. It does after
// anything but a value, and after a method's name after a dot with white
// space before the byte and none after it, which Ruby reads as the call's
// first argument. After a bare name or a constant written that way Ruby
// decides by whether the name is a local variable, which the reader does
// not follow, so it refuses the file.
func (l *lexer) startsLiteral(width int) (bool, error) {
	p := l.prevTok()
	if p == nil || !l.isValue(p) {
		return true, nil
	}
	switch {
	case !l.tight(width) || p.kind != kIdent && p.kind != kConst:
		return false, nil
	case p.flags&fAfterDot != 0:
		return true, nil
	}
	return false, refuse(l.pos, "Ruby reads "+string(l.data[l.pos:l.pos+width])+" after "+l.text(*p)+" as an operator when "+l.text(*p)+" is a local variable and as a literal when it is a method, which the reader cannot tell; put a space after it or parentheses around the argument")
}

// tight reports whether white space comes before l.pos and none after the
// width bytes there.
func (l *lexer) tight(width int) bool {
	n := l.pos + width
	return l.space && n < len(l.data) && !isSpace(l.data[n]) && l.data[n] != '\n'
}

// colon lexes ::, a symbol, or :.
func (l *lexer) colon(limit int) error {
	start, d := l.pos, l.data
	n := byteAt(d, l.pos+1)
	switch {
	case n == '"' || n == '\'':
		return l.quoted(symbolQuote(n), start, 2, limit)
	case identStart(n) || n == '@' || n == '$':
		l.pos = symbolEnd(d, l.pos+1)
		l.emit(kOther, start)
		return nil
	case n != 0 && strings.IndexByte("/%?<", n) >= 0:
		return refuse(start, "the reader cannot tell whether : and "+string(n)+" start a symbol or a literal; put a space after the :")
	}
	return l.operator(new(int))
}

// byteAt is byte i of d, or 0 past its end.
func byteAt(d []byte, i int) byte {
	if i < len(d) {
		return d[i]
	}
	return 0
}

// symbolQuote is the quote of the symbol :" or :' that q opens.
func symbolQuote(q byte) quote {
	if q == '"' {
		return dquote(kOther, '"', '"')
	}
	return squote(kOther, '\'', '\'')
}

// symbolEnd is the end of a symbol's name at i: @, @@ or $ and a name, or
// a name with ?, ! or = after it.
func symbolEnd(d []byte, i int) int {
	for i < len(d) && (d[i] == '@' || d[i] == '$') {
		i++
	}
	i = identEnd(d, i)
	if symbolSuffix(d, i) {
		i++
	}
	return i
}

// symbolSuffix reports whether byte i of d ends a symbol's name: ?, !, or
// an = that does not start ==, =~ or =>.
func symbolSuffix(d []byte, i int) bool {
	switch byteAt(d, i) {
	case '?', '!':
		return true
	case '=':
		n := byteAt(d, i+1)
		return n == 0 || strings.IndexByte("=~>", n) < 0
	}
	return false
}

// question lexes a character literal, such as ?a or ?\n, or the ?
// operator.
func (l *lexer) question(_ int) error {
	lit, err := l.startsLiteral(1)
	if err != nil {
		return err
	}
	if lit {
		if end, ok := charEnd(l.data, l.pos+1); ok {
			start := l.pos
			l.pos = end
			l.emit(kOther, start)
			return nil
		}
	}
	return l.operator(new(int))
}

// charEnd is the end of the character literal whose character starts at
// i, when one does: one character that is not white space, or an escape,
// with no name character after it.
func charEnd(d []byte, i int) (int, bool) {
	if i >= len(d) || isSpace(d[i]) || d[i] == '\n' {
		return 0, false
	}
	end := i + runeLen(d, i)
	if d[i] == '\\' {
		var ok bool
		if end, ok = escapeEnd(d, i); !ok {
			return 0, false
		}
	}
	if end < len(d) && (identStart(d[end]) || isDigit(d[end])) {
		return 0, false
	}
	return end, true
}

// runeLen is the length of the character at byte i, 1 at least.
func runeLen(d []byte, i int) int {
	_, n := utf8.DecodeRune(d[i:])
	return max(n, 1)
}

// slash lexes a regex or the / operator.
func (l *lexer) slash(limit int) error {
	lit, err := l.startsLiteral(1)
	if err != nil {
		return err
	}
	if !lit {
		return l.operator(new(int))
	}
	q := dquote(kOther, '/', '/')
	q.flags = true
	return l.quoted(q, l.pos, 1, limit)
}

// percentTypes are the letters a % literal may name, each its quote.
var percentTypes = map[byte]func(open, close byte) quote{
	'q': func(o, c byte) quote { return squote(kString, o, c) },
	'Q': func(o, c byte) quote { return dquote(kString, o, c) },
	'w': func(o, c byte) quote { q := squote(kWords, o, c); q.words = true; return q },
	'W': func(o, c byte) quote { q := dquote(kWords, o, c); q.words = true; return q },
	'i': func(o, c byte) quote { return squote(kOther, o, c) },
	'I': func(o, c byte) quote { return dquote(kOther, o, c) },
	's': func(o, c byte) quote { return squote(kOther, o, c) },
	'r': func(o, c byte) quote { q := dquote(kOther, o, c); q.flags = true; return q },
	'x': func(o, c byte) quote { return dquote(kOther, o, c) },
	0:   func(o, c byte) quote { return dquote(kString, o, c) },
}

// percent lexes a % literal, such as %q(...) or %w[...], or the %
// operator.
func (l *lexer) percent(limit int) error {
	lit, err := l.startsLiteral(1)
	if err != nil {
		return err
	}
	if !lit {
		return l.operator(new(int))
	}
	start := l.pos
	typ, i := percentType(l.data, l.pos+1)
	if !percentDelimiter(l.data, i) {
		return refuse(start, "a % literal the reader does not read: write %q, %Q, %w or %W and a delimiter such as ( or [")
	}
	open, close := delimiters(l.data[i])
	return l.quoted(percentTypes[typ](open, close), start, i+1-start, limit)
}

// percentType is the letter of percentTypes after % at i, 0 for none, and
// the byte after it. Any other letter is left where it is, and
// percentDelimiter refuses it.
func percentType(d []byte, i int) (byte, int) {
	if c := byteAt(d, i); c != 0 && percentTypes[c] != nil {
		return c, i + 1
	}
	return 0, i
}

// percentDelimiter reports whether byte i of d may delimit a % literal:
// anything but a letter, a digit, white space and a line end.
func percentDelimiter(d []byte, i int) bool {
	return i < len(d) && !identStart(d[i]) && !isDigit(d[i]) && !isSpace(d[i]) && d[i] != '\n'
}

// delimiters are the bytes that open and close a % literal written with
// c: a bracket and its pair, which nest, or c twice.
func delimiters(c byte) (byte, byte) {
	if i := strings.IndexByte("([{<", c); i >= 0 {
		return c, ")]}>"[i]
	}
	return c, c
}

// angle lexes a heredoc's opener or an operator that starts with <.
func (l *lexer) angle(_ int) error {
	if !heredocStart(l.data, l.pos) {
		return l.operator(new(int))
	}
	lit, err := l.startsLiteral(2)
	if err != nil {
		return err
	}
	if !lit {
		return l.operator(new(int))
	}
	return l.heredocOpener()
}

// heredocStart reports whether << at i may open a heredoc: a ~ or - may
// follow it, then a name or a quote.
func heredocStart(d []byte, i int) bool {
	if !bytes.HasPrefix(d[i:], []byte("<<")) {
		return false
	}
	i += 2
	if at(d, i, '~') || at(d, i, '-') {
		i++
	}
	return i < len(d) && (identStart(d[i]) || d[i] == '"' || d[i] == '\'' || d[i] == '`')
}

// heredocOpener lexes <<ID, <<-ID or <<~ID, the ID quoted or not, and
// keeps the heredoc for the line end, where its body starts.
func (l *lexer) heredocOpener() error {
	start, d, i := l.pos, l.data, l.pos+2
	h := heredoc{interp: true, at: start}
	if d[i] == '~' || d[i] == '-' {
		h.indent, i = true, i+1
	}
	if q := d[i]; q == '"' || q == '\'' || q == '`' {
		n := bytes.IndexByte(d[i+1:lineEnd(d, i, len(d))], q)
		if n < 0 {
			return refuse(start, "a heredoc's quoted name is not closed on its line")
		}
		h.id, h.interp, i = string(d[i+1:i+1+n]), q != '\'', i+n+2
	} else {
		h.id, i = string(d[i:identEnd(d, i)]), identEnd(d, i)
	}
	if l.level > 0 {
		return refuse(start, "a heredoc inside #{}")
	}
	l.pos = i
	l.emit(kHeredoc, start)
	l.pending = append(l.pending, h)
	return nil
}

// bodies passes over the body of each heredoc the line just ended opened,
// in order, lexing the interpolations of each.
func (l *lexer) bodies() error {
	for _, h := range l.pending {
		if err := l.body(h); err != nil {
			return err
		}
	}
	l.pending = l.pending[:0]
	return nil
}

// body passes over the lines of h's body from l.pos up to its terminator,
// the line that is h's id, indented for <<- and <<~, with a CR at its end
// or not, and leaves l.pos after the terminator's line.
func (l *lexer) body(h heredoc) error {
	d, from := l.data, l.pos
	for i := from; i < len(d); {
		eol := lineEnd(d, i, len(d))
		line := bytes.TrimSuffix(d[i:eol], []byte("\r"))
		if h.indent {
			line = bytes.TrimLeft(line, " \t")
		}
		if string(line) == h.id {
			if err := l.bodyCode(h, from, i); err != nil {
				return err
			}
			l.pos = min(eol+1, len(d))
			return nil
		}
		i = eol + 1
	}
	return refuse(h.at, "the heredoc's terminator "+h.id+" never comes")
}

// bodyCode lexes the interpolations of a heredoc's body, from to to.
func (l *lexer) bodyCode(h heredoc, from, to int) error {
	if !h.interp {
		return nil
	}
	l.pos = from
	for l.pos < to {
		c := l.data[l.pos]
		switch {
		case c == '\\':
			end, ok := escapeEnd(l.data[:to], l.pos)
			if !ok {
				return refuse(l.pos, "an escape Ruby does not read")
			}
			l.pos = end
		case c == '#' && at(l.data[:to], l.pos+1, '{'):
			if err := l.interpolation(to); err != nil {
				return err
			}
		default:
			l.pos++
		}
	}
	return nil
}

// interpolation lexes the code of the #{ at l.pos, up to the } that
// closes it, within limit.
func (l *lexer) interpolation(limit int) error {
	if l.level == maxLevel {
		return refuse(l.pos, "#{} nested deeper than 32")
	}
	l.pos += 2
	l.level++
	l.prev = append(l.prev, -1)
	l.last = append(l.last, -1)
	saved := l.space
	err := l.code(limit, true)
	l.level--
	l.prev = l.prev[:l.level+1]
	l.last = l.last[:l.level+1]
	l.space = saved
	return err
}
