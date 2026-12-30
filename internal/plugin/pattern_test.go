package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// msbuildSearch is an entry of the fake for the project src/App/App.csproj
// whose search matches what MSBuild imports by the project's name: its
// .user file beside it, and the .props and .targets of its obj directory,
// in any case when fold is set.
func msbuildSearch(fold bool) string {
	tags := `"patterns": "{file}.user,obj/{file}.*.props,obj/{file}.*.targets"`
	if fold {
		tags += `, "fold": "1"`
	}
	return `{"file": "src/App/App.csproj", "word": "w", "mode": "search", "tags": {` + tags + `}}`
}

// foldsCase skips a test whose files differ in case alone on a file system
// that ignores case, which holds one of them.
func foldsCase(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "a", "")
	if _, err := os.Stat(filepath.Join(dir, "A")); err == nil {
		t.Skip("the file system ignores case")
	}
}

// A search's patterns send what a tool takes by names made from the
// entry's file, every such file the directory holds and no other: the
// project's .user file in any case, and each .props or .targets in obj
// under any case of obj, directly in it, whose name is the project's, a
// dot, anything and the extension, in any case. Each pattern's files come
// after the entry's own, pattern by pattern, sorted by their bytes. A file
// of another project, one below obj's own directories and one whose name
// only starts like a match are not sent. Planted breaks: no pattern
// searched; the token left unexpanded; fold ignored on the entry's name;
// matches taking the first part alone (no suffix check).
func TestPatternsSendEachFileMadeFromTheEntrysName(t *testing.T) {
	foldsCase(t)
	root := newRepo(t, map[string]string{
		"src/App/App.csproj":                        "p\n",
		"src/App/App.csproj.user":                   "u\n",
		"src/App/app.CSPROJ.USER":                   "U\n",
		"src/App/Other.csproj.user":                 "",
		"src/App/obj/App.csproj.nuget.g.props":      "n\n",
		"src/App/obj/App.csproj.nuget.g.props.bak":  "",
		"src/App/obj/Other.csproj.nuget.g.props":    "",
		"src/App/obj/sub/App.csproj.x.props":        "",
		"src/App/OBJ/APP.CSPROJ.x.TARGETS":          "T\n",
		"src/App/App.csproj.user.d/App.csproj.user": "",
	}, "searcher")
	got := sent(t, root, msbuildSearch(true))
	want := []string{
		"src/App/App.csproj=p\n",
		"src/App/App.csproj.user=u\n",
		"src/App/app.CSPROJ.USER=U\n",
		"src/App/obj/App.csproj.nuget.g.props=n\n",
		"src/App/OBJ/APP.CSPROJ.x.TARGETS=T\n",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q,\nwant %q", got, want)
	}
	if got, want := sent(t, root, msbuildSearch(false)), want[:2]; !slices.Equal(got, append(want, "src/App/obj/App.csproj.nuget.g.props=n\n")) {
		t.Errorf("with no fold: sent %q", got)
	}
}

