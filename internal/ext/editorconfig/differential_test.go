package editorconfig

import (
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A case of testdata/coretest.json or testdata/differential.json: a tree
// of .editorconfig files, a path, and what each core printed for the path.
// coretest.json is the EditorConfig core test suite's cases
// (github.com/editorconfig/editorconfig-core-test at 895b3a65, BSD-2-Clause,
// testdata/coretest-LICENSE.txt), each run with its .in file as the tree's
// .editorconfig. differential.json is 1500 trees of globs drawn at random
// from the grammar's pieces, each section setting k, then 600 trees
// (rand2/) whose sections set k or j, a few with a class
// editorconfig-core-py cannot compile, against paths with names such as 0
// and 01. Both were printed by editorconfig-core-c
// 0.12.9, editorconfig-core-py 0.17.1 and editorconfig-core-js 4.0.2, each
// in a tree whose root holds root = true, so no file above it counts.
type coreCase struct {
	Name  string                     `json:"name"`
	Files map[string]string          `json:"files"`
	Path  string                     `json:"path"`
	Cores map[string]json.RawMessage `json:"cores"`
}

// answer is what a core gives a key: its value, "" for none, or an error.
type answer struct {
	value string
	set   bool
	err   bool
}

// coreAnswers is each core's answer for key in c, c's order.
func (c coreCase) coreAnswers(key string) []answer {
	var out []answer
	for _, core := range []string{"c", "py", "js"} {
		var m map[string]string
		if err := json.Unmarshal(c.Cores[core], &m); err != nil {
			out = append(out, answer{err: true})
			continue
		}
		v, ok := m[key]
		out = append(out, answer{value: v, set: ok})
	}
	return out
}

// keys is every key a core printed for c, and k, which the random trees
// set.
func (c coreCase) keys() []string {
	seen := map[string]bool{"k": true}
	for _, raw := range c.Cores {
		var m map[string]string
		if json.Unmarshal(raw, &m) == nil {
			for k := range m {
				seen[k] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// files is c's tree as the files of a request.
func (c coreCase) files() []wire.File {
	var out []wire.File
	for p, text := range c.Files {
		out = append(out, accepttest.File(p, text))
	}
	return out
}

// loadCases reads a corpus of testdata.
func loadCases(t *testing.T, name string) []coreCase {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var cases []coreCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// verdict holds the plugin's reply for key in c to the cores' answers, and
// returns whether the plugin refused. Where the three agree, the plugin
// gives their value, no value where they give none or unset, or refuses;
// where they differ, or one fails, the plugin refuses.
func verdict(t *testing.T, c coreCase, key string) bool {
	t.Helper()
	s := spec{path: c.Path, key: key}
	r := s.resolve(c.files(), 32<<20)
	answers := c.coreAnswers(key)
	agree := !answers[0].err && answers[0] == answers[1] && answers[1] == answers[2]
	switch {
	case r.Error != nil:
		return true
	case !agree:
		t.Errorf("%s, %s for %s: the cores answer %+v and the plugin %s", c.Name, key, c.Path, answers, cells(r))
	case r.NoValue != nil:
		if answers[0].set && answers[0].value != "unset" {
			t.Errorf("%s, %s for %s: the cores give %q and the plugin no value: %s", c.Name, key, c.Path, answers[0].value, *r.NoValue)
		}
	case len(r.Values) != 1 || !answers[0].set || *r.Values[0].Text != answers[0].value || answers[0].value == "unset":
		t.Errorf("%s, %s for %s: the cores answer %+v and the plugin %s", c.Name, key, c.Path, answers, cells(r))
	}
	return false
}

// readable is whether checkKey takes key, as a spec's key.
func readable(key string) bool {
	k, err := checkKey(key)
	return err == nil && k == key
}

// The plugin reads each case of the core test suite as the three cores do,
// or refuses it; the cases it refuses are exactly these, each a form the
// cores read differently or that errata keeps out of its grammar. Planted
// break: checkValue passing a ; or # after a blank.
func TestTheCoreTestSuite(t *testing.T) {
	wantRefused := []string{
		// path_with_special_[chars: core-js reads a directory's name as a glob.
		"filetree/path_with_special_chars key",
		// {a..c} ranges of letters: core-c reads them as words.
		"glob/braces_alpha_range1 words",
		// A } before any {, and a { no } closes: core-js reads them otherwise.
		"glob/braces_closing_in_beginning closing",
		"glob/braces_escaped_brace2 closing",
		"glob/braces_no_closing closing",
		"glob/braces_unmatched1 unmatched",
		// A \ in a glob: each core escapes with it its own way.
		"glob/braces_escaped_backslash1 backslash",
		"glob/braces_escaped_backslash3 backslash",
		"glob/braces_escaped_brace1 closing",
		"glob/braces_escaped_brace3 closing",
		"glob/braces_escaped_comma1 comma",
		"glob/braces_escaped_comma3 comma",
		"parser/comment_before_props key",
		"parser/escaped_octothorpe_in_section key",
		"parser/escaped_semicolon_in_section key",
		"parser/octothorpe_comment_before_props key",
		"parser/octothorpe_in_value key",
		// Every key of brackets.in. Its sections [[\]ab].g] and [ab[/c] hold,
		// as class reads them, a \ in a class and a [ no ] closes, which
		// fail editorconfig-core-py's whole read in most forms, so
		// checkClasses refuses them whatever the key, though core-py
		// compiles these two. Its ] inside a class and / in one, which
		// core-js reads otherwise, would be refused anyway.
		"glob/brackets_choice choice",
		"glob/brackets_choice k",
		"glob/brackets_choice2 k",
		"glob/brackets_choice_with_dash choice_with_dash",
		"glob/brackets_choice_with_dash k",
		"glob/brackets_close_inside close_inside",
		"glob/brackets_close_inside k",
		"glob/brackets_close_outside close_outside",
		"glob/brackets_close_outside k",
		"glob/brackets_nchoice choice",
		"glob/brackets_nchoice k",
		"glob/brackets_nchoice2 k",
		"glob/brackets_nclose_inside close_inside",
		"glob/brackets_nclose_inside k",
		"glob/brackets_nclose_outside close_outside",
		"glob/brackets_nclose_outside k",
		"glob/brackets_nrange k",
		"glob/brackets_nrange range",
		"glob/brackets_nrange2 k",
		"glob/brackets_range k",
		"glob/brackets_range range",
		"glob/brackets_range2 k",
		"glob/brackets_range_and_choice k",
		"glob/brackets_range_and_choice range_and_choice",
		"glob/brackets_slash_inside1 k",
		"glob/brackets_slash_inside2 k",
		"glob/brackets_slash_inside3 k",
		"glob/brackets_slash_inside3 slash_inside",
		"glob/brackets_slash_inside4 k",
		"glob/brackets_slash_inside4 slash_half_open",
		// a**z.c, a ** inside a name with no /: core-py matches it against
		// the directories above the file's too, so the answer rests on
		// where the tree is.
		"glob/star_star_over_separator1 key1",
		"glob/star_star_over_separator2 key1",
		"glob/star_star_over_separator3 key1",
		"glob/star_star_over_separator4 key1",
		"glob/star_star_over_separator5 key1",
		"glob/star_star_over_separator6 key1",
		// A # after a blank in a value: core-js keeps it in the value.
		"parser/semicolon_or_hash_in_property key2",
	}
	slices.Sort(wantRefused)
	var refused []string
	for _, c := range loadCases(t, "coretest.json") {
		for _, key := range c.keys() {
			if readable(key) && verdict(t, c, key) {
				refused = append(refused, c.Name+" "+key)
			}
		}
	}
	slices.Sort(refused)
	if strings.Join(refused, "\n") != strings.Join(wantRefused, "\n") {
		t.Errorf("refused\n  %s\nwant\n  %s", strings.Join(refused, "\n  "), strings.Join(wantRefused, "\n  "))
	}
}

// The plugin reads each tree of random globs as the three cores do, where
// they agree, and refuses it where they differ. Planted breaks: the strict
// and loose expressions compared no more in match ([!a] at a /); the
// {lo..hi} order unchecked ({3..1}); section not calling checkClasses (a
// section of j that fails editorconfig-core-py's read of k); match passing
// the number 0.
func TestTheCoresAgreeWithThePlugin(t *testing.T) {
	cases := loadCases(t, "differential.json")
	refused, answered := 0, 0
	for _, c := range cases {
		for _, key := range c.keys() {
			if !readable(key) {
				continue
			}
			if verdict(t, c, key) {
				refused++
			} else {
				answered++
			}
		}
	}
	// The grammar's pieces include many the cores read differently, such
	// as {3..1}, a } alone and a [ no ] closes, so most trees hold one and
	// are refused; a plugin that refused more than it must would answer
	// fewer than the 724 it answers.
	if answered < 724 {
		t.Errorf("answered %d and refused %d", answered, refused)
	}
	t.Logf("answered %d, refused %d", answered, refused)
}
