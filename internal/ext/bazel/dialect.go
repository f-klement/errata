package bazel

import (
	"fmt"
	"strings"

	"github.com/bazel-contrib/buildtools/v10/build"
)

// refusal is the first thing in a file that Bazel refuses: the byte it
// is at and what Bazel says of it.
type refusal struct {
	at  int
	why string
}

// checker holds a parsed file to what Bazel accepts of it, where
// buildtools, a formatter's parser, reads more: names outside ASCII or
// that Bazel keeps as keywords, string escapes and numbers Bazel's lexer
// refuses, arguments out of the order Bazel's resolver requires or passed
// twice, comparisons chained without parentheses, set literals and type
// syntax; and in the restricted files, BUILD, WORKSPACE, MODULE.bazel and
// REPO.bazel, what DotBazelFileSyntaxChecker refuses: def, lambda, for and
// if statements, *args and **kwargs, and load where the file may not
// load. In a .bzl file an if or a for is refused at the top. It also
// notes the names True, False and None where the file binds them, which
// then mean what the file binds.
type checker struct {
	kind    build.FileType
	first   *refusal
	rebinds map[string]bool
	// includes are the include() calls, and the other uses of the name
	// include, that Bazel refuses, or that its releases read apart, unless
	// the file binds the name; each with what the error says of it.
	includes []refusedInclude
}

// refusedInclude is a use of include the checker refuses once the walk
// is done, and why.
type refusedInclude struct {
	at  build.Expr
	why string
}

// What the error says of an include: one Bazel refuses, and one that
// passes dev_dependency, which Bazel 9.3.3 reads and 8.9.0 refuses.
const (
	includeRefused = `Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as "//deps:go.MODULE.bazel", and nothing else`
	includeDiffers = `Bazel releases differ on the include: 9.3.3 reads an include() that passes dev_dependency and 8.9.0 refuses it, so the value is unknown`
)

// check is the first refusal in f, of kind kind, or nil when there is
// none, and the constant names f binds.
func check(f *build.File) (*refusal, map[string]bool) {
	c := &checker{kind: f.Type, rebinds: map[string]bool{}}
	build.Walk(f, c.node)
	if !c.rebinds["include"] {
		for _, x := range c.includes {
			c.refuse(x.at, "%s", x.why)
		}
	}
	return c.first, c.rebinds
}

// refuse records why Bazel refuses the file at byte at, unless an earlier
// node was refused.
func (c *checker) refuse(at build.Expr, format string, args ...any) {
	if c.first == nil {
		start, _ := at.Span()
		c.first = &refusal{at: start.Byte, why: fmt.Sprintf(format, args...)}
	}
}

// restricted reports whether the file is one of Bazel's restricted
// files, which define no function and take no control flow.
func (c *checker) restricted() bool { return c.kind != build.TypeBzl }

// mayLoad reports whether the file may load a .bzl: a BUILD or a
// WORKSPACE file may, a MODULE.bazel, a REPO.bazel or a VENDOR.bazel may not.
func (c *checker) mayLoad() bool {
	return c.kind == build.TypeBuild || c.kind == build.TypeWorkspace || c.kind == build.TypeBzl
}

// where names the kind of file as Bazel's messages do.
func (c *checker) where() string {
	return map[build.FileType]string{
		build.TypeBuild: "BUILD files", build.TypeWorkspace: "WORKSPACE files", build.TypeModule: "MODULE.bazel files",
		build.TypeRepo: "REPO.bazel files", build.TypeVendor: "VENDOR.bazel files", build.TypeBzl: ".bzl files",
	}[c.kind]
}

// node checks x, whose ancestors are stk, outermost first.
func (c *checker) node(x build.Expr, stk []build.Expr) {
	switch x := x.(type) {
	case *build.Ident:
		c.name(x, x.Name)
		c.binding(x, stk)
		c.includeName(x, stk)
	case *build.DotExpr:
		c.name(x, x.Name)
	case *build.StringExpr, *build.LiteralExpr:
		c.token(x)
	case *build.CallExpr:
		c.arguments(x)
		c.include(x, topLevel(stk))
	case *build.BinaryExpr:
		c.comparison(x)
	case *build.SetExpr, *build.TypedIdent, *build.TypeAppExpr, *build.EllipsisExpr, *build.TypeAliasStmt:
		c.refuse(x, "Bazel refuses a set literal and type syntax, which Starlark reads only under a flag")
	default:
		c.statement(x, len(stk) == 1)
	}
}

