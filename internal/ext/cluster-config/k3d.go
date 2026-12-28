package clusterconfig

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// k3d reads its config as k3d v5.9.0's cluster create does
// (cmd/util/config.InitViperWithConfigFile, config.SimpleConfigFromViper):
// it expands $VAR and ${VAR} in the whole file with os.ExpandEnv, checks
// the result against the JSON schema of its apiVersion, which names each
// key in its case and refuses any other at most levels, and loads it with
// viper, which reads keys in any case. apiVersion is k3d.io/v1alpha5, or
// an older one k3d migrates, and kind Simple. The flags of
// options.k3s.extraArgs and the labels of options.k3s.nodeLabels are k3s's
// own, each for the nodes its nodeFilters name, and registries.config is a
// registries.yaml k3d hands each node.

// k3dVersions are the apiVersions whose Simple config has the fields the
// plugin reads, in lower case as k3d compares them.
var k3dVersions = []string{"k3d.io/v1alpha5", "k3d.io/v1alpha4"}

// k3dValues is the values of the spec's fact in t, a k3d config. Every
// value of a file that holds a $ is not literal: os.ExpandEnv may change
// any of them, and the file's structure with it.
func k3dValues(s spec, t *tree) ([]check.Value, string, error) {
	c, err := k3dSimple(t)
	if err != nil {
		return nil, "", err
	}
	vs, err := k3dFact(t, c, s.fact)
	if bytes.ContainsRune(t.data, '$') {
		for i := range vs {
			vs[i].NotLiteral = true
		}
	}
	return vs, "", err
}

// k3dFact is the values of fact in c, the Simple config of t.
func k3dFact(t *tree, c *core.Node, fact string) ([]check.Value, error) {
	switch fact {
	case factVersion:
		img, err := k3dMember(t, c, "image")
		if !present(img) || err != nil {
			return nil, err
		}
		return []check.Value{imageVersion(t, img)}, nil
	case factPort:
		return k3dPort(t, c)
	case factMirrors:
		return k3dMirrors(t, c)
	}
	args, err := k3dArgs(t, c)
	if err != nil {
		return nil, err
	}
	if fact == factLabels {
		return k3dLabels(args)
	}
	return k3sFact(args, fact)
}

// k3dLabels is the labels of args, each under its arg's nodeFilters. k3d
// v5.9.0 does not pass its nodeLabels in list order: for each node it
// keeps them in a map keyed by the text before the first = (the later
// item replacing the earlier), and appends a --node-label for each entry
// in Go's map order, after the extraArgs. Which value a node holds for a
// key two args set then depends on that order and on whether their
// filters meet, which the plugin does not resolve. So every label of an
// arg is not literal when another arg sets one of its keys, whatever the
// filters of either (sharedByArgs); within one arg the kubelet still
// holds the last value of a key (shadowedByLater).
func k3dLabels(args []arg) ([]check.Value, error) {
	byArg, err := argFactValues(args, factLabels)
	if err != nil {
		return nil, err
	}
	sharedByArgs(byArg)
	out := slices.Concat(byArg...)
	shadowedByLater(out)
	return out, nil
}

// sharedByArgs marks not literal every label of an arg of byArg, the
// labels of each arg, when another arg sets any of its kubelet keys.
func sharedByArgs(byArg [][]check.Value) {
	keys := make([][]string, len(byArg))
	count := map[string]int{}
	for i, vs := range byArg {
		for _, v := range vs {
			keys[i] = append(keys[i], kubeletKeys(v.Text)...)
		}
		slices.Sort(keys[i])
		keys[i] = slices.Compact(keys[i])
		for _, k := range keys[i] {
			count[k]++
		}
	}
	for i, vs := range byArg {
		if slices.ContainsFunc(keys[i], func(k string) bool { return count[k] > 1 }) {
			for j := range vs {
				vs[j].NotLiteral = true
			}
		}
	}
}

