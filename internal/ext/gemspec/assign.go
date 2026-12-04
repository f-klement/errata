package gemspec

// shape is the form of what a statement assigns that the reader reads.
type shape uint8

const (
	computed    shape = iota // anything else: a constant, a call, an interpolated string, a heredoc
	oneString                // a string literal
	stringList               // a list of string literals, or %w
	versionCall              // Gem::Version.new or .create of a string literal
	requireCall              // Gem::Requirement.new or .create of string literals and lists of them
)

// assigned is what a statement assigns: its shape, and for a shape the
// reader reads, its strings, and whether a freeze, or the file's magic
// comment, holds its one string.
type assigned struct {
	shape  shape
	items  []part
	frozen bool
}

// cursor walks the tokens of an expression.
type cursor struct {
	g    *gemfile
	toks []int
	i    int
}

// done reports whether the cursor has read every token.
func (c *cursor) done() bool { return c.i == len(c.toks) }

// at reports whether the token at the cursor is of kind k and reads s, and
// steps past it when it is.
func (c *cursor) at(k kind, s string) bool {
	if c.done() || !c.g.is(c.toks[c.i], k, s) {
		return false
	}
	c.i++
	return true
}

// freeze steps past .freeze and reports whether it did.
func (c *cursor) freeze() bool {
	save := c.i
	if c.at(kOp, ".") && c.at(kIdent, "freeze") {
		return true
	}
	c.i = save
	return false
}

// literal reads a string literal and its .freeze, and reports whether one
// is at the cursor and how many parts it gives: one for a string, one for
// each word of %w.
func (c *cursor) literal(k kind) ([]part, bool) {
	if c.done() || c.g.toks[c.toks[c.i]].kind != k {
		return nil, false
	}
	t := c.g.toks[c.toks[c.i]]
	if t.str == 0 || !c.g.strs[t.str-1].literal {
		return nil, false
	}
	c.i++
	return c.g.strs[t.str-1].parts, true
}

// expression reads what toks, the tokens after = up to the statement's
// end, assign.
func (g *gemfile) expression(toks []int) assigned {
	for _, read := range []func(*cursor) assigned{readString, readWords, readList, readCall} {
		c := &cursor{g: g, toks: toks}
		if a := read(c); a.shape != computed && c.done() {
			return a
		}
	}
	return assigned{}
}

// readString reads "x" or "x".freeze.
func readString(c *cursor) assigned {
	p, ok := c.literal(kString)
	if !ok {
		return assigned{}
	}
	return assigned{shape: oneString, items: p, frozen: c.freeze() || c.g.frozen}
}

// readWords reads %w(x y) and its .freeze.
func readWords(c *cursor) assigned {
	p, ok := c.literal(kWords)
	if !ok {
		return assigned{}
	}
	c.freeze()
	return assigned{shape: stringList, items: p}
}

// readList reads ["x", "y"] and its .freeze: string literals, each with
// its .freeze, a comma after each but the last and after the last too.
func readList(c *cursor) assigned {
	items, ok := c.array()
	if !ok {
		return assigned{}
	}
	c.freeze()
	return assigned{shape: stringList, items: items}
}

// array reads [ the strings ] at the cursor.
func (c *cursor) array() ([]part, bool) {
	if !c.at(kOp, "[") {
		return nil, false
	}
	items := []part{}
	for !c.at(kOp, "]") {
		p, ok := c.literal(kString)
		if !ok {
			return nil, false
		}
		c.freeze()
		items = append(items, p...)
		if !c.at(kOp, ",") && (c.done() || !c.g.is(c.toks[c.i], kOp, "]")) {
			return nil, false
		}
	}
	return items, true
}

// readCall reads Gem::Version.new("x") or Gem::Requirement.new(...), with
// .create for .new, :: for ., and :: before Gem or not.
func readCall(c *cursor) assigned {
	sh, ok := c.gemClass()
	if !ok || !c.constructor() {
		return assigned{}
	}
	read := (*cursor).arguments
	if sh == versionCall {
		read = (*cursor).versionArgument
	}
	items, ok := read(c)
	if !ok {
		return assigned{}
	}
	return assigned{shape: sh, items: items}
}

// gemClass reads Gem::Version or Gem::Requirement, with :: before Gem or
// not, and is the shape of a call on it.
func (c *cursor) gemClass() (shape, bool) {
	c.at(kOp, "::")
	switch {
	case !c.at(kConst, "Gem") || !c.at(kOp, "::"):
		return computed, false
	case c.at(kConst, "Requirement"):
		return requireCall, true
	}
	return versionCall, c.at(kConst, "Version")
}

// constructor reads .new or .create, with :: for the dot.
func (c *cursor) constructor() bool {
	return (c.at(kOp, ".") || c.at(kOp, "::")) && (c.at(kIdent, "new") || c.at(kIdent, "create"))
}

// versionArgument reads the one argument of Gem::Version.new, a string
// literal and its .freeze, in parentheses or not. A list is no version.
func (c *cursor) versionArgument() ([]part, bool) {
	paren := c.at(kOp, "(")
	p, ok := c.literal(kString)
	c.freeze()
	return p, ok && (!paren || c.at(kOp, ")"))
}

// arguments reads the arguments of a call, in parentheses or not: string
// literals and lists of them, each string with its .freeze.
func (c *cursor) arguments() ([]part, bool) {
	paren := c.at(kOp, "(")
	items := []part{}
	for !c.done() && (!paren || !c.g.is(c.toks[c.i], kOp, ")")) {
		p, ok := c.argument()
		if !ok {
			return nil, false
		}
		items = append(items, p...)
		if !c.at(kOp, ",") {
			break
		}
	}
	return items, !paren || c.at(kOp, ")")
}

// argument reads one argument: a string literal and its .freeze, or a list
// of them.
func (c *cursor) argument() ([]part, bool) {
	if p, ok := c.literal(kString); ok {
		c.freeze()
		return p, true
	}
	return c.array()
}
