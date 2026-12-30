package nix

import "strings"

// The scope check follows Nix 2.36.1's bindVars in nixexpr.cc, which runs
// when Nix parses a file: every variable must be bound by a lambda, a let,
// a rec set or Nix's base environment, or stand inside a with, or Nix
// refuses the whole file, whatever part of it a reader asks for.

// globals are the names Nix 2.36.1's base environment binds, which a
// variable may name anywhere. testdata/oracle/globals.txt holds the names
// that Nix's own parser took, and TestGlobalsAreNixs holds the two
// together.
var globals = map[string]bool{}

// globalNames are the globals, sorted.
var globalNames = []string{
	"__add", "__addDrvOutputDependencies", "__addErrorContext", "__all", "__any", "__appendContext",
	"__attrNames", "__attrValues", "__bitAnd", "__bitOr", "__bitXor", "__catAttrs", "__ceil",
	"__compareVersions", "__concatLists", "__concatMap", "__concatStringsSep", "__convertHash",
	"__currentSystem", "__currentTime", "__deepSeq", "__div", "__elem", "__elemAt", "__fetchurl",
	"__filter", "__filterSource", "__findFile", "__flakeRefToString", "__floor", "__foldl'",
	"__fromJSON", "__functionArgs", "__genList", "__genericClosure", "__getAttr", "__getContext",
	"__getEnv", "__getFlake", "__groupBy", "__hasAttr", "__hasContext", "__hashFile", "__hashString",
	"__head", "__intersectAttrs", "__isAttrs", "__isBool", "__isFloat", "__isFunction", "__isInt",
	"__isList", "__isPath", "__isString", "__langVersion", "__length", "__lessThan", "__listToAttrs",
	"__mapAttrs", "__match", "__mul", "__nixPath", "__nixVersion", "__parseDrvName",
	"__parseFlakeRef", "__partition", "__path", "__pathExists", "__readDir", "__readFile",
	"__readFileType", "__replaceStrings", "__seq", "__sort", "__split", "__splitVersion",
	"__storeDir", "__storePath", "__stringLength", "__sub", "__substring", "__tail", "__toFile",
	"__toJSON", "__toPath", "__toXML", "__trace", "__traceVerbose", "__tryEval", "__typeOf",
	"__unsafeDiscardOutputDependency", "__unsafeDiscardStringContext", "__unsafeGetAttrPos", "__warn",
	"__zipAttrsWith", "abort", "baseNameOf", "break", "builtins", "derivation", "derivationStrict",
	"dirOf", "false", "fetchGit", "fetchMercurial", "fetchTarball", "fromTOML", "import", "isNull",
	"map", "null", "placeholder", "removeAttrs", "scopedImport", "throw", "toString", "true",
}

func init() {
	for _, n := range globalNames {
		globals[n] = true
	}
}

// scope is one level of the static environment: the names it binds, or
// with when it is a with, whose names only evaluation knows.
type scope struct {
	up    *scope
	with  bool
	names map[string]bool
}

// binder walks a file's expression in Nix's scopes, refusing a variable
// nothing binds, and records every name the file binds anywhere.
type binder struct {
	bound map[string]bool
	// home is the offset of the file's first ~ path, or -1: Nix refuses
	// one when it evaluates purely, as it evaluates a flake.
	home int
	// impure is the first variable that only the base environment binds
	// and that pure evaluation leaves unbound, or "": Nix's parser refuses
	// it in a flake.
	impure string
}

// impureGlobals are the globals Nix 2.36.1 leaves out of the base
// environment when it evaluates purely, measured with --option pure-eval
// true: a bare variable naming one is refused at parse in a flake.
var impureGlobals = map[string]bool{"__currentSystem": true, "__currentTime": true}

// lookup refuses the variable name at at when no scope binds it, none is
// a with, and the base environment does not bind it. It records a name
// that only the impure base environment binds.
func (b *binder) lookup(env *scope, name string, at int) error {
	for s := env; s != nil; s = s.up {
		if s.with || s.names[name] {
			return nil
		}
	}
	if !globals[name] {
		return errorAt(at, "the variable %s, which nothing binds, so Nix refuses the file", name)
	}
	if impureGlobals[name] && b.impure == "" {
		b.impure = name
	}
	return nil
}

