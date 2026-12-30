package nix

import (
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// readCase is a spec, a default.nix and the cells the kind reads in it.
type readCase struct {
	spec, data string
	want       []string
}

// holds holds each case to its cells.
func holds(t *testing.T, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		got := cellsOf(t, c.spec, c.data)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s in %q:\n got %q\nwant %q", c.spec, c.data, got, c.want)
		}
	}
}

// A string with no interpolation is its text, its escapes read as Nix
// reads them: \n, \r and \t, any other escaped byte itself, and a raw CR
// or CRLF one LF; $${ and \${ are text. An interpolation is not literal.
// Planted breaks: escaped keeping the backslash; unescape keeping a raw
// CR; escaped reading \t as t.
func TestAStringIsItsText(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"a"}`, `{ a = "x\ny\t\"q\" \\ \$ \x"; }`, []string{"default.nix:1=x\ny\t\"q\" \\ $ x [a]"}},
		{`{"path":"a"}`, "{ a = \"one\r\ntwo\rthree\"; }", []string{"default.nix:1=one\ntwo\nthree [a]"}},
		{`{"path":"a"}`, `{ a = "$${x} $$ $"; }`, []string{"default.nix:1=$${x} $$ $ [a]"}},
		{`{"path":"a"}`, `{ a = "\${x}$\{y}"; }`, []string{"default.nix:1=${x}${y} [a]"}},
		{`{"path":"a"}`, `rec { v = "1"; a = "v${v}"; }`, []string{`default.nix:1="v${v}" [a] not literal`}},
		{`{"path":"a"}`, "{\n  a = \"one\n  two\";\n}", []string{"default.nix:2=one\n  two [a]"}},
	})
}

// An indented string is its text with its least indent cut, as Nix cuts
// it: in spaces, from lines that hold more than blanks, where an escape or
// an interpolation ends a line's indent; its escapes read, and the spaces
// after an escaped line end cut as an indent too; a last line of spaces
// dropped. One that holds a CR or an interpolation is not literal.
// Planted breaks: leastIndent counting a line of spaces alone;
// dropSpacesLine left out; indOther giving the escape of $ as written.
func TestAnIndentedStringIsCutAsNixCutsIt(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"a"}`, "{\n  a = ''\n    one\n      two\n\n    three\n  '';\n}", []string{"default.nix:2=one\n  two\n\nthree\n [a]"}},
		{`{"path":"a"}`, "{\n  a = ''\n    ''$ ''' ''\\n ''${x} $${y}\n  '';\n}", []string{"default.nix:2=$ '' \n${x} $${y}\n [a]"}},
		{`{"path":"a"}`, "{\n  a = ''\n    ''${x}\n      b\n  '';\n}", []string{"default.nix:2=${x}\n  b\n [a]"}},
		{`{"path":"a"}`, "{\n  a = ''\n\tx\n  '';\n}", []string{"default.nix:2=\tx\n [a]"}},
		{`{"path":"a"}`, "{ a = ''  first\n    second\n  ''; }", []string{"default.nix:1=first\n  second\n [a]"}},
		{`{"path":"a"}`, "{ a = ''\n    x\n    y''; }", []string{"default.nix:1=x\ny [a]"}},
		{`{"path":"a"}`, "{ a = ''''; }", []string{"default.nix:1= [a]"}},
		{`{"path":"a"}`, "{ a = ''\r\n  x\r\n''; }", []string{"default.nix:1=''\r\n  x\r\n'' [a] not literal"}},
		{`{"path":"a"}`, "{ a = ''x ${toString 1}''; }", []string{"default.nix:1=''x ${toString 1}'' [a] not literal"}},
	})
}

