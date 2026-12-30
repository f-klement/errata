package toolconfig

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file and the file it may inherit from hold, under whichever
// name a tool looks for, and whatever tool and key errata sends, the
// plugin replies with a reply errata reads, every value lies inside its
// file, on a line from 1 to the file's last as errata counts lines, and an
// error names a file or the key.
func FuzzToolConfig(f *testing.F) {
	f.Add([]byte("inherit_from: base.yml\nA/B:\n  Max: 1\n"), []byte("A/B:\n  Exclude: [x]\n"), "rubocop", "A/B.Exclude", ".rubocop.yml")
	f.Add([]byte("includes:\n\t- base.yml\nparameters:\n\tpaths:\n\t\t- src\n"), []byte("parameters:\n  paths: [lib, {a: 1}]\n"), "phpstan", "paths", "phpstan.neon")
	f.Add([]byte("[build]\r\nrustflags = [\"-Ca\",\r\n\"-Cb\"]\r\n"), []byte(""), "cargo", "build.rustflags", ".cargo/config.toml")
	f.Add([]byte("version: \"2\"\nlinters:\n  settings:\n    lll:\n      line-length: 1"), []byte(""), "golangci-lint", "linters-settings.lll.line-length", ".golangci.yml")
	f.Add([]byte("<phpunit\r\n bootstrap=\"a.php\"><php><ini name=\"x\" value=\"1\"/></php></phpunit>"), []byte(""), "phpunit", "php.ini.x", "phpunit.xml")
	f.Add([]byte("max_width = 1"), []byte(""), "rustfmt", "max_width", "rustfmt.toml")
	f.Fuzz(func(t *testing.T, data, base []byte, tool, key, name string) {
		raw, err := json.Marshal(map[string]string{"tool": tool, "key": key})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		if wire.CheckPath(name) != nil || !utf8.ValidString(name) || name == "base.yml" {
			return
		}
		sent := map[string][]byte{name: data, "base.yml": base}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: name, Data: data}, wire.File{Path: "base.yml", Data: base})
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, name+":") && !strings.HasPrefix(*reply.Error, "base.yml:") && !strings.HasPrefix(*reply.Error, "key ") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Line > len(lineend.Starts(sent[v.File])) {
				t.Fatalf("the value %s lies outside its file\n%q", accepttest.JSON(v), sent[v.File])
			}
		}
	})
}
