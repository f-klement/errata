package jsonnet

import (
	"strings"
	"testing"
)

// The guard sees std wherever the syntax can hold an expression. Each
// case holds std aliased in one place of the syntax, and each is refused.
// Planted breaks: children leaving out the target of a dot index, as
// go-jsonnet's toolutils.Children does, which let std.native through; and
// collect not following a pointer, which missed a default argument.
func TestTheGuardSeesEveryPlaceAnExpressionStands(t *testing.T) {
	for _, code := range []string{
		"{ v: [std][0] }",
		"{ v: (std).length([]) }",
		"{ v: std.length([]), w: { a: std }.a.length([]) }",
		"{ [std.toString(std)]: 1, v: 2 }",
		"{ v: 1, assert std != null }",
		"local f(a=std) = 1; { v: f() }",
		"{ v: [x for x in [std]] }",
		"{ v: [1 for x in [1] if std != null] }",
		"{ v: { [k]: 1 for k in ['a'] if std != null } }",
		"{ v: 'a'[std.length('a'):std] }",
		"{ v: if std == null then 1 else 2 }",
		"{ v: error std }",
		"{ v: function(x) std }",
		"{ v: assert std != null; 1 }",
		"{ v: -std }",
		"{ v: std in {} }",
		"{ a: 1 } + { v: super.a + std }",
		"{ v: { f(x): std }.f(1) }",
		"{ local l = std, v: 1 }",
		"{ v: std.length([]) } { w: std }",
		"{ v: [std.length([]), std].x.y.z }",
		"{ v: std.foo.bar.baz(std) }",
		"{ v: {}[std] }",
		"{ v: [x for x in [std] for y in [1]] }",
	} {
		got := read(t, specOf("v", opts{}), files("main.jsonnet", code)...)
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: main.jsonnet:1: std stands as a value") {
			t.Errorf("%s: got %q, want std refused as a value", code, got)
		}
	}
}
