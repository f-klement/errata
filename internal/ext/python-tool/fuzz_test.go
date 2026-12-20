package pythontool

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds, under whichever name a tool looks for, and
// whatever tool and key errata sends, the plugin replies with a reply
// errata reads, and every value lies inside its file: on a line from 1 to
// the file's last as errata counts lines, with its text and its key. An
// error names the file.
func FuzzPythonTool(f *testing.F) {
	f.Add([]byte("[tool.ruff]\nline-length = 100\n[tool.ruff.lint]\nselect = [\r\n  \"E\",\r\n]\n"), "ruff", "lint.select", "pyproject.toml")
	f.Add([]byte("[flake8]\nextend-ignore =\n  E203,\r\n\n  W503\n# c\rd\n"), "flake8", "extend-ignore", "setup.cfg")
	f.Add([]byte("[DEFAULT]\na = 1\n[run]\nb = %(a)s\n"), "coverage", "run.b", ".coveragerc")
	f.Add([]byte("[pytest]\naddopts = -q\n  -ra # c\n"), "pytest", "addopts", "pytest.ini")
	f.Add([]byte("{\n  // c\n  \"include\": [\"a\",\n  \"b\",],\n}"), "pyright", "include", "pyrightconfig.json")
	f.Add([]byte("extend = \"ruff.toml\"\n"), "ruff", "line-length", "ruff.toml")
	f.Add([]byte("[MAIN]\ndisable = C0114 ; c\n[FORMAT]\ndisable =\n"), "pylint", "disable", "pylintrc")
	f.Add([]byte("[*.py]\nindent_size = 4\n"), "isort", "line_length", ".editorconfig")
	f.Add([]byte("[mypy]\nx = 1"), "mypy", "x", "mypy.ini") // a value on the last line, which no line end closes
	f.Fuzz(func(t *testing.T, data []byte, tool, key, name string) {
		raw, err := json.Marshal(map[string]string{"tool": tool, "key": key})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		// errata sends only paths wire.CheckPath takes, which are clean and
		// UTF-8, and Accept refuses a value naming any other.
		if wire.CheckPath(name) != nil || !utf8.ValidString(name) {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: name, Data: data})
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, name+":") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
