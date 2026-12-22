// Package groovylex splits Groovy source into tokens: names, numbers,
// strings, operators and line ends, with comments left out. It knows
// Groovy's comments (//, /* */ and a #! first line) and its string forms:
// a string in single quotes, in double quotes, in three of either, in
// slashes and in $/ and /$, with the interpolation of ${...} and $name in
// the forms that interpolate. A string
// is one token, the code inside its ${ } included: a string inside that
// code, and the code inside that string, are read with an explicit stack,
// never by recursion, so a file nests at most MaxDepth levels and the
// lexer's memory does not grow with the file. Each token is read once, in
// one pass, and the lexer keeps none it has handed on.
//
// It reads two dialects. Groovy24 is the lexer of Groovy 2.4 (groovy.g),
// which Jenkins compiles a pipeline with; the jenkins reader reads with it.
// Groovy4 is the lexer of Groovy 4 (GroovyLexer.g4 of the 4.0 branch),
// which Gradle 9 compiles a build script with. The package imports the
// standard library and core/lineend alone, so a plugin may link it (ADR
// 0024).
package groovylex

import (
	"bytes"
	"fmt"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// MaxDepth is how deep brackets and strings in code may nest, core's
// limit, which a test of core holds this to.
const MaxDepth = 1000

// Dialect is the Groovy whose lexer the Lexer follows.
type Dialect uint8

// The dialects.
const (
	// Groovy24 is Groovy 2.4's lexer (groovy.g).
	Groovy24 Dialect = iota
	// Groovy4 is Groovy 4's lexer (GroovyLexer.g4).
	Groovy4
)

// Kind is what a token is.
type Kind uint8

// The kinds of token.
const (
	EOF     Kind = iota
	Newline      // a line end outside ( and [
	Name         // a name or a keyword
	Number       // a number, as written
	String       // a string of any form; Quote says which
	Op           // an operator or a bracket; Op holds its text
	At           // @, which starts an annotation
)

// Quote is a string's form.
type Quote uint8

// The forms of string.
const (
	Single       Quote = iota + 1 // '...'
	Double                        // "..."
	TripleSingle                  // '''...'''
	TripleDouble                  // """..."""
	Slashy                        // /.../
	DollarSlashy                  // $/.../$
)

// opening and closing are the delimiters of each form.
var (
	opening = [...]string{Single: "'", Double: `"`, TripleSingle: "'''", TripleDouble: `"""`, Slashy: "/", DollarSlashy: "$/"}
	closing = [...]string{Single: "'", Double: `"`, TripleSingle: "'''", TripleDouble: `"""`, Slashy: "/", DollarSlashy: "/$"}
)

// Open is the delimiter that opens a string of form q.
func (q Quote) Open() string { return opening[q] }

// Close is the delimiter that closes a string of form q.
func (q Quote) Close() string { return closing[q] }

// Interpolates reports whether a string of form q reads ${ } and $name.
func (q Quote) Interpolates() bool { return q != Single && q != TripleSingle }

// Token is one token: its kind, where it starts and ends in the file, and
// the line it starts on.
type Token struct {
	Kind       Kind
	Quote      Quote  // a string's form
	Op         string // an operator's text
	Start, End int
	Line       int
}

// Text is the token's bytes in data.
func (t Token) Text(data []byte) []byte { return data[t.Start:t.End] }

// Is reports whether t is the operator op.
func (t Token) Is(op string) bool { return t.Kind == Op && t.Op == op }

// Body is a string token's text between its delimiters.
func (t Token) Body(data []byte) []byte {
	return data[t.Start+len(opening[t.Quote]) : t.End-len(closing[t.Quote])]
}

// EndsValue reports whether the operator op ends a value, so that a / after
// it divides: a closing bracket and ++ or --.
func EndsValue(op string) bool { return valueEnds[op] }

// Budget is charged a unit for each byte and token the lexer reads, and
// stops the read with its error once spent.
type Budget interface{ Charge(n int) error }

// Error is a refusal of the file at a line.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// DepthError is the refusal of brackets or strings nested more than
// MaxDepth levels deep, at the line that crosses the limit. A reader words
// it as its other depth refusals.
type DepthError struct{ Line int }

func (e *DepthError) Error() string {
	return fmt.Sprintf("line %d: nested more than %d levels deep, the limit", e.Line, MaxDepth)
}

// Watcher is told of the code inside a string's ${ }: EnterCode at the
// offset of the ${ that opens it, CodeToken for each token of its code in
// order, a string inside it once the string is read whole, and LeaveCode
// at the offset of the } that closes it.
type Watcher interface {
	EnterCode(off int)
	CodeToken(t Token)
	LeaveCode(off int)
}

// Lexer reads data's tokens in order.
type Lexer struct {
	data    []byte
	dialect Dialect
	pos     int
	// lines is the line of an offset, counted on from the offset asked before.
	lines cursor
	// regexOK is whether a / here starts a slashy string rather than a
	// division: after a token that ends a value it does not.
	regexOK bool
	// stack is what the lexer is inside of while it reads one string token:
	// the string's form, then the code of a ${ } inside it, and so on.
	stack []frame
	// parens counts the ( and [ open at each level of { } in code, the
	// innermost last: both lexers skip a line end inside ( ) or [ ], so a
	// / after one divides as it would on the same line (groovy.g, rule
	// NLS; GroovyLexer.g4, ignoreTokenInsideParens).
	parens []int
	budget Budget
	// code, when set, is handed the tokens of the code inside each ${ },
	// which Next does not return.
	code Watcher
}

// frame is one level of the stack: a string of form q, or, when q is 0,
// the code of a ${ }, with the braces open inside it and whether a / there
// starts a slashy string. tok is a string's token when the string is in
// the code of a ${ }, for the watcher once it is read whole.
type frame struct {
	q       Quote
	braces  int
	regexOK bool
	tok     Token
}

// New is the lexer of data in the dialect d, charging b, which may be nil.
func New(data []byte, d Dialect, b Budget) *Lexer {
	return &Lexer{data: data, dialect: d, lines: cursor{data: data, line: 1}, regexOK: true, parens: []int{0}, budget: b}
}

// Watch hands the tokens of the code in each ${ } to w.
func (l *Lexer) Watch(w Watcher) { l.code = w }

// LineOf is the line of offset off.
func (l *Lexer) LineOf(off int) int { return l.lines.at(off) }

// Next is the next token. A string is read whole, with what it
// interpolates.
func (l *Lexer) Next() (Token, error) {
	t, err := l.read(&l.regexOK)
	if err != nil || t.Kind != String {
		return t, err
	}
	l.stack = append(l.stack[:0], frame{q: t.Quote})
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
// the rest. regexOK is the code's state of whether a / starts a slashy
// string, which read updates for the token it reads.
func (l *Lexer) read(regexOK *bool) (Token, error) {
	for {
		if err := l.charge(1); err != nil {
			return Token{}, err
		}
		if l.pos >= len(l.data) {
			return Token{Kind: EOF, Start: len(l.data), End: len(l.data), Line: l.LineOf(len(l.data))}, nil
		}
		if l.blank() {
			continue
		}
		skipped, err := l.comment()
		if err != nil {
			return Token{}, err
		}
		if !skipped {
			return l.token(regexOK)
		}
	}
}

// blank moves past the blank at pos, or the backslash that joins its line
// to the next, and reports whether there was one.
func (l *Lexer) blank() bool {
	d := l.data
	switch c := d[l.pos]; {
	case c == ' ' || c == '\t' || c == '\f' && l.dialect == Groovy24:
		// Groovy 4's blank is a space or a tab alone (GroovyLexer.g4, WS);
		// token refuses a form feed there.
		l.pos++
	case c == '\\' && lineEndAt(d, l.pos+1):
		// A backslash before a line end, a LF, a CRLF or a lone CR as
		// Groovy's ONE_NL reads them, joins the two lines.
		l.pos = lineend.Next(d, l.pos+1)
	default:
		return false
	}
	return true
}

// comment moves past the comment at pos, the #! lines at the file's start,
// a // line or a /* */ block, and reports whether there was one. Groovy 4
// reads #! lines that follow the first one as comments too (SH_COMMENT).
func (l *Lexer) comment() (bool, error) {
	d := l.data
	at := d[l.pos:]
	switch {
	case l.pos == 0 && bytes.HasPrefix(at, []byte("#!")):
		l.pos = l.shebang()
	case bytes.HasPrefix(at, []byte("//")):
		l.pos = lineEnd(d, l.pos)
	case bytes.HasPrefix(at, []byte("/*")):
		end := bytes.Index(at[2:], []byte("*/"))
		if end < 0 {
			return false, l.lexError(l.pos, "a /* comment is not closed")
		}
		l.pos += 2 + end + 2
	default:
		return false, nil
	}
	return true, nil
}

// shebang is the end of the #! comment at the file's start: its first
// line, and in Groovy 4 each next line that starts with #! too.
func (l *Lexer) shebang() int {
	d := l.data
	end := lineEnd(d, 0)
	for l.dialect == Groovy4 && end < len(d) {
		next := lineend.Next(d, end)
		if !bytes.HasPrefix(d[next:], []byte("#!")) {
			break
		}
		end = lineEnd(d, next)
	}
	return end
}

// token reads the token that starts at pos, which is neither a blank nor a
// comment.
func (l *Lexer) token(regexOK *bool) (Token, error) {
	start := l.pos
	t := Token{Start: start, Line: l.LineOf(start)}
	switch c := l.data[start]; {
	case c == '\n' || c == '\r':
		l.newline(&t, regexOK)
	case c == '\f':
		return Token{}, l.lexError(start, "a form feed outside a string or a comment, which Groovy 4 refuses (it reads a space or a tab as a blank)")
	case l.stringStart(&t, *regexOK):
		*regexOK = false
	case isNameStart(c) || isDigit(c):
		l.word(&t, regexOK)
	default:
		if err := l.punct(&t, regexOK); err != nil {
			return Token{}, err
		}
	}
	t.End = l.pos
	return t, nil
}

// newline reads a line end into t: a CRLF is one, and so is a lone CR, the
// Macintosh newline of groovy.g's ONE_NL. Outside ( and [ a / after it
// starts a slashy string.
func (l *Lexer) newline(t *Token, regexOK *bool) {
	l.pos = lineend.Next(l.data, l.pos)
	t.Kind = Newline
	if l.parens[len(l.parens)-1] == 0 {
		*regexOK = true
	}
}

// stringStart reads the opening delimiter of a string at t's start into t,
// and reports whether one is there. A / or $/ opens one only where regexOK
// says a / starts a slashy string.
func (l *Lexer) stringStart(t *Token, regexOK bool) bool {
	d, start := l.data, t.Start
	switch c := d[start]; {
	case c == '\'' || c == '"':
		t.Quote = quoteAt(d, start)
	case c == '/' && regexOK:
		t.Quote = Slashy
	case regexOK && bytes.HasPrefix(d[start:], []byte("$/")):
		t.Quote = DollarSlashy
	default:
		return false
	}
	t.Kind = String
	l.pos += len(opening[t.Quote])
	return true
}

// quoteAt is the form of the string whose ' or " is at off: single or
// double, or the triple form of either.
func quoteAt(d []byte, off int) Quote {
	c, q := d[off], Single
	if c == '"' {
		q = Double
	}
	if bytes.HasPrefix(d[off:], []byte{c, c, c}) {
		q += TripleSingle - Single
	}
	return q
}

// word reads the name or the number at t's start into t.
func (l *Lexer) word(t *Token, regexOK *bool) {
	d, start := l.data, t.Start
	if isNameStart(d[start]) {
		l.pos = nameEnd(d, start)
		t.Kind = Name
		*regexOK = l.regexAfter(string(d[start:l.pos]))
		return
	}
	l.pos = numberEnd(d, start)
	t.Kind, *regexOK = Number, false
}

// regexAfter reports whether a / after the name n starts a slashy string.
func (l *Lexer) regexAfter(n string) bool {
	if l.dialect == Groovy4 {
		return keywords4[n]
	}
	return regexAfterName[n]
}

// punct reads the @ or the operator at t's start into t, and keeps the
// count of brackets for it.
func (l *Lexer) punct(t *Token, regexOK *bool) error {
	if l.data[t.Start] == '@' {
		l.pos++
		t.Kind, *regexOK = At, true
		return nil
	}
	t.Kind, t.Op = Op, operator(l.data[t.Start:])
	l.pos += len(t.Op)
	*regexOK = !valueEnds[t.Op]
	return l.bracket(*t)
}

// bracket keeps the count of ( and [ for the bracket t: a { starts a level
// of its own, and the } that closes it returns to the level around it, as
// in groovy.g's pushParenLevel and popParenLevel. A ) or ] that closes
// nothing at its level is Groovy's error, and is refused here, before the
// count goes below 0 and lets a / after a line end start a slashy string.
func (l *Lexer) bracket(t Token) error {
	top := &l.parens[len(l.parens)-1]
	switch t.Op {
	case "(", "[", "?[":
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
// delimiter or to a ${ that opens code inside it.
func (l *Lexer) text(top *frame) error {
	d, q, start := l.data, top.q, l.pos
	for {
		if err := l.textByte(q, start); err != nil {
			return err
		}
		// An escape comes before the end, so \" and $/ do not close.
		n, err := l.escape(q)
		if err != nil {
			return err
		}
		if n > 0 {
			l.pos += n
			continue
		}
		if bytes.HasPrefix(d[l.pos:], []byte(closing[q])) {
			l.pos += l.quotesBeforeClose(q)
			l.closeString(top)
			return nil
		}
		if entered, err := l.plain(q); entered || err != nil {
			return err
		}
	}
}

// quotesBeforeClose is how many quotes of a run that starts at pos belong
// to a triple string's text before the three that close it. Groovy 4 reads
// a quote as text while four or five quotes follow from it, so """a""""
// is a" and """a""""" is a"" (GroovyLexer.g4, TdqStringCharacter); a run
// of six or more closes at its first three. Groovy 2.4 closes at the first
// three.
func (l *Lexer) quotesBeforeClose(q Quote) int {
	if l.dialect != Groovy4 || (q != TripleSingle && q != TripleDouble) {
		return 0
	}
	c, n := l.data[l.pos], 0
	for l.pos+n < len(l.data) && l.data[l.pos+n] == c {
		n++
	}
	if n == 4 || n == 5 {
		return n - 3
	}
	return 0
}

// textByte refuses the string of form q that starts at offset start when
// the file ends in it, or a line ends in it and its form is one line long,
// and charges the budget for the byte at pos.
func (l *Lexer) textByte(q Quote, start int) error {
	if l.pos >= len(l.data) {
		return l.lexError(start, "a string is not closed: errata looked for its closing %s to the end of the file", closing[q])
	}
	if err := l.charge(1); err != nil {
		return err
	}
	if c := l.data[l.pos]; (c == '\n' || c == '\r') && (q == Single || q == Double) {
		return l.lexError(l.pos, "a string in %s ends at the line's end; Groovy reads a string over several lines only in ''' or \"\"\"", opening[q])
	}
	return nil
}

// closeString moves past the closing delimiter of the string of frame top
// and leaves it. A string in the code of a ${ } goes to the watcher.
func (l *Lexer) closeString(top *frame) {
	l.pos += len(closing[top.q])
	t := top.tok
	l.stack = l.stack[:len(l.stack)-1]
	if len(l.stack) > 0 {
		t.End = l.pos
		l.watch(t)
	}
}

// plain moves past the text at pos in a string of form q: a $name the
// string interpolates, or one byte. At a ${ it opens the code inside and
// reports true. Groovy 4 refuses a $ in a string in " or """ that neither
// { nor a name's first letter follows, a $ among them: there every $
// starts a template (GroovyLexer.g4, DqStringCharacter and
// TdqStringCharacter exclude it, GStringPart takes it, and
// GSTRING_TYPE_SELECTOR_MODE then matches only { or IdentifierInGString,
// whose JavaLetterInGString is no $). In a slashy or dollar slashy string
// such a $ is text (SlashyStringCharacter and DollarSlashyStringCharacter,
// Dollar where isFollowedByJavaLetterInGString is false).
func (l *Lexer) plain(q Quote) (bool, error) {
	d, p := l.data, l.pos
	if d[p] == '$' && q.Interpolates() && p+1 < len(d) {
		switch {
		case d[p+1] == '{':
			return true, l.openCode()
		case isNameStart(d[p+1]) && d[p+1] != '$':
			l.pos = dottedEnd(d, p+1, l.dialect)
			return false, nil
		case l.refusesLoneDollar(q):
			return false, l.lexError(p, "a $ that neither a name nor { follows, in a string in %s: Groovy 4 reads every $ there as the start of a template; write \\$ for a dollar", opening[q])
		}
	}
	l.pos++
	return false, nil
}

// refusesLoneDollar reports whether a string of form q refuses a $ that
// neither { nor a name follows: Groovy 4's " and """.
func (l *Lexer) refusesLoneDollar(q Quote) bool {
	return l.dialect == Groovy4 && (q == Double || q == TripleDouble)
}

// openCode moves past the ${ at pos and enters the code inside it.
func (l *Lexer) openCode() error {
	if err := l.enter(l.pos); err != nil {
		return err
	}
	if l.code != nil {
		l.code.EnterCode(l.pos)
	}
	l.pos += 2
	l.stack = append(l.stack, frame{regexOK: true})
	return nil
}

// interpolated reads one token of the code of a ${ }, which ends at the }
// that closes it, and enters a string the token starts. The watcher is
// handed every token but that }.
func (l *Lexer) interpolated(top *frame) error {
	t, err := l.read(&top.regexOK)
	if err != nil {
		return err
	}
	switch {
	case t.Kind == EOF:
		return l.lexError(l.pos, "a ${ in a string is not closed: errata looked for its } to the end of the file")
	case t.Kind == String:
		l.stack = append(l.stack, frame{q: t.Quote, tok: t})
		return nil
	case t.Is("{"):
		top.braces++
	case t.Is("}") && top.braces == 0:
		l.leaveCode(t.Start)
		return nil
	case t.Is("}"):
		top.braces--
	}
	l.watch(t)
	return nil
}

// leaveCode leaves the code of the ${ } on top of the stack, whose } is at
// off.
func (l *Lexer) leaveCode(off int) {
	l.stack = l.stack[:len(l.stack)-1]
	if l.code != nil {
		l.code.LeaveCode(off)
	}
}

// watch hands t to the watcher, if there is one.
func (l *Lexer) watch(t Token) {
	if l.code != nil {
		l.code.CodeToken(t)
	}
}

// escape is the length of an escape at pos in a string of form q, which
// the string's end does not close on, or 0. In Groovy 4 a backslash
// escape Groovy refuses is refused.
func (l *Lexer) escape(q Quote) (int, error) {
	n := escape(l.data, l.pos, q, l.dialect)
	if n < 0 {
		return 0, l.lexError(l.pos, "the escape %s, which Groovy 4 refuses; it reads \\b, \\t, \\n, \\f, \\r, \\s, \\\", \\', \\\\, \\$, an octal escape, \\u and four hex digits, and a backslash before a line end", quoteBytes(l.data[l.pos:min(l.pos+2, len(l.data))]))
	}
	return n, nil
}

// quoteBytes is b quoted for a message.
func quoteBytes(b []byte) string { return fmt.Sprintf("%q", b) }

// escape is the length of an escape at off in a string of form q, or 0,
// or -1 for a backslash escape the dialect d refuses. In ' and " strings
// and their triple forms a backslash escapes the byte after it, or a CR
// LF; in a slashy string only \/ is an escape, and in a dollar slashy
// string $$ and $/, and in Groovy 4 $/$ too.
func escape(data []byte, off int, q Quote, d Dialect) int {
	if off+1 >= len(data) {
		return 0
	}
	c, next := data[off], data[off+1]
	switch q {
	case Slashy:
		if c == '\\' && next == '/' {
			return 2
		}
	case DollarSlashy:
		return dollarEscape(data, off, d)
	default:
		if d == Groovy4 {
			return backslashEscape4(data, off)
		}
		return backslashEscape(data, off)
	}
	return 0
}

// dollarEscape is the length of the escape at off in a dollar slashy
// string: $$ or $/ in both dialects, and in Groovy 4 $/$ where no $ comes
// before it, and $/ only where no $ follows (GroovyLexer.g4,
// DollarSlashyStringCharacter), so $/$ closes no string there.
func dollarEscape(data []byte, off int, d Dialect) int {
	if data[off] != '$' {
		return 0
	}
	switch next := data[off+1]; {
	case next == '$':
		return 2
	case next != '/':
		return 0
	case d != Groovy4:
		return 2
	case off+2 < len(data) && data[off+2] == '$':
		if off > 0 && data[off-1] == '$' {
			return 0
		}
		return 3
	}
	return 2
}

// backslashEscape is the length of the escape at off, which a byte
// follows, in a ' or " string or a triple form of either: a backslash and
// a CR LF, a backslash and the byte after it, or 0.
func backslashEscape(data []byte, off int) int {
	if data[off] != '\\' {
		return 0
	}
	if data[off+1] == '\r' && off+2 < len(data) && data[off+2] == '\n' {
		return 3
	}
	return 2
}

// backslashEscape4 is Groovy 4's backslashEscape: the escapes of
// GroovyLexer.g4's EscapeSequence, and -1 for a backslash before anything
// else.
func backslashEscape4(data []byte, off int) int {
	if data[off] != '\\' {
		return 0
	}
	switch c := data[off+1]; {
	case c == '\r' || c == '\n':
		return backslashEscape(data, off)
	case bytes.IndexByte([]byte(`btnfrs"'\$`), c) >= 0:
		return 2
	case '0' <= c && c <= '7':
		return octalEscape(data, off)
	case c == 'u':
		return unicodeEscape(data, off)
	}
	return -1
}

// octalEscape is the length of the octal escape at off: a backslash and one
// or two octal digits, or three when the first is 0 to 3.
func octalEscape(data []byte, off int) int {
	n := 2
	limit := 3
	if data[off+1] <= '3' {
		limit = 4
	}
	for n < limit && off+n < len(data) && '0' <= data[off+n] && data[off+n] <= '7' {
		n++
	}
	return n
}

// unicodeEscape is the length of the \u escape at off, four hex digits
// after the u, or -1.
func unicodeEscape(data []byte, off int) int {
	if off+6 > len(data) {
		return -1
	}
	for _, c := range data[off+2 : off+6] {
		if !isHex(c) {
			return -1
		}
	}
	return 6
}

// isHex reports whether c is a hex digit.
func isHex(c byte) bool {
	return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// lineEndAt reports whether a line end, a LF or a CR, starts at offset i
// of d. It reads the one byte: the lexer asks at every backslash, and a
// scan to the next line end there made a run of backslashes quadratic.
func lineEndAt(d []byte, i int) bool { return i < len(d) && (d[i] == '\n' || d[i] == '\r') }

// lineEnd is the offset of the line end at or after off, a LF or a CR, or
// the end of d: groovy.g's SL_COMMENT stops before either.
func lineEnd(d []byte, off int) int {
	if i := bytes.IndexAny(d[off:], "\r\n"); i >= 0 {
		return off + i
	}
	return len(d)
}

// isNameStart reports whether c starts a name: a letter, _, $, or a byte of
// a character outside ASCII, which Groovy reads as a letter.
func isNameStart(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

// nameEnd is the end of the name that starts at off.
func nameEnd(d []byte, off int) int {
	off++
	for off < len(d) && (isNameStart(d[off]) || '0' <= d[off] && d[off] <= '9') {
		off++
	}
	return off
}

// dottedEnd is the end of the $a.b.c a string interpolates, starting at
// the name after the $. In Groovy 4 a name in a string holds no $
// (GroovyLexer.g4, IdentifierInGString), so "$a$b" is two references.
func dottedEnd(d []byte, off int, dialect Dialect) int {
	end := nameEnd
	if dialect == Groovy4 {
		end = gstringNameEnd
	}
	off = end(d, off)
	for off+1 < len(d) && d[off] == '.' && isNameStart(d[off+1]) && d[off+1] != '$' {
		off = end(d, off+1)
	}
	return off
}

// gstringNameEnd is the end of the name that starts at off in a Groovy 4
// string: its letters, digits and _, and no $.
func gstringNameEnd(d []byte, off int) int {
	off++
	for off < len(d) && d[off] != '$' && (isNameStart(d[off]) || isDigit(d[off])) {
		off++
	}
	return off
}

// RefEnd is the end of the $a.b.c reference whose $ is at off in the body
// of a string that interpolates, or off when no name follows the $.
func (dialect Dialect) RefEnd(d []byte, off int) int {
	if off+1 >= len(d) || !isNameStart(d[off+1]) || d[off+1] == '$' {
		return off
	}
	return dottedEnd(d, off+1, dialect)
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
	for off < len(d) && (isNameStart(d[off]) && d[off] != '$' || isDigit(d[off])) {
		if signedExponent(d, off) {
			off += 2
		}
		off++
	}
	return off
}

// signedExponent reports whether an exponent with a sign and a digit, such
// as e+1, starts at off.
func signedExponent(d []byte, off int) bool {
	return (d[off] == 'e' || d[off] == 'E') && off+2 < len(d) && (d[off+1] == '+' || d[off+1] == '-') && isDigit(d[off+2])
}

// operators are Groovy's operators of more than one byte, longest first,
// so the lexer takes the longest that matches.
var operators = []string{
	">>>=", "<=>", "===", "!==", "==~", "**=", "<<=", ">>=", ">>>", "..<", "...", "?.@",
	"==", "!=", "<=", ">=", "&&", "||", "++", "--", "**", "+=", "-=", "*=", "/=", "%=", "&=", "^=", "|=",
	"=~", "<<", ">>", "->", "::", "?.", "*.", ".&", ".@", "?:", "?=", "..", "?[",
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

// valueEnds are the operators after which a / divides, as in Groovy's own
// lexer: a closing bracket and ++ or --.
var valueEnds = map[string]bool{")": true, "]": true, "}": true, "++": true, "--": true}

// regexAfterName are the names after which a / starts a slashy string. In
// Groovy 2.4, which Jenkins compiles a pipeline with, a / divides after a
// name and after every keyword but these six (groovy.g,
// isExpressionEndingToken), so return /re/ is a division there.
var regexAfterName = map[string]bool{
	"abstract": true, "const": true, "do": true, "final": true, "goto": true, "strictfp": true,
}

// keywords4 are Groovy 4's keywords after which a / starts a slashy string:
// every keyword of GroovyLexer.g4 but this, null, true and false, which end
// a value as a name does (REGEX_CHECK_ARRAY). So return /re/ is a slashy
// string in Groovy 4.
var keywords4 = map[string]bool{
	"as": true, "def": true, "in": true, "trait": true, "threadsafe": true, "var": true,
	"abstract": true, "assert": true, "boolean": true, "break": true, "yield": true, "byte": true,
	"case": true, "catch": true, "char": true, "class": true, "const": true, "continue": true,
	"default": true, "do": true, "double": true, "else": true, "enum": true, "extends": true,
	"final": true, "finally": true, "float": true, "for": true, "if": true, "goto": true,
	"implements": true, "import": true, "instanceof": true, "int": true, "interface": true,
	"long": true, "native": true, "new": true, "package": true, "permits": true, "private": true,
	"protected": true, "public": true, "record": true, "return": true, "sealed": true,
	"short": true, "static": true, "strictfp": true, "super": true, "switch": true,
	"synchronized": true, "throw": true, "throws": true, "transient": true, "try": true,
	"void": true, "volatile": true, "while": true,
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// cursor gives the line of an offset by counting the line ends between it
// and the offset asked before, as core.LineCursor does, so offsets in file
// order take one pass over the file.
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
