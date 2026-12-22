package jsonnet

import (
	"testing"
	"time"

	"github.com/google/go-jsonnet/ast"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzBytes is the most bytes a fuzz input's file holds. Without
// functions, comprehensions or self, what a file computes grows at most
// with each operator it writes, so a short file evaluates at once.
const fuzzBytes = 160

// evaluable reports whether code is Jsonnet a fuzz target may evaluate:
// short, and with nothing that loops or recurses, so no input runs on past
// the target's deadline into the inputs after it.
func evaluable(code []byte) bool {
	if len(code) > fuzzBytes {
		return false
	}
	tree, err := parse("f", code)
	if err != nil {
		return true
	}
	ok := true
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		switch n := n.(type) {
		case *ast.Function, *ast.Apply, *ast.ArrayComp, *ast.ObjectComp, *ast.Self, *ast.SuperIndex, *ast.InSuper, *ast.Dollar:
			ok = false
		case *ast.Local:
			for _, b := range n.Binds {
				if b.Fun != nil {
					ok = false
				}
			}
		case *ast.Object:
			for _, f := range n.Fields {
				if f.Method != nil {
					ok = false
				}
			}
		}
		for _, c := range children(n) {
			walk(c)
		}
	}
	walk(tree)
	return ok
}

// Whatever the entry's file and the file it may import hold, and whatever
// the path, the reply is one errata takes: each value in a file sent, on a
// line the file has.
func FuzzExtract(f *testing.F) {
	f.Add([]byte("local l = import 'l.libsonnet';\nl + { a: { b: 1 } }\n"), []byte("{ c: 'x', a: { d: [1, 'y'] } }"), "a[*]")
	f.Add([]byte("{ a: [ { n: 'x', v: 1 }, { n: 'y', v: 2 } ] }"), []byte(""), "a[?@.n == 'y'].v")
	f.Add([]byte("{\r a:\r 1 }"), []byte(""), "a")
	f.Add([]byte("{ a: importstr 'l.libsonnet' }"), []byte("x\ny"), "a")
	f.Add([]byte("{ a:: 1, b: if true then 'x' else 'y', c: 1 + 2 }"), []byte(""), "[*]")
	f.Add([]byte("{ a: std.native('x')('y') }"), []byte(""), "a")
	f.Add([]byte("{ ['a' + 'b']: 1 }+{c:2}"), []byte(""), "ab")
	f.Fuzz(func(t *testing.T, main, lib []byte, path string) {
		if !evaluable(main) || !evaluable(lib) {
			t.Skip()
		}
		defer func(d time.Duration) { deadline = d }(deadline)
		deadline = 2 * time.Second
		defer settle(t)
		b := ext.Build(t, specOf(path, opts{imports: []string{"l.libsonnet"}}))
		if b.Error != nil {
			return
		}
		ext.Within(1<<16).ExtractBuilt(t, b, wire.File{Path: "m.jsonnet", Data: main}, wire.File{Path: "l.libsonnet", Data: lib})
	})
}

// Whatever a file holds, the guard decides without failing, and a file it
// passes holds no std that is not named as std.name.
func FuzzGuard(f *testing.F) {
	f.Add([]byte("local f(a=std) = 1; f()"))
	f.Add([]byte("{ v: std.native('x')('y'), w: [std.length(x) for x in [std]] }"))
	f.Add([]byte("std.thisFile"))
	f.Fuzz(func(t *testing.T, code []byte) {
		tree, err := parse("f", code)
		if err != nil {
			return
		}
		if _, err := refusal("f", code, tree); err != nil {
			return
		}
		var walk func(n, parent ast.Node)
		walk = func(n, parent ast.Node) {
			if v, ok := n.(*ast.Var); ok && v.Id == "std" {
				if ix, ok := parent.(*ast.Index); !ok || ix.Target != n {
					t.Fatalf("the guard passed std as a value in %q", code)
				}
			}
			for _, c := range children(n) {
				walk(c, n)
			}
		}
		walk(tree, nil)
	})
}
