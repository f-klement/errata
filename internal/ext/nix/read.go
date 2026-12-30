package nix

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// reader holds what reading one file needs: the file, the names it binds
// anywhere, the values found so far and how many more fit.
type reader struct {
	f     wire.File
	bound map[string]bool
	out   []wire.Value
	room  int
	// why makes every value of the file not literal, with why as its
	// condition: a flake Nix may refuse.
	why string
}

// read is the values the spec names in f, one of the request's files, in
// the file's order. A file Nix's parser refuses is an error naming the
// file and the line. So is a value past room, the values the request's
// earlier files left of wire.MaxValues.
func (s spec) read(f wire.File, room int) ([]wire.Value, error) {
	if i := bytes.IndexByte(f.Data, 0); i >= 0 {
		return nil, fmt.Errorf("%s:%d: a NUL byte, which ends Nix's input outside a string and which the plugin does not read", f.Path, lineend.Line(f.Data, i))
	}
	root, err := parse(f.Data)
	if err != nil {
		return nil, located(f, err)
	}
	b := &binder{bound: map[string]bool{}, home: -1}
	if err := b.bind(root, nil); err != nil {
		return nil, located(f, err)
	}
	r := &reader{f: f, bound: b.bound, room: room, out: []wire.Value{}}
	isFlake := path.Base(f.Path) == "flake.nix"
	if isFlake {
		r.why = flakeWhy(root, b)
	}
	if s.let {
		err = r.lets(root, s.steps, isFlake)
	} else {
		err = r.spine(root, s.steps, isFlake)
	}
	return r.out, err
}

// located is err with the file and the line of its offset.
func located(f wire.File, err error) error {
	var dup *dupError
	if errors.As(err, &dup) {
		return fmt.Errorf("%s:%d: the attribute %s is already defined at line %d, which Nix refuses", f.Path,
			lineend.Line(f.Data, dup.at), dup.path, lineend.Line(f.Data, dup.prev))
	}
	var at *parseError
	if errors.As(err, &at) {
		return fmt.Errorf("%s:%d: %s", f.Path, lineend.Line(f.Data, at.at), at.msg)
	}
	return fmt.Errorf("%s: %w", f.Path, err)
}

// quoteToken is a token's bytes as a message names them, cut at 40 bytes.
func quoteToken(b []byte) string {
	if len(b) > 40 {
		return strconv.Quote(string(b[:40])) + "..."
	}
	return strconv.Quote(string(b))
}

// spine reads the path steps in the file's value: past the functions,
// lets, withs and asserts that wrap it, a file whose value is a function
// is read as the value its body gives, as a caller that applies it, such
// as callPackage or the NixOS module system, sees it. A flake is never a
// function, so a flake's value is read as written.
func (r *reader) spine(e *node, steps []step, isFlake bool) error {
	u := under{}
	for e.kind == nLambda && !isFlake {
		e = e.kids[0]
		e, u = unwrap(e, u)
	}
	return r.value(e, steps, u)
}

// lets reads the path steps from each let on the way to the file's value
// whose bindings hold the first step.
func (r *reader) lets(e *node, steps []step, isFlake bool) error {
	u := under{}
	for {
		switch e.kind {
		case nLambda:
			if isFlake {
				return nil
			}
		case nLet:
			if err := r.selectIn(e.set, steps, u); err != nil {
				return err
			}
		case nWith:
		case nAssert:
			u = u.taint(underAssert)
		default:
			return nil
		}
		e = e.kids[len(e.kids)-1]
	}
}

// underAssert is why a value under an assert is not literal.
const underAssert = "under an assert, which Nix may fail"

// value reads steps in the value of e, under u.
func (r *reader) value(e *node, steps []step, u under) error {
	e, u = unwrap(e, u)
	switch {
	case len(steps) == 0:
		return r.values(e, u)
	case e.kind == nSet:
		return r.selectIn(e.set, steps, u)
	case r.plain(e):
		return nil
	}
	if len(u.matched) == 0 {
		u.matched = []string{showSteps(steps[:1])}
	}
	return r.add(e, u, false)
}

// unwrap is e past the lets and withs that wrap its value, and past an
// assert, which makes it not literal.
func unwrap(e *node, u under) (*node, under) {
	for {
		switch e.kind {
		case nLet, nWith:
		case nAssert:
			u = u.taint(underAssert)
		default:
			return e, u
		}
		e = e.kids[len(e.kids)-1]
	}
}

// plain reports whether e is a value no path goes into, past which Nix's
// select fails rather than computes: a literal, a string, a number, a
// path, a URI, a list or a function.
func (r *reader) plain(e *node) bool {
	if _, ok := r.literal(e); ok {
		return true
	}
	switch e.kind {
	case nString, nInt, nFloat, nPath, nURI, nList, nLambda:
		return true
	default:
	}
	return false
}

