package nix

import (
	"fmt"
	"regexp"
)

// The flake checks follow readFlake in Nix 2.36.1's flake.cc. Nix reads a
// flake.nix that its parser takes, and then refuses the flake when its
// value is not an attribute set, holds an attribute other than
// description, inputs, outputs and nixConfig, or lacks outputs; when one
// of those is not of its type before Nix forces it, which a value Nix
// computes is not; when an input holds what Nix's input parser refuses
// (flakeref.go); and when locking refuses an input before it fetches
// one: an unknown type, a follows of no input. A flake.nix outside what
// the checks follow gives no literal value, so no value of a flake Nix
// refuses is read as one.

// flakeID is the form Nix's parseFlakeRef takes as a flake's name: an
// argument of outputs other than self names an input by it.
var flakeID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)

// flakeTop are the attributes a flake may hold.
var flakeTop = map[string]bool{"description": true, "inputs": true, "outputs": true, "nixConfig": true}

// flakeWhy is why Nix may refuse the flake whose flake.nix holds e, b
// having bound its variables, or "" when the checks find nothing.
func flakeWhy(e *node, b *binder) string {
	why := flakeShape(e, b)
	if why == "" {
		return ""
	}
	return "Nix may refuse the flake: " + why
}

// flakeShape is why Nix may refuse the flake whose value is e, or "".
func flakeShape(e *node, b *binder) string {
	if why := pureWhy(b); why != "" {
		return why
	}
	if why := topWhy(e); why != "" {
		return why
	}
	s := e.set
	for _, check := range []struct {
		name string
		why  func(*node) string
	}{
		{"description", func(e *node) string { return need(trivialString(e), "description is no string as written") }},
		{"outputs", outputsWhy},
		{"nixConfig", func(e *node) string { return nixConfigWhy(e, b) }},
		{"inputs", func(e *node) string { return inputsWhy(e, b, true, rootInputs(s)) }},
	} {
		d := s.defs[check.name]
		if d == nil {
			continue
		}
		if d.kind != defPlain {
			return check.name + " is inherited, which Nix may not force"
		}
		if why := check.why(d.e); why != "" {
			return why
		}
	}
	return ""
}

// rootInputs are the names of the flake s's inputs, which a follows
// starts from: the attributes of inputs and the arguments of outputs, but
// self. Each is true when the input itself follows another.
func rootInputs(s *attrSet) map[string]bool {
	roots := map[string]bool{}
	for _, n := range outputsArgs(s.defs["outputs"]) {
		roots[n] = false
	}
	if d := s.defs["inputs"]; d != nil && d.kind == defPlain && trivialSet(d.e) {
		for _, n := range d.e.set.names {
			roots[n] = follows(d.e.set.defs[n])
		}
	}
	delete(roots, "self")
	return roots
}

// follows reports whether the input d holds follows.
func follows(d *attrDef) bool {
	return d.kind == defPlain && trivialSet(d.e) && d.e.set.defs["follows"] != nil
}

// outputsArgs are the names of the formal arguments of outputs d.
func outputsArgs(d *attrDef) []string {
	if d == nil || d.kind != defPlain || d.e.kind != nLambda || d.e.formals == nil {
		return nil
	}
	var out []string
	for _, f := range d.e.formals.list {
		out = append(out, f.name)
	}
	return out
}

// pureWhy is why pure evaluation, as Nix evaluates a flake, refuses the
// file whose variables b bound, or "".
func pureWhy(b *binder) string {
	if b.home >= 0 {
		return "a ~ path, which Nix refuses when it evaluates a flake"
	}
	if b.impure != "" {
		return "the variable " + b.impure + ", which Nix leaves unbound when it evaluates a flake"
	}
	return ""
}

// topWhy is why Nix may refuse the flake whose value is e for its shape:
// a set whose names Nix knows, of the attributes a flake holds, with
// outputs among them.
func topWhy(e *node) string {
	if e.kind != nSet {
		return "its value is no attribute set"
	}
	s := e.set
	if len(s.dynamic) > 0 {
		return "it computes the name of an attribute"
	}
	for _, n := range s.names {
		if !flakeTop[n] {
			return fmt.Sprintf("it holds the attribute %s, which a flake may not", quoteName(n))
		}
	}
	return need(s.defs["outputs"] != nil, "it lacks outputs")
}

// need is why when ok is false, else "".
func need(ok bool, why string) string {
	if ok {
		return ""
	}
	return why
}

// trivialString reports whether e is a string Nix holds as written before
// it forces it: no interpolation, and an indented one of one run of text
// at most once its indent is cut.
func trivialString(e *node) bool {
	_, ok := e.literal()
	return e.kind == nString && ok && len(e.parts) <= 1
}

// trivialBool reports whether e is true or false, while the file binds
// neither name.
func trivialBool(e *node, b *binder) bool {
	return e.kind == nVar && (e.name == "true" || e.name == "false") && !b.bound[e.name]
}

// trivialSet reports whether e is an attribute set whose names Nix knows
// before it forces it.
func trivialSet(e *node) bool { return e.kind == nSet && len(e.set.dynamic) == 0 }

