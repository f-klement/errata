package devloop

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whichever entry errata sends, the plugin
// replies with a reply errata reads, and every value lies inside its
// file: on a line from 1 to the file's last as errata counts lines.
// Planted break: add placing a Tiltfile's value at the byte offset in
// place of its line.
func FuzzDevloop(f *testing.F) {
	for i, seed := range []string{skaffoldBase, devspaceBase, tiltBase, noCI} {
		f.Add([]byte(seed), uint8(i))
	}
	f.Add([]byte("apiVersion: skaffold/v4beta14\nprofiles:\n- name: a\n  patches:\n  - {op: copy, from: /build, path: /build/x}\n"), uint8(1))
	f.Add([]byte("docker_build('a', '.', dockerfile='\\x41')\nif True:\n  k8s_yaml(['a', 'b'])\n"), uint8(2))
	specs := []struct {
		name, spec string
	}{
		{"skaffold.yaml", `{"key": "build.artifacts[*].image", "profiles": ["a", "prod", "patched"]}`},
		{"skaffold.yaml", `{"list": "images", "profiles": ["prod"]}`},
		{"Tiltfile", `{"call": "docker_build", "arg": "dockerfile"}`},
		{"devspace.yaml", `{"key": "images[*].image", "profiles": ["child"]}`},
		{"devspace.yaml", `{"list": "profiles"}`},
		{"Tiltfile", `{"list": "images"}`},
		{"Tiltfile", `{"call": "k8s_yaml", "arg": "yaml"}`},
	}
	f.Fuzz(func(t *testing.T, data []byte, which uint8) {
		s := specs[int(which)%len(specs)]
		b := ext.Build(t, s.spec)
		reply := ext.Within(1<<20).ExtractBuilt(t, b, wire.File{Path: s.name, Data: data})
		last := core.LastLine(data)
		for _, v := range reply.Values {
			if v.Line < 1 || v.Line > last {
				t.Fatalf("%s: a value at %s:%d, outside lines 1 to %d\n%q", s.spec, v.File, v.Line, last, data)
			}
		}
	})
}
