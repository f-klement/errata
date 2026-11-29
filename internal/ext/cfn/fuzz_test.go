package cfn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a template holds and whatever spec errata sends, the plugin
// replies with a reply errata reads, and every value lies inside its file:
// on a line from 1 to the file's last as errata counts lines, or at 0 for
// the file as a whole, with its text. An error names the file.
func FuzzCFN(f *testing.F) {
	f.Add([]byte(template), "resource", "*", "Properties[*]")
	f.Add([]byte(samTemplate), "resource", "*", "Properties[*][*]")
	f.Add([]byte(named), "names", "refs", "")
	f.Add([]byte(named), "names", "conditions", "")
	f.Add([]byte(params+"!FindInMap [Env, !Ref Stage, Size]\n"), "resource", "Bucket", "Properties.P")
	f.Add([]byte(buildspec), "buildspec", "runtime-versions", "[*]")
	f.Add([]byte(`{"Resources": {"R": {"Properties": {"P": {"Ref": "X"}}}}}`), "resource", "R", "Properties.P")
	f.Add([]byte("a: &x 1\r\nb: *x"), "", "", "b")
	f.Add([]byte("a: [1,\r 2]"), "", "", "a[*]")
	f.Fuzz(func(t *testing.T, data []byte, field, name, key string) {
		raw, err := json.Marshal(fuzzSpec(field, name, key))
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "t.yaml", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		if reply.Error != nil && !strings.HasPrefix(*reply.Error, "t.yaml") {
			t.Fatalf("the error %q names no file\n%q", *reply.Error, data)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != "t.yaml" || v.Line < 0 || v.Line > last || v.Text == nil {
				t.Fatalf("the value %s lies outside t.yaml of %d lines, or lacks its text\n%q", mustJSON(v), last, data)
			}
		}
	})
}

// fuzzSpec is the spec of a selector field of name and a key, or of the
// names name lists.
func fuzzSpec(field, name, key string) map[string]any {
	spec := map[string]any{}
	switch field {
	case "names":
		spec["names"] = name
	case "resource", "parameter", "output", "mapping", "condition", "buildspec":
		spec[field] = name
	}
	if key != "" || len(spec) == 0 {
		spec["key"] = key
	}
	return spec
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
