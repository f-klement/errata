package azurepipelines

import (
	"fmt"
	"strings"
)

// definition is the variable a level sets: the mapping that holds its
// name and value, or nil when no level sets it.
type definition = *node

// lookup is the definition of the variable name the instance inst of
// sc's job sees ("Expansion of variables" in Azure's Define variables
// page): the matrix job's, else the innermost level's of job, stage and
// pipeline, and at one level the last that sets it. Names compare as
// names says. It is an error, which makes the
// value unknown, when a variable group or a list a template expression
// decides comes first, since either may set the variable, and when the
// matrix and a level both set it, an order Azure does not document.
// compile reads it as a template expression does, at compile time, when
// the matrix has not made its jobs yet.
func (sc *scope) lookup(name string, inst *instance, compile bool) (definition, error) {
	if sc.matrixWhy != "" {
		return nil, fmt.Errorf("the variable %s is unknown: %s, which may set it", name, sc.matrixWhy)
	}
	def, err := sc.inLevels(name)
	if err != nil || inst == nil {
		return def, err
	}
	m, err := matrixVar(inst, name)
	switch {
	case err != nil:
		return nil, err
	case m == nil:
		return def, nil
	case def != nil:
		return nil, fmt.Errorf("%s: the variable %s is set by the matrix job %s and at %s, and Azure Pipelines documents no order between them", m.at(), name, q(inst.name), def.at())
	case compile:
		return nil, fmt.Errorf("%s: the variable %s is set by the matrix job %s, which a template expression does not see at compile time", m.at(), name, q(inst.name))
	}
	return m, nil
}

// matrixVar is the definition the matrix job inst gives name, or nil, or
// the error of a name that may be name.
func matrixVar(inst *instance, name string) (definition, error) {
	for i, k := range inst.vars.keys {
		if ok, err := names(k, name); ok || err != nil {
			return &node{kind: mappingNode, file: k.file, line: k.line, keys: []*node{{text: "name"}, {text: "value"}},
				vals: []*node{k, inst.vars.vals[i]}, index: map[string]int{"name": 0, "value": 1}}, err
		}
	}
	return nil, nil
}

// inLevels is the definition the innermost level that decides name
// gives, the levels of sc's job, then the pipeline's roots.
func (sc *scope) inLevels(name string) (definition, error) {
	for _, level := range sc.levels {
		if def, err := inLevel(level, name); def != nil || err != nil {
			return def, err
		}
	}
	return sc.inRoots(name)
}

// inLevel is the definition the last entry of level that decides name
// gives, nil when none does, or the error of an entry that may set it
// and decides it first.
func inLevel(level []entry, name string) (definition, error) {
	for i := len(level) - 1; i >= 0; i-- {
		if def, err := decides(level[i], name); def != nil || err != nil {
			return def, err
		}
	}
	return nil, nil
}

// decides is the definition the entry e gives name, nil when it sets
// another variable, or the error of an entry that may set name unseen:
// an opaque entry, a group, and a name that may be name.
func decides(e entry, name string) (definition, error) {
	if e.n == nil {
		return nil, fmt.Errorf("the variable %s is unknown: %s", name, e.why)
	}
	if g := e.n.get("group"); g != nil {
		return nil, fmt.Errorf("%s: the variable group %s may set the variable %s, and errata does not read the library", g.at(), q(g.text), name)
	}
	n := e.n.get("name")
	if n == nil {
		return nil, nil
	}
	ok, err := names(n, name)
	if !ok {
		return nil, err
	}
	return e.n, nil
}

// names reports whether the name a file writes in n is the variable
// name, or is an error when it may be. The agent keeps a job's variables
// in a dictionary of StringComparer.OrdinalIgnoreCase (azure-pipelines-agent's
// Variables.cs), so ASCII letters fold and a non-ASCII letter folds only
// by .NET's own table: k is K but not the Kelvin sign, s is not the long
// s, where Go's Unicode folding matches both. errata matches by ASCII
// folding alone, and a name only Unicode folding matches is an error, as
// is a name a template expression writes, such as ${{ parameters.n }} or
// pre_${{ parameters.n }}, which the run may make name.
func names(n *node, name string) (bool, error) {
	switch {
	case strings.Contains(n.text, "${{"):
		return false, fmt.Errorf("%s: the variable %s is unknown: the template expression %s names a variable here, which may be %s", n.at(), name, q(n.text), name)
	case asciiFold(n.text, name):
		return true, nil
	case strings.EqualFold(n.text, name):
		return false, fmt.Errorf("%s: the variable %s is unknown: %s matches it only by a Unicode case fold, which the agent's OrdinalIgnoreCase may not make", n.at(), name, q(n.text))
	}
	return false, nil
}

// asciiFold reports whether a and b are one string when ASCII letters
// fold, every other byte compared as it is.
func asciiFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

// lowerASCII is c with an ASCII capital made small.
func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// inRoots is the definition the pipeline's roots give name. A pipeline
// that extends a template has its root's variables and the template's,
// and Azure documents no order between them, so a variable both set is
// an error.
func (sc *scope) inRoots(name string) (definition, error) {
	var got definition
	for _, root := range sc.p.roots {
		level, err := sc.p.l.vars(root.get("variables"), "variables", 0)
		if err != nil {
			return nil, err
		}
		def, err := inLevel(level, name)
		switch {
		case err != nil:
			return nil, err
		case def != nil && got != nil:
			return nil, fmt.Errorf("%s and %s both set the variable %s, the pipeline and the template it extends, and Azure Pipelines documents no order between them", got.at(), def.at(), name)
		case def != nil:
			got = def
		}
	}
	return got, nil
}

// checkVariables refuses a level's entry that is no variable Azure
// Pipelines reads: neither name nor group.
func checkVariables(level []entry) error {
	for _, e := range level {
		if e.n != nil && e.n.get("name") == nil && e.n.get("group") == nil {
			return fmt.Errorf("%s: an item of variables holds no name, group or template", e.n.at())
		}
	}
	return nil
}
