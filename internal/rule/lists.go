package rule

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/decls"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
)

// assert offers four functions of cel-go's lists extension, with its names
// and signatures, bound to errata's own code:
//
//	l.distinct()        the members of l without repeats, each where it first occurs
//	l.sort()            the members of l in ascending order
//	l.flatten(), l.flatten(n)  the members of l with each member list's members in its place, n levels down (1 when n is not given)
//	l.slice(i, j)       the members of l from index i up to but not including j
//
// cel-go's distinct compares every member with every one it kept, and CEL
// charges a call only once it returns, so a list of a million distinct
// strings would run for hours before the cost limit saw it. Lists cost
// little to make large: v + v is a view of v twice that copies nothing, so
// ten of them in a cel.bind chain make a list of v a thousand times over
// for about ten units of cost, and [a, a] with a bound to [b, b], and so on,
// a tree of a million leaves. So each function here works out its price
// before it does the work, from its arguments, refuses a call whose price
// is more than CostLimit, and its cost tracker charges that price as the
// call returns:
//
//   - distinct keeps the members it has seen in a map: 1, one for each
//     member, and a tenth for each byte of a string or bytes member, which
//     the map hashes.
//   - sort: 1, one for each member, and for each of the ceil(log2 n) levels
//     of a sort's comparisons, one for each member and a tenth for each of
//     its bytes, which a comparison reads.
//   - flatten: 1 and one for each member it visits, at every level it
//     reads. It cannot know that number before it starts, so it stops once
//     it has visited more than CostLimit members.
//   - slice: 1 and one for each member it copies.
//
// distinct and sort take a list of members of one type that CEL orders,
// as cel-go's sort does: int, uint, double, bool, string, bytes, duration
// or timestamp. A list of maps, of lists, or of two types, which only a
// list read from a map can be, is an error, as a double NaN is to sort,
// since it has no place in an order. cel-go's distinct takes any list and
// compares 1 and 1.0 as equal; errata's refuses a list of two types rather
// than read CEL's equality across them, which is not transitive past 2^53.

// The overload ids, which the cost trackers name.
const (
	distinctOverload     = "errata_list_distinct"
	sortOverload         = "errata_list_sort"
	flattenOverload      = "errata_list_flatten"
	flattenDepthOverload = "errata_list_flatten_int"
	sliceOverload        = "errata_list_slice"
)

// listHelpers declares distinct, sort, flatten and slice.
func listHelpers() []cel.EnvOption {
	// distinct and sort take a list of any type, as cel-go's distinct does,
	// so a list of a map's values, typed list(dyn), keeps its type through
	// them; orderedMember refuses a member they cannot take at runtime. An
	// overload for each member type would type such a list by the first.
	param := cel.TypeParamType("T")
	listOfT := cel.ListType(param)
	return []cel.EnvOption{
		cel.Function("distinct", cel.MemberOverload(distinctOverload, []*cel.Type{listOfT}, listOfT,
			cel.UnaryBinding(listFunc("distinct", distinctList)))),
		cel.Function("sort", cel.MemberOverload(sortOverload, []*cel.Type{listOfT}, listOfT,
			cel.UnaryBinding(listFunc("sort", sortList)))),
		cel.Function("flatten",
			cel.MemberOverload(flattenOverload, []*cel.Type{cel.ListType(listOfT)}, listOfT,
				cel.UnaryBinding(func(l ref.Val) ref.Val { return flattenBinding(l, types.Int(1)) })),
			cel.MemberOverload(flattenDepthOverload, []*cel.Type{cel.ListType(cel.DynType), cel.IntType}, cel.ListType(cel.DynType),
				cel.BinaryBinding(flattenBinding)),
			// A list(T) that is already flat reaches flatten at runtime as
			// a list(list(T)) typed dyn; the binding takes any list.
			decls.DisableTypeGuards(true)),
		cel.Function("slice",
			cel.MemberOverload(sliceOverload, []*cel.Type{listOfT, cel.IntType, cel.IntType}, listOfT,
				cel.FunctionBinding(sliceBinding))),
	}
}

// listFunc adapts f, a function of a list whose members it has checked,
// to a binding, and names the function in its error.
func listFunc(name string, f func(l traits.Lister, n int64) ref.Val) func(ref.Val) ref.Val {
	return func(arg ref.Val) ref.Val {
		l, ok := arg.(traits.Lister)
		if !ok {
			return types.MaybeNoSuchOverloadErr(arg)
		}
		n := memberCount(l)
		price, err := orderedPrice(name, l, n)
		if err != nil {
			return types.NewErr("%s: %v", name, err)
		}
		if price > CostLimit {
			return overLimit(name, price)
		}
		return f(l, n)
	}
}

