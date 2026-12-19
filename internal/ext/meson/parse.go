package meson

// The parser follows mesonbuild/mparser.py's Parser, rule for rule, so a
// file it reads is one Meson parses, and a file Meson refuses is refused
// here: codeblock, line, statement, e1 to e9, args, key_values,
// method_call, index_call and the if and foreach blocks. It builds no
// tree. It records each function call, the arguments it was written with
// and what the call stands under, which is all a value needs.

// maxDepth bounds how deeply expressions and blocks nest. Python stops
// Meson's recursive parser near this depth; errata stops before its own
// stack grows without bound.
const maxDepth = 200

// node is what the parser keeps of an expression: the bytes it spans, its
// kind, and for a literal its scalars.
type node struct {
	kind    int
	lo, hi  int
	scalars []scalar // a string, number or boolean: one; an array of them: each
}

// The kinds of a node the reader tells apart.
const (
	nEmpty  = iota // no expression: Meson's EmptyNode
	nName          // a plain identifier
	nScalar        // a string, a number or a boolean
	nArray         // an array whose elements are all scalars
	nOther         // anything else, which Meson computes
)

// scalar is a literal value: its text as Meson holds it, the offset it is
// written at, and whether errata read it as Meson does.
type scalar struct {
	text    string
	at      int
	literal bool
}

// call is one call of a function: its name, the offset of the name and
// the one past its ), its arguments in order, and what it stands under: "" at the top level,
// else the block or the operand that may skip it.
type call struct {
	name  string
	at    int
	hi    int
	args  []arg
	under string
	// top says the call is a top level statement of its own: one plain
	// call, or a looseStatement. For a looseStatement that assigns a
	// name, assigns says what: assignLiteral, or assignCall with the
	// offset of the call, rhs.
	top     bool
	assigns int
	rhs     int
}

// What a top level assignment assigns.
const (
	assignOther   = iota // anything else, or no assignment
	assignLiteral        // a string, number, boolean or array of them, as written
	assignCall           // one call and nothing else
)

// arg is one argument of a call: its keyword, or "" for a positional one,
// and its expression.
type arg struct {
	kw   string
	expr node
}

// parser walks the tokens of one file.
type parser struct {
	toks  []token
	pos   int
	data  []byte
	calls []call
	under []string // the blocks and operands the parser stands in, outermost first
	depth int
	// ternary is whether the parser reads a branch of ?:, where Meson
	// refuses another.
	ternary bool
	// assigned is the value of the last plain assignment the parser read.
	assigned *node
}

// parse is every call in data, in the order their arguments end, or the
// error at which Meson's parser stops.
func parse(data []byte) ([]call, error) {
	toks, err := lex(data)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, data: data}
	if err := p.codeblock(); err != nil {
		return nil, err
	}
	if t := p.cur(); t.kind != tEOF {
		return nil, p.unexpected(t, "the end of the file")
	}
	return p.calls, nil
}

func (p *parser) cur() token { return p.toks[p.pos] }

// accept takes the current token when it is the keyword or operator s, or
// for s "eol" a line end, and reports whether it did.
func (p *parser) accept(s string) bool {
	if is(p.cur(), s) {
		p.pos++
		return true
	}
	return false
}

// is reports whether t is the keyword or operator s, or a line end for
// "eol".
func is(t token, s string) bool {
	switch t.kind {
	case tEOL:
		return s == "eol"
	case tKeyword, tPunct:
		return t.text == s
	}
	return false
}

// expect takes the token s or fails as Meson does.
func (p *parser) expect(s string) error {
	if p.accept(s) {
		return nil
	}
	return p.unexpected(p.cur(), tokenName(s))
}

// tokenName is how a message names the token s.
func tokenName(s string) string {
	if s == "eol" {
		return "a line end"
	}
	return s
}

