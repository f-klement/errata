package gemspec

// brackets are the bracket closers, each its opener.
var brackets = map[string]string{")": "(", "]": "[", "}": "{"}

// blockOpeners are the keywords that always open a block that end closes.
var blockOpeners = map[string]bool{"case": true, "begin": true, "for": true, "do": true}

// conditionals are the keywords that open a block at the start of an
// expression and are modifiers after a value: x if y.
var conditionals = map[string]bool{"if": true, "unless": true, "while": true, "until": true}

// loops are the keywords after which a do on the same line is the loop's,
// and opens no block of its own.
var loops = map[string]bool{"while": true, "until": true, "for": true}

// expressionStarts are the keywords after which an expression starts, so
// that if, unless, while and until there open a block.
var expressionStarts = map[string]bool{
	"and": true, "or": true, "not": true, "then": true, "do": true, "else": true, "elsif": true,
	"begin": true, "case": true, "when": true, "in": true, "ensure": true, "rescue": true,
	"if": true, "unless": true, "while": true, "until": true,
}

// opener is an open bracket or block: its token, and what closes it, a
// bracket or end.
type opener struct {
	tok   int
	close string
}

// nesting is the openers still open at one level of the code, the file's
// own or one #{}'s, and whether a do on the line is a loop's.
type nesting struct {
	stack []opener
	loop  bool
}

// depths sets the depth of each token of the file's code, and refuses a
// file whose brackets and blocks do not pair, or that writes a modifier
// directly inside a list's brackets (modifierIn). Each #{} nests on its
// own, from nothing open.
func (g *gemfile) depths() error {
	g.depth = make([]int32, len(g.toks))
	levels := []nesting{{}}
	for i, t := range g.toks {
		levels = enter(levels, int(t.level))
		if err := g.place(i, &levels[t.level]); err != nil {
			return err
		}
	}
	if stack := levels[0].stack; len(stack) > 0 {
		return refuse(int(g.toks[stack[len(stack)-1].tok].start), g.text(stack[len(stack)-1].tok)+" is never closed")
	}
	return nil
}

// enter is levels for a token at level lvl: a level deeper than any
// before starts with nothing open. A #{} that Ruby reads closes all it
// opens, so the next #{} at its level starts with nothing open too.
func enter(levels []nesting, lvl int) []nesting {
	for len(levels) <= lvl {
		levels = append(levels, nesting{})
	}
	return levels
}

// place moves n, the nesting of token i's level, past token i, and sets
// the depth of token i: the openers of its level open before it, or after
// it when it closes one.
func (g *gemfile) place(i int, n *nesting) error {
	if err := g.modifierIn(i, n.stack); err != nil {
		return err
	}
	before := len(n.stack)
	var err error
	if n.stack, n.loop, err = g.nest(i, n.stack, n.loop); err != nil {
		return err
	}
	g.depth[i] = offset(min(before, len(n.stack)))
	return nil
}

// modifierIn refuses token i when it is an if, unless, while, until or
// rescue modifier whose innermost opener, the top of stack, is [, a
// hash's { or the ( of a call's arguments, where Ruby takes only an
// argument and refuses the file. A modifier in a grouping (), a block's {}
// or a block of keywords is valid Ruby.
func (g *gemfile) modifierIn(i int, stack []opener) error {
	if len(stack) == 0 || !g.modifier(i) {
		return nil
	}
	o := stack[len(stack)-1].tok
	if !g.listOpener(o) {
		return nil
	}
	return refuse(int(g.toks[i].start), g.text(i)+" is a modifier directly inside "+g.text(o)+", where Ruby refuses one")
}

// modifier reports whether token i is an if, unless, while, until or
// rescue after a value.
func (g *gemfile) modifier(i int) bool {
	return (g.keywordIn(i, modifiers) || g.keyword(i, "rescue")) && g.afterValue(i)
}

// listOpener reports whether the opener at token o holds arguments or
// elements, not statements: [, a hash's { or a call's (.
func (g *gemfile) listOpener(o int) bool {
	switch g.text(o) {
	case "[":
		return true
	case "{":
		return g.hashBrace(o)
	case "(":
		return g.callParen(o)
	}
	return false
}

// hashBrace reports whether the { at token o opens a hash: it follows no
// value, so it opens no block, and it is not a lambda's body after ->.
func (g *gemfile) hashBrace(o int) bool {
	p := g.prevAt(o)
	return !g.valueAt(p) && !g.isAt(p, g.toks[o].level, kOp, "->")
}

