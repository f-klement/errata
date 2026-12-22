package gradlescan

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/groovylex"
	"github.com/f-klement/errata/internal/extract/core/kotlinlex"
	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// lines is the line of an offset inside a string token, counted on from
// the last offset asked about, so a string's templates cost one pass over
// it.
type lines struct {
	data       []byte
	from, line int
}

func (l *lines) at(off int) int {
	l.line += lineend.Count(l.data, l.from, off)
	l.from = off
	return l.line
}

// tkind is what a token of the scan is, the same for both DSLs.
type tkind uint8

const (
	tEOF tkind = iota
	tName
	tNumber
	tString
	tChar
	tOp
	tAt
)

// tok is one token of either lexer, with the line ends before it folded
// into nl.
type tok struct {
	kind       tkind
	op         string
	start, end int
	line       int
	// nl is whether a line end stands between the token before and this one.
	nl bool
	// str is a string's text and templates, nil for any other token.
	str *Expr
}

// is reports whether t is the operator op.
func (t tok) is(op string) bool { return t.kind == tOp && t.op == op }

// source is a run of tokens: a file's, or the code of a template.
type source interface {
	next() (tok, error)
}

// maxCode is the most tokens the scan keeps of the code of one template.
// A reference is a few tokens; code longer than this is not literal, and
// the scan keeps none of it, so a template holds no more than this.
const maxCode = 64

// capture is the code of one ${ } of a string, as its tokens.
type capture struct {
	start, end int // the template's $ and the end of its }
	toks       []tok
	// whole is false when the code held more than maxCode tokens or a
	// template of its own, so the scan reads it as computed.
	whole bool
}

// watch collects the code of each template of the string being read: the
// lexers hand it each token of a ${ }, and of a string inside it.
type watch struct {
	depth int
	caps  []capture
	conv  func(any) tok
}

func (w *watch) enter(off int) {
	if w.depth++; w.depth == 1 {
		w.caps = append(w.caps, capture{start: off, whole: true})
		return
	}
	w.caps[len(w.caps)-1].whole = false
}

func (w *watch) token(t any) {
	c := &w.caps[len(w.caps)-1]
	if w.depth != 1 || !c.whole {
		return
	}
	if len(c.toks) == maxCode {
		c.whole = false
		return
	}
	c.toks = append(c.toks, w.conv(t))
}

func (w *watch) leave(off int) {
	if w.depth--; w.depth == 0 {
		w.caps[len(w.caps)-1].end = off + 1
	}
}

// groovySource reads a Groovy DSL file with groovylex in Groovy 4's
// dialect, which Gradle 9 compiles a build script with.
type groovySource struct {
	data []byte
	lx   *groovylex.Lexer
	w    *watch
	dog  *watchdog
	line int // the line of the last token read, for the watchdog
}

func newGroovySource(data []byte, b Budget, dog *watchdog) *groovySource {
	s := &groovySource{data: data, dog: dog, line: 1, lx: groovylex.New(data, groovylex.Groovy4, b)}
	s.w = &watch{conv: func(t any) tok { return s.convert(t.(groovylex.Token)) }}
	s.lx.Watch(s)
	return s
}

func (s *groovySource) EnterCode(off int)           { s.w.enter(off) }
func (s *groovySource) CodeToken(t groovylex.Token) { s.w.token(t) }
func (s *groovySource) LeaveCode(off int)           { s.w.leave(off) }

func (s *groovySource) next() (tok, error) {
	nl := false
	for {
		s.dog.tick(s.line)
		s.w.caps = s.w.caps[:0]
		t, err := s.lx.Next()
		if err != nil {
			return tok{}, lexError(err)
		}
		s.line = t.Line
		if t.Kind == groovylex.Newline {
			nl = true
			continue
		}
		out := s.convert(t)
		out.nl = nl
		if t.Kind == groovylex.String {
			out.str = groovyString(s.data, t, s.w.caps)
		}
		return out, nil
	}
}