// unexpected is the error at t when the parser wanted what.
func (p *parser) unexpected(t token, what string) error {
	got := "the end of the file"
	switch t.kind {
	case tEOL:
		got = "a line end"
	case tEOF:
	default:
		got = string(p.data[t.lo:t.hi])
		if len(got) > 40 {
			got = got[:40] + "..."
		}
		got = "\"" + got + "\""
	}
	return errorAt(t.lo, "Meson's parser expects %s here and finds %s", what, got)
}

// enter counts a level of nesting and refuses one past maxDepth.
func (p *parser) enter() error {
	p.depth++
	if p.depth > maxDepth {
		return errorAt(p.cur().lo, "expressions and blocks nested deeper than %d", maxDepth)
	}
	return nil
}

func (p *parser) leave() { p.depth-- }

// within runs f with what stands over the calls it reads pushed.
func (p *parser) within(under string, f func() error) error {
	p.under = append(p.under, under)
	err := f()
	p.under = p.under[:len(p.under)-1]
	return err
}

// codeblock reads lines apart by line ends, until a line that is none.
func (p *parser) codeblock() error {
	for {
		if err := p.line(); err != nil {
			return err
		}
		if !p.accept("eol") {
			return nil
		}
	}
}

// line reads one line: nothing, a block, continue, break or a statement.
// A top level line other than one plain call is recorded as a call named
// looseStatement.
func (p *parser) line() error {
	top, at, n := p.depth == 0, p.cur().lo, len(p.calls)
	switch {
	case is(p.cur(), "eol"):
		return nil
	case p.accept("if"):
		p.loose(top, at)
		return p.ifblock()
	case p.accept("foreach"):
		p.loose(top, at)
		return p.foreachblock()
	case p.accept("continue"), p.accept("break"):
		p.loose(top, at)
		return nil
	}
	p.assigned = nil
	stmt, err := p.statement()
	if err == nil && stmt.kind != nEmpty && top {
		p.topStatement(at, n, stmt)
	}
	return err
}

// topStatement records the top level statement stmt at at, read after
// the parser held n calls: the call it is, when it is one plain call, and
// else a looseStatement with what it assigns.
func (p *parser) topStatement(at, n int, stmt node) {
	if p.plainCall(n, stmt) {
		p.calls[len(p.calls)-1].top = true
		return
	}
	p.loose(true, at)
	p.assignment(n, stmt)
}

// assignment records what the top level line stmt, read after the parser
// held n calls and just recorded as a looseStatement, assigns, when it is
// a plain assignment of a name.
func (p *parser) assignment(n int, stmt node) {
	v := p.assigned
	if v == nil || v.hi != stmt.hi {
		return
	}
	last := &p.calls[len(p.calls)-1]
	switch {
	case literalValue(*v):
		last.assigns = assignLiteral
	case v.kind == nOther:
		for _, c := range p.calls[n : len(p.calls)-1] {
			if c.at == v.lo && c.hi == v.hi {
				last.assigns, last.rhs = assignCall, c.at
			}
		}
	}
}

// plainCall reports whether stmt, read after the parser held n calls, is
// one call and nothing else: the last call recorded spans it.
func (p *parser) plainCall(n int, stmt node) bool {
	last := len(p.calls) - 1
	return last >= n && p.calls[last].at == stmt.lo && p.calls[last].hi == stmt.hi
}

// looseStatement names the call the parser records for a top level line
// that is not one plain call: an assignment, a block, a method call or
// any other expression. No function has the name.
const looseStatement = "(statement)"

// loose records a top level line at at that is not one plain call.
func (p *parser) loose(top bool, at int) {
	if top {
		p.calls = append(p.calls, call{name: looseStatement, at: at, top: true})
	}
}

// ifblock reads an if after its keyword: the first condition at the
// level it stands on, and every body and later condition inside it.
func (p *parser) ifblock() error {
	if err := p.enter(); err != nil {
		return err
	}
	defer p.leave()
	if _, err := p.statement(); err != nil {
		return err
	}
	return p.within("inside if", func() error {
		if err := p.body(); err != nil {
			return err
		}
		for p.accept("elif") {
			if _, err := p.statement(); err != nil {
				return err
			}
			if err := p.body(); err != nil {
				return err
			}
		}
		if p.accept("else") {
			if err := p.body(); err != nil {
				return err
			}
		}
		return p.expect("endif")
	})
}

