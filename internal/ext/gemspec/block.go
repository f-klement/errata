package gemspec

import (
	"strings"
	"unicode/utf8"
)

// gemfile is a gemspec lexed and laid out: the depth of each token of its
// code, the block of Gem::Specification.new, the block's parameter and the
// statements of its body.
type gemfile struct {
	data   []byte
	toks   []token
	strs   []strval
	depth  []int32 // for each token, how many brackets and blocks of its own level hold it; a closer has the depth outside it
	param  string  // the block's parameter, such as s or spec
	body   int     // the first token of the block's body
	end    int     // the token that closes the block
	lastOf []int   // for each token of the code but a line end, the last token of the statement that starts at it
	modOf  []int   // for each token of the code but a line end, the first modifier of that statement at its depth, -1 for none
	occs   []occurrence
	args   map[string]rhs // what the arguments of Gem::Specification.new assign: name and version
	frozen bool           // the file's magic comment freezes its string literals
}

// occurrence is one call of a method on the block's parameter, p.m: the
// tokens of p and of m.
type occurrence struct {
	p, m int
	name string
}

// bodyDepth is the depth of the statements of the block's body.
const bodyDepth = 1

// parse lexes data and lays it out, or refuses it.
func parse(data []byte) (*gemfile, error) {
	if !utf8.Valid(data) {
		return nil, refuse(firstInvalid(data), "the file is not UTF-8, which Ruby reads a gemspec as")
	}
	toks, strs, err := lex(data)
	if err != nil {
		return nil, err
	}
	g := &gemfile{data: data, toks: toks, strs: strs, frozen: frozenLiterals(data)}
	for _, step := range []func() error{g.checkEscapes, g.depths, g.findBlock, g.checkJumps, g.findCalls} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	g.statements()
	return g, nil
}

// firstInvalid is the offset of the first byte of data that is not UTF-8.
func firstInvalid(data []byte) int {
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return 0
}

// text is the bytes of token i.
func (g *gemfile) text(i int) string { return string(g.data[g.toks[i].start:g.toks[i].end]) }

// is reports whether token i is of kind k and reads s.
func (g *gemfile) is(i int, k kind, s string) bool {
	return i >= 0 && i < len(g.toks) && g.toks[i].kind == k && g.text(i) == s
}

// keyword reports whether token i is the name s and not a method's after a
// dot.
func (g *gemfile) keyword(i int, s string) bool {
	return g.is(i, kIdent, s) && g.toks[i].flags&fAfterDot == 0
}

// keywordIn reports whether token i is a keyword of set, not a method's
// name after a dot.
func (g *gemfile) keywordIn(i int, set map[string]bool) bool {
	return i >= 0 && g.toks[i].kind == kIdent && g.toks[i].flags&fAfterDot == 0 && set[g.text(i)]
}

// closing is the token that closes the bracket or block open opens: the
// first token of the code after it back at open's depth. depths has
// refused a file in which none does.
func (g *gemfile) closing(open int) int {
	j := open + 1
	for g.toks[j].level != 0 || g.depth[j] != g.depth[open] {
		j++
	}
	return j
}

// source is the bytes of tokens from to to, both included.
func (g *gemfile) source(from, to int) string {
	return string(g.data[g.toks[from].start:g.toks[to].end])
}

// next is the token after i at i's level, past the tokens of any #{} in
// between, or -1 when i's level ends first.
func (g *gemfile) next(i int) int {
	lvl := g.toks[i].level
	for j := i + 1; j < len(g.toks); j++ {
		switch l := g.toks[j].level; {
		case l == lvl:
			return j
		case l < lvl:
			return -1
		}
	}
	return -1
}

// prev is the token before i in the code, or -1 for none.
func (g *gemfile) prev(i int) int {
	for j := i - 1; j >= 0; j-- {
		if g.toks[j].level == 0 {
			return j
		}
	}
	return -1
}

