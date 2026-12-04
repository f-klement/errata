package msbuild

import (
	"fmt"
	"strconv"
	"strings"
)

// truth is what a condition is: false, true, or what errata cannot decide.
type truth int8

const (
	isFalse truth = iota
	isTrue
	undecided
)

// tri is a condition's truth, with why errata cannot decide it.
type tri struct {
	v   truth
	why string
}

// truthOf is b as a decided truth.
func truthOf(b bool) tri {
	if b {
		return tri{v: isTrue}
	}
	return tri{v: isFalse}
}

// maxNesting is how deep a condition may nest !s and parentheses before
// errata leaves it undecided, which keeps the parser's recursion bounded.
const maxNesting = 64

// condition decides a's condition, in file, as MSBuild's parser reads one,
// from literal values alone, or says why it cannot.
func (p *project) condition(file string, a attr) tri {
	t := tri{v: undecided, why: "it holds a tab or a line end"}
	if a.plain {
		c := &condParser{p: p, file: file}
		var ok bool
		if c.toks, ok = scan(a.value); ok {
			t = c.whole()
		} else {
			t = tri{v: undecided, why: "MSBuild's parser refuses it"}
		}
	}
	if t.v == undecided {
		t.why = fmt.Sprintf("the condition %s at %s:%d, which errata cannot decide: %s", strconv.Quote(a.value), file, a.line, t.why)
	}
	return t
}

// tok is a token of a condition: a quoted string (s), a word or an
// unquoted reference (w), a function's name (f), an operator (o), and
// the punctuation and keywords as one byte each: ( ) , ! a for and, r for
// or.
type tok struct {
	kind byte
	text string
}

// scan splits s into a condition's tokens, and reports false for one
// MSBuild's scanner refuses.
func scan(s string) ([]tok, bool) {
	var out []tok
	for i := 0; i < len(s); {
		t, n := next(s[i:])
		if n == 0 {
			return nil, false
		}
		if t.kind != ' ' {
			out = append(out, t)
		}
		i += n
	}
	return out, true
}

// next reads the token s starts with, and how many bytes it takes; 0 for
// none.
func next(s string) (tok, int) {
	c := s[0]
	switch {
	case c == ' ':
		return tok{kind: ' '}, 1
	case c == '\'':
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return tok{}, 0
		}
		return tok{kind: 's', text: s[1 : 1+end]}, end + 2
	case strings.IndexByte("(),", c) >= 0:
		return tok{kind: c}, 1
	case strings.IndexByte("=!<>", c) >= 0:
		return operator(s)
	case strings.IndexByte("$@%", c) >= 0 && len(s) > 1 && s[1] == '(':
		end := closing(s[1:])
		return tok{kind: 'w', text: s[:max(end+2, 0)]}, end + 2
	}
	return word(s)
}

// operator reads the operator s starts with, an =, !, < or >: a
// comparison, or the ! of not; a lone = is none.
func operator(s string) (tok, int) {
	switch {
	case len(s) > 1 && s[1] == '=':
		return tok{kind: 'o', text: s[:2]}, 2
	case s[0] == '<' || s[0] == '>':
		return tok{kind: 'o', text: s[:1]}, 1
	case s[0] == '!':
		return tok{kind: '!'}, 1
	}
	return tok{}, 0
}

