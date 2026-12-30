// Command tiltstub is the oracle of the devloop kind's Tiltfile reader:
// for each Tiltfile named on the command line, one line of JSON with what
// Tilt 0.38.0's Starlark gives each parameter of each call of the
// functions the reader knows. It loads the file as Tilt's starkit does,
// with go.starlark.net at the version Tilt pins and Tilt's file options,
// and unpacks each call's arguments with starlark.UnpackArgs and the
// parameter lists of Tilt's functions, so a value is what the function
// would receive. It runs nothing of Tilt itself but fail(), which stops
// the file as Tilt's does. An entry is [line, call, parameter, type,
// value] for each parameter a call passes, line being the line of the
// call's parenthesis. A file Starlark refuses is
// {"refused": ...}, its reason after "compile: " when it does not parse or
// resolve, and after "run: " when it fails as it runs.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// fileOptions are Tilt's (internal/tiltfile/starkit/environment.go).
var fileOptions = &syntax.FileOptions{Set: true, GlobalReassign: true, Recursion: true, TopLevelControl: true, While: true}

// signatures are Tilt's parameter lists, as its unpackArgs calls name them.
var signatures = map[string][]string{
	"docker_build": {"ref", "context", "build_args?", "dockerfile??", "dockerfile_contents?", "cache?", "live_update?",
		"match_in_env_vars?", "ignore?", "only?", "entrypoint?", "container_args?", "target?", "ssh?", "secret?", "network?",
		"extra_tag?", "cache_from?", "pull?", "platform?", "extra_hosts?"},
	"custom_build": {"ref", "command", "deps", "tag?", "disable_push?", "skips_local_docker?", "live_update?",
		"match_in_env_vars?", "ignore?", "entrypoint?", "container_args?", "command_bat_val", "outputs_image_ref_to",
		"command_bat", "image_deps", "env?", "dir?"},
	"k8s_yaml": {"yaml", "allow_duplicates?"},
	"helm":     {"paths", "name?", "namespace?", "values?", "set?", "kube_version?", "skip_crds?"},
	"k8s_resource": {"workload?", "new_name?", "port_forwards?", "extra_pod_selectors?", "trigger_mode?", "resource_deps?",
		"objects?", "auto_init?", "pod_readiness?", "links?", "labels?", "discovery_strategy?"},
}

type result struct {
	Entries [][]string `json:"entries"`
	Refused string     `json:"refused,omitempty"`
}

func main() {
	for _, path := range os.Args[1:] {
		out, _ := json.Marshal(load(path))
		fmt.Println(string(out))
	}
}

func load(path string) result {
	data, err := os.ReadFile(path)
	if err != nil {
		return result{Refused: err.Error()}
	}
	r := result{Entries: [][]string{}}
	predeclared := starlark.StringDict{}
	for name, params := range signatures {
		predeclared[name] = starlark.NewBuiltin(name, stub(name, params, &r))
	}
	predeclared["fail"] = starlark.NewBuiltin("fail", fail)
	thread := &starlark.Thread{Name: "tiltfile"}
	_, prog, err := starlark.SourceProgramOptions(fileOptions, "Tiltfile", data, predeclared.Has)
	if err != nil {
		return result{Refused: "compile: " + firstLine(err)}
	}
	if _, err := prog.Init(thread, predeclared); err != nil {
		return result{Refused: "run: " + firstLine(err)}
	}
	return r
}

func stub(name string, params []string, r *result) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		values := make([]starlark.Value, len(params))
		pairs := make([]any, 0, 2*len(params))
		for i, p := range params {
			pairs = append(pairs, p, &values[i])
		}
		if err := starlark.UnpackArgs(name, args, kwargs, pairs...); err != nil {
			return nil, err
		}
		line := fmt.Sprint(thread.CallFrame(1).Pos.Line)
		for i, v := range values {
			if v == nil {
				continue
			}
			p := trim(params[i])
			for _, e := range flat(v) {
				r.Entries = append(r.Entries, []string{line, name, p, e[0], e[1]})
			}
		}
		return starlark.None, nil
	}
}

// fail is Tilt's fail(): it stops the file with its message.
func fail(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var msg string
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "msg", &msg); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("fail: %s", msg)
}

func trim(p string) string {
	for len(p) > 0 && p[len(p)-1] == '?' {
		p = p[:len(p)-1]
	}
	return p
}

// flat is v as the reader reads it: each item of a list or a tuple, or v
// itself, each with its type and its value: a string's Go string, any
// other's Starlark text.
func flat(v starlark.Value) [][2]string {
	var items []starlark.Value
	switch l := v.(type) {
	case *starlark.List:
		for i := 0; i < l.Len(); i++ {
			items = append(items, l.Index(i))
		}
	case starlark.Tuple:
		items = l
	default:
		items = []starlark.Value{v}
	}
	out := make([][2]string, len(items))
	for i, it := range items {
		if s, ok := it.(starlark.String); ok {
			out[i] = [2]string{"string", string(s)}
		} else {
			out[i] = [2]string{it.Type(), it.String()}
		}
	}
	return out
}

func firstLine(err error) string {
	s := err.Error()
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}
	return s
}