// An integer is its value in decimal, and a minus before one its negative,
// unless the file binds __sub, which Nix calls for the minus. true, false
// and null are literal unless the file binds the name; a with does not
// bind it. A float, a path and a URL are not literal. Planted breaks:
// literal reading a minus whatever binds __sub; literal reading true
// whatever binds it.
func TestNumbersAndNamesAreLiteralUnlessRebound(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"*"}`, "{ a = 007; b = -5; c = - 0; d = (-7); e = 9223372036854775807; }",
			[]string{"default.nix:1=7 [a] (a)", "default.nix:1=-5 [b] (b)", "default.nix:1=0 [c] (c)", "default.nix:1=-7 [d] (d)", "default.nix:1=9223372036854775807 [e] (e)"}},
		{`{"path":"a"}`, "let __sub = a: b: 42; in { a = -5; }", []string{"default.nix:1=-5 [a] not literal"}},
		{`{"path":"*"}`, "{ a = true; b = false; c = null; }", []string{"default.nix:1=true [a] (a)", "default.nix:1=false [b] (b)", "default.nix:1=null [c] (c)"}},
		{`{"path":"a"}`, "let true = false; in { a = true; }", []string{"default.nix:1=true [a] not literal"}},
		{`{"path":"a"}`, "{ null ? 1 }: { a = null; }", []string{"default.nix:1=null [a] not literal"}},
		{`{"path":"a"}`, "rec { false = true; a = false; }", []string{"default.nix:1=false [a] not literal"}},
		{`{"path":"a"}`, "with { true = 1; }; { a = true; }", []string{"default.nix:1=true [a]"}},
		{`{"path":"*"}`, "{ a = 1.5; b = ./x; c = https://example.org/x; d = <nixpkgs>; }",
			[]string{"default.nix:1=1.5 [a] (a) not literal", "default.nix:1=./x [b] (b) not literal", "default.nix:1=https://example.org/x [c] (c) not literal", "default.nix:1=<nixpkgs> [d] (d) not literal"}},
	})
}

// A list gives each element at its own line, a list or a set in it not
// literal; an empty list gives none. A path that ends at a set is refused,
// naming its line. Planted break: values reading a list as one value.
func TestAListGivesEachElement(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"a"}`, "{\n  a = [\n    80\n    \"x\" [ 1 ] { b = 1; }\n  ];\n}",
			[]string{"default.nix:3=80 [a]", "default.nix:4=x [a]", "default.nix:4=[ 1 ] [a] not literal", "default.nix:4={ b = 1; } [a] not literal"}},
		{`{"path":"a"}`, "{ a = [ ]; }", []string{"no value: no attribute a in the value of default.nix"}},
		{`{"path":"a"}`, "{\n  a = { b = 1; };\n}", []string{"error: default.nix:2: the path ends at an attribute set, which holds no value to compare; add the name of an attribute, or *"}},
	})
}

