package clusterconfig

import "testing"

// kindYAML is a kind Cluster of two nodes, one with an image and labels.
const kindYAML = `kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
networking:
  podSubnet: "10.9.0.0/16,fd00:10:244::/56"
  serviceSubnet: 10.33.0.0/16
  apiServerPort: 16443
nodes:
- role: control-plane
  image: kindest/node:v1.31.0@sha256:abab
  labels:
    ingress-ready: "true"
- role: worker
`

// kind's facts, each at its line: the node image's tag as its version,
// the CIDRs split at their commas, the port, and each node's labels under
// the node. Planted break: imageTag keeping the digest.
func TestKindFacts(t *testing.T) {
	file := f("kind.yaml", kindYAML)
	holds(t, `{"tool": "kind", "fact": "kubernetes_version"}`, "kind.yaml:9=v1.31.0 {node 0 (control-plane)}", file)
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, "kind.yaml:4=10.9.0.0/16 | kind.yaml:4=fd00:10:244::/56", file)
	holds(t, `{"tool": "kind", "fact": "service_cidr"}`, "kind.yaml:5=10.33.0.0/16", file)
	holds(t, `{"tool": "kind", "fact": "api_server_port"}`, "kind.yaml:6=16443", file)
	holds(t, `{"tool": "kind", "fact": "node_labels"}`, "kind.yaml:11=ingress-ready=ingress-ready=true {node 0 (control-plane)}", file)
}

// A port kind reads otherwise than its text, or refuses as a string, is
// not literal; an image with no tag, or one that names no release, is not
// literal either. Planted break: portValue without the type test.
func TestKindNotLiteral(t *testing.T) {
	head := "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n"
	holds(t, `{"tool": "kind", "fact": "api_server_port"}`, "kind.yaml:4=0x1A0B !", f("kind.yaml", head+"networking:\n  apiServerPort: 0x1A0B\n"))
	holds(t, `{"tool": "kind", "fact": "api_server_port"}`, "kind.yaml:4=6443 !", f("kind.yaml", head+"networking:\n  apiServerPort: \"6443\"\n"))
	holds(t, `{"tool": "kind", "fact": "kubernetes_version"}`, "kind.yaml:5=latest ! {node 0 (worker)} | kind.yaml:6=kindest/node ! {node 1 (control-plane)}",
		f("kind.yaml", head+"nodes:\n- role: worker\n  image: kindest/node:latest\n- image: kindest/node\n"))
}

// A kubeadm patch that names a fact's field, or any JSON 6902 patch, may
// change what kind passes kubeadm, so the fact is unknown; a patch that
// names none leaves it read. The port is kind's own and no patch reaches
// it. Planted break: kindPatched skipping the nodes' patches.
func TestKindPatchesThatMayChangeAFactAreRefused(t *testing.T) {
	labels := `{"tool": "kind", "fact": "node_labels"}`
	file := f("kind.yaml", kindYAML+"  kubeadmConfigPatches:\n  - |\n    kind: JoinConfiguration\n    nodeRegistration:\n      kubeletExtraArgs:\n        node-labels: \"ingress-ready=true\"\n")
	holds(t, labels, "error: kind.yaml:14: a kubeadmConfigPatches entry may change the node_labels", file)
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, "kind.yaml:4=10.9.0.0/16 | kind.yaml:4=fd00:10:244::/56", file)
	json := f("kind.yaml", kindYAML+"kubeadmConfigPatchesJSON6902:\n- {group: kubeadm.k8s.io, version: v1beta3, kind: ClusterConfiguration, patch: \"[]\"}\n")
	holds(t, `{"tool": "kind", "fact": "service_cidr"}`, "error: kind.yaml:14: kubeadmConfigPatchesJSON6902 may change", json)
	holds(t, `{"tool": "kind", "fact": "api_server_port"}`, "kind.yaml:6=16443", json)
}

// kind reads the first document alone, and refuses one of another
// apiVersion or kind, or an empty one. Planted break: kindCluster without
// the FirstDocumentEmpty test.
func TestKindReadsTheFirstDocument(t *testing.T) {
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, "error: kind.yaml: the first document is empty", f("kind.yaml", "---\n---\n"+kindYAML))
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, `error: kind.yaml:1: the first document is apiVersion "kind.x-k8s.io/v1alpha3"`, f("kind.yaml", "apiVersion: kind.x-k8s.io/v1alpha3\nkind: Cluster\n"))
}

