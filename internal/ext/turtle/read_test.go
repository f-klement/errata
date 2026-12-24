package turtle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

const ontology = `@prefix ex: <http://example.org/> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .

ex:Core a owl:Ontology ;
    owl:versionInfo "1.4.0" ;
    owl:priorVersion <http://example.org/core/1.3> .
ex:Core owl:versionInfo "1.4"@EN .
<http://example.org/Core> owl:versionInfo "1.4.0"^^xsd:string , "1.4"@en .
ex:Other owl:versionInfo "9" .
`

// The values are the objects of the triples whose subject and predicate
// are the spec's, matched after prefixes expand, so ex:Core and the full
// IRI select the same triples; a triple stated twice is one, at the line
// it is first stated on, and a language tag's case does not tell two apart,
// as RDF reads it. A literal's datatype or language is its condition, the
// language in lower case whatever case the file writes it in, and the
// predicate as the spec writes it its key. Planted breaks: objectOf
// matching the predicate alone; keep without its check of identities
// seen; value leaving out the condition; identity without the language;
// value keeping the language's case.
func TestTheValuesAreTheObjectsOfTheSubjectAndPredicate(t *testing.T) {
	want := []string{
		`o.ttl:6=1.4.0 [datatype <http://www.w3.org/2001/XMLSchema#string>]`,
		`o.ttl:8=1.4 [language en]`,
	}
	r := ext.Extract(t, `{"subject": "ex:Core", "predicate": "owl:versionInfo"}`, file("o.ttl", ontology))
	sameValues(t, r, want...)
	if *r.Values[0].Key != "owl:versionInfo" {
		t.Fatalf("the key is %q", *r.Values[0].Key)
	}
	sameValues(t, ext.Extract(t, `{"subject": "<http://example.org/Core>", "predicate": "<http://www.w3.org/2002/07/owl#versionInfo>"}`, file("o.ttl", ontology)), want...)
	sameValues(t, ext.Extract(t, `{"subject": "ex:Core", "predicate": "a"}`, file("o.ttl", ontology)), "o.ttl:5=http://www.w3.org/2002/07/owl#Ontology")
	sameValues(t, ext.Extract(t, `{"subject": "ex:Core", "predicate": "owl:priorVersion"}`, file("o.ttl", ontology)), "o.ttl:7=http://example.org/core/1.3")
}

// Each kind of object reads as the ticket has it: a literal's lexical form
// as written, escapes decoded, a long string at the line it opens on, the
// numeric and boolean shorthands with their datatypes, an IRI expanded, and
// a blank node, a property list or a collection not literal; () is rdf:nil.
// Planted breaks: value marking no blank node not literal; numeric leaving
// a decimal xsd:integer; nameOrBoolean reading true as a prefixed name;
// list returning a blank node for ().
func TestEachKindOfObject(t *testing.T) {
	doc := "@prefix ex: <http://example.org/> .\n" +
		"ex:s ex:p \"tab\\there \\u00E9\" ,\n" +
		"  '''two\nlines''' ,\n" +
		"  -12 , 1.50 , 1e3 , true ,\n" +
		"  ex:o , _:x , [ ex:q 1 ] ,\n" +
		"  ( 1 2 ) , () ,\n" +
		"  \"v\"^^ex:t .\n"
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("k.ttl", doc)),
		"k.ttl:2=tab\there é [datatype <http://www.w3.org/2001/XMLSchema#string>]",
		"k.ttl:3=two\nlines [datatype <http://www.w3.org/2001/XMLSchema#string>]",
		"k.ttl:5=-12 [datatype <http://www.w3.org/2001/XMLSchema#integer>]",
		"k.ttl:5=1.50 [datatype <http://www.w3.org/2001/XMLSchema#decimal>]",
		"k.ttl:5=1e3 [datatype <http://www.w3.org/2001/XMLSchema#double>]",
		"k.ttl:5=true [datatype <http://www.w3.org/2001/XMLSchema#boolean>]",
		"k.ttl:6=http://example.org/o",
		"k.ttl:6=_:x (not literal)",
		"k.ttl:6=[] (not literal)",
		"k.ttl:7=(...) (not literal)",
		"k.ttl:7=http://www.w3.org/1999/02/22-rdf-syntax-ns#nil",
		"k.ttl:8=v [datatype <http://example.org/t>]",
	)
}

