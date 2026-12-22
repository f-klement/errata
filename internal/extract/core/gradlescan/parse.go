package gradlescan

import (
	"fmt"
	"regexp"
	"strings"
)

// parser reads a source's tokens into expressions and declarations. It
// looks at most two tokens ahead, keeps no token it has passed, and nests
// at most MaxDepth levels of blocks and of arguments in brackets, as the
// lexers do: a ( alone the lexer bounds.
type parser struct {
	data  []byte
	dsl   DSL
	src   source
	cur   tok
	ahead []tok // the tokens after cur, read ahead
	// prev is the token before cur, which says whether a line end after it
	// ends the expression.
	prev  tok
	err   error
	depth int
	visit func(Decl) error
	dog   *watchdog
}

func newParser(data []byte, dsl DSL, src source, visit func(Decl) error, dog *watchdog) *parser {
	p := &parser{data: data, dsl: dsl, src: src, visit: visit, dog: dog}
	p.cur = p.read()
	return p
}

// read is the source's next token, EOF once an error has stopped the scan.
func (p *parser) read() tok {
	if p.err != nil {
		return tok{kind: tEOF, start: len(p.data), end: len(p.data)}
	}
	t, err := p.src.next()
	if err != nil {
		p.err = err
		return tok{kind: tEOF, start: len(p.data), end: len(p.data)}
	}
	return t
}

// advance moves to the next token.
func (p *parser) advance() {
	p.dog.tick(p.cur.line)
	p.prev = p.cur
	if len(p.ahead) > 0 {
		p.cur = p.ahead[0]
		p.ahead = p.ahead[1:]
		return
	}
	p.cur = p.read()
}

// peek is the token n after cur, 1 or 2.
func (p *parser) peek(n int) tok {
	for len(p.ahead) < n {
		p.ahead = append(p.ahead, p.read())
	}
	return p.ahead[n-1]
}

// text is t's bytes.
func (p *parser) text(t tok) string { return string(p.data[t.start:t.end]) }

// fail stops the scan with a refusal at t's line, unless it has stopped.
func (p *parser) fail(t tok, format string, args ...any) {
	if p.err == nil {
		p.err = &Error{Line: t.line, Msg: fmt.Sprintf(format, args...)}
	}
}

// enter counts a level of nesting at t, and reports whether it is within
// MaxDepth; past it the scan stops.
func (p *parser) enter(t tok) bool {
	if p.depth++; p.depth > MaxDepth {
		if p.err == nil {
			p.err = &DepthError{Line: t.line}
		}
		return false
	}
	return true
}

func (p *parser) leave() { p.depth-- }

// groovyLeading are the operators that go on an expression from the line
// before when they start a line in the Groovy DSL: GroovyParser.g4 allows
// line ends before each of them (nls). They are a member access, a method
// pointer or reference (pathElement, 948-966); * and %, the / there being a
// slashy string's start; << >> >>> and the ranges, < > <= >=, in and
// !in, as, instanceof and !instanceof; == != === !== <=> =~ ==~; & ^ |;
// && ||; the ternary's ? and :, and ?:; and every assignment
// (expression, 795-877). The names among them are in groovyLeadingNames,
// and !in and !instanceof arrive as ! and a name.
var groovyLeading = map[string]bool{
	".": true, "?.": true, "*.": true, ".&": true, ".@": true, "?.@": true, "::": true,
	"*": true, "%": true, "<<": true, ">>": true, ">>>": true, "..": true, "..<": true,
	"<": true, ">": true, "<=": true, ">=": true,
	"==": true, "!=": true, "===": true, "!==": true, "<=>": true, "=~": true, "==~": true,
	"&": true, "^": true, "|": true, "&&": true, "||": true, "?": true, ":": true, "?:": true,
	"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "&=": true, "|=": true,
	"^=": true, "<<=": true, ">>=": true, ">>>=": true, "**=": true, "?=": true,
}

// groovyLeadingNames are the keywords among groovyLeading.
var groovyLeadingNames = map[string]bool{"as": true, "in": true, "instanceof": true}

