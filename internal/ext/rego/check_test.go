package rego

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// checkCase is one module set of the review's cases, each asked of opa
// 1.23.3 with opa parse, opa check and opa eval: the files, beside
// policy.rego in package gen, the rule read, and what the kind gives.
type checkCase struct {
	policy, extra, rule string
	want                []string
}

// checkCases are the review's 34 cases and the verify round's v01 to
// v13, keyed by their number and what opa says of them. Where opa check refuses a module set, the kind refuses it at
// the compiler's first error; where opa check accepts it, the kind reads
// what opa eval gives, as written: one value for each definition, and a
// number as the file writes it. Case 04 is the one exception, by the
// owner's choice: a call to a function OPA does not know passes, as
// Gatekeeper's external_data does. A module whose METADATA declares
// schemas is refused whatever opa check says of it: opa type checks
// against the schema, fetching a $ref, and the kind does not.
var checkCases = map[string]checkCase{
	"01 unsafe var":                              {policy: "p := 1\nq := x", rule: "p", want: []string{"error: policy.rego:3: var x is unsafe"}},
	"02 recursion":                               {policy: "p := 1\nq if r\nr if q", rule: "p", want: []string{"error: policy.rego:3: rule data.gen.q is recursive: data.gen.q -> data.gen.r -> data.gen.q (the first of 2 errors)"}},
	"03 type error":                              {policy: "p := 1\nq := count(1)", rule: "p", want: []string{"error: policy.rego:3: count: invalid argument(s)"}},
	"04 undefined function, which passes":        {policy: "p := 1\nq := foo(1)", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"05 unused import, refused only by --strict": {policy: "import data.x\np := 1", rule: "p", want: []string{"policy.rego:3=1 key p"}},
	"06 unused var, refused only by --strict":    {policy: "p := 1\nq if {\n  y := 1\n  true\n}", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"07 deprecated built in":                     {policy: "p := 1\nq := any([true])", rule: "p", want: []string{"error: policy.rego:3: deprecated built-in function calls in expression: any"}},
	"08 complete rule beside a set":              {policy: "p := 1\np contains 1", rule: "p", want: []string{"error: policy.rego:2: conflicting rules data.gen.p found"}},
	"09 two defaults":                            {policy: "default p := 1\ndefault p := 2", rule: "p", want: []string{"error: policy.rego:1: multiple default rules data.gen.p found at policy.rego:2, policy.rego:3"}},
	"10 ref head beside its prefix":              {policy: "p.q := 1\np := {\"q\": 2}", rule: "p.q", want: []string{"error: policy.rego:3: rule data.gen.p conflicts with: rule data.gen.p.q at policy.rego:2"}},
	"11 a key of a constant object":              {policy: "p := {\"q\": 2}", rule: "p.q", want: []string{`policy.rego:2={"q": 2} (not literal) key p.q`}},
	"12 1 beside 1.0":                            {policy: "p := 1\np := 1.0", rule: "p", want: []string{"policy.rego:2=1 key p", "policy.rego:3=1.0 key p"}},
	"13 a number past float64":                   {policy: "p := 1e400", rule: "p", want: []string{"policy.rego:2=1e400 key p"}},
	"14 an element twice":                        {policy: "p contains \"a\"\np contains \"a\"", rule: "p", want: []string{"policy.rego:2=a key p", "policy.rego:3=a key p"}},
	"15 an import shadowing another":             {policy: "import rego.v1\nimport data.a as x\nimport data.b as x\np := 1", rule: "p", want: []string{"error: policy.rego:4: import must not shadow import data.a as x"}},
	"16 a bad import root":                       {policy: "import foo.bar\np := 1", rule: "p", want: []string{"error: policy.rego:2: unexpected import path, must begin with one of: {data, future, input, rego}, got: foo (hint: if this is unexpected, try updating OPA)"}},
	"17 a bad annotation scope":                  {policy: "# METADATA\n# scope: nonsense\np := 1", rule: "p", want: []string{"error: policy.rego:2: invalid annotation scope 'nonsense'. Use one of 'rule', 'document', 'package', or 'subpackages'"}},
	"18 arity":                                   {policy: "p := 1\nf(x) := x\ng := f(1, 2)", rule: "p", want: []string{"error: policy.rego:4: data.gen.f: too many arguments"}},
	"19 a rule shadowing input":                  {policy: "p := 1\ninput := 2", rule: "p", want: []string{"error: policy.rego:3: rules must not shadow input (use a different rule name)"}},
	"20 a match error":                           {policy: "p := 1\nq := 1 if {\n  1 == \"a\"\n}", rule: "p", want: []string{"error: policy.rego:4: match error"}},
	"21 concat of numbers":                       {policy: "p := 1\nq := concat(1, 2)", rule: "p", want: []string{"error: policy.rego:3: concat: invalid argument(s)"}},
	"22 a ref into a number":                     {policy: "p := 1\nq := input.x.y + 1\ns := q.z", rule: "p", want: []string{"error: policy.rego:4: undefined ref: data.gen.q.z"}},
	"23 a composite object":                      {policy: "p := {\"a\": 1, \"b\": [1, 2], \"c\": {3}}", rule: "p", want: []string{"policy.rego:2=1 key a", "policy.rego:2=[1,2] key b", "policy.rego:2=[3] key c"}},
	"24 an else after true":                      {policy: "p := 1 if true\nelse := 2", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"25 a ref into the rule":                     {policy: "p := 1\nq := p.x", rule: "p", want: []string{"error: policy.rego:3: undefined ref: data.gen.p.x"}},
	"26 two ref heads":                           {policy: "p.q := 1\np.r := 2", rule: "p", want: []string{"policy.rego:2=1 key q", "policy.rego:3=2 key r"}},
	"27 some in, unused var":                     {policy: "p := 1\nr contains x if {\n  some x in [1]\n  y := x\n}", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"28 a rule reading itself":                   {policy: "p := 1\nq := v if {\n  v := data.gen.q\n}", rule: "p", want: []string{"error: policy.rego:3: rule data.gen.q is recursive: data.gen.q -> data.gen.q"}},
	"29 a deeper ref into a number":              {policy: "p := 1\nq := data.gen.p.r.s", rule: "p", want: []string{"error: policy.rego:3: undefined ref: data.gen.p.r.s"}},
	"30 -0 beside 0":                             {policy: "p := -0\np := 0", rule: "p", want: []string{"policy.rego:2=-0 key p", "policy.rego:3=0 key p"}},
	"31 a package beside a rule":                 {policy: "p := {\"q\": 1}", extra: "package gen.p\nq := 2", rule: "p", want: []string{"error: policy.rego:1: package gen.p conflicts with rule p defined at policy.rego:2 (the first of 2 errors)"}},
	"32 a template string, then 2000 levels":     {policy: "p := 1\nq if { z := $\"a\"; w := " + nested(2000) + " }", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"33 2000 levels":                             {policy: "p := 1\nq if { w := " + nested(2000) + " }", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"34 an unsafe var in another file":           {policy: "import data.gen.lib\np := 1", extra: "package gen.lib\nx := y", rule: "p", want: []string{"error: extra.rego:2: var y is unsafe"}},
	"v01 an inline schema, a type error":         {policy: "p := 1\n# METADATA\n# schemas:\n#   - input: {type: object, properties: {x: {type: string}}}\nr if { input.x + 1 > 0 }", rule: "p", want: []string{schemasRefused}},
	"v02 print of an undeclared var":             {policy: "p := 1\nr if { print(y) }", rule: "p", want: []string{"error: policy.rego:3: var y is undeclared"}},
	"v03 a schema's $ref to a URL":               {policy: "p := 1\n# METADATA\n# schemas:\n#   - input: {\"$ref\": \"http://127.0.0.1:9/s.json\"}\nr if { input.x }", rule: "p", want: []string{schemasRefused}},
	"v04 a schema's $ref to a file":              {policy: "p := 1\n# METADATA\n# schemas:\n#   - input: {\"$ref\": \"file:///etc/hostname\"}\nr if { input.x }", rule: "p", want: []string{schemasRefused}},
	"v07 a document scope schema":                {policy: "p := 1\n# METADATA\n# scope: document\n# schemas:\n#   - input.x: {type: string}\nr if { input.x == 1 }", rule: "p", want: []string{schemasRefused}},
	"v09 print of input":                         {policy: "p := 1\nr if { print(input.x) }", rule: "p", want: []string{"policy.rego:2=1 key p"}},
	"v10 a schema for a rule of data":            {policy: "p := 1\n# METADATA\n# schemas:\n#   - data.gen.q: {type: string}\nr if { data.gen.q + 1 > 0 }\nq := 2", rule: "p", want: []string{schemasRefused}},
	"v11 a schema, then METADATA on the rule":    {policy: "# METADATA\n# title: the constant\np := 1\n# METADATA\n# schemas:\n#   - input: {type: object, properties: {x: {type: string}}}\nr if { input.x + 1 > 0 }", rule: "p", want: []string{"error: policy.rego:5: " + schemasText}},
	"v12 a $schema, which opa check accepts":     {policy: "p := 1\n# METADATA\n# schemas:\n#   - input: {\"$schema\": \"http://json-schema.org/draft-07/schema#\", type: object}\nr if { input.x }", rule: "p", want: []string{schemasRefused}},
	"v13 a schema path, which opa check accepts": {policy: "p := 1\n# METADATA\n# schemas:\n#   - input: schema.foo\nr if { input.x }", rule: "p", want: []string{schemasRefused}},
}

// schemasText is the refusal of a module whose METADATA declares schemas,
// and schemasRefused that refusal at line 3 of policy.rego.
const (
	schemasText    = "the METADATA block declares schemas, which the plugin refuses: errata does not type check against annotation schemas, as opa check and opa eval do"
	schemasRefused = "error: policy.rego:3: " + schemasText
)

// nested is an array nested n levels deep.
func nested(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }

// Differential, by hand: the kind refuses a module set opa check refuses,
// at the compiler's first error, and reads one it accepts as opa eval
// does (checkCases). Planted breaks: compile passing every module, which
// read case 01; the compiler refusing an undefined function, which
// refused case 04; relate taking a head that is a prefix of the rule
// named as unrelated, which gave case 11 no value; the compiler without
// print statements, which read v02; schemaBlock finding none, which
// read v01, v03, v04, v07, v10 to v13.
func TestTheKindRefusesWhatOPACheckRefuses(t *testing.T) {
	for name, c := range checkCases {
		files := []wire.File{accepttest.File("policy.rego", "package gen\n"+c.policy+"\n")}
		if c.extra != "" {
			files = append(files, accepttest.File("extra.rego", c.extra+"\n"))
		}
		got := shown(extractSpec(t, ruleSpec(c.rule), files...))
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("case %s: got\n  %s\nwant\n  %s", name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
		}
	}
	if len(checkCases) != 44 {
		t.Fatalf("%d cases, want the review's 34 and the verify round's 10", len(checkCases))
	}
}

// A rule that calls a function OPA does not know passes the compile and
// is not literal, and a rule beside it still is. Planted break: the
// compiler refusing an undefined function, which refused both.
func TestAnUnknownFunctionIsNotLiteral(t *testing.T) {
	policy := rego("package p\nimport rego.v1\nlimit := 3\nresponse := external_data({\"provider\": \"p\", \"keys\": [\"k\"]})\nallow if { external_data({}) }\n")
	same(t, extractSpec(t, ruleSpec("limit"), policy), "p.rego:3=3 key limit")
	same(t, extractSpec(t, ruleSpec("response"), policy), `p.rego:4=external_data({"provider": "p", "keys": ["k"]}) (not literal) key response`)
	same(t, extractSpec(t, ruleSpec("allow"), policy), "p.rego:5=true (not literal) key allow")
}

// A METADATA schema annotation is never loaded: a module that declares
// one is refused at the block's line, in a .rego file and in a template,
// before the compiler runs; and the compiler type checks with annotations
// only under WithUseTypeCheckAnnotations, which the package may not call.
// Planted break: schemaBlock finding none, which read 3 in both.
func TestASchemaAnnotationIsNeverLoaded(t *testing.T) {
	policy := rego("package p\n\n# METADATA\n# schemas:\n#   - input: {\"$ref\": \"http://127.0.0.1:9/schema.json\"}\nlimit := 3\n")
	same(t, extractSpec(t, ruleSpec("limit"), policy), "error: p.rego:3: "+schemasText)
	tmpl := accepttest.File("t.yaml", "apiVersion: templates.gatekeeper.sh/v1\nkind: ConstraintTemplate\nmetadata:\n  name: k\nspec:\n  targets:\n    - target: admission.k8s.gatekeeper.sh\n      rego: |\n        package k\n        # METADATA\n        # schemas:\n        #   - input: schema.k\n        limit := 3\n")
	same(t, extractSpec(t, ruleSpec("limit"), tmpl), "error: t.yaml:10: spec.targets[0].rego: "+schemasText)
}
