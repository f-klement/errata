package jsonnet

import (
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-jsonnet/ast"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// What the watchdog counts is the heap and the stacks, and a cap is
// passed only above it.
func TestTheWatchdogCountsHeapAndStacks(t *testing.T) {
	if got := heldBy(&runtime.MemStats{HeapAlloc: 5, StackInuse: 3}); got != 8 {
		t.Fatalf("held %d, want 8", got)
	}
	if past(8, 8) || !past(9, 8) || past(7, 8) {
		t.Fatal("past is not held > most")
	}
}

// line places a jsonnet location as errata counts lines: a line before
// the first is the first, a column past the end of the file is its last
// line, and a CR alone ends a line.
func TestLinePlacesAJsonnetLocation(t *testing.T) {
	data := []byte("a\rb\nc\nd")
	for _, c := range []struct {
		loc  ast.Location
		want int
	}{
		{ast.Location{}, 1},
		{ast.Location{Line: 1, Column: 1}, 1},
		{ast.Location{Line: 1, Column: 3}, 2},
		{ast.Location{Line: 2, Column: 1}, 3},
		{ast.Location{Line: 3, Column: 1}, 4},
		{ast.Location{Line: 3, Column: 2}, 4},
		{ast.Location{Line: 9, Column: 1}, 4},
		{ast.Location{Line: 2, Column: 0}, 2},
	} {
		if got := line(data, c.loc); got != c.want {
			t.Errorf("%+v: line %d, want %d", c.loc, got, c.want)
		}
	}
	if got := line([]byte("x\n"), ast.Location{Line: 2, Column: 1}); got != 1 {
		t.Errorf("past the last line end: line %d, want 1", got)
	}
	if got := line(nil, ast.Location{Line: 1, Column: 1}); got != 1 {
		t.Errorf("an empty file: line %d, want 1", got)
	}
}

// up is the node k levels up, nil past the top.
func TestUpIsTheNodeKLevelsUp(t *testing.T) {
	a, b := &ast.Var{Id: "a"}, &ast.Var{Id: "b"}
	above := []ast.Node{a, b}
	if up(above, 1) != b || up(above, 2) != a || up(above, 3) != nil {
		t.Fatal("up names the wrong node")
	}
}

// children leaves out a nil field: an object field's absent name
// expression and method.
func TestChildrenLeavesOutNilFields(t *testing.T) {
	tree, err := parse("f", []byte("{ a: 1 }"))
	if err != nil {
		t.Fatal(err)
	}
	got := children(tree)
	if len(got) != 1 {
		t.Fatalf("children %#v, want the field's value alone", got)
	}
	if _, ok := got[0].(*ast.LiteralNumber); !ok {
		t.Fatalf("child %#v, want the number", got[0])
	}
}

// The walk stops after maxWalk steps, so a variable bound to itself ends
// it, and a walker at the bound walks no further.
func TestTheWalkIsBounded(t *testing.T) {
	tree, err := parse("f", []byte("local x = x; x"))
	if err != nil {
		t.Fatal(err)
	}
	segs := []evaltree.Seg{{Name: "a"}}
	w := &walker{}
	if o := w.walk(at{file: "f", node: tree}, segs, nil); o.landed != nil || w.steps != maxWalk {
		t.Fatalf("outcome %+v after %d steps, want none after %d", o, w.steps, maxWalk)
	}
	obj, err := parse("f", []byte("{ a: 1 }"))
	if err != nil {
		t.Fatal(err)
	}
	w = &walker{steps: maxWalk}
	if o := w.walk(at{file: "f", node: obj}, segs, nil); o.landed != nil || o.deep != nil {
		t.Fatalf("a walker at the bound walked on: %+v", o)
	}
	fn, err := parse("f", []byte("((function(x) x))"))
	if err != nil {
		t.Fatal(err)
	}
	w = &walker{steps: maxWalk - 2}
	if _, ok := w.callee(at{file: "f", node: fn}); ok {
		t.Fatal("callee walked past the bound")
	}
	w = &walker{}
	if _, ok := w.callee(at{file: "f", node: fn}); !ok {
		t.Fatal("callee did not reach the function")
	}
}

// An index past a literal list's end places nothing in it.
func TestAnIndexPastAListPlacesNothing(t *testing.T) {
	tree, err := parse("f", []byte("[1]"))
	if err != nil {
		t.Fatal(err)
	}
	deep := &spot{file: "f"}
	for _, i := range []int{1, 2} {
		o := (&walker{}).item(at{file: "f", node: tree}, tree.(*ast.Array), []evaltree.Seg{{Index: i, IsIndex: true}}, deep)
		if o.landed != nil || o.deep != deep {
			t.Errorf("index %d: %+v", i, o)
		}
	}
	o := (&walker{}).item(at{file: "f", node: tree}, tree.(*ast.Array), []evaltree.Seg{{Name: "a"}}, deep)
	if o.landed != nil || o.deep != deep {
		t.Errorf("a name: %+v", o)
	}
}

// An object's local is followed to its literal, and its method is not.
func TestAnObjectsLocalIsFollowed(t *testing.T) {
	code := "{\n  local l = {\n    a: 1,\n  },\n  local m(x) = x,\n  v: l,\n  w: m(2),\n}\n"
	want(t, read(t, specOf("v.a", opts{}), files("main.jsonnet", code)...), "main.jsonnet:3=1")
	want(t, read(t, specOf("w", opts{}), files("main.jsonnet", code)...), "main.jsonnet:7=2")
}

// A path that ends at a list or an object, or reaches a function, is
// refused, naming what it reached.
func TestAPathEndsAtAScalar(t *testing.T) {
	code := "{ l: [1], o: { a: 1 }, g: function(x) x }\n"
	for p, msg := range map[string]string{
		"l": "the path ends at a list at l; add a step",
		"o": "the path ends at an object at o; add a step",
		"g": "the path reaches a function",
	} {
		wantContains(t, read(t, specOf(p, opts{}), files("main.jsonnet", code)...), "error: ", msg)
	}
}

// jpath and ext_vars take up to their bounds.
func TestTheBoundsOfASpecAreTaken(t *testing.T) {
	var dirs []string
	for i := range maxJpath {
		dirs = append(dirs, "d"+strings.Repeat("x", i))
	}
	var kv []string
	for i := range maxArgs {
		kv = append(kv, "a"+strings.Repeat("b", i), "v")
	}
	b := ext.Build(t, specOf("a", opts{jpath: dirs, extVars: kv}))
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
}

// The guard's walk and the placing of many values take time linear in the
// file: over 8000 items each takes at most eight times the CPU time it
// takes over 2000 and a pause (extracttest.WithinTime), where the guard
// read every place's file again (each LocationRange points at the file's
// lines) and each value counted its file's lines from the top. Planted
// breaks: within walking a LocationRange; walker.placer making a placer
// for each value.
func TestTheGuardAndThePlacingAreLinear(t *testing.T) {
	guard := func(n int) func() {
		data := []byte(longList(n))
		tree, err := parse("f", data)
		if err != nil {
			t.Fatal(err)
		}
		return func() {
			if _, err := refusal("f", data, tree); err != nil {
				t.Error(err)
			}
		}
	}
	extracttest.WithinTime(t, 0, guard(8000), guard(2000))
	place := func(n int) func() {
		f := wire.File{Path: "f", Data: []byte(longList(n))}
		return func() {
			w := &walker{placers: map[string]placer{}}
			for l := 1; l <= n; l++ {
				if got := w.placer(f).line(ast.Location{Line: l, Column: 1}); got != l {
					t.Fatalf("line %d placed at %d", l, got)
				}
			}
		}
	}
	extracttest.WithinTime(t, 0, place(8000), place(2000))
}
