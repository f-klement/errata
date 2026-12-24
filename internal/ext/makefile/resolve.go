package makefile

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	// The tests name a helper sent.
	sentfiles "github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// resolve is the reply to an extract of files, the first of which is the
// entry's Makefile: the values s reads, an error when the files do not show
// them, or no value, saying why.
func (s spec) resolve(files []wire.File, maxBytes int64) wire.ExtractReply {
	if len(files) == 0 {
		return errorReply(errors.New("errata sent no Makefile; name it with file"))
	}
	r, err := s.readFiles(files, maxBytes)
	if err != nil {
		return errorReply(err)
	}
	var values []wire.Value
	var why string
	if s.variable != "" {
		values, why, err = r.variableValues(s.variable)
	} else {
		values, why, err = r.targetValues(s.target)
	}
	switch {
	case err != nil:
		return errorReply(err)
	case len(values) > wire.MaxValues:
		return errorReply(fmt.Errorf("the files give %d values, more than %d", len(values), wire.MaxValues))
	case len(values) == 0:
		return wire.ExtractReply{NoValue: &why}
	}
	return wire.ExtractReply{Values: values}
}

// readFiles reads files, the first of which is the entry's Makefile, as
// make run in its directory reads them, or the error that stops it: a
// request sentfiles.Index refuses, another file make reads first, or
// what stops make before the end of the reading.
func (s spec) readFiles(files []wire.File, maxBytes int64) (*reader, error) {
	main := files[0]
	x, err := sentfiles.Index(files)
	if err != nil {
		return nil, err
	}
	if err := s.preferred(main, x); err != nil {
		return nil, err
	}
	r := s.read(main, x, maxBytes)
	if r.err != nil && !r.pastEnd {
		return nil, r.err
	}
	return r, nil
}

// read reads main and the files it includes, each looked up in x, the
// request's files, and checks what make checks once it has read them; the
// reader's err is what stops make.
func (s spec) read(main wire.File, x *sentfiles.Files, maxBytes int64) *reader {
	r := newReader(s, x, path.Dir(main.Path), maxBytes)
	r.readFile(main.Path, main.Data)
	if r.err == nil && s.dialect.depend {
		r.readDepend()
	}
	if r.err == nil {
		r.checkGrouped()
		r.checkAbsent()
		r.remade()
		r.snapExtra()
	}
	return r
}

// preferred refuses main when make, run in its directory with no -f,
// reads another file before it: GNU make reads GNUmakefile, makefile and
// Makefile, the first that is there. A file of the same bytes is the same
// file on a file system that ignores case.
func (s spec) preferred(main wire.File, x *sentfiles.Files) error {
	dir, base := path.Split(main.Path)
	for _, name := range s.dialect.defaults {
		if name == base {
			return nil
		}
		if f, ok := x.File(dir + name); ok && string(f.Data) != string(main.Data) {
			return fmt.Errorf("make reads %s, which is there, before %s", f.Path, main.Path)
		}
	}
	return nil
}

// errorReply is a reply of err.
func errorReply(err error) wire.ExtractReply {
	msg := err.Error()
	return wire.ExtractReply{Error: &msg}
}

// variableValues are the values of the variable name: its value once make
// has read the files, then each target-specific or pattern-specific value,
// with its targets as its condition; or why it has none, or an error when
// the files may set it out of the plugin's sight.
func (r *reader) variableValues(name string) ([]wire.Value, string, error) {
	var out []wire.Value
	v := r.vars[name]
	switch {
	case v != nil && v.undefined && v.why == "":
		if why := r.removed(name, v); why != "" {
			return nil, why, nil
		}
	case v != nil && !v.undefined:
		out = append(out, r.value(v))
	}
	out = append(out, r.scopedValues(name)...)
	if len(out) == 0 {
		return nil, "", r.unset(name)
	}
	return out, "", nil
}

// removed is why name has no value, v being its undefine, when nothing
// else may give it one: no target-specific value, nothing unknown, and no
// end of the reading before the undefine; otherwise it is empty.
func (r *reader) removed(name string, v *variable) string {
	if len(r.scoped[name]) == 0 && r.opaque == "" && r.endWhy(v.step) == "" {
		return fmt.Sprintf("the undefine at %s:%d removes %s", v.file, v.line, name)
	}
	return ""
}

// scopedValues are the values target-specific and pattern-specific
// assignments give name, none of them literal.
func (r *reader) scopedValues(name string) []wire.Value {
	var out []wire.Value
	for _, sv := range r.scoped[name] {
		text, cond := sv.text, "for "+sv.targets+" and their prerequisites, in their recipes"
		out = append(out, wire.Value{Text: &text, File: sv.file, Line: sv.line, NotLiteral: true, Condition: &cond})
	}
	return out
}

// unset is the error of a variable no file read sets: the environment or
// make's defaults may set it, or a line errata cannot read.
func (r *reader) unset(name string) error {
	if why := first(r.opaque, r.ended); why != "" {
		return fmt.Errorf("no file read sets %s, and %s", name, why)
	}
	return fmt.Errorf("no file read sets %s, so its value is the environment's or make's own default, which errata cannot see", name)
}

