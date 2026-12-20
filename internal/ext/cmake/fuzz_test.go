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
