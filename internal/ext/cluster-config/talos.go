package clusterconfig

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Talos reads its machine configuration as pkg/machinery v1.14.9 does
// (configloader.NewFromBytes, config/container): every document, with
// yaml.v3, refusing a key it does not know at any depth. The document with
// version v1alpha1 and no kind is the machine and cluster config; a
// document with apiVersion v1alpha1 and a kind is one of the documents
// that take a part of it over. For the node, network, API server and
// component configs the document takes the part whole, in place of the
// v1alpha1 config's (Container.K8sNodeConfig and the rest); each
// RegistryMirrorConfig takes the mirror of its name over, beside the
// v1alpha1 config's other mirrors (Container.RegistryMirrorConfigs).

// talosDocs is the documents of a Talos config: the v1alpha1 config, nil
// when there is none, and the others by kind, each kind's in order.
type talosDocs struct {
	v1alpha1 *core.Node
	byKind   map[string][]*core.Node
}

// readTalos is the documents of t. A document that is no mapping is an
// error, as Talos refuses it.
func readTalos(t *tree) (talosDocs, error) {
	out := talosDocs{byKind: map[string][]*core.Node{}}
	for _, d := range t.docs {
		if d.Shape != core.Mapping {
			return talosDocs{}, t.shapeError(d, "a document", "Talos reads a mapping and refuses the file")
		}
		kind := text(d, "kind")
		if kind == "" {
			out.v1alpha1 = d
			continue
		}
		out.byKind[kind] = append(out.byKind[kind], d)
	}
	return out, nil
}

// talosPart is, for each fact, the document kind that takes the part of
// the v1alpha1 config holding it over, and the path of the fact in each.
var talosPart = map[string]struct {
	kind         string
	docPath, cfg []string
}{
	factPodCIDR: {"KubeNetworkConfig", []string{"podSubnets"}, []string{"cluster", "network", "podSubnets"}},
	factSvcCIDR: {"KubeNetworkConfig", []string{"serviceSubnets"}, []string{"cluster", "network", "serviceSubnets"}},
	factLabels:  {"KubeNodeConfig", []string{"labels"}, []string{"machine", "nodeLabels"}},
	factTaints:  {"KubeNodeConfig", []string{"taints"}, []string{"machine", "nodeTaints"}},
	factPort:    {"KubeAPIServerConfig", []string{"apiPort"}, []string{"cluster", "controlPlane", "localAPIServerPort"}},
}

// talosImages are the components whose image names the Kubernetes
// version: the document kind that takes each over and the image's path in
// the v1alpha1 config.
var talosImages = []struct {
	component, kind string
	cfg             []string
}{
	{"kube-apiserver", "KubeAPIServerConfig", []string{"cluster", "apiServer", "image"}},
	{"kube-controller-manager", "KubeControllerManagerConfig", []string{"cluster", "controllerManager", "image"}},
	{"kube-scheduler", "KubeSchedulerConfig", []string{"cluster", "scheduler", "image"}},
	{"kube-proxy", "KubeProxyConfig", []string{"cluster", "proxy", "image"}},
	{"kubelet", "KubeletConfig", []string{"machine", "kubelet", "image"}},
}

// talosValues is the values of the spec's fact in t, a Talos config.
func talosValues(s spec, t *tree) ([]check.Value, string, error) {
	d, err := readTalos(t)
	if err != nil {
		return nil, "", err
	}
	switch s.fact {
	case factVersion:
		vs, err := talosVersions(t, d)
		return vs, "", err
	case factMirrors:
		vs, err := talosMirrors(t, d)
		return vs, "", err
	}
	if err := talosOverridden(t, d, s.fact); err != nil {
		return nil, "", err
	}
	vs, err := talosPartValues(t, d, s.fact)
	return vs, "", err
}

// talosPartValues is the values of fact, one of the parts a document may
// take over, in d.
func talosPartValues(t *tree, d talosDocs, fact string) ([]check.Value, error) {
	p := talosPart[fact]
	n, err := d.part(t, p.kind, p.docPath, p.cfg)
	if !present(n) || err != nil {
		return nil, err
	}
	switch fact {
	case factPodCIDR, factSvcCIDR:
		return subnets(t, n)
	case factPort:
		return []check.Value{portValue(t, n)}, nil
	case factLabels:
		return labelMap(t, n, strings.Join(p.cfg, "."), "", false)
	}
	return talosTaints(t, n)
}

// part is the node of a fact: at docPath in the document of kind when the
// config holds one, else at cfg in the v1alpha1 config. A second document
// of kind is an error, since Talos takes the first and the plugin does not
// guess which a reader meant.
func (d talosDocs) part(t *tree, kind string, docPath, cfg []string) (*core.Node, error) {
	docs := d.byKind[kind]
	switch {
	case len(docs) > 1:
		return nil, fmt.Errorf("%s:%d: a second %s document; Talos reads the first and the plugin refuses", t.file, docs[1].Line, kind)
	case len(docs) == 1:
		return docs[0].Member(docPath...), nil
	}
	return d.v1alpha1.Member(cfg...), nil
}

// subnets is a value for each CIDR of the list n.
func subnets(t *tree, n *core.Node) ([]check.Value, error) {
	if n.Shape != core.Sequence {
		return nil, t.shapeError(n, "the subnets", "Talos reads a list and refuses the file")
	}
	var out []check.Value
	for _, item := range n.Items {
		if item.Shape != core.Scalar {
			return nil, t.shapeError(item, "a subnet", "Talos reads a string and refuses the file")
		}
		out = append(out, t.value(item, item.Text, true))
	}
	return out, nil
}

