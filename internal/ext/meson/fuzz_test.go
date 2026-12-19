package meson

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its key and
// the request's path. A literal value's line holds its text, but where
// the line holds an escape or a number Meson reads in another base.
func FuzzMeson(f *testing.F) {
	f.Add([]byte("project('hello', 'c',\n  version: '1.2.3')\n"), "project", "version", -1, "")
	f.Add([]byte("d = dependency('zlib', version: ['>=1', '<2'])\nif x\n dependency('zlib', version: '3')\nendif\n"), "dependency", "version", -1, "zlib")
	f.Add([]byte("option('o', type: 'integer', value: 0x10, description: '''a\nb''')\n"), "option", "value", -1, "o")
	f.Add([]byte("x = a ? b : f'c' # d\nsubdir_done()\nproject('p' + 'q')\n"), "project", "", 0, "")
	f.Fuzz(func(t *testing.T, data []byte, call, kwarg string, positional int, name string) {
		spec := map[string]any{"call": call}
		if kwarg != "" {
			spec["kwarg"] = kwarg
		}
		if positional >= 0 {
			spec["positional"] = positional
		}
		if name != "" {
			spec["name"] = name
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		starts := lineend.Starts(data)
		for _, v := range reply.Values {
			if v.File != "f" || v.Line < 1 || v.Line > len(starts) || v.Text == nil || v.Key == nil {
				t.Fatalf("the value %s lies outside f of %d lines, or lacks its text or key\n%q", mustJSON(v), len(starts), data)
			}
			line := string(data[starts[v.Line-1]:lineend.Next(data, starts[v.Line-1])])
			first, _, _ := strings.Cut(*v.Text, "\n")
			if !v.NotLiteral && !strings.ContainsAny(line, `\`) && !strings.Contains(line, "0x") && !strings.Contains(line, "0X") &&
				!strings.Contains(line, "0o") && !strings.Contains(line, "0O") && !strings.Contains(line, "0b") && !strings.Contains(line, "0B") &&
				!strings.Contains(line, first) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q", mustJSON(v), line, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