// escapes are the names that could change a value the reader reads
// without assigning it in the block: a definition or a reopening, an eval,
// a call by name or through a method taken by name, a change to a class or
// its methods, a reach into every object Ruby holds, and a hook on every
// call. Each is refused wherever it is called.
var escapes = map[string]bool{
	"instance_eval": true, "instance_exec": true, "class_eval": true, "class_exec": true,
	"module_eval": true, "module_exec": true, "eval": true, "binding": true,
	"send": true, "__send__": true, "public_send": true, "method_missing": true,
	"instance_variable_set": true, "local_variable_set": true, "define_method": true,
	"define_singleton_method": true, "remove_method": true, "undef_method": true,
	"alias_method": true, "remove_const": true, "const_set": true, "const_get": true,
	"extend": true, "prepend": true, "include": true, "refine": true, "using": true,
	"attr_accessor": true, "attr_writer": true, "attr": true, "class_variable_set": true,
	"set_trace_func": true, "method": true, "instance_method": true, "public_method": true,
	"singleton_method": true, "public_instance_method": true,
}

// assigned reports whether token i, a constant, is assigned: = or an
// operator assignment follows it.
func (g *gemfile) assigned(i int) bool {
	n := g.next(i)
	return n >= 0 && g.toks[n].kind == kOp && writes[g.text(n)] && g.text(n) != "<<" && g.text(n) != "[" && g.text(n) != ","
}

// multipleTarget reports whether token i, a constant, is a target of a
// multiple assignment, as in A, b = or (a, A), b = or *A, b =. A constant
// that scopes the next one, as Gem in Gem::A, is not the target; the next
// one is.
func (g *gemfile) multipleTarget(i int) bool {
	n := g.next(i)
	return !g.is(n, kOp, "::") && g.leftSideFrom(n)
}

// leftSideFrom reports whether the tokens from j up to a plain = are the
// rest of a left side. A bracket opened on the way is skipped whole, and a
// ) may close one opened before j. checkEscapes runs before depths, so it
// counts brackets itself.
func (g *gemfile) leftSideFrom(j int) bool {
	inner := 0
	for ; j >= 0; j = g.next(j) {
		b := g.bracket(j)
		inner += b
		switch {
		case inner < 0 && !g.is(j, kOp, ")"):
			return false
		case inner > 0 || b != 0:
		case g.is(j, kOp, "="):
			return true
		case !g.leftSide(j):
			return false
		}
		inner = max(inner, 0)
	}
	return false
}

// openBrackets are the bracket openers.
var openBrackets = map[string]bool{"(": true, "[": true, "{": true}

// bracket is 1 when token j opens a bracket, -1 when it closes one, and 0
// otherwise.
func (g *gemfile) bracket(j int) int {
	switch {
	case g.toks[j].kind != kOp:
		return 0
	case brackets[g.text(j)] != "":
		return -1
	case openBrackets[g.text(j)]:
		return 1
	}
	return 0
}

// targetOps are the operators a left side of a multiple assignment holds
// between its targets, outside the brackets in it: a, *b, e.f, H::I.
var targetOps = map[string]bool{",": true, "*": true, ".": true, "&.": true, "::": true}

// leftSide reports whether token j can stand in a left side of a multiple
// assignment: a name that is not a keyword, a constant, a variable, one of
// targetOps, or a line end after a comma.
func (g *gemfile) leftSide(j int) bool {
	switch g.toks[j].kind {
	case kConst, kVar:
		return true
	case kIdent:
		return !g.keywordIn(j, expressionStarts)
	case kOp:
		return targetOps[g.text(j)]
	case kLine:
		return g.is(g.prev(j), kOp, ",")
	default:
		return false
	}
}

// definers are the keywords that define or reopen a method, a class or a
// module, which are refused where they are keywords.
var definers = map[string]bool{"def": true, "class": true, "module": true, "alias": true, "undef": true}

// escapeConsts are the constants that are refused: ObjectSpace reaches
// every object, TracePoint hands its hooks the receiver and the binding of
// every call, the writers' included, and BEGIN and END blocks run out of
// the file's order.
var escapeConsts = map[string]bool{"ObjectSpace": true, "TracePoint": true, "BEGIN": true, "END": true}

