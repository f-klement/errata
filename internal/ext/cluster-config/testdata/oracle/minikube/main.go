//go:build ignore

// The minikube oracle: what minikube v1.39.0's start reads from each
// case's config.json, through viper v1.21.0 as cmd/minikube/cmd/root.go
// sets it up: SetConfigFile, SetConfigType("json"), ReadInConfig, then
// GetString of a setting. It runs in a module of its own that requires
// viper at minikube's version:
//
//	go run main.go <cases.json> >minikube.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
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

var settings = []string{"kubernetes-version", "driver", "cpus", "memory", "container-runtime"}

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
		out = append(out, result{c, read(c.Files[c.Order[0]])})
	}
	b, _ := json.MarshalIndent(map[string]any{"tool": "minikube", "version": "v1.39.0", "cases": out}, "", " ")
	fmt.Println(string(b))
}

func read(file string) answer {
	dir, err := os.MkdirTemp("", "minikube-oracle")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
		panic(err)
	}
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("json")
	if err := v.ReadInConfig(); err != nil {
		return answer{Error: err.Error()}
	}
	a := answer{Facts: map[string][]string{}}
	for _, s := range settings {
		if v.IsSet(s) {
			a.Facts[s] = []string{v.GetString(s)}
		}
	}
	return a
}