// talosTaints is a value for each taint of the mapping n, whose keys are
// the taints' keys and whose values are value:Effect, each written whole
// as key=value:Effect under its key, as the kubelet reads key=:Effect
// for an empty value.
func talosTaints(t *tree, n *core.Node) ([]check.Value, error) {
	if n.Shape != core.Mapping {
		return nil, t.shapeError(n, "the taints", "Talos reads a mapping and refuses the file")
	}
	var out []check.Value
	for i, k := range n.Keys {
		v := n.Vals[i]
		if v.Shape != core.Scalar {
			return nil, t.shapeError(v, "the taint "+core.Quote(k), "Talos reads a string and refuses the file")
		}
		val := t.value(v, k+"="+v.Text, true)
		val.NotLiteral = val.NotLiteral || !strings.Contains(v.Text, ":")
		out = append(out, keyed(val, k))
	}
	return out, nil
}

// talosVersions is the version each component's image names, from the
// document that takes the component over or else the v1alpha1 config.
func talosVersions(t *tree, d talosDocs) ([]check.Value, error) {
	var out []check.Value
	for _, c := range talosImages {
		n, err := d.part(t, c.kind, []string{"image"}, c.cfg)
		if err != nil {
			return nil, err
		}
		if !present(n) {
			continue
		}
		if n.Shape != core.Scalar {
			return nil, t.shapeError(n, "the image of "+c.component, "Talos reads a string and refuses the file")
		}
		out = append(out, when(imageVersion(t, n), c.component))
	}
	return out, nil
}

// talosMirrors is the endpoints of each registry mirror: those of
// machine.registries.mirrors, each mirror of which a RegistryMirrorConfig
// of its name takes over, then those of the RegistryMirrorConfigs.
func talosMirrors(t *tree, d talosDocs) ([]check.Value, error) {
	docs := map[string]bool{}
	for _, doc := range d.byKind["RegistryMirrorConfig"] {
		name := text(doc, "name")
		if docs[name] {
			return nil, fmt.Errorf("%s:%d: a second RegistryMirrorConfig of name %s; Talos refuses the file", t.file, doc.Line, core.Quote(name))
		}
		docs[name] = true
	}
	out, err := v1alpha1Mirrors(t, d, docs)
	if err != nil {
		return nil, err
	}
	for _, doc := range d.byKind["RegistryMirrorConfig"] {
		got, err := endpointList(t, doc.Member("endpoints"), text(doc, "name"), func(n *core.Node) *core.Node { return n.Member("url") })
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// v1alpha1Mirrors is the endpoints of each mirror of the v1alpha1 config
// of d whose name no RegistryMirrorConfig of docs takes over.
func v1alpha1Mirrors(t *tree, d talosDocs, docs map[string]bool) ([]check.Value, error) {
	ms := d.v1alpha1.Member("machine", "registries", "mirrors")
	if present(ms) && ms.Shape != core.Mapping {
		return nil, t.shapeError(ms, "machine.registries.mirrors", "Talos reads a mapping and refuses the file")
	}
	var out []check.Value
	for i, name := range keysOf(mapping(ms)) {
		if docs[name] {
			continue
		}
		got, err := endpointList(t, ms.Vals[i].Member("endpoints"), name, func(n *core.Node) *core.Node { return n })
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// endpointList is a value for each endpoint of the list n, under the
// mirror name, each read from an item by url.
func endpointList(t *tree, n *core.Node, name string, url func(*core.Node) *core.Node) ([]check.Value, error) {
	if !present(n) {
		return nil, nil
	}
	if n.Shape != core.Sequence {
		return nil, t.shapeError(n, "the endpoints of "+core.Quote(name), "Talos reads a list and refuses the file")
	}
	var out []check.Value
	for _, item := range n.Items {
		u := url(item)
		if !present(u) {
			continue
		}
		if u.Shape != core.Scalar {
			return nil, t.shapeError(u, "an endpoint of "+core.Quote(name), "Talos reads a string and refuses the file")
		}
		out = append(out, keyed(t.value(u, u.Text, true), name))
	}
	return out, nil
}

// talosComponents are the paths of the extraArgs of each component in the
// v1alpha1 config, and the document kind that takes the component over.
var talosComponents = map[string]struct {
	kind string
	cfg  []string
}{
	"kube-controller-manager": {"KubeControllerManagerConfig", []string{"cluster", "controllerManager", "extraArgs"}},
	"kube-apiserver":          {"KubeAPIServerConfig", []string{"cluster", "apiServer", "extraArgs"}},
	"kube-proxy":              {"KubeProxyConfig", []string{"cluster", "proxy", "extraArgs"}},
	"kubelet":                 {"KubeletConfig", []string{"machine", "kubelet", "extraArgs"}},
}

// talosOverridden is an error when a component's extraArgs set the flag
// Talos sets from fact: the component reads that one in place of Talos's.
func talosOverridden(t *tree, d talosDocs, fact string) error {
	for _, o := range overrides[fact] {
		c := talosComponents[o.component]
		args, err := d.part(t, c.kind, []string{"extraArgs"}, c.cfg)
		if err != nil {
			return err
		}
		if v := mapping(args).Member(o.flag); present(v) {
			return fmt.Errorf("%s:%d: the extraArgs of %s set --%s, which it reads in place of the %s Talos passes it; errata does not read which of the two holds, so it refuses", t.file, v.Line, o.component, o.flag, fact)
		}
	}
	return nil
}
