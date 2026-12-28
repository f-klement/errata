package clusterconfig

import (
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The tools an entry may name.
const (
	toolKind       = "kind"
	toolK3d        = "k3d"
	toolMinikube   = "minikube"
	toolK3s        = "k3s"
	toolRegistries = "k3s-registries"
	toolKubeadm    = "kubeadm"
	toolTalos      = "talos"
)

// tool is one tool whose file the kind reads.
type tool struct {
	name string
	// lacks names each fact the tool's file does not state, with where the
	// tool takes it from instead.
	lacks map[string]string
	// keyed checks a key of the tool's own, nil for a tool that takes none;
	// keyWord names such a key in a message.
	keyed   func(key string) error
	keyWord string
	dialect dialect
	// values is the values of the spec in one file the tool reads; k3s,
	// which merges several, has none (read).
	values func(s spec, t *tree) ([]check.Value, string, error)
}

// tools are the tools, in the order the reference lists them.
var tools = []*tool{
	{name: toolKind, dialect: dialect12, values: kindValues, lacks: map[string]string{
		factTaints:  "kind sets a node's taints only through a kubeadm patch, which the plugin does not apply",
		factMirrors: "kind sets registry mirrors only through a containerd patch, which the plugin does not apply",
	}},
	{name: toolK3d, dialect: dialect12, values: k3dValues, lacks: map[string]string{}},
	{name: toolMinikube, dialect: jsonText, values: minikubeValues, keyed: checkMinikubeKey, keyWord: "setting", lacks: map[string]string{
		factPodCIDR: "minikube start takes it with --extra-config, which its config file does not hold",
		factSvcCIDR: "minikube start takes it with --service-cluster-ip-range, which its config file does not hold",
		factPort:    "minikube start takes it with --apiserver-port, which its config file does not hold",
		factLabels:  "minikube labels its nodes itself",
		factTaints:  "minikube taints no node from its config file",
		factMirrors: "minikube start takes it with --registry-mirror, which its config file does not hold",
	}},
	{name: toolK3s, dialect: dialect11, keyed: checkK3sKey, keyWord: "flag", lacks: map[string]string{
		factVersion: "k3s's version is the binary's, which config.yaml does not name",
		factMirrors: "k3s reads registry mirrors from registries.yaml; read it with tool k3s-registries",
	}},
	{name: toolRegistries, dialect: dialect11, values: registriesValues, lacks: map[string]string{
		factVersion: "registries.yaml names registries only",
		factPodCIDR: "registries.yaml names registries only",
		factSvcCIDR: "registries.yaml names registries only",
		factPort:    "registries.yaml names registries only",
		factLabels:  "registries.yaml names registries only",
		factTaints:  "registries.yaml names registries only",
	}},
	{name: toolKubeadm, dialect: dialect11, values: kubeadmValues, lacks: map[string]string{
		factMirrors: "kubeadm names an image repository, not mirrors; the container runtime's own config sets them",
	}},
	{name: toolTalos, dialect: dialect12, values: talosValues, lacks: map[string]string{}},
}

// toolNamed is the tool called name, nil for none.
func toolNamed(name string) *tool {
	for _, t := range tools {
		if t.name == name {
			return t
		}
	}
	return nil
}

// toolNames is the names of tools.
func toolNames() []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.name
	}
	return out
}

// read is the values s selects in files, or why there is none (for a reply
// with no value), or the error that makes the rule unknown. A value a
// template file computes is not literal.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	spent := &core.Spent{}
	var vs []check.Value
	why := ""
	if s.tool.name == toolK3s {
		for _, c := range k3sConfigs(files) {
			got, err := s.k3sValues(c, maxBytes, spent)
			if err != nil {
				return nil, "", err
			}
			vs = append(vs, got...)
		}
	} else {
		for _, f := range files {
			t, err := load(f, s.tool.dialect, maxBytes, spent)
			if err != nil {
				return nil, "", err
			}
			got, none, err := s.tool.values(s, t)
			if err != nil {
				return nil, "", err
			}
			vs, why = append(vs, got...), cmpOr(why, none)
		}
	}
	vs, err := templated(files, vs)
	if err != nil {
		return nil, "", err
	}
	out := &output{limit: maxBytes, values: []wire.Value{}}
	if err := out.addAll(vs); err != nil {
		return nil, "", err
	}
	return out.values, s.none(files, why), nil
}

// cmpOr is a, or b when a is empty.
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// none is why the files hold no value of s: why, when a tool said, else
// that they leave it to the tool's default.
func (s spec) none(files []wire.File, why string) string {
	if why != "" {
		return why
	}
	where := "the " + strconv.Itoa(len(files)) + " files set"
	if len(files) == 1 {
		where = files[0].Path + " sets"
	}
	if s.key != "" {
		return where + " no " + s.what() + "; " + s.tool.name + " takes its default"
	}
	return where + " no " + s.fact + "; " + s.tool.name + " takes its default, which its release decides"
}

// templated is vs with each value a template file computes marked not
// literal, file by file (workload.MarkTemplated).
func templated(files []wire.File, vs []check.Value) ([]check.Value, error) {
	for _, f := range files {
		var mine []int
		var of []check.Value
		for i, v := range vs {
			if v.At.File == f.Path {
				mine, of = append(mine, i), append(of, v)
			}
		}
		if len(of) == 0 {
			continue
		}
		marked, err := workload.MarkTemplated(f.Path, f.Data, of)
		if err != nil {
			return nil, err
		}
		for j, i := range mine {
			vs[i] = marked[j]
		}
	}
	return vs, nil
}

// output is the values of one reply, held together to wire.MaxValues and
// max_bytes as errata counts them: each value, and the bytes of its text,
// key and condition.
type output struct {
	limit  int64
	values []wire.Value
	bytes  int64
}

// addAll adds each of vs.
func (o *output) addAll(vs []check.Value) error {
	for _, v := range vs {
		w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
		size := int64(len(v.Text))
		text := v.Text
		w.Text = &text
		if v.HasKey {
			key := v.Key
			w.Key = &key
			size += int64(len(key))
		}
		if v.Condition != "" {
			cond := v.Condition
			w.Condition = &cond
			size += int64(len(cond))
		}
		if len(o.values) >= wire.MaxValues {
			return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files", w.File, w.Line, wire.MaxValues)
		}
		if o.bytes += size; o.bytes > o.limit {
			return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the files, or set max_bytes: higher", w.File, w.Line, o.limit)
		}
		o.values = append(o.values, w)
	}
	return nil
}
