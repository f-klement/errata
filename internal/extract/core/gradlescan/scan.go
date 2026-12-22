package gradlescan

import (
	"fmt"
	"slices"
	"strings"
)

// Scan reads data, a script in dsl, and hands each declaration to visit in
// file order, a dependency's and a plugin's once its statement ends. It
// stops at visit's first error, and returns it, or the refusal of a script
// Gradle would not compile or errata does not read: a lexer's *Error or
// *DepthError, a block that is not closed, a } that closes nothing.
func Scan(data []byte, dsl DSL, b Budget, visit func(Decl) error) error {
	return scanUnder(data, dsl, b, visit, newWatchdog(len(data)))
}

// scanUnder is Scan under the watchdog dog.
func scanUnder(data []byte, dsl DSL, b Budget, visit func(Decl) error, dog *watchdog) (err error) {
	var src source
	switch dsl {
	case Groovy:
		src = newGroovySource(data, b, dog)
	case Kotlin:
		src = newKotlinSource(data, b, dog)
	default:
		return fmt.Errorf("gradlescan: no DSL %d", dsl)
	}
	defer stopped(&err)
	p := newParser(data, dsl, src, visit, dog)
	p.block(scope{}, false)
	return p.err
}

// context is what a block's statements declare.
type context uint8

const (
	ctxScript       context = iota // assignments, calls, locals and blocks
	ctxDependencies                // dependencies { } and constraints { } in it
	ctxPlugins                     // plugins { }
	ctxDependency                  // the closure after one dependency
	ctxVersion                     // the version { } block of that closure
)

// scope is where a block's statements are: the path of blocks to it, its
// context, and whether it may run other than once.
type scope struct {
	path []string
	ctx  context
	cond bool
	// rich gathers the calls of a dependency's version { } block.
	rich *[]Arg
}

// at is the path of a name in s.
func (s scope) at(names ...string) []string {
	return append(slices.Clone(s.path), names...)
}

// prop is the path of the property names, set in s. An ext property set
// in buildscript { } is the project's, at ext and its name: the closure's
// delegate, the script handler, has no ext, so Groovy finds the project's,
// and Kotlin's extra is the project's there too.
func (s scope) prop(names ...string) []string {
	if len(names) > 0 && names[0] == "ext" && slices.Equal(s.path, []string{"buildscript"}) {
		return slices.Clone(names)
	}
	return s.at(names...)
}

// emit hands d to visit, unless the scan has stopped.
func (p *parser) emit(d Decl) {
	if p.err == nil && p.visit != nil {
		if err := p.visit(d); err != nil {
			p.err = err
		}
	}
}

// block reads statements to the } that closes the block, or to the end of
// the file at the top, and moves past that }.
func (p *parser) block(s scope, braced bool) {
	open := p.prev
	for p.err == nil && !p.blockEnds(open, braced) {
		p.dog.tick(p.cur.line)
		p.blockStatement(s)
	}
}

// blockEnds reports whether cur ends the block that open opened, and
// moves past its }: the end of the file ends the top, and a } a braced
// block. Each other end is refused.
func (p *parser) blockEnds(open tok, braced bool) bool {
	switch {
	case p.cur.kind == tEOF:
		if braced {
			p.fail(open, "a { is not closed: errata looked for its } to the end of the file")
		}
		return true
	case p.cur.is("}"):
		if !braced {
			p.fail(p.cur, "a } closes no {")
		}
		p.advance()
		return true
	}
	return false
}

// blockStatement reads one statement of a block, or a ; between two, and
// reads past a statement the scan read nothing of.
func (p *parser) blockStatement(s scope) {
	if p.cur.is(";") {
		p.advance()
		return
	}
	before := p.cur.start
	p.statement(s)
	if p.err == nil && p.cur.start == before && !p.cur.is("}") && p.cur.kind != tEOF {
		p.skipStatement()
	}
}

// skipStatement reads past the rest of a statement: to a line end the
// statement does not go on past, a semicolon, the } of the block around it,
// or the end of the file, each bracket read whole. It reads at least one
// token.
func (p *parser) skipStatement() {
	depth := 0
	for first := true; p.cur.kind != tEOF && p.err == nil; first = false {
		if depth == 0 && !first && p.ended() {
			return
		}
		var closes bool
		if depth, closes = bracketDepth(p.cur, depth); closes {
			return
		}
		p.advance()
	}
}

