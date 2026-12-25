package terraform

import (
	"fmt"
	"slices"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// variable is the value the spec's variable takes from the module's
// files, in the order Terraform's documentation gives for variable
// definition precedence, each later layer in place of the one before:
// the variable's default, terraform.tfvars, terraform.tfvars.json, each
// *.auto.tfvars and *.auto.tfvars.json in the order of their names, then
// each var file in the spec's order, as -var-file arguments. TF_VAR_
// variables, which come before the files, and -var arguments, which come
// with -var-file, are the environment's and the command line's, which
// errata never reads; the value is the files'.
//
// Terraform parses every tfvars layer whole, so a layer that does not
// parse refuses the run, and so the read; and it reads the value each
// declared variable ends up with, so one it cannot read without
// variables and functions refuses it too, whichever variable it sets.
func (r *reader) variable() (result, error) {
	m, why, err := r.module()
	if err != nil || m == nil {
		return none("%s", why), err
	}
	v, ok := m.variables[r.s.variable]
	if !ok {
		return none("no variable %s is declared in %s", r.s.variable, r.where()), nil
	}
	st, folded, err := r.effective(m, v)
	if err != nil {
		return result{}, err
	}
	if st == nil {
		return none("the variable %s has no default and no file sets it; Terraform asks for it, or takes it from -var or TF_VAR_%s", v.name, v.name), nil
	}
	val, err := r.typed(v, *st)
	if err == nil && folded {
		val.NotLiteral = true
	}
	return result{values: []wire.Value{val}}, err
}

// effective is the setting v takes, its default's or the last layer's
// that sets it, nil when none does; whether a layer may be a file of
// another case; or the error that makes Terraform refuse the run.
func (r *reader) effective(m *module, v *variable) (*setting, bool, error) {
	won, folded, err := r.layers()
	if err == nil {
		err = r.evaluable(m, won)
	}
	if w, ok := won[v.name]; ok {
		return &w, folded, err
	}
	return v.def, folded, err
}

// layers is the setting each variable takes from the tfvars layers, the
// last that sets it, and whether a file the directory holds may be one
// of them on a file system that ignores case, and so may set any of them.
func (r *reader) layers() (map[string]setting, bool, error) {
	names := append([]string{tfvarsName, tfvarsJSON}, r.tree.autoFiles()...)
	won := map[string]setting{}
	folded := false
	for i, n := range append(names, r.s.varFiles...) {
		explicit := i >= len(names)
		folded = folded || (i < 2 || explicit) && r.tree.folded(n)
		f, ok := r.tree.file(n)
		if !ok {
			if explicit {
				return nil, false, fmt.Errorf("%s: the var file is not there, and Terraform refuses a -var-file it cannot read", r.s.path(n))
			}
			continue
		}
		if err := r.layer(f, won); err != nil {
			return nil, false, err
		}
	}
	return won, folded, nil
}

// evaluable refuses the run, as Terraform does, when the value a layer
// gives a declared variable is not one Terraform can read without
// variables and functions. Terraform reads only the last value of each
// declared variable, so one that a later layer sets again is never read,
// nor is a value for a variable no file declares. The variables are
// checked in the order of their names, so the error is one whatever the
// map's order.
func (r *reader) evaluable(m *module, won map[string]setting) error {
	names := make([]string, 0, len(won))
	for n := range won {
		if _, ok := m.variables[n]; ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		if _, diags := won[n].expr.Value(nil); diags.HasErrors() {
			return diagError(won[n].file, diags)
		}
	}
	return nil
}

// layer sets in won each attribute of f, a tfvars file, refusing a file
// that holds a block or a value Terraform cannot read without variables
// and functions.
func (r *reader) layer(f wire.File, won map[string]setting) error {
	body, err := parse(f, r.maxBytes)
	if err != nil {
		return err
	}
	attrs, diags := body.JustAttributes()
	if diags.HasErrors() {
		return diagError(f, diags)
	}
	for name, a := range attrs {
		won[name] = setting{a.Expr, f}
	}
	return nil
}

// typed is st's value for v as Terraform takes it: converted to v's type
// when that is string, number, bool or any, and not literal when it is
// another, which the kind does not convert. A value the type refuses is an
// error.
func (r *reader) typed(v *variable, st setting) (wire.Value, error) {
	val, err := r.value(st, v.name, "the variable "+v.name)
	if err != nil || val.NotLiteral {
		return val, err
	}
	c, _ := constant(st.expr)
	if _, ok := v.primitive(); !ok {
		val.NotLiteral = true
		return val, nil
	}
	out, err := r.convert(v, st, c)
	if err != nil {
		return wire.Value{}, err
	}
	s := text(out)
	val.Text = &s
	return val, nil
}
