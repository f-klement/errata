package cmake

import (
	"bufio"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// presetsLists is a CMakeLists.txt that prints what a configure preset
// set: the generator, each cache variable V0 to V2 that is defined and the
// environment variable E0.
const presetsLists = `cmake_minimum_required(VERSION 3.20)
project(p NONE)
message(STATUS "ERRATA generator=${CMAKE_GENERATOR}")
foreach(v V0 V1 V2)
  if(DEFINED CACHE{${v}})
    message(STATUS "ERRATA cacheVariables.${v}=$CACHE{${v}}")
  endif()
endforeach()
if(DEFINED ENV{E0})
  message(STATUS "ERRATA environment.E0=$ENV{E0}")
endif()
`

// TestPresetsOracle holds the resolution of configure presets to CMake's
// own over generated presets files. CMake is not in the CI image, so it
// runs only where ERRATA_PRESETS_ORACLE names one or more cmake
// executables, separated by commas, with ninja on PATH:
//
//	ERRATA_PRESETS_ORACLE=/usr/bin/cmake go test ./internal/ext/cmake -run TestPresetsOracle
//
// For each preset, hidden ones too, it configures with cmake --preset
// into a directory of its own and compares each field the preset gives
// with what the configure printed: a literal value must be CMake's, a
// variable CMake sets must have a value, and a preset or a file CMake
// refuses gives no value. A preset that names no generator configures
// with CMake's default, which errata rightly does not know.
func TestPresetsOracle(t *testing.T) {
	tools := os.Getenv("ERRATA_PRESETS_ORACLE")
	if tools == "" {
		t.Skip("ERRATA_PRESETS_ORACLE names no cmake")
	}
	r := rand.New(rand.NewPCG(4, 83))
	compared := 0
	for i := range 120 {
		body, names := genPresets(r)
		for _, tool := range strings.Split(tools, ",") {
			for _, name := range names {
				got, refused := configure(t, tool, body, name)
				for _, field := range []string{"generator", "cacheVariables.V0", "cacheVariables.V1", "cacheVariables.V2", "environment.E0"} {
					ours := strings.Join(presetCells(t, name, field, accepttest.File("CMakePresets.json", body)), " | ")
					if refused != "" {
						if !strings.HasPrefix(ours, "error: ") && !strings.HasPrefix(ours, "no value: ") {
							t.Errorf("case %d %s %s: %s refuses (%s), errata gives %s\n%s", i, name, field, tool, firstLine(refused), ours, body)
						}
						continue
					}
					compared++
					want, set := got[field]
					switch {
					case strings.HasPrefix(ours, "error: "):
						t.Errorf("case %d %s %s: errata refuses (%s) what %s configures with %q\n%s", i, name, field, ours, tool, want, body)
					case strings.HasPrefix(ours, "no value: ") && set && want != "" && field != "generator":
						t.Errorf("case %d %s %s: errata finds none, %s %q\n%s", i, name, field, tool, want, body)
					case !strings.HasSuffix(ours, "not literal") && !strings.HasPrefix(ours, "no value: ") && !strings.HasSuffix(ours, "="+want+" ["+field+"]"):
						t.Errorf("case %d %s %s: errata %s, %s %q\n%s", i, name, field, ours, tool, want, body)
					}
				}
			}
		}
	}
	t.Logf("compared %d fields", compared)
}

// firstLine is the first line of s.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// configure runs cmake --preset name over a presets file of body beside
// presetsLists, and is what it printed by field, or why it failed.
func configure(t *testing.T, tool, body, name string) (map[string]string, string) {
	t.Helper()
	dir := t.TempDir()
	for f, data := range map[string]string{"CMakePresets.json": body, "CMakeLists.txt": presetsLists} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), tool, "--preset", name, "-B", filepath.Join(dir, "out"))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, string(out)
	}
	got := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "-- ERRATA "); ok {
			k, v, _ := strings.Cut(rest, "=")
			got[k] = v
		}
	}
	return got, ""
}

// genPresets is a presets file of up to four configure presets, each
// inheriting only presets before it, with fields drawn from the forms the
// kind reads, and the names of the presets. Some are hidden, some carry a
// condition, true, false or one errata cannot evaluate; the file's
// version varies, and a few forms CMake refuses are drawn: a field it does
// not know, installDir below version 3, a cache variable's object with a
// field more, a build preset naming no configure preset.
func genPresets(r *rand.Rand) (string, []string) {
	gens := []string{`"Ninja"`, `"Unix Makefiles"`}
	vals := []string{`"a"`, `"b c"`, `true`, `false`, `null`, `{"type": "STRING", "value": "d"}`, `{"type": "BOOL", "value": true}`, `"${presetName}"`, `""`, `{"value": "e", "extra": 1}`}
	conds := []string{`true`, `false`, `{"type": "const", "value": false}`, `{"type": "equals", "lhs": "a", "rhs": "a"}`, `{"type": "notEquals", "lhs": "a", "rhs": "a"}`,
		`{"type": "equals", "lhs": "${hostSystemName}", "rhs": "Linux"}`, `{"type": "not", "condition": {"type": "inList", "string": "a", "list": ["a", "b"]}}`,
		`{"type": "anyOf", "conditions": [false, {"type": "matches", "string": "a", "regex": "a"}]}`}
	versions := []string{"6", "6", "6", "10", "4", "2"}
	extras := []string{`, "bogus": 1`, `, "installDir": "/opt/x"`, `, "binaryDir": "b"`}
	var presets, names []string
	n := 1 + r.IntN(4)
	for i := range n {
		name := "p" + strconv.Itoa(i)
		names = append(names, name)
		p := `{"name": "` + name + `"`
		if r.IntN(4) == 0 {
			p += `, "hidden": true`
		}
		if i > 0 && r.IntN(3) > 0 {
			var parents []string
			for j := range i {
				if r.IntN(2) == 0 {
					parents = append(parents, `"p`+strconv.Itoa(j)+`"`)
				}
			}
			if len(parents) > 0 {
				p += `, "inherits": [` + strings.Join(parents, ", ") + `]`
			}
		}
		if r.IntN(3) == 0 {
			p += `, "generator": ` + gens[r.IntN(len(gens))]
		}
		if r.IntN(4) == 0 {
			p += `, "condition": ` + conds[r.IntN(len(conds))]
		}
		if r.IntN(8) == 0 {
			p += extras[r.IntN(len(extras))]
		}
		var cache []string
		for k := range 3 {
			if r.IntN(3) == 0 {
				cache = append(cache, `"V`+strconv.Itoa(k)+`": `+vals[r.IntN(len(vals))])
			}
		}
		if len(cache) > 0 {
			p += `, "cacheVariables": {` + strings.Join(cache, ", ") + `}`
		}
		if r.IntN(4) == 0 {
			p += `, "environment": {"E0": ` + []string{`"e"`, `null`, `"$penv{HOME}"`}[r.IntN(3)] + `}`
		}
		presets = append(presets, p+"}")
	}
	build := ""
	if r.IntN(10) == 0 {
		build = `,
  "buildPresets": [{"name": "b", "configurePreset": "nope"}]`
	}
	return "{\n  \"version\": " + versions[r.IntN(len(versions))] + ",\n  \"configurePresets\": [\n    " + strings.Join(presets, ",\n    ") + "\n  ]" + build + "\n}\n", names
}