// A prefix the rule uses is the file's when the file binds it, and else
// the one prefixes binds; the file's own wins. A prefix bound nowhere, or
// bound by the file to two namespaces, names no IRI and makes the rule
// unknown, the message naming the first two namespaces however many more
// follow. Planted breaks: expand taking prefixes before the file's
// binding; expand taking the first of two bindings; bindings keeping a
// namespace bound twice as two.
func TestPrefixesBindWhatTheFileDoesNot(t *testing.T) {
	doc := "<http://example.org/s> <http://example.org/p> \"a\" .\n"
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p", "prefixes": [{"key": "ex", "value": "http://example.org/"}]}`, file("n.ttl", doc)),
		"n.ttl:1=a [datatype <http://www.w3.org/2001/XMLSchema#string>]")
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("n.ttl", doc)),
		"error: n.ttl: the rule's ex:s uses the prefix ex:, which the file does not bind and prefixes does not either; add it to prefixes")
	own := "@prefix ex: <http://example.org/> .\n" + doc
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p", "prefixes": [{"key": "ex", "value": "http://other.example/"}]}`, file("n.ttl", own)),
		"n.ttl:2=a [datatype <http://www.w3.org/2001/XMLSchema#string>]")
	again := own + "@prefix ex: <http://example.org/> .\n"
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("n.ttl", again)),
		"n.ttl:2=a [datatype <http://www.w3.org/2001/XMLSchema#string>]")
	twice := own + "@prefix ex: <http://example.org/2/> .\n"
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "<http://example.org/p>"}`, file("n.ttl", twice)),
		"error: n.ttl: the file binds the prefix ex: to <http://example.org/> and again to <http://example.org/2/>, so the rule's ex:s names no one IRI; write the IRI in < and >")
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "<http://example.org/p>"}`, file("n.ttl", twice+"@prefix ex: <http://example.org/3/> .\n"+own)),
		"error: n.ttl: the file binds the prefix ex: to <http://example.org/> and again to <http://example.org/2/>, so the rule's ex:s names no one IRI; write the IRI in < and >")
}

// Each file of a set reads with its own prefixes, in the request's order.
// Planted break: read keeping the first file's bindings for the next.
func TestEachFileHasItsOwnPrefixes(t *testing.T) {
	a := "@prefix ex: <http://a.example/> .\nex:s ex:p 1 .\n"
	b := "@prefix ex: <http://b.example/> .\n\nex:s ex:p 2 .\n"
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("a.ttl", a), file("b.ttl", b)),
		"a.ttl:2=1 [datatype <http://www.w3.org/2001/XMLSchema#integer>]",
		"b.ttl:3=2 [datatype <http://www.w3.org/2001/XMLSchema#integer>]")
}

// A relative IRI in a file with no absolute base could be any IRI, so a
// triple it may make selected, or whose object it is, makes the rule
// unknown, naming the line; one in a triple the spec cannot select is
// harmless, and an absolute @base resolves it. Planted breaks: may
// ignoring relative; objectOf without its check of the object; subjectOf
// passing a relative subject; iriTerm resolving against no base.
func TestARelativeIRIWithNoBaseIsUnknown(t *testing.T) {
	doc := "@prefix owl: <http://www.w3.org/2002/07/owl#> .\n" +
		"<http://example.org/Core> owl:versionInfo \"1\" .\n" +
		"<> owl:imports <http://example.org/x> .\n" +
		"<> owl:versionInfo \"2\" .\n"
	spec := `{"subject": "<http://example.org/Core>", "predicate": "owl:versionInfo"}`
	unknown := "error: c.ttl:4: <> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI"
	sameValues(t, ext.Extract(t, spec, file("c.ttl", doc)), unknown)
	sameValues(t, ext.Extract(t, spec, file("c.ttl", strings.Replace(doc, "<> owl:versionInfo", "<http://e/> owl:versionInfo", 1))),
		"c.ttl:2=1 [datatype <http://www.w3.org/2001/XMLSchema#string>]")
	sameValues(t, ext.Extract(t, spec, file("c.ttl", "@base <http://example.org/Core> .\n"+doc)),
		"c.ttl:3=1 [datatype <http://www.w3.org/2001/XMLSchema#string>]",
		"c.ttl:5=2 [datatype <http://www.w3.org/2001/XMLSchema#string>]")
	sameValues(t, ext.Extract(t, spec, file("c.ttl", "@base <dir/> .\n"+doc)), strings.Replace(unknown, "c.ttl:4:", "c.ttl:5:", 1))
	sameValues(t, ext.Extract(t, `{"subject": "<http://example.org/Core>", "predicate": "<http://e/p>"}`, file("c.ttl", "<http://example.org/Core> <http://e/p> <o> .")),
		"error: c.ttl:1: <o> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
	sameValues(t, ext.Extract(t, `{"subject": "<http://e/s>", "predicate": "<http://e/p>"}`, file("c.ttl", "<http://e/s> <http://e/p> \"1\"^^<t> .")),
		"error: c.ttl:1: the literal's datatype <t> is a relative IRI, and the file gives no absolute base to resolve it against")
	sameValues(t, ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("c.ttl", "@prefix ex: <x/> .\n")),
		"error: c.ttl: the file binds the prefix ex: to the relative IRI <x/> and gives no absolute base to resolve it against, so the rule's ex:s names no one IRI")
}