// k3dYAML is a k3d Simple config with an image, the API's port, k3s
// flags for some nodes, a node label and a registries.yaml.
const k3dYAML = `apiVersion: k3d.io/v1alpha5
kind: Simple
image: rancher/k3s:v1.30.4-k3s1
kubeAPI:
  hostPort: "6550"
options:
  k3s:
    extraArgs:
      - arg: --cluster-cidr=10.118.0.0/17
        nodeFilters:
          - server:*
      - {arg: --node-taint=k=v:NoSchedule, nodeFilters: [all]}
    nodeLabels:
      - label: foo=bar
        nodeFilters:
          - agent:1
registries:
  config: |
    mirrors:
      docker.io:
        endpoint:
          - https://mirror.example
`

// k3d's facts: the image's tag, the API's host port, the k3s flags of
// extraArgs and nodeLabels under their node filters, and the endpoints
// of registries.config at their lines in the file. Planted break:
// embeddedMirrors without the line offset.
func TestK3dFacts(t *testing.T) {
	file := f("k3d.yaml", k3dYAML)
	holds(t, `{"tool": "k3d", "fact": "kubernetes_version"}`, "k3d.yaml:3=v1.30.4-k3s1", file)
	holds(t, `{"tool": "k3d", "fact": "api_server_port"}`, "k3d.yaml:5=6550", file)
	holds(t, `{"tool": "k3d", "fact": "pod_cidr"}`, "k3d.yaml:9=10.118.0.0/17 {nodeFilters server:*}", file)
	holds(t, `{"tool": "k3d", "fact": "node_taints"}`, "k3d.yaml:12=k=k=v:NoSchedule {nodeFilters all}", file)
	holds(t, `{"tool": "k3d", "fact": "node_labels"}`, "k3d.yaml:14=foo=foo=bar {nodeFilters agent:1}", file)
	holds(t, `{"tool": "k3d", "fact": "registry_mirrors"}`, "k3d.yaml:22=docker.io=https://mirror.example", file)
}

// k3d expands $VAR over the whole file first, so every value of a file
// holding a $ is not literal; a key in another case is refused, since the
// schema or viper reads it; a number for the host port is not literal, as
// the schema reads a string; a registry k3d creates is refused for the
// mirrors. Planted break: k3dValues without the $ test.
func TestK3dExpandsAndFoldsCase(t *testing.T) {
	holds(t, `{"tool": "k3d", "fact": "kubernetes_version"}`, "k3d.yaml:3=v1.30.4-k3s1 !", f("k3d.yaml", k3dYAML+"servers: $N\n"))
	holds(t, `{"tool": "k3d", "fact": "api_server_port"}`, `error: k3d.yaml:3: the key "KubeAPI"`, f("k3d.yaml", "apiVersion: k3d.io/v1alpha5\nkind: Simple\nKubeAPI:\n  hostPort: \"1\"\n"))
	holds(t, `{"tool": "k3d", "fact": "api_server_port"}`, "k3d.yaml:4=6550 !", f("k3d.yaml", "apiVersion: k3d.io/v1alpha5\nkind: Simple\nkubeAPI:\n  hostPort: 6550\n"))
	holds(t, `{"tool": "k3d", "fact": "registry_mirrors"}`, "error: k3d.yaml:23: registries.create makes k3d add a mirror", f("k3d.yaml", k3dYAML+"  create:\n    name: reg\n"))
	holds(t, `{"tool": "k3d", "fact": "pod_cidr"}`, `error: k3d.yaml:6: the arg "--cluster-cidr" takes its value from the next arg`, f("k3d.yaml", "apiVersion: k3d.io/v1alpha5\nkind: Simple\noptions:\n  k3s:\n    extraArgs:\n      - {arg: --cluster-cidr, nodeFilters: [all]}\n      - {arg: 10.1.0.0/16, nodeFilters: [all]}\n"))
}

// k3dLabelsHead is a k3d Simple config open for its first nodeLabels item,
// which falls at line 6.
const k3dLabelsHead = "apiVersion: k3d.io/v1alpha5\nkind: Simple\noptions:\n  k3s:\n    nodeLabels:\n"

