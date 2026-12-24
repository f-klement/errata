package turtle

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The IRIs Turtle's shorthands stand for.
const (
	rdfNS      = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	rdfType    = rdfNS + "type"
	rdfFirst   = rdfNS + "first"
	rdfRest    = rdfNS + "rest"
	rdfNil     = rdfNS + "nil"
	rdfLang    = rdfNS + "langString"
	xsdNS      = "http://www.w3.org/2001/XMLSchema#"
	xsdString  = xsdNS + "string"
	xsdInteger = xsdNS + "integer"
	xsdDecimal = xsdNS + "decimal"
	xsdDouble  = xsdNS + "double"
	xsdBoolean = xsdNS + "boolean"
)

// maxDepth is how deeply blank node property lists and collections may
// nest, as errata's own readers allow (core.MaxDepth, which a plugin may
// not import). The parser calls itself once for each.
const maxDepth = 1000

// builtPerByte is k: the IRIs a read builds, by expanding prefixed names
// and resolving relative IRIs, may hold at most k bytes for each byte of
// max_bytes. A name of a few bytes can stand for a namespace of thousands,
// so the bytes built are not bounded by the file's.
const builtPerByte = 16

// kind is what a term is.
type kind uint8

const (
	iriTerm kind = iota
	blankTerm
	literalTerm
)

// term is a node of a triple. An IRI is relative when the file gave no
// absolute base to resolve it against; its text is then the IRI as far as
// the file wrote it. A literal's datatype may be relative in the same way.
type term struct {
	kind     kind
	text     string // an IRI, a literal's lexical form, or a blank node's text in a value
	relative bool
	blank    int    // a blank node's number in its file
	datatype string // a literal's
	dtRel    bool
	lang     string // a literal's language tag, as written
	start    int    // the offset the term starts at
	end      int    // the offset after it
}

// triple is one triple the file states.
type triple struct{ s, p, o term }

// parser reads one Turtle document and hands each triple it states to
// emit, in the order the document states them.
type parser struct {
	data     []byte
	pos      int
	base     iri // the base in force; relative when the file set none that is absolute
	hasBase  bool
	prefixes map[string]iri
	labels   map[string]int
	blanks   int
	depth    int
	built    int64
	limit    int64
	emit     func(triple) error
	bound    func(prefix string, ns iri, off int) error // off is where the namespace's < stands
}

// iri is an IRI and whether it is relative, as a base or a prefix's
// namespace holds it.
type iri struct {
	text     string
	relative bool
}

// parseError is a place in the document and what is wrong there.
type parseError struct {
	off int
	msg string
}

func (e *parseError) Error() string { return e.msg }

func (p *parser) errAt(off int, format string, args ...any) error {
	return &parseError{off: off, msg: fmt.Sprintf(format, args...)}
}

// newParser is a parser of data with a base, "" for none, whose built IRIs
// may hold limit bytes.
func newParser(data []byte, base string, limit int64) *parser {
	p := &parser{data: data, prefixes: map[string]iri{}, labels: map[string]int{}, limit: limit}
	if base != "" {
		p.base, p.hasBase = iri{text: base}, true
	}
	return p
}

// document reads the whole document: its statements, rule [1].
func (p *parser) document() error {
	if !utf8.Valid(p.data) {
		return p.errAt(firstInvalid(p.data), "the file is not UTF-8, which Turtle is written in")
	}
	p.pos = len(bom(p.data))
	for {
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil
		}
		if err := p.statement(); err != nil {
			return err
		}
	}
}

// bom is the UTF-8 byte order mark data starts with, or nothing. Turtle's
// grammar has none, and a reader passes over one as raptor and Jena do; it
// holds no line end, so no line moves.
func bom(data []byte) []byte {
	if len(data) >= 3 && string(data[:3]) == "\xef\xbb\xbf" {
		return data[:3]
	}
	return nil
}

// firstInvalid is the offset of the first byte of data that is not UTF-8.
func firstInvalid(data []byte) int {
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return len(data)
}

// statement reads a directive, rules [3] to [6s], or triples and the .
// that ends them, rule [6].
func (p *parser) statement() error {
	if p.at('@') {
		return p.atDirective()
	}
	start := p.pos
	if word := p.prefix(); !p.at(':') {
		switch strings.ToUpper(word) {
		case "PREFIX":
			return p.prefixDirective(false)
		case "BASE":
			return p.baseDirective(false)
		}
	}
	p.pos = start
	if err := p.triples(); err != nil {
		return err
	}
	return p.expect('.', "a . to end the statement")
}

