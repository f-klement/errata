package turtle

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// reading is one file read for a spec. The file is parsed twice: first for
// the namespaces it binds each prefix to, which the rule's names expand
// with wherever in the file the binding stands, then for the triples the
// expanded names select. A spec with prefix needs the first pass alone.
type reading struct {
	s      spec
	f      wire.File
	room   int
	limit  int64
	starts []int // where each line starts, once a value or an error needs them

	subject, predicate, object string // the expanded names, "" for one the spec leaves out
	out                        []wire.Value
	seen                       map[string]bool
}

// read is the values s selects in f, at most room of them, its IRIs built
// to at most maxBytes * builtPerByte bytes in each pass.
func (s spec) read(f wire.File, room int, maxBytes int64) ([]wire.Value, error) {
	r := &reading{s: s, f: f, room: room, limit: maxBytes * builtPerByte, out: []wire.Value{}, seen: map[string]bool{}}
	bindings, err := r.bindings()
	if err != nil || s.prefix != nil {
		return r.out, err
	}
	for _, e := range []struct {
		to *string
		n  *name
	}{{&r.subject, s.subject}, {&r.predicate, s.predicate}, {&r.object, s.object}} {
		if *e.to, err = r.expand(e.n, bindings); err != nil {
			return nil, err
		}
	}
	p := newParser(f.Data, "", r.limit)
	p.emit = r.triple
	if err := p.document(); err != nil {
		return nil, r.placed(err)
	}
	return r.out, nil
}

// bindings parses the file and returns, for each prefix it binds, the
// first namespace and the first other one it binds the prefix to, if any:
// a second already makes a name with the prefix ambiguous, so no more are
// kept, and the pass stays linear in the file however often it rebinds
// one prefix. A spec with prefix keeps each namespace the file binds that
// prefix to as a value instead.
func (r *reading) bindings() (map[string][]iri, error) {
	out := map[string][]iri{}
	p := newParser(r.f.Data, "", r.limit)
	p.emit = func(triple) error { return nil }
	p.bound = func(prefix string, ns iri, off int) error {
		if r.s.prefix != nil {
			return r.binding(prefix, ns, off)
		}
		if b := out[prefix]; len(b) < 2 && !slices.Contains(b, ns) {
			out[prefix] = append(b, ns)
		}
		return nil
	}
	return out, r.placed(p.document())
}

// binding keeps ns, the namespace a directive at off binds prefix to, as a
// value when prefix is the spec's: each namespace once, at the line of the
// first directive that binds it. A relative namespace with no absolute
// base names no one IRI.
func (r *reading) binding(prefix string, ns iri, off int) error {
	if prefix != *r.s.prefix {
		return nil
	}
	if ns.relative {
		return &parseError{off: off, msg: fmt.Sprintf("the file binds the prefix %s: to the relative IRI <%s> and gives no absolute base to resolve it against, so it names no one namespace", prefix, ns.text)}
	}
	return r.keep(term{kind: iriTerm, text: ns.text, start: off}, ns.text)
}

// expand is the IRI n names in the file: a full IRI as written, or a
// prefixed name with the namespace the file binds its prefix to, or else
// the one prefixes binds it to. A prefix the file binds to two namespaces,
// or to a relative IRI, names no one IRI, and neither does one bound
// nowhere.
func (r *reading) expand(n *name, bindings map[string][]iri) (string, error) {
	switch {
	case n == nil:
		return "", nil
	case n.iri != "":
		return n.iri, nil
	}
	b := bindings[n.prefix]
	if len(b) == 0 {
		if ns, ok := r.s.bound(n.prefix); ok {
			return ns + n.local, nil
		}
		return "", fmt.Errorf("%s: the rule's %s uses the prefix %s:, which the file does not bind and prefixes does not either; add it to prefixes", r.f.Path, n.written, n.prefix)
	}
	if len(b) > 1 {
		return "", fmt.Errorf("%s: the file binds the prefix %s: to <%s> and again to <%s>, so the rule's %s names no one IRI; write the IRI in < and >", r.f.Path, n.prefix, b[0].text, b[1].text, n.written)
	}
	if b[0].relative {
		return "", fmt.Errorf("%s: the file binds the prefix %s: to the relative IRI <%s> and gives no absolute base to resolve it against, so the rule's %s names no one IRI", r.f.Path, n.prefix, b[0].text, n.written)
	}
	return b[0].text + n.local, nil
}

// placed is err, from a parse of the file, with the file and the line.
func (r *reading) placed(err error) error {
	var pe *parseError
	if !errors.As(err, &pe) {
		return err
	}
	return fmt.Errorf("%s:%d: %s", r.f.Path, r.line(pe.off), pe.msg)
}