// k3dSimple is the Simple config of t: its first document, a mapping of
// an apiVersion k3d reads it as (k3dVersions) and kind Simple, in any case.
func k3dSimple(t *tree) (*core.Node, error) {
	if len(t.docs) == 0 || t.docs[0].Shape != core.Mapping {
		return nil, fmt.Errorf("%s: the first document is no mapping, and k3d refuses the file", t.file)
	}
	c := t.docs[0]
	v, k := strings.ToLower(text(c, "apiVersion")), strings.ToLower(text(c, "kind"))
	if !k3dHas(v) || k != "simple" {
		return nil, fmt.Errorf("%s:%d: the config is apiVersion %s, kind %s, where the plugin reads kind Simple of apiVersion %s", t.file, c.Line, core.Quote(v), core.Quote(k), quoted(k3dVersions))
	}
	return c, nil
}

// k3dHas reports whether v is one of k3dVersions.
func k3dHas(v string) bool {
	for _, w := range k3dVersions {
		if v == w {
			return true
		}
	}
	return false
}

// k3dMember is the value of key in the mapping n of t. A key of n that is
// key in another case is an error: the schema refuses it, or viper reads
// it as key, and which of the two holds is k3d's to say.
func k3dMember(t *tree, n *core.Node, key string) (*core.Node, error) {
	if n == nil || n.Shape != core.Mapping {
		return nil, nil
	}
	for i, k := range n.Keys {
		if k != key && strings.EqualFold(k, key) {
			return nil, fmt.Errorf("%s:%d: the key %s is %s in another case; k3d's schema or viper reads it apart from the plugin, so it refuses", t.file, keyLine(n.Vals[i]), core.Quote(k), core.Quote(key))
		}
	}
	return n.Member(key), nil
}

// k3dPath is the node at keys below n, read with k3dMember.
func k3dPath(t *tree, n *core.Node, keys ...string) (*core.Node, error) {
	for _, k := range keys {
		var err error
		if n, err = k3dMember(t, n, k); err != nil || n == nil {
			return nil, err
		}
	}
	return n, nil
}

// decimalPort is a port as Docker publishes one: decimal digits, no sign,
// no leading zero.
var decimalPort = regexp.MustCompile(`^[1-9][0-9]*$`)

// k3dPort is kubeAPI.hostPort, the port k3d publishes the API server on.
// The schema reads a string, so a number is not literal, and a string that
// is not the decimal Docker publishes is not literal either.
func k3dPort(t *tree, c *core.Node) ([]check.Value, error) {
	n, err := k3dPath(t, c, "kubeAPI", "hostPort")
	if !present(n) || err != nil {
		return nil, err
	}
	v := t.value(n, n.Text, true)
	v.NotLiteral = v.NotLiteral || n.Type != core.TypeString || !decimalPort.MatchString(n.Text)
	return []check.Value{v}, nil
}

