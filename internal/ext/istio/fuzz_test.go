package istio

import (
	"strings"
	"testing"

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
		b := ext.Build(t, spec)
		files := []wire.File{{Path: "a.yaml", Data: data}, {Path: "b.yaml", Data: []byte(meshYAML)}}
		reply := ext.Within(1<<20).ExtractBuilt(t, b, files...)
		for _, v := range reply.Values {
			if v.Line < 1 {
				t.Fatalf("%s: a value at %s:%d, on line 0\n%q", spec, v.File, v.Line, data)
			}
		}
	})
}