// A file whose value is a function is read in its body, past lets, withs
// and asserts; an assert makes what is under it not literal. A value the
// path goes past, which Nix computes, is not literal; past a literal the
// path selects nothing. Planted breaks: spine stopping at a lambda;
// unwrap passing an assert without its reason.
func TestTheFilesValueIsReadThroughItsFunctions(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"a.b"}`, "x: { y ? 1 }: let c = 2; in with c; { a.b = \"s\"; }", []string{"default.nix:1=s [b]"}},
		{`{"path":"a"}`, "assert true; { a = 1; }", []string{"default.nix:1=1 [a] (under an assert, which Nix may fail) not literal"}},
		{`{"path":"version"}`, "{ stdenv }: stdenv.mkDerivation {\n  version = \"1\";\n}",
			[]string{"default.nix:1=stdenv.mkDerivation {\n  version = \"1\";\n} [version] not literal"}},
		{`{"path":"a.b"}`, "{ a = \"x\"; }", []string{"no value: no attribute a.b in the value of default.nix"}},
		{`{"path":"a.b"}`, "{ a = builtins.listToAttrs [ ]; }", []string{"default.nix:1=builtins.listToAttrs [ ] [a] not literal"}},
		{`{"path":"a.b"}`, "{ a = let x = 1; in { b = 2; }; }", []string{"default.nix:1=2 [b]"}},
	})
}

// A let binding at the file's top is read with let, each let on the way
// that binds the name, and a path goes on into its value. Planted break:
// lets reading the body of the first let alone.
func TestALetBindingIsRead(t *testing.T) {
	holds(t, []readCase{
		{`{"let":"version"}`, "{ stdenv }:\nlet\n  version = \"1.2.3\";\nin\nstdenv.mkDerivation { inherit version; }", []string{"default.nix:3=1.2.3 [version]"}},
		{`{"let":"src.rev"}`, "let src = { rev = \"abc\"; }; in let src = { rev = \"def\"; }; in src", []string{"default.nix:1=abc [rev]", "default.nix:1=def [rev]"}},
		{`{"let":"v"}`, "{ v = 1; }", []string{"no value: no let at the top of default.nix binds v"}},
		{`{"let":"x"}`, "let inherit (builtins) x; in 1", []string{"default.nix:1=x [x] not literal"}},
	})
}

// Attribute paths merge as Nix's parser merges them, and a * gives every
// attribute in the order the file first defines it, its condition the
// path it matched. A set that computes a name, a rec set with __overrides
// and an inherited attribute give values that are not literal. Planted
// breaks: merge dropping the set it merges into; selectIn passing a
// dynamic attribute without its reason.
func TestAttributePathsMergeAsNixMergesThem(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"a.*"}`, "{ a.b = 1; x = 0; a = { c = 2; }; a.d.e = 3; }",
			[]string{"error: default.nix:1: the path ends at an attribute set, which holds no value to compare; add the name of an attribute, or *"}},
		{`{"path":"a.*"}`, "{ a.b = 1; x = 0; a = { c = 2; }; }", []string{"default.nix:1=1 [b] (a.b)", "default.nix:1=2 [c] (a.c)"}},
		{`{"path":"b"}`, `{ ${toString "a"} = 1; b = 2; }`, []string{"default.nix:1=2 [b] (in a set that computes the name of an attribute, which may be this one) not literal"}},
		{`{"path":"z"}`, `{ ${toString "a"} = 1; b = 2; }`, []string{`default.nix:1=toString "a" [z] (in a set that computes the name of an attribute, which may be this one) not literal`}},
		{`{"path":"a"}`, "rec { a = 1; __overrides = { a = 2; }; }", []string{"default.nix:1=1 [a] (in a rec set with __overrides, which replaces its attributes) not literal"}},
		{`{"path":"*"}`, "let x = 1; in { inherit x; inherit (builtins) currentSystem; }", []string{"default.nix:1=x [x] (x) not literal", "default.nix:1=currentSystem [currentSystem] (currentSystem) not literal"}},
		{`{"path":"\"a.b\""}`, `{ "a.b" = 1; }`, []string{"default.nix:1=1 [a.b]"}},
	})
}

// A file Nix's parser refuses is refused, naming the line and why. Planted
// breaks, each failing its row: add merging a set into a value; attr
// taking every ${} as a computed name; lookup
// passing a name nothing binds; op taking a == b == c; the lexer taking a
// path that ends in a slash; validateFormals left out.
func TestAFileNixRefusesIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"{\n  a = 1;\n  a = 2;\n}":            "default.nix:3: the attribute a is already defined at line 2, which Nix refuses",
		"{ a = 1; ${\"a\"} = 2; }":            "the attribute a is already defined at line 1",
		"{ a.b = 1; a = 2; }":                 "the attribute a is already defined at line 1",
		"let a = 1; in { inherit a; a = 2; }": "the attribute a is already defined",
		"{ a = 1; b = x; }":                   "default.nix:1: the variable x, which nothing binds, so Nix refuses the file",
		"{ a.y = x; a = rec { x = 1; }; }":    "the variable x, which nothing binds",
		"{ a = 1 == 2 == 3; }":                `"==", which Nix's grammar does not take there`,
		"{ a = ./src/; }":                     "the path ./src/ ends in a slash, which Nix refuses",
		"{ a = ./src/${\"x\"}; }":             "a path with ${ in it, which the plugin does not read",
		"{ a = 1 |> toString; }":              "the pipe operator |>, which Nix refuses unless its experimental feature pipe-operators is on",
		"{ a = 9223372036854775808; }":        "the integer 9223372036854775808, past 64 bits, which Nix refuses",
		"{ a, a }: 1":                         "the formal argument a named twice, which Nix refuses",
		"a@{ a }: 1":                          "the formal argument a named twice",
		"let ${\"a\" + \"\"} = 1; in 1":       "a let whose attribute name is computed, which Nix refuses",
		"{ inherit ${\"a\" + \"\"}; }":        "an inherited attribute whose name is computed, which Nix refuses",
		"{ a = [ 1 -1 ]; }":                   `"-", which Nix's grammar does not take there`,
		"{ if = 1; }":                         `"if", which Nix's grammar does not take there`,
		"{ a = \"x }":                         "the file ends where Nix's grammar needs more",
		"{ a = 1; } /* x":                     `"*", which Nix's grammar does not take there`,
		"{ a = 1; }\x00":                      "default.nix:1: a NUL byte",
	} {
		got := cellsOf(t, `{"path":"a"}`, data)
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%q: got %q, want it refused with %q", data, got, want)
		}
	}
}