// k3dItem is a nodeLabels item of label under the nodeFilters filter.
func k3dItem(label, filter string) string {
	return "      - label: '" + label + "'\n        nodeFilters: ['" + filter + "']\n"
}

// A k3d label is not literal when another arg sets one of its keys,
// whatever their filters: k3d v5.9.0 keeps a node's labels in a map by the
// text before the first = and passes them in map order, so the node does
// not hold them in list order (k3d's transform and NodeCreate, then
// ConfigurationMap of component-base v0.38.0, run in a pod over 4012
// cases). The first four rows are cases that pod found the plugin wrong
// on, each in a file of its own; a key set twice within one arg is
// shadowed in list order as k3s shadows it, distinct keys stay literal,
// and an extraArgs label counts as an arg too. Planted breaks: k3dLabels
// without sharedByArgs; sharedByArgs counting a key once per label rather
// than once per arg, or marking an arg whose keys no other sets.
func TestK3dALabelAnotherArgSetsIsNotLiteral(t *testing.T) {
	spec := `{"tool": "k3d", "fact": "node_labels"}`
	for _, c := range []struct{ name, items, want string }{
		{"c01", k3dItem("a=1", "agent:*") + k3dItem("a=2", "agent:0"),
			"k3d.yaml:6=a=a=1 ! {nodeFilters agent:*} | k3d.yaml:8=a=a=2 ! {nodeFilters agent:0}"},
		{"c04", k3dItem("a=1,b=2", "server:0") + k3dItem("b=3", "server:0"),
			"k3d.yaml:6=a=a=1 ! {nodeFilters server:0} | k3d.yaml:6=b=b=2 ! {nodeFilters server:0} | k3d.yaml:8=b=b=3 ! {nodeFilters server:0}"},
		{"c05", k3dItem("a =2", "server:0") + k3dItem("a=1", "server:0"),
			"k3d.yaml:6=a =a =2 ! {nodeFilters server:0} | k3d.yaml:8=a=a=1 ! {nodeFilters server:0}"},
		{"g2-00150", k3dItem("a=1,b=2", "agent:*") + k3dItem("a=1", "agent:*"),
			"k3d.yaml:6=a=a=1 ! {nodeFilters agent:*} | k3d.yaml:6=b=b=2 ! {nodeFilters agent:*} | k3d.yaml:8=a=a=1 ! {nodeFilters agent:*}"},
		{"one arg", k3dItem("a=1,a=2", "agent:0"),
			"k3d.yaml:6=a=a=1 ! {nodeFilters agent:0} | k3d.yaml:6=a=a=2 {nodeFilters agent:0}"},
		{"distinct keys", k3dItem("a=1", "agent:0") + k3dItem("b=2", "agent:0"),
			"k3d.yaml:6=a=a=1 {nodeFilters agent:0} | k3d.yaml:8=b=b=2 {nodeFilters agent:0}"},
		{"extraArgs", "", "k3d.yaml:6=a=a=1 ! {nodeFilters all} | k3d.yaml:8=a=a=2 ! {nodeFilters agent:0}"},
	} {
		file := k3dLabelsHead + c.items
		if c.items == "" {
			file = "apiVersion: k3d.io/v1alpha5\nkind: Simple\noptions:\n  k3s:\n    extraArgs:\n      - {arg: --node-label=a=1, nodeFilters: [all]}\n    nodeLabels:\n" + k3dItem("a=2", "agent:0")
		}
		t.Run(c.name, func(t *testing.T) { holds(t, spec, c.want, f("k3d.yaml", file)) })
	}
}

// A taint whose key, value or effect has a blank at either end is not
// literal: kubelet v1.38.0 trims none of them and refuses each such
// --register-with-taints at start ("invalid taint spec", "invalid taint
// effect"), run against its release binary. Each form is a file of its
// own, and an empty key is refused too. Planted breaks: taintAsWritten
// without its key, its value, its effect or its empty key test.
func TestK3sAPaddedTaintIsNotLiteral(t *testing.T) {
	for _, c := range []struct{ item, want string }{
		{"k =v:NoSchedule", "k =k =v:NoSchedule !"}, {"k= v:NoSchedule", "k=k= v:NoSchedule !"},
		{"k=v :NoSchedule", "k=k=v :NoSchedule !"}, {"k=v: NoSchedule", "k=k=v: NoSchedule !"},
		{"k :NoSchedule", "k =k :NoSchedule !"}, {":NoSchedule", "=:NoSchedule !"},
		{"k=v:NoSchedule", "k=k=v:NoSchedule"},
	} {
		holds(t, `{"tool": "k3s", "fact": "node_taints"}`, "config.yaml:2="+c.want, f("config.yaml", "node-taint:\n  - '"+c.item+"'\n"))
	}
}

