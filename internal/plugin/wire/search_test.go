package wire

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A description's searches decode strictly: each with its names, no
// member it does not define, none in another case, and dir and up
// optional, and so is stop. Planted breaks: Search decoded without
// strict, which took an unknown member and Up; names not required.
func TestASearchDecodesStrictly(t *testing.T) {
	const head = `{"label": "l", "not_literal": false, "shape": "flat", "fields": [], "reads": [], "searches": [`
	for raw, ok := range map[string]bool{
		`{"names": ["ruff.toml"]}`:                         true,
		`{"dir": "a", "names": ["ruff.toml"], "up": true}`: true,
		`{"names": ["a"], "up": true, "stop": [".git"]}`:   true,
		`{"names": ["a"], "stop": null}`:                   false,
		`{"names": ["a"], "Stop": [".git"]}`:               false,
		`{"dir": "a"}`:                                     false,
		`{"names": ["a"], "Up": true}`:                     false,
		`{"names": ["a"], "walk": true}`:                   false,
		`{"names": ["a"], "names": ["b"]}`:                 false,
		`{"names": ["a"], "dir": null}`:                    false,
		`{"names": "a"}`:                                   false,
	} {
		var d Description
		if err := Decode([]byte(head+raw+`]}`), &d); (err == nil) != ok {
			t.Errorf("%s: got %v, want ok %v", raw, err, ok)
		}
	}
	var d Description
	if err := Decode([]byte(head+`{"dir": "a", "names": ["x"], "up": true, "stop": [".git", ".hg"]}]}`), &d); err != nil || *d.Searches[0].Dir != "a" || !d.Searches[0].Up || len(d.Searches[0].Stop) != 2 {
		t.Fatalf("a search: %+v, %v", d.Searches, err)
	}
}

// CheckSearches refuses searches before protocol 3, even an empty list,
// and in protocol 3 a search with no name, a name twice, a dir or a name
// that is no path of names joined by /, a stop name twice or no such
// path, and more than MaxCandidates names and stop names together; exactly
// MaxCandidates pass. A description with no searches passes in any
// version. Planted breaks: the protocol check dropped; the twice check
// dropped; dir checked without CheckPath; the total bound dropped; the
// bound at MaxCandidates itself (total >= MaxCandidates), which refused
// 1024 names; stop not checked; stop left out of the total.
func TestCheckSearches(t *testing.T) {
	dot, a, empty, up, abs := ".", "a/b", "", "../a", "/a"
	many := make([]string, MaxCandidates+1)
	for i := range many {
		many[i] = "n" + strconv.Itoa(i)
	}
	for _, c := range []struct {
		protocol int
		searches []Search
		want     string
	}{
		{1, nil, ""},
		{3, nil, ""},
		{3, []Search{}, ""},
		{3, []Search{{Dir: &dot, Names: []string{"ruff.toml"}, Up: true}, {Dir: &a, Names: []string{".config/x.toml"}}}, ""},
		{2, []Search{}, "protocol 2 has no member searches"},
		{1, []Search{{Names: []string{"a"}}}, "protocol 1 has no member searches"},
		{3, []Search{{Names: []string{}}}, "names no file"},
		{3, []Search{{Names: []string{"a", "a"}}}, `names "a" twice`},
		{3, []Search{{Dir: &empty, Names: []string{"a"}}}, "its dir"},
		{3, []Search{{Dir: &up, Names: []string{"a"}}}, "its dir"},
		{3, []Search{{Dir: &abs, Names: []string{"a"}}}, "its dir"},
		{3, []Search{{Names: []string{"../a"}}}, "not names joined by /"},
		{3, []Search{{Names: []string{"a/./b"}}}, "not names joined by /"},
		{3, []Search{{Names: []string{`a\b`}}}, "a control character"},
		{3, []Search{{Names: many[:MaxCandidates]}, {Names: many[MaxCandidates:]}}, "more than 1024"},
		{3, []Search{{Names: many[:MaxCandidates-1]}, {Names: many[MaxCandidates-1 : MaxCandidates]}}, ""},
		{3, []Search{{Names: many[:MaxCandidates-1], Stop: many[MaxCandidates-1:]}}, "more than 1024"},
		{3, []Search{{Names: []string{"a"}, Up: true, Stop: []string{".git", ".hg"}}}, ""},
		{3, []Search{{Names: []string{"a"}, Stop: []string{".git", ".git"}}}, `its stop: it names ".git" twice`},
		{3, []Search{{Names: []string{"a"}, Stop: []string{"../.git"}}}, "its stop: the path"},
	} {
		err := Description{Searches: c.searches}.CheckSearches(c.protocol)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("protocol %d, %+v: got %v, want %q", c.protocol, c.searches, err, c.want)
		}
	}
}

