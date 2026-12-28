//go:build ignore

// Command gen writes the policies the rego kind's oracle asks opa about,
// and merges opa's answers into the file the tests replay. From
// internal/ext/rego/testdata/oracle:
//
//	go run gen.go cases <dir>              # write <dir>/<n>/policy.rego, args.txt and rules.txt
//	sh oracle.sh <dir> >answers.txt        # in a pod of openpolicyagent/opa:1.23.3-debug
//	go run gen.go merge <dir> answers.txt  # write ../oracle.json
//
// The cases are seeded, so a run writes the same files. Each case is one
// module of package gen, in Rego v1 or v0, whose rules r0, r1, ... take
// the forms a policy writes: constants, defaults, partial sets and
// objects, ref heads, else chains, calls, comprehensions and rules that
// read input, with some cases broken on purpose: two values for a
// complete rule, a body v1 refuses, a keyword v0 does not know, a rule
// OPA's compiler refuses (uncompiled); and every tenth case declares
// schemas in a METADATA block (schemaBlocks), which the kind refuses.
// The answer is whether opa parses the module, whether opa check accepts
// it, and what opa eval prints for data with no input; when data fails,
// what it prints for each rule alone, or that the rule failed.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// tcase is one case: the module, its syntax, the rules it defines, and
// opa's answers.
type tcase struct {
	Policy  string                     `json:"policy"`
	V0      bool                       `json:"v0,omitempty"`
	Rules   []string                   `json:"rules"`
	Parsed  bool                       `json:"parsed"`
	Checked bool                       `json:"checked"`
	Output  json.RawMessage            `json:"output,omitempty"`
	Failed  bool                       `json:"failed,omitempty"`
	Each    map[string]json.RawMessage `json:"each,omitempty"`
	Fails   []string                   `json:"fails,omitempty"`
	Schemas bool                       `json:"schemas,omitempty"`
}

const count = 700

// schemaEvery is how often a case declares schemas: every schemaEvery-th
// case takes the next of schemaBlocks, so the cases between keep the
// modules they had before the shapes came.
const schemaEvery = 10