// body reads the line end after a condition and the block after it.
func (p *parser) body() error {
	if err := p.expect("eol"); err != nil {
		return err
	}
	return p.codeblock()
}

// foreachblock reads a foreach after its keyword: one or two names, the
// items at the level it stands on, and the body inside it.
func (p *parser) foreachblock() error {
	if err := p.enter(); err != nil {
		return err
	}
	defer p.leave()
	if err := p.expectName(); err != nil {
		return err
	}
	if p.accept(",") {
		if err := p.expectName(); err != nil {
			return err
		}
	}
	if err := p.expect(":"); err != nil {
		return err
	}
	if _, err := p.statement(); err != nil {
		return err
	}
	return p.within("inside foreach", func() error {
		if err := p.codeblock(); err != nil {
			return err
		}
		return p.expect("endforeach")
	})
}

// expectName takes an identifier or fails.
func (p *parser) expectName() error {
	if p.cur().kind == tName {
		p.pos++
		return nil
	}
	return p.unexpected(p.cur(), "a name")
}

func (p *parser) statement() (node, error) { return p.e1() }

// assign reads the value of an assignment to left by the operator start,
// = or +=, and notes a plain one as assigned.
func (p *parser) assign(left node, start token) (node, error) {
	if left.kind != nName {
		return node{}, errorAt(start.lo, "an assignment whose target is no plain name")
	}
	value, err := p.e1()
	if is(start, "=") {
		p.assigned = &value
	}
	return p.other(left, value), err
}

// e1 reads an assignment, a ternary or the expression below them. Both
// branches of a ternary stand inside it, since Meson evaluates one.
func (p *parser) e1() (node, error) {
	if err := p.enter(); err != nil {
		return node{}, err
	}
	defer p.leave()
	left, err := p.e2()
	if err != nil {
		return node{}, err
	}
	start := p.cur()
	switch {
	case p.accept("+="), p.accept("="):
		return p.assign(left, start)
	case p.accept("?"):
		if p.ternary {
			return node{}, errorAt(start.lo, "a ?: inside a branch of another, which Meson refuses")
		}
		p.ternary = true
		defer func() { p.ternary = false }()
		var last node
		err := p.within("in a branch of ?:", func() error {
			if _, err := p.e1(); err != nil {
				return err
			}
			if err := p.expect(":"); err != nil {
				return err
			}
			var err error
			last, err = p.e1()
			return err
		})
		return p.other(left, last), err
	}
	return left, nil
}

// e2 reads or: its right operand stands after it, since Meson skips that
// operand when the left one is true.
func (p *parser) e2() (node, error) {
	return p.shortCircuit("or", "after or", p.e3)
}

// e3 reads and, whose right operand stands after it.
func (p *parser) e3() (node, error) {
	return p.shortCircuit("and", "after and", p.e4)
}

// shortCircuit reads operands of below joined by op, each but the first
// standing under the name under.
func (p *parser) shortCircuit(op, under string, below func() (node, error)) (node, error) {
	left, err := below()
	for err == nil && p.accept(op) {
		var right node
		err = p.within(under, func() error {
			var err error
			right, err = below()
			return err
		})
		left = p.other(left, right)
	}
	return left, err
}

// comparisons are the operators e4 reads, in mparser's comparison_map.
var comparisons = []string{"==", "!=", "<", "<=", ">", ">=", "in"}

// e4 reads one comparison, which Meson does not chain. Like Meson, it
// takes a not that no in follows and goes on as if it were not there.
func (p *parser) e4() (node, error) {
	left, err := p.e5()
	if err != nil {
		return node{}, err
	}
	for _, op := range comparisons {
		if p.accept(op) {
			right, err := p.e5()
			return p.other(left, right), err
		}
	}
	if p.accept("not") && p.accept("in") {
		right, err := p.e5()
		return p.other(left, right), err
	}
	return left, nil
}

