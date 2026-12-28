package clusterconfig

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// kubeadm reads its config as kubeadm v1.38.0 does (kubeadm config
// migrate and init --config): every document, each turned into JSON with
// sigs.k8s.io/yaml, which reads YAML 1.1, and decoded by its apiVersion
// and kind. kubeadm.k8s.io/v1beta4 holds InitConfiguration,
// JoinConfiguration and ClusterConfiguration; v1.38.0 refuses v1beta3,
// which older releases read, and names the release that migrates it. A
// field the decoder does not know is a warning for init, which passes over
// it, so a key under the wrong parent configures nothing. A component's
// extra args are a list of name and value.

// kubeadmVersions are the apiVersions of kubeadm's config that kubeadm
// v1.38.0 reads.
var kubeadmVersions = []string{"kubeadm.k8s.io/v1beta4"}

// kubeadmVersionTag is a version kubeadm holds as written: semantic, with
// all three numbers and the v. kubeadm refuses v1.38, which names no
// release, and holds 1.38.0 as v1.38.0.
var kubeadmVersionTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]*)?$`)

// kubeadmDoc is one document of kubeadm's config the plugin reads.
type kubeadmDoc struct {
	kind string
	node *core.Node
}

// kubeadmDocs is the documents of t of kubeadm's own group, by kind. A
// kind twice is an error, since which one kubeadm reads is its to say, and
// a document of kubeadm's group at a version kubeadm v1.38.0 does not
// read, such as v1beta2, is one too: kubeadm refuses it.
func kubeadmDocs(t *tree) (map[string]kubeadmDoc, error) {
	out := map[string]kubeadmDoc{}
	for _, d := range t.docs {
		if d.Shape != core.Mapping {
			return nil, t.shapeError(d, "a document", "kubeadm reads a mapping and refuses the file")
		}
		v, k := text(d, "apiVersion"), text(d, "kind")
		group, _, _ := strings.Cut(v, "/")
		switch {
		case k == "KubeProxyConfiguration":
		case group != "kubeadm.k8s.io":
			continue
		case v == "kubeadm.k8s.io/v1beta3":
			return nil, fmt.Errorf("%s:%d: apiVersion %s, which kubeadm v1.38.0 refuses; migrate it with kubeadm v1.36's config migrate to %s", t.file, d.Line, core.Quote(v), quoted(kubeadmVersions))
		case !contains(kubeadmVersions, v):
			return nil, fmt.Errorf("%s:%d: apiVersion %s is no version kubeadm v1.38.0 reads; it reads %s", t.file, d.Line, core.Quote(v), quoted(kubeadmVersions))
		}
		if _, twice := out[k]; twice {
			return nil, fmt.Errorf("%s:%d: a second %s; which one kubeadm reads is its to say, so the plugin refuses", t.file, d.Line, k)
		}
		out[k] = kubeadmDoc{kind: k, node: d}
	}
	return out, nil
}

// contains reports whether xs holds x.
func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// kubeadmValues is the values of the spec's fact in t, a kubeadm config.
func kubeadmValues(s spec, t *tree) ([]check.Value, string, error) {
	docs, err := kubeadmDocs(t)
	if err != nil {
		return nil, "", err
	}
	if err := kubeadmOverridden(t, docs, s.fact); err != nil {
		return nil, "", err
	}
	cc := docs["ClusterConfiguration"].node
	switch s.fact {
	case factVersion:
		return kubeadmVersion(t, cc)
	case factPodCIDR, factSvcCIDR:
		field := map[string]string{factPodCIDR: "podSubnet", factSvcCIDR: "serviceSubnet"}[s.fact]
		n := cc.Member("networking", field)
		if !present(n) {
			return nil, "", nil
		}
		if n.Shape != core.Scalar {
			return nil, "", t.shapeError(n, "networking."+field, "kubeadm reads a string and refuses the file")
		}
		return cidrValues(t, n, ""), "", nil
	case factPort:
		n := docs["InitConfiguration"].node.Member("localAPIEndpoint", "bindPort")
		if !present(n) {
			return nil, "", nil
		}
		return []check.Value{portValue(t, n)}, "", nil
	}
	return kubeadmNodes(t, docs, s.fact)
}

// kubeadmVersion is ClusterConfiguration's kubernetesVersion. A version
// that names no release, such as stable-1.38, which kubeadm resolves over
// the network, is not literal, and so is v1.38, which kubeadm refuses.
func kubeadmVersion(t *tree, cc *core.Node) ([]check.Value, string, error) {
	n := cc.Member("kubernetesVersion")
	if !present(n) {
		return nil, "", nil
	}
	v := t.value(n, n.Text, true)
	v.NotLiteral = v.NotLiteral || !kubeadmVersionTag.MatchString(n.Text)
	return []check.Value{v}, "", nil
}

// kubeadmNodes is the labels or the taints the InitConfiguration and the
// JoinConfiguration register their node with.
func kubeadmNodes(t *tree, docs map[string]kubeadmDoc, fact string) ([]check.Value, string, error) {
	var out []check.Value
	empty := ""
	for _, kind := range []string{"InitConfiguration", "JoinConfiguration"} {
		d, ok := docs[kind]
		if !ok {
			continue
		}
		reg := d.node.Member("nodeRegistration")
		var got []check.Value
		var err error
		if fact == factLabels {
			got, err = kubeadmLabels(t, d, reg)
		} else {
			got, err = kubeadmTaints(t, kind, reg)
			if n := reg.Member("taints"); present(n) && n.Shape == core.Sequence && len(n.Items) == 0 {
				empty = t.file + "'s " + kind + " sets taints to an empty list, so kubeadm taints the node with none"
			}
		}
		if err != nil {
			return nil, "", err
		}
		out = append(out, got...)
	}
	return out, empty, nil
}

// kubeadmLabels is the labels of the kubelet's --node-labels in reg, the
// nodeRegistration of d, each under its key and holding for d's kind.
func kubeadmLabels(t *tree, d kubeadmDoc, reg *core.Node) ([]check.Value, error) {
	held, err := extraArg(t, reg.Member("kubeletExtraArgs"), "node-labels")
	if err != nil {
		return nil, err
	}
	var out []check.Value
	for _, n := range held {
		lit := t.literal(n, true)
		for _, p := range splitList(n.Text) {
			out = append(out, when(pairValue(factLabels, p, check.Location{File: t.file, Line: n.Line}, lit), d.kind))
		}
	}
	shadowedByLater(out)
	return out, nil
}

// kubeadmTaints is the taints of reg's taints list, each written
// key=value:effect under its key and holding for kind.
func kubeadmTaints(t *tree, kind string, reg *core.Node) ([]check.Value, error) {
	list := reg.Member("taints")
	if !present(list) {
		return nil, nil
	}
	if list.Shape != core.Sequence {
		return nil, t.shapeError(list, "nodeRegistration.taints", "kubeadm reads a list and refuses the file")
	}
	var out []check.Value
	for _, item := range list.Items {
		if item.Shape != core.Mapping {
			return nil, t.shapeError(item, "a taint", "kubeadm reads a mapping and refuses the file")
		}
		out = append(out, when(kubeadmTaint(t, item), kind))
	}
	return out, nil
}

// kubeadmTaint is the taint item of t, a mapping, written whole as
// key=value:effect, or key:effect without a value, at its key's line and
// under its key. It is literal when its key, value and effect are.
func kubeadmTaint(t *tree, item *core.Node) check.Value {
	k, v, e := item.Member("key"), item.Member("value"), item.Member("effect")
	lit := t.literal(k, true) && t.literal(e, true) && (!present(v) || t.literal(v, true))
	taint := text(item, "key")
	if present(v) {
		taint += "=" + v.Text
	}
	taint += ":" + text(item, "effect")
	line := item.Line
	if present(k) {
		line = k.Line
	}
	return keyed(check.Value{Text: taint, At: check.Location{File: t.file, Line: line}, NotLiteral: !lit}, text(item, "key"))
}

// extraArg is the values of the flag name in args, the extraArgs of a
// component: each item of the list whose name is name.
func extraArg(t *tree, args *core.Node, name string) ([]*core.Node, error) {
	if !present(args) {
		return nil, nil
	}
	if args.Shape != core.Sequence {
		return nil, t.shapeError(args, "extraArgs", "kubeadm v1beta4 reads a list of name and value and refuses the file")
	}
	var out []*core.Node
	for _, item := range args.Items {
		if text(item, "name") != name {
			continue
		}
		v := item.Member("value")
		if !present(v) {
			continue
		}
		if err := scalarOr(t, v, name); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// scalarOr is an error when v, the value of the extra arg name, is no
// scalar.
func scalarOr(t *tree, v *core.Node, name string) error {
	if v.Shape != core.Scalar {
		return t.shapeError(v, "the extra arg "+name, "kubeadm reads a string and refuses the file")
	}
	return nil
}

// kubeadmComponents are the documents and paths of the components'
// extraArgs that may override a fact (overrides), and the kubelet's.
var kubeadmComponents = map[string][]string{
	"kube-controller-manager": {"ClusterConfiguration", "controllerManager", "extraArgs"},
	"kube-apiserver":          {"ClusterConfiguration", "apiServer", "extraArgs"},
}

// kubeadmOverridden is an error when docs override fact: an extraArgs of
// a component that sets the flag kubeadm sets from the fact, a
// KubeProxyConfiguration that sets clusterCIDR for the pod CIDR, and
// --register-with-taints for the taints. Each component reads that value
// in place of kubeadm's.
func kubeadmOverridden(t *tree, docs map[string]kubeadmDoc, fact string) error {
	for _, o := range overrides[fact] {
		if err := componentOverride(t, docs, o, fact); err != nil {
			return err
		}
	}
	if p := docs["KubeProxyConfiguration"].node.Member("clusterCIDR"); fact == factPodCIDR && present(p) {
		return fmt.Errorf("%s:%d: KubeProxyConfiguration sets clusterCIDR, which kube-proxy reads in place of the pod_cidr kubeadm passes it; errata does not read which of the two holds, so it refuses", t.file, p.Line)
	}
	if fact != factTaints {
		return nil
	}
	for _, kind := range []string{"InitConfiguration", "JoinConfiguration"} {
		held, err := extraArg(t, docs[kind].node.Member("nodeRegistration", "kubeletExtraArgs"), "register-with-taints")
		if err != nil {
			return err
		}
		if len(held) > 0 {
			return fmt.Errorf("%s:%d: kubeletExtraArgs sets --register-with-taints, which the kubelet reads in place of the taints kubeadm passes it; errata does not read which of the two holds, so it refuses", t.file, held[0].Line)
		}
	}
	return nil
}

// componentOverride is an error when the extraArgs of o's component in
// docs set o's flag, which the component reads in place of fact.
func componentOverride(t *tree, docs map[string]kubeadmDoc, o override, fact string) error {
	path, ok := kubeadmComponents[o.component]
	if !ok {
		return nil
	}
	held, err := extraArg(t, docs[path[0]].node.Member(path[1:]...), o.flag)
	if err != nil {
		return err
	}
	if len(held) > 0 {
		return fmt.Errorf("%s:%d: %s.extraArgs sets --%s of %s, which it reads in place of the %s kubeadm passes it; errata does not read which of the two holds, so it refuses", t.file, held[0].Line, path[1], o.flag, o.component, fact)
	}
	return nil
}