// topLevel reports whether an expression whose ancestors are stk is a
// statement of the file, or one in parentheses alone, which Bazel's
// parser does not keep.
func topLevel(stk []build.Expr) bool {
	for _, x := range stk[1:] {
		if _, ok := x.(*build.ParenExpr); !ok {
			return false
		}
	}
	return len(stk) > 0
}

// token refuses a string or a number Bazel's lexer refuses.
func (c *checker) token(x build.Expr) {
	switch x := x.(type) {
	case *build.StringExpr:
		if _, _, err := stringValue(x.Token); err != nil {
			c.refuse(x, "Bazel refuses the string %s: %v", x.Token, err)
		}
	case *build.LiteralExpr:
		if _, _, err := numberValue(x.Token); err != nil {
			c.refuse(x, "Bazel refuses the number %v", err)
		}
	}
}

// name refuses a name outside ASCII, or one Bazel keeps as a keyword.
func (c *checker) name(x build.Expr, name string) {
	if !isIdent(name) {
		c.refuse(x, "Bazel refuses the name %q: a name is ASCII letters, digits and _, and none of Starlark's keywords", name)
	}
}

// statement refuses what the file's kind may not hold: in a restricted
// file a def, a lambda, a for or an if, and a load where it may not load;
// in a .bzl file a for or an if at the top.
func (c *checker) statement(x build.Expr, top bool) {
	c.defines(x)
	switch x.(type) {
	case *build.DefStmt, *build.LambdaExpr:
		if c.restricted() {
			c.refuse(x, "Bazel refuses the file: functions may not be defined in %s", c.where())
		}
	case *build.ForStmt, *build.IfStmt:
		if c.restricted() || top {
			c.refuse(x, "Bazel refuses the file: for and if statements are not allowed in %s, nor at the top of a .bzl file", c.where())
		}
	case *build.LoadStmt:
		if !c.mayLoad() {
			c.refuse(x, "Bazel refuses the file: load statements may not be used in %s", c.where())
		}
	}
}

// defines notes a def that binds one of constants.
func (c *checker) defines(x build.Expr) {
	if d, ok := x.(*build.DefStmt); ok && constants[d.Name] {
		c.rebinds[d.Name] = true
	}
}

// comparisons are the operators Starlark does not chain: a < b < c is
// refused, (a < b) < c is not.
var comparisons = map[string]bool{
	"==": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true, "in": true, "not in": true,
}

// comparison refuses a comparison whose operand is a comparison written
// without parentheses, and is and is not, which Starlark does not have.
func (c *checker) comparison(x *build.BinaryExpr) {
	if x.Op == "is" || x.Op == "is not" {
		c.refuse(x, "Bazel refuses the operator %s, which Starlark does not have", x.Op)
		return
	}
	if !comparisons[x.Op] {
		return
	}
	for _, operand := range []build.Expr{x.X, x.Y} {
		if o, ok := operand.(*build.BinaryExpr); ok && comparisons[o.Op] {
			c.refuse(x, "Bazel refuses the file: operator %s is not associative with operator %s; use parentheses", x.Op, o.Op)
		}
	}
}

// The parts of a call, in the order Bazel's resolver requires them.
const (
	positional = iota
	keyword
	star
	starStar
)

// arguments refuses a call whose arguments Bazel refuses: out of the
// order positional, keywords, *args, **kwargs, with a keyword twice, a
// keyword that is no name, or a *args or **kwargs twice; and in a
// restricted file any *args, and a **kwargs but one of a dict literal in
// a MODULE.bazel.
func (c *checker) arguments(x *build.CallExpr) {
	last := positional
	seen := map[string]bool{}
	for _, arg := range x.List {
		part := partOf(arg)
		if part < last || part == last && (part == star || part == starStar) {
			c.refuse(arg, "Bazel refuses the call: its arguments are positional ones, then keywords, then *args, then **kwargs, each of the two once")
		}
		last = part
		c.restrictedStar(arg, part)
		c.named(arg, seen)
	}
}