// closing is the index in s, which starts with (, of the ) that closes it,
// with quoted text skipped; -2 when none does.
func closing(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`':
			end := strings.IndexByte(s[i+1:], s[i])
			if end < 0 {
				return -2
			}
			i += end + 1
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -2
}

// word reads a word: up to a blank, a quote or punctuation. and and or, in
// any case, are keywords, and a word before ( names a function.
func word(s string) (tok, int) {
	n := strings.IndexAny(s, " '()!=<>,")
	if n < 0 {
		n = len(s)
	}
	w := s[:n]
	switch {
	case asciiFold(w, "and"):
		return tok{kind: 'a'}, n
	case asciiFold(w, "or"):
		return tok{kind: 'r'}, n
	case strings.HasPrefix(strings.TrimLeft(s[n:], " "), "("):
		return tok{kind: 'f', text: w}, n
	}
	return tok{kind: 'w', text: w}, n
}

// condParser decides a condition's tokens, as MSBuild's Parser reads them:
// an or of ands of relations, each a factor or two factors and an
// operator, and a factor !, a parenthesized expression, a function call,
// or an argument. Each part is decided as it is read: false and anything
// is false, and true or anything is true, as MSBuild's evaluation stops
// there.
type condParser struct {
	p     *project
	file  string
	toks  []tok
	i     int
	depth int
	bad   bool
}

// whole decides the whole condition, which must be one expression.
func (c *condParser) whole() tri {
	t := c.expr()
	if c.bad || c.i != len(c.toks) {
		return tri{v: undecided, why: "errata does not read it as MSBuild does"}
	}
	return t
}

// is reports whether the next token is of kind k.
func (c *condParser) is(k byte) bool { return c.i < len(c.toks) && c.toks[c.i].kind == k }

// expr reads an or of ands.
func (c *condParser) expr() tri {
	t := c.and()
	for c.is('r') {
		c.i++
		t = or3(t, c.and())
	}
	return t
}

// and reads an and of relations.
func (c *condParser) and() tri {
	t := c.relation()
	for c.is('a') {
		c.i++
		t = and3(t, c.relation())
	}
	return t
}

// operand is a factor: an argument's text, with why it is not literal, or
// an expression's truth.
type operand struct {
	arg       bool
	text, why string
	t         tri
}

// relation reads a factor, or two factors and an operator between them.
// Only two arguments compare; MSBuild compares an expression in its own
// way.
func (c *condParser) relation() tri {
	l := c.factor()
	if !c.is('o') {
		return l.truth()
	}
	op := c.toks[c.i].text
	c.i++
	r := c.factor()
	if !l.arg || !r.arg {
		return tri{v: undecided, why: "it compares an expression, not two values"}
	}
	return compare(op, l, r)
}

// factor reads !, a parenthesized expression, a function call or an
// argument.
func (c *condParser) factor() operand {
	if c.depth++; c.depth > maxNesting {
		c.bad = true
	}
	defer func() { c.depth-- }()
	switch {
	case c.bad || c.i == len(c.toks):
		c.bad = true
		return operand{}
	case c.is('!'):
		c.i++
		return operand{t: not3(c.factor().truth())}
	case c.is('('):
		c.i++
		t := c.expr()
		c.expect(')')
		return operand{t: t}
	case c.is('f'):
		return c.call()
	}
	return c.arg()
}

// expect reads a token of kind k, and marks the condition bad when the
// next is another.
func (c *condParser) expect(k byte) {
	if !c.is(k) {
		c.bad = true
		return
	}
	c.i++
}

// call reads a function call, such as Exists('a.props'). Each asks the
// file system or computes, so errata does not decide it.
func (c *condParser) call() operand {
	name := c.toks[c.i].text
	c.i++
	c.expect('(')
	for !c.bad && !c.is(')') {
		c.arg()
		if !c.is(')') {
			c.expect(',')
		}
	}
	c.expect(')')
	return operand{t: tri{v: undecided, why: "the function " + name + " asks what errata does not know"}}
}

// arg reads a quoted string or a word, expanded.
func (c *condParser) arg() operand {
	if !c.is('s') && !c.is('w') {
		c.bad = true
		return operand{}
	}
	text, why := c.p.expand(c.toks[c.i].text, c.file)
	c.i++
	return operand{arg: true, text: text, why: why}
}

// truth is o as a condition: an expression's truth, or an argument read
// as MSBuild reads a boolean.
func (o operand) truth() tri {
	switch {
	case !o.arg:
		return o.t
	case o.why != "":
		return tri{v: undecided, why: o.why}
	case boolTrue(o.text):
		return truthOf(true)
	case boolFalse(o.text):
		return truthOf(false)
	}
	return tri{v: undecided, why: strconv.Quote(o.text) + " is no boolean, which MSBuild refuses"}
}

// compare decides l op r.
func compare(op string, l, r operand) tri {
	switch {
	case l.why != "":
		return tri{v: undecided, why: l.why}
	case r.why != "":
		return tri{v: undecided, why: r.why}
	case op == "==":
		return equal(l.text, r.text)
	case op == "!=":
		return not3(equal(l.text, r.text))
	}
	return tri{v: undecided, why: "MSBuild compares " + op + " as numbers or versions"}
}

// equal decides a == b as MSBuild's comparison does: an empty side equals
// only an empty one; then two numbers compare as numbers, two booleans as
// booleans, and anything else as text in any case. errata decides two
// numbers only when they are written alike and neither is NaN, and text
// outside ASCII only when it is written alike, since .NET folds its case
// by rules of its own.
func equal(a, b string) tri {
	switch {
	case a == "" || b == "":
		return truthOf(a == b)
	case number(a) && number(b):
		return equalNumbers(a, b)
	case (boolTrue(a) || boolFalse(a)) && (boolTrue(b) || boolFalse(b)):
		return truthOf(boolTrue(a) == boolTrue(b))
	}
	return equalText(a, b)
}

// equalNumbers decides a == b for two numbers: true when they are written
// alike and are no NaN, and undecided otherwise.
func equalNumbers(a, b string) tri {
	if a == b && !strings.Contains(strings.ToLower(a), "nan") {
		return truthOf(true)
	}
	return tri{v: undecided, why: "MSBuild compares " + strconv.Quote(a) + " and " + strconv.Quote(b) + " as numbers"}
}

// equalText decides a == b for text, in any case: undecided outside ASCII
// unless they are written alike.
func equalText(a, b string) tri {
	switch {
	case a == b:
		return truthOf(true)
	case !ascii(a) || !ascii(b):
		return tri{v: undecided, why: "MSBuild compares text outside ASCII in any case by .NET's rules"}
	}
	return truthOf(asciiFold(a, b))
}

// number reports whether MSBuild may read s as a number: a decimal number
// with a sign and a point, a hexadecimal one after 0x, or a word .NET reads
// as one, NaN or Infinity. It errs towards true, which only leaves a
// comparison undecided.
func number(s string) bool {
	l := strings.ToLower(s)
	if strings.Contains(l, "nan") || strings.Contains(l, "infinity") || strings.Contains(l, "∞") {
		return true
	}
	if strings.HasPrefix(l, "0x") {
		return len(l) > 2 && strings.Trim(l[2:], "0123456789abcdef") == ""
	}
	digits := strings.TrimLeft(l, "+-")
	return strings.ContainsAny(digits, "0123456789") && strings.Trim(digits, "0123456789.") == ""
}

// boolTrue and boolFalse are MSBuild's words for true and false, in any
// case (ConversionUtilities.ValidBooleanTrue and ValidBooleanFalse).
func boolTrue(s string) bool  { return oneOf(s, "true", "on", "yes", "!false", "!off", "!no") }
func boolFalse(s string) bool { return oneOf(s, "false", "off", "no", "!true", "!on", "!yes") }

// oneOf reports whether s is one of words in any ASCII case.
func oneOf(s string, words ...string) bool {
	for _, w := range words {
		if asciiFold(s, w) {
			return true
		}
	}
	return false
}

// asciiFold reports whether a and b are equal with ASCII letters in any
// case, and every other byte alike.
func asciiFold(a, b string) bool {
	return len(a) == len(b) && lower(a) == lower(b)
}

// ascii reports whether s holds ASCII alone.
func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// not3, and3 and or3 are Kleene's three valued logic, which MSBuild's
// evaluation agrees with since it stops at the first part that decides.
func not3(t tri) tri {
	if t.v == undecided {
		return t
	}
	return truthOf(t.v == isFalse)
}

func and3(a, b tri) tri {
	switch {
	case a.v == isFalse || b.v == isFalse:
		return truthOf(false)
	case a.v == undecided:
		return a
	}
	return b
}

func or3(a, b tri) tri {
	switch {
	case a.v == isTrue || b.v == isTrue:
		return truthOf(true)
	case a.v == undecided:
		return a
	}
	return b
}
