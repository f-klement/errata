package gemspec

import "strconv"

// findBlock finds the one call of Gem::Specification.new and its block,
// and refuses a file that names Gem::Specification anywhere else, calls it
// otherwise, or runs code after the block. RubyGems takes the value of the
// file's last expression as the gem's specification, so a file whose last
// expression is the block is one whose specification is the block's.
func (g *gemfile) findBlock() error {
	at, err := g.specification()
	if err != nil {
		return err
	}
	if err := g.gemPrefix(at); err != nil {
		return err
	}
	if !g.is(at+1, kOp, ".") && !g.is(at+1, kOp, "::") || !g.is(at+2, kIdent, "new") {
		return refuse(int(g.toks[at].start), "Gem::Specification is used other than as Gem::Specification.new")
	}
	open, err := g.newArgs(at + 3)
	if err != nil {
		return err
	}
	if err := g.blockParam(open); err != nil {
		return err
	}
	return g.after(open)
}

// newArgs reads the arguments of Gem::Specification.new from token i, in
// parentheses or not, which name and version the gem as
// Gem::Specification#initialize(name = nil, version = nil) does, and is
// the token that opens the block after them.
func (g *gemfile) newArgs(i int) (int, error) {
	args, open := g.argumentsAt(i)
	if !g.opensBlock(open) {
		return 0, refuse(int(g.toks[i-1].start), "Gem::Specification.new takes no block")
	}
	return open, g.initial(args, i)
}

// opensBlock reports whether token i is do or {.
func (g *gemfile) opensBlock(i int) bool {
	return g.keyword(i, "do") || g.is(i, kOp, "{")
}

// argumentsAt is the arguments of Gem::Specification.new that start at
// token i, each its tokens, and the token after them: in parentheses
// right after new, none before a block, and else those up to the do or
// the line's end.
func (g *gemfile) argumentsAt(i int) ([][]int, int) {
	switch {
	case g.is(i, kOp, "(") && g.toks[i].flags&fSpace == 0:
		end := g.closing(i)
		return g.split(i+1, end-1, 1), end + 1
	case g.opensBlock(i):
		return nil, i
	}
	open := i
	for open < len(g.toks) && !g.endsArguments(open) {
		open++
	}
	return g.split(i, open-1, 0), open
}

// endsArguments reports whether token j, of the file's code, ends the
// arguments of Gem::Specification.new written without parentheses: a do,
// or a line end outside any bracket. A token inside #{} ends nothing.
func (g *gemfile) endsArguments(j int) bool {
	t := g.toks[j]
	return t.level == 0 && (g.keyword(j, "do") || t.kind == kLine && g.depth[j] == 0)
}

// initial keeps the name and version args assign, and refuses more than
// two or an empty one. It looks for an empty one first, since a third
// argument that is empty has no token to name. The arguments start at
// token i.
func (g *gemfile) initial(args [][]int, i int) error {
	for _, a := range args {
		if len(a) == 0 {
			return refuse(int(g.toks[i].start), "an argument of Gem::Specification.new is empty")
		}
	}
	if len(args) > 2 {
		return refuse(int(g.toks[args[2][0]].start), "Gem::Specification.new takes at most a name and a version")
	}
	g.args = map[string]rhs{}
	for n, a := range args {
		g.args[[]string{"name", "version"}[n]] = rhs{from: a[0], to: a[len(a)-1]}
	}
	return nil
}

// specification is the one token that names Specification, and refuses a
// file with none, or more than one, or one inside a bracket or a block.
func (g *gemfile) specification() (int, error) {
	var at, n int
	for i, t := range g.toks {
		if t.kind == kConst && g.text(i) == "Specification" {
			if n++; n == 1 {
				at = i
			}
		}
	}
	switch {
	case n == 0:
		return 0, refuse(0, "the file calls no Gem::Specification.new")
	case n > 1:
		return 0, refuse(int(g.toks[at].start), "the file names Specification "+strconv.Itoa(n)+" times; the reader reads a file that names it once, in Gem::Specification.new")
	case g.toks[at].level != 0 || g.depth[at] != 0:
		return 0, refuse(int(g.toks[at].start), "Gem::Specification.new is inside a bracket, a block or a string")
	}
	return at, nil
}

// gemPrefix refuses a Specification not written Gem::Specification, or
// ::Gem::Specification, at the start of a statement.
func (g *gemfile) gemPrefix(at int) error {
	start := at - 2
	if g.is(start-1, kOp, "::") {
		start--
	}
	if !g.is(at-1, kOp, "::") || !g.is(at-2, kConst, "Gem") || !g.statementStart(start) {
		return refuse(int(g.toks[at].start), "Specification is not Gem::Specification at the start of a statement")
	}
	return nil
}

// statementStart reports whether token i starts a statement of the code:
// nothing, a line end or ; comes before it.
func (g *gemfile) statementStart(i int) bool {
	p := g.prev(i)
	return p < 0 || g.toks[p].kind == kLine || g.is(p, kOp, ";")
}

// blockParam reads the block's one parameter, |p|, after its opener.
// depths has refused a block that is never closed, so a token comes after
// open+1.
func (g *gemfile) blockParam(open int) error {
	if !g.is(open+1, kOp, "|") || g.toks[open+2].kind != kIdent || !g.is(open+3, kOp, "|") {
		return refuse(int(g.toks[open].start), "the block of Gem::Specification.new does not name one parameter, as |s| does")
	}
	g.param, g.body = g.text(open+2), open+4
	return nil
}

// after finds the token that closes the block that open opens, and
// refuses any code after it.
func (g *gemfile) after(open int) error {
	g.end = g.closing(open)
	for i := g.end + 1; i < len(g.toks); i++ {
		if g.toks[i].level == 0 && g.toks[i].kind != kLine {
			return refuse(int(g.toks[i].start), "code follows the block of Gem::Specification.new, so the block's value may not be the file's")
		}
	}
	return nil
}
