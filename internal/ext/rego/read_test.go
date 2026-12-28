package rego

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// imagesRego is a policy of the allowed registries, as the ticket's first
// example names it.
const imagesRego = `package policy.images

import rego.v1

allowed_registries := {
	"registry.example.com",
	"ghcr.io",
}

default allow := false

allow if {
	some image in input.images
	startswith(image, allowed_registries[_])
}
`

// describe offers protocol 1 and the plugin chooses it, naming itself rego
// at its version, with its five fields, none required, and an entry over
// files. Planted break: rule marked required, which a key entry could not
// load without.
func TestDescribeNamesTheKindAndItsFields(t *testing.T) {
	d := ext.Describe(t)
	if d.Name != "rego" || d.Version != Version || d.Where != wire.WhereFiles {
		t.Fatalf("describe: %s", accepttest.JSON(d))
	}
	var got []string
	for _, f := range d.Fields {
		if f.Required {
			t.Fatalf("%s is required: %s", f.Name, accepttest.JSON(d))
		}
		got = append(got, f.Name+" "+f.Type)
	}
	if strings.Join(got, ", ") != "rule string, default bool, template string, key string, syntax string" {
		t.Fatalf("fields: %s", strings.Join(got, ", "))
	}
}

// A spec that reads nothing, or whose members do not go together, is
// refused at build, naming why. Planted break: check passing a spec with
// neither rule nor key, which the first case then built.
func TestASpecThatReadsNothingIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                "rule or key is required",
		`{"default": true}`: "default reads a rule's default value; name the rule",
		`{"rule": "a", "default": true, "key": "package"}`: "write one of them",
		`{"rule": "a", "key": "kind"}`:                     "kind is a ConstraintTemplate's",
		`{"key": "rules"}`:                                 `key is "rules", none of package, imports, kind`,
		`{"rule": "a", "syntax": "v2"}`:                    `syntax is "v2", neither v0 nor v1`,
		`{"rule": "a.b-c"}`:                                `rule "a.b-c": column 4:`,
		`{"rule": "a..b"}`:                                 `rule "a..b": column 3:`,
		`{"rule": ""}`:                                     `rule is ""`,
		`{"rule": "1a"}`:                                   `rule "1a": column 1:`,
		`{"rule": "a", "template": "K8sRepos"}`:            `template is "K8sRepos", which no ConstraintTemplate is named`,
		`{"rule": "a", "template": "-a"}`:                  `template is "-a"`,
		`{"rule": "a", "path": "x"}`:                       "path",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: refused with %q, want it to name %q", spec, got, want)
		}
	}
}

// The build reply writes the spec one way, default written out and every
// member the entry left out omitted. Planted break: written leaving out
// the template, which merged two entries of two templates.
func TestTheSpecIsWrittenOneWay(t *testing.T) {
	for spec, want := range map[string]string{
		`{"rule": "allow"}`: `{"rule":"allow","default":false}`,
		`{"rule": "violation", "template": "k8sallowedrepos", "key": "package", "syntax": "v1", "default": false}`: `{"rule":"violation","default":false,"template":"k8sallowedrepos","key":"package","syntax":"v1"}`,
		`{"key": "kind"}`: `{"default":false,"key":"kind"}`,
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || string(b.Spec) != want {
			t.Errorf("%s: built %s, want %s", spec, accepttest.JSON(b), want)
		}
	}
}

// A rule whose value is a constant set returns each element at its own
// line, literal, keyed by the rule's name; the rule that reads input is
// returned at its line, not literal, for an existence check; its default
// is literal. The set is written out of sorted order. Planted break:
// elements left in OPA's sorted order, which put ghcr.io's line first.
func TestAConstantSetReturnsEachElementAtItsLine(t *testing.T) {
	same(t, extractSpec(t, ruleSpec("allowed_registries"), rego(imagesRego)),
		"p.rego:6=registry.example.com key allowed_registries",
		"p.rego:7=ghcr.io key allowed_registries")
	same(t, extractSpec(t, ruleSpec("allow"), rego(imagesRego)), "p.rego:12=true (not literal) key allow")
	same(t, extractSpec(t, map[string]any{"rule": "allow", "default": true}, rego(imagesRego)), "p.rego:10=false key allow")
}

