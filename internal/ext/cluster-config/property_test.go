package clusterconfig

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// placed is a config of each tool with one value marked by @, the line
// the reply must place it at, and the entry that reads it.
var placed = []struct{ tool, path, spec, config string }{
	{"k3s", "config.yaml", `{"tool": "k3s", "fact": "pod_cidr"}`, "token: x\ncluster-cidr: @10.42.0.0/16\n"},
	{"k3s-registries", "registries.yaml", `{"tool": "k3s-registries", "fact": "registry_mirrors"}`, "mirrors:\n  docker.io:\n    endpoint:\n      - @https://m.example\n"},
	{"kind", "kind.yaml", `{"tool": "kind", "fact": "service_cidr"}`, "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  serviceSubnet: @10.96.0.0/12\n"},
	{"k3d", "k3d.yaml", `{"tool": "k3d", "fact": "registry_mirrors"}`, "apiVersion: k3d.io/v1alpha5\nkind: Simple\nregistries:\n  config: |\n    mirrors:\n      a.io:\n        endpoint:\n          - @https://m.example\n"},
	{"kubeadm", "kubeadm.yaml", `{"tool": "kubeadm", "fact": "pod_cidr"}`, "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\nnetworking:\n  podSubnet: @10.244.0.0/16\n"},
	{"talos", "talos.yaml", `{"tool": "talos", "fact": "node_labels"}`, "version: v1alpha1\nmachine:\n  nodeLabels:\n    tier: @web\n"},
	{"minikube", "config.json", `{"tool": "minikube", "fact": "kubernetes_version"}`, "{\n  \"driver\": \"docker\",\n  \"kubernetes-version\": @\"v1.30.0\"\n}\n"},
}

// Every value lies inside its file, on the line it is written on,
// whatever comes before it: comments or blank lines, and CRLF line ends.
// The oracle counts the line of the offset the value was written at with
// lineend, as every built in reader counts lines. Planted break: k3dMirrors
// placing a mirror at registries.config's line.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := rapid.SampledFrom(placed).Draw(t, "config")
		eol := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "eol")
		var b strings.Builder
		pad := []string{"", "# note", "   "}
		if c.tool == "minikube" {
			pad = []string{"", "   "}
		}
		for range rapid.IntRange(0, 4).Draw(t, "pad") {
			b.WriteString(rapid.SampledFrom(pad).Draw(t, "line") + eol)
		}
		head, _, _ := strings.Cut(c.config, "@")
		line := lineend.Line([]byte(b.String()), b.Len()) + strings.Count(head, "\n")
		b.WriteString(strings.ReplaceAll(strings.Replace(c.config, "@", "", 1), "\n", eol))
		data := b.String()
		got := ext.Extract(t, c.spec, accepttest.File(c.path, data))
		if len(got.Values) != 1 || got.Values[0].Line != line {
			t.Fatalf("%s: got %s, want one value at line %d\n%q", c.spec, shown(got), line, data)
		}
	})
}
