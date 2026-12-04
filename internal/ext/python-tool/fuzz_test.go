package pythontool

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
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
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: name, Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, name+":") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != name || v.Line < 1 || v.Line > last || v.Text == nil || v.Key == nil {
				t.Fatalf("the value %s lies outside %s of %d lines, or lacks its text or key\n%q", mustJSON(v), name, last, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