// With neither a subject nor a predicate the values are the subjects,
// each IRI once at the line that first states it, so a rule can count
// them; a blank node is no subject's IRI. Planted breaks: subjectOf
// keeping a subject twice; subjectOf keeping a blank node; value keying a
// subject.
func TestWithNoSubjectOrPredicateTheValuesAreTheSubjects(t *testing.T) {
	doc := "@prefix ex: <http://example.org/> .\n" +
		"ex:a a ex:C .\n" +
		"ex:b ex:p 1 .\n" +
		"ex:a ex:p 2 .\n" +
		"[] a ex:C .\n" +
		"( 1 ) ex:p 3 .\n"
	r := ext.Extract(t, `{}`, file("s.ttl", doc))
	sameValues(t, r, "s.ttl:2=http://example.org/a", "s.ttl:3=http://example.org/b")
	if r.Values[0].Key != nil {
		t.Fatalf("a subject has the key %q", *r.Values[0].Key)
	}
	sameValues(t, ext.Extract(t, `{}`, file("s.ttl", "<s> <http://e/p> 1 .")),
		"error: s.ttl:1: <s> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
}

// shapes and ontology are a SHACL shapes graph and the ontology it
// targets, the ticket's third assertion: every class a shape targets is
// declared.
const (
	shapes = `@prefix sh: <http://www.w3.org/ns/shacl#> .
@prefix ex: <http://example.org/> .

ex:PersonShape a sh:NodeShape ;
    sh:targetClass ex:Person .
[] a sh:NodeShape ; sh:targetClass ex:Org , ex:Person .
`
	classes = `@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix ex: <http://example.org/> .

ex:Person a owl:Class .
ex:alice a ex:Person .
ex:Org a owl:Class ; a owl:Class .
`
)

// A predicate alone gives its objects across every subject, a blank node
// subject among them, each once, keyed by the predicate: sh:targetClass
// gives the classes the shapes target, not the shapes. Planted breaks:
// triple reading the subjects for a predicate alone; objectOf requiring an
// IRI subject when the spec names none; objectOf failing on a relative
// subject the spec does not name.
func TestAPredicateAloneGivesItsObjects(t *testing.T) {
	r := ext.Extract(t, `{"predicate": "sh:targetClass"}`, file("s.ttl", shapes))
	sameValues(t, r, "s.ttl:5=http://example.org/Person", "s.ttl:6=http://example.org/Org")
	if *r.Values[0].Key != "sh:targetClass" {
		t.Fatalf("the key is %v", r.Values[0].Key)
	}
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>"}`, file("s.ttl", "<s> <http://e/p> 1 .\n<http://e/s> <http://e/q> <o> .\n")),
		"s.ttl:1=1 [datatype <http://www.w3.org/2001/XMLSchema#integer>]")
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>"}`, file("s.ttl", "<http://e/s> <http://e/p> <o> .")),
		"error: s.ttl:1: <o> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/q>"}`, file("s.ttl", "<http://e/s> <p> 1 .")),
		"error: s.ttl:1: <p> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
}

// A predicate and an object give the subjects that state them, each once,
// with no key: a owl:Class gives the declared classes, not every typed
// subject. The object's prefix expands as a subject's does, here by
// prefixes in the shapes file, which does not bind owl:. An object or a
// predicate a relative IRI may be makes the rule unknown. Planted breaks:
// subjectOf ignoring the object; subjectOf matching a literal object by its
// text; subjectOf passing a relative object; subjectNamed leaving a
// relative predicate out of the terms it names.
func TestAPredicateAndAnObjectGiveTheSubjects(t *testing.T) {
	spec := `{"predicate": "a", "object": "owl:Class", "prefixes": [{"key": "owl", "value": "http://www.w3.org/2002/07/owl#"}]}`
	r := ext.Extract(t, spec, file("c.ttl", classes), file("s.ttl", shapes))
	sameValues(t, r, "c.ttl:4=http://example.org/Person", "c.ttl:6=http://example.org/Org")
	if r.Values[0].Key != nil {
		t.Fatalf("a subject has the key %q", *r.Values[0].Key)
	}
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>", "object": "<http://e/o>"}`, file("l.ttl", "<http://e/s> <http://e/p> \"http://e/o\" , [] .\n")),
		"no value: l.ttl states no triple with a subject, the predicate <http://e/p> and the object <http://e/o>")
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>", "object": "<http://e/o>"}`, file("r.ttl", "<http://e/s> <http://e/p> <o> .\n")),
		"error: r.ttl:1: <o> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>", "object": "<http://e/o>"}`, file("r.ttl", "<http://e/s> <rp> <http://e/o> .\n")),
		"error: r.ttl:1: <rp> is a relative IRI, and the file gives no absolute base to resolve it against: RDF resolves it against the location the file is retrieved from, which errata does not know; write @base or a full IRI")
	sameValues(t, ext.Extract(t, `{"predicate": "<http://e/p>", "object": "<http://e/o>"}`, file("r.ttl", "<http://e/s> <http://e/p> <http://e/x> .\n<http://e/t> <http://e/q> <o> .\n")),
		"no value: r.ttl states no triple with a subject, the predicate <http://e/p> and the object <http://e/o>")
}

// anonymous writes classes and a shape as blank nodes: OWL's anonymous
// class in [ and ], a labelled node stated twice, a collection, and a
// shape in [ ] alone.
const anonymous = `@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix ex: <http://example.org/> .
@prefix rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#> .
ex:Pet owl:equivalentClass [ a owl:Class ;
    owl:unionOf ( ex:Cat
        ex:Dog
    ) ] .