// bracketDepth is depth after the token t, and whether t closes a bracket
// opened before the depth was counted from.
func bracketDepth(t tok, depth int) (int, bool) {
	if t.kind != tOp {
		return depth, false
	}
	switch t.op {
	case "(", "[", "{", "?[":
		return depth + 1, false
	case ")", "]", "}":
		return depth - 1, depth == 0
	}
	return depth, false
}

// ended reports whether cur ends the statement before it.
func (p *parser) ended() bool {
	return p.cur.kind == tEOF || p.cur.is(";") || p.cur.is("}") || !p.continues()
}

// controls are the words that start a statement whose body may run other
// than once: Groovy's and Kotlin's control flow.
var controls = map[string]bool{
	"if": true, "else": true, "for": true, "while": true, "do": true, "try": true, "catch": true,
	"finally": true, "switch": true, "when": true, "synchronized": true,
}

// skipped are the words that start a statement the scan reads past whole:
// imports, jumps, and the declarations of functions, classes and types.
var skipped = map[string]bool{
	"import": true, "package": true, "return": true, "throw": true, "break": true, "continue": true,
	"fun": true, "class": true, "interface": true, "object": true, "enum": true, "trait": true,
	"typealias": true, "record": true, "assert": true,
}

// modifiers are the words that may come before a declaration.
var modifiers = map[string]bool{
	"private": true, "public": true, "protected": true, "internal": true, "static": true, "final": true,
	"const": true, "lateinit": true, "override": true, "open": true, "abstract": true, "inline": true,
	"data": true, "sealed": true, "inner": true, "tailrec": true, "operator": true, "infix": true,
	"suspend": true, "external": true, "annotation": true, "transient": true, "volatile": true,
	"synchronized": true, "native": true, "strictfp": true, "value": true, "expect": true, "actual": true,
}

// statement reads one statement of the block at s.
func (p *parser) statement(s scope) {
	switch {
	case p.cur.kind == tAt:
		p.annotation()
	case p.cur.kind == tName && p.keyword(s):
	default:
		p.expression(s)
	}
}

// keyword reads a statement that its first word starts, control flow, one
// the scan reads past, a modifier and what it modifies, or a local, and
// reports whether there was one.
func (p *parser) keyword(s scope) bool {
	word := p.text(p.cur)
	switch {
	case controls[word]:
		p.control(s)
	case skipped[word]:
		p.skipStatement()
	case p.modifier(word) && p.modifiedLocal():
		p.local(s)
	case p.modifier(word):
		p.advance()
		p.statement(s)
	case p.declares(word):
		p.local(s)
	default:
		return false
	}
	return true
}

// modifier reports whether word is a modifier before a declaration on its
// line.
func (p *parser) modifier(word string) bool {
	return modifiers[word] && p.peek(1).kind == tName && !p.peek(1).nl
}

// modifiedLocal reports whether the modifier at cur declares a Groovy local
// on its own: final x = v.
func (p *parser) modifiedLocal() bool { return p.dsl == Groovy && p.peek(2).is("=") }

// isWord reports whether cur is the name w.
func (p *parser) isWord(w string) bool { return p.cur.kind == tName && p.text(p.cur) == w }

// annotation reads past an annotation: @, a name with dots or a : target,
// and its arguments.
func (p *parser) annotation() {
	p.advance()
	for p.cur.kind == tName || p.cur.is(".") || p.cur.is(":") {
		p.advance()
	}
	if p.cur.is("(") && !p.cur.nl {
		p.skipBraces()
	}
}

// control reads a control statement: its word, a condition in ( ), and its
// body, a block or one statement, as statements that may run other than
// once. Kotlin's when and Groovy's switch hold branches, not statements,
// and are read past.
func (p *parser) control(s scope) {
	word := p.text(p.cur)
	p.advance()
	if word == "else" && p.isWord("if") {
		p.advance()
	}
	p.skipBracket("(")
	body := scope{path: s.path, ctx: s.ctx, cond: true, rich: s.rich}
	switch {
	case word == "when" || word == "switch":
		p.skipBracket("{")
	case p.cur.is("{"):
		p.braced(body)
	case !p.ended():
		p.statement(body)
	}
}

