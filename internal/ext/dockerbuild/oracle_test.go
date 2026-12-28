package dockerbuild

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/bake.txtar holds bake definitions drawn from a fixed
// seed, each one or two files, with what docker buildx bake v0.39.1
// printed of every target (--print) and listed of every variable (--list
// type=variables,format=json). The first bakeCases ran with no variable in
// buildx's environment, and the bakeEnvCases after them, drawn from a seed
// of their own, with the variables each case's env part sets. buildx is
// not in the CI image, so its answers are committed. They are written
// again in three steps: TestRegenerateBakeOracle with
// ERRATA_BAKE_CASES=<dir> writes each case's files into <dir>/<case>/,
// with its targets in <dir>/<case>/targets and its environment in
// <dir>/<case>/env; a pod runs buildx in each case's directory, with the
// bake files in the order of their names and no other variable in its
// environment, and writes <case>/print and <case>/vars beside them; and
// the test with ERRATA_BAKE_ANSWERS=<dir> reads those back into the
// corpus.
const bakeCorpus = "testdata/bake.txtar"

// bakeCases is how many cases of the corpus ran with no variable in the
// environment, and bakeEnvCases how many ran with some set.
const bakeCases, bakeEnvCases = 300, 100

// What the kind gives of each target's attributes and each variable
// agrees with what buildx printed: a value the kind calls literal is the
// one buildx resolved, a list or a map of literal values is the whole of
// buildx's, and an attribute buildx left out has no value. A not literal
// value says nothing, and nor does one whose condition names a variable
// the case's environment sets. A definition buildx refuses with no
// variable set, the kind refuses too; with some set, buildx's refusal and
// the kind's say nothing. Planted breaks: merge replacing a map as a
// whole; normalize keeping repeated tags; overrides naming no variable,
// which left values the environment replaced without their condition.
func TestBakeAgreesWithBuildx(t *testing.T) {
	a, err := txtar.ParseFile(bakeCorpus)
	if err != nil {
		t.Fatal(err)
	}
	cases := bakeCasesOf(a)
	if len(cases) != bakeCases+bakeEnvCases {
		t.Fatalf("the corpus holds %d cases, want %d", len(cases), bakeCases+bakeEnvCases)
	}
	var all, under agreement
	for _, c := range cases {
		got := c.agree(t)
		all.add(got)
		if len(c.env) > 0 {
			under.add(got)
		}
	}
	t.Logf("compared %d attributes and variables, %d of them literal; with variables set, %d compared, %d literal, %d replaced", all.compared, all.literal, under.compared, under.literal, under.replaced)
	if all.literal < all.compared/2 {
		t.Fatalf("only %d of %d values compared are literal, too few to hold the kind", all.literal, all.compared)
	}
	if under.literal < under.compared/4 || under.replaced < under.compared/10 {
		t.Fatalf("with variables set, %d of %d values compared are literal and %d replaced, too few to hold the conditions", under.literal, under.compared, under.replaced)
	}
}

// agreement counts what agree compared: the values, the literal ones
// among them, and those the case's environment replaced, whose condition
// names a variable it sets.
type agreement struct{ compared, literal, replaced int }

// add adds b's counts to a's.
func (a *agreement) add(b agreement) {
	a.compared, a.literal, a.replaced = a.compared+b.compared, a.literal+b.literal, a.replaced+b.replaced
}

// bakeCase is one case of the corpus: its files, the names of its
// targets, and buildx's answers, or its error.
type bakeCase struct {
	name    string
	files   []wire.File
	targets []string
	env     map[string]bool // the variables buildx's environment set
	print   string
	vars    string
}