// checkEscapes refuses a file that calls one of escapes, writes one of
// definers as a keyword, names one of escapeConsts, assigns a constant,
// names a class variable or holds a rescue clause other than a plain one.
// Gem::Specification.load evaluates the file with the binding of a method
// of Gem::Specification, so a constant the file assigns is
// Gem::Specification's, where it would shadow a constant such as String
// or Gem for the writers that read it, and a class variable is
// Gem::Specification's too.
func (g *gemfile) checkEscapes() error {
	forHead := false
	for i := range g.toks {
		forHead = g.inForHead(i, forHead)
		if err := g.escape(i, forHead); err != nil {
			return err
		}
		if err := g.rescueClause(i); err != nil {
			return err
		}
	}
	return nil
}

// rescueClause refuses token i when it starts a rescue clause that is not
// plain: a list of constants by name, then => and a local or instance
// variable, each part optional, up to a line end, a ; or a then. A clause
// can assign the exception to a constant (rescue => String) or to an
// attribute (rescue => s.authors), and its list can hold any expression,
// so the reader follows none but the plain one. A rescue after a value is
// a modifier, which assigns nothing.
func (g *gemfile) rescueClause(i int) error {
	if !g.keyword(i, "rescue") || g.valueAt(g.prevAt(i)) || g.plainClause(i) {
		return nil
	}
	return refuse(int(g.toks[i].start), "a rescue clause lists other than constants by name or binds the exception to other than a local or instance variable, which the reader does not follow")
}

// plainClause reports whether the rescue clause at token i is plain, as
// rescueClause takes it.
func (g *gemfile) plainClause(i int) bool {
	lvl := g.toks[i].level
	j := g.constList(i+1, lvl)
	if g.isAt(j, lvl, kOp, "=>") {
		j = g.bindName(j+1, lvl)
	}
	return g.endsClause(j, lvl)
}

// constList is the token after the list of constants that starts at token
// j at level lvl: constant paths such as A, A::B or ::A, a comma between
// two, and line ends after a comma. It is j for an empty list, and -1 when
// the list holds anything else.
func (g *gemfile) constList(j int, lvl uint8) int {
	if g.endsClause(j, lvl) || g.isAt(j, lvl, kOp, "=>") {
		return j
	}
	for {
		j = g.constPath(j, lvl)
		if !g.isAt(j, lvl, kOp, ",") {
			return j
		}
		j++
		for g.kindAt(j, lvl, kLine) {
			j++
		}
	}
}

// constPath is the token after the constant path that starts at token j
// at level lvl, A, A::B or ::A, or -1 when none starts there.
func (g *gemfile) constPath(j int, lvl uint8) int {
	if g.isAt(j, lvl, kOp, "::") {
		j++
	}
	for g.kindAt(j, lvl, kConst) {
		if !g.isAt(j+1, lvl, kOp, "::") {
			return j + 1
		}
		j += 2
	}
	return -1
}

// bindName is the token after the name a rescue clause binds the
// exception to, at token j at level lvl: a local variable or an instance
// variable. It is -1 for anything else.
func (g *gemfile) bindName(j int, lvl uint8) int {
	if g.localName(j, lvl) || g.instanceVar(j, lvl) {
		return j + 1
	}
	return -1
}

// instanceVar reports whether token j at level lvl is an instance
// variable, @x, not $x. escape refuses @@x wherever it stands.
func (g *gemfile) instanceVar(j int, lvl uint8) bool {
	return g.kindAt(j, lvl, kVar) && strings.HasPrefix(g.text(j), "@")
}

// localName reports whether token j at level lvl names a local variable:
// a name with no ? or ! after it that is not a keyword. bindName asks only
// of the token after =>, which follows no dot.
func (g *gemfile) localName(j int, lvl uint8) bool {
	if !g.kindAt(j, lvl, kIdent) {
		return false
	}
	s := g.text(j)
	return !strings.ContainsAny(s, "?!") && !keywords[s]
}

