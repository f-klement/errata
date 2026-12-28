package clusterconfig

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// kind reads its config as sigs.k8s.io/kind v0.33.0 does
// (pkg/internal/apis/config/encoding.Parse): the first document, with
// yaml.v3, whose apiVersion must be kind.x-k8s.io/v1alpha4 and kind
// Cluster, decoded with every field known, so kind refuses a key it does
// not name. A node's Kubernetes version is its image's tag; a node with no
// image, and a field left out, take kind's defaults. kind generates the
// kubeadm config of each node from the Cluster, then applies the
// kubeadmConfigPatches of the cluster and of the node, which may set the
// same facts: a patch that may is an error, since the plugin applies none.

const (
	kindAPIVersion = "kind.x-k8s.io/v1alpha4"
	kindKind       = "Cluster"
)

// kindNeedles are, for each fact a kubeadm patch can change, the names a
// patch that changes it writes: a merge patch names the field or a field
// above it. A patch that holds a \ may spell a name with an escape, so it
// counts as naming every one.
var kindNeedles = map[string][]string{
	factVersion: {"ClusterConfiguration", "kubernetesVersion"},
	factPodCIDR: {"networking", "podSubnet", "controllerManager", "extraArgs", "cluster-cidr", "clusterCIDR", "KubeProxyConfiguration"},
	factSvcCIDR: {"networking", "serviceSubnet", "apiServer", "controllerManager", "extraArgs", "service-cluster-ip-range"},
	factLabels:  {"nodeRegistration", "kubeletExtraArgs", "node-labels"},
}

// kindValues is the values of the spec's fact in t, a kind config.
func kindValues(s spec, t *tree) ([]check.Value, string, error) {
	c, err := kindCluster(t)
	if err != nil {
		return nil, "", err
	}
	if err := kindPatched(t, c, s.fact); err != nil {
		return nil, "", err
	}
	switch s.fact {
	case factVersion:
		return kindVersions(t, c)
	case factLabels:
		return kindLabels(t, c)
	case factPort:
		n := c.Member("networking", "apiServerPort")
		if !present(n) {
			return nil, "", nil
		}
		return []check.Value{portValue(t, n)}, "", nil
	}
	field := map[string]string{factPodCIDR: "podSubnet", factSvcCIDR: "serviceSubnet"}[s.fact]
	n := c.Member("networking", field)
	if !present(n) {
		return nil, "", nil
	}
	if n.Shape != core.Scalar {
		return nil, "", t.shapeError(n, "networking."+field, "kind reads a string and refuses the file")
	}
	return cidrValues(t, n, ""), "", nil
}

// portValue is the port n, a scalar of t, written where the tool reads a
// number: one written as a string, which yaml.v3 refuses to load as one, is
// not literal.
func portValue(t *tree, n *core.Node) check.Value {
	v := t.value(n, n.Text, false)
	v.NotLiteral = v.NotLiteral || n.Type != core.TypeNumber
	return v
}

// cidrValues is a value for each CIDR of the comma separated list n, a
// scalar of t, holding under cond.
func cidrValues(t *tree, n *core.Node, cond string) []check.Value {
	var out []check.Value
	for _, p := range splitList(n.Text) {
		v := t.value(n, p, true)
		v.NotLiteral = v.NotLiteral || padded(p)
		out = append(out, when(v, cond))
	}
	return out
}

// kindCluster is the Cluster of t: its first document, which kind refuses
// unless it is a mapping of apiVersion kindAPIVersion and kind Cluster.
func kindCluster(t *tree) (*core.Node, error) {
	if len(t.docs) == 0 || yaml11.FirstDocumentEmpty(t.data) {
		return nil, fmt.Errorf("%s: the first document is empty, and kind refuses a config of no apiVersion", t.file)
	}
	c := t.docs[0]
	if c.Shape != core.Mapping {
		return nil, t.shapeError(c, "the first document", "kind reads a Cluster and refuses the file")
	}
	if v, k := text(c, "apiVersion"), text(c, "kind"); v != kindAPIVersion || k != kindKind {
		return nil, fmt.Errorf("%s:%d: the first document is apiVersion %s, kind %s, where kind reads apiVersion %s, kind %s and refuses any other", t.file, c.Line, core.Quote(v), core.Quote(k), kindAPIVersion, kindKind)
	}
	return c, nil
}

// kindNodes is the nodes of c, with the condition each value of a node
// holds under: the node, by its place and role.
func kindNodes(t *tree, c *core.Node) ([]*core.Node, []string, error) {
	ns := c.Member("nodes")
	if !present(ns) {
		return nil, nil, nil
	}
	if ns.Shape != core.Sequence {
		return nil, nil, t.shapeError(ns, "nodes", "kind reads a list and refuses the file")
	}
	conds := make([]string, len(ns.Items))
	for i, n := range ns.Items {
		if n.Shape != core.Mapping {
			return nil, nil, t.shapeError(n, "a node", "kind reads a mapping and refuses the file")
		}
		conds[i] = "node " + strconv.Itoa(i) + " (" + cmpOr(text(n, "role"), "control-plane") + ")"
	}
	return ns.Items, conds, nil
}