_:k a owl:Class .
_:k a owl:Class .
ex:Cat a owl:Class .
( ex:x ) a owl:Class .
[ a owl:Class ] .
`

// With an object, a blank node subject is a value too, not literal as a
// blank node object is, each node once at the line it is first written:
// a rule can count the shapes and classes a file writes in [ and ], and
// cannot compare one's text. With no key the values stay the IRIs. A
// node of a collection after its head is at the line of its item, and the
// rdf:nil that ends it at the ). Planted breaks: subjectOf dropping a
// blank subject when the spec names an object; subjectOf keeping one when
// it names none; subjectOf telling subjects apart by their text; list
// placing its nodes at the start of the file; list placing its rdf:nil
// there; list placing it past a ) that ends its line.
func TestAPredicateAndAnObjectGiveBlankSubjectsNotLiteral(t *testing.T) {
	sameValues(t, ext.Extract(t, `{"predicate": "a", "object": "sh:NodeShape"}`, file("s.ttl", shapes)),
		"s.ttl:4=http://example.org/PersonShape", "s.ttl:6=[] (not literal)")
	sameValues(t, ext.Extract(t, `{"predicate": "a", "object": "owl:Class"}`, file("o.ttl", anonymous)),
		"o.ttl:4=[] (not literal)", "o.ttl:8=_:k (not literal)", "o.ttl:10=http://example.org/Cat",
		"o.ttl:11=(...) (not literal)", "o.ttl:12=[] (not literal)")
	sameValues(t, ext.Extract(t, `{}`, file("o.ttl", anonymous)), "o.ttl:4=http://example.org/Pet", "o.ttl:10=http://example.org/Cat")
	sameValues(t, ext.Extract(t, `{"predicate": "rdf:first", "object": "ex:Dog"}`, file("o.ttl", anonymous)), "o.ttl:6=(...) (not literal)")
	sameValues(t, ext.Extract(t, `{"predicate": "rdf:rest"}`, file("o.ttl", anonymous)),
		"o.ttl:6=(...) (not literal)", "o.ttl:7=http://www.w3.org/1999/02/22-rdf-syntax-ns#nil")
	// A ) that ends its line places the rdf:nil on that line, not the next.
	sameValues(t, ext.Extract(t, `{"predicate": "rdf:rest"}`, file("n.ttl", "@prefix rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#> .\n<http://e/s> <http://e/p> ( <http://e/a> )\n.\n")),
		"n.ttl:2=http://www.w3.org/1999/02/22-rdf-syntax-ns#nil")
}

// prefix gives the namespace each file binds the prefix to, at the line of
// its IRI, each once in a file, and every one a file rebinds it to, so a
// rule can hold the prefix to one IRI across the files: the ticket's second
// assertion. A file that binds it nowhere gives no value; a namespace a
// relative IRI with no base names makes the rule unknown. Planted breaks:
// bindings keeping the namespaces of every prefix; binding keeping a
// namespace bound twice as two; binding passing a relative namespace; read
// reading triples after a prefix spec.
func TestPrefixGivesTheNamespacesEachFileBindsItTo(t *testing.T) {
	a := "@prefix ex: <http://example.org/> .\n@prefix sh: <http://www.w3.org/ns/shacl#> .\nex:s ex:p 1 .\n"
	b := "PREFIX sh: <http://www.w3.org/ns/shacl#>\n\nPREFIX ex:\n  <http://example.org/v2/>\n@prefix ex: <http://example.org/> .\n@prefix ex: <http://example.org/v2/> .\n"
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("a.ttl", a), file("b.ttl", b), file("c.ttl", "<http://e/s> <http://e/p> 1 .\n")),
		"a.ttl:1=http://example.org/", "b.ttl:4=http://example.org/v2/", "b.ttl:5=http://example.org/")
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("c.ttl", "<http://e/s> <http://e/p> 1 .\n")), "no value: c.ttl does not bind the prefix ex:")
	sameValues(t, ext.Extract(t, `{"prefix": ""}`, file("e.ttl", "@base <http://e/d/> .\n@prefix : <x#> .\n")), "e.ttl:2=http://e/d/x#")
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("r.ttl", "@prefix sh: <s#> .\n@prefix ex: <x#> .\n")),
		"error: r.ttl:2: the file binds the prefix ex: to the relative IRI <x#> and gives no absolute base to resolve it against, so it names no one namespace")
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("u.ttl", "@prefix ex: <http://e/> .\n<s> <p> <o> .\n")), "u.ttl:1=http://e/")
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("f.ttl", "@prefix ex: <http://e/> .\nex:s ex:p\n")), "error: f.ttl:3: expected an object, found the end of the file")
}

// Files that state no triple the spec selects give no value, saying why,
// so allow_empty decides. Planted break: extract replying with an empty
// list.
func TestNoTripleIsNoValue(t *testing.T) {
	sameValues(t, ext.Extract(t, `{"subject": "ex:Core", "predicate": "owl:nothing"}`, file("o.ttl", ontology)),
		"no value: o.ttl states no triple with the subject ex:Core and the predicate owl:nothing")
	sameValues(t, ext.Extract(t, `{"predicate": "owl:nothing"}`, file("o.ttl", ontology)), "no value: o.ttl states no triple with the predicate owl:nothing")
	sameValues(t, ext.Extract(t, `{"prefix": "ex"}`, file("a.ttl", ""), file("b.ttl", "")), "no value: the 2 files do not bind the prefix ex:")
	sameValues(t, ext.Extract(t, `{}`, file("a.ttl", "# empty\n"), file("b.nt", "")), "no value: the 2 files state no triple with a subject")
}

// A file that does not parse makes the rule unknown, naming the file, the
// line errata counts and what is wrong. Planted breaks: placed dropping
// the line; line counting a CRLF as two.
func TestAFileThatDoesNotParseIsAnError(t *testing.T) {
	for data, want := range map[string]string{
		"<http://e/s> <http://e/p> \"x\"\r\n\r\n":        "error: f.ttl:3: expected a . to end the statement, found the end of the file",
		"<http://e/s> <http://e/p> ex:o .":               "error: f.ttl:1: the prefix ex: is not bound; bind it with @prefix before the name",
		"\n\n<http://e/s> <http://e/p> \"\"\"x\n\n":      "error: f.ttl:3: a long string opens with \"\"\" and nothing closes it",
		"<http://e/s> <http://e/p> \"a\xffb\" .":         "error: f.ttl:1: the file is not UTF-8, which Turtle is written in",
		"@prefix ex <http://e/> .":                       "error: f.ttl:1: a prefix directive names a prefix and its colon, such as ex:",
		"@keywords a .":                                  "error: f.ttl:1: a statement starts with @prefix or @base, not @keywords",
		"BASE http://e/":                                 "error: f.ttl:1: a directive takes an IRI in < and >",
		"<http://e/s> <http://e/p> 1 ; <http://e/q> 2 ]": "error: f.ttl:1: expected a . to end the statement, found ']'",
		"<http://e/s> <http://e/p> [ <http://e/q> 2 .":   "error: f.ttl:1: expected a ] to close the blank node's [ or a ; before the next predicate, found '.'",
		"<http://e/s> <http://e/p> ( 1 2":                "error: f.ttl:1: expected an object, found the end of the file",
		"<http://e/s> <http://e/p> 'a\nb' .":             "error: f.ttl:1: a string in single quotes holds a line end; write \\n, or three quotes for a long string",
		"<http://e/s> <http://e/p> \"x\"@-en .":          "error: f.ttl:1: a language tag starts with a letter after its @",
		"<http://e/s> <http://e/p> \"\\u12\" .":          "error: f.ttl:1: \\u takes 4 hex digits",
		"<http://e/s> <http://e/p> \"\\x\" .":            "error: f.ttl:1: a backslash here starts \\u or \\U and four or eight hex digits",
		"<http://e/s> <http://e/p> <a b> .":              "error: f.ttl:1: an IRI holds ' ', which an IRI may not hold",
		"<http://e/s> <http://e/p> <a\\u003Eb> .":        "error: f.ttl:1: an IRI holds the escape of '>', which an IRI may not hold",
		"<http://e/s> <http://e/p> <a":                   "error: f.ttl:1: an IRI opens with < and no > closes it",
		"<http://e/s> <http://e/p> 'a":                   "error: f.ttl:1: a string opens with ' and nothing closes it",
		"<http://e/s> <http://e/p> _:-a .":               "error: f.ttl:1: a blank node label starts with a letter, a digit or _ after _:",
		"@prefix e: <http://e/> . e:s e:p e:a\\b .":      "error: f.ttl:1: a backslash in a name escapes one of _~.-!$&'()*+,;=/?#@%",
		"@prefix e: <http://e/> . e:s e:p e:a%2 .":       "error: f.ttl:1: a % in a name takes two hex digits",
		"<http://e/s> <http://e/p> - .":                  "error: f.ttl:1: a number has no digit",
		"<http://e/s> <http://e/p> \"x\"^^\"y\" .":       "error: f.ttl:1: expected an IRI, a prefixed name such as ex:a, found '\"'",
		"<http://e/s> <http://e/p> nope .":               "error: f.ttl:1: expected an IRI, a prefixed name such as ex:a, found \"nope\"",
	} {
		sameValues(t, ext.Extract(t, `{}`, file("f.ttl", data)), want)
	}
}

// N-Triples, a subset of Turtle, reads the same, and so does a file that
// starts with a byte order mark. Planted break: document passing no byte
// order mark.
func TestNTriplesAndAByteOrderMark(t *testing.T) {
	nt := "<http://e/s> <http://e/p> \"1\"^^<http://www.w3.org/2001/XMLSchema#integer> .\n_:b <http://e/p> <http://e/s> .\n"
	sameValues(t, ext.Extract(t, `{"subject": "<http://e/s>", "predicate": "<http://e/p>"}`, file("d.nt", nt)),
		"d.nt:1=1 [datatype <http://www.w3.org/2001/XMLSchema#integer>]")
	sameValues(t, ext.Extract(t, `{}`, file("d.ttl", "\ufeff<http://e/s> <http://e/p> 1 .")), "d.ttl:1=http://e/s")
}

// The values stop at wire.MaxValues across the request's files: one more
// is an error naming the file and the line of the value past the limit.
// Planted break: keep without its check of room.
func TestTheValuesStopAtTheLimit(t *testing.T) {
	objects := func(n int) string {
		var b strings.Builder
		b.WriteString("<http://e/s> <http://e/p> 0")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, ",\n%d", i)
		}
		return b.String() + " .\n"
	}
	spec := `{"subject": "<http://e/s>", "predicate": "<http://e/p>"}`
	if got := ext.Extract(t, spec, file("a.ttl", objects(wire.MaxValues))); len(got.Values) != wire.MaxValues || got.Error != nil {
		t.Fatalf("got %d values and %v, want %d", len(got.Values), got.Error, wire.MaxValues)
	}
	sameValues(t, ext.Extract(t, spec, file("a.ttl", objects(wire.MaxValues+1))),
		fmt.Sprintf("error: a.ttl:%d: the files hold more than %d values, the limit; narrow the files", wire.MaxValues+1, wire.MaxValues))
	sameValues(t, ext.Extract(t, spec, file("a.ttl", objects(wire.MaxValues)), file("b.ttl", objects(1))),
		fmt.Sprintf("error: b.ttl:1: the files hold more than %d values, the limit; narrow the files", wire.MaxValues))
}
