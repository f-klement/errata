package turtle

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Blank nodes and collections nest at most maxDepth deep, since the parser
// calls itself once for each: one deeper makes the rule unknown, naming
// the line of the [ or ( past the bound. Planted breaks: deeper without
// its check; propertyList or collection not counting its level back.
func TestNestingStopsAtMaxDepth(t *testing.T) {
	for _, open := range []string{"[ <http://e/p> ", "( "} {
		closing := map[string]string{"[ <http://e/p> ": "]", "( ": ")"}[open]
		nested := func(n int) string {
			return "<http://e/s> <http://e/p>\n" + strings.Repeat(open, n) + "1" + strings.Repeat(closing, n) + " .\n"
		}
		sameValues(t, ext.Extract(t, `{}`, file("d.ttl", nested(maxDepth))), "d.ttl:1=http://e/s")
		sameValues(t, ext.Extract(t, `{}`, file("d.ttl", nested(maxDepth+1))),
			fmt.Sprintf("error: d.ttl:2: blank nodes and collections nest more than %d deep here", maxDepth))
		side := "<http://e/s> <http://e/p> " + strings.Repeat(open+"1"+closing+" , ", 2*maxDepth) + "1 .\n"
		sameValues(t, ext.Extract(t, `{}`, file("d.ttl", side)), "d.ttl:1=http://e/s")
	}
}

// The IRIs that prefixed names and relative IRIs expand to may hold at
// most builtPerByte bytes for each byte of max_bytes: a short name can
// stand for a namespace of any length, and its expansions are not bounded
// by the file's bytes. Past the bound the rule is unknown, naming the line
// and how to read the file: here each line after the first builds three
// IRIs of 1011 bytes, and the bound falls on line 10. Planted breaks: spend not adding; prefixed not
// spending; iriTerm not spending a resolved IRI.
func TestTheBytesNamesExpandToAreBounded(t *testing.T) {
	long := strings.Repeat("x", 1000)
	names := "@prefix e: <http://e/" + long + "/> .\n" + strings.Repeat("e:s e:p e:o .\n", 40)
	limit := int64(len(names))
	want := fmt.Sprintf("error: n.ttl:%%d: the IRIs that prefixed names and relative IRIs expand to up to here hold more than %d bytes, %d for every byte of max_bytes; raise max_bytes to read the file", limit*builtPerByte, builtPerByte)
	sameValues(t, ext.Within(limit).Extract(t, `{}`, file("n.ttl", names)), fmt.Sprintf(want, 10))
	if r := ext.Within(8*limit).Extract(t, `{}`, file("n.ttl", names)); r.Error != nil {
		t.Fatalf("eight times the bound: %s", *r.Error)
	}
	relative := "@base <http://e/" + long + "/> .\n" + strings.Repeat("<s> <p> <o> .\n", 40)
	limit = int64(len(relative))
	sameValues(t, ext.Within(limit).Extract(t, `{}`, file("r.ttl", relative)),
		fmt.Sprintf("error: r.ttl:10: the IRIs that prefixed names and relative IRIs expand to up to here hold more than %d bytes, %d for every byte of max_bytes; raise max_bytes to read the file", limit*builtPerByte, builtPerByte))
}

// A read takes time linear in the file, whatever the spec selects: each
// shape takes at most eight times the CPU time of a quarter of it and a
// pause (extracttest.WithinTime), and each is sized so that a quadratic
// pass over it fails inside a planted break's time limit. subjects reads
// the subjects of statements with prefixed names, relative IRIs, nested
// blank nodes, collections and long strings; objects reads the objects of
// one subject through objectOf and identity; rebinding binds one prefix to
// a new namespace before every statement; namespaces reads those bindings
// with prefix; pattern reads the subjects of a predicate and an object,
// an IRI and a blank node for each statement, through subjectOf and keep.
// pattern runs every line subjects runs in subjectOf and keep, and the
// predicate and object checks besides, so a scan on subjects' path fails
// pattern whichever spec reads it; subjects, nested and 8000 long,
// stays for the line starts. Planted breaks: line rebuilding the line
// starts on every call (subjects); keep finding a value seen by a scan of
// the values kept (objects, pattern); objectOf scanning the values kept
// (objects); subjectOf scanning the values kept (pattern); bindings
// keeping every namespace of a prefix and finding one bound twice by a
// scan (rebinding); binding scanning the values kept (namespaces).
func TestAReadIsLinearInTheFile(t *testing.T) {
	slowOnly(t)
	for _, c := range []struct {
		name, spec, head, statement string
		n                           int
	}{
		{"subjects", `{}`, "@base <http://e/d/> .\n@prefix e: <http://e/> .\n", "e:s%[1]d e:p <o%[1]d> , [ e:q ( 1 \"two\" '''th\nree''' ) ] ; a e:C .\n", 8000},
		{"objects", `{"subject": "e:s", "predicate": "e:p"}`, "@prefix e: <http://e/> .\n", "e:s e:p \"v%[1]d\"@en , %[1]d , e:o%[1]d .\n", 16000},
		{"rebinding", `{"predicate": "<http://e/p>"}`, "", "@prefix e: <http://e/%[1]d/> .\ne:s <http://e/p> %[1]d .\n", 40000},
		{"namespaces", `{"prefix": "e"}`, "", "@prefix e: <http://e/%[1]d/> .\ne:s <http://e/p> %[1]d .\n", 40000},
		{"pattern", `{"predicate": "e:p", "object": "e:o"}`, "@prefix e: <http://e/> .\n", "e:s%[1]d e:p e:o .\n[ e:q %[1]d ] e:p e:o .\n", 40000},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := parseSpec(json.RawMessage(c.spec))
			if err != nil {
				t.Fatal(err)
			}
			run := func(n int) func() {
				var b strings.Builder
				b.WriteString(c.head)
				for i := range n {
					fmt.Fprintf(&b, c.statement, i)
				}
				data := []byte(b.String())
				return func() {
					if v, err := s.read(file("l.ttl", string(data)), 1<<20, 1<<30); err != nil || len(v) < n {
						t.Fatalf("%d values, %v", len(v), err)
					}
				}
			}
			extracttest.WithinTime(t, 0, run(c.n), run(c.n/4))
		})
	}
}
