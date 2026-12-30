package nix

// The parser follows the grammar of Nix 2.36.1's parser.y, a recursive
// descent with precedence climbing for its operators. It accepts what
// Bison's parser of that grammar accepts, and refuses the rest; where
// parser.y decides between a set and a lambda's formals by the tokens
// that follow, two tokens of lookahead decide here.

// maxDepth bounds how deeply expressions nest, and maxAttrPath how many
// names an attribute path holds. A file past either is refused, so the
// parser's recursion, and the walks over what it builds, stay bounded.
const (
	maxDepth    = 300
	maxAttrPath = 100
)

// parser reads one file's tokens into its expression.
type parser struct {
	lx    *lexer
	ahead []token
	depth int
}

// parse is the expression the file data holds, or the place and reason
// Nix's parser refuses it.
func parse(data []byte) (*node, error) {
	p := &parser{lx: &lexer{data: data}}
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t, err := p.peek(0); err != nil {
		return nil, err
	} else if t.kind != tEOF {
		return nil, p.unexpected(t)
	}
	return e, nil
}

// peek is the token k places ahead of the next.
func (p *parser) peek(k int) (token, error) {
	for len(p.ahead) <= k {
		t, err := p.lx.next()
		if err != nil {
			return t, err
		}
		p.ahead = append(p.ahead, t)
	}
	return p.ahead[k], nil
}

// take is the next token, which it consumes.
func (p *parser) take() (token, error) {
	t, err := p.peek(0)
	if err != nil {
		return t, err
	}
	p.ahead = p.ahead[1:]
	return t, nil
}

// skip consumes the next token, which each caller has peeked already, so
// take cannot fail there.
func (p *parser) skip() { _, _ = p.take() }

// is reports whether the next token is the byte c, which the lexer hands
// the parser as itself.
func (p *parser) is(c byte) bool {
	t, err := p.peek(0)
	return err == nil && t.kind == tChar && t.char == c
}

// isKind reports whether the next token is of kind k.
func (p *parser) isKind(k kind) bool {
	t, err := p.peek(0)
	return err == nil && t.kind == k
}

// expect consumes the byte c, or refuses the file.
func (p *parser) expect(c byte) error {
	t, err := p.take()
	if err != nil {
		return err
	}
	if t.kind != tChar || t.char != c {
		return p.unexpected(t)
	}
	return nil
}

// expectKind consumes a token of kind k, or refuses the file.
func (p *parser) expectKind(k kind) (token, error) {
	t, err := p.take()
	if err != nil {
		return t, err
	}
	if t.kind != k {
		return t, p.unexpected(t)
	}
	return t, nil
}

// unexpected refuses the file at token t, which the grammar does not take
// there.
func (p *parser) unexpected(t token) error {
	if t.kind == tEOF {
		return errorAt(t.lo, "the file ends where Nix's grammar needs more")
	}
	return errorAt(t.lo, "%s, which Nix's grammar does not take there", quoteToken(p.lx.data[t.lo:t.hi]))
}

// enter counts a level of nesting and refuses one past maxDepth.
func (p *parser) enter(at int) error {
	p.depth++
	if p.depth > maxDepth {
		return errorAt(at, "expressions nested deeper than %d, which the plugin does not read", maxDepth)
	}
	return nil
}

// leave ends a level of nesting.
func (p *parser) leave() { p.depth-- }

// expr is expr_function: a lambda, an assert, a with, a let, or an if.
func (p *parser) expr() (*node, error) {
	t, err := p.peek(0)
	if err != nil {
		return nil, err
	}
	if err := p.enter(t.lo); err != nil {
		return nil, err
	}
	defer p.leave()
	t1, err := p.peek(1)
	if err != nil {
		return nil, err
	}
	return p.exprAt(t, t1)
}

// exprAt parses the expression whose first two tokens are t and t1: a
// lambda, an assert, a with or a let, or an if and what it binds below.
func (p *parser) exprAt(t, t1 token) (*node, error) {
	switch {
	case t.kind == tID && isChar(t1, ':'):
		return p.simpleLambda()
	case t.kind == tID && isChar(t1, '@'), t.kind == tLBrace && p.isFormals():
		return p.patternLambda()
	case t.kind == tAssert, t.kind == tWith:
		return p.assertOrWith()
	case t.kind == tLet && t1.kind != tLBrace:
		return p.let()
	}
	return p.ifExpr()
}

