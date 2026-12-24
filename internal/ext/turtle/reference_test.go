package turtle

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// refCase is one case of testdata/cases.json: a document and what raptor's
// rapper and N3.js each read from it.
type refCase struct {
	Text     string   `json:"text"`
	RapperOK bool     `json:"rapper_ok"`
	Rapper   []string `json:"rapper"`
	N3OK     bool     `json:"n3_ok"`
	N3       []string `json:"n3"`
}

// refCases are the cases testdata/cases.go writes, with the base both
// references read them against.
func refCases(t *testing.T) (string, []refCase) {
	t.Helper()
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Base  string    `json:"base"`
		Cases []refCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Base, doc.Cases
}

// agrees says how the parser's reading of text, got or err, compares with
// a reference's, ok and its N-Triples.
func agrees(got []triple, err error, ok bool, nt []string) string {
	switch {
	case err != nil && ok:
		return "refuses what the reference reads: " + err.Error()
	case err == nil && !ok:
		return "reads what the reference refuses"
	case err != nil:
		return ""
	}
	want, werr := graphOf([]byte(strings.Join(nt, "\n")), "")
	if werr != nil || !isomorphic(got, want) {
		return "reads another graph"
	}
	return ""
}

// rfcCorner says whether text resolves an IRI where a reference departs
// from RFC 3986, which Turtle resolves by (section 6.3): a relative IRI
// with a dot segment, which rapper keeps or drops otherwise than section
// 5.2.4, and a base with no authority, against which rapper drops the
// base's path ("<?q>" against mailto:x@y is mailto:?q, where 5.2.2 gives
// mailto:x@y?q) and N3.js appends to the whole base ("<x>" against urn:x:
// is urn:x:x, where 5.2.3 gives urn:x); and a base with a fragment, which
// rapper keeps for <> where 5.2.2 drops it. TestResolveReadsRFC3986sExamples
// holds the parser to the RFC's own answers there.
func rfcCorner(text string) bool {
	return dotSegment.MatchString(text) || noAuthorityBase.MatchString(text) || fragmentBase.MatchString(text)
}

var (
	dotSegment      = regexp.MustCompile(`<[^<>\s]*\.[/>]`)
	noAuthorityBase = regexp.MustCompile(`(?i)base\s*<[a-z][a-z0-9+.-]*:([^/]|/[^/])`)
	fragmentBase    = regexp.MustCompile(`(?i)base\s*<[^>]*#`)
)

// strictness are the readings the parser refuses where a reference reads
// the document, each by the message it refuses with, and why the grammar
// of Turtle (section 6.5) refuses it too.
var strictness = []struct{ message, why string }{
	// [6]: triples ::= subject predicateObjectList; [] and () are a
	// subject and need predicates. rapper reads "[ ] ." and "( ) .".
	{"expected an IRI, a prefixed name such as ex:a, found '.'", "a subject with no predicate"},
	// [26] UCHAR names a code point, and an RDF string is a string of
	// Unicode characters, which a surrogate or a point past U+10FFFF is
	// not. rapper reads \uD800, N3.js \U00110000.
	{"which is no character", "an escape of no character"},
	// [144s]: LANGTAG ::= '@' [a-zA-Z]+ ('-' [a-zA-Z0-9]+)*. rapper reads
	// "en-" and "e_n".
	{"a part of a language tag after - holds a letter or a digit", "a language tag ending on -"},
	{"found '_'", "a language tag with _"},
	// Tokens are read longest first (section 6.5), and "atrue", "a0" or
	// "a1.e2" is no token. rapper splits a from what follows it.
	{`expected an IRI, a prefixed name such as ex:a, found "a`, "a joined to the object after it"},
}

// The parser reads each generated document as the references read it,
// raptor's rapper 2.0.16 and N3.js 1.26.0 (testdata/cases.go writes the
// cases and says how each reference read them):
//
//   - every graph it reads is the graph each reference that reads the
//     document writes, but where the document reaches a corner of RFC 3986
//     a reference departs from (rfcCorner);
//   - it reads no document both references refuse;
//   - it refuses a document a reference reads only as strictness lists,
//     each a rule of Turtle's grammar, with the counts pinned.
//
// Planted breaks, each failing cases: prefix keeping a dot at its end;
// local keeping one; number taking 1. as a decimal; longStr ending at two
// quotes; propertyList passing a missing ]; verb reading a before a
// colon; rdfLiteral leaving the place after the white space when no tag
// or datatype follows.
func TestTheParserReadsAsTheReferences(t *testing.T) {
	base, cases := refCases(t)
	var wrong []string
	counts := map[string]int{}
	compared := 0
	for i, c := range cases {
		got, err := graphOf([]byte(c.Text), base)
		at := "case " + strconv.Itoa(i) + " " + strconv.Quote(c.Text) + ": "
		switch {
		case err == nil && !c.RapperOK && !c.N3OK:
			wrong = append(wrong, at+"read, and both references refuse it")
		case err == nil && !rfcCorner(c.Text):
			for _, r := range []struct {
				name string
				ok   bool
				nt   []string
			}{{"rapper", c.RapperOK, c.Rapper}, {"N3.js", c.N3OK, c.N3}} {
				if r.ok && agrees(got, nil, true, r.nt) != "" {
					wrong = append(wrong, at+"read otherwise than "+r.name+":\n  "+strings.Join(lines(got, nil), "\n  ")+"\nwant\n  "+strings.Join(r.nt, "\n  "))
				}
			}
			compared++
		case err != nil && (c.RapperOK || c.N3OK):
			why := strict(err.Error())
			if why == "" {
				wrong = append(wrong, at+"refused, and a reference reads it: "+err.Error())
			}
			counts[why]++
		}
	}
	if len(wrong) > 0 {
		t.Fatalf("%d of %d cases:\n%s", len(wrong), len(cases), strings.Join(wrong[:min(len(wrong), 20)], "\n"))
	}
	want := map[string]int{"a subject with no predicate": 40, "an escape of no character": 25, "a joined to the object after it": 17,
		"a language tag with _": 4, "a language tag ending on -": 3}
	if !maps.Equal(counts, want) || compared != 528 {
		t.Errorf("the parser refused %v and compared %d graphs", counts, compared)
	}
}

// strict is why the parser refuses with msg, from strictness, or "".
func strict(msg string) string {
	for _, s := range strictness {
		if strings.Contains(msg, s.message) {
			return s.why
		}
	}
	return ""
}
