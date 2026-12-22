package evaltree

import (
	"strings"
	"testing"
)

// Each form of a step reads as the grammar says. Planted break: quoted
// keeping the backslash before an escaped quote.
func TestEachStepReadsAsTheGrammarSays(t *testing.T) {
	for text, want := range map[string][]Step{
		"a":                     {{Kind: Name, Name: "a"}},
		"a.b-c_1":               {{Kind: Name, Name: "a"}, {Kind: Name, Name: "b-c_1"}},
		"a[0][12]":              {{Kind: Name, Name: "a"}, {Kind: Index}, {Kind: Index, Index: 12}},
		"[*].x":                 {{Kind: All}, {Kind: Name, Name: "x"}},
		`['a.b']["c\"d"]`:       {{Kind: Name, Name: "a.b"}, {Kind: Name, Name: `c"d`}},
		`['a\\b\'']`:            {{Kind: Name, Name: `a\b'`}},
		"c[?@.name == 'api']":   {{Kind: Name, Name: "c"}, {Kind: Filter, Field: "name", Value: "api"}},
		`c[? @['a.b']=="x y" ]`: {{Kind: Name, Name: "c"}, {Kind: Filter, Field: "a.b", Value: "x y"}},
		"[?@.n == '']":          {{Kind: Filter, Field: "n"}},
		"[?@.n == -1.5e+3]":     {{Kind: Filter, Field: "n", Literal: Number, Value: "-1.5e+3"}},
		"[?@.n == 0]":           {{Kind: Filter, Field: "n", Literal: Number, Value: "0"}},
		"[?@.n == 10E2]":        {{Kind: Filter, Field: "n", Literal: Number, Value: "10E2"}},
		"[?@.n==true]":          {{Kind: Filter, Field: "n", Literal: Boolean, Value: "true"}},
		"[?@.n == false ]":      {{Kind: Filter, Field: "n", Literal: Boolean, Value: "false"}},
		"[?@.n == null]":        {{Kind: Filter, Field: "n", Literal: Null, Value: "null"}},
	} {
		sel, err := Parse(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if len(sel.Steps) != len(want) {
			t.Errorf("%s: got %+v, want %+v", text, sel.Steps, want)
			continue
		}
		for i := range want {
			if sel.Steps[i] != want[i] {
				t.Errorf("%s: step %d is %+v, want %+v", text, i, sel.Steps[i], want[i])
			}
		}
	}
}

// A path the grammar does not read is refused, naming its column and
// what to write. Planted break: index accepting a leading 0.
func TestAPathTheGrammarDoesNotReadIsRefused(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "the path is empty",
		"a..b":                         "column 3: recursive descent",
		".a":                           "column 1: a path starts with a name or [",
		"a.":                           "column 3: a name is letters",
		"a b":                          "column 2: a step starts with . or [",
		"a[01]":                        "column 3: an index is 0",
		"a[1234567890]":                "column 3: an index is 0",
		"a[":                           "column 3: [ is not closed",
		"a[x]":                         "column 3: write [*]",
		"a[0":                          "column 4: ] is missing",
		"a['x":                         "the quoted string is not closed",
		`a['x\y']`:                     `column 5: in a quoted string a backslash is written \\`,
		"a[?name == 'x']":              "a filter reads [?@.name == 'value']",
		"a[?@ == 'x']":                 "a filter names its field",
		"a[?@.n != 'x']":               "a filter compares with ==",
		"a[?@.n == x]":                 "a filter compares with a quoted string such as 'api', a number",
		"a[?@.n == ":                   "a filter compares with a quoted string",
		"a[?@.n == 01]":                "column 11: a number has no leading zero",
		"a[?@.n == -]":                 "a number has digits after its -",
		"a[?@.n == 1.]":                "a number has digits after its decimal point",
		"a[?@.n == 1e+]":               "a number has digits in its exponent",
		"a[?@.n == 1e]":                "a number has digits in its exponent",
		"a[?@.n == trueish]":           "] is missing",
		"a[?@.n == .5]":                "a filter compares with a quoted string",
		"a[?@.n == 'x'":                "] is missing",
		"a[?@['n' == 'x']":             "] is missing",
		"a\x01":                        "column 2 holds the control character U+0001",
		"a\xff":                        "byte 2 is not UTF-8",
		strings.Repeat("a.", 64) + "a": "more than 64 steps",
	} {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want it to hold %q", text, err, want)
		}
	}
}

// Text writes a concrete path Parse reads back to the same place: a bare
// name after a dot, any other in double quotes with its quote and
// backslash escaped, an index in brackets.
func TestTextReadsBackToTheSamePlace(t *testing.T) {
	segs := []Seg{{Name: "a"}, {Name: "b.c"}, {Index: 3, IsIndex: true}, {Name: `q"\`}, {Name: "x-1"}}
	text := Text(segs)
	if text != `a["b.c"][3]["q\"\\"].x-1` {
		t.Fatalf("got %s", text)
	}
	sel, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range sel.Steps {
		if st.Name != segs[i].Name || st.Index != segs[i].Index || (st.Kind == Index) != segs[i].IsIndex {
			t.Fatalf("step %d is %+v, want %+v", i, st, segs[i])
		}
	}
}
