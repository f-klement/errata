package codeowners

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A pattern and whether it matches src/a.go on GitHub and on GitLab, each
// as its row of TestGitHubReadsTheDocumentationsExample or
// TestGitLabPatterns reads such a pattern; a / inside anchors on GitHub,
// and on GitLab only a leading / does.
type drawnPattern struct {
	pattern        string
	github, gitlab bool
}

var drawnPatterns = []drawnPattern{
	{"*", true, true}, {"*.go", true, true}, {"*.c", false, false}, {"src/", true, true},
	{"/src/*.go", true, true}, {"docs/", false, false}, {"**/a.go", true, true}, {"/a.go", false, false},
	{"src/a.go", true, true}, {"src/*", true, true}, {"/src", true, false}, {"a.go", true, true},
}

// drawnOwners are owners each forge reads alike.
var drawnOwners = []string{"@u1", "@u2", "@team/x", "e@x.io"}

// Every value lies inside its file, on the line of the last rule that
// matches the path, its owners in order, whatever comments, blank lines
// and blanks stand around the rules; a path no rule matches has no value.
// Planted break: github taking the first matching rule.
func TestPropertyGitHubTheLastMatchingRuleWins(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		lines := rapid.IntRange(1, 10).Draw(t, "lines")
		for n := 1; n <= lines; n++ {
			if rapid.IntRange(0, 4).Draw(t, "filler") == 0 {
				b.WriteString(rapid.SampledFrom([]string{"", "# @u3", "  \t", "\t# x"}).Draw(t, "comment") + "\n")
				continue
			}
			p := rapid.SampledFrom(drawnPatterns).Draw(t, "pattern")
			owners := drawOwners(t)
			b.WriteString(blanks(t) + p.pattern + ownerText(t, owners) + blanks(t) + "\n")
			if p.github {
				want = ownerCells(n, owners, "", false)
			}
		}
		got := cells(ext.Extract(t, specOf("github", "src/a.go"), accepttest.File("CODEOWNERS", b.String())))
		if len(want) == 0 {
			want = []string{"no value: "}
		}
		if !sameOrPrefix(got, want) {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// On GitLab each section gives the path the owners of its last matching
// entry, or its header's default owners when the entry names none, the
// sections in the order their first header stands, the default section
// first, and [A] and [a] one section. Planted break: match taking the
// first matching entry of a section.
func TestPropertyGitLabEachSectionsLastMatchWins(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		order := []string{"codeowners"}
		best := map[string][]string{}
		cur, curLine, defaults := "codeowners", 0, []string(nil)
		lines := rapid.IntRange(1, 12).Draw(t, "lines")
		for n := 1; n <= lines; n++ {
			switch rapid.IntRange(0, 5).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"", "# @u3", "  \t"}).Draw(t, "comment") + "\n")
				continue
			case 1:
				name := rapid.SampledFrom([]string{"A", "B"}).Draw(t, "section")
				defaults = drawOwners(t)
				written := name
				if contains(order, name) && rapid.Bool().Draw(t, "lower") {
					written = strings.ToLower(name)
				}
				b.WriteString(rapid.SampledFrom([]string{"", "^"}).Draw(t, "optional") + "[" + written + "]" + rapid.SampledFrom([]string{"", "[2]"}).Draw(t, "approvals") + ownerText(t, defaults) + "\n")
				if !contains(order, name) {
					order = append(order, name)
				}
				cur, curLine = name, n
				continue
			}
			p := rapid.SampledFrom(drawnPatterns).Draw(t, "pattern")
			owners := drawOwners(t)
			b.WriteString(blanks(t) + p.pattern + ownerText(t, owners) + blanks(t) + "\n")
			if !p.gitlab {
				continue
			}
			key := cur
			if key == "codeowners" {
				key = ""
			}
			best[cur] = ownerCells(n, owners, key, true)
			if len(owners) == 0 {
				best[cur] = ownerCells(curLine, defaults, key, true)
			}
		}
		var want []string
		for _, name := range order {
			want = append(want, best[name]...)
		}
		if len(want) == 0 {
			want = []string{"no value: "}
		}
		got := cells(ext.Extract(t, specOf("gitlab", "src/a.go"), accepttest.File("CODEOWNERS", b.String())))
		if !sameOrPrefix(got, want) {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawOwners draws up to three owners, each once.
func drawOwners(t *rapid.T) []string {
	var out []string
	for range rapid.IntRange(0, 3).Draw(t, "owners") {
		if o := rapid.SampledFrom(drawnOwners).Draw(t, "owner"); !contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

// ownerText is owners as a line writes them, each after blanks.
func ownerText(t *rapid.T, owners []string) string {
	var b strings.Builder
	for _, o := range owners {
		b.WriteString(rapid.SampledFrom([]string{" ", "\t", "  "}).Draw(t, "sep") + o)
	}
	return b.String()
}

// blanks are blanks at an end of a line.
func blanks(t *rapid.T) string { return rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "blanks") }

// ownerCells are the cells of owners on line n of CODEOWNERS, in key's
// section: in the file's order on GitHub, and on GitLab its names, then
// its addresses, as ReferenceExtractor orders them.
func ownerCells(n int, owners []string, key string, onGitLab bool) []string {
	ordered := owners
	if onGitLab {
		var names, emails []string
		for _, o := range owners {
			if strings.HasPrefix(o, "@") {
				names = append(names, o)
			} else {
				emails = append(emails, o)
			}
		}
		ordered = append(append([]string{}, names...), emails...)
	}
	var out []string
	for _, o := range ordered {
		c := "CODEOWNERS:" + strconv.Itoa(n) + "=" + o
		if key != "" {
			c += " [" + key + "]"
		}
		out = append(out, c)
	}
	return out
}

// contains reports whether ss holds s.
func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// sameOrPrefix reports whether got is want, or the one no value whose
// reason starts with want's.
func sameOrPrefix(got, want []string) bool {
	if len(want) == 1 && want[0] == "no value: " {
		return len(got) == 1 && strings.HasPrefix(got[0], "no value: ")
	}
	return strings.Join(got, "\n") == strings.Join(want, "\n")
}
