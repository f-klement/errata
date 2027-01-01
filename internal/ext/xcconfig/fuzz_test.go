package xcconfig

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever two files hold, the first including the second or not, and
// whatever setting and SDK an entry names, the plugin replies with a reply
// errata reads (accepttest), and its value lies inside the file it names,
// on a line from 1 to that file's last as errata counts lines. A literal
// value holds no $: every reference in it was evaluated. Planted break: a
// $ errata does not read kept in a literal value.
func FuzzXcconfig(f *testing.F) {
	f.Add([]byte("#include \"b.xcconfig\"\nA = $(inherited) x\n"), []byte("A = base\n"), "A", "iphoneos18.2")
	f.Add([]byte("A[sdk=iphoneos*] = d \\\n  e // c\nA = 1;\n"), []byte(""), "A", "iphoneos18.2")
	f.Add([]byte("B = $(A)$(A)\nA = $(B)\r"), []byte("#include? \"c\"\n"), "B", "")
	f.Add([]byte("#include? \"b\"\nA = x\n"), []byte("A[config=*] = $(A) y"), "A", "macosx15.2")
	f.Add([]byte("A = $$x\n"), []byte(""), "A", "")
	f.Fuzz(func(t *testing.T, a, b []byte, setting, sdk string) {
		spec := map[string]any{"setting": setting, "includes": []string{"*"}, "srcroot": "."}
		if sdk != "" {
			spec["sdk"] = sdk
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		built := ext.Build(t, string(raw))
		if built.Error != nil {
			return
		}
		fs := []wire.File{{Path: "a.xcconfig", Data: a}, {Path: "b.xcconfig", Data: b}}
		r := ext.ExtractBuilt(t, built, fs...)
		for _, v := range r.Values {
			data := a
			if v.File == "b.xcconfig" {
				data = b
			}
			if last := lineend.Line(data, len(data)); v.Line < 1 || v.Line > last {
				t.Fatalf("the value at %s:%d lies outside the file's %d lines\n%q\n%q", v.File, v.Line, last, a, b)
			}
			if !v.NotLiteral && strings.Contains(*v.Text, "$") {
				t.Fatalf("the literal value %q holds a $\n%q\n%q", *v.Text, a, b)
			}
		}
	})
}