// The grammar's corners Nix's parser takes: a formal list with a comma
// after its last, empty formals, an inherit of nothing, an empty let, x:x
// as a URL rather than a lambda, a select's or, nixpkgs' or, and ? after
// ?. Planted breaks: isFormals reading {} before : as a set; ? grouping
// as nonassoc.
func TestTheGrammarsCornersParse(t *testing.T) {
	for _, data := range []string{
		"{ a, b, }: { a = 1; }", "{ }: { a = 1; }", "{ ... }@args: { a = 1; }", "{ inherit; a = 1; }",
		"let in { a = 1; }", "{ a = 1; b = x:x; }", "{ a = 1; b = { }.c or 2; }", "{ a = 1; b = with { }; toString or; }",
		"{ a = 1; b = __curPos; }", "{ a = 1; b = { } ? b ? c; }", "{ a = 1; b = let { body = 1; }; }", "{ a = 1; /** doc */ b = /**/ 2; }",
	} {
		if got := cellsOf(t, `{"path":"a"}`, data); strings.Join(got, "|") != "default.nix:1=1 [a]" {
			t.Errorf("%q: got %q", data, got)
		}
	}
}

// A < starts a search path only when the path's names run to a >; else it
// is the operator less than, as Nix 2.36.1 parses them: 2 <3 and 2 <a/b
// compare (b and c), <a/b> is a search path (d), and <a/> and <> are a <
// then a > Nix refuses. Planted breaks: matchSPath taking a path with no
// closing >; taking the slash before a > as part of the path; taking <>.
func TestAnAngleIsASearchPathOnlyWhenClosed(t *testing.T) {
	holds(t, []readCase{
		{`{"path":"*"}`, "{ a = 1; b = 2 <3; c = 2 <a/b; d = <a/b>; }",
			[]string{"default.nix:1=1 [a] (a)", "default.nix:1=2 <3 [b] (b) not literal", "default.nix:1=2 <a/b [c] (c) not literal", "default.nix:1=<a/b> [d] (d) not literal"}},
	})
	for _, data := range []string{"{ a = 1; b = 2 <a/>; }", "{ a = 1; b = 2 <> 4; }"} {
		got := cellsOf(t, `{"path":"a"}`, data)
		if len(got) != 1 || !strings.Contains(got[0], `">", which Nix's grammar does not take there`) {
			t.Errorf("%q: got %q, want it refused at the >", data, got)
		}
	}
}

// A formal list Nix 2.36.1 refuses is refused at the token it refuses: a
// formal with a default and no comma before ; or ..., a ? with no
// default, a token after a comma that is no name, ... or }, one after
// ..., and a lexer error inside the list. Planted breaks: formalList
// taking any token after a formal with no comma; giving back the list at
// a token that is no formal; dropping the lexer's error; dropping the
// default's error; taking a token after ... as }.
func TestAFormalListNixRefusesIsRefusedWhereItIs(t *testing.T) {
	for data, want := range map[string]string{
		"{ a ? 1; }: a":    `";", which Nix's grammar does not take there`,
		"{ a ? 1 ... }: a": `"...", which Nix's grammar does not take there`,
		"{ a ? }: a":       `"}", which Nix's grammar does not take there`,
		"{ a, 1 }: a":      `"1", which Nix's grammar does not take there`,
		"{ a, \"b\" }: a":  `"\"", which Nix's grammar does not take there`,
		"{ a,":             "the file ends where Nix's grammar needs more",
		"{ ..., a }: a":    `",", which Nix's grammar does not take there`,
		"{ a, ... b }: a":  `"b", which Nix's grammar does not take there`,
		"{ a, ./src/ }: a": "the path ./src/ ends in a slash, which Nix refuses",
	} {
		got := cellsOf(t, `{"path":"a"}`, data)
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%q: got %q, want it refused with %q", data, got, want)
		}
	}
}

