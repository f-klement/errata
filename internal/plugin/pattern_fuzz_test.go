package plugin

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// patternRegexp is p, a pattern wire takes in protocol 8, as a regular
// expression over a path relative to the search's directory, written
// apart from compile: each * a run of bytes with no /, a name ** any run
// of names, none too, with the / after it, and ** last any run of names
// and the last name. file stands for wire.FileToken, every byte of it
// literal.
func patternRegexp(p, file string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`^`)
	names := strings.Split(p, "/")
	for i, n := range names {
		if n == wire.Recursive {
			b.WriteString(`(?:[^/]+/)*`)
			if i == len(names)-1 {
				b.WriteString(`[^/]+`)
			}
			continue
		}
		parts := strings.Split(n, "*")
		for j, part := range parts {
			parts[j] = regexp.QuoteMeta(strings.ReplaceAll(part, wire.FileToken, file))
		}
		b.WriteString(strings.Join(parts, `[^/]*`))
		if i < len(names)-1 {
			b.WriteString(`/`)
		}
	}
	b.WriteString(`$`)
	return regexp.MustCompile(b.String())
}

// matchesPath, which decides each file a deep pattern's walk sends,
// agrees with the pattern as a regular expression for any pattern wire
// takes in protocol 8 and any path, and fold never matches less than no
// fold: a path that matches as written matches folded too. A pattern of
// protocol 7 is never deep. Planted breaks: matchesPath taking a deep
// path with as many names as the pattern alone; the names between the
// head and the last left out of the count, which took a path shorter than
// the head; compile's * for a last **, which left ** last matching
// nothing.
func FuzzAPatternMatchesAsARegexp(f *testing.F) {
	for _, seed := range [][2]string{
		{"group_vars/**", "group_vars/web/a.yml"},
		{"group_vars/**", "group_vars"},
		{"**", "a"},
		{"**/*.yml", "a/b/c.yml"},
		{"**/*.yml", "c.yml"},
		{"t/**/{file}.*", "t/x/F.x.y"},
		{"a*b/**/c", "ab/c"},
		{"obj/{file}.*.props", "obj/F.x.n.props"},
		{"a/**", "a/b/c/d"},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, p, rel string) {
		if !utf8.ValidString(p) || !utf8.ValidString(rel) || wire.CheckPath(rel) != nil {
			return
		}
		search := wire.Search{Names: []string{}, Patterns: []string{p}}
		if (wire.Description{Searches: []wire.Search{search}}).CheckSearches(wire.Protocol8) != nil {
			return
		}
		const file = "F.x"
		plain := compile(p, file, false, true)
		want := patternRegexp(p, file).MatchString(rel)
		if got := plain.matchesPath(rel); got != want {
			t.Fatalf("pattern %q, path %q: matchesPath %v, the regexp %v", p, rel, got, want)
		}
		if want && !compile(p, file, true, true).matchesPath(rel) {
			t.Fatalf("pattern %q, path %q: matches as written and not folded", p, rel)
		}
		if compile(p, file, false, false).deep {
			t.Fatalf("pattern %q is deep below protocol 8", p)
		}
	})
}
