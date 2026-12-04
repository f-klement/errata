package gemspec

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// val is a value the reader read: its text, the byte it starts at, and
// whether the file only computes it.
type val struct {
	text       string
	at         int
	notLiteral bool
	cond       string
}

// read reads the values the spec names in f, at most room of them, or
// refuses f, saying where.
func (s spec) read(f wire.File, room int) ([]wire.Value, error) {
	vals, err := s.values(f.Data)
	var r *refusal
	if errors.As(err, &r) {
		return nil, fmt.Errorf("%s:%d: %s", f.Path, lineend.Line(f.Data, r.at), r.msg)
	}
	if len(vals) > room {
		return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files", f.Path, lineend.Line(f.Data, vals[room].at), wire.MaxValues)
	}
	key := s.attribute + s.dependency
	starts := lineend.Starts(f.Data)
	out := make([]wire.Value, 0, len(vals))
	for _, v := range vals {
		line, _ := slices.BinarySearch(starts, v.at+1) // the lines that start at or before v
		w := wire.Value{Text: &v.text, File: f.Path, Line: line, NotLiteral: v.notLiteral, Key: &key}
		if v.cond != "" {
			w.Condition = &v.cond
		}
		out = append(out, w)
	}
	return out, nil
}

// values reads the values the spec names in data.
func (s spec) values(data []byte) ([]val, error) {
	g, err := parse(data)
	if err != nil {
		return nil, err
	}
	if s.dependency != "" {
		return g.dependency(s.dependency)
	}
	return g.attribute(s.attribute)
}

// role is what a call on the block's parameter does to an attribute.
type role uint8

const (
	uses     role = iota // reads it
	assigns              // sets it in a statement of its own that always runs
	modifies             // sets it any other way, or changes it in place
)

// writes are the operators after p.m that set or change the attribute:
// an assignment, which assigns when the statement is one assigns, an
// operator assignment, <<, an index and a comma of a multiple assignment.
var writes = map[string]bool{
	"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "**=": true, "|=": true,
	"&=": true, "^=": true, "<<=": true, ">>=": true, "&&=": true, "||=": true, "<<": true, "[": true, ",": true,
}

// role is what the call o does to its attribute, and the token after the
// method's name, which is the = when it assigns it.
func (g *gemfile) role(o occurrence) (role, int) {
	n := g.next(o.m)
	if n < 0 || g.toks[n].kind != kOp || !writes[g.text(n)] {
		return uses, n
	}
	if g.text(n) == "=" && g.statementOf(o.p).top {
		return assigns, n
	}
	return modifies, n
}

// target is the attribute the call o names, under its own name or a
// singular, and whether its writer wraps the value assigned in a list.
func target(o occurrence) (string, bool) {
	if one, ok := singulars[o.name]; ok {
		return one.plural, one.wraps
	}
	return o.name, false
}

// rhs is the tokens of a value assigned to an attribute, from to to, both
// included, and whether the writer wraps it in a list.
type rhs struct {
	from, to int
	wraps    bool
}

// attribute reads name, an attribute: no value when the file never names
// it; one value marked not literal, with its source, when the block
// changes it any way but an assignment of its own, calls a method of the
// value it never assigns, which may change RubyGems' default in place,
// assigns what the reader does not read, or reads a value that could
// change after it is assigned; and else the values the last assignment
// gives. The
// arguments of Gem::Specification.new assign name and version before the
// block runs.
func (g *gemfile) attribute(name string) ([]val, error) {
	h, err := g.history(name)
	if err != nil {
		return nil, err
	}
	switch {
	case h.changed != nil:
		return g.computed(h.changed, h.last), nil
	case h.last == nil && h.used != nil:
		return g.computed(h.used, nil), nil
	case h.last == nil:
		return nil, nil
	}
	return g.assignment(name, *h.last, h.used != nil)
}

// history is what the file does to an attribute: the last value it
// assigns, and the last call that changes it some other way or uses it.
type history struct {
	last          *rhs
	changed, used *occurrence
}

// history is what the file does to the attribute name, from the arguments
// of Gem::Specification.new through the calls of the block.
func (g *gemfile) history(name string) (history, error) {
	var h history
	if a, ok := g.args[name]; ok {
		h.last = &a
	}
	for i := range g.occs {
		if err := g.record(&h, &g.occs[i], name); err != nil {
			return history{}, err
		}
	}
	return h, nil
}

// record notes in h what the call o does to the attribute name.
func (g *gemfile) record(h *history, o *occurrence, name string) error {
	t, w := target(*o)
	switch {
	case g.handsOut(*o, name):
		h.use(g, o)
		return nil
	case t != name:
		return nil
	}
	switch r, eq := g.role(*o); r {
	case assigns:
		v, err := g.rhsOf(*o, eq, w)
		if err != nil {
			return err
		}
		h.last = &v
	case modifies:
		h.changed = o
	default:
		h.use(g, o)
	}
	return nil
}

// inFiles are the attributes whose strings RubyGems 3.6.7's files reader
// hands out: it returns a new list of @files, @test_files,
// add_bindir(@executables), @extra_rdoc_files and @extensions, the same
// string objects but the executables', which add_bindir builds anew.
var inFiles = map[string]bool{"test_files": true, "extra_rdoc_files": true, "extensions": true}

