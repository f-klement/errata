package jenkins

import (
	"errors"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/groovylex"
)

// The lexer splits a Jenkinsfile into Groovy's tokens with core/groovylex
// in its Groovy 2.4 dialect, which Jenkins compiles a pipeline with. This
// file holds the reader's own view of a token, and words the refusal of a
// file nested too deep as core does.

// kind is what a token is.
type kind = groovylex.Kind

const (
	tokEOF     = groovylex.EOF
	tokNewline = groovylex.Newline
	tokName    = groovylex.Name   // a name or a keyword
	tokNumber  = groovylex.Number // a number, as written
	tokString  = groovylex.String // a string of any form; quote says which
	tokOp      = groovylex.Op     // an operator or a bracket; op holds its text
	tokAt      = groovylex.At     // @, which starts an annotation
)

// quote is a string's form.
type quote = groovylex.Quote

const (
	single       = groovylex.Single       // '...'
	double       = groovylex.Double       // "..."
	tripleSingle = groovylex.TripleSingle // '''...'''
	tripleDouble = groovylex.TripleDouble // """..."""
	slashy       = groovylex.Slashy       // /.../
	dollarSlashy = groovylex.DollarSlashy // $/.../$
)

// token is one token: its kind, where it starts and ends in the file, and
// the line it starts on.
type token struct {
	kind       kind
	quote      quote  // a string's form
	op         string // an operator's text
	start, end int
	line       int
}

// tokenOf is the reader's view of t.
func tokenOf(t groovylex.Token) token {
	return token{kind: t.Kind, quote: t.Quote, op: t.Op, start: t.Start, end: t.End, line: t.Line}
}

// text is the token's bytes in data.
func (t token) text(data []byte) []byte { return data[t.start:t.end] }

// is reports whether t is the operator op.
func (t token) is(op string) bool { return t.kind == tokOp && t.op == op }

// body is a string token's text between its delimiters.
func (t token) body(data []byte) []byte {
	return data[t.start+len(t.quote.Open()) : t.end-len(t.quote.Close())]
}

// lexer reads data's tokens in order.
type lexer struct {
	lx *groovylex.Lexer
	// code, when set, is handed the tokens of the code inside each ${ },
	// which next does not return.
	code codeWatcher
}

// codeWatcher is told of the code inside a string's ${ }: enterCode when
// a ${ opens, codeToken for each token of its code in order, a string
// inside it once the string is read whole, and leaveCode at the } that
// closes it.
type codeWatcher interface {
	enterCode()
	codeToken(t token)
	leaveCode()
}

func newLexer(data []byte, m *core.Meter) *lexer {
	l := &lexer{lx: groovylex.New(data, groovylex.Groovy24, m)}
	l.lx.Watch(l)
	return l
}

// EnterCode hands the opening of a ${ on to code.
func (l *lexer) EnterCode(int) {
	if l.code != nil {
		l.code.enterCode()
	}
}

// CodeToken hands a token of a ${ } on to code.
func (l *lexer) CodeToken(t groovylex.Token) {
	if l.code != nil {
		l.code.codeToken(tokenOf(t))
	}
}

// LeaveCode hands the closing of a ${ } on to code.
func (l *lexer) LeaveCode(int) {
	if l.code != nil {
		l.code.leaveCode()
	}
}

// lineOf is the line of offset off.
func (l *lexer) lineOf(off int) int { return l.lx.LineOf(off) }

// next is the next token. A string is read whole, with what it
// interpolates. A file nested too deep is refused as core words it.
func (l *lexer) next() (token, error) {
	t, err := l.lx.Next()
	if deep, ok := errors.AsType[*groovylex.DepthError](err); ok {
		return token{}, core.TooDeep(deep.Line)
	}
	return tokenOf(t), err
}
