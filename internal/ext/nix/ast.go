package nix

import "strings"

// nodeKind is the kind of an expression.
type nodeKind int

const (
	nVar nodeKind = iota
	nPos          // __curPos
	nInt
	nFloat
	nString // a "string" or an ''indented string''
	nPath
	nSPath // <nixpkgs>
	nURI
	nSet // { }, rec { }, and the sets an attribute path makes
	nList
	nLambda
	nLet
	nLegacyLet // let { body = ...; }
	nWith
	nAssert
	nIf
	nCall    // a function applied to arguments, and the operators Nix makes calls of
	nSelect  // e.a.b, and e.a.b or default
	nHasAttr // e ? a.b
	nOp      // a binary operator Nix does not make a call of
	nNot
	nNeg // -e, which Nix reads as __sub 0 e
)

// node is an expression: its kind and its bytes in the file, lo to hi.
type node struct {
	kind   nodeKind
	lo, hi int
	// name is a variable's name, or the name a lambda binds its argument
	// to, or "" for none.
	name  string
	value int64 // an integer's value
	// parts are a string's runs of text and its interpolations, in order.
	parts []part
	ind   bool // the string is an indented one
	// concat says Nix builds the string as a concatenation of its parts,
	// not one plain string: a "string" with an interpolation, or an
	// indented string that is not empty, one run of text or one plain
	// string interpolated after its indent is cut. Only a plain string in
	// ${} names an attribute statically.
	concat bool
	kids   []*node
	set    *attrSet
	// formals are a lambda's { a, b ? 1, ... }, nil for x: body.
	formals *formals
	path    []attrName // the attribute path of a select or a ?
}

// part is a run of a string's text, or an interpolation, e.
type part struct {
	text string
	ind  bool // the run is literal text of an indented string
	e    *node
}

// attrName is one name of an attribute path: a static name, or the
// expression e of a dynamic one, at offset lo.
type attrName struct {
	name string
	e    *node
	lo   int
}

// formals are a lambda's formal set.
type formals struct {
	list     []formal
	ellipsis bool
}

// formal is a formal argument and its default, nil for none.
type formal struct {
	name string
	def  *node
	lo   int
}

// defKind is how an attribute was defined.
type defKind int

const (
	defPlain         defKind = iota // name = e;
	defInherited                    // inherit name;
	defInheritedFrom                // inherit (e) name;
)

// attrDef is one attribute of a set: how it was defined, its expression,
// and where its name stands. An inherited attribute's expression is the
// variable it names; one inherited from a source, the source.
type attrDef struct {
	kind defKind
	e    *node
	at   int
	hi   int // where an inherited name ends
}

// dynamicDef is an attribute whose name the set computes.
type dynamicDef struct {
	name, value *node
	at          int
}

// attrSet is the attributes of a set or a let, after Nix's parser merged
// the definitions of one attribute path into one set: in the order they
// were first defined, the dynamic ones, and the sources of inherit (e).
type attrSet struct {
	rec         bool
	names       []string
	defs        map[string]*attrDef
	dynamic     []dynamicDef
	inheritFrom []*node
}

// newAttrSet is an empty set.
func newAttrSet() *attrSet { return &attrSet{defs: map[string]*attrDef{}} }

// isSet reports whether d is a set Nix's parser merges into: one defined
// as an attribute set, never an inherited one.
func (d *attrDef) isSet() bool { return d.kind == defPlain && d.e.kind == nSet }

// add defines the attribute path p of s as e, as Nix's ParserState::addAttr
// does: each name before the last walks into the set an earlier
// definition holds or makes one, and a last name already defined merges
// two attribute sets or is refused. at is where the path stands.
func (s *attrSet) add(p []attrName, e *node, at int) error {
	for i, n := range p[:len(p)-1] {
		nested := &node{kind: nSet, lo: at, hi: at, set: newAttrSet()}
		switch d, ok := s.defs[n.name]; {
		case n.e != nil:
			s.dynamic = append(s.dynamic, dynamicDef{name: n.e, value: nested, at: at})
		case ok && !d.isSet():
			return &dupError{at: at, prev: d.at, path: showPath(p[:i+1])}
		case ok:
			nested = d.e
		default:
			s.define(n.name, &attrDef{kind: defPlain, e: nested, at: at})
		}
		s = nested.set
	}
	last := p[len(p)-1]
	if last.e != nil {
		s.dynamic = append(s.dynamic, dynamicDef{name: last.e, value: e, at: at})
		return nil
	}
	return s.merge(p, last.name, &attrDef{kind: defPlain, e: e, at: at})
}

// merge defines name in s as d, or, when s holds name already and both are
// attribute sets, moves d's attributes into the one s holds, as Nix's
// parser does: the rec of d's set is lost, and the rec of the set s holds
// applies to them. p is the path for a message.
func (s *attrSet) merge(p []attrName, name string, d *attrDef) error {
	old, ok := s.defs[name]
	if !ok {
		s.define(name, d)
		return nil
	}
	if !old.isSet() || !d.isSet() {
		return &dupError{at: d.at, prev: old.at, path: showPath(p)}
	}
	into, from := old.e.set, d.e.set
	for _, n := range from.names {
		if err := into.merge(append(p[:len(p):len(p)], attrName{name: n}), n, from.defs[n]); err != nil {
			return err
		}
	}
	into.dynamic = append(into.dynamic, from.dynamic...)
	into.inheritFrom = append(into.inheritFrom, from.inheritFrom...)
	return nil
}

// define adds the attribute name, not yet defined, as d.
func (s *attrSet) define(name string, d *attrDef) {
	s.names = append(s.names, name)
	s.defs[name] = d
}

// inherit adds the inherited attribute name, refused when s defines it
// already. from is the source of inherit (from) name, nil for inherit name.
func (s *attrSet) inherit(name string, from *node, at, hi int) error {
	if old, ok := s.defs[name]; ok {
		return &dupError{at: at, prev: old.at, path: quoteName(name)}
	}
	if from == nil {
		s.define(name, &attrDef{kind: defInherited, e: &node{kind: nVar, lo: at, hi: hi, name: name}, at: at, hi: hi})
		return nil
	}
	s.define(name, &attrDef{kind: defInheritedFrom, e: from, at: at, hi: hi})
	return nil
}

// dupError is an attribute defined twice, at at and before at prev, which
// Nix's parser refuses.
type dupError struct {
	at, prev int
	path     string
}

func (e *dupError) Error() string {
	return "the attribute " + e.path + " is defined twice, which Nix refuses"
}

// showPath is an attribute path as a message names it.
func showPath(p []attrName) string {
	parts := make([]string, len(p))
	for i, n := range p {
		if n.e != nil {
			parts[i] = "${...}"
			continue
		}
		parts[i] = quoteName(n.name)
	}
	return strings.Join(parts, ".")
}
