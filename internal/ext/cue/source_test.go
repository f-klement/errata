package cue

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// allowed are the names of each package the plugin's own files may name
// beyond the standard library's pure ones, by import path. Of os that is
// LookupEnv alone; of cuelang.org/go it leaves out load.Config's every
// maker but newConfig, the registry client, the tag variables, which read
// the clock and the host, and cuecontext's options, which add an
// interpreter or an injection. It holds names a package qualifies alone:
// a method, such as one of Value's, it does not see.
var allowed = map[string][]string{
	"os":                            {"LookupEnv"},
	"cuelang.org/go/cue":            {"Value", "Context", "Kind", "MakePath", "Str", "Index", "StructKind", "ListKind", "StringKind", "BytesKind", "IntKind", "FloatKind", "NumberKind", "BoolKind", "NullKind"},
	"cuelang.org/go/cue/ast":        {"Attribute", "BasicLit", "BinaryExpr", "Expr", "Field", "File", "Node", "ParenExpr", "UnaryExpr", "Walk"},
	"cuelang.org/go/cue/build":      {"Instance"},
	"cuelang.org/go/cue/cuecontext": {"New"},
	"cuelang.org/go/cue/errors":     {"Errors"},
	"cuelang.org/go/cue/load":       {"Config", "Instances"},
	"cuelang.org/go/cue/parser":     {"Config", "ParseFile", "PackageClauseOnly"},
	"cuelang.org/go/cue/token":      {"AND", "MUL", "OR", "Pos", "Token"},
	"cuelang.org/go/mod/modfile":    {"File", "ParseLocal", "ParseNonStrict"},
	"cuelang.org/go/mod/module":     {"SourceLoc", "Version"},
}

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

// Guard: the package names of os and cuelang.org/go only what allowed
// lists; it makes a load.Config only in newConfig, which sets the file
// system, the refusing registry and an empty environment; and it calls
// cuecontext.New with no option. So the loader reads only what errata
// sent, never a registry or the host's variables, and no evaluation runs a
// tool or reads a file through an injection. Planted break: newConfig
// without its Registry, which let the loader build the cue command's
// registry client.
func TestEveryLoadIsConfiguredByNewConfig(t *testing.T) {
	fset, files := sources(t)
	for name, f := range files {
		locals := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if _, ok := allowed[p]; !ok {
				if strings.HasPrefix(p, "cuelang.org/") {
					t.Errorf("%s imports %s, which the guard does not list", name, p)
				}
				continue
			}
			local := filepath.Base(p)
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
			case *ast.CallExpr:
				if s, ok := n.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "New" && locals[identName(s.X)] == "cuelang.org/go/cue/cuecontext" && len(n.Args) > 0 {
					t.Errorf("%s: cuecontext.New with an option", fset.Position(n.Pos()))
				}
			case *ast.FuncDecl:
				ast.Inspect(n, func(m ast.Node) bool {
					c, ok := m.(*ast.CompositeLit)
					if !ok {
						return true
					}
					s, ok := c.Type.(*ast.SelectorExpr)
					if !ok || s.Sel.Name != "Config" || locals[identName(s.X)] != "cuelang.org/go/cue/load" {
						return true
					}
					if n.Name.Name != "newConfig" {
						t.Errorf("%s: %s makes a load.Config; only newConfig may", fset.Position(c.Pos()), n.Name.Name)
						return true
					}
					var keys []string
					for _, e := range c.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							keys = append(keys, identName(kv.Key))
						}
					}
					for _, k := range []string{"FS", "Registry", "Env", "ParseFile"} {
						if !slices.Contains(keys, k) {
							t.Errorf("%s: newConfig sets no %s", fset.Position(c.Pos()), k)
						}
					}
					return true
				})
			}
			return true
		})
	}
}

// identName is the name of x when it is an identifier.
func identName(x ast.Expr) string {
	if id, ok := x.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}
