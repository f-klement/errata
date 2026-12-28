package rego

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds, as a .rego file or as YAML, in either syntax and
// for whatever rule errata sends, the plugin replies with a reply errata
// reads (accepttest checks every value's file and line against the file),
// every value has its key, and an error names the file. A panic of OPA's
// parser fails the target too, since it would kill the plugin.
func FuzzRego(f *testing.F) {
	f.Add([]byte(imagesRego), "allowed_registries", false, false)
	f.Add([]byte(imagesRego), "allow", false, true)
	f.Add([]byte(allowedRepos), "namespaces", true, false)
	f.Add([]byte(allowedRepos), "violation", true, true)
	f.Add([]byte("package p\r# a\rb\nx := {1: [2, {3}], \"a\": `b`}\r\n"), "x", false, false)
	f.Add([]byte("package p\np.q[r] := s if { s := input[r] } else := 1\ndefault p.q.z := 2\n"), "p.q", false, true)
	f.Add([]byte("package p\nimport future.keywords\nf(x) := y if { y := x }\nx contains 1 if true\n"), "x", false, true)
	f.Add([]byte("package p\nx := $\"a{1}b\"\n"), "x", false, false)
	f.Add([]byte("package p\nx := \"a"), "x", false, false) // a string never closed, on the last line
	f.Fuzz(func(t *testing.T, data []byte, rule string, inYAML, v0 bool) {
		spec := map[string]any{"rule": rule}
		if v0 {
			spec["syntax"] = syntaxV0
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		file := "f.rego"
		if inYAML {
			file = "f.yaml"
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: file, Data: data})
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, file+":") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