// closeIndStr ends the indented string s at its closing token u: its
// indent cut, and concat set when it is more than one plain string.
func closeIndStr(s *node, u token) {
	s.hi = u.hi
	s.parts = stripIndentation(s.parts)
	one := len(s.parts) == 1 && (s.parts[0].e == nil || s.parts[0].e.kind == nString && !s.parts[0].e.concat)
	s.concat = len(s.parts) > 1 || len(s.parts) == 1 && !one
}

// isChar reports whether t is the single byte c that no rule takes.
func isChar(t token, c byte) bool { return t.kind == tChar && t.char == c }

// simpleLambda is x: body.
func (p *parser) simpleLambda() (*node, error) {
	arg, _ := p.take()
	if err := p.expect(':'); err != nil {
		return nil, err
	}
	body, err := p.expr()
	if err != nil {
		return nil, err
	}
	return &node{kind: nLambda, lo: arg.lo, hi: body.hi, name: string(p.lx.data[arg.lo:arg.hi]), kids: []*node{body}}, nil
}

// isFormals reports whether the { that comes next opens a lambda's formals
// rather than a set: {} before : or @, or { ..., or { a before , ? or }.
// A set never starts so, so no other reading is lost.
func (p *parser) isFormals() bool {
	t1, err1 := p.peek(1)
	t2, err2 := p.peek(2)
	switch {
	case err1 != nil:
		return false
	case t1.kind == tEllipsis:
		return true
	case err2 != nil:
		return false
	case t1.kind == tRBrace:
		return isChar(t2, ':') || isChar(t2, '@')
	case t1.kind == tID:
		return t2.kind == tRBrace || isChar(t2, ',') || isChar(t2, '?')
	}
	return false
}

// patternLambda is { formals }: body, { formals } @ x: body, or
// x @ { formals }: body.
func (p *parser) patternLambda() (*node, error) {
	first, _ := p.peek(0)
	var arg string
	if first.kind == tID {
		p.skip()
		p.skip()
		arg = string(p.lx.data[first.lo:first.hi])
	}
	f, err := p.formals()
	if err != nil {
		return nil, err
	}
	if arg == "" && p.is('@') {
		p.skip()
		t, err := p.expectKind(tID)
		if err != nil {
			return nil, err
		}
		arg = string(p.lx.data[t.lo:t.hi])
	}
	if err := validateFormals(f, arg, first.lo); err != nil {
		return nil, err
	}
	if err := p.expect(':'); err != nil {
		return nil, err
	}
	body, err := p.expr()
	if err != nil {
		return nil, err
	}
	return &node{kind: nLambda, lo: first.lo, hi: body.hi, name: arg, formals: f, kids: []*node{body}}, nil
}

// formals reads a formal set: {}, { ... }, or formals separated by commas,
// with a comma after the last, or a comma and ..., or neither.
func (p *parser) formals() (*formals, error) {
	if _, err := p.expectKind(tLBrace); err != nil {
		return nil, err
	}
	return p.formalList()
}

// formalList parses the formals after the {, up to and with the }.
func (p *parser) formalList() (*formals, error) {
	f := &formals{}
	open := true // a formal or ... may come next
	for {
		t, err := p.take()
		if err != nil {
			return nil, err
		}
		switch {
		case t.kind == tRBrace:
			return f, nil
		case !open:
			return nil, p.unexpected(t)
		case t.kind == tEllipsis:
			f.ellipsis = true
			_, err := p.expectKind(tRBrace)
			return f, err
		case t.kind == tID:
			if open, err = p.addFormal(f, t); err != nil {
				return nil, err
			}
		default:
			return nil, p.unexpected(t)
		}
	}
}

// addFormal adds the formal whose name is t to f, and reports whether a
// comma follows it, which it takes, so another formal or ... may come.
func (p *parser) addFormal(f *formals, t token) (bool, error) {
	fm, err := p.formal(t)
	if err != nil {
		return false, err
	}
	f.list = append(f.list, fm)
	open := p.is(',')
	if open {
		p.skip()
	}
	return open, nil
}

// formal is the formal whose name is t, with its default.
func (p *parser) formal(t token) (formal, error) {
	fm := formal{name: string(p.lx.data[t.lo:t.hi]), lo: t.lo}
	if !p.is('?') {
		return fm, nil
	}
	p.skip()
	def, err := p.expr()
	fm.def = def
	return fm, err
}