// e5 reads + and -.
func (p *parser) e5() (node, error) { return p.binary([]string{"+", "-"}, p.e5muldiv) }

// e5muldiv reads *, / and %.
func (p *parser) e5muldiv() (node, error) { return p.binary([]string{"*", "/", "%"}, p.e6) }

// binary reads operands of below joined by any of ops, left to right.
func (p *parser) binary(ops []string, below func() (node, error)) (node, error) {
	left, err := below()
	for err == nil {
		matched := false
		for _, op := range ops {
			if p.accept(op) {
				var right node
				right, err = below()
				left, matched = p.other(left, right), true
				break
			}
		}
		if !matched {
			break
		}
	}
	return left, err
}

// e6 reads not and unary minus.
func (p *parser) e6() (node, error) {
	start := p.cur()
	if p.accept("not") || p.accept("-") {
		operand, err := p.e7()
		return p.other(node{lo: start.lo, hi: start.hi}, operand), err
	}
	return p.e7()
}

// e7 reads a call, which only a plain name may make, and then any number
// of method calls and indexes.
func (p *parser) e7() (node, error) {
	left, err := p.e8()
	if err != nil {
		return node{}, err
	}
	if left, err = p.maybeCall(left); err != nil {
		return node{}, err
	}
	for {
		switch {
		case p.accept("."):
			left, err = p.methodCall(left)
		case p.accept("["):
			left, err = p.indexCall(left)
		default:
			return left, nil
		}
		if err != nil {
			return node{}, err
		}
	}
}

// maybeCall reads the call of left when a ( follows it, which only a
// plain name may make.
func (p *parser) maybeCall(left node) (node, error) {
	open := p.cur()
	if !p.accept("(") {
		return left, nil
	}
	if left.kind != nName {
		return node{}, errorAt(open.lo, "a call of something other than a plain name, which Meson refuses")
	}
	return p.callArgs(left)
}

// callArgs reads the arguments of the call of the function named by fn,
// after its (, and records the call.
func (p *parser) callArgs(fn node) (node, error) {
	args, err := p.args()
	if err != nil {
		return node{}, err
	}
	end := p.cur()
	if err := p.expect(")"); err != nil {
		return node{}, err
	}
	c := call{name: string(p.data[fn.lo:fn.hi]), at: fn.lo, hi: end.hi, args: args}
	if len(p.under) > 0 {
		c.under = p.under[0]
	}
	p.calls = append(p.calls, c)
	return node{kind: nOther, lo: fn.lo, hi: end.hi}, nil
}

// methodCall reads a method call after its dot: a plain name, then its
// arguments in parentheses.
func (p *parser) methodCall(source node) (node, error) {
	name, err := p.e9()
	if err != nil {
		return node{}, err
	}
	if name.kind != nName {
		return node{}, errorAt(name.lo, "a method name that is no plain name")
	}
	if err := p.expect("("); err != nil {
		return node{}, err
	}
	if _, err := p.args(); err != nil {
		return node{}, err
	}
	end := p.cur()
	if err := p.expect(")"); err != nil {
		return node{}, err
	}
	return node{kind: nOther, lo: source.lo, hi: end.hi}, nil
}

// indexCall reads an index after its [.
func (p *parser) indexCall(source node) (node, error) {
	if _, err := p.statement(); err != nil {
		return node{}, err
	}
	end := p.cur()
	if err := p.expect("]"); err != nil {
		return node{}, err
	}
	return node{kind: nOther, lo: source.lo, hi: end.hi}, nil
}

