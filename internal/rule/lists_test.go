package rule

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// distinct keeps each member where it first occurs, sort orders members of
// one type, flatten puts a member list's members in its place, n levels
// down, and slice cuts a list from i up to j, over the values of an
// extractor and over the lists a map holds. slice cuts a list cel-go
// cannot cut in place, such as a concatenation, member by member. Planted
// breaks: distinct keeping every member; flatten going one level past its
// depth; a timestamp keyed by its time.Time, which holds its zone, so one
// instant written in two zones stayed two members; a negative end read as
// j <= 0, which refused slice(0, 0); the copy of a concatenation counting
// back from i, or j+i members long.
func TestListFunctions(t *testing.T) {
	for _, expr := range []string{
		"v.distinct() == ['web1', 'web2', 'db1'] && size(v.distinct()) != size(v)",
		"v.sort() == ['db1', 'web1', 'web1', 'web2']",
		"[3, 1, 2].sort() == [1, 2, 3] && [2.5, -1.0].sort() == [-1.0, 2.5] && [true, false].sort() == [false, true]",
		"[duration('1h'), duration('90s')].sort() == [duration('90s'), duration('1h')]",
		"[0.0, -0.0].distinct() == [0.0]",
		"size([timestamp('2020-01-01T00:00:00Z'), timestamp('2020-01-01T01:00:00+01:00')].distinct()) == 1",
		"[[1, 2], [3], []].flatten() == [1, 2, 3] && [v, ['x']].flatten() == v + ['x']",
		"['a', ['b', ['c', ['d']]]].flatten(2) == ['a', 'b', 'c', ['d']] && ['a', ['b']].flatten(0) == ['a', ['b']]",
		"v.slice(1, 3) == ['web2', 'web1'] && v.slice(2, 2) == [] && v.slice(0, size(v)) == v",
		"v.slice(0, 0) == [] && (v + ['x']).slice(3, 5) == ['db1', 'x'] && (v + ['x']).slice(1, 1) == []",
		"[b'b', b'a', b'b'].distinct() == [b'b', b'a'] && [b'b', b'a'].sort() == [b'a', b'b']",
		"v.map(x, x.substring(0, 2)).distinct().sort() == ['db', 'we']",
	} {
		if ok, err := eval(t, "size(v) == 4 && "+expr, "web1", "web2", "web1", "db1"); err != nil || !ok {
			t.Errorf("%s: %v, %v", expr, ok, err)
		}
	}
	// A map's lists, which CEL types dyn.
	a, err := compileNamed("m.map(x, x.hosts).flatten().distinct().sort() == ['a', 'b', 'c']", []string{"m"}, []string{"m"})
	if err != nil {
		t.Fatal(err)
	}
	hosts := func(names ...string) *check.Data {
		items := make([]*check.Data, len(names))
		for i, n := range names {
			items[i] = &check.Data{Text: n}
		}
		return &check.Data{Kind: check.DataMap, Keys: []string{"hosts"}, Items: []*check.Data{{Kind: check.DataList, Items: items}}}
	}
	extracted := asExtracted(map[string][]string{"m": {"x", "y"}}, nil, map[string][]*check.Data{"m": {hosts("c", "a"), hosts("b", "a")}})
	if ok, err := a.Eval(context.Background(), extracted); err != nil || !ok {
		t.Errorf("the hosts of two maps: %v, %v", ok, err)
	}
}