// Values past the room the request's earlier files left are refused,
// naming the line. Planted break: add appending past room.
func TestValuesPastTheRoomAreRefused(t *testing.T) {
	data := "{\n  a = [ " + strings.Repeat("1 ", wire.MaxValues+1) + "];\n}"
	got := cells(ext.Extract(t, `{"path":"a"}`, accepttest.File("default.nix", data)))
	if len(got) != 1 || !strings.Contains(got[0], "default.nix:2: the files hold more than 100000 values") {
		t.Fatalf("got %d cells, %.200q", len(got), got)
	}
}

// Expressions nested past maxDepth and attribute paths past maxAttrPath are
// refused before they cost the parser's stack. Planted break: enter
// counting no level.
func TestDeepNestingIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		strings.Repeat("[ ", maxDepth+1) + strings.Repeat("] ", maxDepth+1):                           "expressions nested deeper than 300",
		"{ a = " + strings.Repeat("!", maxDepth+1) + "true; }":                                        "expressions nested deeper than 300",
		"{ " + strings.Repeat("a.", maxAttrPath) + "a = 1; }":                                         "an attribute path of more than 100 names",
		"{ a = " + strings.Repeat("{ b = ", maxDepth) + "1" + strings.Repeat("; }", maxDepth) + "; }": "nested deeper",
	} {
		got := cellsOf(t, `{"path":"a"}`, data)
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("got %.200q, want %q", got, want)
		}
	}
}