// memberCount is the members l holds.
func memberCount(l traits.Lister) int64 {
	n, _ := l.Size().(types.Int)
	return int64(n)
}

// orderedPrice is the price of distinct or sort, name, over the list l of n
// members, or why it takes no such list. A list of more than CostLimit
// members is priced at its size, unread: the price is over the limit
// already, and reading its members would be the work the refusal saves.
func orderedPrice(name string, l traits.Lister, n int64) (uint64, error) {
	if uint64(n) > CostLimit { //nolint:gosec // a size, never below 0
		return uint64(n), nil
	}
	var bytes uint64
	var first ref.Type
	for i := range n {
		v := l.Get(types.Int(i))
		if err := orderedMember(v, first); err != nil {
			return 0, err
		}
		first = v.Type()
		bytes += memberBytes(v)
	}
	read := uint64(n) + tenths(bytes) //nolint:gosec // a size, never below 0
	if name == "distinct" {
		return 1 + read, nil
	}
	return saturating(1+uint64(n), read, uint64(bits.Len64(uint64(n)))), nil //nolint:gosec // a size, never below 0
}

// orderedMember checks that v is a member distinct and sort take, of the
// type first when that is not nil.
func orderedMember(v ref.Val, first ref.Type) error {
	switch v := v.(type) {
	case types.Int, types.Uint, types.Bool, types.String, types.Bytes, types.Duration, types.Timestamp:
	case types.Double:
		if math.IsNaN(float64(v)) {
			return errors.New("the list holds a double NaN, which has no place in an order and equals nothing, itself included")
		}
	default:
		return fmt.Errorf("the list holds a member of type %s; it takes members of one of the types int, uint, double, bool, string, bytes, duration and timestamp", v.Type().TypeName())
	}
	if first != nil && v.Type() != first {
		return fmt.Errorf("the list holds members of the types %s and %s; it takes members of one type", first.TypeName(), v.Type().TypeName())
	}
	return nil
}

// memberBytes is the bytes of a string or bytes member, which hashing or
// comparing it reads, and 0 for any other.
func memberBytes(v ref.Val) uint64 {
	switch v := v.(type) {
	case types.String:
		return uint64(len(v))
	case types.Bytes:
		return uint64(len(v))
	}
	return 0
}

// distinctList is the members of l, n of them, without repeats.
func distinctList(l traits.Lister, n int64) ref.Val {
	seen := make(map[any]bool, n)
	var out []ref.Val
	for i := range n {
		v := l.Get(types.Int(i))
		k := memberKey(v)
		if !seen[k] {
			seen[k] = true
			out = append(out, v)
		}
	}
	return types.NewRefValList(types.DefaultTypeAdapter, out)
}

// memberKey is a map key for v, a member orderedMember took: equal where
// CEL calls two members of one type equal. A timestamp's time.Time holds a
// location, so it is keyed by its instant; a double -0 is the same key as
// 0, as CEL has them equal.
func memberKey(v ref.Val) any {
	switch v := v.(type) {
	case types.Bytes:
		return string(v)
	case types.Timestamp:
		return [2]int64{v.Unix(), int64(v.Nanosecond())}
	}
	return v.Value()
}

// sortList is the members of l, n of them, in ascending order.
func sortList(l traits.Lister, n int64) ref.Val {
	out := make([]ref.Val, n)
	for i := range out {
		out[i] = l.Get(types.Int(i))
	}
	slices.SortFunc(out, func(a, b ref.Val) int {
		c, _ := a.(traits.Comparer).Compare(b).(types.Int) // orderedMember took only such members
		return int(c)
	})
	return types.NewRefValList(types.DefaultTypeAdapter, out)
}

// orderedCosts charges distinct and sort their orderedPrice, and 1 and
// one for each member for a call on a list they do not take, whose check
// read the members up to the one it refused. A refusal's price is over the limit, so the evaluation stops on
// it.
func orderedCosts() []cost.TrackerOption {
	var opts []cost.TrackerOption
	for fn, id := range map[string]string{"distinct": distinctOverload, "sort": sortOverload} {
		opts = append(opts, cost.OverloadTracker(id, func(args []ref.Val, _ ref.Val) *uint64 {
			price := uint64(1)
			if l, ok := args[0].(traits.Lister); ok {
				n := memberCount(l)
				if p, err := orderedPrice(fn, l, n); err == nil {
					price = p
				} else {
					price += uint64(n) //nolint:gosec // a size, never below 0
				}
			}
			return &price
		}))
	}
	return opts
}

