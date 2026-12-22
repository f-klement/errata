package jsonnet

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A spec errata could not evaluate as written is refused, saying what to
// write. Planted break: checkArgs taking a keyword as a parameter name,
// which would make the root's call no Jsonnet.
func TestASpecTheKindCannotReadIsRefused(t *testing.T) {
	many := make([]string, maxJpath+1)
	for i := range many {
		many[i] = "d" + strings.Repeat("x", i)
	}
	for _, c := range []struct{ spec, want string }{
		{`{}`, "path is required"},
		{`{"path": "a..b"}`, "recursive descent"},
		{`{"path": "a", "jpath": ["/vendor"]}`, `jpath: "/vendor" is not names joined by /`},
		{`{"path": "a", "jpath": ["v/*"]}`, "holds a *"},
		{`{"path": "a", "jpath": ["v", "v"]}`, `jpath names "v" twice`},
		{`{"path": "a", "imports": ["lib/*/x"]}`, "holds a * before its last name"},
		{`{"path": "a", "tla": [{"key": "local", "value": "x"}]}`, `tla: "local" is no parameter name`},
		{`{"path": "a", "tla": [{"key": "1a", "value": "x"}]}`, `tla: "1a" is no parameter name`},
		{`{"path": "a", "tla": [{"key": "a", "value": "x"}, {"key": "a", "value": "y"}]}`, `tla gives "a" twice`},
		{`{"path": "a", "ext_vars": [{"key": "a b", "value": "x"}, {"key": "a b", "value": "y"}]}`, `ext_vars gives "a b" twice`},
	} {
		if got := ext.Refusal(t, c.spec); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.spec, got, c.want)
		}
	}
	m, _ := json.Marshal(map[string]any{"path": "a", "jpath": many})
	if got := ext.Refusal(t, string(m)); !strings.Contains(got, "more than 64") {
		t.Errorf("got %q", got)
	}
	var args []wire.KeyValue
	for i := range maxArgs + 1 {
		args = append(args, wire.KeyValue{Key: "a" + strings.Repeat("b", i)})
	}
	m, _ = json.Marshal(map[string]any{"path": "a", "ext_vars": args})
	if got := ext.Refusal(t, string(m)); !strings.Contains(got, "more than 256") {
		t.Errorf("got %q", got)
	}
}

// The description searches the code files beside the entry's file, in
// each -J directory and each import, each pattern once and in any case,
// marks no value not literal, and writes the spec back as given. Planted
// breaks: searches adding a pattern twice, which errata refuses; the
// search beside the entry without fold.
func TestTheDescriptionSearchesWhereImportsMayBe(t *testing.T) {
	b := ext.Build(t, specOf("a", opts{jpath: []string{"vendor", "."}, imports: []string{"vendor/*.libsonnet", "lib/k.json"}, tla: []string{}}))
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	d := b.Description
	if d.Label != "jsonnet" || d.NotLiteral {
		t.Fatalf("description %+v", d)
	}
	got, _ := json.Marshal(d.Searches)
	want := `[{"names":[],"patterns":["*.jsonnet","*.libsonnet","*.json"],"fold":true},{"dir":".","names":[],"patterns":["vendor/*.jsonnet","vendor/*.libsonnet","vendor/*.json","*.jsonnet","*.libsonnet","*.json","lib/k.json"],"fold":true}]`
	if string(got) != want {
		t.Fatalf("searches\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(string(b.Spec), `"tla":[]`) {
		t.Fatalf("spec %s, want tla: {} kept", b.Spec)
	}
	b = ext.Build(t, specOf("a", opts{}))
	if strings.Contains(string(b.Spec), "tla") || len(b.Description.Searches) != 1 {
		t.Fatalf("spec %s, searches %+v", b.Spec, b.Description.Searches)
	}
}
