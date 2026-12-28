//go:build ignore

// The Talos oracle: what Talos's machinery v1.14.9 holds once it has
// loaded each case's machine config with configloader.NewFromBytes, read
// through the config Provider the machine's controllers read: the
// document that takes a part over, else the v1alpha1 config. It runs
// inside a copy of the machinery module, as cmd/errataoracle/main.go:
//
//	go run ./cmd/errataoracle <cases.json> >talos.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
)

type oracleCase struct {
	Name  string            `json:"name"`
	Order []string          `json:"order"`
	Files map[string]string `json:"files"`
}

type answer struct {
	Error string              `json:"error,omitempty"`
	Facts map[string][]string `json:"facts"`
}

// empty is a config that states none of the facts. It has a
// cluster.network, since Talos defaults the subnets only below one.
const empty = "version: v1alpha1\nmachine:\n  type: controlplane\n  token: abcdef.0123456789abcdef\ncluster:\n  controlPlane:\n    endpoint: https://10.0.0.10:6443\n  network:\n    dnsDomain: cluster.local\n"

func main() {
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var cs []oracleCase
	if err := json.Unmarshal(data, &cs); err != nil {
		panic(err)
	}
	type result struct {
		oracleCase
		Answer answer `json:"answer"`
	}
	var out []result
	for _, c := range cs {
		out = append(out, result{c, read([]byte(c.Files[c.Order[0]]))})
	}
	b, _ := json.MarshalIndent(map[string]any{"tool": "talos", "version": "v1.14.9", "defaults": read([]byte(empty)), "cases": out}, "", " ")
	fmt.Println(string(b))
}

func read(raw []byte) (a answer) {
	defer func() {
		if p := recover(); p != nil {
			a = answer{Error: fmt.Sprint("panic: ", p)}
		}
	}()
	cfg, err := configloader.NewFromBytes(raw)
	if err != nil {
		return answer{Error: err.Error()}
	}
	a = answer{Facts: map[string][]string{}}
	add := func(fact string, vs ...string) { a.Facts[fact] = append(a.Facts[fact], vs...) }
	if n := cfg.K8sNetworkConfig(); n != nil {
		for _, p := range n.PodCIDRs() {
			add("pod_cidr", p.String())
		}
		for _, p := range n.ServiceCIDRs() {
			add("service_cidr", p.String())
		}
	}
	if s := cfg.K8sAPIServerConfig(); s != nil {
		add("api_server_port", strconv.Itoa(s.APIPort()))
		add("kubernetes_version", "kube-apiserver|"+s.Image())
	}
	if s := cfg.K8sControllerManagerConfig(); s != nil {
		add("kubernetes_version", "kube-controller-manager|"+s.Image())
	}
	if s := cfg.K8sSchedulerConfig(); s != nil {
		add("kubernetes_version", "kube-scheduler|"+s.Image())
	}
	if s := cfg.K8sProxyConfig(); s != nil {
		add("kubernetes_version", "kube-proxy|"+s.Image())
	}
	if s := cfg.K8sKubeletConfig(); s != nil {
		add("kubernetes_version", "kubelet|"+s.Image())
	}
	if n := cfg.K8sNodeConfig(); n != nil {
		for _, k := range slices.Sorted(keys(n.Labels())) {
			add("node_labels", k+"="+n.Labels()[k])
		}
		for _, k := range slices.Sorted(keys(n.Taints())) {
			add("node_taints", k+"="+n.Taints()[k])
		}
	}
	ms := cfg.RegistryMirrorConfigs()
	for _, name := range slices.Sorted(keys(ms)) {
		for _, ep := range ms[name].Endpoints() {
			add("registry_mirrors", name+"="+ep.Endpoint())
		}
	}
	return a
}

func keys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