// e8 reads a parenthesized statement, an array or a dictionary, or else
// a single token.
func (p *parser) e8() (node, error) {
	start := p.cur()
	switch {
	case p.accept("("):
		inner, err := p.statement()
		if err != nil {
			return node{}, err
		}
		n, err := p.closing(start, ")")
		n.scalars = inner.scalars
		return n, err
	case p.accept("["):
		return p.array(start)
	case p.accept("{"):
		if err := p.keyValues(); err != nil {
			return node{}, err
		}
		return p.closing(start, "}")
	}
	return p.e9()
}

// closing takes the bracket end that closes what start opened, and is the
// node Meson computes between them.
func (p *parser) closing(start token, end string) (node, error) {
	t := p.cur()
	if err := p.expect(end); err != nil {
		return node{}, err
	}
	return node{kind: nOther, lo: start.lo, hi: t.hi}, nil
}

// array reads an array after its [, which may hold no keyword argument.
// It is literal when every element is a scalar.
func (p *parser) array(start token) (node, error) {
	args, err := p.args()
	if err != nil {
		return node{}, err
	}
	end := p.cur()
	if err := p.expect("]"); err != nil {
		return node{}, err
	}
	n := node{kind: nArray, lo: start.lo, hi: end.hi, scalars: []scalar{}}
	for _, a := range args {
		if a.kw != "" {
			return node{}, errorAt(start.lo, "an array that holds a keyword argument, which Meson refuses")
		}
		if a.expr.kind != nScalar {
			n.kind, n.scalars = nOther, nil
		}
		if n.kind == nArray {
			n.scalars = append(n.scalars, a.expr.scalars...)
		}
	}
	return n, nil
}

// e9 reads a single token: true, false, a name, a number or a string. Any
// other token is no expression, and the parser takes nothing.
func (p *parser) e9() (node, error) {
	t := p.cur()
	n := node{kind: nScalar, lo: t.lo, hi: t.hi}
	switch {
	case t.kind == tKeyword && (t.text == "true" || t.text == "false"):
		n.scalars = []scalar{{t.text, t.lo, true}}
	case t.kind == tName:
		n.kind = nName
	case t.kind == tNumber, t.kind == tString:
		n.scalars = []scalar{{t.text, t.lo, t.literal}}
	case t.kind == tFString:
		n.kind = nOther
	default:
		return node{kind: nEmpty, lo: t.lo, hi: t.lo}, nil
	}
	p.pos++
	return n, nil
}

// args reads arguments up to the token that ends them, as mparser's args
// does: statements apart by commas, a keyword argument written name:
// value, and no positional argument after a keyword one.
func (p *parser) args() ([]arg, error) {
	var out []arg
	kw := false
	for {
		s, err := p.statement()
		if err != nil {
			return nil, err
		}
		if s.kind == nEmpty {
			return out, nil
		}
		colon := p.cur()
		if p.accept(":") {
			if s.kind != nName {
				return nil, errorAt(colon.lo, "a keyword argument whose name is no plain name")
			}
			v, err := p.statement()
			if err != nil {
				return nil, err
			}
			out, kw = append(out, arg{kw: string(p.data[s.lo:s.hi]), expr: v}), true
		} else {
			if kw {
				return nil, errorAt(s.lo, "a positional argument after a keyword argument, which Meson refuses")
			}
			out = append(out, arg{expr: s})
		}
		if !p.accept(",") {
			return out, nil
		}
	}
}

// keyValues reads a dictionary's pairs, each key: value.
func (p *parser) keyValues() error {
	for {
		s, err := p.statement()
		if err != nil {
			return err
		}
		if s.kind == nEmpty {
			return nil
		}
		if !p.accept(":") {
			return errorAt(s.lo, "a dictionary entry that is no key: value pair")
		}
		if _, err := p.statement(); err != nil {
			return err
		}
		if !p.accept(",") {
			return nil
		}
	}
}

// other is a node Meson computes, spanning from a to b, or a alone when b
// is empty.
func (p *parser) other(a, b node) node {
	hi := max(a.hi, b.hi)
	return node{kind: nOther, lo: a.lo, hi: hi}
}
