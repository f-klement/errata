package evaltree

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// tree is a Node over Go values: map[string]any is an object, whose
// fields print in sorted order, []any a list, a string a string, a bool a
// boolean, nil null, json.Number or an int a number printed with %v; an
// error value fails each method.
type tree struct{ v any }

func (n tree) Kind() (Kind, error) {
	switch v := n.v.(type) {
	case error:
		return 0, v
	case map[string]any:
		return Object, nil
	case []any:
		return Array, nil
	case string:
		return String, nil
	case bool:
		return Boolean, nil
	case nil:
		return Null, nil
	}
	return Number, nil
}

func (n tree) Fields() ([]string, error) {
	m := n.v.(map[string]any)
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (n tree) Field(name string) (Node, bool, error) {
	v, ok := n.v.(map[string]any)[name]
	if e, isErr := v.(failField); isErr {
		return nil, false, e
	}
	return tree{v}, ok, nil
}

func (n tree) Len() (int, error) { return len(n.v.([]any)), nil }

func (n tree) Item(i int) Node { return tree{n.v.([]any)[i]} }

func (n tree) Text() (string, error) {
	if n.v == nil {
		return "null", nil
	}
	return fmt.Sprint(n.v), nil
}

// failField is a field whose lookup fails.
type failField struct{ error }

func (f failField) Unwrap() error { return f.error }

// texts is each match as its path and text.
func texts(t *testing.T, ms []Match) []string {
	t.Helper()
	var out []string
	for _, m := range ms {
		s, err := m.Node.Text()
		if err != nil {
			t.Fatal(err)
		}
		mark := ""
		if m.Wild {
			mark = " *"
		}
		out = append(out, Text(m.Path)+"="+s+mark)
	}
	return out
}

// sel parses a path or fails t.
func sel(t *testing.T, text string) Selector {
	t.Helper()
	s, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var doc = map[string]any{
	"spec": map[string]any{
		"replicas": 3,
		"containers": []any{
			map[string]any{"name": "api", "image": "a:1"},
			map[string]any{"name": "web", "image": "w:2"},
			"stray",
		},
	},
	"labels": map[string]any{"app.kubernetes.io/name": "api", "tier": "back"},
}

// A path selects what it names, in the value's order, a wildcard or a
// filter marking what it chose. Planted break: child not copying the
// parent's path, which gave two wildcard matches one path.
func TestAPathSelectsWhatItNames(t *testing.T) {
	for path, want := range map[string][]string{
		"spec.replicas":                           {"spec.replicas=3"},
		"spec.containers[1].image":                {"spec.containers[1].image=w:2"},
		"spec.containers[*].name":                 {"spec.containers[0].name=api *", "spec.containers[1].name=web *"},
		"spec.containers[?@.name == 'web'].image": {"spec.containers[1].image=w:2 *"},
		"labels['app.kubernetes.io/name']":        {`labels["app.kubernetes.io/name"]=api`},
		"labels[*]":                               {`labels["app.kubernetes.io/name"]=api *`, "labels.tier=back *"},
		"labels[?@.x == 'y']":                     nil,
		"[?@.tier == 'back'].tier":                {"labels.tier=back *"},
		"spec.missing":                            nil,
		"spec.replicas.x":                         nil,
		"spec.replicas[0]":                        nil,
		"spec[0]":                                 nil,
		"spec.containers[9]":                      nil,
		"spec.replicas[*]":                        nil,
	} {
		ms, err := sel(t, path).Select(tree{doc}, 100)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got := texts(t, ms); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A filter passes only an object whose field is a scalar equal to its
// literal, compared by kind as RFC 9535 compares: a quoted literal equals
// a string alone, a number a number of the same value, true, false and
// null themselves. Planted break: equals comparing the text alone, which
// passed the number 1 and the boolean true for their quoted texts.
func TestAFilterComparesByKind(t *testing.T) {
	d := []any{
		map[string]any{"n": map[string]any{"x": 1}, "v": "object"},
		map[string]any{"n": "1", "v": "string 1"},
		map[string]any{"n": json.Number("1"), "v": "number 1"},
		map[string]any{"n": json.Number("1.0e0"), "v": "number 1.0e0"},
		map[string]any{"n": json.Number("0.30000000000000004"), "v": "a sum"},
		map[string]any{"n": true, "v": "true"},
		map[string]any{"n": "true", "v": "string true"},
		map[string]any{"n": nil, "v": "null"},
		map[string]any{"n": "null", "v": "string null"},
		map[string]any{"v": "none"},
		[]any{"n"},
	}
	for path, want := range map[string][]string{
		"[?@.n == '1'].v":    {"[1].v=string 1 *"},
		"[?@.n == 1].v":      {"[2].v=number 1 *", "[3].v=number 1.0e0 *"},
		"[?@.n == 10e-1].v":  {"[2].v=number 1 *", "[3].v=number 1.0e0 *"},
		"[?@.n == 0.3].v":    nil,
		"[?@.n == true].v":   {"[5].v=true *"},
		"[?@.n == 'true'].v": {"[6].v=string true *"},
		"[?@.n == false].v":  nil,
		"[?@.n == null].v":   {"[7].v=null *"},
		"[?@.n == 'null'].v": {"[8].v=string null *"},
		"[?@.x == null].v":   nil,
		"[?@.n == -0].v":     nil,
		"[?@.n == 1e1000].v": nil,
	} {
		ms, err := sel(t, path).Select(tree{d}, 20)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got := texts(t, ms); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// doubles is a tree whose numbers are doubles, as a NumberEqualer: a
// number equals a literal that parses as the same double, and the number
// fails holds a number whose comparison fails.
type doubles struct{ tree }

func (n doubles) Field(name string) (Node, bool, error) {
	f, ok, err := n.tree.Field(name)
	if t, isTree := f.(tree); isTree {
		return doubles{t}, ok, err
	}
	return f, ok, err
}

func (n doubles) Item(i int) Node { return doubles{n.tree.Item(i).(tree)} }

func (n doubles) SameNumber(lit string) (bool, error) {
	if n.v == json.Number("fails") {
		return false, errors.New("the comparison fails")
	}
	x, err1 := strconv.ParseFloat(fmt.Sprint(n.v), 64)
	y, err2 := strconv.ParseFloat(lit, 64)
	return err1 == nil && err2 == nil && x == y, nil
}

// A node that is a NumberEqualer decides when its number equals a number
// literal, so an evaluator of doubles reads 0.1 as the 0.1 it prints as
// 0.10000000000000001; a node without it compares exact decimals, and
// the comparison's error ends the selection. Planted break: equals
// ignoring the hook, which selected nothing for 0.1.
func TestAnEvaluatorDecidesWhenItsNumbersAreEqual(t *testing.T) {
	d := []any{
		map[string]any{"n": json.Number("0.10000000000000001"), "v": "tenth"},
		map[string]any{"n": json.Number("123456789012345680"), "v": "big"},
		map[string]any{"n": "0.1", "v": "string"},
	}
	for _, c := range []struct {
		root Node
		path string
		want []string
	}{
		{doubles{tree{d}}, "[?@.n == 0.1].v", []string{"[0].v=tenth *"}},
		{doubles{tree{d}}, "[?@.n == 123456789012345678].v", []string{"[1].v=big *"}},
		{doubles{tree{d}}, "[?@.n == 0.2].v", nil},
		{tree{d}, "[?@.n == 0.1].v", nil},
		{tree{d}, "[?@.n == 0.10000000000000001].v", []string{"[0].v=tenth *"}},
	} {
		ms, err := sel(t, c.path).Select(c.root, 20)
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if got := texts(t, ms); !slices.Equal(got, c.want) {
			t.Errorf("%T %s: got %q, want %q", c.root, c.path, got, c.want)
		}
	}
	fails := []any{map[string]any{"n": json.Number("fails")}}
	if _, err := sel(t, "[?@.n == 1]").Select(doubles{tree{fails}}, 20); err == nil || err.Error() != "the comparison fails" {
		t.Errorf("a failing comparison: got %v, want its error", err)
	}
}

// Two numbers are one when their values are, exactly and whatever their
// exponents. Planted break: parseDecimal leaving the point out of the
// exponent, which made 80 equal 8.
func TestNumbersCompareByValue(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"8080", "8.08e3", true},
		{"8080", "808e1", true},
		{"8080", "8080.000", true},
		{"80", "8", false},
		{"-0", "0", true},
		{"0e99999999999999999999", "0", true},
		{"0", "0.0e+5", true},
		{"-1", "1", false},
		{"1.5", "15e-1", true},
		{"0.001", "1E-3", true},
		{"12345678901234567890123", "12345678901234567890124", false},
		{"1e9999999999999999", "1e9999999999999999", false},
		{"1e999999999999999", "10e999999999999998", true},
		{"x", "x", false},
		{"1e", "1e", false},
		{"1e+-1", "1e+-1", false},
		{"-", "-", false},
		{".", ".", false},
		{"1a", "1a", false},
		{"1.a", "1.a", false},
	} {
		if got := sameNumber(c.a, c.b); got != c.same {
			t.Errorf("%s and %s: same %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

// counted is a tree that is a Batcher: it records each set Prepare is
// given, as the paths of the nodes, and fails Prepare on a set holding the
// node fail.
type counted struct {
	tree
	path string
	log  *[][]string
	fail any
}

func (n counted) wrap(c Node, seg string) Node {
	return counted{tree: c.(tree), path: n.path + seg, log: n.log, fail: n.fail}
}

func (n counted) Field(name string) (Node, bool, error) {
	c, ok, err := n.tree.Field(name)
	if !ok || err != nil {
		return c, ok, err
	}
	return n.wrap(c, "."+name), ok, err
}

func (n counted) Item(i int) Node { return n.wrap(n.tree.Item(i), fmt.Sprintf("[%d]", i)) }

func (n counted) Prepare(nodes []Node) error {
	var set []string
	for _, c := range nodes {
		set = append(set, c.(counted).path)
		if s, ok := c.(counted).v.(string); ok && s == n.fail {
			return errors.New("prepare failed at " + c.(counted).path)
		}
	}
	*n.log = append(*n.log, set)
	return nil
}

// A Batcher is handed each set of nodes Select asks the kinds of: the
// places a step starts from, a filter's children and the fields it
// compares, and the places selected, and nothing it does not ask. Its
// error ends the selection. Planted break: Select not preparing the
// places it selects.
func TestABatcherPreparesEachSetOfNodes(t *testing.T) {
	var log [][]string
	root := counted{tree: tree{doc}, log: &log}
	ms, err := sel(t, "spec.containers[?@.name == 'web'].image").Select(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(t, ms); !slices.Equal(got, []string{"spec.containers[1].image=w:2 *"}) {
		t.Fatalf("got %q", got)
	}
	want := [][]string{
		{""}, {".spec"}, {".spec.containers"},
		{".spec.containers[0]", ".spec.containers[1]", ".spec.containers[2]"},
		{".spec.containers[0].name", ".spec.containers[1].name"},
		{".spec.containers[1]"},
		{".spec.containers[1].image"},
	}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("prepared %q\nwant     %q", log, want)
	}
	log = nil
	root.fail = "w:2"
	if _, err := sel(t, "spec.containers[*].image").Select(root, 100); err == nil || !strings.Contains(err.Error(), "prepare failed at .spec.containers[1].image") {
		t.Fatalf("got %v", err)
	}
	root.fail = "web"
	if _, err := sel(t, "spec.containers[?@.name == 'x']").Select(root, 100); err == nil || !strings.Contains(err.Error(), "prepare failed at .spec.containers[1].name") {
		t.Fatalf("got %v", err)
	}
	root.fail = "stray"
	if _, err := sel(t, "spec.containers[?@.name == 'x']").Select(root, 100); err == nil || !strings.Contains(err.Error(), "prepare failed at .spec.containers[2]") {
		t.Fatalf("got %v", err)
	}
}

// More places than the bound is an error, counted as the selection goes.
func TestMorePlacesThanTheBoundIsAnError(t *testing.T) {
	_, err := sel(t, "spec.containers[*]").Select(tree{doc}, 2)
	if err == nil || !strings.Contains(err.Error(), "more than 2 values") {
		t.Fatalf("got %v", err)
	}
	if _, err := sel(t, "spec.containers[*]").Select(tree{doc}, 3); err != nil {
		t.Fatal(err)
	}
}

// The evaluator's error ends the selection with it, from every method.
func TestAnEvaluatorsErrorEndsTheSelection(t *testing.T) {
	boom := errors.New("boom")
	d := map[string]any{"a": boom, "b": []any{boom}, "c": failField{boom}, "d": []any{map[string]any{"n": boom}}, "e": map[string]any{"x": failField{boom}}}
	for _, p := range []string{"a.x", "a[0]", "a[*]", "b[0].x", "b[*].x", "c", "d[?@.n == 'x']", "e[?@.x == 'y']", "[*].x", "b[?@.n == 'x']"} {
		if _, err := sel(t, p).Select(tree{d}, 10); !errors.Is(err, boom) {
			t.Errorf("%s: got %v, want boom", p, err)
		}
	}
}