// atDirective reads @prefix or @base, which a . ends.
func (p *parser) atDirective() error {
	start := p.pos
	p.pos++
	p.letters(false)
	switch string(p.data[start+1 : p.pos]) {
	case "prefix":
		return p.prefixDirective(true)
	case "base":
		return p.baseDirective(true)
	}
	return p.errAt(start, "a statement starts with @prefix or @base, not %s", p.data[start:p.pos])
}

// prefixDirective reads the prefix and the IRI of @prefix, or PREFIX,
// and binds the prefix to the IRI, resolved against the base.
func (p *parser) prefixDirective(dot bool) error {
	p.skipSpace()
	at := p.pos
	name := p.prefix()
	if !p.at(':') {
		return p.errAt(at, "a prefix directive names a prefix and its colon, such as ex:")
	}
	p.pos++
	p.skipSpace()
	off := p.pos
	ns, err := p.directiveIRI()
	if err != nil {
		return err
	}
	p.prefixes[name] = ns
	if p.bound != nil {
		if err := p.bound(name, ns, off); err != nil {
			return err
		}
	}
	return p.directiveEnd(dot)
}

// baseDirective reads the IRI of @base, or BASE, which becomes the base,
// resolved against the base before it.
func (p *parser) baseDirective(dot bool) error {
	b, err := p.directiveIRI()
	if err != nil {
		return err
	}
	p.base, p.hasBase = b, true
	return p.directiveEnd(dot)
}

// directiveIRI reads the IRIREF of a directive, resolved against the base.
func (p *parser) directiveIRI() (iri, error) {
	p.skipSpace()
	if !p.at('<') {
		return iri{}, p.errAt(p.pos, "a directive takes an IRI in < and >")
	}
	t, err := p.iriTerm()
	return iri{text: t.text, relative: t.relative}, err
}

// directiveEnd reads the . that ends @prefix and @base; PREFIX and BASE
// take none.
func (p *parser) directiveEnd(dot bool) error {
	if !dot {
		return nil
	}
	p.skipSpace()
	return p.expect('.', "a . to end the directive")
}

// expect reads c after white space, or fails naming what wanted it.
func (p *parser) expect(c byte, want string) error {
	p.skipSpace()
	if !p.at(c) {
		return p.errAt(p.pos, "expected %s, found %s", want, p.found())
	}
	p.pos++
	return nil
}

// found names what is at the place, for a message.
func (p *parser) found() string {
	if p.pos >= len(p.data) {
		return "the end of the file"
	}
	r, _ := p.peek()
	return strconv.QuoteRune(r)
}

// triples reads rule [6]: a subject and its predicates and objects, or a
// blank node property list and, optionally, more of its own.
func (p *parser) triples() error {
	if p.at('[') {
		s, list, err := p.propertyList()
		if err != nil || (list && p.endsTriples()) {
			return err
		}
		return p.predicateObjects(s)
	}
	s, err := p.subject()
	if err != nil {
		return err
	}
	return p.predicateObjects(s)
}

// endsTriples says whether the next thing is the . after the triples.
func (p *parser) endsTriples() bool {
	p.skipSpace()
	return p.at('.')
}

// subject reads rule [10]: an IRI, a blank node or a collection.
func (p *parser) subject() (term, error) {
	switch {
	case p.at('('):
		return p.collection()
	case p.at('_') && p.atOffset(1, ':'):
		return p.labeled()
	}
	return p.iri()
}

// predicateObjects reads rule [7] for s: a verb and its objects, and more
// after each ;, which may stand alone.
func (p *parser) predicateObjects(s term) error {
	for {
		pred, err := p.verb()
		if err != nil {
			return err
		}
		if err := p.objects(s, pred); err != nil {
			return err
		}
		if !p.semicolons() {
			return nil
		}
	}
}

// semicolons passes the ; after an object list and any more, and says
// whether a verb follows them.
func (p *parser) semicolons() bool {
	p.skipSpace()
	if !p.at(';') {
		return false
	}
	for p.at(';') {
		p.pos++
		p.skipSpace()
	}
	return !p.at('.') && !p.at(']') && p.pos < len(p.data)
}

