package bazel

// bytesPerToken is k: a file may make at most max_bytes/k tokens, as
// tokens counts them, before it is parsed. See docs/reference.md, bazel,
// for the measurement it comes from.
const bytesPerToken = 16

// maxDepth is how deeply a file may nest, as errata's own readers allow
// (core.MaxDepth, which the plugin may not import). buildtools' parser
// keeps its own stack, but it then walks the tree it built, to place each
// comment, calling itself once for each level with no limit of its own,
// and so do errata's checks of the tree; a stack past Go's 1 GB kills the
// process, and no recover catches that. A file nested deeper is refused
// before it is parsed.
const maxDepth = 1000

// The kinds of byte tokens tells apart.
const (
	other = iota
	word
	blank
)

// tokens is an upper bound on the tokens buildtools makes of data,
// counted in one pass over its bytes, so a file too dense for its budget
// is refused before the parser holds a node for each. A run of letters,
// digits, _ and bytes past ASCII, which buildtools all reads as a name's,
// counts once; a run of spaces and tabs counts once; any other byte counts
// on its own; and the end of the file counts once. buildtools makes no
// token without a byte of its own but the ends of indented blocks, each
// of which a run of spaces opened, and none across two of these runs.
func tokens(data []byte) int {
	n := 1
	prev := other
	for _, b := range data {
		c := kind(b)
		if c == other || c != prev {
			n++
		}
		prev = c
	}
	return n
}

// kind is the kind of b to tokens.
func kind(b byte) int {
	switch {
	case identByte(b), b >= 0x80:
		return word
	case b == ' ', b == '\t':
		return blank
	}
	return other
}

// chainWords are the keywords that nest what follows them in the tree
// buildtools builds: each operand of and, or and not, each branch of an
// if expression, a comprehension's clauses and a lambda's body.
var chainWords = map[string]bool{
	"and": true, "or": true, "not": true, "if": true, "else": true, "in": true,
	"is": true, "for": true, "lambda": true,
}

// operators are the bytes that nest what follows them: buildtools builds
// a chain of binary operators, a run of dots, an assignment and a unary
// sign each one level deeper than the one before.
const operators = "+-*/%|&^~<>=!.@"

// depth follows how deeply buildtools nests at each byte of a file: one
// level for each open bracket, and at each level one more for every
// operator, keyword and bracket its expression has passed. A comma or a
// semicolon ends an expression, and so does a line end outside brackets.
//
// An if statement's elif branches nest too, each in the one before it,
// and buildtools walks the chain to its end for each new one, so they
// count one level each that no line end resets: an elif, or an else
// followed by if, that starts a line. A chain ends at a statement that
// starts a line no deeper than its if, outside brackets, but for its own
// elif and else, and a chain inside a branch adds to the chain around
// it. How deep a line starts is buildtools' measure of it: the spaces
// before its first token, a tab or a CR counting none.
type depth struct {
	chains    []int       // the chain of each open level, outermost first; the file's own is first
	now       int         // the open brackets, every chain counted in them, and elifs
	elifs     []elifChain // the open elif chains, outermost first, each deeper than the one before
	lineStart bool        // no token yet on this line, outside brackets
	indent    int         // the spaces on this line so far
}

// elifChain is an if statement's chain of elif branches: the spaces
// before its if, and the branches it has counted.
type elifChain struct{ indent, n int }

// costShift sets what a file's nesting may cost: max_bytes << costShift,
// 2^27 at the default 32 MiB. buildtools places a comment by asking each
// expression for its span, which asks the expressions inside it in turn,
// so a file with comments costs about the sum of the depth at each of its
// tokens, as depth counts it. See docs/reference.md, bazel, for the
// measurements.
const costShift = 2

// nesting is where a file first nests too deep or costs too much, and
// which: deep or costly, or neither when it does not.
type nesting struct {
	at           int
	deep, costly bool
}

// nestAt is the first byte offset in data at which it nests more than
// maxDepth levels, or at which the depth at each token so far sums past
// limit. It skips comments and strings as buildtools' lexer does: a
// string ends at its closing quote, a backslash takes the byte after it,
// and a quote three times opens a string that only the same three close.
//
// Each token takes a byte at least, so the walk takes len(data) tokens
// at most, and it stops there even when a step fails to move on.
func nestAt(data []byte, limit int64) nesting {
	d := depth{chains: []int{0}, lineStart: true}
	var cost int64
	i := 0
	for range data {
		if i >= len(data) {
			break
		}
		next := d.take(data, i)
		cost += int64(d.now)
		if d.now > maxDepth || cost > limit {
			return nesting{at: i, deep: d.now > maxDepth, costly: cost > limit}
		}
		i = next
	}
	return nesting{}
}

// take moves d past the token at byte i of data and returns the byte
// after it.
func (d *depth) take(data []byte, i int) int {
	if next, skipped := d.skip(data, i); skipped {
		return next
	}
	if d.lineStart && data[i] != '\n' {
		d.statement(data[i:])
	}
	d.lineStart = false
	if kind(data[i]) == word {
		return d.word(data, i)
	}
	if data[i] == '"' || data[i] == '\'' {
		return skipString(data, i)
	}
	d.punct(data[i])
	return i + 1
}

// skip moves d past the comment, the blank or the line continuation at
// byte i of data and returns the byte after it and true, or false when
// there is none there. It says so in a bool, not by returning i, so that
// no comparison of offsets decides whether a scan moves on.
func (d *depth) skip(data []byte, i int) (int, bool) {
	switch {
	case data[i] == '#':
		return skipLine(data, i), true
	case data[i] == ' ':
		d.indent++
		return i + 1, true
	case data[i] == '\t', data[i] == '\r':
		return i + 1, true // blanks to buildtools that do not indent
	case continues(data, i):
		return i + 2, true // buildtools and Bazel join the line to the next
	}
	return 0, false
}

