package maven

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// resolved is a text once its ${...} expressions are worked out: its
// value and where that value is written, or known false when errata
// cannot vouch for it.
type resolved struct {
	s     string
	known bool
	file  string
	line  int
}

// maxDepth bounds how many expressions deep one resolves through others.
const maxDepth = 100

// unknowable are the expressions whose value is the machine's or the
// build's, which no file errata reads sets: the project's directory and
// the build's time, and the CI friendly versions, which Maven takes from
// the command line over the POM's own properties.
var unknowable = append([]string{
	"basedir", "baseUri", "project.basedir", "project.baseUri", "pom.basedir", "pom.baseUri",
	"maven.build.timestamp", "build.timestamp",
}, ciFriendly...)

// ciFriendly are the properties of Maven's CI friendly versions, which
// its model builder sets from the command line's over the POM's own.
var ciFriendly = []string{"revision", "sha1", "changelist"}

// prefixes are the expression prefixes whose value is the machine's,
// whatever follows: its environment, its settings and the running session.
var prefixes = []string{"env.", "settings.", "session."}

// expand is t with its expressions worked out in m, as Maven's model
// interpolator works them out: each ${name} is replaced by its value,
// itself expanded. A text that is one expression alone is where that
// expression's value is written; any other is where t is.
func (m *model) expand(t text) (resolved, error) {
	if !strings.Contains(t.s, "${") {
		return resolved{s: t.s, known: true, file: t.file, line: t.line}, nil
	}
	out, err := m.substitute(t)
	if err != nil {
		return resolved{}, err
	}
	if !out.known {
		out.s, out.file, out.line = t.s, t.file, t.line
	}
	return out, nil
}

// substitute is t with each ${name} replaced by its value, left to right,
// and whether every one is known.
func (m *model) substitute(t text) (resolved, error) {
	out := resolved{known: !strings.Contains(t.s, `\${`), file: t.file, line: t.line}
	var b strings.Builder
	rest := t.s
	for {
		before, after, ok := strings.Cut(rest, "${")
		expr, tail, closed := strings.Cut(after, "}")
		if !ok || !closed {
			b.WriteString(rest)
			break
		}
		if expr == "" { // Maven leaves ${} as it is, and reads on after it
			out.known = false
			break
		}
		b.WriteString(before)
		if err := m.substituteOne(t, &out, &b, expr, before == "" && tail == ""); err != nil {
			return resolved{}, err
		}
		rest = tail
	}
	out.s = b.String()
	return out, nil
}

// substituteOne writes the value of ${expr} to b and marks out with it:
// known only when the value is, and, when the expression is the whole of
// t, alone, at the value's place. It spends max_bytes on the value.
func (m *model) substituteOne(t text, out *resolved, b *strings.Builder, expr string, alone bool) error {
	v, err := m.resolve(expr)
	if err != nil {
		return err
	}
	out.known = out.known && v.known
	if alone && v.known {
		out.file, out.line = v.file, v.line
	}
	b.WriteString(v.s)
	if m.pr.budget -= int64(len(v.s)); m.pr.budget < 0 {
		return fmt.Errorf("%s: line %d: expanding %s writes more than max_bytes; set max_bytes: higher to read it", t.file, t.line, strconv.Quote(t.s))
	}
	return nil
}

// resolve is the value of the expression ${expr} in m, as Maven's value
// sources give it in order: the build's own and the project's fields, then
// maven.config's properties, then the POMs' properties. An expression that
// refers back to itself is an error, as it is to Maven.
func (m *model) resolve(expr string) (resolved, error) {
	if v, ok := m.memo[expr]; ok {
		return v, nil
	}
	if i := slices.Index(m.stack, expr); i >= 0 {
		return resolved{}, fmt.Errorf("%s: ${%s} refers back to itself: ${%s}", m.chain[0].file, expr, strings.Join(append(m.stack[i:], expr), "} to ${"))
	}
	if len(m.stack) >= maxDepth {
		return resolved{}, fmt.Errorf("%s: ${%s} refers to more than %d expressions in a row", m.chain[0].file, expr, maxDepth)
	}
	m.stack = append(m.stack, expr)
	v, err := m.source(expr)
	m.stack = m.stack[:len(m.stack)-1]
	if err == nil {
		m.memo[expr] = v
	}
	return v, err
}