// kindVersions is the Kubernetes version of each node of c that names its
// image: the image's tag.
func kindVersions(t *tree, c *core.Node) ([]check.Value, string, error) {
	nodes, conds, err := kindNodes(t, c)
	if err != nil {
		return nil, "", err
	}
	var out []check.Value
	for i, n := range nodes {
		img := n.Member("image")
		if !present(img) {
			continue
		}
		out = append(out, when(imageVersion(t, img), conds[i]))
	}
	return out, "", nil
}

// kindLabels is the labels of each node of c.
func kindLabels(t *tree, c *core.Node) ([]check.Value, string, error) {
	nodes, conds, err := kindNodes(t, c)
	if err != nil {
		return nil, "", err
	}
	var out []check.Value
	for i, n := range nodes {
		got, err := labelMap(t, n.Member("labels"), "labels", conds[i], true)
		if err != nil {
			return nil, "", err
		}
		shadowedByAny(got)
		out = append(out, got...)
	}
	return out, "", nil
}

// labelMap is a value for each label of the mapping m of t, written at,
// under its key and holding under cond. When joined, the tool passes the
// labels to the kubelet joined into one --node-labels (kind's
// hashMapLabelsToCommaSeparatedLabels), so a label the kubelet holds
// otherwise is not literal (labelAsWritten).
func labelMap(t *tree, m *core.Node, at, cond string, joined bool) ([]check.Value, error) {
	if !present(m) {
		return nil, nil
	}
	if m.Shape != core.Mapping {
		return nil, t.shapeError(m, at, "the tool reads a mapping and refuses the file")
	}
	var out []check.Value
	for i, k := range m.Keys {
		v := m.Vals[i]
		if v.Shape != core.Scalar {
			return nil, t.shapeError(v, at+"."+k, "the tool reads a string and refuses the file")
		}
		val := t.value(v, k+"="+v.Text, true)
		val.NotLiteral = val.NotLiteral || joined && !labelAsWritten(k, v.Text)
		out = append(out, when(keyed(val, k), cond))
	}
	return out, nil
}

// kindPatched is an error when a kubeadm patch of c may change fact:
// a merge patch that names one of the fact's needles, and any JSON 6902
// patch, which may replace a document whole.
func kindPatched(t *tree, c *core.Node, fact string) error {
	needles, ok := kindNeedles[fact]
	if !ok {
		return nil
	}
	holders := []*core.Node{c}
	nodes, _, err := kindNodes(t, c)
	if err != nil {
		return err
	}
	holders = append(holders, nodes...)
	for _, h := range holders {
		if j := h.Member("kubeadmConfigPatchesJSON6902"); present(j) {
			return fmt.Errorf("%s:%d: kubeadmConfigPatchesJSON6902 may change the %s kind passes kubeadm, and errata applies no patch, so it refuses", t.file, j.Line, fact)
		}
		if n := patchNaming(h.Member("kubeadmConfigPatches"), needles); n != nil {
			return fmt.Errorf("%s:%d: a kubeadmConfigPatches entry may change the %s kind passes kubeadm, and errata applies no patch, so it refuses", t.file, n.Line, fact)
		}
	}
	return nil
}

// patchNaming is the first patch of the list p that may name one of
// needles: one that is no string, holds a \ that may escape one, or holds
// one. nil when there is none.
func patchNaming(p *core.Node, needles []string) *core.Node {
	if !present(p) {
		return nil
	}
	for _, n := range listNodes(p) {
		if n.Shape != core.Scalar || strings.Contains(n.Text, `\`) || containsAny(n.Text, needles) {
			return n
		}
	}
	return nil
}

// containsAny reports whether s holds one of needles.
func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// versionTag is a tag that names a release: v1.31.0, 1.31 or v1.30.4-k3s1,
// where latest and stable name whatever is newest when the image is pulled.
var versionTag = regexp.MustCompile(`^v?[0-9]+\.[0-9]+(\.[0-9]+)?([-+.][0-9A-Za-z.+-]*)?$`)

// imageVersion is the Kubernetes version the image img, a scalar of t,
// names: its tag, literal when it names a release. An image with no tag,
// one pinned by digest alone, or one whose tag names no release, such as
// latest, is not literal: the version is whatever it was built from.
func imageVersion(t *tree, img *core.Node) check.Value {
	tag := imageTag(img.Text)
	v := t.value(img, tag, true)
	if tag == "" {
		v.Text = img.Text
		v.NotLiteral = true
	}
	v.NotLiteral = v.NotLiteral || !versionTag.MatchString(tag)
	return v
}

// imageTag is the tag of the image reference ref, "" for none: what comes
// after the last : of the last name, before any @digest.
func imageTag(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	last := ref[strings.LastIndexByte(ref, '/')+1:]
	_, tag, ok := strings.Cut(last, ":")
	if !ok {
		return ""
	}
	return tag
}