// kotlinLeading are the operators that go on an expression from the line
// before when they start a line in the Kotlin DSL
// (KotlinExpressionParsing.java, ALLOW_NEWLINE_OPERATIONS, 231-238): . ?.
// : as as? ?: && ||. as? arrives as as and a ?.
var kotlinLeading = map[string]bool{".": true, "?.": true, ":": true, "?:": true, "&&": true, "||": true}

// continues reports whether cur goes on the expression of the token before
// it: it stands on the same line, or it starts its line with an operator
// that goes on the line before, or the line before ends in an operator
// that needs an operand after it.
func (p *parser) continues() bool {
	if !p.cur.nl {
		return true
	}
	if p.leads() {
		return true
	}
	// Kotlin has no ternary: its ? ends a nullable type, as String?.
	return p.prev.kind == tOp && !closesValue[p.prev.op] && (p.dsl != Kotlin || p.prev.op != "?")
}

// leads reports whether cur, at the start of its line, goes on the
// expression of the line before in the script's DSL.
func (p *parser) leads() bool {
	switch {
	case p.cur.kind == tName && p.dsl == Groovy:
		return groovyLeadingNames[p.text(p.cur)]
	case p.cur.kind == tName:
		return p.text(p.cur) == "as"
	case p.cur.kind != tOp:
		return false
	case p.dsl == Kotlin:
		return kotlinLeading[p.cur.op]
	case p.cur.op == "!":
		return p.notIn()
	}
	return groovyLeading[p.cur.op]
}

// notIn reports whether the ! at cur is Groovy's !in or !instanceof: the
// name follows it with nothing between.
func (p *parser) notIn() bool {
	n := p.peek(1)
	return n.kind == tName && n.start == p.cur.end && (p.text(n) == "in" || p.text(n) == "instanceof")
}

// closesValue are the operators that end a value, after which a line end
// ends the expression too.
var closesValue = map[string]bool{")": true, "]": true, "}": true, "++": true, "--": true, "!!": true}

// atEnd reports whether cur ends an expression: the end of the file, a
// bracket that closes, a comma, a semicolon, or a line end the expression
// does not go on past.
func (p *parser) atEnd() bool {
	switch {
	case p.cur.kind == tEOF:
		return true
	case p.cur.kind == tOp && (p.cur.op == ")" || p.cur.op == "]" || p.cur.op == "}" || p.cur.op == "," || p.cur.op == ";"):
		return true
	}
	return !p.continues()
}

// expr reads one expression to its end. What is not a literal, a template,
// a chain or Groovy's list or map is Other, read past.
func (p *parser) expr() *Expr {
	start := p.cur
	e := p.postfix(false)
	if e != nil {
		// The cast keeps the value, and e keeps its own offsets: the text
		// of the value, without the cast.
		p.stringCast(e)
	}
	if p.atEnd() && e != nil {
		return e
	}
	p.skipExpr()
	return &Expr{Kind: Other, Start: start.start, End: max(p.prev.end, start.start), Line: start.line}
}

// stringCast reads past a cast to String at cur, which keeps the value e
// before it: as String in both DSLs, Kotlin's usual read of a property,
// whose property() returns Any. Any other cast is left for the expression
// to read as Other. So is Kotlin's as String?, whose ? the expression
// does not read: set on a property that is not nullable, such as
// version, it does not compile (k-cast-nullable in the oracle corpus).
// So is Kotlin's cast of a number, a bool or null, which fails when
// Gradle runs it.
func (p *parser) stringCast(e *Expr) {
	if !p.isWord("as") || !p.continues() || p.dsl == Kotlin && e.Kind == Literal && e.Lit != LitString {
		return
	}
	if n := p.peek(1); n.kind != tName || p.text(n) != "String" {
		return
	}
	p.advance()
	p.advance()
}