// distinct and sort refuse a list they cannot order or compare as CEL
// does: members of two types, a list of maps or lists, and for sort a
// double NaN. flatten refuses a negative depth and slice an index out of
// the list. Each makes the rule unknown, naming why, never true. Planted
// breaks: the type check left out of orderedMember, which sorted 1 and
// 'a' by chance; the NaN check left out, which sorted [NaN, 1.0] as is.
func TestListFunctionsRefuse(t *testing.T) {
	for expr, want := range map[string]string{
		"size(dyn([1, 'a']).sort()) > 0":         "sort: the list holds members of the types int and string; it takes members of one type",
		"size(dyn([1, 1.0]).distinct()) > 0":     "distinct: the list holds members of the types int and double",
		"size(dyn([{'a': 1}]).distinct()) > 0":   "distinct: the list holds a member of type map; it takes members of one of the types int, uint, double, bool, string, bytes, duration and timestamp",
		"size(dyn([[1], [2]]).sort()) > 0":       "sort: the list holds a member of type list",
		"size([0.0/0.0, 1.0].sort()) > 0":        "sort: the list holds a double NaN, which has no place in an order",
		"size([[1]].flatten(-1)) > 0":            "flatten: the depth is -1; it flattens 0 levels or more",
		"size([1, 2].slice(1, 3)) > 0":           "slice: cannot slice(1, 3): the list holds 2 members",
		"size([1, 2].slice(2, 1)) > 0":           "slice: cannot slice(2, 1): the start is past the end",
		"size([1, 2].slice(-1, 1)) > 0":          "slice: cannot slice(-1, 1): an index is negative",
		"size(dyn([1, 'a']).sort()) > 0 || true": "sort: the list holds members of the types int and string",
	} {
		_, err := eval(t, "size(v) == 2 && "+expr, "a", "b")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", expr, err, want)
		}
	}
}

// bindChain is cel.bind(name, value, expr) n times inside each other, each
// value built from the name before it by step, which writes %s for it.
func bindChain(n int, first, step, expr string) string {
	out := expr
	for i := n; i > 0; i-- {
		value := first
		if i > 1 {
			value = strings.ReplaceAll(step, "%s", "l"+strconv.Itoa(i-1))
		}
		out = fmt.Sprintf("cel.bind(l%d, %s, %s)", i, value, out)
	}
	return strings.ReplaceAll(out, "LAST", "l"+strconv.Itoa(n))
}

// A list costs little to make large: v + v copies nothing, and [a, a]
// shares a. Each of distinct, sort, flatten and slice over such a list of
// more members than CostLimit stops at the cost limit, before it reads its
// members. Planted breaks: listCosts left out, which ended each on its
// function's refusal and not on the limit; flatten's tracker charging none
// of the members it visits.
func TestListFunctionsStopOnAListBuiltCheaply(t *testing.T) {
	const stopped = "the evaluation exceeded the cost limit of 1000000"
	doubled := func(expr string) string { return bindChain(21, "v + v", "%s + %s", expr) }
	for _, expr := range []string{
		doubled("size(LAST.distinct()) > 0"),
		doubled("size(LAST.sort()) > 0"),
		doubled("size(LAST.slice(0, size(LAST))) > 0"),
		bindChain(24, "[v, v]", "[%s, %s]", "size(LAST.flatten(30)) > 0"),
		bindChain(24, "[[], []]", "[%s, %s]", "size(v) > 0 && size(LAST.flatten(30)) >= 0"),
	} {
		_, err := evalInABubble(t, expr, "a", "b")
		if err == nil || err.Error() != stopped {
			t.Errorf("%s: %v, want %q", expr, err, stopped)
		}
	}
	// The lists themselves cost little: the limit stops the function.
	for _, expr := range []string{doubled("size(LAST) > 0"), bindChain(24, "[v, v]", "[%s, %s]", "size(LAST) > 0")} {
		if ok, err := eval(t, expr, "a", "b"); err != nil || !ok {
			t.Errorf("%s: %v, %v", expr, ok, err)
		}
	}
}