// k3d v5.9.0's transform refuses a nodeLabels or extraArgs item with no
// nodeFilters, or with an empty list of them, when the cluster has more
// than one node, its server load balancer counted (verify 3 of #97, k3d's
// own transform in a pod: c01, c02, c03 and c12), so the plugin refuses
// it unless servers and agents sum to 1 and disableLoadbalancer is true,
// which was read from k3d's source and not run. A filter of [""] labels
// every node (c13). An item filtered to the load balancer alone is on no
// node, which runs no k3s, so its value is not literal (c04). Planted
// breaks: k3dArg without the unfiltered check; k3dArg without the
// loadbalancer mark.
func TestK3dAnItemWithNoNodeFiltersIsRefused(t *testing.T) {
	head := "apiVersion: k3d.io/v1alpha5\nkind: Simple\nservers: 1\nagents: 0\n"
	for _, c := range []struct{ name, file, want string }{
		{"label, no filters", head + "options:\n  k3s:\n    nodeLabels:\n      - label: a=1\n", "error: k3d.yaml:8: the item names no nodeFilters"},
		{"label, []", head + "options:\n  k3s:\n    nodeLabels:\n      - label: a=1\n        nodeFilters: []\n", "error: k3d.yaml:8: the item names no nodeFilters"},
		{"arg, no filters", head + "options:\n  k3s:\n    extraArgs:\n      - arg: --node-label=a=1\n", "error: k3d.yaml:8: the item names no nodeFilters"},
		{"arg, []", head + "options:\n  k3s:\n    extraArgs:\n      - arg: --node-label=a=1\n        nodeFilters: []\n", "error: k3d.yaml:8: the item names no nodeFilters"},
		{"a load balancer", head + "options:\n  k3d:\n    disableLoadbalancer: false\n  k3s:\n    nodeLabels:\n      - label: a=1\n", "error: k3d.yaml:10: the item names no nodeFilters"},
		{"two nodes, no load balancer", "apiVersion: k3d.io/v1alpha5\nkind: Simple\nservers: 1\nagents: 1\noptions:\n  k3d:\n    disableLoadbalancer: true\n  k3s:\n    nodeLabels:\n      - label: a=1\n", "error: k3d.yaml:10: the item names no nodeFilters"},
		{"one node, no load balancer", head + "options:\n  k3d:\n    disableLoadbalancer: true\n  k3s:\n    nodeLabels:\n      - label: a=1\n", "k3d.yaml:10=a=a=1"},
		{"an empty filter", head + "options:\n  k3s:\n    nodeLabels:\n      - label: a=1\n        nodeFilters: ['']\n", "k3d.yaml:8=a=a=1 {nodeFilters }"},
		{"the load balancer alone", head + "options:\n  k3s:\n    nodeLabels:\n      - label: a=1\n        nodeFilters: [loadbalancer]\n", "k3d.yaml:8=a=a=1 ! {nodeFilters loadbalancer}"},
		{"the load balancer and a server", head + "options:\n  k3s:\n    nodeLabels:\n      - label: a=1\n        nodeFilters: [loadbalancer, 'server:0']\n", "k3d.yaml:8=a=a=1 {nodeFilters loadbalancer, server:0}"},
		{"an arg to the load balancer alone", head + "options:\n  k3s:\n    extraArgs:\n      - arg: --node-label=a=1\n        nodeFilters: [loadbalancer]\n", "k3d.yaml:8=a=a=1 ! {nodeFilters loadbalancer}"},
	} {
		t.Run(c.name, func(t *testing.T) { holds(t, `{"tool": "k3d", "fact": "node_labels"}`, c.want, f("k3d.yaml", c.file)) })
	}
}