// convert is the scan's token of t. A string inside the code of a
// template comes with no code of its own: its $name templates are read,
// and a ${ makes it computed.
func (s *groovySource) convert(t groovylex.Token) tok {
	out := tok{start: t.Start, end: t.End, line: t.Line}
	switch t.Kind {
	case groovylex.EOF:
		out.kind = tEOF
	case groovylex.Name:
		out.kind = tName
	case groovylex.Number:
		out.kind = tNumber
	case groovylex.String:
		out.kind = tString
		out.str = groovyString(s.data, t, nil)
	case groovylex.At:
		out.kind = tAt
	default:
		out.kind, out.op = tOp, t.Op
	}
	return out
}

// decoder reads the body of a string token into its text and templates.
type decoder struct {
	data []byte
	e    *Expr
	ln   *lines
	body []byte
	off  int // the body's offset in data
	i    int // the offset in body read to
	text []byte
	caps []capture
	dog  *watchdog
}

func newDecoder(data, body []byte, off int, e *Expr, caps []capture) *decoder {
	return &decoder{data: data, e: e, ln: &lines{data: data, from: e.Start, line: e.Line}, body: body, off: off, caps: caps, dog: newWatchdog(len(body))}
}

// flush ends the text read so far as a part.
func (d *decoder) flush() {
	if len(d.text) > 0 {
		d.e.Parts = append(d.e.Parts, Part{Text: string(d.text)})
		d.text = nil
	}
}

// plain keeps the n bytes at i as text.
func (d *decoder) plain(n int) bool {
	d.text = append(d.text, d.body[d.i:d.i+n]...)
	d.i += n
	return true
}

// escape keeps the rune r, which n bytes at i write, as text, and reports
// ok.
func (d *decoder) escape(r rune, n int, ok bool) bool {
	d.text = utf8.AppendRune(d.text, r)
	d.i += n
	return ok
}

// code reads the template whose ${ } the lexer handed over at i as a part,
// and reports whether one starts there.
func (d *decoder) code(scan codeScanner) bool {
	if len(d.caps) == 0 || d.off+d.i != d.caps[0].start {
		return false
	}
	d.flush()
	c := d.caps[0]
	d.e.Parts = append(d.e.Parts, Part{Code: captured(d.data, c, d.ln.at(c.start), scan)})
	d.i, d.caps = c.end-d.off, d.caps[1:]
	return true
}

// ref reads the $name template whose name runs from start to end in body
// as a part.
func (d *decoder) ref(start, end int) bool {
	d.flush()
	d.e.Parts = append(d.e.Parts, Part{Code: refExpr(d.data, d.off+start, d.off+end, d.ln.at(d.off+start))})
	d.i = end
	return true
}

// opensCode reports whether the template at i, after its n $, is a ${ }
// the lexer handed over no code of, as it does not inside a template's
// code.
func (d *decoder) opensCode(n int) bool {
	return d.caps == nil && d.i+n < len(d.body) && d.body[d.i+n] == '{'
}

// done is the string's expression once its body is read: computed when a
// step refused it.
func (d *decoder) done(read bool) *Expr {
	if !read {
		return computed(d.e)
	}
	d.flush()
	return finish(d.e)
}

// groovyString is the expression a Groovy string token is: its text read
// as Groovy reads it, and its templates, each $name and ${ } whose code
// caps holds. A string inside a template's code comes with caps nil: its
// $name templates are read as ever, and a ${ then makes it computed, as
// the scan has no tokens of that code.
func groovyString(data []byte, t groovylex.Token, caps []capture) *Expr {
	e := &Expr{Kind: Literal, Lit: LitString, Start: t.Start, End: t.End, Line: t.Line}
	d := newDecoder(data, t.Body(data), t.Start+len(t.Quote.Open()), e, caps)
	read := true
	for read && d.i < len(d.body) {
		d.dog.tick(d.ln.at(d.off + d.i))
		read = d.groovyStep(t.Quote)
	}
	return d.done(read)
}

