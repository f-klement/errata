package meson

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
			first, _, _ := strings.Cut(*v.Text, "\n")
			if !v.NotLiteral && !strings.ContainsAny(line, `\`) && !strings.Contains(line, "0x") && !strings.Contains(line, "0X") &&
				!strings.Contains(line, "0o") && !strings.Contains(line, "0O") && !strings.Contains(line, "0b") && !strings.Contains(line, "0B") &&
				!strings.Contains(line, first) {
				t.Fatalf("the value %s is on the line %q, which does not hold its text\n%q", accepttest.JSON(v), line, data)
			}
		}
	})
}
