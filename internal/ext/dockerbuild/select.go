package dockerbuild

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// readBake is the values s selects in the bake definition files make: a
// target's attributes as bake resolves them, or a variable's default, in
// the order the files first write the targets or the variables, each at
// the line of the expression that writes it, or of the target's first
// block for a default bake fills in.
func (s spec) readBake(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	d, err := load(files, maxBytes)
	if err != nil {
		return nil, err
	}
	ev := newEvaluator(d, maxBytes)
	p := &picker{s: s, values: []wire.Value{}}
	if s.mode == modeVariable {
		return p.variables(ev)
	}
	r := &resolver{ev: ev, done: map[string]*resolved{}, busy: map[string]bool{}}
	for _, name := range d.names {
		if s.name != "*" && s.name != name {
			continue
		}
		t, err := r.built(name)
		if err != nil {
			return nil, err
		}
		p.tainted, p.env = t.tainted, t.env
		p.walk(t.attrs[s.steps[0].Name], s.steps[1:], along{key: s.steps[0].Name, taken: []pathstep.Step{nameStep("target"), nameStep(name), s.steps[0]}})
		if p.err != nil {
			return nil, p.err
		}
	}
	return p.values, nil
}

// variables is the values of the variables s names, through ev.
func (p *picker) variables(ev *evaluator) ([]wire.Value, error) {
	for _, name := range ev.d.order {
		if p.s.name != "*" && p.s.name != name || builtins[name] {
			continue
		}
		v, err := ev.read(ev.d.vars[name])
		if err != nil {
			return nil, err
		}
		p.walk(v, p.s.steps, along{key: name, taken: []pathstep.Step{nameStep("variable"), nameStep(name)}})
		if p.err != nil {
			return nil, p.err
		}
	}
	return p.values, nil
}

// read is v's default as a value, converted to its type when it names
// one, each part at its own line, under the environment variables that
// replace it. One with no default is "", not literal, since only the
// environment sets it.
func (ev *evaluator) read(v *variable) (*value, error) {
	var out *value
	env, err := ev.reading(func() (e error) { out, e = ev.readDefault(v); return e })
	return out.under(union(env, ev.d.overrides(v.name))), err
}

// readDefault is v's default as read reads it, before the environment.
func (ev *evaluator) readDefault(v *variable) (*value, error) {
	if v.def == nil {
		return computed("", v.defined), nil
	}
	if !v.typed && !v.unread {
		return ev.value(v.def)
	}
	val, ok, err := ev.defaultOf(v)
	if err != nil || !ok {
		return computed(v.def.text, v.def.at), err
	}
	return fromCty(val, v.def), nil
}

// picker is the values one read has picked, and the first error, after
// which it stops.
type picker struct {
	s       spec
	tainted bool     // the target's inherits are computed
	env     []string // the environment variables that replace the target's inherits
	values  []wire.Value
	err     error
}

// along is where a walk stands: the key the next value is set under and
// the steps taken, each [*] written as the name or index it matched.
type along struct {
	key   string
	taken []pathstep.Step
}

// then is a, one step further on.
func (a along) then(st pathstep.Step) along {
	a.taken = append(slices.Clip(a.taken), st)
	return a
}

// nameStep is a step that names name.
func nameStep(name string) pathstep.Step { return pathstep.Step{Kind: pathstep.Name, Name: name} }

// walk takes steps from v: a name or [*] into a map's keys, an index or
// [*] into a list's items. Where steps are left at a value the file
// computes, that is the value the key means, not literal; a literal
// scalar holds nothing further, and null nothing at all, unless the
// environment may replace the null, which then is a value the file
// computes too (unsetNull).
func (p *picker) walk(v *value, steps []pathstep.Step, a along) {
	switch {
	case v == nil || p.err != nil:
	case v.kind == null:
		p.unsetNull(v, a)
	case len(steps) == 0:
		p.end(v, a)
	case v.kind == scalar:
		if !v.literal {
			p.add(v, a)
		}
	case v.kind == object:
		p.walkMap(v, steps, a)
	default:
		p.walkList(v, steps, a)
	}
}

// unsetNull adds the null v, which bake leaves unset, as a value that is
// not literal when the environment may replace it, as the text the file
// wrote: bake then sets what the environment gives, and the key has a
// value.
func (p *picker) unsetNull(v *value, a along) {
	if len(v.env) > 0 {
		p.add(&value{kind: scalar, text: v.text, env: v.env, at: v.at}, a)
	}
}

// walkMap takes steps from the map v: each value whose key the first step
// names, or every one for [*].
func (p *picker) walkMap(v *value, steps []pathstep.Step, a along) {
	st := steps[0]
	for i, k := range v.keys {
		if st.Kind == pathstep.All || st.Kind == pathstep.Name && st.Name == k {
			p.walk(v.vals[i], steps[1:], along{key: k, taken: a.taken}.then(nameStep(k)))
		}
	}
}

// walkList takes steps from the list v: the item the first step indexes,
// or every one for [*].
func (p *picker) walkList(v *value, steps []pathstep.Step, a along) {
	st := steps[0]
	for i, item := range v.items {
		if st.Kind == pathstep.All || st.Kind == pathstep.Index && st.Index == i {
			p.walk(item, steps[1:], a.then(pathstep.Step{Kind: pathstep.Index, Index: i}))
		}
	}
}

// end adds v, where the key ends: a scalar is a value, and a list or a
// map is no value to compare, which the message names by the path to it.
func (p *picker) end(v *value, a along) {
	switch v.kind {
	case sequence:
		p.err = v.errorf("%s is a list, which is no value to compare; end the key in [*] for every item, or in an index such as [0]", keys.Text(a.taken))
	case object:
		p.err = v.errorf("%s is a map, which is no value to compare; end the key in one of its keys, or in [*] for every value", keys.Text(a.taken))
	default:
		p.add(v, a)
	}
}

// add appends v, unless the request already holds wire.MaxValues.
func (p *picker) add(v *value, a along) {
	if len(p.values) == wire.MaxValues {
		p.err = fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the key or the name", v.file, v.line, wire.MaxValues)
		return
	}
	text, key := v.text, a.key
	out := wire.Value{Text: &text, File: v.file, Line: v.line, NotLiteral: !v.literal || p.tainted, Key: &key}
	var conds []string
	if p.s.fans() {
		conds = append(conds, keys.Text(a.taken))
	}
	if env := union(v.env, p.env); len(env) > 0 {
		conds = append(conds, unlessSet(env))
	}
	if len(conds) > 0 {
		cond := strings.Join(conds, ", ")
		out.Condition = &cond
	}
	p.values = append(p.values, out)
}

// unlessSet is the condition of a value that holds unless the environment
// docker buildx bake runs in sets one of names, worded as the taskrunner
// kind words the condition of a go-task env value.
func unlessSet(names []string) string {
	list := names[len(names)-1]
	if len(names) > 1 {
		list = strings.Join(names[:len(names)-1], ", ") + " or " + list
	}
	return "unless the environment docker buildx bake runs in sets " + list
}
