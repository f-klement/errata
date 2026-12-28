package clusterconfig

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whichever tool and selector errata sends, the
// plugin replies with a reply errata reads, and every value lies inside
// its file: Accept refuses a value on a line the file does not have. The
// file is sent under each tool's own name, and beside a drop in for k3s.
// Planted break: embeddedMirrors placing a mirror at its line in the
// string, not in the file.
func FuzzClusterConfig(f *testing.F) {
	f.Add([]byte(kindYAML), uint8(0))
	f.Add([]byte(k3dYAML), uint8(9))
	f.Add([]byte(kubeadmYAML), uint8(17))
	f.Add([]byte(talosYAML), uint8(30))
	f.Add([]byte("cluster-cidr: 10.1.0.0/16\nnode-label+: [a=b]\nkubelet-arg:\n  cluster-cidr: x\n"), uint8(40))
	f.Add([]byte("mirrors:\n  docker.io:\n    endpoint: [\"https://m\"]\n"), uint8(50))
	f.Add([]byte("{\"kubernetes-version\": \"v1.30.0\", \"cpus\": 2}"), uint8(60))
	f.Add([]byte("registries:\n  config: \"mirrors:\\n  a:\\n    endpoint: [b]\\n\"\n"), uint8(14))
	type entry struct{ spec, path string }
	var entries []entry
	for _, tool := range []struct{ name, path string }{
		{"kind", "kind.yaml"}, {"k3d", "k3d.yaml"}, {"kubeadm", "kubeadm.yaml"}, {"talos", "talos.yaml"},
		{"k3s", "config.yaml"}, {"k3s-registries", "registries.yaml"}, {"minikube", "config.json"},
	} {
		for _, fact := range facts {
			entries = append(entries, entry{`{"tool": "` + tool.name + `", "fact": "` + fact + `"}`, tool.path})
		}
	}
	entries = append(entries, entry{`{"tool": "k3s", "key": "node-label"}`, "config.yaml"}, entry{`{"tool": "minikube", "key": "cpus"}`, "config.json"})
	f.Fuzz(func(t *testing.T, data []byte, which uint8) {
		e := entries[int(which)%len(entries)]
		b := ext.Build(t, e.spec)
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: e.path, Data: data}}
		if e.path == "config.yaml" {
			files = append(files, wire.File{Path: "config.yaml.d/10.yaml", Data: data})
		}
		ext.Within(1<<20).ExtractBuilt(t, b, files...)
	})
}
