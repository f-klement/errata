package rsyslog

import (
	"errors"
	"fmt"
	"strings"
)

// The parameters of template(), property() and constant(), from
// template.c's cnfparamdescr tables.
var (
	templateParams = []pdesc{
		{name: "name", t: pString, required: true}, {name: "type", t: pString, required: true},
		{name: "string", t: pString}, {name: "plugin", t: pString}, {name: "subtree", t: pString},
		{name: "option.stdsql", t: pBinary}, {name: "option.sql", t: pBinary}, {name: "option.json", t: pBinary},
		{name: "option.jsonf", t: pBinary}, {name: "option.casesensitive", t: pBinary},
	}
	propertyParams = []pdesc{
		{name: "name", t: pString, required: true}, {name: "outname", t: pString}, {name: "dateformat", t: pString},
		{name: "date.inutc", t: pBinary}, {name: "compressspace", t: pBinary}, {name: "caseconversion", t: pString},
		{name: "controlcharacters", t: pString}, {name: "securepath", t: pString}, {name: "format", t: pString},
		{name: "position.from", t: pInt}, {name: "position.to", t: pInt}, {name: "position.relativetoend", t: pBinary},
		{name: "field.number", t: pInt}, {name: "field.delimiter", t: pInt}, {name: "regex.expression", t: pString},
		{name: "regex.type", t: pString}, {name: "regex.nomatchmode", t: pString}, {name: "regex.match", t: pInt},
		{name: "regex.submatch", t: pInt}, {name: "droplastlf", t: pBinary}, {name: "fixedwidth", t: pBinary},
		{name: "datatype", t: pString}, {name: "onempty", t: pString}, {name: "mandatory", t: pBinary},
		{name: "spifno1stsp", t: pBinary},
	}
	constantParams = []pdesc{{name: "value", t: pString, required: true}, {name: "format", t: pString}, {name: "outname", t: pString}}
)

// templateTypes are the types of template() and the parameter each
// needs, as tplProcessCnf compares them, by the bytes as written.
var templateTypes = map[string]string{"string": "string", "plugin": "plugin", "subtree": "subtree", "list": ""}

// template reads template() and the property() and constant() objects
// of a list template in { }, and defines the template by its name, as
// tplProcessCnf does: a type it knows, the parameter that type needs and
// no other type's, a list's objects and at most one of the sql and json
// options. errata judges no more of the template: what a string template
// writes and the values of a property's options.
func (p *parser) template(t *token, list []*nv) error {
	n, err := p.peek()
	if err != nil {
		return err
	}
	body := n.punct("{")
	if body {
		p.take()
		if err := p.templateBody(); err != nil {
			return err
		}
	}
	on, list, err := enabled(list)
	if err != nil || !on {
		return err
	}
	pr, err := readParams(list, templateParams)
	if err != nil {
		return fmt.Errorf("line %d: template(): %w", t.line, err)
	}
	if err := checkTemplate(pr, body); err != nil {
		return fmt.Errorf("line %d: %w", t.line, err)
	}
	p.conf.templates[pr.get("name").vals[0]] = true
	return nil
}

// checkTemplate refuses what tplProcessCnf reports in a template's
// parameters.
func checkTemplate(pr *params, body bool) error {
	if err := templateComputed(pr); err != nil {
		return err
	}
	if err := templateType(pr, body); err != nil {
		return err
	}
	if err := templateValues(pr); err != nil {
		return err
	}
	return templateOptions(pr)
}

// templateComputed refuses a name, type or subtree from a backtick.
func templateComputed(pr *params) error {
	for _, n := range []string{"name", "type", "subtree"} {
		if v := pr.get(n); v != nil && v.computed {
			return fmt.Errorf("the template's %s comes from a backtick, which errata cannot read", n)
		}
	}
	return nil
}