// schemaBlocks are the METADATA blocks that declare schemas, each of a
// shape the kind refuses (read.go, schemaBlock): a definition
// inline, a $ref to a URL and to a file, a $schema, a path under schema,
// a document scope, a path into data, and, written before the package, a
// package scope.
var schemaBlocks = []string{
	"# METADATA\n# schemas:\n#   - input: {type: object, properties: {a: {type: string}}}\n",
	"# METADATA\n# schemas:\n#   - input: {\"$ref\": \"http://127.0.0.1:9/s.json\"}\n",
	"# METADATA\n# schemas:\n#   - input: {\"$ref\": \"file:///etc/hostname\"}\n",
	"# METADATA\n# schemas:\n#   - input: {\"$schema\": \"http://json-schema.org/draft-07/schema#\", type: object}\n",
	"# METADATA\n# schemas:\n#   - input: schema.foo\n",
	"# METADATA\n# scope: document\n# schemas:\n#   - input.a: {type: string}\n",
	"# METADATA\n# schemas:\n#   - data.gen.r1: {type: string}\n",
	"# METADATA\n# scope: package\n# schemas:\n#   - input: {type: object}\n",
}

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "cases":
		check(writeCases(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == "merge":
		check(merge(os.Args[3]))
	default:
		fmt.Fprintln(os.Stderr, "usage: go run gen.go cases <dir> | merge <dir> <answers>")
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// all is every case, in order.
func all() []tcase {
	r := rand.New(rand.NewSource(318))
	out := make([]tcase, count)
	for i := range out {
		c := &g{r: r, v0: r.Intn(3) == 0}
		if i%schemaEvery == schemaEvery-1 {
			c.schema = schemaBlocks[i/schemaEvery%len(schemaBlocks)]
		}
		out[i] = c.module()
	}
	return out
}

// writeCases writes each case's policy.rego, args.txt, the arguments opa
// takes for its syntax, and rules.txt, its rules, under dir/<n>.
func writeCases(dir string) error {
	for i, c := range all() {
		d := filepath.Join(dir, strconv.Itoa(i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, "policy.rego"), []byte(c.Policy), 0o644); err != nil {
			return err
		}
		args := ""
		if c.V0 {
			args = "--v0-compatible\n"
		}
		if err := os.WriteFile(filepath.Join(d, "args.txt"), []byte(args), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, "rules.txt"), []byte(strings.Join(c.Rules, "\n")+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// merge reads the answers oracle.sh prints, "<case> <parsed|unparsed>
// <checked|unchecked> ok <base64>" or "... failed" for each case, and
// after a failed one "<case> rule <rule> ok <base64>" or "<case> rule
// <rule> failed" for each of its rules, into ../oracle.json.
func merge(answers string) error {
	cases := all()
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	seen := map[int]bool{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 4 {
			return fmt.Errorf("answer %q", s.Text())
		}
		i, err := strconv.Atoi(fields[0])
		if err != nil || i < 0 || i >= len(cases) {
			return fmt.Errorf("answer %q", s.Text())
		}
		if fields[1] == "rule" {
			if err := mergeRule(&cases[i], fields[2:]); err != nil {
				return fmt.Errorf("answer %q: %w", s.Text(), err)
			}
			continue
		}
		seen[i] = true
		cases[i].Parsed = fields[1] == "parsed"
		cases[i].Checked = fields[2] == "checked"
		switch {
		case fields[3] == "failed" && len(fields) == 4:
			cases[i].Failed = true
		case fields[3] == "ok" && len(fields) == 5:
			out, err := decode(fields[4])
			if err != nil || out == nil {
				return fmt.Errorf("case %d: opa printed no JSON for data", i)
			}
			cases[i].Output = out
		default:
			return fmt.Errorf("answer %q", s.Text())
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	if len(seen) != len(cases) {
		return fmt.Errorf("%d answers for %d cases", len(seen), len(cases))
	}
	data, err := json.MarshalIndent(cases, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("..", "oracle.json"), append(data, '\n'), 0o644)
}

// mergeRule reads the answer for one rule of a case whose data failed:
// "<rule> ok <base64>", its value in an array of one, or "<rule> ok"
// alone when opa leaves it undefined and prints nothing; or "<rule>
// failed".
func mergeRule(c *tcase, fields []string) error {
	switch {
	case len(fields) == 2 && fields[1] == "failed":
		c.Fails = append(c.Fails, fields[0])
	case len(fields) == 2 && fields[1] == "ok":
	case len(fields) == 3 && fields[1] == "ok":
		out, err := decode(fields[2])
		if err != nil {
			return err
		}
		if c.Each == nil {
			c.Each = map[string]json.RawMessage{}
		}
		var one []json.RawMessage
		if err := json.Unmarshal(out, &one); err != nil || len(one) != 1 {
			return fmt.Errorf("opa printed %s, not an array of one value", out)
		}
		c.Each[fields[0]] = one[0]
	default:
		return fmt.Errorf("a rule's answer is <rule> ok <base64> or <rule> failed")
	}
	return nil
}

// decode is the JSON a base64 field holds, nil for an empty output.
func decode(field string) (json.RawMessage, error) {
	out, err := base64.StdEncoding.DecodeString(field)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	if !json.Valid(out) {
		return nil, fmt.Errorf("opa printed no JSON: %q", out)
	}
	return json.RawMessage(out), nil
}

// g writes one case's module.
type g struct {
	r      *rand.Rand
	v0     bool
	kw     bool // a v0 module imports if and contains, so it may write them
	b      strings.Builder
	rules  []string
	schema string // a METADATA block of schemaBlocks, or ""
}

// module writes the case: a package, imports, and two to six rules, the
// first after the case's schema block, which a package scope puts before
// the package.
func (g *g) module() tcase {
	pkgScope := strings.Contains(g.schema, "scope: package")
	if pkgScope {
		g.b.WriteString(g.schema)
	}
	g.b.WriteString("package gen\n\n")
	g.imports()
	for i := range 2 + g.r.Intn(5) {
		name := "r" + strconv.Itoa(i)
		g.rules = append(g.rules, name)
		if i == 0 && !pkgScope {
			g.b.WriteString(g.schema)
		}
		g.rule(name)
		g.b.WriteString("\n")
	}
	return tcase{Policy: g.b.String(), V0: g.v0, Rules: g.rules, Schemas: g.schema != ""}
}

// imports writes the imports a module of its syntax may take: rego.v1,
// which v0 reads to take v1's keywords, and future.keywords, which v1
// accepts and v0 needs for if, contains, in and every.
func (g *g) imports() {
	switch g.r.Intn(4) {
	case 0:
		g.b.WriteString("import rego.v1\n\n")
		g.kw = true
	case 1:
		g.b.WriteString("import future.keywords\n\n")
		g.kw = true
	case 2:
		g.b.WriteString("import future.keywords.if\nimport future.keywords.contains\n\n")
		g.kw = true
	}
}

// rule writes one rule named name in one of the forms.
func (g *g) rule(name string) {
	w := func(format string, args ...any) { fmt.Fprintf(&g.b, format, args...) }
	switch g.r.Intn(19) {
	case 0, 1, 2: // a complete rule, a constant
		w("%s %s %s\n", name, g.assign(), g.constant(2))
	case 3: // a constant with a body that always holds
		w("%s %s %s %s\n", name, g.assign(), g.constant(2), g.body("true"))
	case 4: // a value read from input
		w("%s %s input.%s\n", name, g.assign(), g.pick("a", "b", "x"))
	case 5: // a default and a definition that reads input
		w("default %s %s %s\n", name, g.assign(), g.constant(1))
		w("%s %s %s %s\n", name, g.assign(), g.constant(1), g.body("input.a"))
	case 6: // a default alone
		w("default %s %s %s\n", name, g.assign(), g.constant(1))
	case 7: // a partial set of constants, over definitions
		for range 1 + g.r.Intn(3) {
			g.element(name, g.scalar(), "true")
		}
	case 8: // a partial set with an element bound in the body
		g.element(name, "x", "x := [1, 2][_]")
	case 9: // a partial object of constants
		for range 1 + g.r.Intn(3) {
			g.entry(name, g.scalar(), g.constant(1))
		}
	case 10: // ref heads, one key deeper or two
		if g.v0 {
			w("%s %s %s\n", name, g.assign(), g.constant(2))
			break
		}
		w("%s.a := %s\n", name, g.constant(1))
		w("%s.%s := %s\n", name, g.pick("b", "c.d", "a"), g.constant(1))
	case 11: // an else chain
		w("%s %s %s %s else %s %s\n", name, g.assign(), g.constant(1), g.body(g.pick("input.a", "true", "false")), g.assign(), g.constant(1))
	case 12: // a call, with or without the clock
		w("%s %s %s\n", name, g.assign(), g.pick("count([1, 2])", "concat(\"/\", [\"a\", \"b\"])", "time.now_ns() > 0", "upper(\"x\")"))
	case 13: // a comprehension
		w("%s %s %s\n", name, g.assign(), g.pick("[x | x := [1, 2][_]]", "{x | x := [3][_]}", "{k: 1 | k := \"a\"}"))
	case 14: // two definitions of a complete rule, equal or not
		v := g.constant(1)
		w("%s %s %s\n%s %s %s\n", name, g.assign(), v, name, g.assign(), g.pick(v, g.constant(1)))
	case 15: // a function, not in data
		w("%s(x) := x\n", name)
	case 16: // a module v1 or v0 refuses
		w("%s\n", g.pick(name+" { true }", name+"[x] { x := 1 }", name+" contains 1 if true", name+" := 1 if { true", "default "+name+" := input.x"))
	case 17: // a module that parses and OPA's compiler refuses
		g.uncompiled(name)
	default: // a rule with a body that does not always hold
		w("%s %s %s %s\n", name, g.assign(), g.constant(1), g.body(g.pick("1 == 1", "false", "not input.a", "x := 1")))
	}
}

// uncompiled writes a rule that parses and that OPA's compiler refuses:
// an unsafe variable, a type error, a recursion, two defaults, a set
// beside a complete rule, a ref into a number, and in v1 a deprecated
// built in and a ref head beside its prefix. A call to a function OPA does
// not know is left out: opa check refuses it, and the kind passes it by
// the owner's choice (check_test.go, case 04).
func (g *g) uncompiled(name string) {
	w := func(format string, args ...any) { fmt.Fprintf(&g.b, format, args...) }
	switch n := g.r.Intn(8); {
	case n == 0:
		w("%s := x\n", name)
	case n == 1:
		w("%s := count(1)\n", name)
	case n == 2:
		w("%s := v %s\n", name, g.body("v := data.gen."+name))
	case n == 3:
		w("default %s := 1\ndefault %s := 2\n", name, name)
	case n == 4:
		w("%s := 1\n", name)
		g.element(name, "1", "true")
	case n == 5 || g.v0:
		w("%s := 1\n%s_ref := %s.x\n", name, name, name)
	case n == 6:
		w("%s := any([true])\n", name)
	default:
		w("%s.a := 1\n%s := {\"a\": 2}\n", name, name)
	}
}

// assign is how a rule's value is assigned: := or, in v0, = too.
func (g *g) assign() string {
	if g.v0 && g.r.Intn(2) == 0 {
		return "="
	}
	return ":="
}

// body is a body holding expr, as the syntax writes it.
func (g *g) body(expr string) string {
	if g.v0 && !g.kw {
		return "{ " + expr + " }"
	}
	return "if { " + expr + " }"
}

// element writes a partial set's element x with a body holding expr.
func (g *g) element(name, x, expr string) {
	if g.v0 && !g.kw {
		fmt.Fprintf(&g.b, "%s[%s] { %s }\n", name, x, expr)
		return
	}
	fmt.Fprintf(&g.b, "%s contains %s if { %s }\n", name, x, expr)
}

// entry writes a partial object's entry k: v.
func (g *g) entry(name, k, v string) {
	if g.v0 && !g.kw {
		fmt.Fprintf(&g.b, "%s[%s] = %s { true }\n", name, k, v)
		return
	}
	fmt.Fprintf(&g.b, "%s[%s] := %s\n", name, k, v)
}

// constant is a constant nested at most depth levels.
func (g *g) constant(depth int) string {
	if depth == 0 || g.r.Intn(2) == 0 {
		return g.scalar()
	}
	n := g.r.Intn(4)
	parts := make([]string, n)
	switch g.r.Intn(4) {
	case 0:
		for i := range parts {
			parts[i] = g.constant(depth - 1)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case 1:
		for i := range parts {
			parts[i] = g.constant(depth - 1)
		}
		if n == 0 {
			return "set()"
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case 2:
		for i := range parts {
			parts[i] = g.scalar() + ": " + g.constant(depth-1)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return `{"a": 1, "a": 2}`
}

// scalar is a scalar as Rego writes it.
func (g *g) scalar() string {
	return g.pick(`"ghcr.io"`, `"docker.io"`, `"a\"b"`, "`raw\\n`", `"é"`, "1", "-2", "1.5", "1.0", "1e3", "true", "false", "null", `"1"`)
}

// pick is one of options.
func (g *g) pick(options ...string) string { return options[g.r.Intn(len(options))] }