// verb reads rule [9]: an IRI or a, which stands for rdf:type.
func (p *parser) verb() (term, error) {
	p.skipSpace()
	if p.at('a') {
		r, n := utf8.DecodeRune(p.data[p.pos+1:])
		if n == 0 || !isChars(r) && r != '.' && r != ':' {
			p.pos++
			return term{kind: iriTerm, text: rdfType, start: p.pos - 1, end: p.pos}, nil
		}
	}
	return p.iri()
}

// objects reads rule [8] for s and pred: objects with a , between them.
func (p *parser) objects(s, pred term) error {
	for {
		o, err := p.object()
		if err != nil {
			return err
		}
		if err := p.emit(triple{s, pred, o}); err != nil {
			return err
		}
		p.skipSpace()
		if !p.at(',') {
			return nil
		}
		p.pos++
	}
}

// object reads rule [12]: an IRI, a blank node, a collection, a blank node
// property list or a literal.
func (p *parser) object() (term, error) {
	p.skipSpace()
	if p.pos >= len(p.data) {
		return term{}, p.errAt(p.pos, "expected an object, found the end of the file")
	}
	switch c := p.data[p.pos]; {
	case c == '[':
		t, _, err := p.propertyList()
		return t, err
	case c == '(':
		return p.collection()
	case c == '_' && p.atOffset(1, ':'):
		return p.labeled()
	case c == '"' || c == '\'':
		return p.rdfLiteral()
	case p.startsNumber(c):
		return p.numeric()
	}
	return p.nameOrBoolean()
}

// startsNumber says whether c, at the position, starts a number: a digit,
// a sign, or a . that a digit follows.
func (p *parser) startsNumber(c byte) bool {
	return isDigit(rune(c)) || c == '+' || c == '-' || c == '.' && p.pos+1 < len(p.data) && isDigit(rune(p.data[p.pos+1]))
}

// nameOrBoolean reads true or false, rule [133s], or an IRI.
func (p *parser) nameOrBoolean() (term, error) {
	start := p.pos
	word := p.prefix()
	if (word == "true" || word == "false") && !p.at(':') {
		return term{kind: literalTerm, text: word, datatype: xsdBoolean, start: start, end: p.pos}, nil
	}
	p.pos = start
	return p.iri()
}

// numeric reads a number, rule [130].
func (p *parser) numeric() (term, error) {
	start := p.pos
	text, dt, err := p.number()
	return term{kind: literalTerm, text: text, datatype: dt, start: start, end: p.pos}, err
}

// rdfLiteral reads rule [128s]: a string and its language tag or datatype,
// xsd:string when it has neither.
func (p *parser) rdfLiteral() (term, error) {
	start := p.pos
	text, err := p.str()
	if err != nil {
		return term{}, err
	}
	t := term{kind: literalTerm, text: text, datatype: xsdString, start: start, end: p.pos}
	p.skipSpace()
	switch {
	case p.at('@'):
		if t.lang, err = p.langTag(); err != nil {
			return term{}, err
		}
		t.datatype = rdfLang
	case p.at('^') && p.atOffset(1, '^'):
		p.pos += 2
		dt, err := p.iri()
		if err != nil {
			return term{}, err
		}
		t.datatype, t.dtRel = dt.text, dt.relative
	default:
		p.pos = t.end
		return t, nil
	}
	t.end = p.pos
	return t, nil
}

// iri reads rule [135s]: an IRIREF or a prefixed name.
func (p *parser) iri() (term, error) {
	p.skipSpace()
	if p.at('<') {
		return p.iriTerm()
	}
	return p.prefixed()
}

// iriTerm reads an IRIREF and resolves it against the base.
func (p *parser) iriTerm() (term, error) {
	start := p.pos
	ref, err := p.iriRef()
	if err != nil {
		return term{}, err
	}
	t := term{kind: iriTerm, text: ref, start: start, end: p.pos}
	if hasScheme(ref) {
		return t, nil
	}
	if !p.hasBase || p.base.relative {
		t.relative = true
		return t, nil
	}
	t.text = resolve(ref, p.base.text)
	return t, p.spend(start, len(t.text))
}