// keywords are Ruby's keywords that a kIdent token can read.
var keywords = map[string]bool{
	"alias": true, "and": true, "begin": true, "break": true, "case": true, "class": true,
	"def": true, "defined?": true, "do": true, "else": true, "elsif": true, "end": true,
	"ensure": true, "false": true, "for": true, "if": true, "in": true, "module": true,
	"next": true, "nil": true, "not": true, "or": true, "redo": true, "rescue": true,
	"retry": true, "return": true, "self": true, "super": true, "then": true, "true": true,
	"undef": true, "unless": true, "until": true, "when": true, "while": true, "yield": true,
	"__FILE__": true, "__LINE__": true, "__ENCODING__": true,
}

// endsClause reports whether token j at level lvl ends a rescue clause's
// head: a line end, a ; or a then.
func (g *gemfile) endsClause(j int, lvl uint8) bool {
	return g.kindAt(j, lvl, kLine) || g.isAt(j, lvl, kOp, ";") || g.isAt(j, lvl, kIdent, "then")
}

// kindAt reports whether token j is of kind k at level lvl. A j out of
// the tokens, -1 among them, is none.
func (g *gemfile) kindAt(j int, lvl uint8, k kind) bool {
	return j >= 0 && j < len(g.toks) && g.toks[j].kind == k && g.toks[j].level == lvl
}

// isAt reports whether token j is of kind k at level lvl and reads s.
func (g *gemfile) isAt(j int, lvl uint8, k kind, s string) bool {
	return g.kindAt(j, lvl, k) && g.text(j) == s
}

// prevAt is the token before i at i's level, or -1 when i is the first of
// its #{} or of the file.
func (g *gemfile) prevAt(i int) int {
	lvl := g.toks[i].level
	for j := i - 1; j >= 0; j-- {
		switch l := g.toks[j].level; {
		case l == lvl:
			return j
		case l < lvl:
			return -1
		}
	}
	return -1
}

// inForHead reports whether token i stands between a for and its in, the
// names the loop assigns, given whether the token before it does.
func (g *gemfile) inForHead(i int, before bool) bool {
	switch {
	case g.keyword(i, "for"):
		return true
	case g.keyword(i, "in"):
		return false
	}
	return before
}

// escape refuses token i when it is a name, a constant or a variable
// checkEscapes refuses; bound is whether a for loop binds it.
func (g *gemfile) escape(i int, bound bool) error {
	t, s := g.toks[i], g.text(i)
	switch t.kind {
	case kIdent:
		return g.identEscape(t, s)
	case kConst:
		return g.constEscape(i, t, s, bound)
	case kVar:
		if strings.HasPrefix(s, "@@") {
			return refuse(int(t.start), s+" is a class variable of Gem::Specification, inside which RubyGems runs a gemspec")
		}
		return nil
	default:
		return nil
	}
}

// identEscape refuses the name t, s when it is one of escapes, or one of
// definers or return written as a keyword. A return, even in a block of
// the body, returns from Gem::Specification.load, which evaluates the
// file, and the load then stores no specification.
func (g *gemfile) identEscape(t token, s string) error {
	switch {
	case s == "return" && t.flags&fAfterDot == 0:
		return refuse(int(t.start), "return leaves Gem::Specification.load, which runs the file, so RubyGems stores no specification")
	case escapes[s]:
		return refuse(int(t.start), s+" could change what the block sets, which the reader does not follow")
	case definers[s] && t.flags&fAfterDot == 0:
		return refuse(int(t.start), s+" defines or reopens code that could change what the block sets, which the reader does not follow")
	}
	return nil
}

// constEscape refuses the constant t, s at token i when it is one of
// escapeConsts or the file assigns it: with = or an operator assignment,
// as a target of a multiple assignment, or as a name a for loop assigns
// each value (bound).
func (g *gemfile) constEscape(i int, t token, s string, bound bool) error {
	switch {
	case escapeConsts[s]:
		return refuse(int(t.start), s+" could change what the block sets, which the reader does not follow")
	case bound || g.assigned(i) || g.multipleTarget(i):
		return refuse(int(t.start), "the file assigns the constant "+s+"; RubyGems runs a gemspec inside Gem::Specification, so the constant could stand in for one its writers use")
	}
	return nil
}
