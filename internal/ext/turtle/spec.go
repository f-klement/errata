package turtle

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the turtle kind. Its subject, predicate and object
// are a triple pattern, and the values are the position it leaves open:
// with a subject and a predicate, the objects; with a predicate alone, its
// objects across every subject; with a predicate and an object, the
// subjects; with none of them, every subject. A subject or an object
// without a predicate, or all three, leaves two positions open or none, and
// is refused. prefix, alone, makes the values the namespaces each file
// binds that prefix to instead. prefixes binds the prefixes the rule's
// names use that a file does not.
type spec struct {
	subject   *name
	predicate *name
	object    *name
	prefix    *string
	prefixes  []wire.KeyValue // sorted by prefix
}

// name is a subject or a predicate as a spec writes it: a prefixed name,
// expanded with the file's prefixes, or a full IRI in < and >.
type name struct {
	written string
	prefix  string // a prefixed name's prefix, without its colon
	local   string // a prefixed name's local part, its escapes dropped
	iri     string // a full IRI's, set when the name is not prefixed
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Subject   *string         `json:"subject"`
	Predicate *string         `json:"predicate"`
	Object    *string         `json:"object"`
	Prefix    *string         `json:"prefix"`
	Prefixes  []wire.KeyValue `json:"prefixes"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if err := r.check(); err != nil {
		return spec{}, err
	}
	if r.Prefix != nil {
		return spec{prefix: r.Prefix}, checkPrefix(*r.Prefix)
	}
	var s spec
	var err error
	if s.subject, err = parseName("subject", r.Subject); err != nil {
		return spec{}, err
	}
	if s.predicate, err = parseName("predicate", r.Predicate); err != nil {
		return spec{}, err
	}
	if s.object, err = parseName("object", r.Object); err != nil {
		return spec{}, err
	}
	s.prefixes, err = parsePrefixes(r.Prefixes)
	return s, err
}

// check refuses a spec whose keys select no one position of a triple: a
// subject or an object without a predicate leaves two open, all three
// leave none, and prefix reads directives, not triples.
func (r rawSpec) check() error {
	switch {
	case r.Prefix != nil:
		return r.checkPrefixAlone()
	case r.Subject != nil && r.Predicate == nil:
		return errors.New("predicate is required with subject: the values are the objects of the subject and the predicate; leave subject out for the objects of the predicate across every subject")
	case r.Object != nil && r.Predicate == nil:
		return errors.New("predicate is required with object: the values are the subjects that state the predicate with the object")
	case r.Subject != nil && r.Object != nil:
		return errors.New("subject, predicate and object together leave no position of the triple for the values; leave out object for the objects, or subject for the subjects")
	}
	return nil
}

// checkPrefixAlone refuses a spec with prefix and any other key.
func (r rawSpec) checkPrefixAlone() error {
	if r.Subject != nil || r.Predicate != nil || r.Object != nil || len(r.Prefixes) > 0 {
		return errors.New("prefix takes no subject, predicate, object or prefixes: its values are the namespaces each file binds the prefix to")
	}
	return nil
}

// checkPrefix refuses a prefix Turtle does not allow, which no file can
// bind.
func checkPrefix(prefix string) error {
	p := newParser([]byte(prefix), "", 0)
	if p.prefix(); p.pos != len(prefix) {
		return fmt.Errorf("prefix is %s, which is no prefix of Turtle's: a letter, then letters, digits, _, - or dots, not ending on a dot, written without its colon", strconv.Quote(prefix))
	}
	return nil
}

// parseName reads the subject or the predicate, field, of a spec, nil
// when the spec leaves it out.
func parseName(field string, text *string) (*name, error) {
	if text == nil {
		return nil, nil
	}
	n, err := readName(*text, field == "predicate")
	if err != nil {
		return nil, fmt.Errorf("%s is %s: %w", field, strconv.Quote(*text), err)
	}
	return n, nil
}

// readName reads a name: <IRI>, prefix:local, or a for rdf:type when verb.
func readName(text string, verb bool) (*name, error) {
	p := newParser([]byte(text), "", 0)
	switch {
	case verb && text == "a":
		return &name{written: text, iri: rdfType}, nil
	case strings.HasPrefix(text, "_:"):
		return nil, errors.New("a blank node label names a node only inside its own file; name the node by an IRI")
	case strings.HasPrefix(text, "<"):
		return readIRIName(p, text)
	}
	return readPrefixedName(p, text)
}

// readIRIName reads a name written as a full IRI in < and >.
func readIRIName(p *parser, text string) (*name, error) {
	iri, err := p.iriRef()
	if err != nil || p.pos != len(text) || !hasScheme(iri) {
		return nil, errors.New("write a full IRI with its scheme in < and >, such as <http://example.org/Core>")
	}
	return &name{written: text, iri: iri}, nil
}

// readPrefixedName reads a name written as prefix:local.
func readPrefixedName(p *parser, text string) (*name, error) {
	prefix := p.prefix()
	if !p.at(':') {
		return nil, errors.New("write a prefixed name such as ex:Core, or a full IRI in < and >")
	}
	p.pos++
	local, err := p.local()
	if err != nil || p.pos != len(text) {
		return nil, errors.New("the part after the colon is no local name of Turtle's")
	}
	return &name{written: text, prefix: prefix, local: local}, nil
}

// parsePrefixes reads prefixes: each a prefix Turtle allows, bound to an
// IRI with a scheme, none written twice. They are returned sorted, so that
// two entries that bind the same prefixes are one place.
func parsePrefixes(kvs []wire.KeyValue) ([]wire.KeyValue, error) {
	out := slices.Clone(kvs)
	slices.SortStableFunc(out, func(a, b wire.KeyValue) int { return strings.Compare(a.Key, b.Key) })
	for i, kv := range out {
		if i > 0 && out[i-1].Key == kv.Key {
			return nil, fmt.Errorf("prefixes binds %s twice", strconv.Quote(kv.Key+":"))
		}
		if checkPrefix(kv.Key) != nil {
			return nil, fmt.Errorf("prefixes binds %s, which is no prefix of Turtle's: a letter, then letters, digits, _, - or dots, not ending on a dot", strconv.Quote(kv.Key))
		}
		if !hasScheme(kv.Value) || strings.ContainsFunc(kv.Value, func(r rune) bool { return r <= ' ' || strings.ContainsRune(notInIRI, r) }) {
			return nil, fmt.Errorf("prefixes binds %s to %s; write a full IRI with its scheme, such as http://example.org/", strconv.Quote(kv.Key+":"), strconv.Quote(kv.Value))
		}
	}
	return out, nil
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	var w struct {
		Subject   *string         `json:"subject,omitempty"`
		Predicate *string         `json:"predicate,omitempty"`
		Object    *string         `json:"object,omitempty"`
		Prefix    *string         `json:"prefix,omitempty"`
		Prefixes  []wire.KeyValue `json:"prefixes,omitempty"`
	}
	w.Subject, w.Predicate, w.Object = s.subject.text(), s.predicate.text(), s.object.text()
	w.Prefix, w.Prefixes = s.prefix, s.prefixes
	out, _ := json.Marshal(w)
	return out
}

// text is n as the spec writes it, nil for a name the spec leaves out.
func (n *name) text() *string {
	if n == nil {
		return nil
	}
	return &n.written
}

// objects says whether the values are objects: the spec names a predicate
// and leaves the object open.
func (s spec) objects() bool { return s.predicate != nil && s.object == nil }

// label is the kind as a message names it.
func (s spec) label() string {
	switch {
	case s.prefix != nil:
		return "turtle, namespaces"
	case s.objects():
		return "turtle"
	}
	return "turtle, subjects"
}

// bound is the namespace prefixes binds prefix to, and whether it does.
func (s spec) bound(prefix string) (string, bool) {
	i := slices.IndexFunc(s.prefixes, func(kv wire.KeyValue) bool { return kv.Key == prefix })
	if i < 0 {
		return "", false
	}
	return s.prefixes[i].Value, true
}

// missing says, for a message, what the files do not state: the triple the
// spec selects, or the prefix's binding. one is whether there is one file.
func (s spec) missing(one bool) string {
	verb, not := " state ", " do not bind "
	if one {
		verb, not = " states ", " does not bind "
	}
	switch {
	case s.prefix != nil:
		return not + "the prefix " + *s.prefix + ":"
	case s.subject != nil:
		return verb + "no triple with the subject " + s.subject.written + " and the predicate " + s.predicate.written
	case s.object != nil:
		return verb + "no triple with a subject, the predicate " + s.predicate.written + " and the object " + s.object.written
	case s.predicate != nil:
		return verb + "no triple with the predicate " + s.predicate.written
	}
	return verb + "no triple with a subject"
}