// A taint kubelet v1.38.0 refuses at start is not literal (verify 3 of
// #97, the release binary): an effect other than NoSchedule,
// PreferNoSchedule and NoExecute, in any other case, empty or followed by
// a second :, and a value holding =. The forms it takes stay literal.
// Planted breaks: taintAsWritten without the effect check; without the =
// check.
func TestK3sATaintTheKubeletRefusesIsNotLiteral(t *testing.T) {
	for _, c := range []struct{ item, want string }{
		{"k=v:Bogus", "k=k=v:Bogus !"}, {"k=v:noschedule", "k=k=v:noschedule !"}, {"k=v:", "k=k=v: !"},
		{"k:NoSchedule:x", "k=k:NoSchedule:x !"}, {"k=v:NoSchedule:", "k=k=v:NoSchedule: !"},
		{"k=a=b:NoSchedule", "k=k=a=b:NoSchedule !"},
		{"k=v:NoSchedule", "k=k=v:NoSchedule"}, {"k=:NoSchedule", "k=k=:NoSchedule"}, {"k:NoSchedule", "k=k:NoSchedule"},
		{"x.io/k=v:NoExecute", "x.io/k=x.io/k=v:NoExecute"}, {"k=v:PreferNoSchedule", "k=k=v:PreferNoSchedule"},
	} {
		holds(t, `{"tool": "k3s", "fact": "node_taints"}`, "config.yaml:2="+c.want, f("config.yaml", "node-taint:\n  - '"+c.item+"'\n"))
	}
}

// kubeadmYAML is an InitConfiguration and a ClusterConfiguration of
// v1beta4.
const kubeadmYAML = `apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  bindPort: 7443
nodeRegistration:
  taints:
  - key: dedicated
    value: infra
    effect: NoSchedule
  - key: node-role.kubernetes.io/control-plane
    effect: NoSchedule
  kubeletExtraArgs:
  - name: node-labels
    value: "a=b,c=d"
---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: v1.38.0
networking:
  podSubnet: 10.244.0.0/16
  serviceSubnet: 10.96.0.0/12
`

// kubeadm's facts, each from the document kubeadm reads it in. Planted
// break: kubeadmTaints writing the value without its =.
func TestKubeadmFacts(t *testing.T) {
	file := f("kubeadm.yaml", kubeadmYAML)
	holds(t, `{"tool": "kubeadm", "fact": "kubernetes_version"}`, "kubeadm.yaml:18=v1.38.0", file)
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, "kubeadm.yaml:20=10.244.0.0/16", file)
	holds(t, `{"tool": "kubeadm", "fact": "service_cidr"}`, "kubeadm.yaml:21=10.96.0.0/12", file)
	holds(t, `{"tool": "kubeadm", "fact": "api_server_port"}`, "kubeadm.yaml:4=7443", file)
	holds(t, `{"tool": "kubeadm", "fact": "node_taints"}`, "kubeadm.yaml:7=dedicated=dedicated=infra:NoSchedule {InitConfiguration} | kubeadm.yaml:10=node-role.kubernetes.io/control-plane=node-role.kubernetes.io/control-plane:NoSchedule {InitConfiguration}", file)
	holds(t, `{"tool": "kubeadm", "fact": "node_labels"}`, "kubeadm.yaml:14=a=a=b {InitConfiguration} | kubeadm.yaml:14=c=c=d {InitConfiguration}", file)
}

