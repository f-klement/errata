package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "cluster-config", Config: ready}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// k3sConfig is a k3s server's config with a drop in, and registries.yaml
// its mirrors.
const (
	k3sConfig  = "cluster-cidr: 10.42.0.0/16\nservice-cidr: 10.43.0.0/16\nnode-label:\n  - tier=web\n"
	k3sDropIn  = "node-label+:\n  - zone=a\n"
	registries = "mirrors:\n  docker.io:\n    endpoint:\n      - https://mirror.example\n"
	kindConfig = "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n- role: control-plane\n  image: kindest/node:v1.31.0\n- role: worker\n  image: kindest/node:v1.31.0\n"
)

// ready are the ready-made rules docs/reference.md gives: the pod and
// service CIDRs of k3s differ, every mirror is reached over HTTPS, the
// drop ins add the zone label, and every kind node runs one version.
const ready = `checks:
  - id: cidrs-differ
    reason: a pod CIDR that is also the service CIDR routes services to pods
    scope: repo
    extract:
      pods: {cluster-config: {file: k3s/config.yaml, tool: k3s, fact: pod_cidr}}
      services: {cluster-config: {file: k3s/config.yaml, tool: k3s, fact: service_cidr}}
    assert: pods.all(p, !(p in services))
  - id: mirrors-over-https
    reason: a mirror over plain HTTP serves images anyone on the way can change
    scope: repo
    extract:
      mirrors: {cluster-config: {file: k3s/registries.yaml, tool: k3s-registries, fact: registry_mirrors}}
    assert: mirrors.all(m, m.startsWith("https://"))
  - id: zone-labelled
    reason: the scheduler spreads by zone only on nodes that carry the label
    scope: repo
    extract:
      labels: {cluster-config: {file: k3s/config.yaml, tool: k3s, fact: node_labels}}
    assert: labels.exists(l, l == "zone=a")
  - id: kind-one-version
    reason: kind nodes of two versions test a skew no release ships
    scope: repo
    extract:
      versions: {cluster-config: {file: kind.yaml, tool: kind, fact: kubernetes_version}}
    assert: versions.all(v, v == versions[0])
`

// files is a repository the ready-made rules hold on.
func files() map[string]string {
	return map[string]string{
		"k3s/config.yaml": k3sConfig, "k3s/config.yaml.d/10-zone.yaml": k3sDropIn,
		"k3s/registries.yaml": registries, "kind.yaml": kindConfig,
	}
}

// errata runs the built plugin from the lock's pin, and the ready-made
// rules hold on configs that keep them; each fails on its own break,
// naming the file and line: a service CIDR equal to the pod CIDR, a mirror
// over HTTP, the drop in that adds the zone removed, a kind node of
// another version. The drop in is found by the k3s entry's search, not
// named by the rule. Planted breaks: Version left at its default, which
// the lock's 0.1.0 refused; describe declaring no search for k3s.
func TestTheReadyMadeRulesHold(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, files())); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for _, c := range []struct{ file, old, new, rule, at string }{
		{"k3s/config.yaml", "service-cidr: 10.43.0.0/16", "service-cidr: 10.42.0.0/16", "cidrs-differ", "k3s/config.yaml:1"},
		{"k3s/registries.yaml", "https://mirror", "http://mirror", "mirrors-over-https", "k3s/registries.yaml:4"},
		{"k3s/config.yaml.d/10-zone.yaml", "zone=a", "rack=a", "zone-labelled", "k3s/config.yaml"},
		{"kind.yaml", "v1.31.0\n- role: worker\n  image: kindest/node:v1.31.0", "v1.31.0\n- role: worker\n  image: kindest/node:v1.30.0", "kind-one-version", "kind.yaml:7"},
	} {
		broken := files()
		broken[c.file] = strings.Replace(broken[c.file], c.old, c.new, 1)
		code, out := plug.Check(t, plug.Repo(t, broken))
		if code != cli.ExitErrata || !strings.Contains(out, "FALSE "+c.rule) || !strings.Contains(out, c.at) || strings.Count(out, "FALSE") != 1 {
			t.Errorf("%s: exit %d, want only %s false, naming %s:\n%s", c.new, code, c.rule, c.at, out)
		}
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file. Planted break: load passing over a file whose
// parse failed.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	broken := files()
	broken["k3s/config.yaml.d/20-bad.yaml"] = "node-label: [\n"
	code, out := plug.Check(t, plug.Repo(t, broken))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "k3s/config.yaml.d/20-bad.yaml") {
		t.Fatalf("exit %d, want 1 with the rules unknown, naming the drop in:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The refusal is the host's, core.CheckSource,
// whose own tests and the cfn plugin's witness it; this test holds that it
// covers the cluster-config kind's files too.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "registries.yaml")
	plugintest.Write(t, outside, registries, 0o644)
	fs := files()
	fs["errata.yaml"] = strings.Replace(ready, "file: k3s/registries.yaml", "file: ../registries.yaml", 1)
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	fs = files()
	delete(fs, "k3s/registries.yaml")
	root := plug.Repo(t, fs)
	if err := os.Symlink(outside, filepath.Join(root, "k3s", "registries.yaml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