// skipBracket reads past the bracket open at cur, whole, when there is
// one.
func (p *parser) skipBracket(open string) {
	if p.cur.is(open) {
		p.skipBraces()
	}
}

// braced reads the block whose { is at cur, at s.
func (p *parser) braced(s scope) {
	open := p.cur
	if !p.enter(open) {
		return
	}
	defer p.leave()
	p.advance()
	p.block(s, true)
}

// declares reports whether the statement at cur, whose first word is word,
// declares a local: Groovy's def or var, a typed local such as String x =,
// or Kotlin's val or var.
func (p *parser) declares(word string) bool {
	if p.dsl == Kotlin {
		return word == "val" || word == "var"
	}
	return word == "def" || word == "var" || typeName(word) && p.typedLocal()
}

// typedLocal reports whether a name on cur's line and then the end of the
// declaration or an = follow cur: String x = v.
func (p *parser) typedLocal() bool {
	n, m := p.peek(1), p.peek(2)
	return n.kind == tName && !n.nl && endsName(m)
}

// endsName reports whether t ends a local's name: an =, a line end, a ;
// or the end of the file.
func endsName(t tok) bool { return t.is("=") || t.nl || t.kind == tEOF || t.is(";") }

// typeName reports whether word names a type in a Groovy local's
// declaration: a primitive or a capitalised name.
func typeName(word string) bool {
	switch word {
	case "boolean", "byte", "char", "short", "int", "long", "float", "double":
		return true
	}
	return word != "" && 'A' <= word[0] && word[0] <= 'Z'
}

// local reads a local's declaration: Groovy's def x = v or String x = v,
// Kotlin's val x: T = v, val x by project and val x by extra(v). A method
// Groovy declares with def, or a destructuring, is read past.
func (p *parser) local(s scope) {
	first := p.cur
	p.advance()
	name, ok := p.localName()
	if !ok {
		p.skipStatement()
		return
	}
	d := Decl{Kind: Local, Path: s.at(name), Line: first.line, Cond: s.cond}
	switch {
	case p.cur.is("="):
		p.advance()
		d.Value = p.expr()
	case p.dsl == Kotlin && p.isWord("by"):
		p.advance()
		p.delegate(s, d, name)
		return
	}
	if !p.ended() {
		p.skipStatement()
		return
	}
	p.emit(d)
}

// localName reads the name a local declares, after the word that declares
// it, with Groovy's type after def and Kotlin's type after the name, and
// reports false for a method or a destructuring.
func (p *parser) localName() (string, bool) {
	if p.groovyType() {
		p.advance() // def String x
	}
	if p.cur.kind != tName {
		return "", false
	}
	name := strings.Trim(p.text(p.cur), "`")
	p.advance()
	if p.cur.is("(") {
		return "", false
	}
	if p.dsl == Kotlin && p.cur.is(":") {
		p.advance()
		p.skipType()
	}
	return name, true
}

// groovyType reports whether a Groovy local's type stands at cur, a name
// another name follows on its line.
func (p *parser) groovyType() bool {
	return p.dsl == Groovy && p.cur.kind == tName && p.peek(1).kind == tName && !p.peek(1).nl
}

// skipType reads past a Kotlin type: a name with dots, type arguments in
// < >, and a ?.
func (p *parser) skipType() {
	for p.cur.kind == tName {
		p.advance()
		if !p.cur.is(".") {
			break
		}
		p.advance()
	}
	if p.cur.is("<") {
		p.typeArgs()
	}
	if p.cur.is("?") {
		p.advance()
	}
}

// typeArgs reads past the type arguments in the < > at cur.
func (p *parser) typeArgs() {
	depth := 0
	for p.cur.kind != tEOF && p.err == nil {
		if p.cur.is("<") {
			depth++
		} else if p.cur.is(">") {
			depth--
		}
		p.advance()
		if depth == 0 {
			return
		}
	}
}