// groovyStep reads the text, escape or template at i of a string of form
// q, and reports false for one errata does not decode. Groovy may read a
// CR as a line end in a string; errata does not say which text it holds.
func (d *decoder) groovyStep(q groovylex.Quote) bool {
	c := d.body[d.i]
	switch {
	case c == '\r':
		return false
	case c == '\\' || dollarEscape(d.body, d.i, q):
		return d.escape(groovyEscape(d.body, d.i, q))
	case c == '$' && q.Interpolates():
		return d.groovyTemplate()
	}
	return d.plain(1)
}

// dollarEscape reports whether an escape of a dollar slashy string, $$ or
// $/, starts at i.
func dollarEscape(b []byte, i int, q groovylex.Quote) bool {
	return q == groovylex.DollarSlashy && b[i] == '$' && i+1 < len(b) && (b[i+1] == '$' || b[i+1] == '/')
}

// groovyTemplate reads the template at the $ at i: a ${ } or a $name, or
// the $ as text when no name follows it.
func (d *decoder) groovyTemplate() bool {
	if d.code(scanGroovyCode) {
		return true
	}
	if end := groovylex.Groovy4.RefEnd(d.body, d.i); end > d.i {
		return d.ref(d.i+1, end)
	}
	if d.opensCode(1) {
		return false
	}
	return d.plain(1)
}

// groovyEscape decodes the escape at i in the body of a string of form q:
// in a slashy string \/ alone, in a dollar slashy string $$, $/ and $/$,
// and elsewhere Groovy 4's backslash escapes. ok is false for an escape
// errata leaves to Groovy: a backslash before a line end, which joins the
// lines in one form and not in another, and any backslash of a slashy
// string but \/, which Groovy keeps.
func groovyEscape(b []byte, i int, q groovylex.Quote) (r rune, n int, ok bool) {
	switch q {
	case groovylex.Slashy:
		return slashyEscape(b, i)
	case groovylex.DollarSlashy:
		return dollarSlashyEscape(b, i)
	default:
		return backslashEscape(b, i)
	}
}

// slashyEscape decodes \/, the one escape of a slashy string.
func slashyEscape(b []byte, i int) (rune, int, bool) {
	if i+1 < len(b) && b[i+1] == '/' {
		return '/', 2, true
	}
	return 0, 0, false
}

// dollarSlashyEscape decodes $$ and $/ in a dollar slashy string, and a
// backslash, which is text there.
func dollarSlashyEscape(b []byte, i int) (rune, int, bool) {
	switch {
	case b[i] == '\\':
		return '\\', 1, true
	case bytes.HasPrefix(b[i:], []byte("$/$")) && (i == 0 || b[i-1] != '$'):
		// Groovy 4 reads $/$ as one escape, and errata does not say
		// which text it stands for.
		return 0, 0, false
	case bytes.HasPrefix(b[i:], []byte("$$")):
		return '$', 2, true
	}
	return '/', 2, true
}

// simpleEscapes are Groovy 4's escapes of one letter, by that letter.
var simpleEscapes = map[byte]rune{
	'b': '\b', 't': '\t', 'n': '\n', 'f': '\f', 'r': '\r', 's': ' ',
	'"': '"', '\'': '\'', '\\': '\\', '$': '$',
}

// backslashEscape decodes the backslash escape at i of a string in quotes.
func backslashEscape(b []byte, i int) (rune, int, bool) {
	if i+1 >= len(b) {
		return 0, 0, false
	}
	c := b[i+1]
	if r, ok := simpleEscapes[c]; ok {
		return r, 2, true
	}
	if c == 'u' {
		return hexRune(b[i+2 : i+6]), 6, true
	}
	if '0' <= c && c <= '7' {
		return octal(b, i)
	}
	return 0, 0, false
}

