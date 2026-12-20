package taskrunner

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// ninjaVar reads the variable name, at the top or with in for an edge.
func ninjaVar(name, in string) string {
	if in == "" {
		return `{"format":"ninja","var":"` + name + `"}`
	}
	return `{"format":"ninja","var":"` + name + `","in":"` + in + `"}`
}

// A top binding's value is the last one ninja reads, its escapes read and
// its blanks at the end kept, at its line; one that names a variable is
// the text the file wrote, not literal. Planted breaks: dollar reading $:
// as $; parseTopLet keeping the first binding; readEvalString dropping
// the blanks at the end of a value.
func TestNinjaReadsATopBinding(t *testing.T) {
	for text, want := range map[string]string{
		"v = 1\nv = 2\n":         "build.ninja:2=2",
		"v = a$ b$:c$$d\n":       "build.ninja:1=a b:c$d",
		"v = trail  \n":          "build.ninja:1=trail  ",
		"v =   lead\n":           "build.ninja:1=lead",
		"v = multi$\n    line\n": "build.ninja:1=multiline",
		"v =\n":                  "build.ninja:1=",
		"v = p|q c:d #x\n":       "build.ninja:1=p|q c:d #x",
		"x = 1\nv = $x\n":        "build.ninja:2=$x (not literal)",
		"x = 1\nv = ${x}.o\n":    "build.ninja:2=${x}.o (not literal)",
		"# c\n  # i\nv = 1\r\n":  "build.ninja:3=1",
	} {
		expectCells(t, ninjaVar("v", ""), want, accepttest.File("build.ninja", text))
	}
	expectCells(t, ninjaVar("w", ""), "no value: nothing in build.ninja sets the variable w", accepttest.File("build.ninja", "v = 1\n"))
}

// An edge's view of a variable is its own binding, then its rule's, then
// the binding in force in its scope once ninja has read every file, which
// a binding after the edge sets; its outputs are read with its own
// bindings. Planted breaks: readNinja looking the scope up before the
// edge's own bindings; parseEdge evaluating its outputs without its own
// bindings.
func TestNinjaReadsAnEdgesView(t *testing.T) {
	src := "rule cc\n  command = cc $in\n  description = CC\nx = 1\nbuild out/a.o: cc a.c\n  x = edge\nbuild b.o: cc b.c\nx = 2\nbuild $x.o: cc c.c\n  x = own\n"
	for spec, want := range map[string]string{
		ninjaVar("x", "out/a.o"):       "build.ninja:6=edge",
		ninjaVar("x", "./out//a.o"):    "build.ninja:6=edge",
		ninjaVar("x", "b.o"):           "build.ninja:8=2",
		ninjaVar("description", "b.o"): "build.ninja:3=CC",
		ninjaVar("command", "b.o"):     "build.ninja:2=cc $in (not literal)",
		ninjaVar("x", "own.o"):         "build.ninja:10=own",
		ninjaVar("x", "2.o"):           "error: no build edge of the files has the output \"2.o\"",
	} {
		expectCells(t, spec, want, accepttest.File("build.ninja", src))
	}
}

// include reads a file into the scope it stands in and subninja into a
// scope of its own below it, each from the root file's directory, as
// ninja opens a path from where it runs. Planted break: parseInclude
// opening a subninja in the scope it stands in.
func TestNinjaIncludesAndSubninjas(t *testing.T) {
	root := accepttest.File("b/build.ninja", "x = 1\ninclude rules.ninja\nsubninja sub/sub.ninja\n")
	rules := accepttest.File("b/rules.ninja", "rule cc\n  command = cc\nx = inc\n")
	sub := accepttest.File("b/sub/sub.ninja", "x = sub\nbuild s.o: cc\n")
	ctx := `,"context":["b/rules.ninja","b/sub/sub.ninja"]}`
	expectCells(t, `{"format":"ninja","var":"x"`+ctx, "b/rules.ninja:3=inc", root, rules, sub)
	expectCells(t, `{"format":"ninja","var":"x","in":"s.o"`+ctx, "b/sub/sub.ninja:1=sub", root, rules, sub)
	expectCells(t, ninjaVar("x", ""), "error: b/build.ninja:2: it reads b/rules.ninja, which the entry does not send", root)
	expectCells(t, ninjaVar("x", ""), "error: the file includes itself", accepttest.File("build.ninja", "include build.ninja\n"))
}