// skipExpr reads past the rest of an expression, its brackets whole.
func (p *parser) skipExpr() {
	depth := 0
	for p.cur.kind != tEOF {
		if depth == 0 && p.atEnd() {
			return
		}
		if p.cur.kind == tOp {
			switch p.cur.op {
			case "(", "[", "{", "?[":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
		p.advance()
	}
}

// skipBraces reads past the { at cur and the block it opens, to its }.
func (p *parser) skipBraces() {
	depth := 0
	for p.cur.kind != tEOF {
		if p.cur.kind == tOp {
			switch p.cur.op {
			case "(", "[", "{", "?[":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
		p.advance()
		if depth == 0 {
			return
		}
	}
}

// plainNumber is a number that reads as the text it is written in: a
// decimal integer. Any other, such as 1_000, 0x10, 10L or 1.50, is Other.
var plainNumber = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// postfix reads a primary and the steps after it: names after dots, calls,
// indexes, and in an expression a closure after a call. It returns nil
// when cur starts no primary it reads. stopAtBrace leaves a { after the
// chain for the statement to read as a block.
func (p *parser) postfix(stopAtBrace bool) *Expr {
	e := p.primary()
	if e == nil {
		return nil
	}
	return p.steps(e, stopAtBrace)
}

// primary reads a string, a number, a name, an expression in ( ) or
// Groovy's list or map, and returns nil for any other token, which it
// does not read, or for a ( ) that does not close.
func (p *parser) primary() *Expr {
	t := p.cur
	switch {
	case t.kind == tString:
		p.advance()
		return t.str
	case t.kind == tNumber:
		p.advance()
		return p.number(t)
	case t.kind == tName:
		p.advance()
		return p.nameExpr(t)
	case t.is("("):
		return p.paren()
	case t.is("[") && p.dsl == Groovy:
		return p.listOrMap()
	}
	return nil
}

// number is the expression the number t is: Literal when it reads as the
// text it is written in, Other otherwise.
func (p *parser) number(t tok) *Expr {
	e := &Expr{Kind: Other, Start: t.start, End: t.end, Line: t.line}
	if text := p.text(t); plainNumber.MatchString(text) {
		e.Kind, e.Lit, e.Value = Literal, LitNumber, text
	}
	return e
}

// paren reads the expression in the ( ) at cur, nil when it does not
// close.
func (p *parser) paren() *Expr {
	p.advance()
	e := p.expr()
	if !p.cur.is(")") {
		return nil
	}
	p.advance()
	return e
}

// nameExpr is the expression a name token is: true, false or null, or the
// first step of a chain. A Kotlin name in backticks is its text inside
// them.
func (p *parser) nameExpr(t tok) *Expr {
	text := strings.Trim(p.text(t), "`")
	e := &Expr{Start: t.start, End: t.end, Line: t.line}
	switch text {
	case "true", "false":
		e.Kind, e.Lit, e.Value = Literal, LitBool, text
	case "null":
		e.Kind, e.Lit, e.Value = Literal, LitNull, text
	default:
		e.Kind, e.Steps = Chain, []Step{{Kind: StepName, Name: text}}
	}
	return e
}

// steps reads the steps after the primary e.
func (p *parser) steps(e *Expr, stopAtBrace bool) *Expr {
	for p.err == nil {
		p.dog.tick(p.cur.line)
		next, more := p.step(e, stopAtBrace)
		if !more {
			return next
		}
		e = next
		e.End = p.prev.end
	}
	return e
}

// step reads the step at cur onto e, and reports whether there was one.
// The expression is nil when brackets do not close.
func (p *parser) step(e *Expr, stopAtBrace bool) (*Expr, bool) {
	switch {
	case p.member():
		return p.memberStep(e)
	case p.sameLine("("):
		return p.callStep(e, ")", StepCall)
	case p.sameLine("[") || p.sameLine("?["):
		return p.callStep(e, "]", StepIndex)
	case p.sameLine("{") && !stopAtBrace && e.Kind == Chain:
		p.closureStep(e)
		return e, true
	}
	return e, false
}

// memberOps are the operators before a member's name.
var memberOps = map[string]bool{".": true, "?.": true, "*.": true}

// member reports whether cur is a member access that goes on the
// expression.
func (p *parser) member() bool {
	return p.cur.kind == tOp && memberOps[p.cur.op] && p.continues()
}

// sameLine reports whether cur is the operator op on the line of the
// token before it.
func (p *parser) sameLine(op string) bool { return p.cur.is(op) && !p.cur.nl }

// memberStep reads the . and the name after it onto e, or stops before a
// . that no name follows.
func (p *parser) memberStep(e *Expr) (*Expr, bool) {
	n := p.peek(1)
	if n.kind != tName {
		return e, false
	}
	p.advance()
	p.advance()
	e = p.chainOf(e)
	e.Steps = append(e.Steps, Step{Kind: StepName, Name: strings.Trim(p.text(n), "`")})
	return e, true
}

// callStep reads the arguments in the bracket at cur, which close closes,
// onto e as a step of kind.
func (p *parser) callStep(e *Expr, close string, kind StepKind) (*Expr, bool) {
	args, ok := p.args(close)
	if !ok {
		return nil, false
	}
	e = p.chainOf(e)
	e.Steps = append(e.Steps, Step{Kind: kind, Args: args})
	return e, true
}

// closureStep reads past the closure at cur, and marks e's last call as
// passing one.
func (p *parser) closureStep(e *Expr) {
	p.skipBraces()
	if e.Steps[len(e.Steps)-1].Kind != StepCall {
		e.Steps = append(e.Steps, Step{Kind: StepCall})
	}
	e.Steps[len(e.Steps)-1].Closure = true
}

// chainOf is e as the start of a chain: e itself when it is one, or a
// chain whose first step is the value e.
func (p *parser) chainOf(e *Expr) *Expr {
	if e.Kind == Chain {
		return e
	}
	return &Expr{Kind: Chain, Start: e.Start, End: e.End, Line: e.Line, Steps: []Step{{Kind: StepValue, Value: e}}}
}

// args reads the arguments between the bracket at cur and close: by
// position, or by name as Groovy's name: v and Kotlin's name = v write
// them. ok is false when they do not end at close.
func (p *parser) args(close string) ([]Arg, bool) {
	open := p.cur
	if !p.enter(open) {
		return nil, false
	}
	defer p.leave()
	p.advance()
	var out []Arg
	for p.err == nil && !p.cur.is(close) {
		p.dog.tick(p.cur.line)
		if p.cur.kind == tEOF {
			return nil, false
		}
		name := p.argName()
		out = append(out, Arg{Name: name, Value: p.expr()})
		if !p.cur.is(",") {
			break
		}
		p.advance()
	}
	if !p.cur.is(close) {
		return nil, false
	}
	p.advance()
	return out, true
}

// argName reads the name of a named argument at cur, Groovy's name: or
// 'name': and Kotlin's name =, and returns it, or "" for an argument by
// position.
func (p *parser) argName() string {
	if p.dsl == Groovy {
		return p.groovyArgName()
	}
	return p.kotlinArgName()
}

func (p *parser) groovyArgName() string {
	if !p.peek(1).is(":") {
		return ""
	}
	var name string
	switch {
	case p.cur.kind == tName:
		name = p.text(p.cur)
	case p.cur.kind == tString && p.cur.str.Kind == Literal:
		name = p.cur.str.Value
	default:
		return ""
	}
	p.advance()
	p.advance()
	return name
}

func (p *parser) kotlinArgName() string {
	if !p.peek(1).is("=") || p.cur.kind != tName {
		return ""
	}
	name := strings.Trim(p.text(p.cur), "`")
	p.advance()
	p.advance()
	return name
}

// listOrMap reads Groovy's [a, b], [k: v] or [:] at cur.
func (p *parser) listOrMap() *Expr {
	start := p.cur
	if p.peek(1).is(":") && p.peek(2).is("]") {
		p.advance()
		p.advance()
		p.advance()
		return &Expr{Kind: Map, Start: start.start, End: p.prev.end, Line: start.line}
	}
	args, ok := p.args("]")
	if !ok {
		return nil
	}
	return listOf(args, &Expr{Kind: List, Start: start.start, End: p.prev.end, Line: start.line})
}

// listOf is e, a list, with args: a List when none is named, a Map when
// all are, and Other when some are.
func listOf(args []Arg, e *Expr) *Expr {
	named := 0
	for _, a := range args {
		if a.Name != "" {
			named++
		}
	}
	switch named {
	case 0:
		for _, a := range args {
			e.Items = append(e.Items, a.Value)
		}
	case len(args):
		e.Kind, e.Args = Map, args
	default:
		e.Kind = Other
	}
	return e
}