// selectIn reads steps in the attributes of s.
func (r *reader) selectIn(s *attrSet, steps []step, u under) error {
	switch {
	case len(s.dynamic) > 0:
		u = u.taint("in a set that computes the name of an attribute, which may be this one")
	case s.rec && s.defs["__overrides"] != nil:
		u = u.taint("in a rec set with __overrides, which replaces its attributes")
	}
	st := steps[0]
	if st.all {
		for _, n := range s.names {
			if err := r.def(s.defs[n], steps[1:], u.below(n, true)); err != nil {
				return err
			}
		}
		return nil
	}
	if d, ok := s.defs[st.name]; ok {
		return r.def(d, steps[1:], u.below(st.name, false))
	}
	if len(s.dynamic) > 0 {
		return r.add(s.dynamic[0].name, u.below(st.name, false), false)
	}
	return nil
}

// def reads steps in the attribute d of a set, under u.
func (r *reader) def(d *attrDef, steps []step, u under) error {
	if d.kind != defPlain {
		return r.add(&node{kind: nVar, lo: d.at, hi: d.hi}, u, false)
	}
	return r.value(d.e, steps, u)
}

// values are the values of e, which a path ends at: each element of a
// list, or e itself. A set holds no value to compare.
func (r *reader) values(e *node, u under) error {
	switch e.kind {
	case nSet:
		return fmt.Errorf("%s:%d: the path ends at an attribute set, which holds no value to compare; add the name of an attribute, or *",
			r.f.Path, lineend.Line(r.f.Data, e.lo))
	case nList:
		for _, k := range e.kids {
			if err := r.add(k, u, true); err != nil {
				return err
			}
		}
		return nil
	default:
	}
	return r.add(e, u, true)
}

// add adds the value of e: literal when read says the path ends at it, e
// is literal, and nothing gives a reason it is not; else as the file
// writes it, not literal.
func (r *reader) add(e *node, u under, read bool) error {
	if len(r.out) >= r.room {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files", r.f.Path, lineend.Line(r.f.Data, e.lo), wire.MaxValues)
	}
	why := cond(u.why, r.why)
	text, ok := r.literal(e)
	notLiteral := !read || !ok || why != ""
	if notLiteral {
		text = string(r.f.Data[e.lo:e.hi])
	}
	key := u.matched[len(u.matched)-1]
	v := wire.Value{Text: &text, File: r.f.Path, Line: lineend.Line(r.f.Data, e.lo), NotLiteral: notLiteral, Key: &key}
	if c := cond(u.shown, why); c != "" {
		v.Condition = &c
	}
	r.out = append(r.out, v)
	return nil
}

// literal is the text of e when Nix gives it as written, with the line it
// stands on: a string with no interpolation, an indented one with no
// carriage return, an integer, a minus and an integer, and true, false and
// null, while the file binds none of these names. Its text is UTF-8.
func (r *reader) literal(e *node) (string, bool) {
	switch e.kind {
	case nString:
		return stringLiteral(e)
	case nInt:
		return strconv.FormatInt(e.value, 10), true
	case nNeg:
		if k := e.kids[0]; k.kind == nInt && !r.bound["__sub"] {
			return strconv.FormatInt(-k.value, 10), true
		}
	case nVar:
		return e.name, r.constant(e.name)
	default:
	}
	return "", false
}

// stringLiteral is the text of the string e, and whether the kind reads it
// as literal: no interpolation, valid UTF-8, and no CR in an indented one.
func stringLiteral(e *node) (string, bool) {
	text, ok := e.literal()
	return text, ok && utf8.ValidString(text) && (!e.ind || !strings.Contains(text, "\r"))
}

// constant reports whether the variable name is true, false or null,
// which the file does not bind.
func (r *reader) constant(name string) bool {
	return (name == "true" || name == "false" || name == "null") && !r.bound[name]
}

// under is where a value stands: the names its path matched, the path *
// matched shown as a condition, or "", and why it is not literal, or "".
type under struct {
	matched []string
	shown   string
	why     string
}

// below is u past the attribute name, shown when * matched it.
func (u under) below(name string, all bool) under {
	u.matched = append(u.matched[:len(u.matched):len(u.matched)], name)
	if all || u.shown != "" {
		u.shown = showNames(u.matched)
	}
	return u
}

// taint is u with why as a further reason its values are not literal.
func (u under) taint(why string) under {
	u.why = cond(u.why, why)
	return u
}

// cond is the conditions a and b joined, either of which may be empty.
func cond(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}

// showNames is the attribute path of names, as a spec writes it.
func showNames(names []string) string {
	steps := make([]step, len(names))
	for i, n := range names {
		steps[i] = step{name: n}
	}
	return showSteps(steps)
}