// line is the line, as errata counts lines, that holds the byte at off.
func (r *reading) line(off int) int {
	if r.starts == nil {
		r.starts = lineend.Starts(r.f.Data)
	}
	n, _ := slices.BinarySearch(r.starts, off+1)
	return n
}

// triple keeps what t gives the spec: its object, when the spec leaves
// the object open, or else its subject.
func (r *reading) triple(t triple) error {
	if r.s.objects() {
		return r.objectOf(t)
	}
	return r.subjectOf(t)
}

// may says whether t, an IRI, is the IRI want or may be: a relative IRI
// may be any.
func may(t term, want string) bool { return t.relative || t.text == want }

// objectOf keeps t's object when t's predicate is the spec's, and its
// subject too when the spec names one. A relative IRI that may be one of
// them, or is the object, makes the read fail: what it names depends on
// where the file was retrieved from.
func (r *reading) objectOf(t triple) error {
	if !may(t.p, r.predicate) {
		return nil
	}
	named := []term{t.p, t.o}
	if r.subject != "" {
		if t.s.kind != iriTerm || !may(t.s, r.subject) {
			return nil
		}
		named = []term{t.s, t.p, t.o}
	}
	if err := relativeIn(named); err != nil {
		return err
	}
	if t.o.dtRel {
		return &parseError{off: t.o.start, msg: fmt.Sprintf("the literal's datatype <%s> is a relative IRI, and the file gives no absolute base to resolve it against", t.o.datatype)}
	}
	return r.keep(t.o, identity(t.o))
}

// subjectOf keeps t's subject when t's predicate and object are the
// spec's, or those of them it names.
func (r *reading) subjectOf(t triple) error {
	named, ok := r.subjectNamed(t)
	if !ok {
		return nil
	}
	if err := relativeIn(named); err != nil {
		return err
	}
	return r.keep(t.s, identity(t.s))
}

// subjectNamed says whether the spec selects t's subject, and gives the
// terms of t it names, the subject first. With an object a blank node
// subject is selected too, not literal, as a blank node object is, so a
// shape or a class a file writes in [ and ] is not left out; with no key
// the values are the IRIs alone.
func (r *reading) subjectNamed(t triple) ([]term, bool) {
	if (t.s.kind != iriTerm && r.object == "") || (r.predicate != "" && !may(t.p, r.predicate)) {
		return nil, false
	}
	named := []term{t.s}
	if r.predicate != "" {
		named = append(named, t.p)
	}
	if r.object != "" {
		if t.o.kind != iriTerm || !may(t.o, r.object) {
			return nil, false
		}
		named = append(named, t.o)
	}
	return named, true
}

// relativeIn is the error of the first relative IRI of terms, or nil
// when none is relative.
func relativeIn(terms []term) error {
	for _, x := range terms {
		if x.relative {
			return relativeIRI(x)
		}
	}
	return nil
}

// relativeIRI is the error of a relative IRI the read cannot resolve.
func relativeIRI(t term) error {
	return &parseError{off: t.start, msg: fmt.Sprintf("<%s> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI", t.text)}
}

// identity is what makes two objects one node of the graph: a triple the
// file states twice is one triple.
func identity(t term) string {
	return strconv.Itoa(int(t.kind)) + " " + strconv.Itoa(t.blank) + " " + t.datatype + " " + strings.ToLower(t.lang) + " " + t.text
}

// keep adds t as a value, unless a value of the same identity is kept.
func (r *reading) keep(t term, id string) error {
	if r.seen[id] {
		return nil
	}
	if len(r.out) == r.room {
		return &parseError{off: t.start, msg: fmt.Sprintf("the files hold more than %d values, the limit; narrow the files", wire.MaxValues)}
	}
	r.seen[id] = true
	r.out = append(r.out, r.value(t))
	return nil
}

// value is t as a value: an IRI or a literal's lexical form as its text, a
// literal's language or datatype as its condition, and a blank node not
// literal, since it has no text a rule can compare.
func (r *reading) value(t term) wire.Value {
	text := t.text
	v := wire.Value{Text: &text, File: r.f.Path, Line: r.line(t.start), NotLiteral: t.kind == blankTerm}
	if r.s.objects() {
		v.Key = r.s.predicate.text()
	}
	if t.kind == literalTerm {
		cond := "datatype <" + t.datatype + ">"
		if t.lang != "" {
			cond = "language " + strings.ToLower(t.lang)
		}
		v.Condition = &cond
	}
	return v
}
