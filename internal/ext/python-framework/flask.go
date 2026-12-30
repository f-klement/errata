package pyframework

import (
	"fmt"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// flask is the value a Flask app takes for the setting from the file at
// p: with a class, the class's member in upper case, or the member of the
// first of its bases that sets it, as app.config.from_object(cls) takes
// it; without one, what the app's config.from_mapping, config.update and
// config[...] set.
func (s spec) flask(r *resolver, p string) ([]wire.Value, string, error) {
	if s.class == "" {
		return s.appConfig(r, p)
	}
	ns, err := r.namespace(p)
	if err != nil {
		return nil, "", err
	}
	c, err := classNamed(ns, s.class)
	if err != nil {
		return nil, "", err
	}
	order, _, err := r.order(c, nil)
	if err != nil {
		return nil, "", err
	}
	if b, ok := member(order, s.name); ok {
		vs, err := setting{b: b, name: s.name}.values(s.parsed, r.limit)
		return vs, "", err
	}
	for _, o := range order {
		if !o.root() && o.b.mod.word(s.name) {
			return nil, "", fmt.Errorf("%s names %s in code errata does not read as a member of a class, such as a method or a property, so errata cannot tell whether %s has it", o.b.mod.path, s.name, s.class)
		}
	}
	return nil, fmt.Sprintf("%s and its bases set no %s, so from_object leaves the app's value as it was, Flask's default or what another call sets", s.class, s.name), nil
}
