package gradle

import (
	"errors"
	"fmt"
	"path"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// kindOf is what a script is by its name.
func kindOf(file string) scriptKind {
	switch path.Base(file) {
	case buildGroovy, buildKotlin:
		return buildScript
	case settingsGroovy, settingsKotlin:
		return settingsScript
	}
	return appliedScript
}

// script adds the values sel selects in the script f of b: a property of
// gradle.properties, or each declaration that matches, its value read at
// the point of the script where Gradle reads it. A declaration that may
// run other than once gives a value not literal.
func (o *out) script(sel selector, f wire.File, dsl gradlescan.DSL, b *build) error {
	if sel.kind == selProperty {
		if v, ok := b.property(*sel.name); ok {
			if err := o.add(v, true); err != nil {
				return err
			}
		}
		return b.err
	}
	r := newResolver(b, f.Path, f.Data, kindOf(f.Path))
	r.check()
	err := gradlescan.Scan(f.Data, dsl, nil, func(d gradlescan.Decl) error {
		sc := r.scopeOf(d)
		if err := o.decl(sel, r, d, sc); err != nil {
			return err
		}
		r.declare(d, sc)
		return b.err
	})
	if err == nil {
		err = b.err
	}
	return scanError(f.Path, err)
}

// scanError names the file of a scan's refusal at a line.
func scanError(file string, err error) error {
	if err == nil {
		return nil
	}
	var line *gradlescan.Error
	var depth *gradlescan.DepthError
	if errors.As(err, &line) || errors.As(err, &depth) {
		return fmt.Errorf("%s: %w", file, err)
	}
	return err
}

// decl adds the values sel selects in d.
func (o *out) decl(sel selector, r *resolver, d gradlescan.Decl, sc scope) error {
	switch sel.kind {
	case selAssign:
		return o.assignment(sel, r, d, sc)
	case selDependencies:
		return o.dependency(sel, r, d, sc)
	case selPlugins:
		return o.plugin(sel, r, d, sc)
	default:
		return nil
	}
}

// assignment adds the value d sets, when it sets one at sel's path.
func (o *out) assignment(sel selector, r *resolver, d gradlescan.Decl, sc scope) error {
	if e, ok := setValue(d); ok && matches(sel.path, d.Path) {
		return o.add(r.setting(d.Path, e, sc), !r.outside)
	}
	return nil
}

// dependency adds the field sel reads of the dependency d declares, when
// d is one of sel's configuration.
func (o *out) dependency(sel selector, r *resolver, d gradlescan.Decl, sc scope) error {
	if d.Kind != gradlescan.Dependency || !matches(sel.path, d.Path) || sel.name != nil && *sel.name != d.Conf {
		return nil
	}
	co := r.dependency(d.Value, sc)
	if co != nil && d.Rich != nil {
		// version { } constrains the version past the notation's.
		co["version"] = r.written(d.Value)
	}
	return o.pick(sel, co, r.written(d.Value), !r.outside)
}

// plugin adds the field sel reads of the plugin d requests, when d is a
// request at sel's path.
func (o *out) plugin(sel selector, r *resolver, d gradlescan.Decl, sc scope) error {
	if d.Kind != gradlescan.Plugin || !matches(sel.path, d.Path) {
		return nil
	}
	return o.pick(sel, r.pluginRequest(d, sc), r.written(d.Value), !r.outside)
}

// setValue is the value d sets at its path: an assignment's, or the one
// argument of Groovy's command call, minSdkVersion 24.
func setValue(d gradlescan.Decl) (*gradlescan.Expr, bool) {
	switch {
	case d.Kind == gradlescan.Assign:
		return d.Value, true
	case d.Kind == gradlescan.Call && d.Command && len(d.Args) == 1:
		return d.Args[0].Value, d.Args[0].Name == ""
	}
	return nil, false
}

// matches reports whether the steps of a selector name path: each step
// its name, or [*] any one name.
func matches(steps []pathstep.Step, path []string) bool {
	if len(steps) != len(path) {
		return false
	}
	for i, st := range steps {
		if st.Kind != pathstep.All && st.Name != path[i] {
			return false
		}
	}
	return true
}