// enter is a scope below env that binds names, each recorded as bound.
func (b *binder) enter(env *scope, names []string) *scope {
	s := &scope{up: env, names: map[string]bool{}}
	for _, n := range names {
		s.names[n] = true
		b.bound[n] = true
	}
	return s
}

// bind checks the variables of e in env.
func (b *binder) bind(e *node, env *scope) error {
	switch e.kind {
	case nVar:
		return b.lookup(env, e.name, e.lo)
	case nSPath:
		return b.lookup(env, "__findFile", e.lo)
	case nPath:
		b.notePath(e)
		return nil
	case nSet, nLegacyLet:
		return b.bindSet(e.set, env)
	case nLambda:
		return b.bindLambda(e, env)
	case nLet, nWith:
		return b.bindScope(e, env)
	case nString:
		return b.bindParts(e, env)
	default:
	}
	return b.bindKids(e, env)
}

// notePath records the path e when it is the file's first ~ path.
func (b *binder) notePath(e *node) {
	if strings.HasPrefix(e.name, "~") && b.home < 0 {
		b.home = e.lo
	}
}

// bindScope checks a let, whose bindings are bound in them and in its
// body, or a with, whose body stands in its scope.
func (b *binder) bindScope(e *node, env *scope) error {
	if e.kind == nWith {
		if err := b.bind(e.kids[0], env); err != nil {
			return err
		}
		return b.bind(e.kids[1], &scope{up: env, with: true})
	}
	inner := b.enter(env, e.set.names)
	if err := b.bindDefs(e.set, inner, env); err != nil {
		return err
	}
	return b.bind(e.kids[0], inner)
}

// bindParts checks the interpolations of the string e.
func (b *binder) bindParts(e *node, env *scope) error {
	for _, pt := range e.parts {
		if pt.e != nil {
			if err := b.bind(pt.e, env); err != nil {
				return err
			}
		}
	}
	return nil
}

// bindKids checks the variables of e's operands, and of the names of its
// attribute path that it computes.
func (b *binder) bindKids(e *node, env *scope) error {
	for _, k := range e.kids {
		if err := b.bind(k, env); err != nil {
			return err
		}
	}
	for _, n := range e.path {
		if n.e != nil {
			if err := b.bind(n.e, env); err != nil {
				return err
			}
		}
	}
	return nil
}

// bindLambda checks a lambda: its argument and formals are bound in the
// formals' defaults and in its body.
func (b *binder) bindLambda(e *node, env *scope) error {
	var names []string
	if e.name != "" {
		names = append(names, e.name)
	}
	if e.formals != nil {
		for _, f := range e.formals.list {
			names = append(names, f.name)
		}
	}
	inner := b.enter(env, names)
	if e.formals != nil {
		for _, f := range e.formals.list {
			if f.def != nil {
				if err := b.bind(f.def, inner); err != nil {
					return err
				}
			}
		}
	}
	return b.bind(e.kids[0], inner)
}

// bindSet checks a set: a rec set binds its names in its values, its
// dynamic attributes and the sources of its inherit (e); a set that is
// not rec binds none.
func (b *binder) bindSet(s *attrSet, env *scope) error {
	inner := env
	if s.rec {
		inner = b.enter(env, s.names)
	}
	if err := b.bindDefs(s, inner, env); err != nil {
		return err
	}
	for _, d := range s.dynamic {
		if err := b.bind(d.name, inner); err != nil {
			return err
		}
		if err := b.bind(d.value, inner); err != nil {
			return err
		}
	}
	return nil
}

// bindDefs checks the attributes of a set or a let: a value in inner, an
// inherited name in outer, and an inherit's source in inner.
func (b *binder) bindDefs(s *attrSet, inner, outer *scope) error {
	for _, src := range s.inheritFrom {
		if err := b.bind(src, inner); err != nil {
			return err
		}
	}
	for _, n := range s.names {
		switch d := s.defs[n]; d.kind {
		case defPlain:
			if err := b.bind(d.e, inner); err != nil {
				return err
			}
		case defInherited:
			if err := b.bind(d.e, outer); err != nil {
				return err
			}
		default:
		}
	}
	return nil
}
