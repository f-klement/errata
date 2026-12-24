package turtle

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// suite is where the W3C RDF 1.1 Turtle test suite lives: testdata/w3c,
// from https://www.w3.org/2013/TurtleTests/TESTS.tar.gz, the suite the
// Recommendation's implementation report ran, under the W3C Test Suite
// Licence and the W3C 3-clause BSD Licence (testdata/w3c/LICENSE). Five of
// its files hold NUL bytes, which ci/tracked-files.sh refuses in a tracked
// file; each is kept as <name>.nul with every NUL written <NUL>, and read
// back here.
const (
	suite     = "testdata/w3c"
	suiteBase = "http://www.w3.org/2013/TurtleTests/"
	mf        = "http://www.w3.org/2001/sw/DataAccess/tests/test-manifest#"
	rdft      = "http://www.w3.org/ns/rdftest#"
)

// suiteFile is a file of the suite as the W3C published it.
func suiteFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(suite, name))
	if os.IsNotExist(err) {
		data, err = os.ReadFile(filepath.Join(suite, name+".nul"))
		data = bytes.ReplaceAll(data, []byte("<NUL>"), []byte{0})
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// suiteTest is one entry of the suite's manifest.
type suiteTest struct{ name, kind, action, result string }

// suiteTests are the manifest's entries. The manifest is Turtle, and is
// read by the parser under test; the counts of each kind, which its README
// states, hold that reading to the file.
func suiteTests(t *testing.T) []suiteTest {
	t.Helper()
	g, err := graphOf(suiteFile(t, "manifest.ttl"), suiteBase+"manifest.ttl")
	if err != nil {
		t.Fatalf("the manifest: %v", err)
	}
	byName := map[string]*suiteTest{}
	var order []string
	for _, tr := range g {
		name, ok := strings.CutPrefix(tr.s.text, suiteBase+"manifest.ttl#")
		if !ok || tr.s.kind != iriTerm {
			continue
		}
		if byName[name] == nil {
			byName[name] = &suiteTest{name: name}
			order = append(order, name)
		}
		e := byName[name]
		switch tr.p.text {
		case rdfType:
			e.kind = strings.TrimPrefix(tr.o.text, rdft)
		case mf + "action":
			e.action = strings.TrimPrefix(tr.o.text, suiteBase)
		case mf + "result":
			e.result = strings.TrimPrefix(tr.o.text, suiteBase)
		}
	}
	var out []suiteTest
	counts := map[string]int{}
	for _, name := range order {
		if e := byName[name]; e.kind != "" {
			out = append(out, *e)
			counts[e.kind]++
		}
	}
	want := map[string]int{"TestTurtleEval": 132, "TestTurtlePositiveSyntax": 77, "TestTurtleNegativeSyntax": 78, "TestTurtleNegativeEval": 4}
	for k, n := range want {
		if counts[k] != n {
			t.Fatalf("the manifest lists %d tests of %s, and its README %d: %v", counts[k], k, n, counts)
		}
	}
	return out
}

// Every test of the W3C Turtle suite passes as its README says: a file of
// an evaluation test parses to a graph isomorphic to its N-Triples result,
// a file of a positive syntax test parses, and one of a negative syntax or
// negative evaluation test does not. Each file is read against its own
// IRI under the suite's home as its base, as the README asks. Planted
// breaks, each failing tests of the suite: isBase without its range from
// U+10000; isChars without U+00B7; localChar refusing a : after the first
// character; longStr ending at two quotes; number reading 1. as a decimal;
// iriRef passing an escaped space; resolve keeping the base's query for a
// reference with a path; removeDots keeping a /../ segment; skipSpace
// without \r; semicolons requiring a verb after every ;.
func TestTheW3CTurtleSuitePasses(t *testing.T) {
	failed := 0
	for _, c := range suiteTests(t) {
		got, err := graphOf(suiteFile(t, c.action), suiteBase+c.action)
		switch c.kind {
		case "TestTurtlePositiveSyntax":
			if err != nil {
				t.Errorf("%s: %s does not parse: %v", c.name, c.action, err)
			}
		case "TestTurtleNegativeSyntax", "TestTurtleNegativeEval":
			if err == nil {
				t.Errorf("%s: %s parses, and the suite says it does not", c.name, c.action)
			}
		case "TestTurtleEval":
			want, werr := graphOf(suiteFile(t, c.result), suiteBase+c.result)
			if err != nil || werr != nil || !isomorphic(got, want) {
				t.Errorf("%s: %s gives\n  %s\nwant %s\n  %s\n(%v, %v)", c.name, c.action, strings.Join(lines(got, nil), "\n  "), c.result, strings.Join(lines(want, nil), "\n  "), err, werr)
			}
		}
		if t.Failed() {
			failed++
		}
		if failed > 20 {
			t.Fatal("more than 20 failures")
		}
	}
}
