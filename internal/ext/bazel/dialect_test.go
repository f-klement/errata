package bazel

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A file Bazel refuses gives no value, only an error naming the file, the
// line and what Bazel refuses, even where buildtools parses it and the
// value read would be literal: each row is a file buildtools parses. In
// a restricted file a def, a lambda, a for, an if, a *args and a **kwargs
// are refused, and a load in a MODULE.bazel, a REPO.bazel or a
// VENDOR.bazel; a MODULE.bazel may pass a **kwargs of a dict literal. In
// a .bzl file an if or a for at the top is refused, and not in a def.
// Planted breaks, each its row: restricted taking a .bzl; mayLoad taking
// a MODULE.bazel; statement taking top for every for; restrictedStar
// taking any **kwargs in a MODULE.bazel; name skipping DotExpr; octal
// taking \8; numberValue taking 0b1; arguments taking positional after
// keyword; keyword taking a duplicate; comparison skipping the right
// operand; spread ignoring a key the call passes as a keyword; include
// taking any label, or a call whose result is used; includable taking
// a name without .MODULE.bazel, an empty, . or .. segment of the name,
// or an empty segment or one of dots alone in the package; a comprehension's
// variable include, or a keyword's name, taken as the file's binding;
// includeName skipped; an include passing dev_dependency, which Bazel
// 9.3.3 reads and 8.9.0 refuses, said to be refused, taken, or let past
// a label Bazel refuses; withoutDev taking any keyword, or a second
// positional argument.
func TestAFileBazelRefusesIsAnError(t *testing.T) {
	const call = "\nf(v = \"x\")\n"
	for _, row := range []struct{ name, data, want string }{
		{"BUILD", "def g():\n    pass" + call, "BUILD:1: Bazel refuses the file: functions may not be defined in BUILD files"},
		{"WORKSPACE", "x = lambda: 1" + call, "WORKSPACE:1: Bazel refuses the file: functions may not be defined in WORKSPACE files"},
		{"MODULE.bazel", "for x in []:\n    pass" + call, "MODULE.bazel:1: Bazel refuses the file: for and if statements are not allowed in MODULE.bazel files, nor at the top of a .bzl file"},
		{"REPO.bazel", "x = 1" + call + "if x:\n    pass\n", "REPO.bazel:3: Bazel refuses the file: for and if statements are not allowed in REPO.bazel files, nor at the top of a .bzl file"},
		{"defs.bzl", "if x:\n    pass" + call, "defs.bzl:1: Bazel refuses the file: for and if statements are not allowed in .bzl files, nor at the top of a .bzl file"},
		{"MODULE.bazel", `load(":x.bzl", "y")` + call, "MODULE.bazel:1: Bazel refuses the file: load statements may not be used in MODULE.bazel files"},
		{"MODULE.bazel", "module(name = \"m\", version = \"1\", **{\"version\": \"2\"})" + call, "MODULE.bazel:1: Bazel refuses the call: got multiple values for argument 'version'"},
		{"MODULE.bazel", "include(\":a.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"x.MODULE.bazel", "x = include(\"//:a.MODULE.bazel\")" + call, "x.MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:a.MODULE.bazel\", dev_dependency = True)" + call, "MODULE.bazel:1: Bazel releases differ on the include: 9.3.3 reads an include() that passes dev_dependency and 8.9.0 refuses it, so the value is unknown"},
		{"MODULE.bazel", "x = 1\n(include(\"//:a.MODULE.bazel\", dev_dependency = False))" + call, "MODULE.bazel:2: Bazel releases differ on the include: 9.3.3 reads an include() that passes dev_dependency and 8.9.0 refuses it, so the value is unknown"},
		{"MODULE.bazel", "include(\"//:a.bzl\", dev_dependency = True)" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:a.MODULE.bazel\", other = True)" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:a.MODULE.bazel\", \"//:b.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "(include(\"//:a.MODULE.bazel\"), 1)" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "x = [include for include in [1]]" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "x = [1 for include in [1]]\ninclude(\"//:a.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:a.bzl\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//sub:../a.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//:./a.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//a//b:c.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//a/..:c.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//a/...:c.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"//tools\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "include(\"@other//:a.MODULE.bazel\")" + call, "MODULE.bazel:1: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"MODULE.bazel", "g(include = 1)\ninclude(\":a.MODULE.bazel\")" + call, "MODULE.bazel:2: Bazel refuses the include: include() is a statement at the top of the file that passes one label string of this repository, such as \"//deps:go.MODULE.bazel\", and nothing else"},
		{"VENDOR.bazel", `load(":x.bzl", "y")` + call, "VENDOR.bazel:1: Bazel refuses the file: load statements may not be used in VENDOR.bazel files"},
		{"BUILD.bazel", "g(*a)" + call, "BUILD.bazel:1: Bazel refuses the call: *args and **kwargs arguments are not allowed in BUILD files, but for a **kwargs of a dict literal in a MODULE.bazel"},
		{"MODULE.bazel", "g(**a)" + call, "MODULE.bazel:1: Bazel refuses the call: *args and **kwargs arguments are not allowed in MODULE.bazel files, but for a **kwargs of a dict literal in a MODULE.bazel"},
		{"x.BUILD", "a.class" + call, `x.BUILD:1: Bazel refuses the name "class": a name is ASCII letters, digits and _, and none of Starlark's keywords`},
		{"BUILD", "é = 1" + call, `BUILD:1: Bazel refuses the name "é": a name is ASCII letters, digits and _, and none of Starlark's keywords`},
		{"BUILD", "x = \"\\x41\"" + call, `BUILD:1: Bazel refuses the string "\x41": the escape \x, which Bazel refuses: it reads \a \b \f \n \r \t \v \\ \' \" and octal escapes up to \377`},
		{"BUILD", "x = \"\\8\"" + call, `BUILD:1: Bazel refuses the string "\8": the escape \8, which Bazel refuses: it reads \a \b \f \n \r \t \v \\ \' \" and octal escapes up to \377`},
		{"BUILD", "x = \"\\400\"" + call, `BUILD:1: invalid escape sequence \400`},
		{"BUILD", "x = 0755" + call, `BUILD:1: Bazel refuses the number "0755", which Bazel reads as no number: an int is decimal with no leading 0, hex after 0x or octal after 0o`},
		{"BUILD", "x = 0b1" + call, `BUILD:1: Bazel refuses the number "0b1", which Bazel reads as no number: an int is decimal with no leading 0, hex after 0x or octal after 0o`},
		{"BUILD", "x = 1e999" + call, "BUILD:1: Bazel refuses the number the float 1e999, which Bazel refuses as too large"},
		{"BUILD", "g(a = 1, 2)" + call, "BUILD:1: Bazel refuses the call: its arguments are positional ones, then keywords, then *args, then **kwargs, each of the two once"},
		{"defs.bzl", "g(*a, *b)" + call, "defs.bzl:1: Bazel refuses the call: its arguments are positional ones, then keywords, then *args, then **kwargs, each of the two once"},
		{"defs.bzl", "g(*a, b = 1)" + call, "defs.bzl:1: Bazel refuses the call: its arguments are positional ones, then keywords, then *args, then **kwargs, each of the two once"},
		{"BUILD", "g(a = 1, a = 2)" + call, "BUILD:1: Bazel refuses the call: duplicate keyword argument: a"},
		{"BUILD", "x = a < b == c" + call, "BUILD:1: Bazel refuses the file: operator == is not associative with operator <; use parentheses"},
		{"BUILD", "x = a < (b == c) < d" + call, "BUILD:1: Bazel refuses the file: operator < is not associative with operator <; use parentheses"},
		{"BUILD", "x = a is b" + call, "BUILD:1: Bazel refuses the operator is, which Starlark does not have"},
		{"BUILD", "x = {1, 2}" + call, "BUILD:1: Bazel refuses a set literal and type syntax, which Starlark reads only under a flag"},
	} {
		same(t, read(t, "f", "v", "", accepttest.File(row.name, row.data)), "error: "+row.want)
	}
}

// What Bazel accepts is read: a **kwargs of a dict literal in a
// MODULE.bazel, a def, an if and a for inside a def in a .bzl file, a
// load in a BUILD file, a comparison in parentheses, \377, any use of
// include where the file binds it at its top, and a keyword named
// include, as Bazel 9.3.3 and 8.9.0 do. Planted
// breaks: the rows of TestAFileBazelRefusesIsAnError's, each turned to
// refuse what this accepts.
func TestAFileBazelAcceptsIsRead(t *testing.T) {
	for _, row := range []struct{ name, data, want string }{
		{"MODULE.bazel", "g(**{\"a-b\": 1})\nf(v = \"x\")\n", "MODULE.bazel:2=x key v"},
		{"defs.bzl", "def g(*a, **k):\n    if a:\n        pass\n    for x in a:\n        h(*a, **k)\nf(v = \"x\")\n", "defs.bzl:6=x key v"},
		{"BUILD", "load(\":x.bzl\", \"y\")\nz = (a < b) == c\nw = \"\\377\"\nf(v = \"x\")\n", "BUILD:4=x key v"},
		{"WORKSPACE", "load(\":x.bzl\", \"y\")\nf(v = \"x\")\n", "WORKSPACE:2=x key v"},
		{"MODULE.bazel", "include = f\ninclude(\"y\")\nf(v = \"x\")\n", "MODULE.bazel:3=x key v"},
		{"MODULE.bazel", "include = f\ny = [include for include in [1]]\nf(v = \"x\")\n", "MODULE.bazel:3=x key v"},
		{"MODULE.bazel", "g(include = 1)\nf(v = \"x\")\n", "MODULE.bazel:2=x key v"},
		{"BUILD", "include(\":a\")\nf(v = \"x\")\n", "BUILD:2=x key v"},
	} {
		same(t, read(t, "f", "v", "", accepttest.File(row.name, row.data)), row.want)
	}
}