// The describe reply of protocols 3, 4, 6, 7 and 8 is protocol 2's, and
// errata offers 1 to 8. Planted breaks: versionMembers without the case of
// protocol 3, of protocol 4, of protocol 6, of protocol 7 or of protocol
// 8, which refused the reply.
func TestProtocol3DescribesAsProtocol2(t *testing.T) {
	for _, raw := range []string{
		`{"protocol": 3, "name": "py", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": []}`,
		`{"protocol": 4, "name": "py", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": []}`,
		`{"protocol": 6, "name": "py", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": []}`,
		`{"protocol": 7, "name": "py", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": []}`,
		`{"protocol": 8, "name": "py", "version": "0.1.0", "operations": ["extract"], "where": "files", "fields": []}`,
	} {
		var d DescribeReply
		if err := Decode([]byte(raw), &d); err != nil || d.Check() != nil || !d.Provides(OpExtract) || d.Provides(OpRead) {
			t.Fatalf("%s: %+v, %v", raw, d, err)
		}
	}
	if !slices.Equal(Protocols, []int{Protocol, Protocol2, Protocol3, Protocol4, Protocol5, Protocol6, Protocol7, Protocol8}) {
		t.Fatalf("Protocols is %v", Protocols)
	}
}

// CheckPath takes a path of exactly MaxPath bytes and refuses one a byte
// longer. Planted break: the bound at MaxPath itself (len(path) >=
// MaxPath), which refused the longest path the protocol allows.
func TestCheckPathBoundsTheLength(t *testing.T) {
	longest := strings.Repeat("a/", MaxPath/2-1) + "ab"
	if len(longest) != MaxPath {
		t.Fatalf("the path is %d bytes", len(longest))
	}
	if err := CheckPath(longest); err != nil {
		t.Errorf("a path of %d bytes: %v", MaxPath, err)
	}
	if err := CheckPath(longest + "c"); err == nil || !strings.Contains(err.Error(), "longer than 4096") {
		t.Errorf("a path of %d bytes: %v", MaxPath+1, err)
	}
}

// CheckLabel refuses an empty label and one holding a C0 or C1 control,
// a direction control or a line or paragraph separator, naming the label,
// and takes text outside ASCII. Planted breaks: the empty label taken;
// the runes checked by unicode.IsControl alone.
func TestCheckLabelRefusesWhatATerminalActsOn(t *testing.T) {
	for _, label := range []string{"", "a\nb", "\u0085", "x\u202e", "\u2028"} {
		want := "the label " + strconv.Quote(label) + " is empty or holds a control character, a direction control or a line or paragraph separator"
		if err := CheckLabel(label); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %s", label, err, want)
		}
	}
	for _, label := range []string{"a", "é", "\u00a0", `a\nb`} {
		if err := CheckLabel(label); err != nil {
			t.Errorf("%q: %v", label, err)
		}
	}
}

// A search's patterns and fold decode as optional members, and in
// protocol 3 a search may name patterns alone. CheckSearches refuses a
// pattern twice, a pattern with a * before its last name, a pattern that
// is no path, fold on a search with no pattern, and patterns past
// MaxCandidates with the names and stop names. Planted breaks: the
// patterns left out of the total; the star check dropped; fold allowed
// with no pattern; patterns not checked by checkNames; a search of no
// name refused though it holds patterns.
func TestCheckSearchesTakesPatterns(t *testing.T) {
	var d Description
	raw := `{"label": "l", "not_literal": false, "shape": "flat", "fields": [], "reads": [], "searches": [{"names": [], "patterns": ["obj/{file}.*.props"], "fold": true}]}`
	if err := Decode([]byte(raw), &d); err != nil || !d.Searches[0].Fold || d.Searches[0].Patterns[0] != "obj/{file}.*.props" {
		t.Fatalf("%+v, %v", d.Searches, err)
	}
	many := make([]string, MaxCandidates)
	for i := range many {
		many[i] = "n" + strconv.Itoa(i)
	}
	for _, c := range []struct {
		search Search
		want   string
	}{
		{Search{Names: []string{}, Patterns: []string{"{file}.user", "obj/{file}.*.props", "*"}, Fold: true}, ""},
		{Search{Names: []string{}}, "names no file"},
		{Search{Names: []string{}, Patterns: []string{"a*", "a*"}}, `its patterns: it names "a*" twice`},
		{Search{Names: []string{}, Patterns: []string{"o*/x"}}, `its patterns: "o*/x" holds a * before its last name`},
		{Search{Names: []string{}, Patterns: []string{"a/*/x"}}, "before its last name"},
		{Search{Names: []string{}, Patterns: []string{"../*"}}, "its patterns: the path"},
		{Search{Names: []string{"a"}, Fold: true}, "fold folds the case of patterns, and the search has none"},
		{Search{Names: many[:MaxCandidates-1], Patterns: []string{"*"}}, ""},
		{Search{Names: many, Patterns: []string{"*"}}, "more than 1024"},
	} {
		err := Description{Searches: []Search{c.search}}.CheckSearches(Protocol3)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: got %v, want %q", c.search.Patterns, err, c.want)
		}
	}
}