// outputsWhy is why Nix may refuse outputs e: it must be a function, and
// each of its formal arguments but self the name of a flake.
func outputsWhy(e *node) string {
	if e.kind != nLambda {
		return "outputs is no function"
	}
	if e.formals == nil {
		return ""
	}
	for _, f := range e.formals.list {
		if f.name != "self" && !flakeID.MatchString(f.name) {
			return fmt.Sprintf("the argument %s of outputs, which names no flake", f.name)
		}
	}
	return ""
}

// nixConfigWhy is why Nix may refuse nixConfig e: each setting must be a
// string, an integer, a boolean or a list of strings as written. A path,
// which Nix copies to the store, is outside what the checks follow.
func nixConfigWhy(e *node, b *binder) string {
	if !trivialSet(e) {
		return "nixConfig is no attribute set of settings as written"
	}
	for _, n := range e.set.names {
		d := e.set.defs[n]
		if d.kind != defPlain || !trivialSetting(d.e, b) {
			return fmt.Sprintf("the setting %s of nixConfig is not written as a string, an integer, a boolean or a list of strings", quoteName(n))
		}
	}
	return ""
}

// trivialSetting reports whether e is a setting nixConfig takes as
// written.
func trivialSetting(e *node, b *binder) bool {
	if e.kind == nList {
		for _, k := range e.kids {
			if !trivialString(k) {
				return false
			}
		}
		return true
	}
	return trivialString(e) || e.kind == nInt || trivialBool(e, b)
}

// inputsWhy is why Nix may refuse inputs e: an attribute set of inputs,
// and self among them only at the top; roots are the flake's inputs.
func inputsWhy(e *node, b *binder, top bool, roots map[string]bool) string {
	if !trivialSet(e) {
		return "inputs is no attribute set of inputs as written"
	}
	for _, n := range e.set.names {
		d := e.set.defs[n]
		if d.kind != defPlain || !trivialSet(d.e) {
			return fmt.Sprintf("the input %s is no attribute set as written", quoteName(n))
		}
		why := inputWhy(d.e.set, b, roots)
		if n == "self" {
			why = need(top, "an input named self below the top")
			why = cond(why, selfWhy(d.e.set, b))
		}
		if why != "" {
			return fmt.Sprintf("the input %s: %s", quoteName(n), why)
		}
	}
	return ""
}

// selfWhy is why Nix may refuse the attributes of the input self: Nix
// takes submodules and lfs alone, which the checks take as booleans.
func selfWhy(s *attrSet, b *binder) string {
	for _, n := range s.names {
		if n != "submodules" && n != "lfs" {
			return fmt.Sprintf("the attribute %s, which Nix does not take for self", quoteName(n))
		}
		if d := s.defs[n]; d.kind != defPlain || !trivialBool(d.e, b) {
			return unchecked(fmt.Sprintf("the attribute %s not written as a boolean", n))
		}
	}
	return ""
}

// inputWhy is why Nix may refuse the input s: url and follows strings,
// flake a boolean, inputs an attribute set of inputs, and any other
// attribute a string, a boolean or an integer, which only an input with
// a type may hold; and its reference as refWhy checks it, roots being the
// flake's inputs.
func inputWhy(s *attrSet, b *binder, roots map[string]bool) string {
	typed := s.defs["type"] != nil
	for _, n := range s.names {
		d := s.defs[n]
		if d.kind != defPlain {
			return fmt.Sprintf("the attribute %s is inherited", quoteName(n))
		}
		if why := inputAttrWhy(n, d.e, b, typed, roots); why != "" {
			return why
		}
	}
	return refWhy(s, b, typed, roots)
}

// refWhy is why Nix may refuse the reference of the input s, typed when it
// names a type: not both a reference and follows, and the one it holds as
// flakeref.go checks it, roots being the flake's inputs.
func refWhy(s *attrSet, b *binder, typed bool, roots map[string]bool) string {
	if s.defs["follows"] != nil && (typed || s.defs["url"] != nil) {
		return "it holds both a reference and follows, which Nix refuses"
	}
	switch {
	case typed:
		return typedWhy(s, b)
	case s.defs["url"] != nil:
		url, _ := s.defs["url"].e.literal()
		return urlWhy(url)
	case s.defs["follows"] != nil:
		follows, _ := s.defs["follows"].e.literal()
		return followsWhy(follows, roots)
	}
	return ""
}

// inputAttrWhy is why Nix may refuse the attribute name of an input, of
// value e; typed says the input names a type.
func inputAttrWhy(name string, e *node, b *binder, typed bool, roots map[string]bool) string {
	switch name {
	case "url", "follows":
		return need(trivialString(e), name+" is no string as written")
	case "flake":
		return need(trivialBool(e, b), "flake is no boolean as written")
	case "inputs":
		return inputsWhy(e, b, false, roots)
	}
	if !typed {
		return fmt.Sprintf("the attribute %s in an input without a type, which Nix refuses", quoteName(name))
	}
	return need(trivialAttr(e, b), fmt.Sprintf("the attribute %s is not written as a string, a boolean or an integer", quoteName(name)))
}

// trivialAttr reports whether e is a string, a boolean or an integer as
// written, as an input's attributes are.
func trivialAttr(e *node, b *binder) bool {
	return trivialString(e) || trivialBool(e, b) || e.kind == nInt
}