// delegate reads what a Kotlin val delegates to, after by: project, a
// property of that name; extra(v), an ext property set to v; extra, the ext
// property. Any other delegate declares a local whose value is Other.
func (p *parser) delegate(s scope, d Decl, name string) {
	start := p.cur
	e := p.expr()
	names := chainNames(e)
	switch v, set := extraCall(e); {
	case slices.Equal(names, []string{"project"}):
		d.Kind = ByProject
	case slices.Equal(names, []string{"extra"}) || slices.Equal(names, []string{"project", "extra"}):
		d.Value = extRead(e, name)
	case set:
		p.emit(Decl{Kind: Assign, Path: s.prop("ext", name), Line: start.line, Value: v, Cond: s.cond})
		d.Value = extRead(e, name)
	default:
		d.Value = &Expr{Kind: Other, Start: e.Start, End: e.End, Line: e.Line}
	}
	p.emit(d)
}

// extraCall is the value of Kotlin's extra(v), and false for any other
// expression.
func extraCall(e *Expr) (*Expr, bool) {
	if e.Kind != Chain || len(e.Steps) != 2 || !isName(e.Steps[0], "extra") || e.Steps[1].Kind != StepCall {
		return nil, false
	}
	if args := e.Steps[1].Args; positional(args, 1) {
		return args[0].Value, true
	}
	return nil, false
}

// positional reports whether args are n arguments, none named.
func positional(args []Arg, n int) bool {
	if len(args) != n {
		return false
	}
	for _, a := range args {
		if a.Name != "" {
			return false
		}
	}
	return true
}

// literalString reports whether e is a literal string.
func literalString(e *Expr) bool { return e.Kind == Literal && e.Lit == LitString }

// extRead is the expression that reads the ext property name, at e's
// place.
func extRead(e *Expr, name string) *Expr {
	return &Expr{Kind: Chain, Start: e.Start, End: e.End, Line: e.Line, Steps: []Step{{Kind: StepName, Name: "ext"}, {Kind: StepName, Name: name}}}
}

// chainNames is the names of a chain of names alone, nil for any other
// expression.
func chainNames(e *Expr) []string {
	if e == nil || e.Kind != Chain {
		return nil
	}
	var out []string
	for _, st := range e.Steps {
		if st.Kind != StepName {
			return nil
		}
		out = append(out, st.Name)
	}
	return out
}

// expression reads a statement that starts with an expression: an
// assignment, a call, Groovy's command call, Kotlin's infix call, or a
// block, and declares what it says in s.
func (p *parser) expression(s scope) {
	first := p.cur
	head := p.postfix(true)
	if head == nil || p.err != nil || p.assignment(s, head, first) {
		return
	}
	command := p.command(head)
	if p.sameLine("{") {
		p.closure(s, head, first)
		return
	}
	if p.ended() {
		p.declare(s, head, first, command)
	}
}

// assignment reads the assignment to head at cur, =, a compound
// assignment, ++ or --, and reports whether there was one. A value a
// compound assignment changes is Other.
func (p *parser) assignment(s scope, head *Expr, first tok) bool {
	op := p.cur
	switch {
	case op.is("="):
		p.advance()
		if value := p.expr(); p.ended() {
			p.assign(s, head, value, first)
		}
	case op.kind == tOp && changes[op.op]:
		p.advance()
		if compound[op.op] {
			p.expr()
		}
		p.assign(s, head, &Expr{Kind: Other, Start: head.Start, End: p.prev.end, Line: first.line}, first)
	default:
		return false
	}
	return true
}

// compound are the assignments that change a value by another.
var compound = map[string]bool{
	"+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "&=": true, "|=": true, "^=": true,
	"<<=": true, ">>=": true, ">>>=": true, "**=": true, "?=": true,
}

// changes are the operators that change the value before them: compound
// assignments, ++ and --.
var changes = map[string]bool{
	"+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "&=": true, "|=": true, "^=": true,
	"<<=": true, ">>=": true, ">>>=": true, "**=": true, "?=": true, "++": true, "--": true,
}

