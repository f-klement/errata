package provider

import "testing"

// A path stands apart from a mark where a step leaves it, over at or
// above it, and under below it; Steps cannot place a filter, a negative
// index or no path, and reads $ alone as the whole document. The farthest
// of several marks counts, and a mark that is no pointer is under.
// Planted breaks: [*] taking no token; an index taking any token; the
// pointer's ~1 left escaped; $ left in the path; the last mark's reach
// taken, not the farthest; a bad mark read as apart.
func TestAPathReachesAMark(t *testing.T) {
	journal := []string{"/filter/journal_matches"}
	for _, c := range []struct {
		path  string
		marks []string
		want  PathReach
	}{
		{"filter.journal_matches[*][1]", journal, Under},
		{"filter[*][0]", journal, Under},
		{"filter.journal_matches", journal, Over},
		{"filter", journal, Over},
		{"$", journal, Over},
		{"$.filter.total_failed", journal, Apart},
		{"filter.file_list[*]", journal, Apart},
		{"x[0][1]", []string{"/x/0"}, Under},
		{"x[1][1]", []string{"/x/0"}, Apart},
		{"['a/b'].c", []string{"/a~1b"}, Under},
		{"mode", []string{"/mode", "/filter/journal_matches"}, Over},
		{"mode", []string{"/filter/journal_matches", "/mode"}, Over},
		{"a.b", []string{""}, Under},
		{"a.b", []string{"a"}, Under},
	} {
		steps, ok := Steps(c.path)
		if !ok {
			t.Fatalf("%s: not placed", c.path)
		}
		if got := MarksReach(steps, c.marks); got != c.want {
			t.Errorf("%s against %q: %d, want %d", c.path, c.marks, got, c.want)
		}
	}
	for _, p := range []string{"", "x[-1]", "[?@.mode == '0600'].type"} {
		if _, ok := Steps(p); ok {
			t.Errorf("%q placed, want not", p)
		}
	}
	if tokens, ok := Tokens("/a~1b/c~0"); !ok || len(tokens) != 2 || tokens[0] != "a/b" || tokens[1] != "c~" {
		t.Errorf("Tokens: %q %v", tokens, ok)
	}
}
