package provider

import (
	"encoding/json"
	"testing"
)

// Replace sets the node a pointer names, a member or an element, and
// refuses the whole document, a pointer that is not RFC 6901, a member
// that is absent, an index past the end and a step into a scalar, leaving
// the document as it was. Selects names the keys a selector reads at any
// depth. Planted breaks: Replace taking the empty pointer; Replace setting
// an absent member; Replace unescaping the parent's path wrong, which
// missed /a~1b/0.
func TestReplaceSetsOnlyANodeThePointerNames(t *testing.T) {
	doc := func() map[string]any {
		var d map[string]any
		if err := json.Unmarshal([]byte(`{"a/b": [1, {"c": 2}], "k/l": 3, "s": "x"}`), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	for p, want := range map[string]string{
		"/a~1b/0":   `{"a/b":["S",{"c":2}],"k/l":3,"s":"x"}`,
		"/a~1b/1/c": `{"a/b":[1,{"c":"S"}],"k/l":3,"s":"x"}`,
		"/s":        `{"a/b":[1,{"c":2}],"k/l":3,"s":"S"}`,
		"/k~1l":     `{"a/b":[1,{"c":2}],"k/l":"S","s":"x"}`,
		"":          "",
		"s":         "",
		"/t":        "",
		"/a~1b/2":   "",
		"/s/0":      "",
		"/a~2b/0":   "",
	} {
		d := doc()
		ok := Replace(d, p, "S")
		got, _ := json.Marshal(d)
		switch {
		case want == "" && (ok || string(got) != `{"a/b":[1,{"c":2}],"k/l":3,"s":"x"}`):
			t.Errorf("Replace(%q) = %v, left %s; want it refused and the document as it was", p, ok, got)
		case want != "" && (!ok || string(got) != want):
			t.Errorf("Replace(%q) = %v, %s; want %s", p, ok, got, want)
		}
	}
	for m, want := range map[string]bool{"/metadata/name": true, "/spec/containers/0/name": true, "/kind": true, "/apiVersion": true, "/metadata/namespace": true, "/metadata/annotations/rollme": false, "": false, "/names": false} {
		if Selects(m) != want {
			t.Errorf("Selects(%q) = %v, want %v", m, !want, want)
		}
	}
}