// command reads Groovy's call without parentheses after head, a chain
// that ends in a name: implementation 'g:a:v', id 'x' version '1'; and in
// both DSLs the calls chained after it by a name and an argument on the
// same line: Groovy's command chain and Kotlin's infix call, id("x")
// version "1" apply false. It reports whether a call without parentheses
// was read.
func (p *parser) command(head *Expr) bool {
	if head.Kind != Chain {
		return false
	}
	read := p.groovyCommand(head)
	for p.err == nil && p.chainGoesOn() {
		p.dog.tick(p.cur.line)
		p.chainCall(head)
		read = true
	}
	if read {
		head.End = p.prev.end
	}
	return read
}

// groovyCommand reads the arguments of Groovy's call without parentheses
// of the name head ends in, and reports whether there were any.
func (p *parser) groovyCommand(head *Expr) bool {
	if p.dsl != Groovy || head.Steps[len(head.Steps)-1].Kind != StepName || !p.startsArg(p.cur) {
		return false
	}
	head.Steps = append(head.Steps, Step{Kind: StepCall, Args: p.commandArgs()})
	return true
}

// chainGoesOn reports whether a name and an argument on the line go on a
// command chain or an infix call at cur.
func (p *parser) chainGoesOn() bool {
	return p.cur.kind == tName && !p.cur.nl && p.startsArg(p.peek(1))
}

// chainCall reads the name at cur and its arguments onto head: Kotlin's
// infix call takes one, Groovy's command chain a list.
func (p *parser) chainCall(head *Expr) {
	head.Steps = append(head.Steps, Step{Kind: StepName, Name: p.text(p.cur)})
	p.advance()
	var args []Arg
	if p.dsl == Kotlin {
		args = []Arg{{Value: p.commandArg()}}
	} else {
		args = p.commandArgs()
	}
	head.Steps = append(head.Steps, Step{Kind: StepCall, Args: args})
}

// startsArg reports whether t, on the line of the token before it, starts
// an argument of a call without parentheses: a string, a number, a name, a
// ( or Groovy's [.
func (p *parser) startsArg(t tok) bool {
	if t.nl {
		return false
	}
	switch t.kind {
	case tString, tNumber:
		return true
	case tName:
		return !argWords[p.text(t)]
	default:
		return false
	}
}

// argWords are the names that go on an expression rather than start an
// argument.
var argWords = map[string]bool{"in": true, "as": true, "instanceof": true, "is": true}

// commandArgs reads the arguments of Groovy's call without parentheses, by
// position or name: name, 'x', group: 'g'.
func (p *parser) commandArgs() []Arg {
	var out []Arg
	for p.err == nil {
		p.dog.tick(p.cur.line)
		name := p.argName()
		out = append(out, Arg{Name: name, Value: p.commandArg()})
		if !p.cur.is(",") {
			return out
		}
		p.advance()
	}
	return out
}

// commandArg reads one argument of a call without parentheses: an
// expression that ends before a name on its line, which starts the next
// call of a command chain.
func (p *parser) commandArg() *Expr {
	start := p.cur
	e := p.postfix(true)
	if e != nil && (p.ended() || p.cur.is(",") || p.cur.is("{") || p.cur.kind == tName && !p.cur.nl) {
		return e
	}
	p.skipExpr()
	return &Expr{Kind: Other, Start: start.start, End: max(p.prev.end, start.start), Line: start.line}
}

// closure reads a statement whose head a closure or a lambda follows: a
// block when the head names one, the closure of a dependency, or a block
// the scan reads as one that may run other than once.
func (p *parser) closure(s scope, head *Expr, first tok) {
	if s.ctx == ctxDependencies && p.dependencyHead(head) {
		p.dependencyClosure(s, head, first)
		return
	}
	steps, deferred, ok := blockPath(head)
	if !ok {
		p.braced(scope{path: s.at(head.Text(p.data)), ctx: ctxScript, cond: true})
		return
	}
	inner := scope{path: s.prop(steps...), ctx: innerContext(s.ctx, steps), cond: s.cond || deferred}
	if inner.ctx == ctxVersion {
		inner.cond, inner.rich = true, s.rich
	} else {
		p.emit(Decl{Kind: Block, Path: inner.path, Line: first.line, Cond: inner.cond})
	}
	p.braced(inner)
}

