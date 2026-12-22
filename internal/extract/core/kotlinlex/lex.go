// Package kotlinlex splits Kotlin source into tokens: names, numbers,
// strings, characters, operators and line ends, with comments left out. It
// is core/groovylex's shape for Kotlin 2.2, which Gradle 9 compiles a
// .gradle.kts script with: comments // and /* */, which nest, and a #!
// first line; strings "..." with escapes and raw strings """...""", each
// with the templates $name and ${...}, and a prefix of two or more $ that
// a template then needs (multi-dollar interpolation); character literals;
// names in backticks. A string is one token, the code inside its ${ }
// included: a string inside that code, and the code inside that string,
// are read with an explicit stack, never by recursion, so a file nests at
// most MaxDepth levels and the lexer's memory does not grow with the file.
// The package imports the standard library and core/lineend alone, so a
// plugin may link it (ADR 0024).
package kotlinlex

import (
	"bytes"
	"fmt"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// MaxDepth is how deep brackets and strings in code may nest, core's
// limit, which a test of core holds this to.
const MaxDepth = 1000

// Kind is what a token is.
type Kind uint8

// The kinds of token.
const (
	EOF     Kind = iota
	Newline      // a line end outside ( and [
	Name         // a name, a keyword, or a name in backticks
	Number       // a number, as written
	String       // a string of either form; Quote says which
	Char         // a character literal, as written
	Op           // an operator or a bracket; Op holds its text
	At           // @, which starts an annotation or follows a label
)

// Quote is a string's form.
type Quote uint8

// The forms of string.
const (
	Line Quote = iota + 1 // "..."
	Raw                   // """..."""
)

// Open is the delimiter that opens a string of form q, after its $
// prefix.
func (q Quote) Open() string {
	if q == Raw {
		return `"""`
	}
	return `"`
}

// Close is the delimiter that closes a string of form q.
func (q Quote) Close() string { return q.Open() }

// Token is one token: its kind, where it starts and ends in the file, and
// the line it starts on. A string's Dollars is how many $ a template in it
// starts with: 1, or the length of the prefix of a multi-dollar string,
// which the token's text starts with.
type Token struct {
	Kind       Kind
	Quote      Quote
	Dollars    int
	Op         string
	Start, End int
	Line       int
}

// Text is the token's bytes in data.
func (t Token) Text(data []byte) []byte { return data[t.Start:t.End] }

// Is reports whether t is the operator op.
func (t Token) Is(op string) bool { return t.Kind == Op && t.Op == op }

// Body is a string token's text between its delimiters, after its $
// prefix.
func (t Token) Body(data []byte) []byte {
	return data[t.Start+t.prefix()+len(t.Quote.Open()) : t.End-len(t.Quote.Close())]
}

// prefix is the length of a string's $ prefix.
func (t Token) prefix() int {
	if t.Dollars > 1 {
		return t.Dollars
	}
	return 0
}

// Budget is charged a unit for each byte and token the lexer reads, and
// stops the read with its error once spent.
type Budget interface{ Charge(n int) error }

// Error is a refusal of the file at a line.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// DepthError is the refusal of brackets, comments or strings nested more
// than MaxDepth levels deep, at the line that crosses the limit.
type DepthError struct{ Line int }

func (e *DepthError) Error() string {
	return fmt.Sprintf("line %d: nested more than %d levels deep, the limit", e.Line, MaxDepth)
}

// Watcher is told of the code inside a string's ${ }: EnterCode at the
// offset of the $ that opens it, CodeToken for each token of its code in
// order, a string inside it once the string is read whole, and LeaveCode
// at the offset of the } that closes it.
type Watcher interface {
	EnterCode(off int)
	CodeToken(t Token)
	LeaveCode(off int)
}

// Lexer reads data's tokens in order.
type Lexer struct {
	data  []byte
	pos   int
	lines cursor
	// stack is what the lexer is inside of while it reads one string token:
	// the string's form, then the code of a ${ } inside it, and so on.
	stack []frame
	// parens counts the ( and [ open at each level of { } in code, the
	// innermost last: Kotlin's lexer hides a line end inside ( ) or [ ]
	// (KotlinLexer.g4, mode Inside), and a { inside them starts a level
	// where line ends count again.
	parens []int
	budget Budget
	code   Watcher
}

// frame is one level of the stack: a string of form q whose templates
// start with dollars $, or, when q is 0, the code of a ${ }, with the
// braces open inside it. tok is a string's token when the string is in the
// code of a ${ }, for the watcher once it is read whole.
type frame struct {
	q       Quote
	dollars int
	braces  int
	tok     Token
}

// New is the lexer of data, charging b, which may be nil.
func New(data []byte, b Budget) *Lexer {
	return &Lexer{data: data, lines: cursor{data: data, line: 1}, parens: []int{0}, budget: b}
}

// Watch hands the tokens of the code in each ${ } to w.
func (l *Lexer) Watch(w Watcher) { l.code = w }

// LineOf is the line of offset off.
func (l *Lexer) LineOf(off int) int { return l.lines.at(off) }

// Next is the next token. A string is read whole, with what it
// interpolates.
func (l *Lexer) Next() (Token, error) {
	t, err := l.read()
	if err != nil || t.Kind != String {
		return t, err
	}
	l.stack = append(l.stack[:0], frame{q: t.Quote, dollars: t.Dollars})
	if err := l.inside(); err != nil {
		return t, err
	}
	t.End = l.pos
	return t, nil
}

// charge spends n units of the budget, if there is one.
func (l *Lexer) charge(n int) error {
	if l.budget == nil {
		return nil
	}
	return l.budget.Charge(n)
}

// lexError is a refusal at the line of offset off.
func (l *Lexer) lexError(off int, format string, args ...any) error {
	return &Error{Line: l.LineOf(off), Msg: fmt.Sprintf(format, args...)}
}

// read reads one token of code at pos, skipping blanks and comments. A
// string token stops after its opening delimiter, for the caller to read
// the rest.
func (l *Lexer) read() (Token, error) {
	for {
		if err := l.charge(1); err != nil {
			return Token{}, err
		}
		if l.pos >= len(l.data) {
			return Token{Kind: EOF, Start: len(l.data), End: len(l.data), Line: l.LineOf(len(l.data))}, nil
		}
		if isBlank(l.data[l.pos]) {
			l.pos++
			continue
		}
		if l.hiddenLineEnd() {
			continue
		}
		skipped, err := l.comment()
		if err != nil {
			return Token{}, err
		}
		if !skipped {
			return l.token()
		}
	}
}

// hiddenLineEnd moves past a line end at pos inside ( or [, which is no
// token, and reports whether there was one.
func (l *Lexer) hiddenLineEnd() bool {
	if c := l.data[l.pos]; (c == '\n' || c == '\r') && l.parens[len(l.parens)-1] > 0 {
		l.pos = lineend.Next(l.data, l.pos)
		return true
	}
	return false
}

// comment moves past the comment at pos, a #! first line, a // line or a
// /* */ block, which nests, and reports whether there was one.
func (l *Lexer) comment() (bool, error) {
	d := l.data
	at := d[l.pos:]
	switch {
	case l.pos == 0 && bytes.HasPrefix(at, []byte("#!")):
		l.pos = lineEnd(d, 0)
	case bytes.HasPrefix(at, []byte("//")):
		l.pos = lineEnd(d, l.pos)
	case bytes.HasPrefix(at, []byte("/*")):
		return true, l.block()
	default:
		return false, nil
	}
	return true, nil
}

// block moves past the /* */ comment at pos, each /* inside it opening a
// comment that its own */ closes.
func (l *Lexer) block() error {
	start, depth := l.pos, 0
	for l.pos < len(l.data) {
		if err := l.charge(1); err != nil {
			return err
		}
		switch at := l.data[l.pos:]; {
		case bytes.HasPrefix(at, []byte("/*")):
			if depth++; depth > MaxDepth {
				return &DepthError{Line: l.LineOf(l.pos)}
			}
			l.pos += 2
		case bytes.HasPrefix(at, []byte("*/")):
			l.pos += 2
			if depth--; depth == 0 {
				return nil
			}
		default:
			l.pos++
		}
	}
	return l.lexError(start, "a /* comment is not closed; Kotlin's /* */ nest, so each /* inside one needs its own */")
}

// token reads the token that starts at pos, which is neither a blank nor a
// comment.
func (l *Lexer) token() (Token, error) {
	start := l.pos
	t := Token{Start: start, Line: l.LineOf(start)}
	var err error
	switch c := l.data[start]; {
	case isLineEnd(c):
		l.pos = lineend.Next(l.data, l.pos)
		t.Kind = Newline
	case l.stringStart(&t):
	case c == '\'':
		err = l.char(&t)
	case c == '`':
		err = l.quotedName(&t)
	case isNameStart(c):
		l.pos = nameEnd(l.data, start)
		t.Kind = Name
	case isDigit(c):
		l.pos = numberEnd(l.data, start)
		t.Kind = Number
	case c == '@':
		l.pos++
		t.Kind = At
	default:
		t.Kind, t.Op = Op, operator(l.data[start:])
		l.pos += len(t.Op)
		err = l.bracket(t)
	}
	t.End = l.pos
	return t, err
}

// stringStart reads the opening delimiter of a string at t's start into t,
// a run of $ before it included, and reports whether one is there, or a
// run of $ before no quote, as one operator. A single $ before a quote is
// no prefix: it is an operator, as in Kotlin.
func (l *Lexer) stringStart(t *Token) bool {
	d, p := l.data, t.Start
	dollars := 0
	for p < len(d) && d[p] == '$' {
		p++
		dollars++
	}
	if p >= len(d) || d[p] != '"' || dollars == 1 {
		if dollars > 1 {
			// A run of $ before no quote is one operator, so the run is
			// counted once and not again from each of its $.
			t.Kind, t.Op = Op, string(d[t.Start:p])
			l.pos = p
			return true
		}
		return false
	}
	t.Kind, t.Quote, t.Dollars = String, Line, max(dollars, 1)
	if bytes.HasPrefix(d[p:], []byte(`"""`)) {
		t.Quote = Raw
	}
	l.pos = p + len(t.Quote.Open())
	return true
}

// char reads the character literal at t's start: a quote, one character or
// one escape, and a quote.
func (l *Lexer) char(t *Token) error {
	d, p := l.data, t.Start+1
	t.Kind = Char
	switch {
	case !charAt(d, p):
		return l.lexError(t.Start, "a character literal holds no character")
	case d[p] == '\\':
		n, err := l.escapeAt(p)
		if err != nil {
			return err
		}
		p += n
	default:
		p += runeLen(d, p)
	}
	if p >= len(d) || d[p] != '\'' {
		return l.lexError(t.Start, "a character literal holds one character and closes with '; Kotlin writes a string in \"")
	}
	l.pos = p + 1
	return nil
}

// charAt reports whether a character literal's character starts at p: the
// file goes on, and no line end or quote stands there.
func charAt(d []byte, p int) bool {
	return p < len(d) && !isLineEnd(d[p]) && d[p] != '\''
}

// quotedName reads the name in backticks at t's start, which holds no line
// end and no backtick.
func (l *Lexer) quotedName(t *Token) error {
	d := l.data
	end := bytes.IndexAny(d[t.Start+1:], "`\r\n")
	if end <= 0 || d[t.Start+1+end] != '`' {
		return l.lexError(t.Start, "a name in backticks is empty or not closed on its line")
	}
	l.pos = t.Start + 1 + end + 1
	t.Kind = Name
	return nil
}

// bracket keeps the count of ( and [ for the bracket t: a { starts a level
// of its own, and the } that closes it returns to the level around it. A )
// or ] that closes nothing at its level is refused.
func (l *Lexer) bracket(t Token) error {
	top := &l.parens[len(l.parens)-1]
	switch t.Op {
	case "(", "[":
		*top++
	case ")", "]":
		if *top == 0 {
			return l.lexError(t.Start, "a %s closes no ( or [", t.Op)
		}
		*top--
	case "{":
		return l.enter(t.Start)
	case "}":
		if len(l.parens) > 1 {
			l.parens = l.parens[:len(l.parens)-1]
		}
	}
	return nil
}

// enter starts a level of { } at offset off, or of a string's ${ }.
func (l *Lexer) enter(off int) error {
	if len(l.parens) > MaxDepth {
		return &DepthError{Line: l.LineOf(off)}
	}
	l.parens = append(l.parens, 0)
	return nil
}

// inside reads the rest of a string token whose opening delimiter read
// has read, to its closing delimiter, with the code of each ${ } inside it
// and the strings inside that code.
func (l *Lexer) inside() error {
	for len(l.stack) > 0 {
		if len(l.stack) > MaxDepth {
			return &DepthError{Line: l.LineOf(l.pos)}
		}
		top := &l.stack[len(l.stack)-1]
		var err error
		if top.q == 0 {
			err = l.interpolated(top)
		} else {
			err = l.text(top)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// text reads the text of the string of frame top, to its closing
// delimiter or to a template's ${ that opens code inside it.
func (l *Lexer) text(top *frame) error {
	start := l.pos
	for {
		if err := l.textByte(top.q, start); err != nil {
			return err
		}
		if stop, err := l.textStep(top); stop || err != nil {
			return err
		}
	}
}

// textStep reads the byte, escape, closing delimiter or template at pos in
// the string of frame top, and reports whether the text stops there: the
// string closed, or a ${ opened code.
func (l *Lexer) textStep(top *frame) (bool, error) {
	d, q := l.data, top.q
	switch c := d[l.pos]; {
	case escapes(c, q):
		return false, l.skipEscape()
	case closes(d[l.pos:], q):
		l.pos += quotesBeforeClose(d, l.pos, q)
		l.closeString(top)
		return true, nil
	case c == '$':
		return l.dollars(top.dollars)
	}
	l.pos++
	return false, nil
}

// escapes reports whether c starts an escape in a string of form q: a
// backslash in a "..." string, which a raw string reads as text.
func escapes(c byte, q Quote) bool { return c == '\\' && q == Line }

// closes reports whether at starts with the closing delimiter of q.
func closes(at []byte, q Quote) bool { return at[0] == '"' && bytes.HasPrefix(at, []byte(q.Close())) }

// skipEscape moves past the escape whose backslash is at pos.
func (l *Lexer) skipEscape() error {
	n, err := l.escapeAt(l.pos)
	l.pos += n
	return err
}

// quotesBeforeClose is how many quotes of a run that starts at off belong
// to a raw string's text before the three that close it: every quote but
// the last three (KotlinLexer.g4, TRIPLE_QUOTE_CLOSE).
func quotesBeforeClose(d []byte, off int, q Quote) int {
	if q != Raw {
		return 0
	}
	n := 0
	for off+n < len(d) && d[off+n] == '"' {
		n++
	}
	return n - 3
}

// textByte refuses the string of form q that starts at offset start when
// the file ends in it, or a line ends in a "..." string, and charges the
// budget for the byte at pos.
func (l *Lexer) textByte(q Quote, start int) error {
	if l.pos >= len(l.data) {
		return l.lexError(start, "a string is not closed: errata looked for its closing %s to the end of the file", q.Close())
	}
	if err := l.charge(1); err != nil {
		return err
	}
	if c := l.data[l.pos]; (c == '\n' || c == '\r') && q == Line {
		return l.lexError(l.pos, "a string in \" ends at the line's end; Kotlin reads a string over several lines only in \"\"\"")
	}
	return nil
}

// dollars moves past the run of $ at pos in a string whose templates start
// with n of them, and the name of a template it starts, or opens the code
// of a ${ and reports true. A run longer than n starts its template at its
// last n; a shorter one is text.
func (l *Lexer) dollars(n int) (bool, error) {
	d, p := l.data, l.pos
	run := 0
	for p+run < len(d) && d[p+run] == '$' {
		run++
	}
	l.pos = p + run
	if run < n || l.pos >= len(d) {
		return false, nil
	}
	if d[l.pos] == '{' {
		l.pos -= n
		return true, l.openCode(n)
	}
	l.pos = RefEnd(d, l.pos)
	return false, nil
}

// closeString moves past the closing delimiter of the string of frame top
// and leaves it. A string in the code of a ${ } goes to the watcher.
func (l *Lexer) closeString(top *frame) {
	l.pos += len(top.q.Close())
	t := top.tok
	l.stack = l.stack[:len(l.stack)-1]
	if len(l.stack) > 0 {
		t.End = l.pos
		l.watch(t)
	}
}

// openCode moves past the template's $ prefix of n and its { at pos, and
// enters the code inside it.
func (l *Lexer) openCode(n int) error {
	if err := l.enter(l.pos); err != nil {
		return err
	}
	if l.code != nil {
		l.code.EnterCode(l.pos)
	}
	l.pos += n + 1
	l.stack = append(l.stack, frame{})
	return nil
}

// interpolated reads one token of the code of a ${ }, which ends at the }
// that closes it, and enters a string the token starts. The watcher is
// handed every token but that }.
func (l *Lexer) interpolated(top *frame) error {
	t, err := l.read()
	if err != nil {
		return err
	}
	switch {
	case t.Kind == EOF:
		return l.lexError(l.pos, "a ${ in a string is not closed: errata looked for its } to the end of the file")
	case t.Kind == String:
		l.stack = append(l.stack, frame{q: t.Quote, dollars: t.Dollars, tok: t})
		return nil
	case t.Is("{"):
		top.braces++
	case t.Is("}") && top.braces == 0:
		l.stack = l.stack[:len(l.stack)-1]
		if l.code != nil {
			l.code.LeaveCode(t.Start)
		}
		return nil
	case t.Is("}"):
		top.braces--
	}
	l.watch(t)
	return nil
}

// watch hands t to the watcher, if there is one.
func (l *Lexer) watch(t Token) {
	if l.code != nil {
		l.code.CodeToken(t)
	}
}

// escapeAt is the length of the escape whose backslash is at off, or the
// refusal of one Kotlin does not read: \t, \b, \r, \n, \', \", \\, \$ and
// \u with four hex digits.
func (l *Lexer) escapeAt(off int) (int, error) {
	d := l.data
	if off+1 < len(d) {
		switch c := d[off+1]; {
		case bytes.IndexByte([]byte(`tbrn'"\$`), c) >= 0:
			return 2, nil
		case c == 'u' && off+6 <= len(d) && allHex(d[off+2:off+6]):
			return 6, nil
		}
	}
	return 0, l.lexError(off, "the escape %q, which Kotlin refuses; it reads \\t, \\b, \\r, \\n, \\', \\\", \\\\, \\$ and \\u with four hex digits", d[off:min(off+2, len(d))])
}

// Escape decodes the escape whose backslash is at off in a "..." string's
// or a character literal's body, which the lexer has read, and returns the
// rune it stands for and its length.
func Escape(d []byte, off int) (rune, int) {
	switch c := d[off+1]; c {
	case 't':
		return '\t', 2
	case 'b':
		return '\b', 2
	case 'r':
		return '\r', 2
	case 'n':
		return '\n', 2
	case 'u':
		var r rune
		for _, h := range d[off+2 : off+6] {
			r = r<<4 | rune(hexValue(h)) //nolint:gosec // G115: a hex digit is 0 to 15
		}
		return r, 6
	default:
		return rune(c), 2
	}
}

// allHex reports whether every byte of b is a hex digit.
func allHex(b []byte) bool {
	for _, c := range b {
		if hexValue(c) < 0 {
			return false
		}
	}
	return true
}

// hexValue is the value of the hex digit c, or -1.
func hexValue(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// RefEnd is the end of the $name template whose run of $ ends at off in
// a string's body, or off when no name follows: Kotlin's $name is one
// name, so "$a.b" is a and the text .b.
func RefEnd(d []byte, off int) int {
	switch {
	case off >= len(d):
		return off
	case d[off] == '`':
		if end := bytes.IndexAny(d[off+1:], "`\r\n\""); end > 0 && d[off+1+end] == '`' {
			return off + end + 2
		}
	case isNameStart(d[off]):
		return nameEnd(d, off)
	}
	return off
}

// runeLen is the length of the UTF-8 character at off, 1 for a byte that
// starts none.
func runeLen(d []byte, off int) int {
	n := 1
	if c := d[off]; c >= 0xc0 {
		for off+n < len(d) && n < 4 && d[off+n]&0xc0 == 0x80 {
			n++
		}
	}
	return n
}

// lineEnd is the offset of the line end at or after off, a LF or a CR, or
// the end of d.
func lineEnd(d []byte, off int) int {
	if i := bytes.IndexAny(d[off:], "\r\n"); i >= 0 {
		return off + i
	}
	return len(d)
}

// isNameStart reports whether c starts a name: a letter, _, or a byte of a
// character outside ASCII, which errata reads as a letter.
func isNameStart(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c >= 0x80
}

// nameEnd is the end of the name that starts at off.
func nameEnd(d []byte, off int) int {
	off++
	for off < len(d) && (isNameStart(d[off]) || isDigit(d[off])) {
		off++
	}
	return off
}

// numberEnd is the end of the number that starts at off: its digits,
// letters and underscores, a fraction when a digit follows its point, and
// an exponent's sign.
func numberEnd(d []byte, off int) int {
	off = numberWord(d, off)
	if off+1 < len(d) && d[off] == '.' && isDigit(d[off+1]) {
		off = numberWord(d, off+1)
	}
	return off
}

// numberWord is the end of the digits, letters and underscores of a number
// from off, with the sign of an exponent among them.
func numberWord(d []byte, off int) int {
	for off < len(d) && (isNameStart(d[off]) || isDigit(d[off])) {
		if signedExponent(d, off) {
			off += 2
		}
		off++
	}
	return off
}

// signedExponent reports whether an exponent with a sign and a digit, such
// as e+5, starts at off.
func signedExponent(d []byte, off int) bool {
	return (d[off] == 'e' || d[off] == 'E') && off+2 < len(d) && (d[off+1] == '+' || d[off+1] == '-') && isDigit(d[off+2])
}

// operators are Kotlin's operators of more than one byte, longest first,
// so the lexer takes the longest that matches.
var operators = []string{
	"===", "!==", "..<",
	"==", "!=", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", "%=",
	"->", "::", "?.", "?:", "..", "!!",
}

// operator is the operator at the start of d, one byte if no longer one
// matches.
func operator(d []byte) string {
	for _, op := range operators {
		if bytes.HasPrefix(d, []byte(op)) {
			return op
		}
	}
	return string(d[:1])
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// isBlank reports whether c is a blank between tokens: a space, a tab or a
// form feed.
func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\f' }

// isLineEnd reports whether c ends a line, as a LF or a CR.
func isLineEnd(c byte) bool { return c == '\n' || c == '\r' }

// cursor gives the line of an offset by counting the line ends between it
// and the offset asked before, so offsets in file order take one pass.
type cursor struct {
	data []byte
	off  int
	line int
}

// at is the line, counted from 1, that holds byte offset off.
func (c *cursor) at(off int) int {
	if off >= c.off {
		c.line += lineend.Count(c.data, c.off, off)
	} else {
		c.line -= lineend.Count(c.data, off, c.off)
	}
	c.off = off
	return c.line
}
