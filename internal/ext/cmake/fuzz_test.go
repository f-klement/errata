package cmake

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its key and
// the request's path. A literal value's line holds its text, but where the
// line holds a reference, whose value a set() on another line wrote.
func FuzzCMake(f *testing.F) {
	f.Add([]byte("cmake_minimum_required(VERSION 3.20)\nproject(hello VERSION 1.2.3 LANGUAGES C)\n"), "project", "VERSION", "")
	f.Add([]byte("set(V 1.0)\nproject(p VERSION ${V})\nif(X)\n  project(q VERSION 2)\nendif()\n"), "project", "VERSION", "")
	f.Add([]byte("set(X a;b \"c d\" [[e]] (f))\n"), "set", "VALUE", "X")
	f.Add([]byte("option(O \"help\" ON)\n#[[ c ]] # d\n"), "option", "VALUE", "O")
	f.Add([]byte("find_package(Boost 1.70 REQUIRED COMPONENTS a b)\n"), "find_package", "COMPONENTS", "Boost")
	f.Add([]byte("FetchContent_Declare(dep GIT_REPOSITORY u GIT_TAG v1)\nmacro(m)\nreturn()\nendmacro()\n"), "FetchContent_Declare", "GIT_TAG", "")
	f.Fuzz(func(t *testing.T, data []byte, command, arg, name string) {
		spec := map[string]any{"command": command}
		if arg != "" {
			spec["arg"] = arg
		}
		if name != "" {
			spec["name"] = name
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f", Data: data})
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			first, _, _ := strings.Cut(*v.Text, ";")
			first, _, _ = strings.Cut(first, "\n")
			if !v.NotLiteral && !strings.Contains(line, "${") && !strings.Contains(line, first) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q", accepttest.JSON(v), line, data)
			}
		}
	})
}

// Whatever two presets files hold and whatever preset and field errata
// asks for, the plugin replies with a reply errata reads, and every value
// lies inside the file it names, on a line from 1 to its last. A literal
// value's line holds its text, or true or false for TRUE or FALSE, but
// where the line holds an escape.
func FuzzPresets(f *testing.F) {
	f.Add([]byte(presets), []byte(`{"configurePresets": [{"name": "u", "inherits": ["release"]}]}`), "u", "cacheVariables.OPT")
	f.Add([]byte(`{"include": ["x.json"], "configurePresets": [{"name": "a", "inherits": "a"}]}`), []byte(`{}`), "a", "generator")
	f.Add([]byte("{\"configurePresets\": [{\"name\": \"a\",\n\"architecture\": {\"value\": \"x64\"}}]}"), []byte(`[]`), "a", "architecture")
	f.Fuzz(func(t *testing.T, project, user []byte, preset, field string) {
		raw, err := json.Marshal(map[string]string{"preset": preset, "field": field})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := map[string][]byte{"CMakePresets.json": project, "CMakeUserPresets.json": user}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "CMakePresets.json", Data: project}, wire.File{Path: "CMakeUserPresets.json", Data: user})
		for _, v := range reply.Values {
			data, ok := files[v.File]
			if !ok || v.Line < 1 || v.Line > len(lineend.Starts(data)) || v.Key == nil || *v.Key != field {
				t.Fatalf("the value %s lies outside its file, or lacks its key\n%q\n%q", accepttest.JSON(v), project, user)
			}
			starts := lineend.Starts(data)
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			text := map[string]string{"TRUE": "true", "FALSE": "false"}[*v.Text]
			if text == "" {
				text = *v.Text
			}
			if !v.NotLiteral && !strings.Contains(line, `\`) && !strings.Contains(line, text) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text", accepttest.JSON(v), line)
			}
		}
	})
}
