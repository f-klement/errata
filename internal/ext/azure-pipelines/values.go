package azurepipelines

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// result is what one scalar gives one job: the text, the node that
// writes it, and whether it is not literal.
type result struct {
	text       string
	at         *node
	notLiteral bool
}

// reading is how a scalar is read where it is: whether Azure Pipelines
// expands $(name) there, and the steps that run before it, any of which
// may set a variable for the steps after it.
type reading struct {
	macros bool
	before []entry
}

// templateVar matches a value that is one template expression of a
// variable alone, ${{ variables.name }} or ${{ variables['name'] }}
// ("Template expression syntax" in Azure's Define variables page).
var templateVar = regexp.MustCompile(`^\$\{\{\s*variables(?:\.([A-Za-z_][A-Za-z0-9_]*)|\[\s*'([^']*)'\s*\])\s*\}\}$`)

// macro matches $(name), the macro syntax the agent expands before a step
// runs ("Macro syntax variables" in Azure's Define variables page).
var macro = regexp.MustCompile(`\$\(([^()]*)\)`)

// predefined are the first names of the variables Azure Pipelines sets
// itself ("Use predefined variables" in Azure's documentation): a
// variable whose name starts with one of them and a dot is the run's.
var predefined = []string{"agent", "build", "checks", "environment", "pipeline", "release", "resources", "system", "task", "tf"}

// isPredefined reports whether name is a predefined variable's.
func isPredefined(name string) bool {
	first, _, ok := strings.Cut(strings.ToLower(name), ".")
	if !ok {
		return false
	}
	for _, p := range predefined {
		if first == p {
			return true
		}
	}
	return false
}

// asWritten is n's text, marked not literal or not.
func asWritten(n *node, notLiteral bool) result {
	return result{text: n.text, at: n, notLiteral: notLiteral}
}

// resolve is what the scalar n gives the job inst of sc's job, read as r
// says. A runtime expression, $[ ], is not literal, and so is a template
// expression, ${{ }}, but one of a variable alone, which is the
// variable's value. $(name) is the variable's value where the agent
// expands macros, and not literal elsewhere.
func (sc *scope) resolve(n *node, inst *instance, r reading) (result, error) {
	text := strings.TrimSpace(n.text)
	switch {
	case n.typed || strings.HasPrefix(text, "$["):
		return asWritten(n, true), nil
	case templateVar.MatchString(n.text):
		return sc.compileVar(n, inst)
	case strings.Contains(n.text, "${{"):
		return asWritten(n, true), nil
	case !strings.Contains(n.text, "$("):
		return asWritten(n, false), nil
	case !r.macros:
		return asWritten(n, true), nil
	}
	return sc.expand(n, inst, r)
}

// compileVar is the value of the variable ${{ variables.name }} names in
// n, as a template expression reads it at compile time, at the line that
// sets it, and n as written, not literal, when no level sets it: the
// pipeline's settings may.
func (sc *scope) compileVar(n *node, inst *instance) (result, error) {
	m := templateVar.FindStringSubmatch(n.text)
	name := m[1] + m[2]
	if isPredefined(name) {
		return asWritten(n, true), nil
	}
	def, err := sc.lookup(name, inst, true)
	if def == nil || err != nil {
		return asWritten(n, true), err
	}
	return valueOf(def)
}

// expand is n with each $(name) replaced by the variable's value. A value
// that is one macro alone is the variable's value at the line that sets
// it; one with text around its macros is at n's line. A macro of a
// variable no level sets, a predefined one, or one whose value is not
// literal leaves n as written, not literal. A variable a step before may
// have set is an error, which makes the value unknown. A $( that no ) of
// its own closes, such as $($(A)), the agent reads otherwise than as a
// name in parentheses (its VarUtil.ExpandValues takes the first ) after
// it), so such a value is not literal.
func (sc *scope) expand(n *node, inst *instance, r reading) (result, error) {
	ms := macro.FindAllStringSubmatchIndex(n.text, -1)
	if len(ms) != strings.Count(n.text, "$(") {
		return asWritten(n, true), nil
	}
	var b strings.Builder
	last := 0
	for _, m := range ms {
		got, ok, err := sc.macroValue(n.text[m[2]:m[3]], inst, r)
		if !ok || err != nil {
			return asWritten(n, true), err
		}
		if len(ms) == 1 && m[0] == 0 && m[1] == len(n.text) {
			return got, nil
		}
		b.WriteString(n.text[last:m[0]])
		b.WriteString(got.text)
		last = m[1]
	}
	b.WriteString(n.text[last:])
	return result{text: b.String(), at: n}, nil
}

