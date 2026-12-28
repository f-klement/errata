package rego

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

// opaAST is OPA's parser package, the one package of OPA the plugin
// imports.
const opaAST = "github.com/open-policy-agent/opa/v1/ast"

// parses are the names of opaAST the package may name: the parse of a
// module, the compile of a request's modules, and the types and helpers
// that read what they return. That leaves out the loading of
// capabilities, schemas or modules from a file, and every other entry
// point of OPA.
var parses = []string{
	"NewParser", "ParseModuleWithOpts", "ParserOptions", "RegoV0", "RegoV1", "IsMetadataComment", "Comment",
	"NewCompiler",
	"Module", "Rule", "Head", "Term", "Ref", "Var", "String", "Number", "Boolean", "Null",
	"Array", "Set", "Object", "Location", "Errors", "Error", "MultiValue", "SingleValue",
	"Compare", "JSON",
}

// reaches are the methods of OPA's compiler and parser that give them
// something to resolve or load: a JSON schema, whose $ref the compiler
// may fetch over HTTP, the annotations that name one, a module loader,
// and capabilities. The package may call none of them, so the compiler
// knows only the modules it is given and OPA's built in capabilities.
var reaches = []string{"WithSchemas", "WithUseTypeCheckAnnotations", "WithModuleLoader", "WithCapabilities"}

// Guard: the package imports nothing of OPA but its ast package, names of
// it only what parses lists, and calls none of the methods reaches lists,
// so it parses and compiles offline and never evaluates or loads a file.
// Planted breaks: a call ast.CompileModules in parse; the compiler given
// WithSchemas.
func TestThePackageStaysOffline(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		local := ""
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch {
			case p == opaAST:
				local = "ast"
				if imp.Name != nil {
					local = imp.Name.Name
				}
			case strings.HasPrefix(p, "github.com/open-policy-agent/"):
				t.Errorf("%s imports %s, a package of OPA besides its parser", name, p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if slices.Contains(reaches, s.Sel.Name) {
				t.Errorf("%s: calls %s, which gives OPA something to resolve or load", fset.Position(s.Pos()), s.Sel.Name)
			}
			if x, ok := s.X.(*ast.Ident); ok && local != "" && x.Name == local && !slices.Contains(parses, s.Sel.Name) {
				t.Errorf("%s: names ast.%s, which is none of %v", fset.Position(s.Pos()), s.Sel.Name, parses)
			}
			return true
		})
	}
}