// validateFormals refuses what Nix's validateFormals refuses: a formal
// named twice, and an @ name that a formal has too.
func validateFormals(f *formals, arg string, at int) error {
	seen := map[string]bool{}
	for _, fm := range f.list {
		if seen[fm.name] {
			return errorAt(fm.lo, "the formal argument %s named twice, which Nix refuses", fm.name)
		}
		seen[fm.name] = true
	}
	if seen[arg] {
		return errorAt(at, "the formal argument %s named twice, which Nix refuses", arg)
	}
	return nil
}

// assertOrWith is assert cond; body or with e; body.
func (p *parser) assertOrWith() (*node, error) {
	kw, _ := p.take()
	cond, err := p.expr()
	if err != nil {
		return nil, err
	}
	if err := p.expect(';'); err != nil {
		return nil, err
	}
	body, err := p.expr()
	if err != nil {
		return nil, err
	}
	k := nWith
	if kw.kind == tAssert {
		k = nAssert
	}
	return &node{kind: k, lo: kw.lo, hi: body.hi, kids: []*node{cond, body}}, nil
}

// let is let binds in body. Nix refuses a let whose own names it computes.
func (p *parser) let() (*node, error) {
	kw, _ := p.take()
	set, err := p.binds(tIn)
	if err != nil {
		return nil, err
	}
	if len(set.dynamic) > 0 {
		return nil, errorAt(set.dynamic[0].at, "a let whose attribute name is computed, which Nix refuses")
	}
	p.skip()
	body, err := p.expr()
	if err != nil {
		return nil, err
	}
	return &node{kind: nLet, lo: kw.lo, hi: body.hi, set: set, kids: []*node{body}}, nil
}

// ifExpr is if c then a else b, or an operator expression.
func (p *parser) ifExpr() (*node, error) {
	if !p.isKind(tIf) {
		return p.op(0)
	}
	kw, _ := p.take()
	kids := make([]*node, 0, 3)
	for _, sep := range []kind{tThen, tElse, tEOF} {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		kids = append(kids, e)
		if sep == tEOF {
			break
		}
		if _, err := p.expectKind(sep); err != nil {
			return nil, err
		}
	}
	return &node{kind: nIf, lo: kw.lo, hi: kids[2].hi, kids: kids}, nil
}

// Operator precedences, lowest first, as parser.y declares them.
const (
	precImpl = iota + 1
	precOr
	precAnd
	precEq
	precCompare
	precUpdate
	precNot
	precSum
	precProduct
	precConcat
	precHasAttr
	precNegate
)

// assoc is how an operator groups with one of its own precedence.
type assoc int

const (
	left assoc = iota
	right
	nonassoc
)

// binary is the precedence and grouping of the binary operator t, or 0.
func binary(t token) (int, assoc) {
	if t.kind == tChar {
		return binaryChar(t.char)
	}
	if o, ok := binaryOps[t.kind]; ok {
		return o.prec, o.assoc
	}
	return 0, left
}

// binaryOps are the precedence and grouping of each binary operator of more
// than one byte.
var binaryOps = map[kind]struct {
	prec  int
	assoc assoc
}{
	tImpl: {precImpl, right}, tOr: {precOr, left}, tAnd: {precAnd, left},
	tEq: {precEq, nonassoc}, tNeq: {precEq, nonassoc}, tLeq: {precCompare, nonassoc}, tGeq: {precCompare, nonassoc},
	tUpdate: {precUpdate, right}, tConcat: {precConcat, right},
}

// binaryChar is the precedence and grouping of the one byte operator c, or 0.
func binaryChar(c byte) (int, assoc) {
	switch c {
	case '<', '>':
		return precCompare, nonassoc
	case '+', '-':
		return precSum, left
	case '*', '/':
		return precProduct, left
	case '?':
		// Bison declares ? %nonassoc, but its right operand is an
		// attribute path, so a ? b ? c never meets the conflict that
		// would refuse it, and groups as (a ? b) ? c.
		return precHasAttr, left
	}
	return 0, left
}

