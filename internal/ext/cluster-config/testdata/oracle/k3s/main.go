//go:build ignore

// The k3s oracle: what k3s server holds once it has read each case's
// config.yaml and config.yaml.d, through k3s's own pkg/configfilearg and
// the urfave/cli command k3s server parses its flags with. It runs inside
// a checkout of k3s, as cmd/errataoracle/main.go:
//
//	go run ./cmd/errataoracle cases <cases.json> >k3s.json
//	go run ./cmd/errataoracle flags >k3s-flags.json
//	go run ./cmd/errataoracle registries <cases.json> >k3s-registries.json
//
// registries reads each registries.yaml as the agent does, with
// rancher/wharfie's GetPrivateRegistries at the version k3s's go.mod
// names.
//
// Each case runs in a process of its own (one), since the flags of k3s
// server write into package level variables that a second parse would
// add to.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/k3s-io/k3s/pkg/cli/cmds"
	"github.com/k3s-io/k3s/pkg/configfilearg"
	"github.com/k3s-io/k3s/pkg/version"
	"github.com/rancher/wharfie/pkg/registries"
	"github.com/sirupsen/logrus"
	"github.com/urfave/cli/v2"
)

type oracleCase struct {
	Name  string            `json:"name"`
	Order []string          `json:"order"`
	Files map[string]string `json:"files"`
}

type answer struct {
	Error string              `json:"error,omitempty"`
	Flags map[string][]string `json:"flags"`
}

type flagRow struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	List    bool     `json:"list,omitempty"`
	Number  bool     `json:"number,omitempty"`
	Type    string   `json:"type"`
}

func main() {
	logrus.SetOutput(io.Discard)
	switch os.Args[1] {
	case "flags":
		flags()
	case "cases":
		cases(os.Args[2])
	case "one":
		one(os.Args[2])
	case "registries":
		registryCases(os.Args[2])
	}
}

func flags() {
	var rows []flagRow
	for _, f := range cmds.ServerFlags {
		names := f.Names()
		row := flagRow{Name: names[0], Aliases: names[1:], Type: reflect.TypeOf(f).String()}
		switch f.(type) {
		case *cli.StringSliceFlag:
			row.List = true
		case *cli.IntFlag, *cli.Int64Flag, *cli.UintFlag, *cli.Uint64Flag:
			row.Number = true
		}
		rows = append(rows, row)
	}
	out, _ := json.MarshalIndent(map[string]any{"version": version.Version, "flags": rows}, "", " ")
	fmt.Println(string(out))
}

func cases(path string) {
	data, err := os.ReadFile(path)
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
		dir, err := os.MkdirTemp("", "k3s-oracle")
		if err != nil {
			panic(err)
		}
		for name, body := range c.Files {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				panic(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				panic(err)
			}
		}
		cmd := exec.Command(os.Args[0], "one", filepath.Join(dir, c.Order[0]))
		cmd.Env = []string{"PATH=/nonexistent"}
		got, err := cmd.Output()
		var a answer
		if err != nil {
			a.Error = "exit: " + err.Error()
		} else if err := json.Unmarshal(got, &a); err != nil {
			panic(err)
		}
		os.RemoveAll(dir)
		out = append(out, result{c, a})
	}
	b, _ := json.MarshalIndent(map[string]any{"tool": "k3s", "version": version.Version, "cases": out}, "", " ")
	fmt.Println(string(b))
}

// one parses the config file as k3s server does and prints what the
// server command holds for every flag set.
func one(config string) {
	parser := &configfilearg.Parser{
		After:         []string{"server", "agent", "etcd-snapshot:1"},
		ConfigFlags:   []string{"--config", "-c"},
		DefaultConfig: config,
		ValidFlags:    map[string][]cli.Flag{"server": cmds.ServerFlags},
	}
	a := answer{Flags: map[string][]string{}}
	args, err := parser.Parse([]string{"k3s", "server"})
	if err != nil {
		a.Error = "config: " + err.Error()
		print(a)
		return
	}
	app := cmds.NewApp()
	app.DisableSliceFlagSeparator = true
	app.ExitErrHandler = func(*cli.Context, error) {}
	app.Writer, app.ErrWriter = io.Discard, io.Discard
	app.Commands = []*cli.Command{cmds.NewServerCommand(func(c *cli.Context) error {
		for _, f := range cmds.ServerFlags {
			name := f.Names()[0]
			if !c.IsSet(name) {
				continue
			}
			if _, ok := f.(*cli.StringSliceFlag); ok {
				a.Flags[name] = append([]string{}, c.StringSlice(name)...)
				continue
			}
			a.Flags[name] = []string{fmt.Sprint(c.Value(name))}
		}
		return nil
	})}
	if err := app.Run(args); err != nil {
		a.Error = "flags: " + strings.TrimSpace(err.Error())
	}
	print(a)
}

func print(a answer) {
	b, _ := json.Marshal(a)
	fmt.Println(string(b))
}

type registryAnswer struct {
	Error string              `json:"error,omitempty"`
	Facts map[string][]string `json:"facts"`
}

func registryCases(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var cs []oracleCase
	if err := json.Unmarshal(data, &cs); err != nil {
		panic(err)
	}
	type result struct {
		oracleCase
		Answer registryAnswer `json:"answer"`
	}
	var out []result
	for _, c := range cs {
		dir, err := os.MkdirTemp("", "registries-oracle")
		if err != nil {
			panic(err)
		}
		p := filepath.Join(dir, "registries.yaml")
		if err := os.WriteFile(p, []byte(c.Files[c.Order[0]]), 0o644); err != nil {
			panic(err)
		}
		a := registryAnswer{Facts: map[string][]string{}}
		r, err := registries.GetPrivateRegistries(p)
		if err != nil {
			a.Error = err.Error()
		} else {
			var names []string
			for name := range r.Registry.Mirrors {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				for _, ep := range r.Registry.Mirrors[name].Endpoints {
					a.Facts["registry_mirrors"] = append(a.Facts["registry_mirrors"], name+"="+ep)
				}
			}
		}
		os.RemoveAll(dir)
		out = append(out, result{c, a})
	}
	b, _ := json.MarshalIndent(map[string]any{"tool": "k3s-registries", "version": version.Version, "cases": out}, "", " ")
	fmt.Println(string(b))
}