// bakeCasesOf reads the cases of a, in order.
func bakeCasesOf(a *txtar.Archive) []*bakeCase {
	byName := map[string]*bakeCase{}
	var out []*bakeCase
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, "/")
		c := byName[name]
		if c == nil {
			c = &bakeCase{name: name}
			byName[name] = c
			out = append(out, c)
		}
		switch part {
		case "targets":
			c.targets = strings.Fields(string(f.Data))
		case "env":
			c.env = map[string]bool{}
			for _, kv := range strings.Fields(string(f.Data)) {
				name, _, _ := strings.Cut(kv, "=")
				c.env[name] = true
			}
		case "print":
			c.print = string(f.Data)
		case "vars":
			c.vars = string(f.Data)
		default:
			c.files = append(c.files, wire.File{Path: part, Data: f.Data})
		}
	}
	return out
}

// printed is the part of buildx's --print the kind is compared with.
type printed struct {
	Target map[string]map[string]any `json:"target"`
}

// listed is one variable of buildx's --list type=variables.
type listed struct {
	Name  string  `json:"name"`
	Type  string  `json:"type"`
	Value *string `json:"value"`
}

// agree fails t where the kind and buildx disagree on c, and returns what
// it compared.
func (c *bakeCase) agree(t *testing.T) (n agreement) {
	t.Helper()
	if strings.HasPrefix(c.print, "error: ") {
		if len(c.env) > 0 {
			return n
		}
		for _, name := range c.targets {
			if ext.Extract(t, fmt.Sprintf(`{"target": %q, "key": "context"}`, name), c.files...).Error != nil {
				return n
			}
		}
		t.Errorf("%s: buildx refuses it, %s, and the kind reads every target\n%s", c.name, strings.TrimSpace(c.print), c.dump())
		return n
	}
	var p printed
	if err := json.Unmarshal([]byte(c.print), &p); err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	for _, name := range c.targets {
		for _, attr := range readAttrNames() {
			n.add(c.agreeOn(t, name, attr, p.Target[name][attr]))
		}
	}
	var vars []listed
	if err := json.Unmarshal([]byte(c.vars), &vars); err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	for _, v := range vars {
		if v.Value == nil || strings.HasPrefix(v.Type, "list") {
			continue
		}
		got := ext.Extract(t, fmt.Sprintf(`{"variable": %q}`, v.Name), c.files...)
		n.compared++
		if len(got.Values) == 1 && c.replaced(got.Values[0]) {
			n.replaced++
		}
		if len(got.Values) == 1 && c.literal(got.Values[0]) {
			n.literal++
			if *got.Values[0].Text != *v.Value {
				t.Errorf("%s: variable %s: the kind gives %q, buildx %q\n%s", c.name, v.Name, *got.Values[0].Text, *v.Value, c.dump())
			}
		}
	}
	return n
}

// literal reports whether v is a value buildx's answer for c must hold:
// literal, and with no condition that names a variable c's environment
// sets.
func (c *bakeCase) literal(v wire.Value) bool { return !v.NotLiteral && !c.replaced(v) }

// replaced reports whether v's condition names a variable c's environment
// sets, as the kind's condition lists the variables after "sets ".
func (c *bakeCase) replaced(v wire.Value) bool {
	if v.Condition == nil {
		return false
	}
	_, names, ok := strings.Cut(*v.Condition, bakeEnv)
	if !ok {
		return false
	}
	for _, name := range strings.FieldsFunc(strings.ReplaceAll(names, " or ", ", "), func(r rune) bool { return r == ',' || r == ' ' }) {
		if c.env[name] {
			return true
		}
	}
	return false
}

