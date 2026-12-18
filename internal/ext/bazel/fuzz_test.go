package bazel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its text and
// its key. An error names the file.
func FuzzBazel(f *testing.F) {
	f.Add([]byte(moduleFile), "bazel_dep", "version", "name", "rules_go")
	f.Add([]byte(moduleFile), "maven.install", "artifacts", "", "")
	f.Add([]byte("# a\rb\nf(\r\n  v = [\r\n    1,\r\n    g(x)],\r\n)\r\n"), "f", "v", "", "")
	f.Add([]byte("def m(name):\n    f(v = \"\"\"a\n\\\nb\"\"\", n = name)\n"), "f", "v", "n", "x")
	f.Add([]byte("f(\"x\", **{\"v\": 1})\nf(v = r'\\d', n = -0x1F)\n"), "f", "v", "n", "-31")
	f.Add([]byte("include(\"//:a.MODULE.bazel\")\n"), "f", "v", "", "")
	f.Add([]byte("f(v = 'x"), "f", "v", "", "") // a string never closed, on the last line, which no LF ends
	f.Fuzz(func(t *testing.T, data []byte, call, arg, key, value string) {
		spec := map[string]any{"call": call, "arg": arg, "where": []wire.KeyValue{}}
		if key != "" {
			spec["where"] = []wire.KeyValue{{Key: key, Value: value}}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		for _, name := range []string{"BUILD", "MODULE.bazel", "defs.bzl"} {
			out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: name, Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
			var reply wire.ExtractReply
			if err := wire.Decode(out, &reply); err != nil {
				t.Fatalf("errata refuses the reply %s: %v", out, err)
			}
			if reply.Error != nil && !strings.HasPrefix(*reply.Error, name) {
				t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
			}
			last := len(lineend.Starts(data))
			for _, v := range reply.Values {
				if v.File != name || v.Line < 1 || v.Line > last || v.Text == nil || v.Key == nil || *v.Key != arg {
					t.Fatalf("the value %s lies outside %s of %d lines, or lacks its text or key\n%q", mustJSON(v), name, last, data)
				}
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
