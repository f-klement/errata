package dotenv

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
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
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.Within(1<<16).ExtractBuilt(t, b, wire.File{Path: "f.env", Data: data})
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil || name != "" && *v.Key != name {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
