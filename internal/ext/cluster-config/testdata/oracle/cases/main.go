//go:build ignore

// Writes the cases of the oracle: generated configuration files of one
// tool, which the tool's own loader then reads (../<tool>/main.go). Each
// case is a set of files by name; the first is the file the entry names.
// The cases are seeded, so a run writes the same cases each time:
//
//	go run main.go k3s 1500 >k3s-cases.json
//
// The tools are k3s, k3s-registries, kind, k3d, kubeadm, talos and
// minikube.
package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
)

type oracleCase struct {
	Name  string            `json:"name"`
	Order []string          `json:"order"`
	Files map[string]string `json:"files"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run main.go <tool> <count>")
		os.Exit(2)
	}
	n, err := strconv.Atoi(os.Args[2])
	if err != nil {
		panic(err)
	}
	gen, ok := generators[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, "no generator for", os.Args[1])
		os.Exit(2)
	}
	r := rand.New(rand.NewPCG(97, uint64(len(os.Args[1]))))
	merges = rand.New(rand.NewPCG(9797, uint64(len(os.Args[1]))))
	cases := []oracleCase{}
	for i := range n {
		c := gen(r)
		c.Name = fmt.Sprintf("%s-%04d", os.Args[1], i)
		cases = append(cases, c)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", " ")
	if err := e.Encode(cases); err != nil {
		panic(err)
	}
}

var generators = map[string]func(*rand.Rand) oracleCase{
	"k3s":            k3sCase,
	"k3s-registries": registriesCase,
	"kind":           kindCase,
	"k3d":            k3dCase,
	"kubeadm":        kubeadmCase,
	"talos":          talosCase,
	"minikube":       minikubeCase,
}

// merges draws where a case gets a merge key (<<), apart from the cases'
// own draws, so the cases with none are those of the stream before merge
// keys were added, with the tools' answers unchanged. A merge key is
// written plain, which YAML 1.1 and 1.2 both read as a merge, or quoted,
// which is an ordinary key to both.
var merges *rand.Rand

// merge is one of forms when merges draws one in n, else "".
func merge(n int, forms ...string) string {
	if merges.IntN(n) != 0 {
		return ""
	}
	return pick(merges, forms...)
}

func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

func one(name, body string) oracleCase {
	return oracleCase{Order: []string{name}, Files: map[string]string{name: body}}
}

// k3s

var k3sKeys = []string{"cluster-cidr", "service-cidr", "https-listen-port", "node-label", "node-taint",
	"kube-controller-manager-arg", "kubelet-arg", "kube-apiserver-arg", "token", "t", "cluster-init",
	"write-kubeconfig-mode", "no-such-flag", "cluster-dns", "disable", "data-dir", "d", "node-name"}

func k3sScalar(r *rand.Rand, key string) string {
	switch key {
	case "cluster-cidr", "service-cidr":
		return pick(r, "10.42.0.0/16", "10.99.0.0/16", `"10.42.0.0/16,fd00:42::/56"`, "10.1.0.0/16,10.2.0.0/16", `" 10.7.0.0/16 "`, "''", "yes", "1.10")
	case "https-listen-port":
		return pick(r, "6443", "7443", `"7443"`, "0x1A0B", "06443", "6_443", "7443.0", "'0x1A0B'", "+7443")
	case "node-label":
		return pick(r, "a=b", "tier=web", `"a=b,c=d"`, "on=1", "x", "=y", "'role=db '", "k8s.io/z=1")
	case "node-taint":
		return pick(r, "k=v:NoSchedule", "dedicated:NoExecute", `"a=b:NoSchedule,c=d:PreferNoSchedule"`, "bad", "k=v")
	case "kube-controller-manager-arg":
		return pick(r, "cluster-cidr=10.5.0.0/16", "node-cidr-mask-size=24", "--service-cluster-ip-range=10.6.0.0/16", "v=2")
	case "kubelet-arg":
		return pick(r, "node-labels=x=y", "max-pods=200", "register-with-taints=a=b:NoSchedule", "v=3")
	case "kube-apiserver-arg":
		return pick(r, "service-cluster-ip-range=10.8.0.0/16", "audit-log-maxage=30")
	case "cluster-init":
		return pick(r, "true", "yes", "on", "false", `"true"`)
	}
	return pick(r, "abc", "123", `"q r"`, "0644", "true", "~", "")
}

func k3sValue(r *rand.Rand, key string) string {
	switch r.IntN(12) {
	case 0, 1, 2, 3, 4:
		return " " + k3sScalar(r, key)
	case 5, 6:
		return "\n  - " + k3sScalar(r, key) + "\n  - " + k3sScalar(r, key)
	case 7:
		return " [" + strings.Trim(k3sScalar(r, key), " ") + "]"
	case 8:
		return " []"
	case 9:
		return ""
	case 10:
		// A key under the wrong parent: k3s reads it as part of the value.
		return "\n  " + pick(r, "cluster-cidr", "service-cidr", "node-label") + ": " + k3sScalar(r, "cluster-cidr")
	}
	return "\n  - [" + k3sScalar(r, key) + "]"
}

func k3sFile(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(15) == 0 {
		b.WriteString("---\n")
	}
	used := map[string]bool{}
	for range r.IntN(6) {
		key := pick(r, k3sKeys...)
		if r.IntN(4) == 0 {
			key += "+"
		}
		if used[key] {
			continue
		}
		used[key] = true
		if r.IntN(25) == 0 {
			b.WriteString("# a comment\n")
		}
		fmt.Fprintf(&b, "%s:%s\n", key, k3sValue(r, strings.TrimSuffix(key, "+")))
	}
	// goyaml.v2 into a yaml.MapSlice keeps none of the keys a merge key
	// adds, and drops the key itself.
	b.WriteString(merge(10, "<<: {cluster-cidr: 10.31.0.0/16}\n", "<<: {node-label: [m=1], service-cidr: 10.32.0.0/16}\n",
		"<<: [{token: m}, {https-listen-port: 7444}]\n", "\"<<\": {cluster-cidr: 10.33.0.0/16}\n"))
	if r.IntN(20) == 0 {
		b.WriteString("---\ncluster-cidr: 10.200.0.0/16\n")
	}
	return b.String()
}

func k3sCase(r *rand.Rand) oracleCase {
	c := one("config.yaml", k3sFile(r))
	for _, name := range []string{"05-e.yaml", "10-a.yaml", "20-b.yml", "30-c.YAML", "40-d.txt"} {
		if r.IntN(4) == 0 {
			p := "config.yaml.d/" + name
			c.Order = append(c.Order, p)
			c.Files[p] = k3sFile(r)
		}
	}
	return c
}

// k3s registries.yaml

func registriesCase(r *rand.Rand) oracleCase {
	var b strings.Builder
	if r.IntN(10) == 0 {
		// Under the wrong parent: a registry at the top level.
		b.WriteString("docker.io:\n  endpoint:\n    - https://wrong.example\n")
	}
	if r.IntN(12) != 0 {
		b.WriteString(pick(r, "mirrors:\n", "Mirrors:\n", "mirrors:\n"))
		for range r.IntN(4) {
			name := pick(r, "docker.io", `"*"`, "registry.example.com:5000", "quay.io", "1.5", "ghcr.io")
			fmt.Fprintf(&b, "  %s:\n", name)
			b.WriteString(merge(6, "    <<: {endpoint: [https://merged.example]}\n", "    \"<<\": {endpoint: [https://quoted.example]}\n"))
			switch r.IntN(8) {
			case 0:
				b.WriteString("    endpoint: https://single.example\n")
			case 1:
				b.WriteString("    endpoints:\n      - https://misspelt.example\n")
			case 2:
				b.WriteString("    endpoint: []\n")
			default:
				b.WriteString("    endpoint:\n")
				for range 1 + r.IntN(2) {
					fmt.Fprintf(&b, "      - %s\n", pick(r, "https://mirror.example", `"http://10.0.0.1:5000"`, "https://m2.example/v2", "yes", "0x10"))
				}
			}
			if r.IntN(4) == 0 {
				b.WriteString("    rewrite:\n      \"^library/(.*)\": \"mirrored/$1\"\n")
			}
		}
	}
	if r.IntN(5) == 0 {
		b.WriteString("configs:\n  docker.io:\n    auth:\n      username: u\n")
	}
	if r.IntN(15) == 0 {
		b.WriteString("---\nmirrors:\n  second.io:\n    endpoint: [https://second.example]\n")
	}
	return one("registries.yaml", b.String())
}

// kind

func kindCase(r *rand.Rand) oracleCase {
	var b strings.Builder
	if r.IntN(25) == 0 {
		b.WriteString("---\n---\n")
	}
	b.WriteString(pick(r, "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n", "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n", "apiVersion: kind.x-k8s.io/v1alpha4\nkind: Cluster\n", "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha3\n"))
	if r.IntN(3) != 0 {
		b.WriteString("networking:\n")
		b.WriteString(merge(6, "  <<: {podSubnet: 10.35.0.0/16}\n", "  <<: [{serviceSubnet: 10.36.0.0/16}, {apiServerPort: 7445}]\n"))
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "  podSubnet: %s\n", pick(r, "10.244.0.0/16", "10.9.0.0/16", `"10.9.0.0/16,fd00:10:244::/56"`, "~"))
		}
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "  serviceSubnet: %s\n", pick(r, "10.96.0.0/16", "10.33.0.0/16", "1.5"))
		}
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "  apiServerPort: %s\n", pick(r, "6443", "0", "16443", `"6443"`, "0x1A0B", "06443", "-1", "+16443", "1_6443"))
		}
	}
	if r.IntN(8) == 0 {
		b.WriteString("podSubnet: 10.123.0.0/16\n")
	}
	if r.IntN(2) == 0 {
		b.WriteString("nodes:\n")
		for range 1 + r.IntN(3) {
			fmt.Fprintf(&b, "- role: %s\n", pick(r, "control-plane", "worker"))
			if r.IntN(2) == 0 {
				fmt.Fprintf(&b, "  image: %s\n", pick(r, "kindest/node:v1.31.0", "kindest/node:v1.30.4@sha256:"+strings.Repeat("ab", 32), "kindest/node:latest", "kindest/node", "registry.local:5000/node:v1.29.1"))
			}
			if r.IntN(2) == 0 {
				b.WriteString("  labels:\n")
				for range 1 + r.IntN(2) {
					fmt.Fprintf(&b, "    %s: %s\n", pick(r, "tier", "ingress-ready", "zone", "on"), pick(r, "web", `"true"`, "true", "1", "a b"))
				}
			}
			if r.IntN(6) == 0 {
				b.WriteString("  kubeadmConfigPatches:\n  - |\n    kind: InitConfiguration\n    nodeRegistration:\n      kubeletExtraArgs:\n        node-labels: \"ingress-ready=true\"\n")
			}
		}
	}
	if r.IntN(6) == 0 {
		b.WriteString("kubeadmConfigPatches:\n- |\n  kind: ClusterConfiguration\n  apiServer:\n    extraArgs:\n      v: \"2\"\n")
	}
	if r.IntN(20) == 0 {
		b.WriteString("---\nkind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  podSubnet: 10.250.0.0/16\n")
	}
	return one("kind.yaml", b.String())
}

// k3d

func k3dCase(r *rand.Rand) oracleCase {
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: %s\nkind: Simple\n", pick(r, "k3d.io/v1alpha5", "k3d.io/v1alpha5", "k3d.io/v1alpha4", "K3D.io/v1alpha5"))
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "image: %s\n", pick(r, "rancher/k3s:v1.30.4-k3s1", "docker.io/rancher/k3s:v1.31.2-k3s1", "rancher/k3s:latest", "rancher/k3s:$K3S_TAG", "rancher/k3s"))
	}
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "%s:\n  hostPort: %s\n", pick(r, "kubeAPI", "kubeAPI", "kubeapi", "KubeAPI"), pick(r, `"6550"`, "6550", "0x1996", `"06550"`))
	}
	if r.IntN(2) == 0 {
		b.WriteString("options:\n  k3s:\n")
		if r.IntN(3) != 0 {
			b.WriteString("    extraArgs:\n")
			for range 1 + r.IntN(3) {
				fmt.Fprintf(&b, "      - arg: %s\n", pick(r, "--cluster-cidr=10.118.0.0/17", "--service-cidr=10.119.0.0/17", "--node-taint=k=v:NoSchedule", "--node-label=a=b", "--disable=traefik", "-cluster-cidr=10.3.0.0/16", `"--cluster-cidr=10.4.0.0/16,fd00::/56"`, "--kube-controller-manager-arg=cluster-cidr=10.6.0.0/16", "--https-listen-port=7443", "--cluster-cidr"))
				if r.IntN(2) == 0 {
					fmt.Fprintf(&b, "        nodeFilters:\n          - %s\n", pick(r, "server:*", "agent:0", "all", "server:0"))
				}
			}
		}
		if r.IntN(2) == 0 {
			b.WriteString("    nodeLabels:\n")
			for range 1 + r.IntN(2) {
				fmt.Fprintf(&b, "      - label: %s\n        nodeFilters:\n          - %s\n", pick(r, "foo=bar", "tier=web", "x"), pick(r, "agent:*", "server:0"))
			}
		}
	}
	if r.IntN(3) == 0 {
		b.WriteString("registries:\n  config: |\n    mirrors:\n      docker.io:\n        endpoint:\n          - " + pick(r, "https://mirror.example", "http://k3d-reg:5000", "$MIRROR") + "\n")
	}
	if r.IntN(10) == 0 {
		b.WriteString("clusterCidr: 10.77.0.0/16\n")
	}
	b.WriteString(merge(8, "<<: {image: rancher/k3s:v1.31.2-k3s1}\n", "<<: {kubeAPI: {hostPort: \"6551\"}}\n"))
	return one("k3d.yaml", b.String())
}

// kubeadm

func kubeadmCase(r *rand.Rand) oracleCase {
	v := pick(r, "kubeadm.k8s.io/v1beta3", "kubeadm.k8s.io/v1beta4")
	var b strings.Builder
	if r.IntN(4) != 0 {
		fmt.Fprintf(&b, "apiVersion: %s\nkind: InitConfiguration\n", v)
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "localAPIEndpoint:\n  advertiseAddress: 10.0.0.5\n  bindPort: %s\n", pick(r, "6443", "7443", "0x1A0B", `"7443"`, "07443"))
		}
		b.WriteString("nodeRegistration:\n  criSocket: unix:///var/run/containerd/containerd.sock\n  name: node-a\n")
		switch r.IntN(4) {
		case 0:
			b.WriteString("  taints: []\n")
		case 1:
			b.WriteString("  taints:\n  - key: dedicated\n    value: infra\n    effect: NoSchedule\n  - key: node-role.kubernetes.io/control-plane\n    effect: NoSchedule\n")
		}
		if r.IntN(2) == 0 {
			if v == "kubeadm.k8s.io/v1beta3" {
				fmt.Fprintf(&b, "  kubeletExtraArgs:\n    node-labels: %s\n", pick(r, `"a=b,c=d"`, "tier=web", "yes"))
			} else {
				fmt.Fprintf(&b, "  kubeletExtraArgs:\n  - name: node-labels\n    value: %s\n", pick(r, `"a=b,c=d"`, "tier=web"))
			}
		}
		b.WriteString("---\n")
	}
	fmt.Fprintf(&b, "apiVersion: %s\nkind: ClusterConfiguration\n", v)
	if r.IntN(4) != 0 {
		fmt.Fprintf(&b, "kubernetesVersion: %s\n", pick(r, "v1.38.0", "v1.37.2", "1.38.0", "v1.38", "stable-1.38"))
	} else {
		b.WriteString("kubernetesVersion: v1.38.0\n")
	}
	if r.IntN(3) != 0 {
		b.WriteString("networking:\n")
		b.WriteString(merge(6, "  <<: {podSubnet: 10.37.0.0/16}\n", "  <<: [{serviceSubnet: 10.38.0.0/16}, {podSubnet: 10.39.0.0/16}]\n"))
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "  podSubnet: %s\n", pick(r, "10.244.0.0/16", `"10.244.0.0/16,fd00:10:244::/56"`, "172.20.0.0/16"))
		}
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "  serviceSubnet: %s\n", pick(r, "10.96.0.0/12", "10.100.0.0/16"))
		}
	}
	if r.IntN(8) == 0 {
		// Under the wrong parent: kubeadm warns and passes over it.
		b.WriteString("podSubnet: 10.55.0.0/16\n")
	}
	if r.IntN(6) == 0 {
		if v == "kubeadm.k8s.io/v1beta3" {
			b.WriteString("controllerManager:\n  extraArgs:\n    cluster-cidr: 10.66.0.0/16\n")
		} else {
			b.WriteString("controllerManager:\n  extraArgs:\n  - name: cluster-cidr\n    value: 10.66.0.0/16\n")
		}
	}
	return one("kubeadm.yaml", b.String())
}

// Talos

func talosCase(r *rand.Rand) oracleCase {
	var b strings.Builder
	b.WriteString("version: v1alpha1\nmachine:\n  type: controlplane\n  token: abcdef.0123456789abcdef\n")
	b.WriteString(merge(8, "  <<: {nodeLabels: {merged: x}}\n", "  <<: {nodeTaints: {merged: \"x:NoSchedule\"}}\n"))
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "  kubelet:\n    image: %s\n", pick(r, "ghcr.io/siderolabs/kubelet:v1.35.0", "ghcr.io/siderolabs/kubelet:latest"))
	}
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "  nodeLabels:\n    %s: %s\n", pick(r, "tier", "topology.kubernetes.io/zone"), pick(r, "web", "a", `"1"`))
	}
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "  nodeTaints:\n    %s: %s\n", pick(r, "dedicated", "gpu"), pick(r, "infra:NoSchedule", ":NoExecute", "x:PreferNoSchedule"))
	}
	if r.IntN(3) == 0 {
		b.WriteString("  registries:\n    mirrors:\n      docker.io:\n        endpoints:\n          - https://mirror.example\n")
	}
	if r.IntN(10) == 0 {
		// Under the wrong parent: Talos refuses an unknown key.
		b.WriteString("  podSubnets:\n    - 10.11.0.0/16\n")
	}
	b.WriteString("cluster:\n  controlPlane:\n    endpoint: https://10.0.0.10:6443\n")
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "    localAPIServerPort: %s\n", pick(r, "6443", "7445", "0x1A0B"))
	}
	if r.IntN(2) == 0 {
		b.WriteString("  network:\n")
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "    podSubnets:\n      - %s\n", pick(r, "10.244.0.0/16", "10.12.0.0/16"))
		}
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "    serviceSubnets:\n      - %s\n", pick(r, "10.96.0.0/12", "10.13.0.0/16"))
		}
	}
	if r.IntN(2) == 0 {
		fmt.Fprintf(&b, "  apiServer:\n    image: %s\n", pick(r, "registry.k8s.io/kube-apiserver:v1.35.0", "registry.k8s.io/kube-apiserver:v1.34.2"))
	}
	if r.IntN(5) == 0 {
		b.WriteString("---\napiVersion: v1alpha1\nkind: RegistryMirrorConfig\nname: ghcr.io\nendpoints:\n  - url: https://ghcr-mirror.example\n")
	}
	if r.IntN(5) == 0 {
		b.WriteString("---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  from: doc\n")
	}
	return one("controlplane.yaml", b.String())
}

// minikube

func minikubeCase(r *rand.Rand) oracleCase {
	var parts []string
	for range r.IntN(4) {
		parts = append(parts, fmt.Sprintf("%q: %s", pick(r, "kubernetes-version", "driver", "cpus", "memory", "container-runtime", "Kubernetes-Version"),
			pick(r, `"v1.34.0"`, `"stable"`, "4", "4.0", `"docker"`, "1.30", "true", "null", `"8g"`)))
	}
	// JSON has no merge key: "<<" is a setting minikube does not know.
	if m := merge(8, `"<<": {"driver": "docker"}`); m != "" {
		parts = append(parts, m)
	}
	return one("config.json", "{"+strings.Join(parts, ", ")+"}\n")
}