// Each constant a rule's value may be is literal: a string, a raw string,
// a number as the file writes it, a boolean, null, the elements of an
// array in order, and the entries of an object, keyed by their keys. An
// element that is itself an array, a set or an object is one value, its
// JSON as opa eval prints it. Planted break: textOf writing a string as
// Rego quotes it, which gave "\"a\"".
func TestEveryConstantIsLiteral(t *testing.T) {
	for text, want := range map[string][]string{
		`x := "a\"b"`:                {`p.rego:2=a"b key x`},
		"x := `raw\\n`":              {`p.rego:2=raw\n key x`},
		`x := 1e3`:                   {"p.rego:2=1e3 key x"},
		`x := -1.50`:                 {"p.rego:2=-1.50 key x"},
		`x := false`:                 {"p.rego:2=false key x"},
		`x := null`:                  {"p.rego:2=null key x"},
		"x := [\"b\",\n\"a\"]":       {"p.rego:2=b key x", "p.rego:3=a key x"},
		"x := {\"z\": 1,\n\"a\": 2}": {"p.rego:2=1 key z", "p.rego:3=2 key a"},
		`x := {1: "n", false: "f"}`:  {"p.rego:2=n key 1", "p.rego:2=f key false"},
		`x := [{"k": {2, 1}}, [1]]`:  {`p.rego:2={"k":[1,2]} key x`, "p.rego:2=[1] key x"},
	} {
		same(t, extractSpec(t, ruleSpec("x"), rego("package p\n"+text+"\n")), want...)
	}
}

// A value that depends on input, data, a call or a comprehension is not
// literal, and so is a value whose body does not always hold, a function,
// and an object that writes a key twice, which OPA folds; each is still
// returned at its line, as the file writes it. Planted break: constant
// holding a reference to data, which read data.x as a literal.
func TestAComputedValueIsNotLiteral(t *testing.T) {
	for text, want := range map[string]string{
		`x := input.a`:                       "p.rego:2=input.a (not literal) key x",
		`x := data.lib.y`:                    "p.rego:2=data.lib.y (not literal) key x",
		`x := ["a", data.y]`:                 `p.rego:2=["a", data.y] (not literal) key x`,
		`x := time.now_ns()`:                 "p.rego:2=time.now_ns() (not literal) key x",
		`x := opa.runtime()`:                 "p.rego:2=opa.runtime() (not literal) key x",
		`x := {y | y := [1][_]}`:             "p.rego:2={y | y := [1][_]} (not literal) key x",
		`x := 1 if input.a`:                  "p.rego:2=1 (not literal) key x",
		`x := 1 if { 1 == 1 }`:               "p.rego:2=1 (not literal) key x",
		`x := 1 if { not false }`:            "p.rego:2=1 (not literal) key x",
		`x := 1 if { true with input as 1 }`: "p.rego:2=1 (not literal) key x",
		`x := 1 if input.a else := 2`:        "p.rego:2=1 (not literal) key x",
		`x(y) := y`:                          "p.rego:2=y (not literal) key x",
		`x if input.a`:                       "p.rego:2=true (not literal) key x",
		`x := {"a": 1, "a": 2}`:              `p.rego:2={"a": 1, "a": 2} (not literal) key x`,
		`x := {1: 1, 1.0: 2}`:                `p.rego:2={1: 1, 1.0: 2} (not literal) key x`,
	} {
		same(t, extractSpec(t, ruleSpec("x"), rego("package p\n"+text+"\n")), want)
	}
	// A body that always holds keeps the value literal, and an else after
	// it is never reached.
	same(t, extractSpec(t, ruleSpec("x"), rego("package p\nx := 1 if { true }\ny := 2 if true else := 3\n")), "p.rego:2=1 key x")
	same(t, extractSpec(t, ruleSpec("y"), rego("package p\ny := 2 if true else := 3\n")), "p.rego:2=2 key y")
}