// k3dArgs is the k3s flags c writes for its nodes: each arg of
// options.k3s.extraArgs written --name=value, and each label of
// options.k3s.nodeLabels as a --node-label, each holding for the nodes its
// nodeFilters name. An arg written --name alone takes the next arg as its
// value, which the plugin does not follow: that is an error when name is a
// flag a fact reads.
func k3dArgs(t *tree, c *core.Node) ([]arg, error) {
	k3s, err := k3dPath(t, c, "options", "k3s")
	if err != nil {
		return nil, err
	}
	single, err := k3dOneNode(t, c)
	if err != nil {
		return nil, err
	}
	var out []arg
	for _, list := range []struct{ key, field string }{{"extraArgs", "arg"}, {"nodeLabels", "label"}} {
		items, err := k3dMember(t, k3s, list.key)
		if err != nil {
			return nil, err
		}
		for _, item := range listNodes(orEmpty(items)) {
			a, ok, err := k3dArg(t, item, list.field, single)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// orEmpty is n, or an empty list when n is left out.
func orEmpty(n *core.Node) *core.Node {
	if !present(n) {
		return &core.Node{Shape: core.Sequence}
	}
	return n
}

// k3dArg is the flag item writes in its field, arg or label, and whether
// it writes one the plugin reads. k3d v5.9.0's transform refuses an item
// with no nodeFilters, or with an empty list of them, when the cluster has
// more than one node, its server load balancer counted (transform.go), so
// such an item is an error unless single, the cluster being one node with
// no load balancer. The load balancer runs no k3s, so the flag of an item
// whose every filter is loadbalancer is on no node, and not literal.
func k3dArg(t *tree, item *core.Node, field string, single bool) (arg, bool, error) {
	n, ok, err := k3dItemValue(t, item, field)
	if !ok || err != nil {
		return arg{}, false, err
	}
	cond, lbOnly, err := k3dItemCond(t, item, single)
	if err != nil {
		return arg{}, false, err
	}
	a := arg{name: "node-label", text: n.Text, node: n, t: t, cond: cond}
	if field != "label" {
		if a, ok, err = k3dFlagArg(t, n, cond); !ok || err != nil {
			return a, ok, err
		}
	}
	a.notLiteral = a.notLiteral || lbOnly
	return a, true, nil
}

// k3dItemValue is the scalar item of t writes in its field, and whether it
// writes one. An item that is no mapping, or a field that is no scalar, is
// an error, since k3d refuses the file.
func k3dItemValue(t *tree, item *core.Node, field string) (*core.Node, bool, error) {
	if item.Shape != core.Mapping {
		return nil, false, t.shapeError(item, "an item of options.k3s", "k3d reads a mapping and refuses the file")
	}
	n, err := k3dMember(t, item, field)
	if !present(n) || err != nil {
		return nil, false, err
	}
	if n.Shape != core.Scalar {
		return nil, false, t.shapeError(n, field, "k3d reads a string and refuses the file")
	}
	return n, true, nil
}

// k3dItemCond is the condition item's nodeFilters put on its flag, and
// whether every filter is loadbalancer. An item with no filters is an error
// unless single, as k3dArg says.
func k3dItemCond(t *tree, item *core.Node, single bool) (string, bool, error) {
	cond, lbOnly, err := k3dFilters(t, item)
	if err != nil {
		return "", false, err
	}
	if !single && cond == "" {
		return "", false, fmt.Errorf("%s:%d: the item names no nodeFilters, which k3d refuses when the cluster has more than one node, its server load balancer counted", t.file, item.Line)
	}
	return cond, lbOnly, nil
}

// k3dOneNode reports whether the config c of t makes one node and no load
// balancer: servers and agents written as numbers that sum to 1, and
// options.k3d.disableLoadbalancer true. A count the file does not write is
// taken as more than one.
func k3dOneNode(t *tree, c *core.Node) (bool, error) {
	sum := 0
	for _, key := range []string{"servers", "agents"} {
		v, ok, err := k3dCount(t, c, key)
		if !ok || err != nil {
			return false, err
		}
		sum += v
	}
	lb, err := k3dPath(t, c, "options", "k3d", "disableLoadbalancer")
	if err != nil {
		return false, err
	}
	return sum == 1 && present(lb) && lb.Type == core.TypeBool && lb.Text == "true", nil
}

// k3dCount is the count c of t writes under key, and whether it writes one
// as a number k3d reads as an int.
func k3dCount(t *tree, c *core.Node, key string) (int, bool, error) {
	n, err := k3dMember(t, c, key)
	if err != nil {
		return 0, false, err
	}
	if !present(n) || n.Shape != core.Scalar || n.Type != core.TypeNumber {
		return 0, false, nil
	}
	v, err := strconv.Atoi(n.Text)
	if err != nil {
		return 0, false, nil //nolint:nilerr // a count k3d cannot read as an int is taken as more than one node, as k3dOneNode's doc comment says
	}
	return v, true, nil
}

// k3dFlagArg is the flag the arg n of t writes, under cond, and whether
// it writes one: --name=value. An arg that is no flag is passed over, and
// one that names a flag a fact reads without = is an error, since k3s
// takes its value from the next arg.
func k3dFlagArg(t *tree, n *core.Node, cond string) (arg, bool, error) {
	flag, value, ok := strings.Cut(strings.TrimLeft(n.Text, "-"), "=")
	if !strings.HasPrefix(n.Text, "-") {
		return arg{}, false, nil
	}
	if !ok {
		if _, read := factFlags[flag]; read {
			return arg{}, false, fmt.Errorf("%s:%d: the arg %s takes its value from the next arg, which the plugin does not follow, so it refuses", t.file, n.Line, core.Quote(n.Text))
		}
		return arg{}, false, nil
	}
	return arg{name: flag, text: value, node: n, t: t, cond: cond}, true, nil
}

// factFlags are the k3s flags a fact reads, and the extra args flags that
// may override one.
var factFlags = map[string]bool{
	"cluster-cidr": true, "service-cidr": true, "node-label": true, "node-taint": true, "https-listen-port": true,
	"kube-controller-manager-arg": true, "kube-proxy-arg": true, "kube-apiserver-arg": true, "kubelet-arg": true,
}

// k3dFilters is the condition of the nodes item's nodeFilters name, ""
// when it names none or its list is empty, and whether every filter it
// names is loadbalancer.
func k3dFilters(t *tree, item *core.Node) (string, bool, error) {
	f, err := k3dMember(t, item, "nodeFilters")
	if !present(f) || err != nil {
		return "", false, err
	}
	if f.Shape != core.Sequence {
		return "", false, t.shapeError(f, "nodeFilters", "k3d reads a list and refuses the file")
	}
	var names []string
	for _, n := range f.Items {
		names = append(names, n.Text)
	}
	if len(names) == 0 {
		return "", false, nil
	}
	lbOnly := !slices.ContainsFunc(names, func(s string) bool { return s != "loadbalancer" })
	return "nodeFilters " + strings.Join(names, ", "), lbOnly, nil
}

// k3dMirrors is the mirrors of registries.config, the registries.yaml k3d
// hands each node, read as k3s reads one. k3d adds a mirror of its own for
// each registry it creates or uses, so registries.create and
// registries.use are errors: the plugin does not compute those.
func k3dMirrors(t *tree, c *core.Node) ([]check.Value, error) {
	regs, err := k3dMember(t, c, "registries")
	if !present(regs) || err != nil {
		return nil, err
	}
	for _, k := range []string{"create", "use"} {
		n, err := k3dMember(t, regs, k)
		if err != nil {
			return nil, err
		}
		if present(n) {
			return nil, fmt.Errorf("%s:%d: registries.%s makes k3d add a mirror of its own, which the plugin does not compute, so it refuses", t.file, keyLine(n), k)
		}
	}
	cfg, err := k3dMember(t, regs, "config")
	if !present(cfg) || err != nil {
		return nil, err
	}
	return embeddedMirrors(t, cfg)
}

// embeddedMirrors is the mirrors of the registries.yaml the string cfg of
// t holds, each at its line in t. k3d reads a string of one line as the
// path of a file, which errata did not send, so that is an error; a string
// written as a | block keeps its lines, and any other string of lines is
// an error too, since its lines are not the file's.
func embeddedMirrors(t *tree, cfg *core.Node) ([]check.Value, error) {
	if cfg.Shape != core.Scalar {
		return nil, t.shapeError(cfg, "registries.config", "k3d reads a string and refuses the file")
	}
	if !strings.Contains(cfg.Text, "\n") {
		return nil, fmt.Errorf("%s:%d: registries.config is one line, which k3d reads as the path of a registries.yaml; read that file with tool k3s-registries", t.file, cfg.Line)
	}
	offset := int(cfg.Block)
	if offset == 0 {
		return nil, fmt.Errorf("%s:%d: registries.config spans lines that are not the file's, since it is not written as a | block; write it as one", t.file, cfg.Line)
	}
	inner, err := load(wire.File{Path: t.file, Data: []byte(cfg.Text)}, dialect11, t.limit, &core.Spent{})
	if err != nil {
		return nil, fmt.Errorf("%s:%d: registries.config: %w", t.file, cfg.Line, err)
	}
	if len(inner.docs) == 0 {
		return nil, nil
	}
	vs, err := mirrors(inner, inner.docs[0], true)
	for i := range vs {
		vs[i].At.Line += offset
		vs[i].NotLiteral = vs[i].NotLiteral || cfg.NotLiteral
	}
	return vs, err
}
