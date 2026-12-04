package gemspec

import (
	"regexp"
	"strings"
)

// modifiers are the keywords that make a statement run only sometimes, or
// more than once: x if y, x while y. A rescue after a value ends its
// statement (stops), so x rescue y needs no entry: a literal before it
// never raises, and anything else is not literal already. A modifier
// after it holds x as well (statements).
var modifiers = map[string]bool{"if": true, "unless": true, "while": true, "until": true}

// branchStarts are the keywords after which a statement starts inside a
// block: if x then y, else y, do y, begin y, ensure y.
var branchStarts = map[string]bool{"then": true, "else": true, "do": true, "begin": true, "ensure": true}

// statement is where a call on the block's parameter sits: the last token
// of its statement, whether it starts a statement of the block's body
// that no modifier holds, and whether it starts a statement at all.
type statement struct {
	end  int
	top  bool
	head bool
}

// statementOf is the statement whose first token is p, the parameter of a
// call, or that holds it.
func (g *gemfile) statementOf(p int) statement {
	if g.toks[p].level != 0 {
		return statement{end: p}
	}
	d := g.depth[p]
	st := statement{end: g.lastOf[p], head: g.headLike(p)}
	starts := g.statementStart(p) || g.prev(p) == g.body-1
	st.top = d == bodyDepth && starts && g.modOf[p] < 0
	return st
}

// headLike reports whether p starts a statement, of the body or of a block
// inside it. The body's first statement follows the | that closes the
// block's parameter, which the case of an operator reads.
func (g *gemfile) headLike(p int) bool {
	q := g.prev(p)
	switch {
	case g.statementStart(p):
		return true
	case g.toks[q].kind == kOp:
		return g.text(q) == "{" || g.text(q) == "|"
	}
	return g.toks[q].kind == kIdent && g.toks[q].flags&fAfterDot == 0 && branchStarts[g.text(q)]
}

// code is the tokens of the code from from to to, both included, but line
// ends: the tokens an expression reads.
func (g *gemfile) code(from, to int) []int {
	var out []int
	for j := from; j <= to; j++ {
		if g.toks[j].level == 0 && g.toks[j].kind != kLine {
			out = append(out, j)
		}
	}
	return out
}

// magicComment is a comment that sets frozen_string_literal, as Ruby 3.3
// reads one: any case, - for _, blanks around the colon, and nothing else
// on the line.
var (
	magicComment = regexp.MustCompile(`(?i)^[ \t]*#[ \t]*frozen[-_]string[-_]literal[ \t]*:[ \t]*(true|false)[ \t]*\r?$`)
	magicName    = regexp.MustCompile(`(?i)frozen[-_]string[-_]literal`)
	commentLine  = regexp.MustCompile(`^[ \t\f\v\r]*(#.*)?$`)
)

// frozenLiterals reports whether data's magic comment freezes its string
// literals. Ruby reads the comments before the first line of code and the
// last one that sets it wins. The reader reads them up to the first line
// that is not a comment or blank, and takes =begin, after which Ruby may
// read more of them, as leaving strings unfrozen, and a line that
// names frozen_string_literal in another way, which Ruby might read, as
// leaving strings unfrozen, so it never reads a string as frozen that Ruby
// does not.
func frozenLiterals(data []byte) bool {
	frozen := false
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		if !commentLine.MatchString(line) {
			return frozen && !strings.HasPrefix(line, "=begin")
		}
		if m := magicComment.FindStringSubmatch(line); m != nil {
			frozen = len(m[1]) == len("true")
		} else if magicName.MatchString(line) {
			frozen = false
		}
	}
	return frozen
}