// Each list function refuses, before it does the work, a call whose price
// is more than CostLimit, and names the price: distinct and sort of more
// members than CostLimit at their count, unread, flatten once it has
// visited one member past the limit, and slice a cut of CostLimit
// members, while a cut of one fewer, at a price of CostLimit, is made.
// Planted breaks: the count check removed from orderedPrice, which read
// every member and named the larger price; the visit check removed from
// walkFlat, which walked the whole tree; slice's check refusing a price
// at the limit; slicePrice adding i to j, not taking it away.
func TestListFunctionsRefuseBeforeTheWork(t *testing.T) {
	huge := types.NewStringList(types.DefaultTypeAdapter, slices.Repeat([]string{"x"}, int(CostLimit)+1))
	for _, fn := range []string{"distinct", "sort"} {
		f := distinctList
		if fn == "sort" {
			f = sortList
		}
		want := fmt.Sprintf("%s: the call would cost %d, more than the cost limit of %d", fn, CostLimit+1, CostLimit)
		if got := listFunc(fn, f)(huge); !isErr(got, want) {
			t.Errorf("%s over %d members: %v, want %q", fn, CostLimit+1, got, want)
		}
	}
	tree := types.NewRefValList(types.DefaultTypeAdapter, nil)
	for range 22 {
		tree = types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{tree, tree})
	}
	want := fmt.Sprintf("flatten: the call would cost %d, more than the cost limit of %d", CostLimit+2, CostLimit)
	if got := flattenBinding(tree, types.Int(30)); !isErr(got, want) {
		t.Errorf("flatten of a tree of 2^22 empty lists: %v, want %q", got, want)
	}
	last := types.Int(CostLimit)
	want = fmt.Sprintf("slice: the call would cost %d, more than the cost limit of %d", CostLimit+1, CostLimit)
	if got := sliceBinding(huge, types.Int(1), last+1); !isErr(got, want) {
		t.Errorf("slice(1, %d): %v, want %q", last+1, got, want)
	}
	if got, ok := sliceBinding(huge, types.Int(1), last).(traits.Lister); !ok || got.Size() != last-1 {
		t.Errorf("slice(1, %d), at the limit: %v", last, got)
	}
}

// isErr is whether v is the error msg.
func isErr(v ref.Val, msg string) bool {
	e, ok := v.(*types.Err)
	return ok && e.Error() == msg
}

// Under a lowered limit each list function counts toward it: over 300
// members each stops at the limit, and over two each holds. sort costs
// more than distinct, as it reads each member at each level of its
// comparisons, and flatten(0) is charged the members it visits, as any
// depth is. Planted breaks: sort priced as distinct; flatten(0) charged 1.
func TestListFunctionsCountTowardTheCostLimit(t *testing.T) {
	many := make([]string, 300)
	for i := range many {
		many[i] = fmt.Sprintf("host-%03d", i)
	}
	for _, c := range []struct {
		expr  string
		limit uint64
	}{
		{"size(v.distinct()) > 0", 400},
		{"size(v.sort()) > 0", 3000},
		{"size(v.slice(0, size(v))) > 0", 300},
		{"size(v.map(x, [x, x]).flatten()) > 0", 1200},
		{"size(v.flatten(0)) > 0", 300},
	} {
		a, err := compile(c.expr, []string{"v"}, limits{cost: c.limit, timeout: time.Second, grace: stopGrace})
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("the evaluation exceeded the cost limit of %d", c.limit)
		if _, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": many}, nil, nil)); err == nil || err.Error() != want {
			t.Errorf("%s over 300 members under %d: %v", c.expr, c.limit, err)
		}
		if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": {"b", "a"}}, nil, nil)); err != nil || !ok {
			t.Errorf("%s over two members under %d: %v, %v", c.expr, c.limit, ok, err)
		}
	}
}

// At CostLimit each list function ends within EvalTimeout, by the CPU time
// of the fastest of three tries: distinct and sort over the most members
// of the most bytes their price admits, and flatten over the most members
// it visits.
func TestListFunctionsAtTheCostLimitEndInTime(t *testing.T) {
	slowOnly(t)
	for _, c := range []struct {
		name string
		n    int
		run  func(l []ref.Val) ref.Val
	}{
		{"distinct", 450_000, func(l []ref.Val) ref.Val {
			return listFunc("distinct", distinctList)(types.NewRefValList(types.DefaultTypeAdapter, l))
		}},
		{"sort", 28_000, func(l []ref.Val) ref.Val {
			return listFunc("sort", sortList)(types.NewRefValList(types.DefaultTypeAdapter, l))
		}},
		{"flatten", 999_000, func(l []ref.Val) ref.Val {
			return flattenBinding(types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{types.NewRefValList(types.DefaultTypeAdapter, l)}), types.Int(1))
		}},
	} {
		members := make([]ref.Val, c.n)
		for i := range members {
			members[i] = types.String(fmt.Sprintf("%012d", c.n-i))
		}
		var got ref.Val
		extracttest.WithinTime(t, EvalTimeout, func() { got = c.run(members) }, nil)
		if _, refused := got.(*types.Err); refused {
			t.Errorf("%s over %d members: %v, want it within the limit", c.name, c.n, got)
		}
	}
}
