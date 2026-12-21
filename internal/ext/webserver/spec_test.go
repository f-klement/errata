package webserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A spec errata cannot read is refused at load with what to write
// instead. serve refuses a search pattern with a * before its last name
// too, naming the search; the plugin names the entry of includes and
// what to write. Planted break: includePath taking a * before the last
// name, which left serve's wording alone.
func TestSpecRefuses(t *testing.T) {
	for _, c := range []struct{ spec, err string }{
		{`{"path":"a"}`, "format is required"},
		{`{"format":"apache","path":"a"}`, `format is "apache", none of nginx, caddy and haproxy`},
		{`{"format":"nginx"}`, "path is required"},
		{`{"format":"haproxy","path":"a","includes":["x"]}`, "an haproxy entry takes no includes and no mounts"},
		{`{"format":"nginx","path":"a","includes":["a/*/b.conf"]}`, `includes: "a/*/b.conf" holds a * before its last name; write a path`},
		{`{"format":"nginx","path":"a","includes":["a/?.conf"]}`, `holds "?"`},
		{`{"format":"nginx","path":"a","includes":["../a.conf"]}`, "is not names joined by /"},
		{`{"format":"nginx","path":"a","includes":["a","a"]}`, `includes names "a" twice`},
		{`{"format":"nginx","path":"a","mounts":[{"key":"etc/nginx","value":"x"}]}`, `"etc/nginx" is no absolute directory`},
		{`{"format":"nginx","path":"a","mounts":[{"key":"/etc/nginx/","value":"x"}]}`, "is no absolute directory written clean"},
		{`{"format":"nginx","path":"a","mounts":[{"key":"/etc","value":"../x"}]}`, "which is no directory of the repository"},
		{`{"format":"nginx","path":"a","mounts":[{"key":"/etc","value":"x"},{"key":"/etc","value":"y"}]}`, `mounts names "/etc" twice`},
	} {
		if got := ext.Refusal(t, c.spec); !strings.Contains(got, c.err) {
			t.Errorf("%s: got %q, want it to hold %q", c.spec, got, c.err)
		}
	}
}

// A spec is written out as read, and its includes become one search from
// the top: plain names as names, a * as a pattern; an entry without
// includes searches nothing. Planted break: searches putting a pattern
// among the names, which errata refuses.
func TestSpecWrittenAndSearches(t *testing.T) {
	b := ext.Build(t, specOf("nginx", "http.server.listen", []string{"mime.types", "conf.d/*.conf"}, "/etc/nginx", "deploy"))
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	var got map[string]any
	if err := json.Unmarshal(b.Spec, &got); err != nil {
		t.Fatal(err)
	}
	if got["format"] != "nginx" || got["path"] != "http.server.listen" {
		t.Fatalf("written spec %s", b.Spec)
	}
	s := b.Description.Searches
	if len(s) != 1 || *s[0].Dir != "." || strings.Join(s[0].Names, ",") != "mime.types" || strings.Join(s[0].Patterns, ",") != "conf.d/*.conf" {
		t.Fatalf("searches %s", accepttestJSON(s))
	}
	if b.Description.Label != "webserver, nginx" || !b.Description.NotLiteral {
		t.Fatalf("description %s", accepttestJSON(b.Description))
	}
	if b = ext.Build(t, specOf("caddy", "site.root", nil)); b.Error != nil || len(b.Description.Searches) != 0 {
		t.Fatalf("build without includes %s", accepttestJSON(b))
	}
}

// accepttestJSON is v as JSON, for a message.
func accepttestJSON(v any) string {
	out, _ := json.Marshal(v)
	return string(out)
}

// The path grammar reads each form, and refuses what it does not read
// naming the column. Planted break: index taking a leading 0.
func TestPathGrammar(t *testing.T) {
	for _, c := range []struct {
		path string
		want selector
	}{
		{"a", selector{steps: []step{{name: "a"}}}},
		{"http.server[?@.server_name == 'x'].listen[0]", selector{steps: []step{{name: "http"}, {name: "server", filters: []filter{{"server_name", "x"}}}, {name: "listen"}}, pick: pick{set: true}}},
		{"backend('api').timeout( 'connect' , \"x\" )[-1]", selector{steps: []step{{name: "backend", args: []string{"api"}}, {name: "timeout", args: []string{"connect", "x"}}}, pick: pick{set: true, index: -1}}},
		{"['tune.ssl']['a\\'b'].*[*]", selector{steps: []step{{name: "tune.ssl"}, {name: "a'b"}, {all: true}}, pick: pick{set: true, all: true}}},
		{"s[ ?@['x y'] == \"v\" ][?@.b=='c']", selector{steps: []step{{name: "s", filters: []filter{{"x y", "v"}, {"b", "c"}}}}}},
		{"a[123456789]", selector{steps: []step{{name: "a"}}, pick: pick{set: true, index: 123456789}}},
		{"a[-9]", selector{steps: []step{{name: "a"}}, pick: pick{set: true, index: -9}}},
	} {
		got, err := parsePath(c.path)
		if err != nil || accepttestJSON(stepsOf(got)) != accepttestJSON(stepsOf(c.want)) || got.pick != c.want.pick {
			t.Errorf("%s: got %+v, %v; want %+v", c.path, got, err, c.want)
		}
	}
	for _, c := range []struct{ path, err string }{
		{"", "column 1: the path is empty"},
		{"a..b", "column 3: recursive descent (..) is not supported"},
		{"a[01]", "column 5: the index \"01\" is no index"},
		{"a[-0]", "-0 is no index"},
		{"a[0].b", "column 5: [n] and [*] pick the arguments"},
		{"a[?@.b != 'c']", "a filter compares with =="},
		{"a('x'", "quoted strings with , between them"},
		{"a['x]", "has no closing '"},
		{"a['\\x']", "escapes \\ or ' and nothing else"},
		{"1a", "a step starts with a letter or _"},
		{"a b", "cannot follow a step"},
		{"a\tb", "column 2 holds the control character"},
		{"\tb", "column 1 holds the control character"},
		{"a\xffb", "byte 2 is not UTF-8"},
		{"a[", "[ after a step takes"},
		{"a.", "a step starts with a letter or _"},
		{"a[1234567890]", "the index \"1234567890\" is no index"},
		{"a[?b == 'c']", "a filter reads [?@.name == 'value']"},
		{strings.Repeat("a.", 64) + "a", "more than 64 steps"},
	} {
		if _, err := parsePath(c.path); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q: got %v, want it to hold %q", c.path, err, c.err)
		}
	}
}

// stepsOf is the steps of s with empty lists made nil, to compare.
func stepsOf(s selector) []step {
	out := make([]step, 0, len(s.steps))
	for _, st := range s.steps {
		if len(st.args) == 0 {
			st.args = nil
		}
		if len(st.filters) == 0 {
			st.filters = nil
		}
		out = append(out, st)
	}
	return out
}

// An extract request with no file is refused with what to name. Planted
// break: extract reading an empty request as no value.
func TestExtractWithoutAFile(t *testing.T) {
	b := ext.Build(t, specOf("nginx", "a", nil))
	got := cells(ext.ExtractBuilt(t, b, []wire.File{}...))
	wantContains(t, got, "error: errata sent no file")
}