// include refuses, in a MODULE.bazel or a segment it includes, an
// include() that is not a call statement at the top of the file passing
// one label of this repository that starts with //, as Bazel's
// CompiledModuleFile does: it refuses a label such as :a.MODULE.bazel or
// one includable refuses, and an include whose result is used. An
// include that passes dev_dependency besides, which Bazel 9.3.3 reads and
// 8.9.0 refuses, makes the value unknown. Each is noted, and refused once
// the walk is done unless the file binds the name include, which then
// calls what it binds.
func (c *checker) include(x *build.CallExpr, top bool) {
	if id, ok := x.X.(*build.Ident); !ok || id.Name != "include" || c.kind != build.TypeModule {
		return
	}
	args, dev := withoutDev(x.List)
	if label, known, ok := includeLabel(args); !top || !ok || known && !includable(label) {
		c.includes = append(c.includes, refusedInclude{x, includeRefused})
	} else if dev {
		c.includes = append(c.includes, refusedInclude{x, includeDiffers})
	}
}

// withoutDev is args, an include's arguments, without a dev_dependency
// keyword after the one positional argument, and whether it was there.
func withoutDev(args []build.Expr) ([]build.Expr, bool) {
	if len(args) != 2 {
		return args, false
	}
	if a, ok := args[1].(*build.AssignExpr); ok && a.Op == "=" {
		if id, ok := a.LHS.(*build.Ident); ok && id.Name == "dev_dependency" {
			return args[:1], true
		}
	}
	return args, false
}

// includable reports whether Bazel 9.3.3 and 8.9.0 include the file the
// label names: it starts with //, its package holds no empty segment and
// none of dots alone, its name no empty, . or .. segment, and the name
// ends in .MODULE.bazel. //pkg names pkg/pkg's last element, as labelPath
// reads it.
func includable(label string) bool {
	rest, ok := strings.CutPrefix(label, "//")
	pkg, name, colon := strings.Cut(rest, ":")
	if !colon {
		name = pkg[strings.LastIndex(pkg, "/")+1:]
	}
	return ok && targetName(name) && packageName(pkg) && strings.HasSuffix(name, ".MODULE.bazel")
}

