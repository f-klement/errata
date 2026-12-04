package gemspec

import "strconv"

// depCall is a call that adds a dependency: its name, the parts of its
// requirement arguments, whether one is computed, whether the call is held
// by a condition or sits in a block inside the body, and its source.
type depCall struct {
	name     part
	reqs     []part
	computed bool
	guarded  bool
	source   string
}

// dependency reads the requirements of the dependency name: for each call
// that adds it, its requirements as Gem::Requirement stores them, >= 0 for
// none, each its type as the value's condition. A call that a condition
// holds, or with a requirement computed, gives one value marked not
// literal with its source.
func (g *gemfile) dependency(name string) ([]val, error) {
	var out []val
	added := map[string]bool{}
	for _, o := range g.occs {
		if dependencyLists[o.name] {
			return nil, refuse(int(g.toks[o.p].start), g.param+"."+o.name+" reads the dependencies, whose list a file may change without a call the reader reads")
		}
		typ := dependencyAdders[o.name]
		if typ == "" {
			continue
		}
		c, err := g.depCall(o)
		if err != nil || c.name.text != name {
			if err != nil {
				return nil, err
			}
			continue
		}
		vals, err := g.depValues(c, typ, added)
		if err != nil {
			return nil, err
		}
		out = append(out, vals...)
	}
	return out, nil
}

// depValues is the values of the call c of type typ, and refuses a second
// call that always runs and adds the same dependency of the same type,
// which RubyGems' check of a specification refuses too. added holds the
// types already added that way.
func (g *gemfile) depValues(c depCall, typ string, added map[string]bool) ([]val, error) {
	if c.guarded || c.computed {
		return []val{{text: c.source, at: c.name.at, notLiteral: true, cond: typ}}, nil
	}
	if added[typ] {
		return nil, refuse(c.name.at, "the "+typ+" dependency "+strconv.Quote(c.name.text)+" is added twice")
	}
	added[typ] = true
	vals, err := requirements(assigned{shape: stringList, items: c.reqs}, false, c.name.at)
	for i := range vals {
		vals[i].cond = typ
	}
	return vals, err
}

// depCall reads the call o, which adds a dependency, and refuses one inside
// an expression or a string, whose arguments the reader cannot delimit,
// and one whose name is not a string literal, which could be any gem's.
func (g *gemfile) depCall(o occurrence) (depCall, error) {
	at := int(g.toks[o.p].start)
	st := g.statementOf(o.p)
	if g.toks[o.p].level != 0 || !st.head {
		return depCall{}, refuse(at, g.param+"."+o.name+" is called inside an expression, which the reader does not read")
	}
	args, err := g.depArgs(o, st)
	if err != nil {
		return depCall{}, err
	}
	if len(args) == 0 {
		return depCall{}, refuse(at, g.param+"."+o.name+" names no gem")
	}
	name, err := g.gemName(o, args[0])
	if err != nil {
		return depCall{}, err
	}
	reqs, computed := g.requirementArgs(args[1:])
	return depCall{name: name, reqs: reqs, computed: computed, guarded: !st.top, source: g.source(o.p, st.end)}, nil
}

// gemName reads the name of the gem the call o adds, from the tokens of
// its first argument, and refuses one that is not a string literal.
func (g *gemfile) gemName(o occurrence, toks []int) (part, error) {
	name := &cursor{g: g, toks: toks}
	p, ok := name.literal(kString)
	name.freeze()
	if !ok || !name.done() || len(p) != 1 {
		return part{}, refuse(int(g.toks[o.p].start), "the name of the gem "+g.param+"."+o.name+" adds is computed, so it could be any gem's")
	}
	return p[0], nil
}

// requirementArgs reads the requirements of a call that adds a dependency,
// from the tokens of each argument after the name, and whether one is
// computed.
func (g *gemfile) requirementArgs(args [][]int) ([]part, bool) {
	var reqs []part
	computed := false
	for _, a := range args {
		r := &cursor{g: g, toks: a}
		items, ok := r.argument()
		reqs = append(reqs, items...)
		computed = computed || !ok || !r.done()
	}
	return reqs, computed
}

// depArgs is the arguments of the call o, each its tokens: those in parentheses right after the method's name,
// or else those up to the statement's end or its modifier. Something other
// than a modifier after the parentheses could change the list the call
// returns, the specification's dependencies, so it is refused.
func (g *gemfile) depArgs(o occurrence, st statement) ([][]int, error) {
	d := g.depth[o.p]
	n := g.next(o.m)
	if n < 0 || n > st.end {
		return nil, nil
	}
	if g.is(n, kOp, "(") && g.toks[n].flags&fSpace == 0 {
		close := g.closing(n)
		if after := g.next(close); close < st.end && !g.keywordIn(after, modifiers) {
			return nil, refuse(int(g.toks[close].start), "something follows the parentheses of "+g.param+"."+o.name+", which could change the dependencies")
		}
		return g.split(n+1, close-1, d+1), nil
	}
	end := st.end
	if m := g.modOf[o.p]; m >= 0 {
		end = m - 1
	}
	return g.split(n, end, d), nil
}

// split is the tokens of the code from from to to, both included, split
// at the commas at depth d.
func (g *gemfile) split(from, to int, d int32) [][]int {
	var out [][]int
	cur := []int{}
	for _, j := range g.code(from, to) {
		if g.depth[j] == d && g.is(j, kOp, ",") {
			out, cur = append(out, cur), []int{}
			continue
		}
		cur = append(cur, j)
	}
	if len(cur) > 0 || len(out) > 0 {
		out = append(out, cur)
	}
	return out
}