// flattenBinding is l.flatten(depth): l with each member that is a list
// replaced by its members, depth levels down. It stops once it has visited
// more than CostLimit members.
func flattenBinding(l, depth ref.Val) ref.Val {
	list, ok := l.(traits.Lister)
	if !ok {
		return types.MaybeNoSuchOverloadErr(l)
	}
	d, ok := depth.(types.Int)
	if !ok {
		return types.MaybeNoSuchOverloadErr(depth)
	}
	if d < 0 {
		return types.NewErr("flatten: the depth is %d; it flattens 0 levels or more", d)
	}
	var out []ref.Val
	visited := walkFlat(list, int64(d), CostLimit, func(v ref.Val) { out = append(out, v) })
	if visited > CostLimit {
		return overLimit("flatten", 1+visited)
	}
	return types.NewRefValList(types.DefaultTypeAdapter, out)
}

// walkFlat calls emit with each member of l that flatten keeps, depth
// levels down, in order, and is the members it visited, at every level: at
// most limit and one more, where it stops. It keeps its own stack, so a
// deep list does not deepen Go's.
func walkFlat(l traits.Lister, depth int64, limit uint64, emit func(ref.Val)) uint64 {
	type level struct {
		list  traits.Lister
		next  int64
		depth int64
	}
	stack := []level{{list: l, depth: depth}}
	var visited uint64
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next >= memberCount(top.list) {
			stack = stack[:len(stack)-1]
			continue
		}
		if visited++; visited > limit {
			return visited
		}
		v := top.list.Get(types.Int(top.next))
		top.next++
		if inner, ok := v.(traits.Lister); ok && top.depth > 0 {
			stack = append(stack, level{list: inner, depth: top.depth - 1})
			continue
		}
		emit(v)
	}
	return visited
}

// sliceBinding is l.slice(i, j), as cel-go's: a negative index, i past j
// and j past the end are errors. CEL's type guards hold its arguments to
// the overload's list, int and int.
func sliceBinding(args ...ref.Val) ref.Val {
	l, i, j := args[0].(traits.Lister), args[1].(types.Int), args[2].(types.Int)
	if err := sliceBounds(i, j, memberCount(l)); err != nil {
		return types.NewErr("slice: cannot slice(%d, %d): %v", i, j, err)
	}
	if price := slicePrice(args); price > CostLimit {
		return overLimit("slice", price)
	}
	if sliced, ok := types.MaybeSliceList(types.DefaultTypeAdapter, l, int(i), int(j)); ok {
		return sliced
	}
	out := make([]ref.Val, j-i)
	for k := range out {
		out[k] = l.Get(i + types.Int(k))
	}
	return types.NewRefValList(types.DefaultTypeAdapter, out)
}

// sliceBounds is why slice(i, j) cannot cut a list of n members, or nil.
func sliceBounds(i, j types.Int, n int64) error {
	switch {
	case i < 0 || j < 0:
		return errors.New("an index is negative")
	case i > j:
		return errors.New("the start is past the end")
	case int64(j) > n:
		return fmt.Errorf("the list holds %d members", n)
	}
	return nil
}

// slicePrice is 1 and the members l.slice(i, j) copies, none when j is
// not past i.
func slicePrice(args []ref.Val) uint64 {
	i, okI := args[1].(types.Int)
	j, okJ := args[2].(types.Int)
	if !okI || !okJ || i < 0 {
		return 1
	}
	return 1 + uint64(max(j-i, 0))
}

// listCosts charges distinct and sort (orderedCosts), flatten 1 and the
// members it visits, which the tracker counts again, and slice its
// slicePrice. A tracker sees the call's arguments and result, not its
// work, so flatten walks its list twice, and distinct and sort read their
// members a second time to price them: each takes up to twice the time its
// charge pays for, which TestListFunctionsAtTheCostLimitEndInTime times.
func listCosts() []cost.TrackerOption {
	flat := func(args []ref.Val, _ ref.Val) *uint64 {
		price := uint64(1)
		l, ok := args[0].(traits.Lister)
		depth := types.Int(1)
		if len(args) > 1 {
			depth, _ = args[1].(types.Int)
		}
		if ok && depth >= 0 {
			price += walkFlat(l, int64(depth), CostLimit, func(ref.Val) {
				// The price counts the members walkFlat visits, not the
				// members it keeps, so it emits them nowhere.
			})
		}
		return &price
	}
	opts := append(orderedCosts(),
		cost.OverloadTracker(flattenOverload, flat),
		cost.OverloadTracker(flattenDepthOverload, flat),
		cost.OverloadTracker(sliceOverload, func(args []ref.Val, _ ref.Val) *uint64 {
			price := slicePrice(args)
			return &price
		}))
	return opts
}
