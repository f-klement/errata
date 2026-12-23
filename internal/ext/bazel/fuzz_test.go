package bazel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its text and
// its key. An error names the file. A file buildtools parses keeps its
// strings once uncommented blanks its comments.
func FuzzBazel(f *testing.F) {
	f.Add([]byte(moduleFile), "bazel_dep", "version", "name", "rules_go")
	f.Add([]byte(moduleFile), "maven.install", "artifacts", "", "")
	f.Add([]byte("# a\rb\nf(\r\n  v = [\r\n    1,\r\n    g(x)],\r\n)\r\n"), "f", "v", "", "")
	f.Add([]byte("def m(name):\n    f(v = \"\"\"a\n\\\nb\"\"\", n = name)\n"), "f", "v", "n", "x")
	f.Add([]byte("f(\"x\", **{\"v\": 1})\nf(v = r'\\d', n = -0x1F)\n"), "f", "v", "n", "-31")
	f.Add([]byte("include(\"//:a.MODULE.bazel\")\n"), "f", "v", "", "")
	f.Add([]byte("def m():\n    if a: f(v = 1)\n    # c\n    elif b: f(v = '#')\n"), "f", "v", "", "") // a comment line buildtools refuses alone
	f.Add([]byte("f(v = \"a#b\", n = '''#\n#''') # c\n"), "f", "v", "", "")                            // a # in strings beside a comment
	f.Add([]byte("f(v = 'x"), "f", "v", "", "")                                                        // a string never closed, on the last line, which no LF ends
	f.Fuzz(func(t *testing.T, data []byte, call, arg, key, value string) {
		if _, why := uncommentedKeepsStrings(data); why != "" {
			t.Fatalf("%s\n%q", why, data)
		}
		spec := map[string]any{"call": call, "arg": arg, "where": []wire.KeyValue{}}
		if key != "" {
			spec["where"] = []wire.KeyValue{{Key: key, Value: value}}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		for _, name := range []string{"BUILD", "MODULE.bazel", "defs.bzl"} {
			reply := ext.ExtractBuilt(t, b, wire.File{Path: name, Data: data})
			if reply.Error != nil && !strings.HasPrefix(*reply.Error, name) {
				t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
			}
			for _, v := range reply.Values {
				if v.Line < 1 || v.Key == nil || *v.Key != arg {
					t.Fatalf("the value %s lies on line 0, or lacks its key %s\n%q", accepttest.JSON(v), arg, data)
				}
			}
		}
	})
}