// handsOut reports whether the call o reads the attribute name's value
// through another reader: a call of files other than its writer, for an
// attribute of inFiles.
func (g *gemfile) handsOut(o occurrence, name string) bool {
	return o.name == "files" && inFiles[name] && !g.is(g.next(o.m), kOp, "=")
}

// use notes the call o as a use of the attribute, unless it is all of a
// #{}, as "#{s.name}" is, which calls to_s on the value and copies what it
// returns: String#to_s returns the string itself, and the to_s of a list
// or a requirement builds a new string, so the value cannot change.
func (h *history) use(g *gemfile, o *occurrence) {
	if !g.alone(*o) {
		h.used = o
	}
}

// alone reports whether the call o is all the code of a #{}: #{ and
// blanks before it, blanks and } after it.
func (g *gemfile) alone(o occurrence) bool {
	if g.toks[o.p].level == 0 {
		return false
	}
	before := bytes.TrimRight(g.data[:g.toks[o.p].start], " \t")
	after := bytes.TrimLeft(g.data[g.toks[o.m].end:], " \t")
	return bytes.HasSuffix(before, []byte("#{")) && bytes.HasPrefix(after, []byte("}"))
}

// rhsOf is the value the call o assigns with the = at eq.
func (g *gemfile) rhsOf(o occurrence, eq int, wraps bool) (rhs, error) {
	end := g.statementOf(o.p).end
	if end <= eq {
		return rhs{}, refuse(int(g.toks[eq].start), "nothing follows "+g.param+"."+o.name+" =")
	}
	return rhs{from: eq + 1, to: end, wraps: wraps}, nil
}

// computed is the one value of an attribute the block changes some way the
// reader does not read: the source of the last assignment's value, or of
// the call changed when there is none.
func (g *gemfile) computed(changed *occurrence, last *rhs) []val {
	if last != nil {
		return []val{g.unread(*last)}
	}
	return []val{{text: g.source(changed.p, g.statementOf(changed.p).end), at: int(g.toks[changed.p].start), notLiteral: true}}
}

// unread is the value v as its source, marked not literal.
func (g *gemfile) unread(v rhs) val {
	return val{text: g.source(v.from, v.to), at: int(g.toks[v.from].start), notLiteral: true}
}

// assignment reads the value v gives the attribute name.
func (g *gemfile) assignment(name string, v rhs, used bool) ([]val, error) {
	a := g.expression(g.code(v.from, v.to))
	set := attributes[name]
	vals, err := convert(set, a, v.wraps, int(g.toks[v.from].start))
	if err != nil || vals == nil || used && mutable(set, a.frozen) {
		return []val{g.unread(v)}, err
	}
	return vals, nil
}

// convert is what the writer set stores for a, as values, or nil for what
// the reader does not read: a computed value, a list where the writer
// keeps one string, a list a singular wraps in a list, a call of
// Gem::Version or Gem::Requirement where the writer takes neither. at is
// where the value starts.
func convert(set setter, a assigned, wraps bool, at int) ([]val, error) {
	switch {
	case a.shape == computed, wraps && a.shape == stringList && set != flatStrings:
		return nil, nil
	case set == toVersion:
		return versions(a)
	case set == toRequirement || set == toRubyRequirement:
		return requirements(a, set == toRubyRequirement, at)
	case a.shape == versionCall || a.shape == requireCall:
		return nil, nil
	}
	return strs(set, a), nil
}

// strs is what a writer other than version= and the requirements' stores
// for a string or a list of them, as values: none for an empty list.
func strs(set setter, a assigned) []val {
	switch {
	case a.shape == oneString && set == summarize:
		return []val{{text: summary(a.items[0].text), at: a.items[0].at}}
	case a.shape == stringList && (set == toS || set == summarize):
		return nil
	}
	out := make([]val, len(a.items))
	for i, p := range a.items {
		out[i] = val{text: p.text, at: p.at}
	}
	return out
}

// versions is the version Gem::Version.create stores for a string, or for
// the string Gem::Version.new is given, and refuses one it would not read.
func versions(a assigned) ([]val, error) {
	if a.shape != oneString && a.shape != versionCall {
		return nil, nil
	}
	p := a.items[0]
	v, ok := version(p.text)
	if !ok {
		return nil, refuse(p.at, "the version "+strconv.Quote(p.text)+" is not one Gem::Version reads")
	}
	return []val{{text: v, at: p.at}}, nil
}

// requirements is the requirements Gem::Requirement.create stores for a's
// strings, each as Requirement#to_s writes it, in order after it drops a
// string that comes twice; >= 0 for none; and refuses one it would not
// read. ruby is required_ruby_version=, whose rewrite of a four part
// version the reader refuses rather than follows.
func requirements(a assigned, ruby bool, at int) ([]val, error) {
	var out []val
	seen := map[string]bool{}
	for _, p := range a.items {
		if seen[p.text] {
			continue
		}
		seen[p.text] = true
		r, ok := requirement(p.text)
		if !ok {
			return nil, refuse(p.at, "the requirement "+strconv.Quote(p.text)+" is not one Gem::Requirement reads")
		}
		if ruby && fourPart(r) {
			return nil, refuse(p.at, "required_ruby_version= rewrites the requirement "+strconv.Quote(p.text)+" of a four part version, which the reader does not follow")
		}
		out = append(out, val{text: r, at: p.at})
	}
	if len(out) == 0 {
		out = []val{{text: ">= 0", at: at}}
	}
	return out, nil
}
