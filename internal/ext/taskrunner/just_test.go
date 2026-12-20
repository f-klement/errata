package taskrunner

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// justVar is the spec that reads the variable name of a justfile, with
// context, the files it imports.
func justVar(name string, context ...string) string {
	if len(context) == 0 {
		return `{"format":"just","var":"` + name + `"}`
	}
	return `{"format":"just","var":"` + name + `","context":["` + strings.Join(context, `","`) + `"]}`
}

// A variable's value is its string, cooked as just cooks it, at the line
// of its name: ' as written, " with its escapes, an indented string with
// its indentation taken off. Anything else is the text the file wrote, not
// literal, as at the end of a file that ends in a name. Planted breaks:
// cookEscapes reading \t as t; unindent keeping the common indentation;
// exprFound taking an x string for a literal; the lexer's name loop reading
// past the end of the file.
func TestJustReadsAVariablesString(t *testing.T) {
	for text, want := range map[string]string{
		"v := '1.2.3'\n":                            "justfile:1=1.2.3",
		"export v := \"a\\tb\\u{48}\" # c\n":        "justfile:1=a\tbH",
		"\nv := '''\n    x\n      y\n'''\n":         "justfile:2=x\n  y\n",
		"v := \"x\\\ny\"\n":                         "justfile:1=xy",
		"v := ''\n":                                 "justfile:1=",
		"v := 'a' + 'b'\n":                          "justfile:1='a' + 'b' (not literal)",
		"v := x'~/y'\n":                             "justfile:1=x'~/y' (not literal)",
		"v := env('X', 'd')\n":                      "justfile:1=env('X', 'd') (not literal)",
		"v := `echo hi`\n":                          "justfile:1=`echo hi` (not literal)",
		"a := 'q'\nv := a\n":                        "justfile:2=a (not literal)",
		"a := 'q'\nv := a":                          "justfile:2=a (not literal)",
		"v := (\n  'multi'\n)\n":                    "justfile:1=(\n  'multi'\n) (not literal)",
		"v := if HEX == 'x' { 'y' } else { 'z' }\n": "justfile:1=if HEX == 'x' { 'y' } else { 'z' } (not literal)",
	} {
		expectCells(t, justVar("v"), want, accepttest.File("justfile", text))
	}
	expectCells(t, justVar("w"), "no value: nothing in justfile sets the variable w", accepttest.File("justfile", "v := '1'\n"))
}

// Of several definitions just keeps the last in a file under
// allow-duplicate-variables, and the one fewest imports deep, and refuses
// them otherwise, or when two as deep are in different files. Planted
// breaks: assign keeping the first; assign keeping the deeper import.
func TestJustKeepsTheDefinitionJustKeeps(t *testing.T) {
	expectCells(t, justVar("v"), "justfile:3=2",
		accepttest.File("justfile", "set allow-duplicate-variables\nv := '1'\nv := '2'\n"))
	expectCells(t, justVar("v"), "error: the variable v has more than one definition",
		accepttest.File("justfile", "v := '1'\nv := '2'\n"))
	expectCells(t, justVar("v", "sub.just"), "justfile:3=root",
		accepttest.File("justfile", "set allow-duplicate-variables\nimport 'sub.just'\nv := 'root'\n"), accepttest.File("sub.just", "v := 'sub'\no := 'only'\n"))
	expectCells(t, justVar("o", "sub.just"), "sub.just:2=only",
		accepttest.File("justfile", "import 'sub.just'\n"), accepttest.File("sub.just", "v := 'sub'\no := 'only'\n"))
	expectCells(t, justVar("v", "a.just", "b.just"), "error: as many imports deep",
		accepttest.File("justfile", "set allow-duplicate-variables\nimport 'a.just'\nimport 'b.just'\n"), accepttest.File("a.just", "v := 'a'\n"), accepttest.File("b.just", "v := 'b'\n"))
}