// octal decodes the octal escape at i, which the lexer has read: one or two
// digits, or three when the first is 0 to 3.
func octal(b []byte, i int) (rune, int, bool) {
	limit := 3
	if b[i+1] <= '3' {
		limit = 4
	}
	var r rune
	n := 1
	for n < limit && i+n < len(b) && '0' <= b[i+n] && b[i+n] <= '7' {
		r = r*8 + rune(b[i+n]-'0')
		n++
	}
	return r, n, true
}

// hexRune is the rune four hex digits write.
func hexRune(h []byte) rune {
	var r rune
	for _, c := range h {
		switch {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		default:
			r = r<<4 | rune(c-'A'+10)
		}
	}
	return r
}

// kotlinSource reads a Kotlin DSL file with kotlinlex.
type kotlinSource struct {
	data []byte
	lx   *kotlinlex.Lexer
	w    *watch
	dog  *watchdog
	line int // the line of the last token read, for the watchdog
}

func newKotlinSource(data []byte, b Budget, dog *watchdog) *kotlinSource {
	s := &kotlinSource{data: data, dog: dog, line: 1, lx: kotlinlex.New(data, b)}
	s.w = &watch{conv: func(t any) tok { return s.convert(t.(kotlinlex.Token)) }}
	s.lx.Watch(s)
	return s
}

func (s *kotlinSource) EnterCode(off int)           { s.w.enter(off) }
func (s *kotlinSource) CodeToken(t kotlinlex.Token) { s.w.token(t) }
func (s *kotlinSource) LeaveCode(off int)           { s.w.leave(off) }

func (s *kotlinSource) next() (tok, error) {
	nl := false
	for {
		s.dog.tick(s.line)
		s.w.caps = s.w.caps[:0]
		t, err := s.lx.Next()
		if err != nil {
			return tok{}, lexError(err)
		}
		s.line = t.Line
		if t.Kind == kotlinlex.Newline {
			nl = true
			continue
		}
		out := s.convert(t)
		out.nl = nl
		if t.Kind == kotlinlex.String {
			out.str = kotlinString(s.data, t, s.w.caps)
		}
		return out, nil
	}
}

// convert is the scan's token of t.
func (s *kotlinSource) convert(t kotlinlex.Token) tok {
	out := tok{start: t.Start, end: t.End, line: t.Line}
	switch t.Kind {
	case kotlinlex.EOF:
		out.kind = tEOF
	case kotlinlex.Name:
		out.kind = tName
	case kotlinlex.Number:
		out.kind = tNumber
	case kotlinlex.String:
		out.kind = tString
		out.str = kotlinString(s.data, t, nil)
	case kotlinlex.Char:
		out.kind = tChar
	case kotlinlex.At:
		out.kind = tAt
	default:
		out.kind, out.op = tOp, t.Op
	}
	return out
}

// kotlinString is the expression a Kotlin string token is: its text read
// as Kotlin reads it, and its templates, each $name and ${ } whose code
// caps holds, each starting with the string's run of $.
func kotlinString(data []byte, t kotlinlex.Token, caps []capture) *Expr {
	body := t.Body(data)
	e := &Expr{Kind: Literal, Lit: LitString, Start: t.Start, End: t.End, Line: t.Line}
	d := newDecoder(data, body, t.End-len(t.Quote.Close())-len(body), e, caps)
	read := true
	for read && d.i < len(d.body) {
		d.dog.tick(d.ln.at(d.off + d.i))
		read = d.kotlinStep(t)
	}
	return d.done(read)
}

// kotlinStep reads the text, escape or template at i of the string t, and
// reports false for one errata does not decode.
func (d *decoder) kotlinStep(t kotlinlex.Token) bool {
	switch c := d.body[d.i]; {
	case c == '\r':
		return false
	case c == '$':
		return d.kotlinDollars(t.Dollars)
	case c == '\\' && t.Quote == kotlinlex.Line:
		r, n := kotlinlex.Escape(d.body, d.i)
		return d.escape(r, n, true)
	}
	return d.plain(1)
}

