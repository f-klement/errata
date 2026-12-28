package rego

import (
	"fmt"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// compile refuses the modules of a request when OPA's compiler refuses
// them together, as `opa check` and `opa eval -d` do: an unsafe variable,
// a recursion, a type error, a rule that conflicts with another or with a
// package, two defaults, an import that shadows another. The refusal is
// the compiler's first error, at its line of the module's file.
//
// Print statements are enabled, as opa check and opa eval enable them:
// with them off the compiler erases each print call before the safety
// check, and would pass print(y) with y undeclared. The option changes
// only what the compiler checks and how it rewrites the call; print
// writes only when a policy is evaluated, and the plugin evaluates none.
//
// The compiler runs offline: it has OPA's capabilities built in, no
// schema and no annotation that would make it resolve one (parse refuses
// a module whose METADATA declares schemas), and no module loader, so it
// reads no file and reaches no network (guard_test.go holds the package
// to that). A call to a function OPA does not know passes, as
// Gatekeeper's external_data and conftest's parse_config do in the
// policies those tools run; such a call is no constant, so a rule that
// makes one is not literal.
func compile(mods []*module, files []wire.File) error {
	if len(mods) == 0 {
		return nil
	}
	byName := make(map[string]*ast.Module, len(mods))
	for _, m := range mods {
		byName[m.name] = m.mod
	}
	c := ast.NewCompiler().WithAllowUndefinedFunctionCalls(true).WithEnablePrintStatements(true)
	c.Compile(byName)
	if !c.Failed() {
		return nil
	}
	return compileError(c.Errors, mods, files)
}

// compileError is the first of errs, the compiler's, at the line of the
// module it names, or naming the files when it names none.
func compileError(errs ast.Errors, mods []*module, files []wire.File) error {
	first := errs[0]
	msg := strings.Join(strings.Fields(first.Message), " ") // a conflict lists the rules it names on lines of their own
	if len(errs) > 1 {
		msg += fmt.Sprintf(" (the first of %d errors)", len(errs))
	}
	if first.Location != nil {
		for _, m := range mods {
			if m.name == first.Location.File {
				return fmt.Errorf("%s:%d: %s%s", m.file, m.lineOf(first.Location.Offset), whereText(m.where), msg)
			}
		}
	}
	return fmt.Errorf("%s: %s", serve.FilesText(files), msg)
}