// op is an operator expression whose operators all have precedence min or
// more: a prefix ! or -, then operators by precedence climbing. Two
// operators of one precedence that does not group, such as a == b == c,
// are refused, as Bison refuses them.
func (p *parser) op(min int) (*node, error) {
	lhs, err := p.prefix()
	if err != nil {
		return nil, err
	}
	refused := 0
	for {
		t, err := p.peek(0)
		if err != nil {
			return nil, err
		}
		prec, a := binary(t)
		if prec == 0 || prec < min {
			return lhs, nil
		}
		if prec == refused {
			return nil, p.unexpected(t)
		}
		p.skip()
		rhs, err := p.operand(t, prec, a)
		if err != nil {
			return nil, err
		}
		lhs = &node{kind: nOp, lo: lhs.lo, hi: rhs.hi, kids: []*node{lhs, rhs}}
		refused = 0
		if a == nonassoc {
			refused = prec
		}
	}
}

// operand is the right operand of the binary operator t: an attribute
// path after ?, else an operator expression of the precedence the
// operator's grouping allows.
func (p *parser) operand(t token, prec int, a assoc) (*node, error) {
	if t.kind == tChar && t.char == '?' {
		path, hi, err := p.attrPath()
		if err != nil {
			return nil, err
		}
		return &node{kind: nHasAttr, lo: t.lo, hi: hi, path: path}, nil
	}
	if a == right {
		return p.op(prec)
	}
	return p.op(prec + 1)
}

// prefix is ! e, whose operand holds the operators that bind tighter than
// !, or - e, whose operand holds none, or an application.
func (p *parser) prefix() (*node, error) {
	t, err := p.peek(0)
	if err != nil {
		return nil, err
	}
	if t.kind != tChar || t.char != '!' && t.char != '-' {
		return p.app()
	}
	if err := p.enter(t.lo); err != nil {
		return nil, err
	}
	defer p.leave()
	p.skip()
	k, min := nNot, precNot+1
	if t.char == '-' {
		k, min = nNeg, precNegate+1
	}
	e, err := p.op(min)
	if err != nil {
		return nil, err
	}
	return &node{kind: k, lo: t.lo, hi: e.hi, kids: []*node{e}}, nil
}

// app is a select, or a function applied to selects.
func (p *parser) app() (*node, error) {
	f, err := p.selectExpr()
	if err != nil {
		return nil, err
	}
	call := f
	for p.startsSelect() {
		arg, err := p.selectExpr()
		if err != nil {
			return nil, err
		}
		if call == f {
			call = &node{kind: nCall, lo: f.lo, kids: []*node{f}}
		}
		call.kids = append(call.kids, arg)
		call.hi = arg.hi
	}
	return call, nil
}

// startsSelect reports whether the next token can start an argument.
func (p *parser) startsSelect() bool {
	t, err := p.peek(0)
	if err != nil {
		return false
	}
	switch t.kind {
	case tID, tInt, tFloat, tQuote, tIndOpen, tPath, tHomePath, tSPath, tURI, tLet, tRec, tLBrace:
		return true
	case tChar:
		return t.char == '(' || t.char == '['
	default:
	}
	return false
}

// selectExpr is e.a.b, e.a.b or default, e or (a call of e with the
// variable or, which Nix keeps for nixpkgs' function of that name), or e.
func (p *parser) selectExpr() (*node, error) {
	e, err := p.simple()
	if err != nil {
		return nil, err
	}
	switch {
	case p.is('.'):
		p.skip()
		path, hi, err := p.attrPath()
		if err != nil {
			return nil, err
		}
		sel := &node{kind: nSelect, lo: e.lo, hi: hi, path: path, kids: []*node{e}}
		if !p.isKind(tOrKw) {
			return sel, nil
		}
		or, _ := p.take()
		if err := p.enter(or.lo); err != nil {
			return nil, err
		}
		defer p.leave()
		def, err := p.selectExpr()
		if err != nil {
			return nil, err
		}
		sel.kids = append(sel.kids, def)
		sel.hi = def.hi
		return sel, nil
	case p.isKind(tOrKw):
		or, _ := p.take()
		v := &node{kind: nVar, lo: or.lo, hi: or.hi, name: "or"}
		return &node{kind: nCall, lo: e.lo, hi: or.hi, kids: []*node{e, v}}, nil
	}
	return e, nil
}