// word moves d past the word at byte i of data, a keyword that chains
// counting a level, and returns the byte after it.
func (d *depth) word(data []byte, i int) int {
	end := wordEnd(data, i)
	if chainWords[string(data[i:end])] {
		d.chain()
	}
	return end
}

// wordEnd is the offset after the token at byte i of data: after the
// word that starts there, or after byte i when no word does. It is never
// i, so a scan that takes a word always moves on.
func wordEnd(data []byte, i int) int {
	for i++; i < len(data) && kind(data[i]) == word; i++ {
	}
	return i
}

// statement moves d past the start of the statement rest, the line from
// its first token: it ends each elif chain the statement closes, and
// counts it in its chain when it is an elif branch, an else before if
// included. An elif or an else continues the chain at its own depth.
func (d *depth) statement(rest []byte) {
	w := string(rest[:wordEnd(rest, 0)])
	elif := w == "elif" || w == "else" && startsIf(rest[len(w):])
	d.endChains(elif || w == "else")
	if elif {
		d.elif()
	}
}

// endChains ends the elif chains deeper than the line, and the one as
// deep as it too unless the line goes on with it.
func (d *depth) endChains(goesOn bool) {
	for len(d.elifs) > 0 {
		top := d.elifs[len(d.elifs)-1]
		if top.indent < d.indent || top.indent == d.indent && goesOn {
			return
		}
		d.now -= top.n
		d.elifs = d.elifs[:len(d.elifs)-1]
	}
}

// elif counts an elif branch in the chain as deep as the line, which it
// starts when there is none.
func (d *depth) elif() {
	d.now++
	if n := len(d.elifs); n > 0 && d.elifs[n-1].indent == d.indent {
		d.elifs[n-1].n++
		return
	}
	d.elifs = append(d.elifs, elifChain{indent: d.indent, n: 1})
}

// startsIf reports whether rest, past its blanks, starts with the word
// if. A blank is what buildtools skips between two tokens of a line: a
// space, a tab, a CR, and a backslash before a line end.
func startsIf(rest []byte) bool {
	rest = skipBlanks(rest)
	return len(rest) >= 2 && string(rest[:2]) == "if" && (len(rest) == 2 || kind(rest[2]) != word)
}

// skipBlanks is b past the blanks it starts with.
func skipBlanks(b []byte) []byte {
	for {
		switch {
		case len(b) > 0 && contains(" \t\r", b[0]):
			b = b[1:]
		case continues(b, 0):
			b = b[2:]
		default:
			return b
		}
	}
}

// continues reports whether byte i of data is a backslash before a line
// end, which joins the line to the next.
func continues(data []byte, i int) bool {
	return i+1 < len(data) && data[i] == '\\' && data[i+1] == '\n'
}

// punct moves d past the byte c, which is neither a word, a string nor a
// comment: a bracket opens or closes a level, a comma, a semicolon or a
// line end at the top ends the chain, and an operator chains.
func (d *depth) punct(c byte) {
	switch {
	case contains("([{", c):
		d.chain()
		d.chains = append(d.chains, 0)
		d.now++
	case contains(")]}", c):
		d.close()
	case contains(",;", c) || c == '\n' && len(d.chains) == 1:
		d.now -= d.chains[len(d.chains)-1]
		d.chains[len(d.chains)-1] = 0
		d.lineStart = c == '\n'
		d.indent = 0
	case contains(operators, c):
		d.chain()
	}
}

// chain counts one more level at the current one.
func (d *depth) chain() {
	d.chains[len(d.chains)-1]++
	d.now++
}

// close ends the current level and its chain. A close with no level open
// leaves d as it is; the parser refuses the file.
func (d *depth) close() {
	if len(d.chains) == 1 {
		return
	}
	d.now -= 1 + d.chains[len(d.chains)-1]
	d.chains = d.chains[:len(d.chains)-1]
}

// contains reports whether s holds the byte c.
func contains(s string, c byte) bool {
	for i := range len(s) {
		if s[i] == c {
			return true
		}
	}
	return false
}

// skipLine is the offset of the line end after byte i of data, or the
// end of data.
func skipLine(data []byte, i int) int {
	for i < len(data) && data[i] != '\n' {
		i++
	}
	return i
}

// skipString is the offset after the string whose quote is at byte i of
// data, or the end of data when it is not closed. A string of one quote
// also ends at a line end, where buildtools refuses it.
func skipString(data []byte, i int) int {
	q := data[i]
	if i+2 < len(data) && data[i+1] == q && data[i+2] == q {
		return skipTriple(data, i+3, q)
	}
	return skipSingle(data, i+1, q)
}

// skipSingle is the offset after the string of one quote q whose body
// starts at byte i of data: after its closing quote, at its line end, or
// at the end of data.
func skipSingle(data []byte, i int, q byte) int {
	for i < len(data) {
		switch data[i] {
		case '\\':
			i += 2
		case q:
			return i + 1
		case '\n':
			return i
		default:
			i++
		}
	}
	return len(data)
}

// skipTriple is the offset after the string of three quotes q whose body
// starts at byte i of data, or the end of data when it is not closed.
func skipTriple(data []byte, i int, q byte) int {
	for i < len(data) {
		switch {
		case data[i] == '\\':
			i += 2
		case data[i] == q && i+2 < len(data) && data[i+1] == q && data[i+2] == q:
			return i + 3
		default:
			i++
		}
	}
	return len(data)
}