// A * takes any run of bytes, none too, and the parts between stars match
// in order, each at most once; under fold a name matches in any case, the
// Kelvin sign as a k, as strings.EqualFold takes it, and a byte that is no
// UTF-8 only itself. Under fold a name also matches as macOS keys it:
// in NFC or NFD alike; folded fully (ß as ss, ﬁ as fi, İ as i and a dot
// above, ᾳ as αι); decomposed before it folds, so a capital Ϊ and an
// acute, which NFC leaves as two, match ΐ; with HFS+'s ignored code
// points dropped and its Georgian capitals lowered. It still matches
// where its bytes do: an a and a combining ring that a * splits are one
// character to macOS. Planted breaks: the middle parts left unchecked;
// the last part matched against the whole name, which let it overlap the
// first; leastFold taking r itself; NFC in the key for NFD; the key left
// unnormalised; simple folding in the key for full; an ignored code point
// kept; a Georgian capital left as it is; a name that is no UTF-8 keyed
// by NFD and the fold; the match of parts alone dropped under fold.
func TestAPatternMatchesAsAToolsWildcard(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		fold, want    bool
	}{
		{"a", "a", false, true},
		{"a", "A", false, false},
		{"a", "A", true, true},
		{"a*", "a", false, true},
		{"*a", "ba", false, true},
		{"a*b*c", "abc", false, true},
		{"a*b*c", "axbyc", false, true},
		{"a*b*c", "acb", false, false},
		{"a*b*c", "ac", false, false},
		{"a*a", "a", false, false},
		{"a*a", "aa", false, true},
		{"ab*bc", "abc", false, false},
		{"x.*.props", "x..props", false, true},
		{"k*", "K", true, true},
		{"K\xff", "k\xff", true, true},
		{"K\xff", "k\xfe", true, false},
		{"\u00c4pp", "A\u0308pp", true, true},
		{"A\u0308pp", "\u00e4PP", true, true},
		{"\u00c4pp", "A\u0308pp", false, false},
		{"a*", "a\u030a", true, true},
		{"Stra\u00dfe.csproj.user", "STRASSE.csproj.user", true, true},
		{"\ufb01le.csproj.user", "FILE.csproj.user", true, true},
		{"\u0130.csproj.user", "i\u0307.csproj.user", true, true},
		{"\u1fb3.csproj.user", "\u03b1\u03b9.csproj.user", true, true},
		{"\u0390.csproj.user", "\u03aa\u0301.csproj.user", true, true},
		{"Stra\u00dfe", "STRASSE", false, false},
		{"App.csproj.user", "A\u200dpp.csproj.user", true, true},
		{"\u10a0.csproj.user", "\u10d0.csproj.user", true, true},
		{"\u10a0", "\u10d1", true, false},
		{"\u10a0\u00df.csproj.user", "\u2d00SS.csproj.user", true, true},
		{"\u10c5\u00df.csproj.user", "\u2d25SS.csproj.user", true, true},
		{"\u10a0\u00c4.csproj.user", "\u2d00A\u0308.csproj.user", true, true},
		{"\u10c5.csproj.user", "\u10f5.csproj.user", true, true},
		{"\u13a0\u00df.csproj.user", "\uab70ss.csproj.user", true, true},
		{"App.csproj.user", "A\ufeffpp.csproj.user", true, true},
		{"\u04d4.csproj.user", "\u00e6.csproj.user", true, true},
		{"\u04d5.csproj.user", "\u00c6.csproj.user", true, true},
		{"\u04d8.csproj.user", "\u0259.csproj.user", true, true},
		{"\u04d9.csproj.user", "\u018f.csproj.user", true, true},
		{"\u04e0.csproj.user", "\u0292.csproj.user", true, true},
		{"\u04e1.csproj.user", "\u01b7.csproj.user", true, true},
		{"\u04e8.csproj.user", "\u0275.csproj.user", true, true},
		{"\u04e9.csproj.user", "\u019f.csproj.user", true, true},
		{"\u04da.csproj.user", "\u0259\u0308.csproj.user", true, true},
		{"\u04eb.csproj.user", "\u019f\u0308.csproj.user", true, true},
		{"\u04d9.csproj.user", "\u0259.csproj.user", false, false},
	} {
		p := compile(c.pattern, "f", c.fold, false)
		if got := p.matches(p.names[0], c.name); got != c.want {
			t.Errorf("%q against %q, fold %v: %v, want %v", c.pattern, c.name, c.fold, got, c.want)
		}
	}
}

// The token stands for the last name of the entry's file, after the
// pattern is split at its stars, so a * in the file's name matches only
// itself. Planted break: compile writing the token out before the split,
// which matched a*b.csproj.user against axb.csproj.user.
func TestTheTokenIsTheEntrysFileName(t *testing.T) {
	p := compile("{file}.user", "a*b.csproj", false, false)
	if !p.matches(p.names[0], "a*b.csproj.user") || p.matches(p.names[0], "axb.csproj.user") || p.text != "a*b.csproj.user" {
		t.Errorf("%+v", p)
	}
}

// A pattern made from the entry's file does not load on an entry that
// names none, nor on one that names files rather than one file, which is
// told to write an entry per file; one that is not made from it loads on
// such an entry. Planted breaks: patterns writing the token out as "." for
// an entry with no file, which loaded; noFile ignoring files:.
func TestATokenNeedsTheEntrysFile(t *testing.T) {
	root := newRepo(t, map[string]string{"a.csproj": ""}, "searcher")
	for _, raw := range []string{
		`{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "{file}.user"}}`,
		`{"files": ["a.csproj"], "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "{file}.user"}}`,
	} {
		if err := buildOne(t, root, "searcher", raw); err == nil || !strings.Contains(err.Error(), "searches for {file}.user, a name made from the entry's file, and the entry names no") {
			t.Errorf("%s: got %v", raw, err)
		}
	}
	err := buildOne(t, root, "searcher", `{"files": ["a.csproj"], "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "{file}.user"}}`)
	if err == nil || !strings.Contains(err.Error(), "the entry names no single file (a files: entry names many); write one entry with file: per file") {
		t.Errorf("a files: entry: got %v", err)
	}
	if err := buildOne(t, root, "searcher", `{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "*.user"}}`); err != nil {
		t.Errorf("a pattern of no token: %v", err)
	}
}

// Each pattern counts as a path in each directory of its walk, toward
// wire.MaxCandidates, with its token written out, and a pattern whose
// path an entry's file could not be does not load. Planted break: the
// patterns left out of checkPaths, which loaded both.
func TestPatternsCountTowardTheSearchsBound(t *testing.T) {
	root := newRepo(t, nil, "searcher")
	pats := make([]string, 0, 600)
	for i := range 600 {
		pats = append(pats, "n"+itoa(i)+"*")
	}
	raw := `{"word": "w", "mode": "search", "tags": {"dir": "a", "up": "1", "patterns": "` + strings.Join(pats, ",") + `"}}`
	if err := buildOne(t, root, "searcher", raw); err == nil || !strings.Contains(err.Error(), "searches more than 1024 paths") {
		t.Errorf("1200 patterns: got %v", err)
	}
	if err := buildOne(t, root, "searcher", `{"word": "w", "mode": "search", "tags": {"dir": "C:", "patterns": "*"}}`); err == nil || !strings.Contains(err.Error(), "searches a path errata does not read") {
		t.Errorf("a drive: got %v", err)
	}
}

