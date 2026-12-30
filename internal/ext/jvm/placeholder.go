package jvm

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// maxNesting bounds how deep placeholders resolve through each other's
// values, far past any real chain; a deeper one is not literal.
const maxNesting = 32

// maxSteps and maxText bound the work of filling in one read's variables:
// placeholders that name each other twice over grow as two to the depth,
// so the plugin counts each one it fills in and the text it builds, and
// refuses past these, far past any real file.
const (
	maxSteps = 1000
	maxText  = 1 << 20
)

// errTooMuch is the refusal of variables that expand past the bounds.
var errTooMuch = fmt.Errorf("variables that expand past %d substitutions or %d bytes, which the plugin does not fill in", maxSteps, maxText)

// budget counts the substitutions of one read.
type budget struct{ steps int }

// spend counts one substitution, building text; an error past the bounds.
func (b *budget) spend(text int) error {
	b.steps++
	if b.steps > maxSteps || text > maxText {
		return errTooMuch
	}
	return nil
}

// resolver fills in a value's placeholders as Spring's
// PropertySourcesPropertyResolver does when getProperty returns it: each
// ${name} or ${name:default} with name's own value, its placeholders
// filled in in turn.
type resolver struct {
	m     *springModel
	stack []string // the names being filled in, for a cycle
	budget
}

// value is the text Spring gives e and whether it is literal. A value that
// is not literal is the file's text: one YAML restates, one whose
// placeholder names a property the files do not set, so that an
// environment variable or a system property decides it, and one with a
// backslash before a placeholder, an escape the plugin does not read.
func (r *resolver) value(e *entry) (string, bool, error) {
	if e.restated {
		return e.text, false, nil
	}
	out, lit, err := r.resolve(e.text)
	if err != nil || !lit {
		return e.text, false, err
	}
	return out, true, nil
}

// resolve is text with its placeholders filled in, and whether every one
// of them is literal.
func (r *resolver) resolve(text string) (string, bool, error) {
	if !strings.Contains(text, "${") {
		return text, true, nil
	}
	if strings.Contains(text, `\`) || len(r.stack) >= maxNesting {
		return text, false, nil
	}
	return r.fill(text)
}

// fill is resolve past its first checks: each placeholder of text filled
// in, in turn.
func (r *resolver) fill(text string) (string, bool, error) {
	var b strings.Builder
	for rest := text; ; {
		i := strings.Index(rest, "${")
		if i < 0 {
			b.WriteString(rest)
			return b.String(), true, nil
		}
		end := placeholderEnd(rest, i+2)
		if end < 0 {
			return text, false, nil
		}
		b.WriteString(rest[:i])
		if err := r.spend(b.Len()); err != nil {
			return text, false, err
		}
		v, lit, err := r.placeholder(rest[i+2 : end])
		if err != nil || !lit {
			return text, false, err
		}
		b.WriteString(v)
		rest = rest[end+1:]
	}
}

// placeholderEnd is the index of the } that closes a placeholder whose
// name starts at from, counting each { after it as one more to close, as
// Spring's PlaceholderParser does; -1 when none does.
func placeholderEnd(text string, from int) int {
	depth := 0
	for k := from; k < len(text); k++ {
		switch text[k] {
		case '{':
			depth++
		case '}':
			if depth == 0 {
				return k
			}
			depth--
		}
	}
	return -1
}

// placeholder is the value of the placeholder that holds inner: its name
// before the first : outside a nested placeholder, filled in itself, then
// that property's value. A name the files do not set is decided by what
// errata does not see, so the value is not literal, default or no
// default.
func (r *resolver) placeholder(inner string) (string, bool, error) {
	name := inner
	if i := separatorAt(inner); i >= 0 {
		name = inner[:i]
	}
	name, lit, err := r.resolve(name)
	if err != nil || !lit {
		return "", false, err
	}
	e, err := r.target(name)
	if err != nil || e == nil {
		return "", false, err
	}
	r.stack = append(r.stack, name)
	defer func() { r.stack = r.stack[:len(r.stack)-1] }()
	return r.resolve(e.text)
}

// target is the entry whose value the placeholder name takes, nil when
// what errata does not see decides it: a name the files do not set, one a
// cloud platform's document may set, one YAML restates, and a profiles
// property the entry's own profiles override. A cycle is refused.
func (r *resolver) target(name string) (*entry, error) {
	if slices.Contains(r.stack, name) {
		return nil, fmt.Errorf("a circular placeholder, %s, which Spring refuses", strconv.Quote(name))
	}
	e, tainted, err := r.m.lookup(name)
	if err != nil || e == nil || tainted || e.restated || r.m.s.given && strings.HasPrefix(loose(name), "springprofiles") {
		return nil, err
	}
	return e, nil
}

// separatorAt is the index of the first : in inner outside a nested
// placeholder, -1 when there is none.
func separatorAt(inner string) int {
	depth := 0
	for i := range len(inner) {
		switch inner[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// errTwoWays is a document that sets one property under two names.
var errTwoWays = errors.New("sets one property under two names, and the plugin does not say which Spring Boot takes")

// lookup is the entry Environment.getProperty reads for name: in the
// highest document that sets it, the last entry of that name. A name in
// Spring's canonical form matches as the binder compares names (elems);
// any other only a property written exactly so. tainted says a document
// whose activation errata cannot decide sets it above the one found.
func (m *springModel) lookup(name string) (*entry, bool, error) {
	q, canon := elems(name)
	canon = canon && checkSpringKey(name) == nil
	tainted := false
	for i := len(m.docs) - 1; i >= 0; i-- {
		d := m.docs[i]
		e, err := sameIn(d, q, name, canon)
		switch {
		case err != nil:
			return nil, false, fmt.Errorf("%s:%d: %s %w", d.file, e.line, name, err)
		case e == nil:
			continue
		case m.uncertain[d]:
			tainted = true
			continue
		}
		return e, tainted, nil
	}
	return nil, tainted, nil
}

// sameIn is the last entry of d that is the property name, of elements q
// when canon, nil when there is none. With the error it is the entry that
// makes the lookup one the plugin cannot decide.
func sameIn(d *sdoc, q []string, name string, canon bool) (*entry, error) {
	var out *entry
	for i := range d.entries {
		e := &d.entries[i]
		if !canon {
			if e.key == name {
				out = e
			}
			continue
		}
		hit, err := sameAs(e, q, name, out)
		if err != nil {
			return e, err
		}
		if hit {
			out = e
		}
	}
	return out, nil
}

// sameAs reports whether e is the property of elements q, written name,
// as getProperty matches a canonical name, out being the one found before
// it. One written as an irregular name that may be it, or written another
// way than out, is refused.
func sameAs(e *entry, q []string, name string, out *entry) (bool, error) {
	if e.el == nil {
		if loose(e.key) == loose(name) {
			return false, errors.New("may be written as " + strconv.Quote(e.key) + ", which the plugin does not compare as Spring Boot does")
		}
		return false, nil
	}
	if relate(e.el, q) != same {
		return false, nil
	}
	if out != nil && out.key != e.key {
		return false, errTwoWays
	}
	return true, nil
}