// callParen reports whether the ( at token o opens a call's arguments: it
// follows, with no space between, a method's name, a constant, not or a
// dot. After anything else, or after a space, it groups.
func (g *gemfile) callParen(o int) bool {
	p := g.prevAt(o)
	if p < 0 || g.toks[o].flags&fSpace != 0 {
		return false
	}
	switch g.toks[p].kind {
	case kConst:
		return true
	case kIdent:
		return g.valueAt(p) || g.keyword(p, "not")
	case kOp:
		return isDot(g.text(p))
	default:
		return false
	}
}

// nest is the stack of openers after token i, and whether a do on the line
// is a loop's.
func (g *gemfile) nest(i int, stack []opener, loop bool) ([]opener, bool, error) {
	s := g.text(i)
	switch {
	case g.endsLine(i):
		return stack, false, nil
	case g.keyword(i, "do") && loop:
		return stack, false, nil
	case g.opens(i):
		return append(stack, opener{tok: i, close: closer(s)}), loop || loops[s], nil
	case g.closes(i):
		stack, err := g.pop(i, stack)
		return stack, loop, err
	}
	return stack, loop, nil
}

// endsLine reports whether token i ends a line of code: a line end or ;.
func (g *gemfile) endsLine(i int) bool {
	return g.toks[i].kind == kLine || g.is(i, kOp, ";")
}

// closes reports whether token i closes a bracket or a block.
func (g *gemfile) closes(i int) bool {
	return g.toks[i].kind == kOp && brackets[g.text(i)] != "" || g.keyword(i, "end")
}

// closer is what closes the opener s.
func closer(s string) string {
	switch s {
	case "(":
		return ")"
	case "[":
		return "]"
	case "{":
		return "}"
	}
	return "end"
}

// opens reports whether token i opens a bracket or a block.
func (g *gemfile) opens(i int) bool {
	t, s := g.toks[i], g.text(i)
	switch {
	case t.kind == kOp:
		return s == "(" || s == "[" || s == "{"
	case t.kind != kIdent || t.flags&fAfterDot != 0:
		return false
	case blockOpeners[s]:
		return true
	}
	return conditionals[s] && !g.afterValue(i)
}

// afterValue reports whether a value ends right before token i at its
// level, so that if or while there is a modifier. A keyword that ends a
// statement with no value, such as return or break, counts as one.
func (g *gemfile) afterValue(i int) bool {
	return g.valueAt(g.prevAt(i))
}

// valueAt reports whether a value ends at token p, -1 for none.
func (g *gemfile) valueAt(p int) bool {
	if p < 0 {
		return false
	}
	t, s := g.toks[p], g.text(p)
	switch t.kind {
	case kLine, kLabel:
		return false
	case kOp:
		return s == ")" || s == "]" || s == "}"
	case kIdent:
		return t.flags&fAfterDot != 0 || !expressionStarts[s]
	default:
		return true
	}
}

// pop closes the top opener of stack with token i, and refuses a closer
// that does not pair with it.
func (g *gemfile) pop(i int, stack []opener) ([]opener, error) {
	s := g.text(i)
	if len(stack) == 0 {
		return nil, refuse(int(g.toks[i].start), s+" closes nothing")
	}
	top := stack[len(stack)-1]
	if top.close != s {
		return nil, refuse(int(g.toks[i].start), s+" closes "+g.text(top.tok)+", which "+top.close+" should close")
	}
	return stack[:len(stack)-1], nil
}

// stops are the keywords that end a statement inside a block at its own
// depth: the next branch of the block starts.
var stops = map[string]bool{"then": true, "else": true, "elsif": true, "when": true, "in": true, "ensure": true, "rescue": true}

// statements sets, for each token of the code, the last token of the
// statement that starts at it and the first modifier of that statement at
// its depth, in one pass over the file, so that a file's statements cost
// time in proportion to its tokens. A statement that starts at a token at
// depth d ends at the token before the first one after it that is outside
// d, or at d and ends it by ends: a line end that does not continue it, a
// ; or a keyword of stops. The tokens whose statements are still open
// wait on a stack, the deepest on top, so each token closes those it ends
// from the top. The statements still open at the end of the file are
// those at depth 0, the one of Gem::Specification.new among them, and the
// block's end closes every statement of the body, so no reader asks for
// the end of one left open, and none is set.
//
// A rescue modifier ends the statement before it, but Ruby reads
// x rescue y if c as (x rescue y) if c, so a modifier after it holds x
// too. The statements a chain of rescue modifiers ended wait in rescued
// until a token ends a statement at their depth in another way.
func (g *gemfile) statements() {
	g.lastOf, g.modOf = make([]int, len(g.toks)), make([]int, len(g.toks))
	var open, rescued []int
	var last int // closeStatements reads it only once open holds a statement, and it is set with the first
	for j, t := range g.toks {
		if t.level != 0 {
			continue
		}
		n := len(open)
		open = g.closeStatements(open, j, last)
		rescued = g.rescueChain(rescued, open[len(open):n], j)
		if g.keywordIn(j, modifiers) {
			g.markModifier(open, j)
			g.markModifier(rescued, j)
		}
		if t.kind != kLine {
			g.modOf[j] = -1
			open, last = append(open, j), j
		}
	}
}