// dependencyClosure reads the dependency head declares and the closure
// after it, gathering the calls of its version { } block.
func (p *parser) dependencyClosure(s scope, head *Expr, first tok) {
	var rich []Arg
	conf, _ := dependencyConf(head.Steps[0], head.Steps[1].Args)
	p.braced(scope{path: s.at(conf), ctx: ctxDependency, cond: true, rich: &rich})
	if p.ended() {
		p.dependency(s, head, first, rich)
	}
}

// innerContext is the context of the block at steps in a block of ctx.
func innerContext(ctx context, steps []string) context {
	last := steps[len(steps)-1]
	switch {
	case ctx == ctxDependency && slices.Equal(steps, []string{"version"}):
		return ctxVersion
	case last == "dependencies" || ctx == ctxDependencies && slices.Equal(steps, []string{"constraints"}):
		return ctxDependencies
	case last == "plugins":
		return ctxPlugins
	}
	return ctxScript
}

// deferredNames are the blocks Gradle runs later, for each of many objects,
// or never, so what they declare may run other than once.
var deferredNames = map[string]bool{
	"afterEvaluate": true, "beforeEvaluate": true, "doLast": true, "doFirst": true, "all": true,
	"each": true, "forEach": true, "eachWithIndex": true, "configureEach": true, "withType": true,
	"matching": true, "whenTaskAdded": true, "whenObjectAdded": true, "projectsEvaluated": true,
	"register": true, "named": true, "configure": true, "allprojects": true, "subprojects": true,
	"also": true, "let": true, "run": true, "with": true, "apply": true, "onlyIf": true,
	"whenReady": true, "eachDependency": true, "eachPlugin": true, "beforeVariants": true,
	"onVariants": true, "finalizeDsl": true, "afterSync": true, "repeat": true, "times": true,
}

// blockPath is the path a block's head names: its names, and a call's one
// literal string argument as a label, such as getByName("release"). ok is
// false for a head the scan cannot name. deferred is whether a name of it
// is a block Gradle runs other than once.
func blockPath(head *Expr) (steps []string, deferred, ok bool) {
	if head.Kind != Chain {
		return nil, false, false
	}
	for i, st := range head.Steps {
		names, named := blockStep(st, i == len(head.Steps)-1)
		if !named {
			return nil, false, false
		}
		steps = append(steps, names...)
		deferred = deferred || st.Kind == StepName && deferredNames[st.Name]
	}
	return steps, deferred, len(steps) > 0
}

// blockStep is what the step st of a block's head adds to its path, and
// false for a step the scan cannot name. A call with no arguments at the
// end adds nothing.
func blockStep(st Step, last bool) ([]string, bool) {
	switch {
	case st.Kind == StepName:
		return []string{st.Name}, true
	case st.Kind == StepCall && len(st.Args) == 0 && last:
		return nil, true
	}
	if label, ok := stringArg(st); ok && st.Kind == StepCall {
		return []string{label}, true
	}
	return nil, false
}

// declare reads a statement that is a chain alone: a dependency, a plugin,
// a call of a version { } block, ext.set and a.set, or a call.
func (p *parser) declare(s scope, head *Expr, first tok, command bool) {
	if p.declareIn(s, head, first) || p.setter(s, head, first) {
		return
	}
	if names := callNames(head); names != nil {
		call := head.Steps[len(head.Steps)-1]
		p.emit(Decl{Kind: Call, Path: s.at(names...), Line: first.line, Args: call.Args, Cond: s.cond, Command: command, Value: head})
	}
}

// declareIn reads the declaration head is in the context of s, a
// dependency, a plugin or a call of a version { } block, and reports
// whether it was one.
func (p *parser) declareIn(s scope, head *Expr, first tok) bool {
	switch {
	case s.ctx == ctxDependencies && p.dependencyHead(head):
		p.dependency(s, head, first, nil)
		return true
	case s.ctx == ctxPlugins:
		return p.plugin(s, head, first)
	case s.ctx == ctxVersion:
		return richCall(s, head)
	}
	return false
}