// The files patterns match are bounded, 10000 of them, and so are the
// entries their listings read, each refused rather than cut short. The
// bound is lowered to two here, where two matches pass and a third is
// refused, as 10000 pass and the 10001st is. Planted breaks: the match
// count dropped; readSet giving the listings no bound; the count refusing
// at the bound itself (>=).
func TestPatternsAreBounded(t *testing.T) {
	root := newRepo(t, map[string]string{"a.x": "", "b.x": "", "c.y": ""}, "searcher")
	raw := `{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "*.x"}}`
	defer func(m, l int) { maxMatches, maxListed = m, l }(maxMatches, maxListed)
	maxMatches = 2
	if _, err := extractOne(t, root, "searcher", raw); err != nil {
		t.Errorf("two matches at a bound of two: %v", err)
	}
	if _, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "*.x,*.y"}}`); err == nil || !strings.Contains(err.Error(), "searches for patterns that match more than 2 files") {
		t.Errorf("three matches over a bound of two: %v", err)
	}
	maxMatches, maxListed = 2, 3
	if _, err := extractOne(t, root, "searcher", raw); err == nil || !strings.Contains(err.Error(), "list .: the directories listed hold more than") {
		t.Errorf("a listing over its bound: %v", err)
	}
}

// A matched path errata cannot read refuses the entry, as a searched one
// does: a link out of the repository, a directory, a name with a control
// character, an obj that links out, and a link that leads nowhere, on
// which MSBuild fails when a wildcard import matches it. A file where a
// pattern needs a directory is passed over, and so is a name in another
// case with no fold. Planted breaks: CheckSource dropped from matched,
// which sent the control character; matchIn passing over every error,
// which sent the rest; matched passing over a name that leads nowhere.
func TestAMatchErrataCannotReadIsRefused(t *testing.T) {
	foldsCase(t)
	for name, want := range map[string]string{
		"out.user":     "read p/out.user: a symlink leads outside the repository",
		"dir.user/":    "read p/dir.user: is a directory",
		"c\x01.user":   "holds a control character",
		"obj/":         "list p/obj: a symlink leads outside the repository",
		"dangle.user":  "searches for *.user, which matches p/dangle.user, a name that leads nowhere",
		"OBJ/a.props":  "",
		"obj":          "",
		"keep.user.no": "",
	} {
		root := newRepo(t, map[string]string{"p/a.csproj": "", "p/keep.user": "k\n"}, "searcher")
		at := filepath.Join(root, "p", strings.TrimSuffix(name, "/"))
		switch name {
		case "out.user", "obj/":
			if err := os.Symlink(t.TempDir(), at); err != nil {
				t.Fatal(err)
			}
		case "dangle.user":
			if err := os.Symlink("nowhere", at); err != nil {
				t.Fatal(err)
			}
		case "dir.user/":
			mkdir(t, at)
		default:
			writeFile(t, filepath.Join(root, "p"), name, "")
		}
		vals, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "tags": {"dir": "p", "patterns": "*.user,obj/*.props"}}`)
		switch {
		case want == "" && (err != nil || !slices.Equal(texts(vals), []string{"p/keep.user=k\n"})):
			t.Errorf("%q: sent %q, %v; want keep.user alone", name, texts(vals), err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: sent %q, %v; want %q", name, texts(vals), err, want)
		}
	}
}

// A search that only matches patterns needs no name, and a search's
// patterns are wire's to check: the fake's own reply passes.
func TestASearchOfPatternsAloneIsChecked(t *testing.T) {
	s := wire.Search{Names: []string{}, Patterns: []string{"{file}.user"}, Fold: true}
	if err := (wire.Description{Searches: []wire.Search{s}}).CheckSearches(wire.Protocol3); err != nil {
		t.Fatal(err)
	}
}

// Under fold an entry's file written in NFC matches a file whose name is
// in NFD, as a file system that ignores normalisation opens it: MSBuild on
// macOS reads the .user file of Äpp.csproj under either spelling. Planted
// break: the key left unnormalised, so the pattern's NFC part and the
// name's NFD spelling never meet.
func TestFoldIgnoresNormalisation(t *testing.T) {
	root := newRepo(t, map[string]string{"\u00c4pp.csproj": "p\n", "A\u0308pp.csproj.user": "u\n"}, "searcher")
	got := sent(t, root, `{"file": "\u00c4pp.csproj", "word": "w", "mode": "search", "tags": {"patterns": "{file}.user", "fold": "1"}}`)
	if want := []string{"\u00c4pp.csproj=p\n", "A\u0308pp.csproj.user=u\n"}; !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}