// prefixed reads a prefixed name, rules [139s] and [140s], and expands it
// with its prefix's namespace.
func (p *parser) prefixed() (term, error) {
	start := p.pos
	name := p.prefix()
	if !p.at(':') {
		return term{}, p.errAt(start, "expected an IRI, a prefixed name such as ex:a, found %s", p.word(start))
	}
	ns, ok := p.prefixes[name]
	if !ok {
		return term{}, p.errAt(start, "the prefix %s: is not bound; bind it with @prefix before the name", name)
	}
	p.pos++
	local, err := p.local()
	if err != nil {
		return term{}, err
	}
	t := term{kind: iriTerm, text: ns.text + local, relative: ns.relative, start: start, end: p.pos}
	return t, p.spend(start, len(t.text))
}

// word names what starts at start, for a message: the run of name
// characters there, or the character.
func (p *parser) word(start int) string {
	if p.pos > start {
		return strconv.Quote(string(p.data[start:p.pos]))
	}
	return p.found()
}

// spend counts n bytes built at off against the read's limit.
func (p *parser) spend(off, n int) error {
	p.built += int64(n)
	if p.built > p.limit {
		return p.errAt(off, "the IRIs that prefixed names and relative IRIs expand to up to here hold more than %d bytes, %d for every byte of max_bytes; raise max_bytes to read the file", p.limit, builtPerByte)
	}
	return nil
}

// labeled reads a blank node label, the same node wherever the file writes
// the label.
func (p *parser) labeled() (term, error) {
	start := p.pos
	label, err := p.blankLabel()
	if err != nil {
		return term{}, err
	}
	n, ok := p.labels[label]
	if !ok {
		n = p.newBlank()
		p.labels[label] = n
	}
	return term{kind: blankTerm, text: "_:" + label, blank: n, start: start, end: p.pos}, nil
}

func (p *parser) newBlank() int {
	p.blanks++
	return p.blanks
}

// propertyList reads a blank node property list, rule [14], or [] alone,
// ANON of rule [162s], a new blank node either way. list says it held
// predicates and objects, which the node is the subject of.
func (p *parser) propertyList() (term, bool, error) {
	start := p.pos
	p.pos++
	p.skipSpace()
	t := term{kind: blankTerm, text: "[]", blank: p.newBlank(), start: start}
	if p.at(']') {
		p.pos++
		t.end = p.pos
		return t, false, nil
	}
	if err := p.deeper(start); err != nil {
		return term{}, false, err
	}
	if err := p.predicateObjects(t); err != nil {
		return term{}, false, err
	}
	p.depth--
	if err := p.expect(']', "a ] to close the blank node's [ or a ; before the next predicate"); err != nil {
		return term{}, false, err
	}
	t.end = p.pos
	return t, true, nil
}

// deeper counts one more level of nesting, refusing one past maxDepth.
func (p *parser) deeper(off int) error {
	p.depth++
	if p.depth > maxDepth {
		return p.errAt(off, "blank nodes and collections nest more than %d deep here", maxDepth)
	}
	return nil
}

// collection reads rule [15]: objects in ( and ), a list of blank nodes
// whose rdf:first is each object, or rdf:nil when it holds none.
func (p *parser) collection() (term, error) {
	start := p.pos
	p.pos++
	if err := p.deeper(start); err != nil {
		return term{}, err
	}
	var items []term
	for {
		p.skipSpace()
		if p.at(')') {
			break
		}
		o, err := p.object()
		if err != nil {
			return term{}, err
		}
		items = append(items, o)
	}
	p.pos++
	p.depth--
	return p.list(items, start)
}

// list states the triples of a collection of items written at start, and
// returns its head. Each node after the head starts where its item does,
// and the rdf:nil that ends it at the ), so a value that is one of them
// names the line it is written on.
func (p *parser) list(items []term, start int) (term, error) {
	nodes := make([]term, len(items)+1)
	nodes[len(items)] = term{kind: iriTerm, text: rdfNil, start: p.pos - 1, end: p.pos}
	for i, item := range items {
		nodes[i] = term{kind: blankTerm, text: "(...)", blank: p.newBlank(), start: item.start, end: item.end}
	}
	for i, item := range items {
		first := term{kind: iriTerm, text: rdfFirst, start: item.start, end: item.start}
		rest := term{kind: iriTerm, text: rdfRest, start: item.start, end: item.start}
		if err := p.emit(triple{nodes[i], first, item}); err != nil {
			return term{}, err
		}
		if err := p.emit(triple{nodes[i], rest, nodes[i+1]}); err != nil {
			return term{}, err
		}
	}
	head := nodes[0] // rdf:nil for ()
	head.start, head.end = start, p.pos
	return head, nil
}