// agreeOn compares the kind's attr of the target name with want, what
// buildx printed of it, nil when it printed none.
func (c *bakeCase) agreeOn(t *testing.T, name, attr string, want any) (n agreement) {
	t.Helper()
	key := attr
	if readAttrs[attr] != str {
		key += "[*]"
	}
	got := ext.Extract(t, fmt.Sprintf(`{"target": %q, "key": %q}`, name, key), c.files...)
	if got.Error != nil {
		if len(c.env) == 0 {
			t.Errorf("%s: target %s %s: the kind refuses it, %s, and buildx printed %v\n%s", c.name, name, attr, *got.Error, want, c.dump())
		}
		return n
	}
	all := true
	var texts []string
	byKey := map[string]string{}
	for _, v := range got.Values {
		all = all && c.literal(v)
		texts = append(texts, *v.Text)
		if c.literal(v) && readAttrs[attr] >= strMap {
			byKey[*v.Key] = *v.Text
		}
	}
	if slices.ContainsFunc(got.Values, c.replaced) {
		n.replaced = 1
	}
	n.compared = 1
	if !all {
		want := asStrings(want, attr)
		for k, v := range byKey {
			if want[k] != v {
				t.Errorf("%s: target %s %s.%s: the kind gives %q, buildx %q\n%s", c.name, name, attr, k, v, want[k], c.dump())
			}
		}
		return n
	}
	var have string
	switch w := want.(type) {
	case nil:
		have = ""
	case string:
		have = w
	case []any:
		have = strings.Join(stringsOf(w), "\n")
	case map[string]any:
		have = joinMap(asStrings(w, attr))
	}
	mine := strings.Join(texts, "\n")
	if readAttrs[attr] >= strMap {
		mine = joinMap(byKey)
	}
	if mine != have {
		t.Errorf("%s: target %s %s: the kind gives\n  %q\nbuildx\n  %q\n%s", c.name, name, attr, mine, have, c.dump())
	}
	n.literal = 1
	return n
}

// asStrings is a map buildx printed as strings, its escaped $${ and %%{
// read as ${ and %{ in args and labels, as buildx escapes them for --print
// (Target.MarshalJSON in bake.go).
func asStrings(w any, attr string) map[string]string {
	out := map[string]string{}
	m, _ := w.(map[string]any)
	for k, v := range m {
		s := fmt.Sprint(v)
		if attr == "args" || attr == "labels" {
			s = strings.NewReplacer("$${", "${", "%%{", "%{").Replace(s)
		}
		out[k] = s
	}
	return out
}

// stringsOf is a list buildx printed, as strings.
func stringsOf(l []any) []string {
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = fmt.Sprint(v)
	}
	return out
}

// joinMap is m as sorted key=value lines.
func joinMap(m map[string]string) string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// dump shows c's files for a failure.
func (c *bakeCase) dump() string {
	var b strings.Builder
	for _, f := range c.files {
		b.WriteString("-- " + f.Path + " --\n" + string(f.Data))
	}
	return b.String()
}