// A file ninja refuses makes the rule unknown, naming the line, and so does
// a rule binding that names itself, which ninja stops on when it builds
// the edge. Planted breaks: parseEdge passing an unknown rule; parseRule
// passing a binding no rule takes; checkVersion passing 1.14; ruleCycle
// passing a name already in the chain.
func TestNinjaRefusesWhatNinjaRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"build a: nope\n":                                    "build.ninja:1: ninja refuses the file: unknown build rule 'nope'",
		"rule cc\n  foo = x\n":                               "unexpected variable 'foo'",
		"rule cc\n  description = x\n":                       "expected 'command =' line",
		"rule cc\n  command = x\nbuild a: cc\nbuild a: cc\n": "multiple rules generate a",
		"rule cc\n  command = x\nbuild a: cc\n  pool = p\n":  "unknown pool name 'p'",
		"ninja_required_version = 1.14\n":                    "requires ninja 1.14",
		"v = bad$!\n":                                        "bad $-escape",
		"v = bad$\n":                                         "unexpected EOF",
		"v = 1\n# no newline":                                "lexing error",
		"  v = 1\n":                                          "unexpected token",
		"default nope\n":                                     "unknown target 'nope'",
		"pool p\n  depth = -1\n":                             "invalid pool depth",
	} {
		expectCells(t, ninjaVar("v", ""), "error: "+want, accepttest.File("build.ninja", text))
	}
	expectCells(t, ninjaVar("v", ""), "no value: ", accepttest.File("build.ninja", "ninja_required_version = 1.13.9\nninja_required_version = 0.9\n"))
	cycle := "rule cc\n  command = cc\n  description = $depfile\n  depfile = x$description\nbuild a: cc\n"
	expectCells(t, ninjaVar("description", "a"), "error: cycle in rule variables: description -> depfile -> description", accepttest.File("build.ninja", cycle))
	expectCells(t, ninjaVar("description", "a"), "build.ninja:3=$depfile (not literal)", accepttest.File("build.ninja", cycle+"  depfile = y\n"))
	chain := "rule cc\n  command = cc\n  description = $depfile\n  depfile = $out.d\nbuild a: cc\n"
	expectCells(t, ninjaVar("description", "a"), "build.ninja:3=$depfile (not literal)", accepttest.File("build.ninja", chain))
}

// canonicalizePath is ninja's CanonicalizePath. Planted break: a .. taken
// back over a .. kept at the start.
func TestCanonicalizePathIsNinjas(t *testing.T) {
	for in, want := range map[string]string{
		"./out//a.o": "out/a.o", "a/../b": "b", "a/..": ".", "../a": "../a", "../../a/../b": "../../b",
		"a/../../b": "../b", "a/../../../b": "../../b", "/x/../y": "/y", "/": "/", "/..": "/..", "a/./b/.": "a/b", "a/": "a",
	} {
		if got := canonicalizePath(in); got != want {
			t.Errorf("canonicalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// default names targets an edge builds, and ninja refuses one that names
// none, an empty path or a target no edge or input names. Planted break:
// parseDefault taking an unknown target.
func TestNinjaRefusesADefaultNinjaRefuses(t *testing.T) {
	head := "rule cc\n  command = cc\nbuild a b: cc c\ne =\n"
	for line, want := range map[string]string{
		"default a b c\n":    "no value: ",
		"default ./a\n":      "no value: ",
		"default\n":          "error: expected target name",
		"default $e\n":       "error: empty path",
		"default a nope\n":   "error: unknown target 'nope'",
		"default a $\n  b\n": "no value: ",
		"default a\nbad":     "error: ",
	} {
		expectCells(t, ninjaVar("v", ""), want, accepttest.File("build.ninja", head+line))
	}
}

// An edge with no bindings of its own has its scope as its environment,
// so a binding of the scope's own beats the rule's; a binding of a scope
// above it does not. The shapes are the review's probes n1, n2 and n4,
// each answered by ninja -t commands. Planted break: env taking the
// edge's own bindings alone.
func TestNinjaAnEdgeWithNoBindingsSeesItsScopeFirst(t *testing.T) {
	rule := "rule cc\n  command = @$description@\n  description = from-rule\n"
	// n1: the top binds description, and so does the rule.
	expectCells(t, ninjaVar("description", "out.o"), "build.ninja:1=top",
		accepttest.File("build.ninja", "description = top\n"+rule+"build out.o: cc\n"))
	// An edge with a binding of its own has its scope after the rule.
	expectCells(t, ninjaVar("description", "out.o"), "build.ninja:4=from-rule",
		accepttest.File("build.ninja", "description = top\n"+rule+"build out.o: cc\n  x = 1\n"))
	// n2: the edge stands in a subninja that binds description.
	expectCells(t, `{"format":"ninja","var":"description","in":"out.o","context":["sub.ninja"]}`, "sub.ninja:1=sub",
		accepttest.File("build.ninja", rule+"subninja sub.ninja\n"),
		accepttest.File("sub.ninja", "description = sub\nbuild out.o: cc\n"))
	// n4: only the parent scope binds it, so the rule's comes first.
	expectCells(t, `{"format":"ninja","var":"description","in":"out.o","context":["sub.ninja"]}`, "build.ninja:4=from-rule",
		accepttest.File("build.ninja", "description = top\n"+rule+"subninja sub.ninja\n"),
		accepttest.File("sub.ninja", "build out.o: cc\n"))
	// The dyndep ninja checks at parse time is looked up the same way.
	expectCells(t, ninjaVar("description", "out.o"), "error: dyndep 'nope' is not an input",
		accepttest.File("build.ninja", "dyndep = nope\nrule cc\n  command = cc\n  dyndep = in.dd\nbuild out.o: cc in.dd\n"))
}
