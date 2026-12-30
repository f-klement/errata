package core

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// clojureNode is a number of FormClojure written as text, as an EDN reader
// hands it over.
func clojureNode(text string) *Node {
	return &Node{Shape: Scalar, Type: TypeNumber, Form: FormClojure, Text: text, Line: 3}
}

// compareNumber evaluates [?@ == lit] over one node and reports whether it
// selected it, and the refusal if any.
func compareNumber(t *testing.T, n *Node, lit string) (bool, error) {
	t.Helper()
	p, err := parsePath("[?@ == " + lit + "]")
	if err != nil {
		t.Fatalf("%s: %v", lit, err)
	}
	got, err := p.Eval(&Node{Shape: Sequence, Line: 1, Items: []*Node{n}})
	return len(got) == 1, err
}

// Every pair of testdata/clojure/cases.txt whose second number a filter
// can write as its literal, against what Clojure 1.12.8 answered for (= a
// b) and (== a b) in testdata/clojure/answers.txt (eq.clj there, run with
// clojure -M eq.clj cases.txt; babashka 1.13.232 answered alike on every
// row): the filter holds where both are true, fails where both are false,
// and refuses where they differ. The planted breaks: compare by value alone,
// as numberOf does; compare a decimal with a float exactly rather than by
// double; answer false where = and == differ.
func TestClojureNumbersCompareAsClojureDoes(t *testing.T) {
	data, err := os.ReadFile("testdata/clojure/answers.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if lines[0] != "clojure 1.12.8" {
		t.Fatalf("answers of %q, want clojure 1.12.8", lines[0])
	}
	counts := map[string]int{}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		a, b, eq, numEq := f[0], f[1], f[2] == "true", f[3] == "true"
		if strings.ContainsAny(b, "NM+") {
			continue // no literal of a filter
		}
		got, err := compareNumber(t, clojureNode(a), b)
		var unclear unclearEqualityError
		switch {
		case eq == numEq && (err != nil || got != eq):
			t.Errorf("%s == %s: got %v, %v; Clojure's = and == both answer %v", a, b, got, err, eq)
		case eq != numEq && !errors.As(err, &unclear):
			t.Errorf("%s == %s: got %v, %v; Clojure's = answers %v and == %v, so the filter refuses", a, b, got, err, eq, numEq)
		}
		counts[f[2]+" "+f[3]]++
	}
	// Each outcome occurs: the table is not read past.
	if counts["true true"] < 50 || counts["false false"] < 1000 || counts["false true"] < 50 {
		t.Errorf("rows by outcome %v", counts)
	}
}

// The rows the ticket names, and the refusal's wording.
func TestClojureNumbersNamedRows(t *testing.T) {
	for _, c := range []struct {
		node, lit string
		want      bool
	}{
		{"42N", "42", true},
		{"42", "42", true},
		{"+42N", "42", true},
		{"12345678901234567890123N", "12345678901234567890123", true},
		{"42N", "43", false},
		{"1.50", "1.5", true},
		{"0.1", "0.10000000000000001", true}, // one double
		{"1.5M", "2", false},
		{"1.5M", "2.5", false},
		{"9007199254740993M", "9007199254740992", false},
	} {
		got, err := compareNumber(t, clojureNode(c.node), c.lit)
		if err != nil || got != c.want {
			t.Errorf("%s == %s: got %v, %v, want %v", c.node, c.lit, got, err, c.want)
		}
	}
	for _, c := range []struct{ node, lit string }{
		{"1.50M", "1.5"}, {"2M", "2"}, {"42", "42.0"}, {"42N", "4.2e1"}, {"0.1000000000000000000001M", "0.1"},
	} {
		_, err := compareNumber(t, clojureNode(c.node), c.lit)
		want := "a filter compares " + Quote(c.node) + " at line 3 with " + Quote(c.lit) + ", which Clojure's = finds unequal and == equal, since = keeps an integer, a float and an M decimal apart; compare an integer with an integer and a float with a float, or select the value itself"
		if err == nil || err.Error() != want {
			t.Errorf("%s == %s: got %v, want %s", c.node, c.lit, err, want)
		}
	}
}

// A number of any other form reads no suffix, as before: 42N from a reader
// that does not mark it FormClojure is no number, and equals no literal
// without a refusal. Text of FormClojure that is no EDN number, 1.5N among
// it, is no number either.
func TestSuffixedNumbersOfOtherFormsKeepTheirReading(t *testing.T) {
	for _, c := range []struct {
		n   *Node
		lit string
	}{
		{&Node{Shape: Scalar, Type: TypeNumber, Text: "42N", Line: 3}, "42"},
		{&Node{Shape: Scalar, Type: TypeNumber, Text: "1.50M", Line: 3}, "1.5"},
		{&Node{Shape: Scalar, Type: TypeString, Text: "42N", Line: 3}, "42"},
		{&Node{Shape: Scalar, Type: TypeString, Form: FormClojure, Text: "42", Line: 3}, "42"},
		{clojureNode("1.5N"), "1.5"},
		{clojureNode("1e3N"), "1000"},
		{clojureNode("0x2A"), "42"},
		{clojureNode("M"), "0"},
	} {
		if got, err := compareNumber(t, c.n, c.lit); got || err != nil {
			t.Errorf("%q == %s: got %v, %v, want neither", c.n.Text, c.lit, got, err)
		}
	}
	// And a number of FormText compares by value, a float with an integer.
	if got, err := compareNumber(t, &Node{Shape: Scalar, Type: TypeNumber, Text: "42.0", Line: 3}, "42"); !got || err != nil {
		t.Errorf("42.0 == 42: got %v, %v, want true", got, err)
	}
}