// A rule defined more than once returns each definition's elements, each
// at its line, literal only when every definition is constant: a partial
// set, a partial object, and the entries p.k := v gives an object p.
// Planted break: valuesOfRule leaving allLiteral out, which held "a" and
// "b" literal beside msg.
func TestIncrementalDefinitionsAreLiteralOnlyTogether(t *testing.T) {
	same(t, extractSpec(t, ruleSpec("deny"), rego("package p\ndeny contains \"a\"\ndeny contains \"b\" if true\n")),
		"p.rego:2=a key deny", "p.rego:3=b key deny")
	same(t, extractSpec(t, ruleSpec("deny"), rego("package p\ndeny contains \"a\"\ndeny contains \"b\"\ndeny contains msg if { msg := input.x }\n")),
		"p.rego:2=a (not literal) key deny", "p.rego:3=b (not literal) key deny", "p.rego:4=msg (not literal) key deny")
	same(t, extractSpec(t, ruleSpec("labels"), rego("package p\nlabels[\"app\"] := \"web\"\nlabels.team := \"core\"\n")),
		"p.rego:2=web key app", "p.rego:3=core key team")
	same(t, extractSpec(t, ruleSpec("labels.team"), rego("package p\nlabels.team := \"core\"\n")),
		"p.rego:2=core key labels.team")
	// Definitions across files of one package are one rule; another
	// package's rule of the same name is another.
	same(t, extractSpec(t, ruleSpec("deny"),
		accepttest.File("a.rego", "package p\ndeny contains \"a\"\n"),
		accepttest.File("b.rego", "package p\ndeny contains input.x\n"),
		accepttest.File("c.rego", "package q\ndeny contains \"c\"\n")),
		"a.rego:2=a (not literal) key deny", "b.rego:2=input.x (not literal) key deny", "c.rego:2=c key deny")
}

// Definitions that OPA evaluates to no value together give no literal
// value: a complete rule with two values, a partial object with two
// values for a key, and a rule beside a deeper ref head that defines part
// of it. Two equal values of a complete rule are each literal. The
// definitions OPA's compiler refuses together, a set beside a complete
// rule and two defaults, are refused. Planted break: consistent returning
// true, which read p := 1 and p := 2 as two literals.
func TestDefinitionsOPARefusesAreNotLiteral(t *testing.T) {
	for text, want := range map[string][]string{
		"p := 1\np := 2":                 {"p.rego:2=1 (not literal) key p", "p.rego:3=2 (not literal) key p"},
		"p := set()\np := {1}":           {"p.rego:3=1 (not literal) key p"},
		"p[1] := \"a\"\np[1.0] := \"b\"": {"p.rego:2=a (not literal) key 1", "p.rego:3=b (not literal) key 1.0"},
		"p.a := 1\np.b.c := 2":           {"p.rego:2=1 (not literal) key a", "p.rego:3=2 (not literal) key p"},
		"p := 1\np := 1":                 {"p.rego:2=1 key p", "p.rego:3=1 key p"},
		"p[1] := \"a\"\np[1.0] := \"a\"": {"p.rego:2=a key 1", "p.rego:3=a key 1.0"},
		"p := {1}\np contains 2":         {"error: p.rego:2: conflicting rules data.p.p found"},
		"default p := 1\ndefault p := 1": {"error: p.rego:1: multiple default rules data.p.p found at p.rego:2, p.rego:3"},
	} {
		same(t, extractSpec(t, ruleSpec("p"), rego("package p\n"+text+"\n")), want...)
	}
}

// A default is the rule's value when no other definition gives one, and
// what default: true reads; a rule with no default has none to read.
// Planted break: valuesOfRule reading the defaults only for default: true,
// which gave a default alone no value.
func TestADefaultIsTheValueWhenNothingElseIs(t *testing.T) {
	policy := rego("package p\ndefault allow := false\ndefault deny := {\"x\"}\nlimit := 3\n")
	same(t, extractSpec(t, ruleSpec("allow"), policy), "p.rego:2=false key allow")
	same(t, extractSpec(t, ruleSpec("deny"), policy), "p.rego:3=x key deny")
	same(t, extractSpec(t, map[string]any{"rule": "limit", "default": true}, policy), "no value: no default of the rule limit in p.rego")
	same(t, extractSpec(t, map[string]any{"rule": "limit", "default": true}, policy), "no value: no default of the rule limit in p.rego")
}

// A rule that is not there, and one whose constant value holds nothing,
// give no value, each saying which. Planted break: why returning nothing's
// message for an empty rule, which said there was no rule.
func TestNoValueSaysWhy(t *testing.T) {
	policy := rego("package p\nempty := set()\n")
	same(t, extractSpec(t, ruleSpec("empty"), policy), "no value: the rule empty of package p in p.rego holds no element")
	same(t, extractSpec(t, ruleSpec("other"), policy), "no value: no rule other in p.rego")
	same(t, extractSpec(t, ruleSpec("other"), policy, rego("package q\n")), "no value: no rule other in the 2 files")
}