// A flake.nix outside what nix flake requires before it evaluates makes
// every value of the file not literal, with the reason; one inside it is
// read. A bare __currentSystem or __currentTime that only the base
// environment binds is one, since pure evaluation leaves them unbound;
// one under a with, or bound by the file, is looked up as Nix would only
// once it is forced. Planted breaks: trivialString taking a string with an
// interpolation; inputWhy passing an input that holds a reference and
// follows; lookup not recording a pure evaluation's missing name; selfWhy
// taking any attribute.
func TestAFlakeNixMayRefuseIsNotLiteral(t *testing.T) {
	const top = "{\n  inputs.a.url = \"github:o/a\";\n"
	for body, want := range map[string]string{
		"  outputs = _: { };\n}":                                "",
		"  description = \"${\"x\"}\";\n  outputs = _: { };\n}": "description is no string as written",
		"  version = \"1\";\n  outputs = _: { };\n}":            "it holds the attribute version, which a flake may not",
		"}":                                 "it lacks outputs",
		"  outputs = { self, x' }: { };\n}": "the argument x' of outputs, which names no flake",
		"  inputs.a.follows = \"b\";\n  outputs = _: { };\n}":               "the input a: it holds both a reference and follows, which Nix refuses",
		"  inputs.a.flake = null;\n  outputs = _: { };\n}":                  "the input a: flake is no boolean as written",
		"  nixConfig.x = 1.5;\n  outputs = _: { };\n}":                      "the setting x of nixConfig is not written as a string",
		"  outputs = _: { p = ~/x; };\n}":                                   "a ~ path, which Nix refuses when it evaluates a flake",
		"  inputs.self.submodules = true;\n  outputs = _: { };\n}":          "",
		"  inputs.self.foo = \"x\";\n  outputs = _: { };\n}":                "the input self: the attribute foo, which Nix does not take for self",
		"  outputs = { self }: { x = __currentSystem; };\n}":                "the variable __currentSystem, which Nix leaves unbound when it evaluates a flake",
		"  outputs = { self }: let t = __currentTime; in { };\n}":           "the variable __currentTime, which Nix leaves unbound when it evaluates a flake",
		"  outputs = { self }: { x = builtins.currentSystem; };\n}":         "",
		"  outputs = { self }: with { }; { x = __currentSystem; };\n}":      "",
		"  outputs = { self }: let __currentTime = 1; in __currentTime;\n}": "",
	} {
		got := cellsIn(t, `{"path":"inputs.a.url"}`, "flake.nix", top+body)
		if want == "" {
			want = "flake.nix:2=github:o/a [url]"
		} else {
			want = "flake.nix:2=\"github:o/a\" [url] (Nix may refuse the flake: " + want
		}
		if len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// A file other than flake.nix is evaluated impurely, where the base
// environment binds __currentSystem, so naming it leaves the file's values
// literal. Planted break: flakeWhy run on every file.
func TestCurrentSystemOutsideAFlakeIsRead(t *testing.T) {
	got := cellsOf(t, `{"path":"a"}`, `{ a = "x"; b = __currentSystem; }`)
	if want := []string{"default.nix:1=x [a]"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// An input whose reference Nix refuses while it reads flake.nix, or one
// outside what the reference checks take, makes every value of the flake
// not literal; one inside them is read. Each case is the input's
// attributes, and the start of the reason or "" for literal.
// The flake-ref cases of testdata/oracle.txtar hold the same forms against
// nix flake metadata.
// Planted breaks: legalRef taking "..", archiveURLWhy taking one segment,
// typedWhy taking an attribute the type lacks, followsWhy taking a space,
// refRevWhy taking a ref and a rev together; followsWhy taking a first
// name the flake lacks.
func TestAFlakeReferenceNixRefusesIsNotLiteral(t *testing.T) {
	const rev = "0123456789abcdef0123456789abcdef01234567"
	for input, want := range map[string]string{
		`url = "github:o/r";`:                         "",
		`url = "github:o/r/nixos-24.05";`:             "",
		`url = "github:o/r/release/24.05";`:           "",
		`url = "github:o/r/` + rev + `";`:             "",
		`url = "github:o/r?ref=main&dir=sub";`:        "",
		`url = "github:o/r?host=git.example.org";`:    "",
		`url = "gitlab:o/r";`:                         "",
		`url = "sourcehut:~o/r";`:                     "",
		`url = "nixpkgs";`:                            "",
		`url = "nixpkgs/nixos-24.05";`:                "",
		`url = "nixpkgs/main/` + rev + `";`:           "",
		`url = "flake:nixpkgs";`:                      "",
		`url = "git+https://example.org/x?ref=main";`: "",
		`url = "git+ssh://git@example.org:22/x.git";`: "",
		`url = "https://example.org/x.tar.gz";`:       "",
		`url = "path:./sub";`:                         "",
		`url = "path:./sub/x";`:                       "",
		`url = "path:.";`:                             `the url "path:.", which the kind does not check`,
		`url = "path:./.";`:                           `the url "path:./.", which the kind does not check`,
		`url = "path:sub/..";`:                        `the url "path:sub/..", which the kind does not check`,
		`url = "path:/./x";`:                          `the url "path:/./x", which the kind does not check`,
		`url = "flake://nixpkgs";`:                    `the url "flake://nixpkgs" has an authority, which the kind does not check`,
		`url = "flake://nixpkgs/x";`:                  `the url "flake://nixpkgs/x" has an authority`,
		`url = "git+https://h:65535/r";`:              "",
		`url = "git+https://h:65536/r";`:              `the url "git+https://h:65536/r", which the kind does not check`,
		`url = "https://h:99999/x.tar.gz";`:           `the url "https://h:99999/x.tar.gz", which the kind does not check`,
		`type = "path"; path = ".";`:                  `the path ".", which the kind does not check`,
		`type = "path"; path = "..";`:                 `the path "..", which the kind does not check`,
		`type = "path"; path = "./a/../..";`:          `the path "./a/../..", which the kind does not check`,
		`type = "git"; url = "https://h:99999/r";`:    `the url "https://h:99999/r", which the kind does not check`,
		`url = "github:o";`:                           `the url "github:o" lacks an owner or a repository, which Nix refuses`,
		`url = "github:o/r/a..b";`:                    `the branch or tag name "a..b", which the kind does not check`,
		`url = "github:o/r?rev=xyz";`:                 `the commit hash "xyz"`,
		`url = "github:o/r?foo=1";`:                   `the url "github:o/r?foo=1" has the parameter foo, which Nix refuses`,
		`url = "github:o/r/main?ref=dev";`:            `the url "github:o/r/main?ref=dev" names ref twice`,
		`url = "github:o/r?ref=m&rev=` + rev + `";`:   "it names both a branch or tag and a commit, which Nix refuses",
		`url = "github:o/r#x";`:                       `the url "github:o/r#x" has a fragment`,
		`url = "nosuch:x";`:                           `the url "nosuch:x" of the scheme "nosuch"`,
		`url = "./sub";`:                              `the url "./sub", a path`,
		`url = "nixpkgs/a/b";`:                        `the url "nixpkgs/a/b", a flake name`,
		`url = "flake:1x";`:                           `the url "flake:1x" names no flake, which Nix refuses`,
		`url = "git+https://example.org/x?rev=xyz";`:  `the commit hash "xyz"`,
		`url = "git+file:///tmp/x";`:                  `the url "git+file:///tmp/x" of the scheme "git+file"`,
		`type = "github"; owner = "o"; repo = "r";`:   "",
		`type = "github"; owner = "o"; repo = "r"; rev = "` + rev + `"; lastModified = 5;`: "",
		`type = "git"; url = "https://example.org/x"; ref = "main"; shallow = true;`:       "",
		`type = "tarball"; url = "https://example.org/x.tar.gz";`:                          "",
		`type = "path"; path = "./sub";`:                                                   "",
		`type = "indirect"; id = "nixpkgs";`:                                               "",
		`type = "github"; owner = "o"; repo = "r"; rev = "nothex";`:                        `the commit hash "nothex"`,
		`type = "github"; owner = "o"; repo = "r"; bogus = "x";`:                           "the attribute bogus, which Nix does not take for a github input",
		`type = "github"; owner = "o"; repo = "r"; url = "github:o/r";`:                    "the attribute url, which Nix does not take for a github input",
		`type = "github"; owner = "o"; repo = "r"; narHash = "x";`:                         "the attribute narHash of a github input, which the kind does not check",
		`type = "github"; owner = "o";`:                                                    "it lacks the attribute repo, which a github input requires",
		`type = "github"; owner = 1; repo = "r";`:                                          "the attribute owner is not of the kind a github input takes",
		`type = "git"; url = "https://example.org/x"; ref = "a..b";`:                       `the branch or tag name "a..b"`,
		`type = "git"; url = "git@example.org:x";`:                                         `the url "git@example.org:x", which the kind does not check`,
		`type = "nosuch";`:              `the type "nosuch", which the kind does not check`,
		`type = 1;`:                     "its type is no string as written, which Nix refuses",
		`type = "indirect"; id = "1x";`: `the id "1x" names no flake, which Nix refuses`,
	} {
		data := "{\n  inputs.a = { " + input + " };\n  inputs.b.follows = \"a\";\n  outputs = _: { };\n}"
		got := cellsIn(t, `{"path":"inputs.b.follows"}`, "flake.nix", data)
		w := "flake.nix:3=a [follows]"
		if want != "" {
			w = "flake.nix:3=\"a\" [follows] (Nix may refuse the flake: the input a: " + want
		}
		if len(got) != 1 || !strings.HasPrefix(got[0], w) {
			t.Errorf("%s: got %q, want %q", input, got, w)
		}
	}
	for follows, want := range map[string]string{
		"a/c": "",
		"a b": `follows "a b" is no path of input names, which Nix refuses`,
		"c":   `follows "c" names no input of the flake, which Nix refuses`,
		"":    `follows "" with an empty name, which the kind does not check`,
		"b":   `follows "b", whose input b follows another, which the kind does not check`,
		"b/c": `follows "b/c", whose input b follows another, which the kind does not check`,
	} {
		data := "{\n  inputs.a.url = \"github:o/r\";\n  inputs.b.follows = \"" + follows + "\";\n  outputs = _: { };\n}"
		got := cellsIn(t, `{"path":"inputs.a.url"}`, "flake.nix", data)
		w := "flake.nix:2=github:o/r [url]"
		if want != "" {
			w = "flake.nix:2=\"github:o/r\" [url] (Nix may refuse the flake: the input b: " + want
		}
		if len(got) != 1 || !strings.HasPrefix(got[0], w) {
			t.Errorf("follows %q: got %q, want %q", follows, got, w)
		}
	}
}