// targetName reports whether Bazel takes name as a target's name: no
// segment of it empty, . or ..
func targetName(name string) bool {
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// packageName reports whether Bazel takes pkg as a package's name: the
// root's, or one whose segments are neither empty nor dots alone.
func packageName(pkg string) bool {
	for _, seg := range strings.Split(pkg, "/") {
		if pkg != "" && strings.Trim(seg, ".") == "" {
			return false
		}
	}
	return true
}

// includeName notes, in a MODULE.bazel or a segment, the name include
// used other than as the name a call calls or a keyword argument's name:
// Bazel refuses it, "the include directive MUST be called directly at the
// top-level", unless the file binds the name at its top, a comprehension's
// variable among the uses it refuses.
func (c *checker) includeName(id *build.Ident, stk []build.Expr) {
	if id.Name != "include" || c.kind != build.TypeModule || len(stk) == 0 {
		return
	}
	if p, ok := stk[len(stk)-1].(*build.CallExpr); ok && p.X == id || keywordName(id, stk) {
		return
	}
	c.includes = append(c.includes, refusedInclude{id, includeRefused})
}

// keywordName reports whether id, whose ancestors are stk, is the name
// of a keyword argument, which binds nothing.
func keywordName(id *build.Ident, stk []build.Expr) bool {
	if len(stk) < 2 {
		return false
	}
	a, assign := stk[len(stk)-1].(*build.AssignExpr)
	_, call := stk[len(stk)-2].(*build.CallExpr)
	return assign && call && a.LHS == id
}

// includeLabel is the label args, an include's arguments, pass: ok when
// they are one positional argument, and known when it is a string, or
// strings joined with +, which the file writes out, and not a value it
// computes otherwise.
func includeLabel(args []build.Expr) (label string, known, ok bool) {
	if len(args) != 1 || partOf(args[0]) != positional {
		return "", false, false
	}
	label, known = joined(args[0])
	return label, known, true
}

// joined is the text of e when it is a string literal, or string
// literals joined with +, and whether it is.
func joined(e build.Expr) (string, bool) {
	switch e := e.(type) {
	case *build.StringExpr:
		return e.Value, true
	case *build.BinaryExpr:
		l, lok := joined(e.X)
		r, rok := joined(e.Y)
		return l + r, lok && rok && e.Op == "+"
	case *build.ParenExpr:
		return joined(e.X)
	}
	return "", false
}

// named checks the names arg passes: a keyword's, or the string keys
// of a **kwargs of a dict literal.
func (c *checker) named(arg build.Expr, seen map[string]bool) {
	switch a := arg.(type) {
	case *build.AssignExpr:
		c.keyword(a, seen)
	case *build.UnaryExpr:
		if d, ok := a.X.(*build.DictExpr); ok && a.Op == "**" {
			c.spread(d, seen)
		}
	}
}

// spread refuses a string key of a **kwargs dict literal that the call
// already passes as a keyword, as Bazel does when it calls.
func (c *checker) spread(d *build.DictExpr, seen map[string]bool) {
	for _, kv := range d.List {
		if s, ok := kv.Key.(*build.StringExpr); ok && seen[s.Value] {
			c.refuse(kv, "Bazel refuses the call: got multiple values for argument '%s'", s.Value)
		}
	}
}

// keyword refuses a keyword argument that is no name, or that the call
// passes twice, and notes it in seen.
func (c *checker) keyword(a *build.AssignExpr, seen map[string]bool) {
	id, ok := a.LHS.(*build.Ident)
	switch {
	case !ok || a.Op != "=":
		c.refuse(a, "Bazel refuses the call: a keyword argument has the form name=expr")
	case seen[id.Name]:
		c.refuse(a, "Bazel refuses the call: duplicate keyword argument: %s", id.Name)
	default:
		seen[id.Name] = true
	}
}

// restrictedStar refuses a *args or a **kwargs a restricted file may not
// pass.
func (c *checker) restrictedStar(arg build.Expr, part int) {
	switch {
	case !c.restricted() || part == positional || part == keyword:
	case part == starStar && c.kind == build.TypeModule && isDict(arg):
	default:
		c.refuse(arg, "Bazel refuses the call: *args and **kwargs arguments are not allowed in %s, but for a **kwargs of a dict literal in a MODULE.bazel", c.where())
	}
}

// isDict reports whether arg, a **kwargs, unpacks a dict literal.
func isDict(arg build.Expr) bool {
	_, ok := arg.(*build.UnaryExpr).X.(*build.DictExpr)
	return ok
}

// partOf is which part of a call's arguments arg is.
func partOf(arg build.Expr) int {
	switch a := arg.(type) {
	case *build.AssignExpr:
		return keyword
	case *build.UnaryExpr:
		switch a.Op {
		case "*":
			return star
		case "**":
			return starStar
		}
	}
	return positional
}

// constants are the names Bazel holds a constant under, which a file may
// still bind to something else.
var constants = map[string]bool{"True": true, "False": true, "None": true}

// binding notes the name of id, one of constants, when the file binds it
// there: as the target of an assignment or a for, a load's name, a def's
// or a lambda's name or parameter. A target in a tuple, a list or
// parentheses binds too.
func (c *checker) binding(id *build.Ident, stk []build.Expr) {
	parent, child := target(id, stk)
	if _, local := parent.(*build.ForClause); local && id.Name == "include" || keywordName(id, stk) {
		return // a comprehension's include Bazel refuses, as includeName notes
	}
	if (constants[id.Name] || id.Name == "include") && binds(parent, child) {
		c.rebinds[id.Name] = true
	}
}

// target is the nearest ancestor of id in stk that is not a tuple, a
// list or parentheses, and that ancestor's child holding id.
func target(id *build.Ident, stk []build.Expr) (build.Expr, build.Expr) {
	var child build.Expr = id
	for i := len(stk) - 1; i >= 0; i-- {
		switch stk[i].(type) {
		case *build.TupleExpr, *build.ListExpr, *build.ParenExpr:
			child = stk[i]
			continue
		}
		return stk[i], child
	}
	return nil, child
}

// binds reports whether parent binds the names in its child: as the
// target of an assignment or a for, or as a load's, a def's or a
// lambda's name or parameter.
func binds(parent, child build.Expr) bool {
	switch p := parent.(type) {
	case *build.AssignExpr:
		return p.LHS == child
	case *build.ForStmt:
		return p.Vars == child
	case *build.ForClause:
		return p.Vars == child
	case *build.LoadStmt, *build.DefStmt, *build.LambdaExpr, *build.Function:
		return true
	}
	return false
}

// kindOf is the kind of Bazel file name names, as buildtools tells them
// apart, and false for a name that is none of them.
func kindOf(name string) (build.FileType, bool) {
	f, err := build.Parse(name, nil)
	if err != nil || f.Type == build.TypeDefault {
		return build.TypeDefault, false
	}
	return f.Type, true
}

// kindsText names the files the kind reads, for a message.
var kindsText = strings.Join([]string{
	"BUILD, BUILD.bazel and a name like x.BUILD or BUILD.x", "WORKSPACE and WORKSPACE.bazel",
	"MODULE.bazel and x.MODULE.bazel", "REPO.bazel", "VENDOR.bazel", "a .bzl file",
}, "; ")