// richCall gathers the call head is in a version { } block, strictly '1'.
func richCall(s scope, head *Expr) bool {
	names := callNames(head)
	if len(names) != 1 || s.rich == nil {
		return false
	}
	*s.rich = append(*s.rich, Arg{Name: names[0], Value: firstArg(head)})
	return true
}

// callNames is the names of a chain of names that ends in one call, nil for
// any other expression.
func callNames(head *Expr) []string {
	if head.Kind != Chain || len(head.Steps) < 2 || head.Steps[len(head.Steps)-1].Kind != StepCall {
		return nil
	}
	var names []string
	for _, st := range head.Steps[:len(head.Steps)-1] {
		if st.Kind != StepName {
			return nil
		}
		names = append(names, st.Name)
	}
	return names
}

// firstArg is the first argument of a chain's last call, Other when it
// has none.
func firstArg(head *Expr) *Expr {
	args := head.Steps[len(head.Steps)-1].Args
	if len(args) == 0 {
		return &Expr{Kind: Other, Start: head.Start, End: head.End, Line: head.Line}
	}
	return args[0].Value
}

// setter reads ext.set("x", v), extra.set("x", v) and a.b.set(v) as the
// assignments they are.
func (p *parser) setter(s scope, head *Expr, first tok) bool {
	names := callNames(head)
	if len(names) == 0 || names[len(names)-1] != "set" {
		return false
	}
	args := head.Steps[len(head.Steps)-1].Args
	target, path, ok := setTarget(s.path, names[:len(names)-1], len(args))
	if !ok {
		return false
	}
	s.path = path
	if len(target) == 1 && extHeads[target[0]] && positional(args, 2) {
		p.extSet(s, args, first)
		return true
	}
	if len(target) == 0 || !positional(args, 1) {
		return false
	}
	p.emit(Decl{Kind: Assign, Path: s.prop(normalize(target)...), Line: first.line, Value: args[0].Value, Cond: s.cond})
	return true
}

// setTarget is the property a set call of nargs arguments sets, the names
// before set without project, and the path of blocks it is set in: set
// alone in an ext { } block sets ext's, outside that block.
func setTarget(path, target []string, nargs int) ([]string, []string, bool) {
	if len(target) == 0 {
		if len(path) == 0 || path[len(path)-1] != "ext" || nargs != 2 {
			return nil, nil, false
		}
		return []string{"ext"}, path[:len(path)-1], true
	}
	if target[0] == "project" {
		target = target[1:]
	}
	return target, path, true
}

// extSet declares the ext property ext.set(k, v) sets, when k is literal.
func (p *parser) extSet(s scope, args []Arg, first tok) {
	if key := args[0].Value; literalString(key) {
		p.emit(Decl{Kind: Assign, Path: s.prop("ext", key.Value), Line: first.line, Value: args[1].Value, Cond: s.cond})
	}
}

// assign declares the assignment of value to target, when target is a path
// of names and literal keys: a.b, ext.x, ext["x"], project.extra["x"].
func (p *parser) assign(s scope, target, value *Expr, first tok) {
	if names, ok := targetPath(target); ok {
		p.emit(Decl{Kind: Assign, Path: s.prop(normalize(names)...), Line: first.line, Value: value, Cond: s.cond})
	}
}

// targetPath is the names and literal keys of an assignment's target,
// without project before them.
func targetPath(target *Expr) ([]string, bool) {
	if target.Kind != Chain {
		return nil, false
	}
	var names []string
	for _, st := range target.Steps {
		name, ok := targetStep(st)
		if !ok {
			return nil, false
		}
		names = append(names, name)
	}
	if names[0] == "project" && len(names) > 1 {
		names = names[1:]
	}
	return names, true
}

// targetStep is the name a step of an assignment's target writes: a name,
// or the key of an index by a literal string.
func targetStep(st Step) (string, bool) {
	switch st.Kind {
	case StepName:
		return st.Name, true
	case StepIndex:
		return stringArg(st)
	default:
		return "", false
	}
}

