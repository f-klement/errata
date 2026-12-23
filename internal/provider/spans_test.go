package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

// Spans finds each node a pointer names where the document writes it,
// white space and separators around it left out, keys escaped as RFC 6901
// writes them, in the order of the pointers. Planted breaks: next not
// skipping the colon; an escaped key matched raw.
func TestSpansAreWhereTheDocumentWritesEachNode(t *testing.T) {
	data := []byte(" {\"a\" : [1, {\"b/c\": \"x\"}],\n \"m~n\":{\"\":null}, \"t\": true } ")
	marks := []string{"/m~0n/", "/a/1/b~1c", "/a", "", "/a/0", "/t"}
	got, err := Spans(data, marks)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"null", `"x"`, `[1, {"b/c": "x"}]`, strings.TrimSpace(string(data)), "1", "true"}
	for i, s := range got {
		if text := string(data[s.Start:s.End]); text != want[i] {
			t.Errorf("%q spans %q, want %q", marks[i], text, want[i])
		}
	}
}

// Spans refuses what it cannot place: a pointer of no node, past an
// array's end, of an index with a leading zero, into a scalar, of a key
// an object holds twice, or not RFC 6901; and a document that is no JSON
// value, holds two, or nests past the 10000 levels Go's decoder takes.
// Planted breaks: a trailing value let through; a key held twice taken at
// its last.
func TestSpansRefusesWhatItCannotPlace(t *testing.T) {
	deep := strings.Repeat("[", 10002) + strings.Repeat("]", 10002)
	for _, c := range []struct{ data, mark, want string }{
		{`{"a":1}`, "/b", `the pointer "/b" names no node`},
		{`[1]`, "/1", `the pointer "/1" names no node`},
		{`[1,2]`, "/01", `the pointer "/01" names no node`},
		{`{"a":1}`, "/a/b", `the pointer "/a/b" names no node`},
		{`{"a":1,"a":2}`, "/a", "whose key its object holds twice"},
		{`{"a":1}`, "a", "does not start with /"},
		{`{"a":1}`, "/~", "followed by neither 0 nor 1"},
		{`{"a":`, "/a", "the document is no JSON value"},
		{`{"a":1} 2`, "/a", "more than one JSON value"},
		{``, "", "the document is no JSON value"},
		{deep, "", "the document is no JSON value"},
	} {
		if _, err := Spans([]byte(c.data), []string{c.mark}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Spans(%.40q, %q) = %v, want an error naming %q", c.data, c.mark, err, c.want)
		}
	}
}

// FuzzSpans holds Spans to Find: for any document and pointer, a span it
// gives holds the JSON of the node Find names in the decoded document,
// and where Spans finds no node in a document it reads, Find finds none
// either, but for a key the object holds twice, which Spans refuses.
func FuzzSpans(f *testing.F) {
	f.Add([]byte(`{"a":[1,{"b/c":"x"}],"m~n":{"":null}}`), "/a/1/b~1c")
	f.Add([]byte(`{"filter":{"journal_matches":[["MESSAGE=a b"]],"unknown":["journal_matches"]}}`), "/filter/journal_matches")
	f.Add([]byte(`[ 1 , "x" ]`), "/1")
	f.Add([]byte(`{"a":1,"a":2}`), "/a")
	f.Fuzz(func(t *testing.T, data []byte, mark string) {
		spans, err := Spans(data, []string{mark})
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var doc any
		if dec.Decode(&doc) != nil || !atEOF(dec) {
			if err == nil {
				t.Fatalf("Spans read %q, which is no one JSON value", data)
			}
			return
		}
		node, findErr := Find(doc, mark)
		if err != nil {
			if findErr == nil && !strings.Contains(err.Error(), "twice") {
				t.Fatalf("Spans(%q, %q) = %v, and Find names %v", data, mark, err, node)
			}
			return
		}
		if findErr != nil {
			t.Fatalf("Spans(%q, %q) placed a node Find does not find: %v", data, mark, findErr)
		}
		var got any
		sub := json.NewDecoder(bytes.NewReader(data[spans[0].Start:spans[0].End]))
		sub.UseNumber()
		if err := sub.Decode(&got); err != nil || !reflect.DeepEqual(got, node) {
			t.Fatalf("Spans(%q, %q) spans %q, which is not the node %v: %v", data, mark, data[spans[0].Start:spans[0].End], node, err)
		}
	})
}

// atEOF reports whether dec holds nothing after the value it decoded.
func atEOF(dec *json.Decoder) bool {
	_, err := dec.Token()
	return errors.Is(err, io.EOF)
}
