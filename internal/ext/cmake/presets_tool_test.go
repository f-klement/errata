package cmake

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A preset cmake --preset refuses to use gives no value, as CMake 3.31 and
// 4.5 refuse it: a hidden one, one whose condition is false, and one that
// inherits a false condition from the nearest parent that gives one. A
// condition of its own overrides the parent's, and one errata cannot
// evaluate makes the value not literal. Planted breaks: readPresets never
// asking hidden; condition left out of own, so a parent's is never
// inherited; conditionHolds reading equals as notEquals.
func TestPresetsCMakeRefusesToUse(t *testing.T) {
	file := func(presets string) string { return `{"version": 6, "configurePresets": [` + presets + `]}` }
	never := `{"type": "equals", "lhs": "a", "rhs": "b"}`
	for _, c := range []struct{ name, body, want string }{
		{"hidden", file(`{"name": "c", "hidden": true, "generator": "Ninja"}`), `no value: the configure preset "c" is hidden, and cmake --preset refuses to use a hidden preset`},
		{"false", file(`{"name": "c", "generator": "Ninja", "condition": ` + never + `}`), `no value: the configure preset "c" is disabled by its condition`},
		{"inherited", file(`{"name": "b", "hidden": true, "condition": ` + never + `}, {"name": "c", "inherits": "b", "generator": "Ninja"}`), `no value: the configure preset "c" is disabled by its condition`},
		{"own overrides", file(`{"name": "b", "hidden": true, "condition": false}, {"name": "c", "inherits": "b", "condition": true, "generator": "Ninja"}`), "CMakePresets.json:1=Ninja [generator]"},
		{"true", file(`{"name": "c", "generator": "Ninja", "condition": {"type": "allOf", "conditions": [true, {"type": "inList", "string": "a", "list": ["b", "a"]}]}}`), "CMakePresets.json:1=Ninja [generator]"},
		{"not of false", file(`{"name": "c", "generator": "Ninja", "condition": {"type": "not", "condition": {"type": "const", "value": false}}}`), "CMakePresets.json:1=Ninja [generator]"},
		{"anyOf false", file(`{"name": "c", "generator": "Ninja", "condition": {"type": "anyOf", "conditions": [false, {"type": "notInList", "string": "a", "list": ["a"]}]}}`), `no value: the configure preset "c" is disabled`},
		{"a macro", file(`{"name": "c", "generator": "Ninja", "condition": {"type": "equals", "lhs": "${hostSystemName}", "rhs": "Linux"}}`), "CMakePresets.json:1=Ninja [generator] not literal"},
		{"matches", file(`{"name": "c", "generator": "Ninja", "condition": {"type": "matches", "string": "a", "regex": "a"}}`), "CMakePresets.json:1=Ninja [generator] not literal"},
	} {
		got := strings.Join(presetCells(t, "c", "generator", accepttest.File("CMakePresets.json", c.body)), " | ")
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// A file CMake refuses as a whole is refused, as CMake 3.31 and 4.5
// refuse it, whichever preset the spec names: no version or one outside 1
// to 13; a field CMake does not know, at the top, in a preset or in a
// cache variable's object; a field of a later version than the file's; a
// cmakeMinimumRequired newer than CMake 4.5; in version 1 or 2 a preset
// with no generator or binaryDir; a project's preset that inherits a
// user's; a cycle or an undefined parent in a preset the spec does not
// name; a build preset that names no configure preset. Planted breaks:
// checkRoot passing an unknown field; checkFields ignoring the version;
// resolveAll resolving the named preset alone; inherit never asking
// reaches; checkOthers passing every name.
func TestPresetsFileRefusals(t *testing.T) {
	ok := `{"name": "c", "generator": "Ninja", "binaryDir": "b"}`
	for _, c := range []struct{ body, want string }{
		{`{"configurePresets": [` + ok + `]}`, "the file has no version"},
		{`{"version": 99, "configurePresets": [` + ok + `]}`, "version is 99, and no CMake reads a presets file of a version outside 1 to 13"},
		{`{"version": 6, "bogus": 1, "configurePresets": [` + ok + `]}`, `the file holds the field "bogus", which CMake refuses`},
		{`{"version": 6, "configurePresets": [{"name": "c", "cacheVariabels": {}}]}`, `the configure preset holds the field "cacheVariabels"`},
		{`{"version": 6, "configurePresets": [{"name": "c", "cacheVariables": {"V": {"value": "a", "extra": 1}}}]}`, `the cache variable "V" holds the field "extra"`},
		{`{"version": 5, "configurePresets": [{"name": "c", "$comment": "x"}]}`, "the configure preset holds $comment, which CMake reads from version 10, and the file is version 5"},
		{`{"version": 3, "include": ["x.json"], "configurePresets": []}`, "the file holds include, which CMake reads from version 4"},
		{`{"version": 2, "configurePresets": [{"name": "c", "generator": "Ninja", "binaryDir": "b", "installDir": "/x"}]}`, "holds installDir, which CMake reads from version 3"},
		{`{"version": 6, "cmakeMinimumRequired": {"major": 4, "minor": 6}, "configurePresets": [` + ok + `]}`, "cmakeMinimumRequired asks for a CMake newer than 4.5"},
		{`{"version": 2, "configurePresets": [{"name": "c", "binaryDir": "b"}]}`, `the configure preset "c" gives no generator, which CMake refuses in a file of version 2`},
		{`{"version": 6, "configurePresets": [{"name": "a1", "inherits": "a2"}, {"name": "a2", "inherits": "a1"}, ` + ok + `]}`, `inherits itself`},
		{`{"version": 6, "configurePresets": [{"name": "a1", "inherits": "nope"}, ` + ok + `]}`, `inherits "nope", which no file defines`},
		{`{"version": 6, "configurePresets": [` + ok + `], "buildPresets": [{"name": "b", "configurePreset": "nope"}]}`, `a preset names the configure preset "nope", which no file defines`},
	} {
		got := strings.Join(presetCells(t, "c", "generator", accepttest.File("CMakePresets.json", c.body)), " | ")
		if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s, want %s", c.body, got, c.want)
		}
	}
	project := accepttest.File("CMakePresets.json", `{"version": 6, "configurePresets": [{"name": "c", "generator": "Ninja", "inherits": "u"}]}`)
	user := accepttest.File("CMakeUserPresets.json", `{"version": 6, "configurePresets": [{"name": "u", "hidden": true}]}`)
	if got := strings.Join(presetCells(t, "c", "generator", project, user), " | "); !strings.Contains(got, `inherits "u", which CMakeUserPresets.json defines and CMakePresets.json does not include`) {
		t.Errorf("got %s", got)
	}
	older := accepttest.File("CMakeUserPresets.json", `{"version": 3, "configurePresets": [{"name": "u", "inherits": "p"}]}`)
	base := accepttest.File("CMakePresets.json", `{"version": 6, "configurePresets": [{"name": "p", "hidden": true, "generator": "Ninja"}]}`)
	if got := strings.Join(presetCells(t, "u", "generator", older, base), " | "); got != "CMakePresets.json:1=Ninja [generator]" {
		t.Errorf("a user's file of an older version: got %s", got)
	}
}

// The presets reader takes time in proportion to the file: each token's
// line is counted on from the last token's, and a repeated key is found
// in a set. Before, a file of 65,536 cache variables took 17.7 s. The
// whole may take at most eight times its quarter and a pause
// (extracttest.WithinTime). Planted breaks: next counting each token's
// line from the file's start; object finding a repeated key by member.
func TestThePresetsReadIsLinear(t *testing.T) {
	keys := func(n int) string {
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(`"k` + strconv.Itoa(i) + `": "v"`)
		}
		return `{"version": 6, "configurePresets": [{"name": "x", "generator": "Ninja", "cacheVariables": {` + b.String() + `}}]}`
	}
	tokens := func(n int) string {
		return `{"version": 6, "vendor": {"a": [` + strings.Repeat("1,\n", n) + `1]}, "configurePresets": [{"name": "x", "generator": "Ninja"}]}`
	}
	for name, input := range map[string]func(int) string{"cache variables, one a line": keys, "an array, one item a line": tokens} {
		t.Run(name, func(t *testing.T) {
			read := func(n int) func() {
				f := accepttest.File("CMakePresets.json", input(n))
				return func() {
					if got := presetCells(t, "x", "generator", f); len(got) != 1 || strings.HasPrefix(got[0], "error") {
						t.Fatal(got)
					}
				}
			}
			extracttest.WithinTime(t, 0, read(32768), read(8192))
		})
	}
}
