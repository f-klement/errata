//go:build ignore

// The kind oracle: what kind v0.33.0 holds once it has read each case's
// config, through kind's own loader (pkg/internal/apis/config/encoding)
// and its defaults. A node's kubernetes_version is its image whole; the
// test holds the plugin's tag to it. It reads internal packages of kind, so it runs inside
// a copy of kind's module, as pkg/errataoracle/main.go:
//
//	go run ./pkg/errataoracle <cases.json> >kind.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"sigs.k8s.io/kind/pkg/internal/apis/config/encoding"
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
	b, _ := json.MarshalIndent(map[string]interface{}{
		"tool": "kind", "version": "v0.33.0",
		"defaults": read([]byte("kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n")),
		"cases":    out,
	}, "", " ")
	fmt.Println(string(b))
}

func read(raw []byte) answer {
	c, err := encoding.Parse(raw)
	if err != nil {
		return answer{Error: err.Error()}
	}
	a := answer{Facts: map[string][]string{}}
	a.Facts["pod_cidr"] = split(c.Networking.PodSubnet)
	a.Facts["service_cidr"] = split(c.Networking.ServiceSubnet)
	a.Facts["api_server_port"] = []string{strconv.Itoa(int(c.Networking.APIServerPort))}
	for i, n := range c.Nodes {
		cond := "node " + strconv.Itoa(i) + " (" + string(n.Role) + ")|"
		a.Facts["kubernetes_version"] = append(a.Facts["kubernetes_version"], cond+n.Image)
		keys := make([]string, 0, len(n.Labels))
		for k := range n.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			a.Facts["node_labels"] = append(a.Facts["node_labels"], cond+k+"="+n.Labels[k])
		}
	}
	return a
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