// TestRegenerateBakeOracle writes the cases into ERRATA_BAKE_CASES, or
// the corpus from the cases and buildx's answers in ERRATA_BAKE_ANSWERS.
func TestRegenerateBakeOracle(t *testing.T) {
	out, in := os.Getenv("ERRATA_BAKE_CASES"), os.Getenv("ERRATA_BAKE_ANSWERS")
	if out == "" && in == "" {
		t.Skip("neither ERRATA_BAKE_CASES nor ERRATA_BAKE_ANSWERS names a directory")
	}
	r, re := rand.New(rand.NewPCG(96, 2)), rand.New(rand.NewPCG(96, 3))
	a := &txtar.Archive{Comment: []byte("What docker buildx bake v0.39.1 printed of generated definitions (TestRegenerateBakeOracle).\n")}
	for i := range bakeCases + bakeEnvCases {
		name := fmt.Sprintf("%03d", i)
		g := &bakeGen{r: r, kinds: map[string]string{}}
		if i >= bakeCases {
			g.r = re
		}
		files, targets := g.bake()
		files = append(files, wire.File{Path: "targets", Data: []byte(strings.Join(targets, " ") + "\n")})
		if i >= bakeCases {
			files = append(files, wire.File{Path: "env", Data: g.env()})
		}
		for _, f := range files {
			a.Files = append(a.Files, txtar.File{Name: name + "/" + f.Path, Data: f.Data})
			if out == "" {
				continue
			}
			if err := os.MkdirAll(filepath.Join(out, name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, name, f.Path), f.Data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, part := range []string{"print", "vars"} {
			if in == "" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(in, name, part))
			if err != nil {
				t.Fatal(err)
			}
			a.Files = append(a.Files, txtar.File{Name: name + "/" + part, Data: data})
		}
	}
	if in != "" {
		if err := os.WriteFile(bakeCorpus, txtar.Format(a), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// bake draws a bake definition: variables, typed and untyped, some with
// no default and some interpolating others; and targets, some inheriting
// earlier ones, set over one or two blocks, in an HCL file and an
// override in HCL or JSON. It returns the files and the names of the
// targets.
func (g *bakeGen) bake() ([]wire.File, []string) {
	r := g.r
	nvars := r.IntN(4)
	for i := range nvars {
		g.vars = append(g.vars, "V"+strconv.Itoa(i))
	}
	var hcl, over strings.Builder
	for i, v := range g.vars {
		g.variable(&hcl, i, v)
	}
	ntargets := 1 + r.IntN(3)
	var targets []string
	for i := range ntargets {
		targets = append(targets, "t"+strconv.Itoa(i))
	}
	jsonOver := r.IntN(3) == 0
	overTargets := map[string]map[string]string{}
	for i, name := range targets {
		fmt.Fprintf(&hcl, "target %q {\n", name)
		if i > 0 && r.IntN(2) == 0 {
			fmt.Fprintf(&hcl, "  inherits = [%q]\n", targets[r.IntN(i)])
		}
		g.attrs(&hcl, nil)
		hcl.WriteString("}\n")
		if r.IntN(3) == 0 {
			if jsonOver {
				overTargets[name] = map[string]string{}
				g.attrs(nil, overTargets[name])
			} else {
				fmt.Fprintf(&over, "target %q {\n", name)
				g.attrs(&over, nil)
				over.WriteString("}\n")
			}
		}
	}
	files := []wire.File{{Path: "docker-bake.hcl", Data: []byte(hcl.String())}}
	switch {
	case jsonOver && len(overTargets) > 0:
		var b strings.Builder
		b.WriteString("{\n  \"target\": {\n")
		names := slices.Sorted(func(yield func(string) bool) {
			for k := range overTargets {
				if !yield(k) {
					return
				}
			}
		})
		for i, name := range names {
			fmt.Fprintf(&b, "    %q: {\n", name)
			keys := slices.Sorted(func(yield func(string) bool) {
				for k := range overTargets[name] {
					if !yield(k) {
						return
					}
				}
			})
			for j, k := range keys {
				fmt.Fprintf(&b, "      %q: %s%s\n", k, overTargets[name][k], comma(j, len(keys)))
			}
			b.WriteString("    }" + comma(i, len(names)) + "\n")
		}
		b.WriteString("  }\n}\n")
		files = append(files, wire.File{Path: "docker-bake.override.json", Data: []byte(b.String())})
	case over.Len() > 0:
		files = append(files, wire.File{Path: "docker-bake.override.hcl", Data: []byte(over.String())})
	}
	return files, targets
}

// comma is "," after every item but the last of n.
func comma(i, n int) string {
	if i < n-1 {
		return ","
	}
	return ""
}

// bakeGen draws the parts of a definition. kinds holds what each
// variable is: attr for a top level attribute, typed for a variable block
// with a type, and block for one without.
type bakeGen struct {
	r     *rand.Rand
	vars  []string
	kinds map[string]string
}

// env draws the environment buildx runs a definition in, NAME=0 lines:
// each variable set with a chance of one in two, a top level attribute
// too, which the environment leaves as it is, and an untyped block's
// NAME_JSON besides, with a chance of one in four. A JSON 0 is no string
// and no bool, which a typed block would refuse, and 0 parses as every
// type the definition gives a variable.
func (g *bakeGen) env() []byte {
	var b strings.Builder
	for _, v := range g.vars {
		if g.r.IntN(2) == 0 {
			b.WriteString(v + "=0\n")
		}
		if g.kinds[v] == "block" && g.r.IntN(4) == 0 {
			b.WriteString(v + "_JSON=0\n")
		}
	}
	return []byte(b.String())
}

// variable writes the variable v, the i'th, which interpolates only
// earlier ones, so none refers to itself.
func (g *bakeGen) variable(b *strings.Builder, i int, v string) {
	r := g.r
	if r.IntN(4) == 0 {
		g.kinds[v] = "attr"
		fmt.Fprintf(b, "%s = %s\n", v, g.scalar(i))
		return
	}
	g.kinds[v] = "block"
	fmt.Fprintf(b, "variable %q {\n", v)
	switch r.IntN(5) {
	case 0:
		g.kinds[v] = "typed"
		b.WriteString("  type = string\n")
	case 1:
		g.kinds[v] = "typed"
		b.WriteString("  type = number\n")
		if r.IntN(4) > 0 {
			fmt.Fprintf(b, "  default = %s\n", []string{"1", "1.50", `"2"`, "-3"}[r.IntN(4)])
		}
		b.WriteString("}\n")
		return
	case 2:
		g.kinds[v] = "typed"
		b.WriteString("  type = bool\n")
		if r.IntN(4) > 0 {
			fmt.Fprintf(b, "  default = %s\n", []string{"true", "false", `"true"`}[r.IntN(3)])
		}
		b.WriteString("}\n")
		return
	}
	if r.IntN(5) > 0 {
		fmt.Fprintf(b, "  default = %s\n", g.scalar(i))
	}
	b.WriteString("}\n")
}

// scalar is a value for the i'th variable or a target: a string, which may
// interpolate one of the first i variables, a number or a bool.
func (g *bakeGen) scalar(i int) string {
	r := g.r
	switch r.IntN(6) {
	case 0:
		return []string{"1", "2.50", "true"}[r.IntN(3)]
	case 1, 2:
		if i > 0 {
			v := g.vars[r.IntN(i)]
			return strconv.Quote([]string{"${" + v + "}", "x-${" + v + "}", "${" + v + "}${" + v + "}"}[r.IntN(3)])
		}
	}
	return strconv.Quote([]string{"", "a", "b.c", "1.0", "$${raw}", "x y"}[r.IntN(6)])
}

// attrs writes a block's attributes, to b as HCL or to m as JSON.
func (g *bakeGen) attrs(b *strings.Builder, m map[string]string) {
	r := g.r
	set := func(name, text string) {
		if b != nil {
			fmt.Fprintf(b, "  %s = %s\n", name, text)
		} else {
			m[name] = text
		}
	}
	nv := len(g.vars)
	for _, attr := range readAttrNames() {
		if r.IntN(3) > 0 {
			continue
		}
		switch readAttrs[attr] {
		case str:
			set(attr, g.scalar(nv))
		case strList:
			var items []string
			for range r.IntN(4) {
				if attr == "platforms" {
					// bake refuses a platform containerd cannot parse.
					items = append(items, strconv.Quote([]string{"linux/amd64", "linux/arm64", "linux/arm/v7", ""}[r.IntN(4)]))
					continue
				}
				items = append(items, g.scalar(nv))
			}
			set(attr, "["+strings.Join(items, ", ")+"]")
		default:
			var items []string
			for range r.IntN(4) {
				k := []string{"A", "B", "C"}[r.IntN(3)]
				v := g.scalar(nv)
				if r.IntN(5) == 0 && attr != "contexts" {
					v = "null"
				}
				if b != nil {
					items = append(items, k+" = "+v)
				} else {
					items = append(items, strconv.Quote(k)+": "+v)
				}
			}
			if b != nil {
				set(attr, "{ "+strings.Join(dedupeKeys(items, " = "), ", ")+" }")
			} else {
				set(attr, "{"+strings.Join(dedupeKeys(items, ": "), ", ")+"}")
			}
		}
	}
}

// dedupeKeys keeps the first item of each key, since JSON refuses a key
// twice.
func dedupeKeys(items []string, sep string) []string {
	var out []string
	seen := map[string]bool{}
	for _, it := range items {
		k, _, _ := strings.Cut(it, sep)
		if !seen[k] {
			seen[k] = true
			out = append(out, it)
		}
	}
	return out
}