// From protocol 8 on a search may name dirs, and a pattern may hold one
// name ** as its last name or the one before it. dirs decodes as an
// optional member, counts toward MaxCandidates, is checked as names are,
// and may stand alone in a search; below protocol 8 it is refused, and a
// pattern's ** is checked as two * are, so a/** passes there and a/**/x
// does not. Planted breaks: the protocol check of dirs dropped; dirs left
// out of the total; dirs not checked by checkNames; a search of dirs
// alone refused as naming no file; ** taken anywhere before the last
// name; a second ** taken; ** taken as a name below protocol 8.
func TestCheckSearchesTakesDirsAndRecursivePatterns(t *testing.T) {
	var d Description
	raw := `{"label": "l", "not_literal": false, "shape": "flat", "fields": [], "reads": [], "searches": [{"names": ["cue.mod/module.cue"], "dirs": ["cue.mod"], "patterns": ["group_vars/**"]}]}`
	if err := Decode([]byte(raw), &d); err != nil || !slices.Equal(d.Searches[0].Dirs, []string{"cue.mod"}) {
		t.Fatalf("%+v, %v", d.Searches, err)
	}
	many := make([]string, MaxCandidates)
	for i := range many {
		many[i] = "n" + strconv.Itoa(i)
	}
	for _, c := range []struct {
		protocol int
		search   Search
		want     string
	}{
		{8, Search{Names: []string{}, Dirs: []string{"cue.mod"}}, ""},
		{8, Search{Names: []string{"cue.mod"}, Dirs: []string{"cue.mod"}}, ""},
		{7, Search{Names: []string{"a"}, Dirs: []string{"cue.mod"}}, "protocol 7 has no member dirs in a search"},
		{7, Search{Names: []string{"a"}, Dirs: []string{}}, "protocol 7 has no member dirs in a search"},
		{8, Search{Names: []string{}, Dirs: []string{"a", "a"}}, `its dirs: it names "a" twice`},
		{8, Search{Names: []string{}, Dirs: []string{"../a"}}, "its dirs: the path"},
		{8, Search{Names: many[:MaxCandidates-1], Dirs: []string{"x"}}, ""},
		{8, Search{Names: many, Dirs: []string{"x"}}, "more than 1024"},
		{8, Search{Names: []string{}, Patterns: []string{"group_vars/**", "**", "**/*.yml", "t/**/{file}.*"}, Fold: true}, ""},
		{8, Search{Names: []string{}, Patterns: []string{"a/**/b/c"}}, `"a/**/b/c" holds ** before the name before its last`},
		{8, Search{Names: []string{}, Patterns: []string{"**/**"}}, `"**/**" holds ** twice`},
		{8, Search{Names: []string{}, Patterns: []string{"a/**x/b"}}, "holds a * before its last name"},
		{8, Search{Names: []string{}, Patterns: []string{"a/*/b"}}, "holds a * before its last name"},
		{7, Search{Names: []string{}, Patterns: []string{"a/**"}}, ""},
		{7, Search{Names: []string{}, Patterns: []string{"a/**/b"}}, "holds a * before its last name"},
	} {
		err := Description{Searches: []Search{c.search}}.CheckSearches(c.protocol)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("protocol %d, %+v: got %v, want %q", c.protocol, c.search, err, c.want)
		}
	}
}