// simple is expr_simple: a variable, a number, a string, a path, a URI,
// an expression in parentheses, a set, a legacy let, or a list.
func (p *parser) simple() (*node, error) {
	t, err := p.take()
	if err != nil {
		return nil, err
	}
	if n := p.leaf(t); n != nil {
		return n, nil
	}
	switch t.kind {
	case tQuote:
		return p.str(t)
	case tIndOpen:
		return p.indStr(t)
	case tLet, tRec, tLBrace:
		return p.setExpr(t)
	case tChar:
		return p.bracketed(t)
	default:
	}
	return nil, p.unexpected(t)
}

// leaf is the node of the token t when it is a whole expression of its
// own, a variable, a number, a path or a URI, or nil.
func (p *parser) leaf(t token) *node {
	text := string(p.lx.data[t.lo:t.hi])
	switch t.kind {
	case tID:
		if text == "__curPos" {
			return &node{kind: nPos, lo: t.lo, hi: t.hi}
		}
		return &node{kind: nVar, lo: t.lo, hi: t.hi, name: text}
	case tInt:
		return &node{kind: nInt, lo: t.lo, hi: t.hi, value: t.value}
	case tFloat:
		return &node{kind: nFloat, lo: t.lo, hi: t.hi}
	case tPath, tHomePath:
		return &node{kind: nPath, lo: t.lo, hi: t.hi, name: text}
	case tSPath:
		return &node{kind: nSPath, lo: t.lo, hi: t.hi}
	case tURI:
		return &node{kind: nURI, lo: t.lo, hi: t.hi, name: text}
	default:
	}
	return nil
}

// bracketed is ( e ) or [ list ], whose opening token is t.
func (p *parser) bracketed(t token) (*node, error) {
	if err := p.enter(t.lo); err != nil {
		return nil, err
	}
	defer p.leave()
	switch t.char {
	case '(':
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		err = p.expect(')')
		return e, err
	case '[':
		l := &node{kind: nList, lo: t.lo}
		for !p.is(']') {
			if !p.startsSelect() {
				t, err := p.peek(0)
				if err != nil {
					return nil, err
				}
				return nil, p.unexpected(t)
			}
			e, err := p.selectExpr()
			if err != nil {
				return nil, err
			}
			l.kids = append(l.kids, e)
		}
		end, _ := p.take()
		l.hi = end.hi
		return l, nil
	}
	return nil, p.unexpected(t)
}

// setExpr is { binds }, rec { binds } or let { binds }, whose first token
// is t: a legacy let is the body attribute of a rec set.
func (p *parser) setExpr(t token) (*node, error) {
	if err := p.enter(t.lo); err != nil {
		return nil, err
	}
	defer p.leave()
	k := nSet
	if t.kind != tLBrace {
		if _, err := p.expectKind(tLBrace); err != nil {
			return nil, err
		}
		if t.kind == tLet {
			k = nLegacyLet
		}
	} else if p.isKind(tRBrace) {
		end, _ := p.take()
		return &node{kind: nSet, lo: t.lo, hi: end.hi, set: newAttrSet()}, nil
	}
	set, err := p.binds(tRBrace)
	if err != nil {
		return nil, err
	}
	end, _ := p.take()
	set.rec = t.kind != tLBrace
	return &node{kind: k, lo: t.lo, hi: end.hi, set: set}, nil
}

// binds reads bindings up to the token of kind end, which it leaves: name
// paths with their values, inherit and inherit (e), each with its ;.
func (p *parser) binds(end kind) (*attrSet, error) {
	set := newAttrSet()
	for {
		t, err := p.peek(0)
		if err != nil {
			return nil, err
		}
		switch t.kind {
		case end:
			return set, nil
		case tInherit:
			if err := p.inherit(set); err != nil {
				return nil, err
			}
		default:
			if err := p.bind(set); err != nil {
				return nil, err
			}
		}
	}
}

// bind reads path = e; into set.
func (p *parser) bind(set *attrSet) error {
	path, _, err := p.attrPath()
	if err != nil {
		return err
	}
	if err := p.expect('='); err != nil {
		return err
	}
	e, err := p.expr()
	if err != nil {
		return err
	}
	if err := p.expect(';'); err != nil {
		return err
	}
	return set.add(path, e, path[0].lo)
}

