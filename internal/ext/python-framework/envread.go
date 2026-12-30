package pyframework

import (
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/litparse"
)

// envRead is a value the program reads from an environment variable: the
// variable, and the value it takes while the variable is not set, nil when
// the program then stops or reads something errata does not see.
type envRead struct {
	name string
	def  *core.Node
}

// environMethods are the methods of a django-environ Env (0.14.0) that
// return the default they are given unchanged while the variable is not
// set: get_value parses a value only when it differs from the default, or
// when parse_default asks, which none of these does. url, path, db_url,
// cache_url, email_url and search_url parse their default, so a value they
// return is computed.
var environMethods = map[string]bool{"": true, "str": true, "bool": true, "int": true, "float": true,
	"json": true, "list": true, "tuple": true, "dict": true, "bytes": true}

// envOf reports the environment read call c, a literal call whose
// arguments are args, makes in m, if it makes one: os.environ.get and
// os.getenv, or environ.get and getenv where m imports them from os, with
// the variable first and the default second or as default=, None when
// left out; and a django-environ Env m binds at its top, called or through
// one of environMethods, with the variable first and the default as
// default=. A call with any other argument is no read errata follows.
func envOf(m *module, c litparse.Call, args *core.Node) (envRead, bool) {
	callee := strings.Join(strings.Fields(c.Callee), "")
	if callee == "os.environ.get" || callee == "os.getenv" ||
		callee == "environ.get" && m.fromOS["environ"] || callee == "getenv" && m.fromOS["getenv"] {
		return osRead(args)
	}
	inst, method, _ := strings.Cut(callee, ".")
	if _, ok := m.environs[inst]; ok && environMethods[method] {
		return environRead(args)
	}
	return envRead{}, false
}

// osRead reads the arguments of os.environ.get or os.getenv: the variable,
// and the default, positional or default=, None when left out.
func osRead(args *core.Node) (envRead, bool) {
	name, ok := variable(args)
	if !ok {
		return envRead{}, false
	}
	def, hasPos := args.Field["1"]
	kw, hasKw := args.Field["default"]
	if !osArity(len(args.Keys), hasPos, hasKw) {
		return envRead{}, false
	}
	if hasKw {
		def = kw
	} else if !hasPos {
		def = &core.Node{Shape: core.Scalar, Type: core.TypeNull, Text: "None", Line: args.Line}
	}
	return envRead{name: name, def: def}, true
}

// osArity reports whether a call of os.environ.get or os.getenv with n
// arguments, a second positional one or not and default= or not, is one
// errata reads: the variable, and at most one default.
func osArity(n int, hasPos, hasKw bool) bool {
	return n <= 2 && (!hasPos || !hasKw) && (n < 2 || hasPos || hasKw)
}

// environRead reads the arguments of a django-environ read: the
// variable, and default=. Without a default the read
// stops the program while the variable is not set, unless the Env's
// scheme gives one, so the default is nil. A default string that starts
// with $ names another variable django-environ reads in its place, so it
// is computed.
func environRead(args *core.Node) (envRead, bool) {
	name, ok := variable(args)
	if !ok {
		return envRead{}, false
	}
	def, hasKw := args.Field["default"]
	switch {
	case len(args.Keys) > 2 || len(args.Keys) == 2 && !hasKw:
		return envRead{}, false
	case !hasKw:
		return envRead{name: name}, true
	case def.Shape == core.Scalar && def.Type == core.TypeString && strings.HasPrefix(def.Text, "$"):
		return envRead{name: name}, true
	}
	return envRead{name: name, def: def}, true
}

// variable is the variable a read names first, a literal string.
func variable(args *core.Node) (string, bool) {
	v, ok := args.Field["0"]
	if !ok || v.Shape != core.Scalar || v.NotLiteral || v.Type != core.TypeString || v.Text == "" {
		return "", false
	}
	return v.Text, true
}

// unset and set are the two readings of an environment read: the value
// while the variable is not set, and while it is, which is not literal.
const (
	unset = iota
	set
)

// resolved is n, a node of b's parse, with each call in it put in place
// for the reading: an environment read by its default while the variable
// is unset, or by a value not literal naming the read while it is set,
// each read also noted in reads by the text of its call; and every other
// call by a value not literal, its text the call's, since errata does not
// run it.
func resolved(b binding, n *core.Node, reading int, reads map[string]envRead) *core.Node {
	if c, ok := b.tree.Called(n); ok {
		return resolvedCall(b, c, n, reading, reads)
	}
	if len(n.Vals) == 0 && len(n.Items) == 0 {
		return n
	}
	out := *n
	if n.Shape == core.Mapping {
		out.Vals = make([]*core.Node, len(n.Vals))
		out.Field = make(map[string]*core.Node, len(n.Keys))
		for i, k := range n.Keys {
			out.Vals[i] = resolved(b, n.Vals[i], reading, reads)
			out.Field[k] = out.Vals[i]
		}
	}
	if n.Shape == core.Sequence {
		out.Items = make([]*core.Node, len(n.Items))
		for i, it := range n.Items {
			out.Items[i] = resolved(b, it, reading, reads)
		}
	}
	return &out
}

// resolvedCall is the call c, node n of b's parse, put in place for the
// reading, as resolved puts it.
func resolvedCall(b binding, c litparse.Call, n *core.Node, reading int, reads map[string]envRead) *core.Node {
	r, isEnv := envOf(b.mod, c, n)
	if !isEnv {
		return computed(c.Text, n.Line)
	}
	reads[c.Text] = r
	if reading == unset && r.def != nil {
		return resolved(b, r.def, reading, reads)
	}
	return computed(c.Text, n.Line)
}

// computed is a value not literal whose text the file wrote at line.
func computed(text string, line int) *core.Node {
	return &core.Node{Shape: core.Scalar, Type: core.TypeString, NotLiteral: true, Text: strings.Join(strings.Fields(text), " "), Line: line}
}