// kubeadm init passes over a field it does not know with a warning, so a
// podSubnet at the top of ClusterConfiguration configures nothing; a
// version kubeadm resolves over the network, or refuses, is not literal;
// an extra arg that overrides the fact is refused; v1beta3, which v1.38.0
// refuses, is refused. Planted break: kubeadmValues reading podSubnet at
// the top.
func TestKubeadmWrongParentAndOverrides(t *testing.T) {
	head := "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\n"
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, "no value: sets no pod_cidr", f("kubeadm.yaml", head+"podSubnet: 10.55.0.0/16\n"))
	holds(t, `{"tool": "kubeadm", "fact": "kubernetes_version"}`, "kubeadm.yaml:3=stable-1.38 !", f("kubeadm.yaml", head+"kubernetesVersion: stable-1.38\n"))
	holds(t, `{"tool": "kubeadm", "fact": "kubernetes_version"}`, "kubeadm.yaml:3=v1.38 !", f("kubeadm.yaml", head+"kubernetesVersion: v1.38\n"))
	holds(t, `{"tool": "kubeadm", "fact": "kubernetes_version"}`, "kubeadm.yaml:3=1.38.0 !", f("kubeadm.yaml", head+"kubernetesVersion: 1.38.0\n"))
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, "error: kubeadm.yaml:8: controllerManager.extraArgs sets --cluster-cidr",
		f("kubeadm.yaml", head+"networking:\n  podSubnet: 10.244.0.0/16\ncontrollerManager:\n  extraArgs:\n  - name: cluster-cidr\n    value: 10.66.0.0/16\n"))
	holds(t, `{"tool": "kubeadm", "fact": "node_taints"}`, "no value: sets taints to an empty list",
		f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta4\nkind: InitConfiguration\nnodeRegistration:\n  taints: []\n"))
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, `error: kubeadm.yaml:1: apiVersion "kubeadm.k8s.io/v1beta3", which kubeadm v1.38.0 refuses`, f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta3\nkind: ClusterConfiguration\n"))
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, `error: kubeadm.yaml:1: apiVersion "kubeadm.k8s.io/v1beta2" is no version`, f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta2\nkind: ClusterConfiguration\n"))
}

// talosYAML is a Talos v1alpha1 config and a document that takes its
// node config over.
const talosYAML = `version: v1alpha1
machine:
  type: controlplane
  kubelet:
    image: ghcr.io/siderolabs/kubelet:v1.35.0
  nodeLabels:
    tier: web
  nodeTaints:
    dedicated: infra:NoSchedule
  registries:
    mirrors:
      docker.io:
        endpoints:
          - https://mirror.example
      ghcr.io:
        endpoints:
          - https://old.example
cluster:
  controlPlane:
    endpoint: https://10.0.0.10:6443
    localAPIServerPort: 7445
  network:
    podSubnets:
      - 10.244.0.0/16
  apiServer:
    image: registry.k8s.io/kube-apiserver:v1.35.0
---
apiVersion: v1alpha1
kind: RegistryMirrorConfig
name: ghcr.io
endpoints:
  - url: https://ghcr-mirror.example
`

// Talos's facts, each from the document that holds it. A
// RegistryMirrorConfig takes the mirror of its name over. Planted break:
// talosMirrors keeping the v1alpha1 mirror a document takes over.
func TestTalosFacts(t *testing.T) {
	file := f("controlplane.yaml", talosYAML)
	holds(t, `{"tool": "talos", "fact": "kubernetes_version"}`, "controlplane.yaml:26=v1.35.0 {kube-apiserver} | controlplane.yaml:5=v1.35.0 {kubelet}", file)
	holds(t, `{"tool": "talos", "fact": "pod_cidr"}`, "controlplane.yaml:24=10.244.0.0/16", file)
	holds(t, `{"tool": "talos", "fact": "api_server_port"}`, "controlplane.yaml:21=7445", file)
	holds(t, `{"tool": "talos", "fact": "node_labels"}`, "controlplane.yaml:7=tier=tier=web", file)
	holds(t, `{"tool": "talos", "fact": "node_taints"}`, "controlplane.yaml:9=dedicated=dedicated=infra:NoSchedule", file)
	holds(t, `{"tool": "talos", "fact": "registry_mirrors"}`, "controlplane.yaml:14=docker.io=https://mirror.example | controlplane.yaml:32=ghcr.io=https://ghcr-mirror.example", file)
	holds(t, `{"tool": "talos", "fact": "service_cidr"}`, "no value: sets no service_cidr", file)
}

// A KubeNodeConfig takes the node config over whole: its labels, and no
// taints when it names none, in place of the v1alpha1 config's. Planted
// break: part reading the v1alpha1 config first.
func TestTalosADocumentTakesItsPartOver(t *testing.T) {
	file := f("controlplane.yaml", talosYAML+"---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  from: doc\n")
	holds(t, `{"tool": "talos", "fact": "node_labels"}`, "controlplane.yaml:37=from=from=doc", file)
	holds(t, `{"tool": "talos", "fact": "node_taints"}`, "no value: sets no node_taints", file)
}

