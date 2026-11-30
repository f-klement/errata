package dotenv

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, within the request's max_bytes, and every
// value lies inside its file: on a line from 1 to the file's last as errata
// counts lines, with its text, its key and the request's path, and the
// spec's name as its key when the spec names one. Planted break: value
// placing each value 1000 lines below its key.
func FuzzDotenv(f *testing.F) {
	for _, d := range []string{dialectNode, dialectPython, dialectRuby, dialectVite} {
		f.Add([]byte("A=1\nB=\"x\ny\"\nexport C='$A'\n# c\nD=${A:-d} # c\n"), d, "", true)
		f.Add([]byte("A=`a\nb`\r\nB=\\$A\rC=$(x)\nK: v\nlol$wut\n"), d, "B", true)
		f.Add([]byte(doubling(12)), d, "", true)
		f.Add([]byte("\ufeffA=\"\\n\\r\\t\\\\\\\"\"\nB=\"unclosed\n"), d, "A", false)
		f.Add([]byte("A=${B:-${C:-$D}}\nB=${A}${A}\nx.y=1\n__proto__=2\n"), d, "x.y", true)
	}
	f.Fuzz(func(t *testing.T, data []byte, dialect, name string, expand bool) {
		spec := map[string]any{"dialect": dialect}
		if name != "" {
			spec["name"] = name
		}
		if dialect == dialectNode || dialect == dialectPython {
			spec["expand"] = expand
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f.env", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 1 << 16})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != "f.env" || v.Line < 1 || v.Line > last || v.Text == nil || v.Key == nil || name != "" && *v.Key != name {
				t.Fatalf("the value %s lies outside f.env of %d lines, or lacks its text or key\n%q", mustJSON(v), last, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
