package gemspec

// jumps are the keywords that leave the innermost block or loop before its
// end, or run it again: next, break, redo and retry. A return leaves
// Gem::Specification.load wherever it stands, so checkEscapes refuses it.
var jumps = map[string]bool{"next": true, "break": true, "redo": true, "retry": true}

// clauses are the keywords that start a clause of the block's body that
// runs only when the body raises, or when it raises nothing: rescue and
// else. An ensure clause always runs, after the body, so the reader reads
// it as more of the body.
var clauses = map[string]bool{"rescue": true, "else": true}

// checkJumps refuses a jump whose innermost block is the block of
// Gem::Specification.new: Ruby skips what follows it, or runs the block
// again, where the reader reads the block once from top to bottom. A jump
// inside a block of the body, such as reject { |f| next ... }, is that
// block's. A loop (while, until, for) counts as no block, so a jump in
// one is refused, and so does a block inside #{}. It also refuses a rescue or
// else clause of the block's body, since the reader cannot tell whether
// the body raised.
func (g *gemfile) checkJumps() error {
	var blocks []int32 // the depths of the blocks open inside the body, the innermost last
	for i := g.body; i < g.end; i++ {
		if g.toks[i].level == 0 {
			blocks = g.blocksAt(i, blocks)
		}
		if err := g.jump(i, len(blocks) > 0); err != nil {
			return err
		}
		if err := g.clause(i); err != nil {
			return err
		}
	}
	return nil
}

// blocksAt is the blocks open at token i, a token of the code, from those
// open before it: it closes those at its depth or deeper, and opens its
// own.
func (g *gemfile) blocksAt(i int, blocks []int32) []int32 {
	d := g.depth[i]
	for len(blocks) > 0 && blocks[len(blocks)-1] >= d {
		blocks = blocks[:len(blocks)-1]
	}
	if g.opensInnerBlock(i) {
		blocks = append(blocks, d)
	}
	return blocks
}

// opensInnerBlock reports whether token i opens a block a jump inside it
// leaves: a do, or a { after a value, which a hash's is not. A loop's do
// opens nothing in depths, so the token after it is at its depth and
// blocksAt closes it there at once.
func (g *gemfile) opensInnerBlock(i int) bool {
	return g.keyword(i, "do") || g.is(i, kOp, "{") && g.afterValue(i)
}

// jump refuses token i when it is a jump that no block of the body holds,
// inner false.
func (g *gemfile) jump(i int, inner bool) error {
	if !g.keywordIn(i, jumps) || inner {
		return nil
	}
	return refuse(int(g.toks[i].start), g.text(i)+" leaves or reruns the block of Gem::Specification.new, which the reader reads once from top to bottom")
}

// clause refuses token i when it starts a rescue or else clause of the
// block's body: a keyword of clauses at the body's depth, where a rescue
// after a value is a modifier, not a clause.
func (g *gemfile) clause(i int) error {
	t := g.toks[i]
	if t.level != 0 || g.depth[i] != bodyDepth || !g.keywordIn(i, clauses) || g.rescueModifier(i) {
		return nil
	}
	return refuse(int(t.start), "the "+g.text(i)+" clause of the block of Gem::Specification.new runs or not by whether the body raises, which the reader does not follow")
}