// minikube's version, and any setting by its key, read in any case; a
// number is not literal where Go prints it otherwise. Planted break:
// minikubeValues comparing keys by bytes.
func TestMinikube(t *testing.T) {
	file := f("config.json", "{\n  \"Kubernetes-Version\": \"v1.34.0\",\n  \"cpus\": 4.0,\n  \"memory\": \"8g\"\n}\n")
	holds(t, `{"tool": "minikube", "fact": "kubernetes_version"}`, "config.json:2=v1.34.0", file)
	holds(t, `{"tool": "minikube", "key": "cpus"}`, "config.json:3=4.0 !", file)
	holds(t, `{"tool": "minikube", "key": "memory"}`, "config.json:4=8g", file)
	holds(t, `{"tool": "minikube", "key": "driver"}`, "no value: config.json sets no setting \"driver\"", file)
}

// An item of a comma separated list with a blank at either end is not
// literal: kubeadm v1.38.0 refuses such a podSubnet (kubeadm config
// validate), and kind passes its podSubnet to kubeadm. Nor is a label with
// a blank at either end of its key or its value, which the kubelet trims
// (ConfigurationMap of component-base v0.38.0, run in a pod): kubeadm
// passes node-labels to it as written, and kind joins its labels into one
// --node-labels. Planted breaks: cidrValues without padded; labelAsWritten
// without its padded tests, or either one; labelMap not joined for kind.
func TestAPaddedListItemIsNotLiteral(t *testing.T) {
	cluster := "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\n"
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, "kubeadm.yaml:4= 10.1.0.0/16 ! | kubeadm.yaml:4=10.2.0.0/16",
		f("kubeadm.yaml", cluster+"networking:\n  podSubnet: ' 10.1.0.0/16,10.2.0.0/16'\n"))
	holds(t, `{"tool": "kubeadm", "fact": "node_labels"}`, "kubeadm.yaml:6=a=a=1 {InitConfiguration} | kubeadm.yaml:6= b= b=2 ! {InitConfiguration}",
		f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta4\nkind: InitConfiguration\nnodeRegistration:\n  kubeletExtraArgs:\n  - name: node-labels\n    value: 'a=1, b=2'\n"))
	for _, c := range []struct{ item, want string }{{"a = 1", "a =a = 1 !"}, {"a= 1", "a=a= 1 !"}, {"a =1", "a =a =1 !"}} {
		holds(t, `{"tool": "kubeadm", "fact": "node_labels"}`, "kubeadm.yaml:6="+c.want+" {InitConfiguration}",
			f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta4\nkind: InitConfiguration\nnodeRegistration:\n  kubeletExtraArgs:\n  - name: node-labels\n    value: '"+c.item+"'\n"))
	}
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, "kind.yaml:4=10.1.0.0/16  ! | kind.yaml:4=fd00::/56",
		f("kind.yaml", "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  podSubnet: '10.1.0.0/16 ,fd00::/56'\n"))
	holds(t, `{"tool": "kind", "fact": "node_labels"}`, "kind.yaml:6= a= a= 1 ! {node 0 (control-plane)} | kind.yaml:6=b=b= 2 ! {node 0 (control-plane)} | kind.yaml:6=c =c =3 ! {node 0 (control-plane)} | kind.yaml:6=d=d=4 {node 0 (control-plane)}",
		f("kind.yaml", kindNode+"    labels: {\" a\": \" 1\", b: \" 2\", \"c \": \"3\", d: \"4\"}\n"))
}

// kindNode is a kind config of one control plane node, open for the
// node's next key.
const kindNode = "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n  - role: control-plane\n    image: kindest/node:v1.35.0\n"

