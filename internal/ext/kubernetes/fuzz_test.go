package kubernetes

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Respond never panics on a render request, whatever its chart or
// kustomization holds, and a reply it gives is one errata decodes: a panic
// in Helm or Kustomize on a hostile input is the render's error. Seeds: a
// chart, a kustomization, and a patch with no target, which panics Kustomize v0.21.1.
func FuzzRespond(f *testing.F) {
	f.Add("c/Chart.yaml", chartYAML, "c/templates/a.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: {{ .Release.Name }}}\n")
	f.Add("c/kustomization.yaml", "resources: [cm.yaml]\n", "c/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n")
	f.Add("c/kustomization.yaml", "resources: [cm.yaml]\npatchesJson6902: [{patch: \"[]\"}]\n", "c/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n")
	f.Fuzz(func(t *testing.T, p1, d1, p2, d2 string) {
		b, err := json.Marshal(wire.ProviderRequest{Protocol: 2, Op: "render", Spec: json.RawMessage(`{"dir":"c"}`), Files: []wire.File{{Path: p1, Data: []byte(d1)}, {Path: p2, Data: []byte(d2)}}, MaxBytes: 1 << 16})
		if err != nil {
			t.Skip()
		}
		reply, err := Respond(t.Context(), b, Online{})
		if err != nil {
			return
		}
		var r wire.ProviderReply
		if err := wire.Decode(reply, &r); err != nil {
			t.Errorf("a reply errata cannot decode: %v: %s", err, reply)
		}
	})
}