// Rego v1 is the syntax a .rego file is read in, as OPA 1.0 reads it, and
// syntax: v0 reads the syntax before it, as opa's --v0-compatible does:
// a v0 rule with no if is refused in v1 at its line, and read in v0.
// import rego.v1 reads v1 in a v0 module, and import future.keywords
// gives v0 its keywords. Planted break: parse ignoring syntax, which
// refused the v0 policy under syntax: v0.
func TestEachSyntaxIsReadAsOPAReadsIt(t *testing.T) {
	v0 := rego("package p\n\ndeny[msg] {\n\tmsg := \"no\"\n}\n\nlimit = 3 { true }\n")
	same(t, extractSpec(t, ruleSpec("limit"), v0), "error: p.rego:3: `if` keyword is required before rule body (the first of 3 errors)")
	same(t, extractSpec(t, map[string]any{"rule": "limit", "syntax": "v0"}, v0), "p.rego:7=3 key limit")
	same(t, extractSpec(t, map[string]any{"rule": "deny", "syntax": "v0"}, v0), "p.rego:3=msg (not literal) key deny")
	v1 := rego("package p\nlimit := 3 if true\nnames contains \"a\"\n")
	same(t, extractSpec(t, ruleSpec("names"), v1), "p.rego:3=a key names")
	same(t, extractSpec(t, map[string]any{"rule": "names", "syntax": "v0"}, v1), "error: p.rego:2: var cannot be used for rule name (hint: `import future.keywords.if` for `p if { ... }` rules) (the first of 5 errors)")
	for _, imp := range []string{"import rego.v1", "import future.keywords", "import future.keywords.contains\nimport future.keywords.if"} {
		same(t, extractSpec(t, map[string]any{"rule": "names", "syntax": "v0"}, rego("package p\n"+imp+"\nnames contains \"a\" if true\n")),
			"p.rego:"+lineAfter(imp)+"=a key names")
	}
}

// lineAfter is the line after the imports imp holds and the package line.
func lineAfter(imp string) string { return string(rune('3' + strings.Count(imp, "\n"))) }

// A test file is read only when every file of the entry is one, so a
// glob over a policy's directory reads the policy and not the values its
// tests mock. Planted break: load reading every .rego file, which gave
// the test's mocked registry too.
func TestATestFileIsReadOnlyWhenNamedAlone(t *testing.T) {
	policy := accepttest.File("policy/images.rego", "package images\nallowed := {\"ghcr.io\"}\n")
	test := accepttest.File("policy/images_test.rego", "package images\nallowed := {\"mock.io\"}\n")
	same(t, extractSpec(t, ruleSpec("allowed"), policy, test), "policy/images.rego:2=ghcr.io key allowed")
	same(t, extractSpec(t, ruleSpec("allowed"), test), "policy/images_test.rego:2=mock.io key allowed")
}

// The package of each module, and its imports keyed by their alias, are
// read in place of a rule, of every module or of those that define the
// rule named. Planted break: moduleValues ignoring rule, which named the
// lib's package too.
func TestPackagesAndImportsAreRead(t *testing.T) {
	main := accepttest.File("main.rego", "package app.main\n\nimport rego.v1\nimport data.lib.k8s as k\n\ndeny contains \"x\"\n")
	lib := accepttest.File("lib.rego", "package lib.k8s\n\nname := \"k\"\n")
	same(t, extractSpec(t, map[string]any{"key": "package"}, main, lib), "main.rego:1=app.main key package", "lib.rego:1=lib.k8s key package")
	same(t, extractSpec(t, map[string]any{"key": "package", "rule": "deny"}, main, lib), "main.rego:1=app.main key package")
	same(t, extractSpec(t, map[string]any{"key": "imports"}, main, lib), "main.rego:3=rego.v1 key import", "main.rego:4=data.lib.k8s key k")
}