// macroValue is the literal value of the variable name, and false when
// it has none: no level sets it, it is predefined, or its value is not
// literal.
func (sc *scope) macroValue(name string, inst *instance, r reading) (result, bool, error) {
	if isPredefined(name) {
		return result{}, false, nil
	}
	def, err := sc.lookup(name, inst, false)
	if def == nil || err != nil {
		return result{}, false, err
	}
	if why := maySet(r.before); why != "" {
		return result{}, false, fmt.Errorf("$(%s) is unknown: %s, and the agent expands $(%s) when the step starts, after it", name, why, name)
	}
	got, err := valueOf(def)
	return got, err == nil && !got.notLiteral, err
}

// valueOf is the value a variable's definition gives: its value's text,
// not literal when the value is an expression or a macro, which the run
// evaluates, or is empty, written as null or left out.
func valueOf(def definition) (result, error) {
	i, ok := def.index["value"]
	if !ok {
		return result{at: def.get("name"), notLiteral: true}, nil
	}
	v := def.vals[i]
	if v.kind != scalarNode {
		return result{}, fmt.Errorf("%s: the variable's value is %s, where Azure Pipelines reads a string", v.at(), shapes[v.kind])
	}
	notLiteral := v.typed || v.null || strings.Contains(v.text, "$(") || strings.Contains(v.text, "$[") || strings.Contains(v.text, "${{")
	return asWritten(v, notLiteral), nil
}

// scriptKeys are the steps that run a script, whose text may set a
// variable with ##vso[task.setvariable] ("Set variables in scripts" in
// Azure's Define variables page).
var scriptKeys = []string{"script", "bash", "pwsh", "powershell"}

// maySet is why one of steps may set a variable for the steps after it,
// or "" when none may: a step a template expression or a template errata
// cannot read decides, a task, which may set one through its library, a
// step that runs a task, and a script whose text names setvariable in any
// case. A checkout sets none.
func maySet(steps []entry) string {
	for _, e := range steps {
		if why := stepMaySet(e); why != "" {
			return why
		}
	}
	return ""
}

// stepMaySet is why the step e may set a variable, or "".
func stepMaySet(e entry) string {
	if e.n == nil {
		return "a step before it is unknown (" + e.why + ") and may set it"
	}
	if e.n.get("checkout") != nil {
		return ""
	}
	for _, k := range scriptKeys {
		if v := e.n.get(k); v != nil {
			if strings.Contains(strings.ToLower(v.text), "setvariable") {
				return fmt.Sprintf("the %s step at %s names setvariable and may set it", k, e.n.at())
			}
			return ""
		}
	}
	if t := e.n.get("task"); t != nil {
		return fmt.Sprintf("the task %s at %s runs before it and may set it", q(t.text), e.n.at())
	}
	return fmt.Sprintf("the step at %s runs a task before it, which may set it", e.n.at())
}

// values is what the scalars ns give each job of sc's job, read as r
// says: one value for each scalar when every job sees the same, and one
// for each job of the matrix, which carries the job's name as its
// condition, when they differ.
func (sc *scope) values(ns []*node, r reading) ([]wire.Value, error) {
	var out []wire.Value
	for _, n := range ns {
		got, err := sc.perJob(func(inst *instance) (result, bool, error) {
			res, err := sc.resolve(n, inst, r)
			return res, true, err
		})
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// perJob is what read gives each job of sc's job, as values says; read
// says false for a job that sees no value. Some jobs that see a value and
// some that see none are an error.
func (sc *scope) perJob(read func(*instance) (result, bool, error)) ([]wire.Value, error) {
	insts := []*instance{nil}
	if len(sc.instances) > 0 {
		insts = insts[:0]
		for i := range sc.instances {
			insts = append(insts, &sc.instances[i])
		}
	}
	var got []result
	none := 0
	for _, inst := range insts {
		res, ok, err := read(inst)
		if err != nil {
			return nil, err
		}
		if !ok {
			none++
		}
		got = append(got, res)
	}
	return collapse(sc.where(), insts, got, none)
}

// collapse is the values of results, one for each job of insts, of
// which none see no value; at names the job.
func collapse(at string, insts []*instance, got []result, none int) ([]wire.Value, error) {
	switch {
	case none == len(got):
		return nil, nil
	case none > 0:
		return nil, fmt.Errorf("%s: some jobs of the matrix see the variable and some do not, so it holds only in some of them", at)
	}
	same := true
	for _, r := range got[1:] {
		same = same && r == got[0]
	}
	if same {
		return []wire.Value{toValue(got[0], nil)}, nil
	}
	out := make([]wire.Value, len(got))
	for i, r := range got {
		cond := "matrix " + insts[i].name
		out[i] = toValue(r, &cond)
	}
	return out, nil
}

// toValue is r as a reply carries it, with its condition.
func toValue(r result, cond *string) wire.Value {
	text := r.text
	return wire.Value{Text: &text, File: r.at.file, Line: r.at.line, NotLiteral: r.notLiteral, Condition: cond}
}

// where names sc's job in a message, or the pipeline's file for a scope
// of the pipeline alone.
func (sc *scope) where() string {
	if sc.job == nil {
		return sc.p.roots[0].file
	}
	return sc.job.at()
}