// source is the value of expr from the first source that has it, or not
// known when only the machine could give it.
func (m *model) source(expr string) (resolved, error) {
	unknown := resolved{s: "${" + expr + "}"}
	if slices.Contains(unknowable, expr) || strings.ContainsAny(expr, "${") || hasPrefix(expr, prefixes) {
		return unknown, nil
	}
	for _, p := range []string{"project.", "pom."} {
		if field, ok := strings.CutPrefix(expr, p); ok {
			return m.fieldExpr(field)
		}
	}
	if t, ok := m.user[expr]; ok {
		return m.userValue(expr, t)
	}
	t, found, err := m.property(expr)
	if err != nil || !found {
		return unknown, err
	}
	return m.expand(t)
}

// userValue is the value of a maven.config property, which Maven takes as
// written but for an expression: that it expands against the other -D
// values and the JVM's system properties before the model is built, and
// errata sees neither, so a value that holds one is not known.
func (m *model) userValue(expr string, t text) (resolved, error) {
	if strings.Contains(t.s, "${") {
		return resolved{s: "${" + expr + "}"}, nil
	}
	return m.expand(t)
}

// hasPrefix says whether s starts with one of prefixes.
func hasPrefix(s string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}

// fieldExpr is the value of ${project.<field>}: a field errata reads,
// expanded, or not known for any other, such as project.build.directory.
func (m *model) fieldExpr(field string) (resolved, error) {
	t, err := m.field(field)
	if err != nil || !t.set {
		return resolved{s: "${project." + field + "}"}, err
	}
	return m.expand(t)
}

// property is the property name as m's chain sets it, nearest first, and
// whether one does. A property a profile of the POM that sets it, or of
// one nearer, may set is not known: it comes back not set.
func (m *model) property(name string) (text, bool, error) {
	var t text
	var byProfile bool
	err := m.levels(func(_ int, p *pom) bool {
		byProfile = byProfile || slices.ContainsFunc(p.profs, func(pr profile) bool { _, ok := pr.props[name]; return ok })
		t = p.props[name]
		return t.set
	})
	if err != nil && !byProfile {
		return text{}, false, err
	}
	return t, t.set && !byProfile, nil
}

// field is the effective value of a project field, as written: one a POM
// inherits from its parent, groupId, version and description, from the
// nearest POM that sets it; the others from the POM alone. A field left
// out comes back not set, but packaging, which is jar, and a parent's
// relativePath, which is ../pom.xml.
func (m *model) field(name string) (text, error) {
	p := m.chain[0]
	if rel, ok := strings.CutPrefix(name, "parent."); ok {
		return parentField(p, rel), nil
	}
	t, ok := p.fields[name]
	switch {
	case ok:
		return t, nil
	case name == "packaging":
		return text{s: "jar", file: p.file, line: p.line, set: true}, nil
	case (name == "groupId" || name == "version") && p.parent != nil:
		return map[string]text{"groupId": p.parent.group, "version": p.parent.version}[name], nil
	case name == "description":
		err := m.levels(func(_ int, q *pom) bool { t, ok = q.fields[name]; return ok })
		return t, err
	}
	return text{}, nil
}

// parentField is a field of p's parent element.
func parentField(p *pom, name string) text {
	if p.parent == nil {
		return text{}
	}
	ref := p.parent
	switch name {
	case "groupId":
		return ref.group
	case "artifactId":
		return ref.artifact
	case "version":
		return ref.version
	case "relativePath":
		if !ref.rel.set {
			return text{s: "../pom.xml", file: p.file, line: ref.line, set: true}
		}
		return ref.rel
	}
	return text{}
}