// A file that does not parse makes the rule unknown, naming the file and
// the line of the parser's first error as errata counts lines: a lone CR
// ends a line, though OPA counts only LF. Planted break: parseError
// taking OPA's row, which named line 3.
func TestAFileThatDoesNotParseNamesItsLine(t *testing.T) {
	same(t, extractSpec(t, ruleSpec("x"), rego("# a\rb\npackage p\nx := [1,\n")), "error: p.rego:5: unexpected eof token (the first of 2 errors)")
	same(t, extractSpec(t, ruleSpec("x"), rego("# a\rb\npackage p\nx := \"y\"\n")), "p.rego:4=y key x")
	same(t, extractSpec(t, ruleSpec("x"), rego("# only a comment\n")), "error: p.rego:1: empty module")
	same(t, extractSpec(t, ruleSpec("x"), accepttest.File("p.txt", "package p\n")), "error: p.txt: is neither a .rego file nor YAML that may hold a ConstraintTemplate (.yaml, .yml, .json)")
}

// A module whose parse calls OPA's parser more than parseDepth levels
// deep is refused at the line OPA names, before its METADATA is read: an
// array nested 5001 levels, a call 1001, a template string's expression
// 1251, and a chain of 10001 additions, which nests no bracket. Calls
// nested 999 levels and arrays 4990 are read. Brackets in comments and
// strings count no level, and a template string ends where OPA ends it.
// Planted break: parseDepth raised to 100000, OPA's own, which parsed the
// deep files.
func TestADeepModuleIsRefused(t *testing.T) {
	refused := "error: p.rego:2: max parsing recursion depth exceeded"
	for name, x := range map[string]string{
		"arrays":    nested(5001),
		"calls":     strings.Repeat("abs(", 1001) + "1" + strings.Repeat(")", 1001),
		"templates": strings.Repeat(`$"{`, 1251) + "1" + strings.Repeat(`}"`, 1251),
		"additions": "1" + strings.Repeat("+1", 10001),
	} {
		got := extractSpec(t, ruleSpec("x"), rego("package p\nx := "+x+"\n"))
		if !strings.HasPrefix(strings.Join(shown(got), ""), refused) {
			t.Errorf("%s: got %.200q, want %q", name, shown(got), refused)
		}
	}
	same(t, extractSpec(t, ruleSpec("x"), rego("package p\ny := "+strings.Repeat("abs(", 999)+"1"+strings.Repeat(")", 999)+"\nx := 1\n")), "p.rego:3=1 key x")
	same(t, extractSpec(t, ruleSpec("x"), rego("package p\ny := "+nested(4990)+"\nx := 1\n")), "p.rego:3=1 key x")
	quoted := "package p\n# " + strings.Repeat("[", 6000) + "\ny := \"" + strings.Repeat("{", 6000) + "\"\nz := `" + strings.Repeat("(", 6000) + "`\nw := [$\"a\", \"" + strings.Repeat("[", 6000) + "\"]\nx := 1\n"
	same(t, extractSpec(t, ruleSpec("x"), rego(quoted)), "p.rego:6=1 key x")
}

// A METADATA block whose YAML holds an alias is refused at the block's
// first line, before OPA's parser reads the annotations and expands it;
// an anchor alone, an asterisk in a string, a comment that only names
// METADATA after code, and a METADATA block that is no YAML are left to
// OPA's parser, which reads the first three and refuses the last.
// Planted break: aliasedMetadata finding none, which expanded the block.
func TestAnAliasInMetadataIsRefused(t *testing.T) {
	block := "# METADATA\n# custom:\n#  a: &a [x, x]\n#  b: [*a, *a]\n"
	same(t, extractSpec(t, ruleSpec("x"), rego("package p\n\n"+block+"x := 1\n")),
		"error: p.rego:3: the METADATA block holds a YAML alias, which the plugin refuses: OPA's parser copies what an alias names for each use, so a block of a few KiB can take GiB")
	for text, want := range map[string]string{
		"# METADATA\n# custom:\n#  a: &a [x, x]\nx := 1\n":               "p.rego:5=1 key x",
		"# METADATA\n# description: images from *.example.com\nx := 1\n": "p.rego:4=1 key x",
		"y := 1 # METADATA\n# custom: {b: [*a]}\nx := 1\n":               "p.rego:4=1 key x",
		"# METADATA\n# custom: [\nx := 1\n":                              "error: p.rego:3: yaml: line 1: did not find expected node content",
	} {
		same(t, extractSpec(t, ruleSpec("x"), rego("package p\n"+text)), want)
	}
}