// templateType refuses a type rsyslogd does not read, a parameter of
// another type's, and a { } body on any type but a list.
func templateType(pr *params, body bool) error {
	typ := pr.get("type").vals[0]
	need, ok := templateTypes[typ]
	if !ok {
		return fmt.Errorf("the template's type %q is none rsyslogd reads: string, list, subtree or plugin", typ)
	}
	for _, other := range []string{"string", "plugin", "subtree"} {
		if (pr.get(other) != nil) != (other == need) {
			return fmt.Errorf("a template of type %s takes %s, and rsyslogd reports any other of string, plugin and subtree", typ, map[bool]string{true: "the parameter " + need, false: "none of them"}[need != ""])
		}
	}
	if body != (typ == "list") {
		return fmt.Errorf("a template of type %s takes its properties and constants in { } only when it is a list", typ)
	}
	return nil
}

// templateValues refuses a string template's property rsyslogd does not
// know, and a subtree that is no variable of the JSON tree.
func templateValues(pr *params) error {
	if v := pr.get("string"); v != nil {
		if _, err := templateText(v.vals[0], false); err != nil {
			return err
		}
	}
	if v := pr.get("subtree"); v != nil && (!strings.HasPrefix(v.vals[0], "$!") || !knownProperty(v.vals[0][1:])) {
		return fmt.Errorf("the template's subtree %q is no variable under $! of the JSON tree", v.vals[0])
	}
	return nil
}

// templateOptions refuses more than one of the sql and json options.
func templateOptions(pr *params) error {
	opts := 0
	for _, o := range []string{"option.sql", "option.stdsql", "option.json", "option.jsonf"} {
		if v, ok := pr.text(o); ok && v == "on" {
			opts++
		}
	}
	if opts > 1 {
		return errors.New("the template sets more than one of option.sql, option.stdsql, option.json and option.jsonf, which rsyslogd refuses")
	}
	return nil
}

// templateBody reads the property() and constant() objects of a list
// template up to its }, which holds one at least, and checks their
// parameters: a property names one rsyslogd knows.
func (p *parser) templateBody() error {
	for first := true; ; first = false {
		t, err := p.next()
		if err != nil {
			return err
		}
		if t.punct("}") && !first {
			return nil
		}
		if t.kind != tBeginProperty && t.kind != tBeginConstant {
			return p.unexpected(t)
		}
		if err := p.templateObject(t); err != nil {
			return err
		}
	}
}

// templateObject reads one property() or constant() of a list template.
func (p *parser) templateObject(t *token) error {
	list, err := p.nvlist()
	if err != nil {
		return err
	}
	table := constantParams
	if t.kind == tBeginProperty {
		table = propertyParams
	}
	pr, err := readParams(list, table)
	if err != nil {
		return fmt.Errorf("line %d: %s(): %w", t.line, t.val, err)
	}
	if t.kind != tBeginProperty {
		return nil
	}
	v := pr.get("name")
	if v.computed || !knownProperty(v.vals[0]) {
		return fmt.Errorf("line %d: property() names %q, no property rsyslogd knows", t.line, v.vals[0])
	}
	return nil
}

// templateText checks the text of a string template as tplAddLine (for a
// $template, legacy set) and tplProcessCnf (for template(), legacy unset)
// read it, and returns what follows it: constants, in which a $template
// reads \ and the byte after it as one and a " ends the text, and
// properties between %s, each naming one rsyslogd knows, before any :
// and the options after it, which errata does not judge.
func templateText(s string, legacy bool) (string, error) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case legacy && c == '\\':
			i++
		case legacy && c == '"':
			return s[i+1:], nil
		case c == '%':
			end, err := templateProperty(s[i+1:])
			if err != nil {
				return "", err
			}
			i += end + 1
		}
	}
	return "", nil
}

// templateProperty checks the property at the start of s, after its %,
// and returns where its closing % is in s.
func templateProperty(s string) (int, error) {
	name, _ := upTo(s, "%:")
	end := strings.IndexByte(s, '%')
	switch {
	case !knownProperty(name):
		return 0, fmt.Errorf("the template writes the property %q, which rsyslogd does not know", name)
	case end < 0:
		return 0, fmt.Errorf("the template's property %q has no closing %%", name)
	}
	return end, nil
}
