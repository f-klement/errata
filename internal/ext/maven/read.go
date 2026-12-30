package maven

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in each POM of files that context does not
// name, in the files' order. Every file is a POM, but a maven.config, and
// any of them may be another's parent or BOM. The values may spend
// max_bytes on their expansion in all.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	pr, targets, err := s.load(files, maxBytes)
	if err != nil {
		return nil, err
	}
	values := []wire.Value{}
	for _, p := range targets {
		m, err := pr.model(p)
		if err != nil {
			return nil, err
		}
		vs, err := s.sel.values(m)
		if err != nil {
			return nil, err
		}
		if values = append(values, vs...); len(values) > wire.MaxValues {
			return nil, fmt.Errorf("%s selects more than %d values, the most a plugin returns", s.sel.text(), wire.MaxValues)
		}
	}
	return values, nil
}

// load parses files: the maven.config files, and the POMs, each either one
// to read values from or, when context names it, one read only as another's
// parent or BOM. Each POM is known by its clean name (sent.Index), which a
// parent's relativePath is looked up by.
func (s spec) load(files []wire.File, maxBytes int64) (*project, []*pom, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, nil, err
	}
	pr := &project{poms: map[string]*pom{}, models: map[*pom]*model{}, budget: maxBytes}
	for _, c := range s.context {
		if _, ok := x.File(c); !ok {
			return nil, nil, fmt.Errorf("context names %s, which is none of the entry's files; list it under file or files too", strconv.Quote(c))
		}
	}
	var targets []*pom
	names := x.Names()
	for i, f := range files {
		name := names[i]
		if isConfig(name) {
			c, err := parseConfig(f.Path, f.Data)
			if err != nil {
				return nil, nil, err
			}
			pr.configs = append(pr.configs, c)
			continue
		}
		p, err := parsePOM(name, f.Data, maxBytes)
		if err != nil {
			return nil, nil, err
		}
		pr.poms[name] = p
		pr.order = append(pr.order, p)
		if !slices.Contains(s.context, name) {
			targets = append(targets, p)
		}
	}
	return pr, targets, nil
}

// out is a value as the reply carries it.
func out(r resolved, key, condition string) wire.Value {
	v := wire.Value{Text: &r.s, File: r.file, Line: r.line, NotLiteral: !r.known}
	if key != "" {
		v.Key = &key
	}
	if condition != "" {
		v.Condition = &condition
	}
	return v
}

// values is what s selects in m's POM, a version written out
// (writtenOut).
func (s selector) values(m *model) ([]wire.Value, error) {
	vs, err := s.selected(m)
	if s.part != partProperty && (s.name == "version" || s.name == "parent.version") {
		for i, v := range vs {
			if !v.NotLiteral {
				text := writtenOut(*v.Text)
				vs[i].Text = &text
			}
		}
	}
	return vs, err
}

// shortVersion is a version of one or two numbers and nothing else.
var shortVersion = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

// writtenOut is v, a version, with zeros added up to three numbers when it
// is a shortVersion. Maven compares 1.2 as 1.2.0 (ComparableVersion of
// Maven 3.9.16 reads both as 1.2), where errata's semver reads a version of
// one or two numbers as every release it starts. Any other version, a
// range among them, is v.
func writtenOut(v string) string {
	for shortVersion.MatchString(v) {
		v += ".0"
	}
	return v
}

// selected is what s selects in m's POM, as the POM gives it.
func (s selector) selected(m *model) ([]wire.Value, error) {
	switch s.part {
	case partField:
		return s.fieldValues(m)
	case partProperty:
		return propertyValues(m, s.name)
	case partModule:
		return moduleValues(m)
	case partDep, partPlugin:
	}
	return s.collectionValues(m)
}

// fieldValues is the project field s names, expanded, or none when the POM
// leaves it out and inherits none.
func (s selector) fieldValues(m *model) ([]wire.Value, error) {
	t, err := m.field(s.name)
	if err != nil || !t.set {
		return nil, err
	}
	r, err := m.expand(t)
	if err != nil {
		return nil, err
	}
	return []wire.Value{out(r, "", "")}, nil
}

// propertyValues is the property name: the one the nearest POM sets,
// expanded, and each a profile sets, as written and not literal. Where a
// profile of that POM or a nearer one sets it too, the POM's own is not
// literal either, since the profile may be active; nor is a CI friendly
// version's, which Maven sets from the command line over the POM's.
func propertyValues(m *model, name string) ([]wire.Value, error) {
	var vs []wire.Value
	var own text
	err := m.levels(func(_ int, p *pom) bool {
		for _, pr := range p.profs {
			if t, ok := pr.props[name]; ok {
				vs = append(vs, out(raw(t), name, profileCondition(p, pr)))
			}
		}
		own = p.props[name]
		return own.set
	})
	if err != nil {
		return nil, err
	}
	if !own.set {
		return vs, nil
	}
	r, err := m.expand(own)
	if err != nil {
		return nil, err
	}
	if len(vs) > 0 || slices.Contains(ciFriendly, name) {
		r = raw(own)
	}
	return append([]wire.Value{out(r, name, "")}, vs...), nil
}

// raw is t as written, not literal.
func raw(t text) resolved { return resolved{s: t.s, file: t.file, line: t.line} }

// profileCondition names a profile in a value's condition.
func profileCondition(p *pom, pr profile) string {
	return "profile " + strconv.Quote(pr.id) + " of " + p.file + " is active"
}

// moduleValues is each module the POM lists, expanded, and each a
// profile of it lists, as written and not literal. Modules are not
// inherited.
func moduleValues(m *model) ([]wire.Value, error) {
	p := m.chain[0]
	var vs []wire.Value
	for _, t := range p.modules {
		r, err := m.expand(t)
		if err != nil {
			return nil, err
		}
		vs = append(vs, out(r, "", ""))
	}
	for _, pr := range p.profs {
		for _, t := range pr.modules {
			vs = append(vs, out(raw(t), "", profileCondition(p, pr)))
		}
	}
	return vs, nil
}
