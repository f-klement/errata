package istio

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whichever list or selector errata sends, the
// plugin replies with a reply errata reads, and every value lies inside
// its file: on a line from 1 to the file's last as errata counts lines.
// Planted break: listRef placing a resolved value at the reference's line
// in the target's file.
func FuzzIstio(f *testing.F) {
	f.Add([]byte(meshYAML), uint8(0))
	f.Add([]byte(meshYAML), uint8(3))
	f.Add([]byte(vsTo("shop", "a", "v1")+"---\n"+dr("shop", "a", `"."`, "v1")), uint8(3))
	f.Add([]byte("apiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: Service\n  metadata: {name: a}\n"), uint8(1))
	f.Add([]byte("kind: !Ref k\nspec: {host: a}\n---\n"+vsTo("default", "a", "x")), uint8(3))
	f.Add([]byte("{\"apiVersion\": \"networking.istio.io/v1\", \"kind\": \"Gateway\"}"), uint8(7))
	// A route below the last line of b.yaml, whose DestinationRule answers it.
	f.Add([]byte(strings.Repeat("\n", 60)+vsTo("shop", "reviews", "v2")), uint8(3))
	specs := []string{
		`{"names": "route_hosts"}`, `{"names": "resolved_hosts"}`, `{"names": "route_subsets"}`, `{"names": "resolved_subsets"}`,
		`{"names": "route_ports"}`, `{"names": "resolved_ports"}`, `{"names": "bound_gateways"}`, `{"names": "gateways"}`,
		`{"virtualservice": [], "route": "*", "key": "destination.host"}`, `{"destinationrule": [], "key": "subsets[*].name"}`,
	}
	f.Fuzz(func(t *testing.T, data []byte, which uint8) {
		spec := specs[int(which)%len(specs)]
		b := buildOne(t, spec)
		files := []wire.File{{Path: "a.yaml", Data: data}, {Path: "b.yaml", Data: []byte(meshYAML)}}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		last := map[string]int{"a.yaml": len(lineend.Starts(data)), "b.yaml": len(lineend.Starts([]byte(meshYAML)))}
		for _, v := range reply.Values {
			if n, ok := last[v.File]; !ok || v.Line < 1 || v.Line > n {
				t.Fatalf("%s: a value at %s:%d, outside the files\n%q", spec, v.File, v.Line, data)
			}
		}
	})
}
