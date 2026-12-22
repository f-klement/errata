package jsonnet

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	gojsonnet "github.com/google/go-jsonnet"
)

// allowed are the names of each go-jsonnet package the package may name,
// by import path. Of go-jsonnet's own package that leaves out the
// FileImporter, which reads any path of the machine, the MemoryImporter,
// NativeFunction, and every entry point that evaluates a file by its name.
var allowed = map[string][]string{
	"github.com/google/go-jsonnet":           {"MakeVM", "VM", "Contents", "MakeContents", "MakeContentsRaw", "RuntimeError", "ColorFormatter"},
	"github.com/google/go-jsonnet/formatter": {"SnippetToRawAST"},
}

// vmMethods are the methods of a VM the package may call.
var vmMethods = []string{"Importer", "SetTraceOut", "ExtVar", "EvaluateAnonymousSnippet"}

// sources are the package's own files, parsed.
func sources(t *testing.T) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	out := map[string]*ast.File{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = f
	}
	return fset, out
}

// Guard: the package names of go-jsonnet only what allowed lists, calls
// of a VM only vmMethods, and MakeVM only in newVM, which puts the
// importer in place before anything evaluates. So no VM reads through
// go-jsonnet's FileImporter, and none registers a native function.
// Planted break: a call vm.NativeFunction in newVM.
func TestEveryVMIsMadeByNewVM(t *testing.T) {
	var all []string
	vt := reflect.TypeFor[*gojsonnet.VM]()
	for i := range vt.NumMethod() {
		all = append(all, vt.Method(i).Name)
	}
	fset, files := sources(t)
	for name, f := range files {
		locals := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if _, ok := allowed[p]; !ok {
				if strings.HasPrefix(p, "github.com/google/go-jsonnet") && p != "github.com/google/go-jsonnet/ast" {
					t.Errorf("%s imports %s, which the guard does not list", name, p)
				}
				continue
			}
			local := filepath.Base(p)
			if p == "github.com/google/go-jsonnet" {
				local = "jsonnet"
			}
			if imp.Name != nil {
				local = imp.Name.Name
			}
			locals[local] = p
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok {
					if p, ok := locals[x.Name]; ok && !slices.Contains(allowed[p], n.Sel.Name) {
						t.Errorf("%s: names %s.%s, which is none of %v", fset.Position(n.Pos()), p, n.Sel.Name, allowed[p])
					}
				}
				if slices.Contains(all, n.Sel.Name) && !slices.Contains(vmMethods, n.Sel.Name) {
					t.Errorf("%s: calls %s, a method of a VM the package does not call", fset.Position(n.Pos()), n.Sel.Name)
				}
			case *ast.FuncDecl:
				if n.Name.Name != "newVM" {
					ast.Inspect(n, func(m ast.Node) bool {
						if s, ok := m.(*ast.SelectorExpr); ok && s.Sel.Name == "MakeVM" {
							t.Errorf("%s: %s makes a VM; only newVM may", fset.Position(s.Pos()), n.Name.Name)
						}
						return true
					})
				}
			}
			return true
		})
	}
}