// A kind label whose key holds a comma or =, or whose value holds a comma,
// is not literal: kind joins the labels into one --node-labels, and the
// kubelet splits it on commas and each item at its first =, so a: "1,b=2"
// labels the node a=1 and b=2 (ConfigurationMap of component-base v0.38.0,
// run in a pod). An = in the value stays in it, and an empty key the
// kubelet refuses. Planted breaks: labelAsWritten without its comma test of
// the value, without its key test, or without its empty key test.
func TestAKindLabelTheKubeletSplitsIsNotLiteral(t *testing.T) {
	spec := `{"tool": "kind", "fact": "node_labels"}`
	holds(t, spec, "kind.yaml:6=a=a=1,b=2 ! {node 0 (control-plane)}", f("kind.yaml", kindNode+"    labels: {a: \"1,b=2\"}\n"))
	holds(t, spec, "kind.yaml:6=a=b=a=b=1 ! {node 0 (control-plane)} | kind.yaml:6=c,d=c,d=2 ! {node 0 (control-plane)}", f("kind.yaml", kindNode+"    labels: {\"a=b\": \"1\", \"c,d\": \"2\"}\n"))
	holds(t, spec, "kind.yaml:6=e=e=1=2 {node 0 (control-plane)} | kind.yaml:6===1 ! {node 0 (control-plane)}", f("kind.yaml", kindNode+"    labels: {e: \"1=2\", \"\": \"1\"}\n"))
}

// A merge key (<<) is merged as kubeadm and kind merge it, a key the
// mapping writes itself taking precedence: kubeadm v1.38.0 and kind v0.33.0
// held these in the oracle's corpora. Planted break: none of the plugin's;
// it holds the reading of errata's YAML reader, which k3s alone departs from.
func TestAMergeKeyIsMergedByKubeadmAndKind(t *testing.T) {
	cluster := "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\n"
	holds(t, `{"tool": "kubeadm", "fact": "pod_cidr"}`, "kubeadm.yaml:4=10.37.0.0/16", f("kubeadm.yaml", cluster+"networking:\n  <<: {podSubnet: 10.37.0.0/16}\n"))
	holds(t, `{"tool": "kind", "fact": "pod_cidr"}`, "kind.yaml:5=10.244.0.0/16",
		f("kind.yaml", "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  <<: {podSubnet: 10.35.0.0/16}\n  podSubnet: 10.244.0.0/16\n"))
}

// A label whose key a later label of the same flag sets again is not
// literal: the kubelet holds the last value of a key, so "a=1,a" labels
// the node a with the empty value (ConfigurationMap of component-base
// v0.38.0, run in a pod). kind writes a node's labels in an order the
// plugin does not know, so each label whose key the kubelet sets twice is
// not literal there, and a label on two nodes stays literal on each.
// Planted breaks: k3sFact, kubeadmLabels or kindLabels without its
// shadowed call; shadowedByLater marking nothing; shadowedByAny counting
// each key once.
func TestALabelSetAgainIsNotLiteral(t *testing.T) {
	holds(t, `{"tool": "k3s", "fact": "node_labels"}`, "config.yaml:1=a=a=1 ! | config.yaml:1=a=a=2 | config.yaml:1=b=b=1 ! | config.yaml:1=b=b !",
		f("config.yaml", "node-label: [a=1, a=2, b=1, b]\n"))
	holds(t, `{"tool": "kubeadm", "fact": "node_labels"}`, "kubeadm.yaml:6=a=a=1 ! {InitConfiguration} | kubeadm.yaml:6=a=a=2 {InitConfiguration}",
		f("kubeadm.yaml", "apiVersion: kubeadm.k8s.io/v1beta4\nkind: InitConfiguration\nnodeRegistration:\n  kubeletExtraArgs:\n  - name: node-labels\n    value: 'a=1,a=2'\n"))
	spec := `{"tool": "kind", "fact": "node_labels"}`
	holds(t, spec, "kind.yaml:6=a=a=1,b=2 ! {node 0 (control-plane)} | kind.yaml:6=b=b=3 ! {node 0 (control-plane)} | kind.yaml:6=c=c=4 {node 0 (control-plane)}",
		f("kind.yaml", kindNode+"    labels: {a: \"1,b=2\", b: \"3\", c: \"4\"}\n"))
	holds(t, spec, "kind.yaml:6= a= a=1 ! {node 0 (control-plane)} | kind.yaml:6=a=a=2 ! {node 0 (control-plane)}",
		f("kind.yaml", kindNode+"    labels: {\" a\": \"1\", a: \"2\"}\n"))
	holds(t, spec, "kind.yaml:6=a=a=1 {node 0 (control-plane)} | kind.yaml:8=a=a=1 {node 1 (worker)}",
		f("kind.yaml", kindNode+"    labels: {a: \"1\"}\n  - role: worker\n    labels: {a: \"1\"}\n"))
}