// normalize is the path names with Kotlin's extra written as ext, which
// is the same extension.
func normalize(names []string) []string {
	if len(names) > 0 && names[0] == "extra" {
		names = append([]string{"ext"}, names[1:]...)
	}
	return names
}

// notConfigurations are the blocks of dependencies { } that are no
// configuration.
var notConfigurations = map[string]bool{"constraints": true, "components": true, "modules": true}

// dependencyHead reports whether head declares dependencies: a
// configuration called with notations, "conf"(...), or add("conf", ...).
func (p *parser) dependencyHead(head *Expr) bool {
	if head.Kind != Chain || len(head.Steps) < 2 || head.Steps[1].Kind != StepCall {
		return false
	}
	first := head.Steps[0]
	if first.Kind == StepValue {
		return literalString(first.Value)
	}
	return first.Kind == StepName && !notConfigurations[first.Name]
}

// dependency declares each notation head's first call passes, in the
// configuration it names, with rich, the calls of its version { } block.
func (p *parser) dependency(s scope, head *Expr, first tok, rich []Arg) {
	conf, args := dependencyConf(head.Steps[0], head.Steps[1].Args)
	d := Decl{Kind: Dependency, Path: s.path, Conf: conf, Rich: rich, Cond: s.cond || len(head.Steps) > 2}
	var named []Arg
	for _, a := range args {
		if a.Name != "" {
			named = append(named, a)
			continue
		}
		d.Line, d.Value = a.Value.Line, a.Value
		p.emit(d)
	}
	if named != nil {
		d.Line, d.Value = first.line, &Expr{Kind: Map, Start: head.Start, End: head.End, Line: first.line, Args: named}
		p.emit(d)
	}
}

// dependencyConf is the configuration a dependency's first step names, and
// the arguments that hold its notations: "conf"(n), add("conf", n) and
// conf(n).
func dependencyConf(st Step, args []Arg) (string, []Arg) {
	switch {
	case st.Kind == StepValue:
		return st.Value.Value, args
	case st.Name == "add" && len(args) >= 2 && literalString(args[0].Value):
		return args[0].Value.Value, args[1:2]
	}
	return st.Name, args
}

// plugin declares the plugin request head is: id("x"), kotlin("jvm"),
// alias(libs.plugins.x), a Kotlin accessor such as java or `java-library`,
// each with version and apply after it.
func (p *parser) plugin(s scope, head *Expr, first tok) bool {
	if head.Kind != Chain || head.Steps[0].Kind != StepName {
		return false
	}
	d := Decl{Kind: Plugin, Path: s.path, Line: first.line, Cond: s.cond, Via: head.Steps[0].Name}
	rest, ok := p.pluginName(&d, head, first)
	if !ok || !pluginOptions(&d, rest) {
		return false
	}
	p.emit(d)
	return true
}

// namers are the calls that name a plugin.
var namers = map[string]bool{"id": true, "kotlin": true, "alias": true}

// pluginName reads the plugin's name into d, by a call of namers or as a
// Kotlin accessor, and returns the steps after it.
func (p *parser) pluginName(d *Decl, head *Expr, first tok) ([]Step, bool) {
	rest := head.Steps[1:]
	if !namers[d.Via] {
		d.Via = "accessor"
		d.Value = &Expr{Kind: Literal, Lit: LitString, Value: head.Steps[0].Name, Start: head.Start, End: head.Start + len(p.text(first)), Line: first.line}
		return rest, true
	}
	if len(rest) == 0 || rest[0].Kind != StepCall || !positional(rest[0].Args, 1) {
		return nil, false
	}
	d.Value = rest[0].Args[0].Value
	return rest[1:], true
}

// pluginOptions reads the version and apply calls of rest into d, and
// reports false for any other step.
func pluginOptions(d *Decl, rest []Step) bool {
	for len(rest) >= 2 && rest[0].Kind == StepName && rest[1].Kind == StepCall && len(rest[1].Args) == 1 {
		v := rest[1].Args[0].Value
		switch rest[0].Name {
		case "version":
			d.Version = v
		case "apply":
			d.Apply = v
		default:
			return false
		}
		rest = rest[2:]
	}
	return len(rest) == 0
}