// inherit reads inherit names; or inherit (e) names; into set. Nix
// refuses a name it would compute there.
func (p *parser) inherit(set *attrSet) error {
	p.skip()
	var from *node
	if p.is('(') {
		p.skip()
		e, err := p.expr()
		if err != nil {
			return err
		}
		if err := p.expect(')'); err != nil {
			return err
		}
		from = e
		set.inheritFrom = append(set.inheritFrom, e)
	}
	for !p.is(';') {
		n, hi, err := p.attr()
		if err != nil {
			return err
		}
		if n.e != nil {
			return errorAt(n.lo, "an inherited attribute whose name is computed, which Nix refuses")
		}
		if err := set.inherit(n.name, from, n.lo, hi); err != nil {
			return err
		}
	}
	p.skip()
	return nil
}

// attrPath reads names joined by dots, and where the last ends.
func (p *parser) attrPath() ([]attrName, int, error) {
	var path []attrName
	for {
		n, hi, err := p.attr()
		if err != nil {
			return nil, 0, err
		}
		path = append(path, n)
		if len(path) > maxAttrPath {
			return nil, 0, errorAt(path[0].lo, "an attribute path of more than %d names, which the plugin does not read", maxAttrPath)
		}
		if !p.is('.') {
			return path, hi, nil
		}
		p.skip()
	}
}

// attr reads one name of an attribute path: an identifier, or, a "string"
// whose name is static when it holds no interpolation, or ${e}, whose name
// Nix 2.36 always computes.
func (p *parser) attr() (attrName, int, error) {
	t, err := p.take()
	if err != nil {
		return attrName{}, 0, err
	}
	switch t.kind {
	case tID, tOrKw:
		return attrName{name: string(p.lx.data[t.lo:t.hi]), lo: t.lo}, t.hi, nil
	case tQuote:
		return p.attrString(t)
	case tDollarCurly:
		e, err := p.interpolation(t)
		if err != nil {
			return attrName{}, 0, err
		}
		if text, ok := plainString(e); ok {
			return attrName{name: text, lo: t.lo}, e.hi + 1, nil
		}
		return attrName{e: e, lo: t.lo}, e.hi + 1, nil
	default:
	}
	return attrName{}, 0, p.unexpected(t)
}

// attrString reads a "string" name of an attribute path, which t opens:
// static when it holds no interpolation.
func (p *parser) attrString(t token) (attrName, int, error) {
	s, err := p.str(t)
	if err != nil {
		return attrName{}, 0, err
	}
	if text, ok := s.literal(); ok {
		return attrName{name: text, lo: t.lo}, s.hi, nil
	}
	return attrName{e: s, lo: t.lo}, s.hi, nil
}

// plainString is the text of e when Nix's parser builds it as one plain
// string, which in ${} names an attribute as its quoted text would, and
// whether it does.
func plainString(e *node) (string, bool) {
	if e.kind != nString || e.concat {
		return "", false
	}
	if len(e.parts) == 1 && e.parts[0].e != nil {
		return plainString(e.parts[0].e)
	}
	return e.literal()
}

// interpolation is the expression of ${ e }, whose ${ is t, and its }.
func (p *parser) interpolation(t token) (*node, error) {
	if err := p.enter(t.lo); err != nil {
		return nil, err
	}
	defer p.leave()
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	_, err = p.expectKind(tRBrace)
	return e, err
}

// str is the "string" whose opening quote is t.
func (p *parser) str(t token) (*node, error) {
	s := &node{kind: nString, lo: t.lo}
	for {
		u, err := p.take()
		if err != nil {
			return nil, err
		}
		switch u.kind {
		case tStr:
			s.parts = append(s.parts, part{text: u.text})
		case tDollarCurly:
			e, err := p.interpolation(u)
			if err != nil {
				return nil, err
			}
			s.parts = append(s.parts, part{e: e})
		case tQuote:
			s.hi = u.hi
			_, plain := s.literal()
			s.concat = !plain
			return s, nil
		default:
			return nil, p.unexpected(u)
		}
	}
}

// indStr is the indented string whose two opening quotes are t.
func (p *parser) indStr(t token) (*node, error) {
	s := &node{kind: nString, lo: t.lo, ind: true}
	for {
		u, err := p.take()
		if err != nil {
			return nil, err
		}
		switch u.kind {
		case tIndStr:
			s.parts = append(s.parts, part{text: u.text, ind: u.ind})
		case tDollarCurly:
			e, err := p.interpolation(u)
			if err != nil {
				return nil, err
			}
			s.parts = append(s.parts, part{e: e})
		case tIndClose:
			closeIndStr(s, u)
			return s, nil
		default:
			return nil, p.unexpected(u)
		}
	}
}
