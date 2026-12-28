//go:build ignore

// The k3d oracle: what k3d v5.9.0's cluster create holds once it has read
// each case's config: os.ExpandEnv over the file, viper's read, the JSON
// schema of the apiVersion and SimpleConfigFromViper, as
// cmd/util/config.InitViperWithConfigFile and the create command call
// them (that function exits the process on an error, so the oracle makes
// the same calls itself), then registries.config read as
// config.TransformSimpleToClusterConfig reads an embedded one. It runs
// inside a copy of k3d's module, as cmd/errataoracle/main.go, with an
// empty environment, so each $VAR expands to nothing:
//
//	go run ./cmd/errataoracle <cases.json> >k3d.json
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	wharfie "github.com/rancher/wharfie/pkg/registries"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"sigs.k8s.io/yaml"

	"github.com/k3d-io/k3d/v5/pkg/config"
	l "github.com/k3d-io/k3d/v5/pkg/logger"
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
	l.Log().SetOutput(io.Discard)
	logrus.SetOutput(io.Discard)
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
	b, _ := json.MarshalIndent(map[string]any{"tool": "k3d", "version": "v5.9.0", "cases": out}, "", " ")
	fmt.Println(string(b))
}

func read(file string) (a answer) {
	defer func() {
		if p := recover(); p != nil {
			a = answer{Error: fmt.Sprint("panic: ", p)}
		}
	}()
	dir, err := os.MkdirTemp("", "k3d-oracle")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "k3d.yaml")
	if err := os.WriteFile(path, []byte(os.ExpandEnv(file)), 0o644); err != nil {
		panic(err)
	}
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		return answer{Error: "read: " + err.Error()}
	}
	schema, err := config.GetSchemaByVersion(v.GetString("apiVersion"))
	if err != nil {
		return answer{Error: "schema: " + err.Error()}
	}
	if err := config.ValidateSchemaFile(path, schema); err != nil {
		return answer{Error: "validate: " + err.Error()}
	}
	c, err := config.SimpleConfigFromViper(v)
	if err != nil {
		return answer{Error: "simple: " + err.Error()}
	}
	a = answer{Facts: map[string][]string{}}
	add := func(fact string, vs ...string) { a.Facts[fact] = append(a.Facts[fact], vs...) }
	if c.Image != "" {
		add("kubernetes_version", c.Image)
	}
	if c.ExposeAPI.HostPort != "" {
		add("api_server_port", c.ExposeAPI.HostPort)
	}
	for _, x := range c.Options.K3sOptions.ExtraArgs {
		add("args", filters(x.NodeFilters)+x.Arg)
	}
	for _, x := range c.Options.K3sOptions.NodeLabels {
		add("args", filters(x.NodeFilters)+"--node-label="+x.Label)
	}
	if strings.Contains(c.Registries.Config, "\n") {
		var r *wharfie.Registry
		if err := yaml.Unmarshal([]byte(c.Registries.Config), &r); err != nil {
			return answer{Error: "registries: " + err.Error()}
		}
		if r != nil {
			for _, name := range slices.Sorted(mapsKeys(r.Mirrors)) {
				for _, ep := range r.Mirrors[name].Endpoints {
					add("registry_mirrors", name+"="+ep)
				}
			}
		}
	}
	return a
}

func filters(fs []string) string {
	if len(fs) == 0 {
		return ""
	}
	return "nodeFilters " + strings.Join(fs, ", ") + "|"
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