// kotlinDollars reads the run of $ at i in a string whose templates start
// with n of them: text when it is shorter, else its $ but the last n as
// text and the template that the last n start.
func (d *decoder) kotlinDollars(n int) bool {
	run := 0
	for d.i+run < len(d.body) && d.body[d.i+run] == '$' {
		run++
	}
	if run < n || d.i+run >= len(d.body) {
		return d.plain(run)
	}
	d.plain(run - n)
	if d.code(scanKotlinCode) {
		return true
	}
	if end := kotlinlex.RefEnd(d.body, d.i+n); end > d.i+n {
		return d.ref(d.i+n, end)
	}
	if d.opensCode(n) {
		return false
	}
	return d.plain(n)
}

// finish is the string expression e with its parts read: Literal with its
// text when it has no template, a Template otherwise.
func finish(e *Expr) *Expr {
	if len(e.Parts) == 0 {
		return e
	}
	if len(e.Parts) == 1 && e.Parts[0].Code == nil {
		e.Value, e.Parts = e.Parts[0].Text, nil
		return e
	}
	e.Kind = Template
	return e
}

// computed is the string expression e marked as one errata does not read.
func computed(e *Expr) *Expr {
	return &Expr{Kind: Other, Start: e.Start, End: e.End, Line: e.Line}
}

// refExpr is the expression of the name a $name template writes, from
// start to end in data, on line.
func refExpr(data []byte, start, end, line int) *Expr {
	var steps []Step
	for name := range strings.SplitSeq(string(data[start:end]), ".") {
		steps = append(steps, Step{Kind: StepName, Name: strings.Trim(name, "`")})
	}
	return &Expr{Kind: Chain, Steps: steps, Start: start, End: end, Line: line}
}

// codeScanner reads the tokens of a template's code as one expression.
type codeScanner func(data []byte, toks []tok) *Expr

// captured is the expression a template's code is, or Other when the scan
// did not keep its tokens, at the template's offsets and line.
func captured(data []byte, c capture, line int, scan codeScanner) *Expr {
	if !c.whole {
		return &Expr{Kind: Other, Start: c.start, End: c.end, Line: line}
	}
	e := scan(data, c.toks)
	if e.Kind == Other {
		e.Start, e.End, e.Line = c.start, c.end, line
	}
	return e
}

// scanGroovyCode and scanKotlinCode read the code of a template as one
// expression, Other unless it is one expression and nothing more.
func scanGroovyCode(data []byte, toks []tok) *Expr { return scanCode(data, toks, Groovy) }
func scanKotlinCode(data []byte, toks []tok) *Expr { return scanCode(data, toks, Kotlin) }

func scanCode(data []byte, toks []tok, dsl DSL) *Expr {
	p := newParser(data, dsl, &sliceSource{toks: toks}, nil, newWatchdog(len(toks)))
	if p.err != nil {
		return &Expr{Kind: Other}
	}
	e := p.expr()
	if p.err != nil || p.cur.kind != tEOF {
		return &Expr{Kind: Other}
	}
	return e
}

// sliceSource is the tokens of a template's code, which ends where they
// do.
type sliceSource struct {
	toks []tok
	end  int
}

func (s *sliceSource) next() (tok, error) {
	if len(s.toks) == 0 {
		return tok{kind: tEOF, start: s.end, end: s.end}, nil
	}
	t := s.toks[0]
	s.toks = s.toks[1:]
	s.end = t.end
	return t, nil
}

// lexError is a lexer's refusal as the scan's: an *Error, or a
// *DepthError for one nested too deep.
func lexError(err error) error {
	if e, ok := errors.AsType[*groovylex.Error](err); ok {
		return &Error{Line: e.Line, Msg: e.Msg}
	}
	if e, ok := errors.AsType[*kotlinlex.Error](err); ok {
		return &Error{Line: e.Line, Msg: e.Msg}
	}
	if e, ok := errors.AsType[*groovylex.DepthError](err); ok {
		return &DepthError{Line: e.Line}
	}
	if e, ok := errors.AsType[*kotlinlex.DepthError](err); ok {
		return &DepthError{Line: e.Line}
	}
	return err
}