// A recipe parameter's default is read under in, with the recipe's
// systems as its condition when its attributes leave some out; a
// parameter with no default gives none. Planted breaks: parameterDefaults
// passing a recipe's systems over; analyzeRecipe passing a required
// parameter after a default.
func TestJustReadsARecipeParametersDefault(t *testing.T) {
	src := "build target='x86' $mode=\"r\" *rest:\n  echo {{target}}\n"
	expectCells(t, `{"format":"just","var":"target","in":"build"}`, "justfile:1=x86", accepttest.File("justfile", src))
	expectCells(t, `{"format":"just","var":"mode","in":"build"}`, "justfile:1=r", accepttest.File("justfile", src))
	expectCells(t, `{"format":"just","var":"rest","in":"build"}`, "no value: nothing in justfile sets the parameter rest of the recipe build", accepttest.File("justfile", src))
	expectCells(t, `{"format":"just","var":"nope","in":"build"}`, "error: the recipe build has no parameter nope", accepttest.File("justfile", src))
	expectCells(t, `{"format":"just","var":"target","in":"test"}`, "error: no recipe of the files is named test", accepttest.File("justfile", src))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "justfile:2=a (not literal)", accepttest.File("justfile", "a := 'q'\nb t=a:\n"))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "error: the variable b is not defined", accepttest.File("justfile", "b t=b:\n"))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "justfile:3=l [on linux]\njustfile:5=m [on macos, windows]",
		accepttest.File("justfile", "set allow-duplicate-recipes\n[linux]\nb t='l':\n[macos, windows]\nb t='m':\n"))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "error: b is defined twice",
		accepttest.File("justfile", "[linux]\nb t='l':\n[unix]\nb t='m':\n"))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "error: the required parameter u follows one with a default", accepttest.File("justfile", "b t='1' u:\n"))
	expectCells(t, `{"format":"just","var":"t","in":"b"}`, "error: the required parameter rest follows one with a default", accepttest.File("justfile", "b t='1' +rest:\n"))
}

// A setting is true when set alone, else its value, or each word of an
// interpreter; a setting the file does not set gives none, so dotenv-load
// is read where it is set, and an env: entry can follow it to the .env.
// Planted break: setting giving the first word of an interpreter alone.
func TestJustReadsASetting(t *testing.T) {
	src := "set dotenv-load\nset shell := [\"bash\", \"-c\"]\nset tempdir := x'~/t'\nset quiet := false\n"
	for name, want := range map[string]string{
		"dotenv-load": "justfile:1=true",
		"shell":       "justfile:2=bash\njustfile:2=-c",
		"tempdir":     "justfile:3=x'~/t' (not literal)",
		"quiet":       "justfile:4=false",
		"export":      "no value: nothing in justfile sets the setting export",
	} {
		expectCells(t, `{"format":"just","setting":"`+name+`"}`, want, accepttest.File("justfile", src))
	}
	expectCells(t, `{"format":"just","setting":"quiet"}`, "error: the setting quiet is set twice", accepttest.File("justfile", "set quiet\nset quiet := false\n"))
}

// A file just refuses makes the rule unknown, naming the file, the line
// and why. Planted breaks: resolveAssignments passing an undefined
// variable; parseCall passing an unknown function; checkUnstable passing
// && without set unstable; resolveRecipes passing an unknown dependency.
func TestJustRefusesWhatJustRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"v := u\n":                   "justfile:1: just refuses the file: the variable u is not defined",
		"v := w\nw := v\n":           "depends on itself",
		"v := nofunc('x')\n":         "unknown function nofunc",
		"v := uppercase('a', 'b')\n": "the function uppercase takes 1 to 1 arguments and is given 2",
		"v := 'a' && 'b'\n":          "&& is unstable",
		"v := \"bad\\q\"\n":          "invalid escape sequence \\q",
		"v := '1'\n  w := '2'\n":     "justfile:2: just refuses the file: unexpected token",
		"mod sub\n":                  "a module, which the kind does not read",
		"b:\n  echo {{nope}}\n":      "the variable nope is not defined",
		"b: c\n":                     "depends on c, which is no recipe",
		"b: b\n":                     "depends on itself",
		"b:\n  echo\n      extra\n":  "more indentation than the recipe's",
		"[bogus]\nb:\n":              "unknown attribute bogus",
		"set foo\n":                  "unknown setting foo",
		"v := 'unterminated\n":       "unterminated string",
		"v := '1'\nunexport v\n":     "unexported and defined",
		"a b c:\n":                   "", // a recipe with two parameters, which just reads
	} {
		if want == "" {
			expectCells(t, justVar("v"), "no value: ", accepttest.File("justfile", text))
			continue
		}
		expectCells(t, justVar("v"), "error: "+want, accepttest.File("justfile", text))
	}
}

