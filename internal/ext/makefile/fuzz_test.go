package makefile

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever the Makefile and its inc.mk hold and whatever the spec asks,
// the plugin replies with a reply errata reads, and each value lies inside
// a file of the request, on a line from 1 to its last as errata counts
// lines. Planted break: wireValue putting each value at line 0, which the
// seeds fail.
func FuzzMake(f *testing.F) {
	f.Add([]byte("V := 1\ninclude inc.mk\nt: a | b\n\techo $(V)\n"), []byte("V += 2\n"), "V", false, false)
	f.Add([]byte("define D\nx\nendef\nifeq ($(A),b)\nt: c\nendif\n"), []byte("t: V = 1\n"), "t", true, false)
	f.Add([]byte(".include \"inc.mk\"\nV != date\nt! x\n\techo\n"), []byte(".if 1\nV = 2\n.endif\n"), "V", false, true)
	f.Add([]byte("V = \\\n\\\n"), []byte("$(eval V = 3)"), "V", false, false)
	f.Fuzz(func(t *testing.T, mk, inc []byte, name string, target, bsdDialect bool) {
		spec := map[string]any{"includes": []string{"inc.mk"}}
		if target {
			spec["target"], spec["recipe"] = name, "."
		} else {
			spec["variable"] = name
		}
		if bsdDialect {
			spec["dialect"] = "bsd"
		}
		raw, _ := json.Marshal(spec)
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "Makefile", Data: mk}, {Path: "inc.mk", Data: inc}}
		out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 16})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		checkInside(t, reply, files)
	})
}