// value is v as a reply writes it: a recursive value make expands where it
// uses it, so one that refers to a variable is not literal; and none is
// literal once a line could have defined anything.
func (r *reader) value(v *variable) wire.Value {
	text, why := v.text, v.why
	if v.recursive && why == "" {
		if hasReference(text) {
			why = "as make expands it where it uses it, since it refers to other variables"
		} else {
			text = strings.ReplaceAll(text, "$$", "$")
		}
	}
	return r.wireValue(text, v.file, v.line, why, v.step)
}

// wireValue is a value of text at file:line, which the line read as step
// set: not literal when why or the reader's opaque is set, or the reading
// ended at that line or before it, which its condition then names.
func (r *reader) wireValue(text, file string, line int, why string, step int) wire.Value {
	why = first(first(why, r.opaque), r.endWhy(step))
	out := wire.Value{Text: &text, File: file, Line: line, NotLiteral: why != ""}
	if why != "" {
		out.Condition = &why
	}
	return out
}

// targetValues are the values of the target name: each prerequisite its
// rules name, order-only ones with that as their condition, or with a
// recipe pattern each recipe line of its rule that matches. Where a line
// sets .EXTRA_PREREQS, a target no rule names, or whose rules name no
// prerequisite, may hold the ones it adds, as a target that only sets a
// target-specific variable does in make's database, so its prerequisites
// are unknown rather than none.
func (r *reader) targetValues(name string) ([]wire.Value, string, error) {
	t := r.targets[name]
	doubt := first(first(r.opaque, r.unsureTargets), r.ended)
	if r.s.recipe == nil {
		doubt = first(doubt, r.extraWhy())
	}
	if t == nil {
		if doubt != "" {
			return nil, "", fmt.Errorf("no rule read names %s, and %s", name, doubt)
		}
		return nil, fmt.Sprintf("no rule names %s; make may still make it from an implicit rule", name), nil
	}
	values, why := r.prereqValues(t), fmt.Sprintf("the rules of %s name no prerequisite", name)
	if r.s.recipe != nil {
		values, why = r.recipeValues(name, t), fmt.Sprintf("no recipe line of %s matches %s", name, r.s.recipe)
	}
	if len(values) == 0 && doubt != "" {
		return nil, "", fmt.Errorf("%s, and %s", why, doubt)
	}
	return values, why, nil
}

// prereqValues are the prerequisites of t's rules in the order make holds
// them: in GNU make a rule with a recipe puts its own before those of the
// rules before it, one without after them, and in BSD make each rule after
// those before it; and the order-only ones come after the
// others. Each rule of a double-colon target is a rule of its own.
func (r *reader) prereqValues(t *target) []wire.Value {
	if t.double {
		var out []wire.Value
		for _, ru := range t.rules {
			out = append(out, r.prereqList([]*rule{ru})...)
		}
		return out
	}
	var first, rest []*rule
	for _, ru := range t.rules {
		if ru.recipes && r.s.dialect.recipeFirst {
			first = append(first, ru)
		} else {
			rest = append(rest, ru)
		}
	}
	slices.Reverse(first)
	return r.prereqList(append(first, rest...))
}

// prereqList are the prerequisites of rules, in order, the order-only ones
// after the others.
func (r *reader) prereqList(rules []*rule) []wire.Value {
	var normal, order []wire.Value
	for _, ru := range rules {
		for _, p := range ru.prereqs(ru.target) {
			v := r.wireValue(p.text, ru.file, ru.line, first(first(first(p.why, ru.why), r.unsureTargets), r.extraWhy()), ru.step)
			if !p.orderOnly {
				normal = append(normal, v)
				continue
			}
			if !v.NotLiteral {
				cond := "order-only"
				v.Condition = &cond
			}
			order = append(order, v)
		}
	}
	return append(normal, order...)
}

// recipeValues are the lines of the recipe make runs for t that match the
// spec's pattern, each as make hands it to the shell before it expands it:
// a line that refers to a variable is not literal, since make expands it
// in the target's own context, with its automatic and target-specific
// variables.
func (r *reader) recipeValues(name string, t *target) []wire.Value {
	var out []wire.Value
	rules := t.rules
	if !t.double {
		rules = nil
		if ru := t.recipe(r.s.dialect.firstRecipe); ru != nil {
			rules = []*rule{ru}
		}
	}
	for _, ru := range rules {
		if ru.lines == nil {
			continue
		}
		for _, l := range *ru.lines {
			text, why := l.text, first(first(first(l.why, ru.why), t.scriptWhy), r.unsureTargets)
			if hasReference(text) {
				why = first(why, "as make expands it when it runs the recipe of "+name)
			} else {
				text = strings.ReplaceAll(text, "$$", "$")
			}
			if r.s.recipe.MatchString(text) {
				out = append(out, r.wireValue(text, l.file, l.line, why, l.step))
			}
		}
	}
	return out
}

// extraWhy is why no prerequisite is literal once a line sets
// .EXTRA_PREREQS, for every target or for some: GNU make adds its final
// value to the prerequisites of each target it makes, whether the target's
// rules stand before that line or after it. bmake has no such variable.
func (r *reader) extraWhy() string {
	if r.extraPrereqs == "" || !r.s.dialect.functions {
		return ""
	}
	return "with the prerequisites .EXTRA_PREREQS at " + r.extraPrereqs + " adds"
}