// A shebang recipe's lines may be indented further, and a {{{{ is text,
// not an interpolation; [private] before the end of the file is dropped,
// as just drops it; a byte order mark is taken at the start of the file
// alone. Planted breaks: lexBody reading {{{{ as an interpolation;
// lexNormal taking a byte order mark after the start.
func TestJustReadsWhatJustReads(t *testing.T) {
	src := "v := '1'\nb:\n  #!/bin/sh\n    echo {{{{x}}\n[private]\n"
	expectCells(t, justVar("v"), "justfile:1=1", accepttest.File("justfile", src))
	expectCells(t, justVar("v"), "justfile:1=1", accepttest.File("justfile", "\ufeffv := '1'\n"))
	expectCells(t, justVar("v"), "error: unknown start of token", accepttest.File("justfile", "v := '1'\n\ufeffw := '2'\n"))
}

// unindent takes off the indentation the lines share, drops a blank first
// and last line and keeps one line end for a blank line between, as
// just's unindent does.
func TestUnindentIsJusts(t *testing.T) {
	for in, want := range map[string]string{
		"\n  a\n\n  b\n  ": "a\n\nb\n",
		"\n\ta\n\t  b\n":   "a\n  b\n",
		"x\n  y":           "x\n  y",
		"":                 "",
	} {
		if got := unindent(in); got != want {
			t.Errorf("unindent(%q) = %q, want %q", in, got, want)
		}
	}
}

// A \ outside a string joins the next line, and is refused before
// anything else; a dependency with arguments takes as many as its recipe
// does, and names no module's recipe; assert takes a condition and a
// message. Planted breaks: lexEscape taking any character after the \;
// acceptDependency dropping the arguments; parseAssert taking no comma.
func TestJustReadsEscapesDependenciesAndAsserts(t *testing.T) {
	for text, want := range map[string]string{
		"v := 'a' \\ 'b'\n":              "error: invalid escape sequence outside a string",
		"v := 'a' + \\\n  'b'\n":         "justfile:1='a' + \\\n  'b' (not literal)",
		"v := 'a' + \\\r\n  'b'\r\n":     "justfile:1='a' + \\\r\n  'b' (not literal)",
		"b: (c 'x' 'y')\nc y:\n":         "error: the dependency c takes 1 to 1 arguments and is given 2",
		"b: (c 'x')\nc y:\nv := 'z'\n":   "justfile:3=z",
		"b: (c::d)\n":                    "error: a dependency on a module's recipe",
		"b: (c 'x'\n":                    "error: ",
		"v := assert('a' == 'b', 'm')\n": "justfile:1=assert('a' == 'b', 'm') (not literal)",
		"v := assert(u == 'b', 'm')\n":   "error: the variable u is not defined",
		"v := assert('a' == 'b' 'm')\n":  "error: ",
		"v := assert('a' == 'b', 'm'\n":  "error: ",
		"v := assert 'a'\n":              "error: ",
	} {
		expectCells(t, justVar("v"), want, accepttest.File("justfile", text))
	}
}

// A \\u escape is one to six hex digits between braces, naming a code
// point that is no surrogate; just refuses anything else. Planted break:
// hexDigits taking seven digits.
func TestJustRefusesAUnicodeEscapeJustRefuses(t *testing.T) {
	for escape, want := range map[string]string{
		`\u{41}`:      "justfile:1=A",
		`\u{10FFFF}`:  "justfile:1=\U0010FFFF",
		`\u41`:        "error: a \\u escape needs a {",
		`\u{}`:        "error: an empty \\u escape",
		`\u{41`:       "error: an unterminated \\u escape",
		`\u{4g}`:      "error: no hex digit",
		`\u{1234567}`: "error: more than 6 hex digits",
		`\u{110000}`:  "error: out of Unicode's range",
		`\u{D800}`:    "error: out of Unicode's range",
	} {
		expectCells(t, justVar("v"), want, accepttest.File("justfile", "v := \""+escape+"\"\n"))
	}
}
