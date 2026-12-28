package rego

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what opa said of
// it (testdata/oracle/oracle.sh asked it).
type oracleCase struct {
	Policy  string                     `json:"policy"`
	V0      bool                       `json:"v0"`
	Rules   []string                   `json:"rules"`
	Parsed  bool                       `json:"parsed"`
	Checked bool                       `json:"checked"`
	Output  json.RawMessage            `json:"output"`
	Failed  bool                       `json:"failed"`
	Each    map[string]json.RawMessage `json:"each"`
	Fails   []string                   `json:"fails"`
	Schemas bool                       `json:"schemas"`
}

// oracleTally counts how the kind's replies stood against opa's answers.
type oracleTally struct {
	agree, notLiteral, refused, schemas, unchecked, empty, failed, keyClash int
}

// Differential: for each of 700 generated modules (testdata/oracle), in
// Rego v1 and v0, the kind reads every rule as opa 1.23.3 evaluates it,
// with no input. A rule the kind marks not literal is allowed and
// counted; a literal value that differs from opa's, a value opa leaves
// undefined, and a module the kind refuses while opa check accepts it
// fail the test. Every module opa parse or opa check refuses, the kind
// refuses too. Where opa checks a module and fails to evaluate data as a
// whole, each rule is compared with opa's value of that rule alone, and a
// rule opa fails to evaluate alone, such as one that produces conflicting
// values, must give no literal value; opa 1.23.3 itself panics on two of
// the modules, each a partial object keyed both 1 and 1.0. Every module
// whose METADATA declares schemas, the kind refuses, whatever opa says.
// Planted breaks: constantBody holding for any body, which read r0 := 1
// if { false } as 1; an object's duplicate keys read as two entries,
// where opa keeps the last; compile passing every module, which read the
// modules opa check refuses; schemaBlock finding none, which read
// the modules that declare schemas.
func TestTheKindReadsWhatOPAEvaluates(t *testing.T) {
	data, err := os.ReadFile(path.Join("testdata", "oracle.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var n oracleTally
	for i, c := range cases {
		var out map[string]map[string]any
		if c.Output != nil {
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range c.Rules {
			spec := ruleSpec(name)
			if c.V0 {
				spec["syntax"] = syntaxV0
			}
			r := extractSpec(t, spec, rego(c.Policy))
			want, defined := out["gen"][name]
			if c.Failed {
				want, defined = c.ruleAlone(t, name)
			}
			msg := oracleCompare(&n, c, slices.Contains(c.Fails, name), r, want, defined)
			if msg != "" {
				t.Fatalf("case %d, rule %s: %s\n%s\nopa: %s %s\nkind: %q", i, name, msg, c.Policy, c.Output, c.Each[name], shown(r))
			}
		}
	}
	t.Logf("%d rules agree with opa, %d not literal, %d refused where opa parse refuses, %d for a schemas annotation, %d where opa check refuses, %d empty, %d failing in opa and not literal here, %d objects whose keys opa prints alike", n.agree, n.notLiteral, n.refused, n.schemas, n.unchecked, n.empty, n.failed, n.keyClash)
	if n.agree < 500 || n.notLiteral < 300 || n.refused < 50 || n.schemas < 100 || n.unchecked < 50 || n.failed < 40 {
		t.Fatalf("the cases reach too few rules: %+v", n)
	}
}

// ruleAlone is opa's value of the rule name evaluated alone, in a case
// whose data failed as a whole, and whether opa defines it.
func (c oracleCase) ruleAlone(t *testing.T, name string) (any, bool) {
	t.Helper()
	raw, ok := c.Each[name]
	if !ok {
		return nil, false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v, true
}

// oracleCompare is why the reply r differs from opa's answer for one rule
// of c, want when defined, or "" when it agrees, counting how in n. fails
// is whether opa failed to evaluate the rule.
func oracleCompare(n *oracleTally, c oracleCase, fails bool, r wire.ExtractReply, want any, defined bool) string {
	switch {
	case !c.Parsed:
		return refusedToo(r, &n.refused, "opa parse refuses the module and the kind reads it")
	case c.Schemas:
		return refusedToo(r, &n.schemas, "the module's METADATA declares schemas and the kind reads it")
	case !c.Checked:
		return refusedToo(r, &n.unchecked, "opa check refuses the module and the kind reads it")
	case r.Error != nil:
		return "the kind refuses a module opa checks"
	case fails:
		if literal(r) {
			return "a literal value of a rule opa fails to evaluate"
		}
		n.failed++
		return ""
	case r.NoValue != nil:
		if !defined || !isEmpty(want) {
			return "no value where opa gives a value that is not empty"
		}
		n.empty++
		return ""
	}
	if slices.ContainsFunc(r.Values, func(v wire.Value) bool { return v.NotLiteral }) {
		if literal(r) {
			return "some values literal and some not, where a rule's values are literal only together"
		}
		n.notLiteral++
		return ""
	}
	if !defined {
		return "a literal value where opa leaves the rule undefined"
	}
	if _, isObject := want.(map[string]any); isObject && keysClash(r.Values) {
		n.keyClash++
		return ""
	}
	if !sameAsOPA(r.Values, want) {
		return "the literal values are not opa's"
	}
	n.agree++
	return ""
}

// refusedToo is "" when the kind refused r, counting it in count, and
// why otherwise.
func refusedToo(r wire.ExtractReply, count *int, why string) string {
	if r.Error == nil {
		return why
	}
	*count++
	return ""
}

// keysClash reports whether two values are keyed alike: an object's keys
// "1" and 1 are two keys to OPA, and its JSON prints both as "1", so the
// test cannot tell which value opa gives each.
func keysClash(values []wire.Value) bool {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[*v.Key] {
			return true
		}
		seen[*v.Key] = true
	}
	return false
}

// literal reports whether r returns a value not marked not literal.
func literal(r wire.ExtractReply) bool {
	for _, v := range r.Values {
		if !v.NotLiteral {
			return true
		}
	}
	return false
}

// isEmpty reports whether v is an empty array, set or object.
func isEmpty(v any) bool {
	switch v := v.(type) {
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// sameAsOPA reports whether values, the kind's literal values of a rule,
// are want, opa's value of it: the scalar, once for each definition that
// gives it; an element for each element of an array or a set, which opa
// prints as an array, compared as sets; and an entry for each key of an
// object, each keyed by it.
func sameAsOPA(values []wire.Value, want any) bool {
	switch w := want.(type) {
	case []any:
		got := make([]any, len(values))
		for i, v := range values {
			got[i] = decoded(*v.Text, w)
		}
		return sameSet(got, w)
	case map[string]any:
		got := map[string]any{}
		for _, v := range values {
			got[*v.Key] = decoded(*v.Text, w[*v.Key])
		}
		return equalJSON(got, w)
	}
	for _, v := range values {
		if !equalJSON(decoded(*v.Text, want), want) {
			return false
		}
	}
	return len(values) > 0
}

// decoded is a value's text as JSON of like's type would read it: a
// string as itself, a number, a boolean, null and a composite as JSON.
func decoded(text string, like any) any {
	if _, ok := like.(string); ok {
		return text
	}
	var v any
	if json.Unmarshal([]byte(text), &v) != nil {
		return text
	}
	return v
}

// sameSet reports whether a and b hold the same members, each counted
// once.
func sameSet(a, b []any) bool {
	key := func(v any) string { out, _ := json.Marshal(normal(v)); return string(out) }
	ka, kb := make([]string, len(a)), make([]string, len(b))
	for i := range a {
		ka[i] = key(a[i])
	}
	for i := range b {
		kb[i] = key(b[i])
	}
	slices.Sort(ka)
	slices.Sort(kb)
	return slices.Equal(slices.Compact(ka), slices.Compact(kb))
}

// equalJSON reports whether two decoded JSON values are equal, numbers by
// their value.
func equalJSON(a, b any) bool { return reflect.DeepEqual(normal(a), normal(b)) }

// normal is v with every number a float64's text, so 1e3 and 1000 are one.
func normal(v any) any {
	switch v := v.(type) {
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = normal(x)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			out[k] = normal(x)
		}
		return out
	}
	return v
}
