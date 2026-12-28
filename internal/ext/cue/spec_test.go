package cue

import (
	"encoding/json"
	"strings"
	"testing"
)

// A spec errata could not evaluate as written is refused, saying what to
// write. Planted break: checkTags taking a tag that starts with a digit,
// which the cue command refuses.
func TestASpecTheKindCannotReadIsRefused(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{`{}`, "path is required"},
		{`{"path": "a..b"}`, "recursive descent"},
		{`{"path": "a", "imports": ["/lib"]}`, `imports: "/lib" is not names joined by /`},
		{`{"path": "a", "imports": ["lib/*"]}`, "holds a *"},
		{`{"path": "a", "imports": ["lib", "lib"]}`, `imports names "lib" twice`},
		{`{"path": "a", "tags": ["1env=x"]}`, `tags: "1env=x" is no -t argument`},
		{`{"path": "a", "tags": ["=x"]}`, `tags: "=x" is no -t argument`},
		{`{"path": "a", "tags": ["a b"]}`, `tags: "a b" is no -t argument`},
		{`{"path": "a", "tags": ["env=x", "env=x"]}`, `tags gives "env=x" twice`},
	} {
		if got := ext.Refusal(t, c.spec); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.spec, got, c.want)
		}
	}
	many := make([]string, maxImports+1)
	for i := range many {
		many[i] = "d" + strings.Repeat("x", i)
	}
	m, _ := json.Marshal(map[string]any{"path": "a", "imports": many})
	if got := ext.Refusal(t, string(m)); !strings.Contains(got, "more than 64") {
		t.Errorf("got %q", got)
	}
	// The cap itself is allowed.
	m, _ = json.Marshal(map[string]any{"path": "a", "imports": many[:maxImports]})
	if b := ext.Build(t, string(m)); b.Error != nil {
		t.Errorf("%d imports: got %q, want the spec built", maxImports, *b.Error)
	}
	tags := make([]string, maxTags+1)
	for i := range tags {
		tags[i] = "t" + strings.Repeat("x", i)
	}
	m, _ = json.Marshal(map[string]any{"path": "a", "tags": tags})
	if got := ext.Refusal(t, string(m)); !strings.Contains(got, "more than 256") {
		t.Errorf("got %q", got)
	}
	m, _ = json.Marshal(map[string]any{"path": "a", "tags": tags[:maxTags]})
	if b := ext.Build(t, string(m)); b.Error != nil {
		t.Errorf("%d tags: got %q, want the spec built", maxTags, *b.Error)
	}
	for _, ok := range []string{`{"path": "a", "tags": ["env=prod", "debug", "$x=a=b", "_z="]}`, `{"path": "a", "imports": [".", "a/b"]}`} {
		if b := ext.Build(t, ok); b.Error != nil {
			t.Errorf("%s: refused: %s", ok, *b.Error)
		}
	}
}

// The description searches the package's directory and each above it for
// the module's files and its CUE files, stopping at the module's root, and
// the same for each directory of imports; only the entry's own search
// names throughModule. It marks no value not literal, and writes the spec
// back as given. Planted breaks: packageSearch without its stop, which
// sent the files of a module above; searches naming throughModule in
// every search.
func TestTheDescriptionSearchesThePackageAndItsImports(t *testing.T) {
	b := ext.Build(t, specOf("a", opts{imports: []string{"m/lib", "."}, tags: []string{}}))
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	d := b.Description
	if d.Label != "cue" || d.NotLiteral {
		t.Fatalf("description %+v", d)
	}
	got, _ := json.Marshal(d.Searches)
	one := `"names":["cue.mod/module.cue","cue.mod/local-module.cue"],"patterns":["*.cue"],"up":true,"stop":["cue.mod"]}`
	own := `"names":["cue.mod/module.cue","cue.mod/local-module.cue","cue.mod/module.cue/errata-walk-reached"],"patterns":["*.cue"],"up":true,"stop":["cue.mod"]}`
	want := `[{` + own + `,{"dir":"m/lib",` + one + `,{"dir":".",` + one + `]`
	if string(got) != want {
		t.Fatalf("searches\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(string(b.Spec), `"tags":[]`) {
		t.Fatalf("spec %s, want tags: [] kept", b.Spec)
	}
	b = ext.Build(t, specOf("a", opts{}))
	if strings.Contains(string(b.Spec), "tags") || len(b.Description.Searches) != 1 {
		t.Fatalf("spec %s, searches %+v", b.Spec, b.Description.Searches)
	}
}
