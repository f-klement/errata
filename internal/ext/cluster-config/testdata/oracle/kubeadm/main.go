//go:build ignore

// The kubeadm oracle: what kubeadm v1.38.0 holds once it has read each
// case's config. It runs kubeadm config migrate, which decodes every
// document as init --config does, defaults it and writes it again in
// kubeadm.k8s.io/v1beta4, and reads the facts from what it writes. It
// runs in a module of its own beside the kubeadm binary:
//
//	go run main.go <kubeadm> <cases.json> >kubeadm.json
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"sigs.k8s.io/yaml"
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

const empty = "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\nkubernetesVersion: v1.38.0\n---\napiVersion: kubeadm.k8s.io/v1beta4\nkind: InitConfiguration\nnodeRegistration:\n  criSocket: unix:///var/run/containerd/containerd.sock\n  name: node-a\n"

func main() {
	kubeadm := os.Args[1]
	data, err := os.ReadFile(os.Args[2])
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
		out = append(out, result{c, read(kubeadm, c.Files[c.Order[0]])})
	}
	b, _ := json.MarshalIndent(map[string]any{"tool": "kubeadm", "version": "v1.38.0", "defaults": read(kubeadm, empty), "cases": out}, "", " ")
	fmt.Println(string(b))
}

func read(kubeadm, file string) answer {
	dir, err := os.MkdirTemp("", "kubeadm-oracle")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	in, outPath := filepath.Join(dir, "in.yaml"), filepath.Join(dir, "out.yaml")
	if err := os.WriteFile(in, []byte(file), 0o644); err != nil {
		panic(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(kubeadm, "config", "migrate", "--old-config", in, "--new-config", outPath)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return answer{Error: strings.TrimSpace(stderr.String())}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		panic(err)
	}
	a := answer{Facts: map[string][]string{}}
	add := func(fact string, vs ...string) { a.Facts[fact] = append(a.Facts[fact], vs...) }
	for _, doc := range strings.Split(string(data), "\n---\n") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil || m == nil {
			continue
		}
		kind, _ := m["kind"].(string)
		switch kind {
		case "ClusterConfiguration":
			if v, ok := m["kubernetesVersion"].(string); ok {
				add("kubernetes_version", v)
			}
			if n, ok := m["networking"].(map[string]any); ok {
				for _, p := range split(n["podSubnet"]) {
					add("pod_cidr", p)
				}
				for _, p := range split(n["serviceSubnet"]) {
					add("service_cidr", p)
				}
			}
		case "InitConfiguration", "JoinConfiguration":
			if kind == "InitConfiguration" {
				if e, ok := m["localAPIEndpoint"].(map[string]any); ok && e["bindPort"] != nil {
					add("api_server_port", fmt.Sprint(e["bindPort"]))
				}
			}
			reg, _ := m["nodeRegistration"].(map[string]any)
			taints, _ := reg["taints"].([]any)
			for _, t := range taints {
				tm, _ := t.(map[string]any)
				s := fmt.Sprint(tm["key"])
				if v, ok := tm["value"]; ok {
					s += "=" + fmt.Sprint(v)
				}
				add("node_taints", kind+"|"+s+":"+fmt.Sprint(tm["effect"]))
			}
			args, _ := reg["kubeletExtraArgs"].([]any)
			for _, x := range args {
				xm, _ := x.(map[string]any)
				if xm["name"] == "node-labels" {
					for _, p := range split(xm["value"]) {
						add("node_labels", kind+"|"+p)
					}
				}
			}
		}
	}
	return a
}

func split(v any) []string {
	s, _ := v.(string)
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