// closeStatements ends the statements of open that token j ends, each at
// last, the token of the code before j that is not a line end, and is the
// stack of those still open.
func (g *gemfile) closeStatements(open []int, j, last int) []int {
	if len(open) == 0 {
		return open
	}
	d := g.depth[j]
	stop := g.ends(j, last)
	for len(open) > 0 {
		k := open[len(open)-1]
		if g.depth[k] < d || g.depth[k] == d && !stop {
			break
		}
		g.lastOf[k] = last
		open = open[:len(open)-1]
	}
	return open
}

// rescueChain is the statements a chain of rescue modifiers has ended,
// rescued before token j, which ended closed: j adds them when it is a
// rescue modifier, and when it ends a statement in another way it drops
// those of the chain at the depth of that statement or deeper. A bracket
// that closes a statement it opened after the rescue, as ) in
// x rescue (y) if c, ends nothing at the chain's own depth, so the chain
// holds there, and closed[0], the shallowest statement j ended, says how
// deep j reaches.
func (g *gemfile) rescueChain(rescued, closed []int, j int) []int {
	switch {
	case len(closed) == 0:
		return rescued
	case g.rescueModifier(j):
		return append(rescued, closed...)
	}
	d := g.depth[closed[0]]
	for len(rescued) > 0 && g.depth[rescued[len(rescued)-1]] >= d {
		rescued = rescued[:len(rescued)-1]
	}
	return rescued
}

// rescueModifier reports whether token i is a rescue after a value: a
// modifier, not a clause of a block.
func (g *gemfile) rescueModifier(i int) bool {
	return g.keyword(i, "rescue") && g.afterValue(i)
}

// markModifier makes m, a modifier, the first modifier of each statement
// of open at m's depth that has none yet. Those are at the top of open,
// and the ones with a modifier already lie below the ones without. A
// statement keeps its first modifier, since depArgs ends a call's
// arguments there: x "a" if c unless d adds "a", not "a" if c.
func (g *gemfile) markModifier(open []int, m int) {
	for k := len(open) - 1; k >= 0 && g.depth[open[k]] == g.depth[m] && g.modOf[open[k]] < 0; k-- {
		g.modOf[open[k]] = m
	}
}

// ends reports whether token j, at the depth of the statement whose last
// token so far is last, ends it.
func (g *gemfile) ends(j, last int) bool {
	switch {
	case g.toks[j].kind == kLine:
		return !g.continues(last, j)
	case g.is(j, kOp, ";"):
		return true
	}
	return g.toks[j].kind == kIdent && g.toks[j].flags&fAfterDot == 0 && stops[g.text(j)]
}

// continues reports whether the line end j does not end the statement
// whose last token is last: awaitsMore, or the next line starts with . or
// &.
func (g *gemfile) continues(last, j int) bool {
	return g.awaitsMore(last) || g.dotNext(j)
}

// lineJoiners are the keywords after which a statement goes on past the
// line end, as it does after a rescue modifier.
var lineJoiners = map[string]bool{"and": true, "or": true, "not": true}

// awaitsMore reports whether a statement whose last token is last goes on
// past the line end: last is an operator, a label, and, or, not or a
// rescue modifier.
func (g *gemfile) awaitsMore(last int) bool {
	t, s := g.toks[last], g.text(last)
	switch t.kind {
	case kOp:
		return s != ")" && s != "]" && s != "}"
	case kLabel:
		return true
	case kIdent:
		return t.flags&fAfterDot == 0 && lineJoiners[s] || g.rescueModifier(last)
	default:
		return false
	}
}

// dotNext reports whether the code line after the line end j starts with
// . or &., which goes on with the statement before it.
func (g *gemfile) dotNext(j int) bool {
	n := j + 1
	for n < len(g.toks) && (g.toks[n].level != 0 || g.toks[n].kind == kLine) {
		n++
	}
	return n < len(g.toks) && g.toks[n].kind == kOp && isDot(g.text(n))
}
