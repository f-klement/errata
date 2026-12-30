package pyframework

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// setting is a value a framework takes for a setting: the binding that
// holds it, the name it stands under, and the environment variable the
// framework reads in its place before it, if any, as Celery reads
// CELERY_BROKER_URL before broker_url, with whether it matches the name in
// any case.
type setting struct {
	b    binding
	name string
	// env are the variables the framework reads before the binding, in its
	// order; fold is whether it matches their names in any case; also is
	// another source it reads before the binding but after them, such as a
	// pydantic settings class's env file, "" for none.
	env  []string
	fold bool
	also string
}

// values are the values p selects in the setting's value, as the file at
// the binding's module writes them: a value an environment read gives
// comes twice, its default while the variable is not set and a value not
// literal while it is, each with that condition; and when the framework
// reads a variable or another source before the binding, each value holds
// while neither sets it, and one value not literal stands for each.
func (s setting) values(p core.Path, limit int64) ([]wire.Value, error) {
	unsetReads, setReads := map[string]envRead{}, map[string]envRead{}
	src := core.Source{File: s.b.mod.path, Limit: limit}
	off, err := src.Values(p, root(s.name, resolved(s.b, s.b.node, unset, unsetReads)))
	if err != nil {
		return nil, err
	}
	on, err := src.Values(p, root(s.name, resolved(s.b, s.b.node, set, setReads)))
	if err != nil {
		return nil, err
	}
	if len(off) != len(on) {
		return nil, fmt.Errorf("%s:%d: the path selects %d values while the environment sets the variables %s reads, and %d while it does not; errata cannot pair them", s.b.mod.path, s.b.node.Line, len(on), s.name, len(off))
	}
	var out []wire.Value
	for i := range off {
		out = append(out, pair(off[i], on[i], setReads)...)
	}
	return s.overridden(out), nil
}

// root is the mapping that holds n under name, for a path whose first step
// is the setting's name.
func root(name string, n *core.Node) *core.Node {
	r := core.NewMapping(n.Line)
	r.Set(name, n)
	return r
}

// pair is the value one place of the setting holds in each reading: the
// value alone when the two agree, else the default while the variable is
// not set and a value not literal while it is. A difference no read
// accounts for gives the value not literal.
func pair(off, on check.Value, reads map[string]envRead) []wire.Value {
	if off.Text == on.Text && off.NotLiteral == on.NotLiteral && off.At == on.At {
		return []wire.Value{wireValue(off, "")}
	}
	r, ok := reads[on.Text]
	if !ok {
		on.NotLiteral = true
		return []wire.Value{wireValue(on, "")}
	}
	on.NotLiteral = true
	return []wire.Value{
		wireValue(off, "the environment does not set "+r.name),
		wireValue(on, "the environment sets "+r.name),
	}
}

// overridden is out, the values of the binding, under the setting's own
// sources read before it: each value holds while none of them sets the
// setting, and one value not literal stands for each source.
func (s setting) overridden(out []wire.Value) []wire.Value {
	var unsetBy []string
	var extra []wire.Value
	for _, e := range s.env {
		name := e
		if s.fold {
			name += " in any case"
		}
		unsetBy = append(unsetBy, "the environment does not set "+name)
		extra = append(extra, notLiteral(s, e, "the environment sets "+name))
	}
	if s.also != "" {
		unsetBy = append(unsetBy, s.also+" does not set it")
		extra = append(extra, notLiteral(s, s.name, s.also+" sets it and the environment does not"))
	}
	for i := range out {
		conds := unsetBy
		if out[i].Condition != nil {
			conds = append(slices.Clone(unsetBy), *out[i].Condition)
		}
		if len(conds) > 0 {
			c := "while " + strings.Join(conds, " and ")
			out[i].Condition = &c
		}
	}
	for i := range extra {
		c := "while " + *extra[i].Condition
		extra[i].Condition = &c
	}
	return append(out, extra...)
}

// notLiteral is the value not literal that stands for a source of s's
// setting errata does not read, under cond, at the binding's line.
func notLiteral(s setting, text, cond string) wire.Value {
	return wire.Value{Text: &text, File: s.b.mod.path, Line: s.b.node.Line, NotLiteral: true, Condition: &cond}
}

// wireValue is v as the reply carries it, with cond when there is one.
func wireValue(v check.Value, cond string) wire.Value {
	text := v.Text
	out := wire.Value{Text: &text, File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
	if cond != "" {
		out.Condition = &cond
	}
	return out
}
