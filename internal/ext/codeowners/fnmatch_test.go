package codeowners

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// testdata/fnmatch.json is 11000 patterns and strings, each with what
// File.fnmatch?(pattern, string, File::FNM_PATHNAME | File::FNM_DOTMATCH)
// returned in Ruby 3.3.14 (its "ruby" member), whose fnmatch, fnmatch_helper
// and bracket are those of Ruby 3.4, which GitLab runs: 3000 drawn from a wide set
// of pieces (classes, escapes, braces, a [ no ] closes, ß), 5000 from a
// narrow one, and 3000 strings made from their patterns, so 1124 match.
// fnmatch matches each as Ruby does. Planted breaks, each failing cases:
// bracket ignoring ^ for not; member comparing a range's ends alone;
// fnmatch never retrying a **/ from a further name; ordinary ignoring
// escapes; failed never retrying a *.
func TestFnmatchMatchesAsRubyDoes(t *testing.T) {
	data, err := os.ReadFile("testdata/fnmatch.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases [][3]any `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var wrong []string
	for _, c := range doc.Cases {
		p, s, want := c[0].(string), c[1].(string), c[2].(bool)
		m := &matcher{budget: 1 << 20}
		if got := m.fnmatch(p, s); got != want {
			wrong = append(wrong, p+" "+s)
		}
	}
	if len(doc.Cases) != 11000 || len(wrong) > 0 {
		t.Fatalf("%d cases, %d wrong, the first: %q", len(doc.Cases), len(wrong), wrong[:min(len(wrong), 10)])
	}
}

// The patterns GitLab's normalize_pattern writes match as GitLab's
// documentation says (doc/user/project/codeowners/reference.md, "Path
// matching"): /**/ matches any run of directories, none too; a trailing
// /** matches one level only ("A trailing /** behaves like *"); a
// directory's /**/* matches the directory's own path with its /, which
// Gitlab::CodeOwners.for_blob passes for a tree. A bracket range holds
// both its ends and all between, as Ruby's File.fnmatch documentation
// shows with [a-z]. Planted break: a range that took only its ends.
func TestFnmatchReadsGitLabsPatterns(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{
		{"/**/README.md", "/README.md", true},
		{"/**/README.md", "/app/lib/README.md", true},
		{"/**/internal/README.md", "/docs/api/internal/README.md", true},
		{"/docs/**", "/docs/index.md", true},
		{"/docs/**", "/docs/api/index.md", false},
		{"/docs/**/*", "/docs/api/index.md", true},
		{"/docs/*/README.md", "/docs/api/README.md", true},
		{"/docs/*/README.md", "/docs/README.md", false},
		{"/docs/**/*", "/docs/", true},
		{"/docs/**/*", "/docs", false},
		{"/docs", "/docs/a.md", false},
		{"/**/*.md", "/.gitlab/x.md", true},
		{"/**/*.MD", "/x.md", false},
		{"/**/{a,b}", "/a", false},
		{"/**/{a,b}", "/{a,b}", true},
		{"/v[1-3]", "/v1", true},
		{"/v[1-3]", "/v2", true},
		{"/v[1-3]", "/v3", true},
		{"/v[1-3]", "/v4", false},
	} {
		m := &matcher{budget: 1 << 20}
		if got := m.fnmatch(c.p, c.s); got != c.want {
			t.Errorf("fnmatch(%q, %q) = %v, want %v", c.p, c.s, got, c.want)
		}
	}
}

// A match stops once its budget is spent, and reports it spent; a match
// within its budget reports nothing. Planted break: spend never failing,
// which finished the match unspent.
func TestFnmatchStopsAtItsBudget(t *testing.T) {
	p := strings.Repeat("*a", 20) + "b"
	s := strings.Repeat("a", 200)
	m := &matcher{budget: 100}
	if m.fnmatch(p, s) || !m.spent() {
		t.Fatalf("budget left %d, want spent", m.budget)
	}
	if m.budget != -1 {
		t.Fatalf("budget left %d, want -1: the match went on past its budget", m.budget)
	}
	m = &matcher{budget: 1 << 20}
	if !m.fnmatch("/**/x", "/a/b/x") || m.spent() {
		t.Fatalf("budget left %d", m.budget)
	}
}
