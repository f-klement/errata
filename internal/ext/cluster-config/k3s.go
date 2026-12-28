package clusterconfig

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// k3s reads its configuration as pkg/configfilearg of k3s v1.37.4+k3s1
// does (readConfigFile, Parser.Parse): config.yaml, then each file of
// config.yaml.d whose name ends in .yaml or .yml in any case, in the order
// of their names, each loaded with goyaml.v2 into a yaml.MapSlice, so only
// a file's first document counts. A key ending in + appends its value to
// the key's value so far; any other key replaces it. The keys, in the
// order each was first seen, become flags: --key=value for each item of a
// list and for any other value, the text Go prints for it, trimmed. A key
// that names no flag of k3s server is dropped with a warning, and a key
// under another key is no key at all: it is part of that key's value. The
// flags are then parsed as k3s server's command line, where a later value
// of a flag that takes one replaces the earlier one, and each value of a
// flag that takes a list is kept.

// dropIns is the name k3s gives the directory of drop ins of the config
// file named base: base with .d after it.
func dropIns(base string) string { return base + ".d" }

// dropInSearch is the search for k3s's drop ins: every file of the
// directory beside the entry's file named for it, which the plugin narrows
// to the names k3s reads (isDropIn).
func dropInSearch() wire.Search {
	return wire.Search{Names: []string{}, Patterns: []string{wire.FileToken + ".d/*"}}
}

// isDropIn reports whether name, a file of the drop in directory, is one
// k3s reads: its name ends in .yaml or .yml, in any case (util.HasSuffixI).
func isDropIn(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, ".yaml") || strings.HasSuffix(l, ".yml")
}

// k3sConfig is one config file and the drop ins errata sent beside it.
type k3sConfig struct {
	base    wire.File
	dropIns []wire.File
}

// k3sConfigs groups files into config files and their drop ins: a file
// directly in the drop in directory of another file of the request belongs
// to it, read when its name is one k3s reads (isDropIn), a file deeper in
// that directory is read by no one, and every other file is a config file
// of its own. Drop ins are in the order of their names, as os.ReadDir
// lists them.
func k3sConfigs(files []wire.File) []k3sConfig {
	bases := map[string]int{}
	var out []k3sConfig
	for _, f := range files {
		if !belowDropIns(f.Path, files) {
			bases[f.Path] = len(out)
			out = append(out, k3sConfig{base: f})
		}
	}
	for _, f := range files {
		base, ok := dropInOf(f.Path, files)
		if i, isBase := bases[base]; ok && isBase && isDropIn(path.Base(f.Path)) {
			out[i].dropIns = append(out[i].dropIns, f)
		}
	}
	for i := range out {
		slices.SortFunc(out[i].dropIns, func(a, b wire.File) int { return strings.Compare(a.Path, b.Path) })
	}
	return out
}

// belowDropIns reports whether p lies in the drop in directory of a file
// of the request, at any depth.
func belowDropIns(p string, files []wire.File) bool {
	for _, f := range files {
		if strings.HasPrefix(p, dropIns(f.Path)+"/") {
			return true
		}
	}
	return false
}

// dropInOf is the config file whose drop in directory directly holds p,
// when the request holds that file.
func dropInOf(p string, files []wire.File) (string, bool) {
	dir := path.Dir(p)
	base, ok := strings.CutSuffix(dir, ".d")
	if !ok {
		return "", false
	}
	for _, f := range files {
		if f.Path == base {
			return base, true
		}
	}
	return "", false
}

// arg is one flag k3s passes itself from its config: the flag as the key
// named it, and the value with the node and tree it came from. bad marks a
// value that is a mapping or a list in a list, which k3s passes as the
// text Go prints for it; a read of that flag refuses it.
type arg struct {
	name string
	text string
	node *core.Node
	t    *tree
	bad  bool
	// cond is what must hold for a node to take the flag: k3d's node
	// filters, "" for a k3s config, which every node reading it takes.
	cond string
	// notLiteral marks a value the plugin reads in a string the tool
	// expands first, such as a k3d arg holding a $.
	notLiteral bool
}

// keyValue is one key's value in the merge: the nodes of its items, as a
// list when list is set, else the one node.
type keyValue struct {
	list  bool
	nodes []*core.Node
	trees []*tree
}

// k3sArgs is the flags k3s passes itself from c, in order (readConfigFile),
// before it drops those k3s server does not take.
func k3sArgs(c k3sConfig, maxBytes int64, spent *core.Spent) ([]arg, error) {
	var order []string
	values := map[string]*keyValue{}
	for _, f := range append([]wire.File{c.base}, c.dropIns...) {
		t, top, err := loadK3s(f, maxBytes, spent)
		if err != nil {
			return nil, err
		}
		if order, err = merge(t, top, values, order); err != nil {
			return nil, err
		}
	}
	var args []arg
	for _, name := range order {
		kv := values[name]
		for i, n := range kv.nodes {
			args = append(args, argOf(name, n, kv.trees[i]))
		}
	}
	return args, nil
}

// merge sets the keys of top, a file's mapping of t, in values, as k3s
// merges a file over the ones before it: a key replaces the value, and
// key+ appends to it. order is the keys in the order they were first seen,
// with any new key of top added.
func merge(t *tree, top *core.Node, values map[string]*keyValue, order []string) ([]string, error) {
	for i, k := range keysOf(top) {
		v := top.Vals[i]
		if err := checkConfigKey(t, v, k); err != nil {
			return nil, err
		}
		name, isAppend := strings.CutSuffix(k, "+")
		old, seen := values[name]
		if !seen {
			order = append(order, name)
		}
		if old != nil && isAppend {
			values[name] = appended(old, v, t)
			continue
		}
		values[name] = &keyValue{list: v.Shape == core.Sequence, nodes: listNodes(v), trees: treesFor(t, v)}
	}
	return order, nil
}

// checkConfigKey refuses a key, set to v in t, that k3s turns into a flag
// errata does not read the way k3s does: one that starts with -, whose
// flag the command line refuses as bad syntax, and one that holds =,
// which k3s's own drop of the flags it does not take, and the command
// line, read up to the first =.
func checkConfigKey(t *tree, v *core.Node, k string) error {
	if strings.HasPrefix(k, "-") || strings.Contains(k, "=") {
		return fmt.Errorf("%s:%d: the key %s holds - at its start or =, which k3s passes on in a flag errata does not read as k3s does, so it refuses", t.file, keyLine(v), core.Quote(k))
	}
	return nil
}

// keyLine is the line of the key v stands under, or v's own line when the
// reader does not say.
func keyLine(v *core.Node) int {
	if v.KeyLine > 0 {
		return int(v.KeyLine)
	}
	return v.Line
}

// loadK3s loads f as k3s does: its first document, which must be a mapping
// or nothing.
func loadK3s(f wire.File, maxBytes int64, spent *core.Spent) (*tree, *core.Node, error) {
	t, err := load(f, dialect11, maxBytes, spent)
	if err != nil {
		return nil, nil, err
	}
	if len(t.docs) == 0 || yaml11.FirstDocumentEmpty(f.Data) {
		return t, nil, nil
	}
	top := t.docs[0]
	if top.Shape != core.Mapping {
		return nil, nil, t.shapeError(top, "the file's document", "k3s reads a mapping of flags to values and refuses the file")
	}
	if line, ok := topMergeKey(f.Data); ok {
		return nil, nil, fmt.Errorf("%s:%d: the file's mapping holds a merge key (<<), whose keys k3s's loader drops where errata's reader merges them, so it refuses", f.Path, line)
	}
	return t, top, nil
}

// topMergeKey is the line of a merge key (<<) in the mapping of data's
// first document, one errata's reader merges (yaml's isMerge). goyaml.v2
// loads that mapping into a yaml.MapSlice, which sets the merged keys and
// then replaces them with the mapping's own, so k3s holds none of them.
// A quoted "<<" is an ordinary key to both, naming no flag.
func topMergeKey(data []byte) (int, bool) {
	top := firstDocument(data)
	if top == nil || top.Kind != yamlv3.MappingNode {
		return 0, false
	}
	for i := 0; i < len(top.Content); i += 2 {
		if k := top.Content[i]; isMergeKey(k) {
			return k.Line, true
		}
	}
	return 0, false
}

// firstDocument is the node of data's first document, nil when there is
// none or it does not decode.
func firstDocument(data []byte) *yamlv3.Node {
	var doc yamlv3.Node
	if yamlv3.NewDecoder(bytes.NewReader(data)).Decode(&doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	return doc.Content[0]
}

// isMergeKey is yaml's isMerge: k is << with no tag but the one it
// resolves to.
func isMergeKey(k *yamlv3.Node) bool {
	return k.Kind == yamlv3.ScalarNode && k.Value == "<<" && (k.Tag == "" || k.Tag == "!" || k.Tag == "!!merge")
}

// keysOf is the keys of the mapping n, none when n is nil.
func keysOf(n *core.Node) []string {
	if n == nil {
		return nil
	}
	return n.Keys
}

// listNodes is the items of v when it is a list, else v alone.
func listNodes(v *core.Node) []*core.Node {
	if v.Shape == core.Sequence {
		return v.Items
	}
	return []*core.Node{v}
}

// treesFor is t for each of v's nodes (listNodes).
func treesFor(t *tree, v *core.Node) []*tree {
	n := len(listNodes(v))
	out := make([]*tree, n)
	for i := range out {
		out[i] = t
	}
	return out
}

// appended is old with v of t appended, as toSlice and append do: a string
// is a list of itself, a null is no item, and any other value is the text
// Go prints for it, trimmed, left out when that is empty.
func appended(old *keyValue, v *core.Node, t *tree) *keyValue {
	out := &keyValue{list: true}
	add := func(kv *keyValue) {
		for i, n := range kv.nodes {
			if !kv.list && n.Shape == core.Scalar && n.Type == core.TypeNull {
				continue
			}
			out.nodes = append(out.nodes, n)
			out.trees = append(out.trees, kv.trees[i])
		}
	}
	add(old)
	add(&keyValue{list: v.Shape == core.Sequence, nodes: listNodes(v), trees: treesFor(t, v)})
	return out
}

// argOf is the flag name=n, of t, that k3s passes: the text of a scalar,
// trimmed, "" for a null, and bad for a mapping, and for a list inside a
// list, of whose items k3s passes only the first.
func argOf(name string, n *core.Node, t *tree) arg {
	a := arg{name: name, node: n, t: t}
	switch {
	case n.Shape != core.Scalar:
		a.bad = true
	case n.Type == core.TypeNull:
	default:
		a.text = strings.TrimSpace(n.Text)
	}
	return a
}

// k3sFlagOf is the flag of k3s server each of its names, an alias too,
// names.
var k3sFlagOf = func() map[string]string {
	out := map[string]string{}
	for name, f := range k3sFlags {
		for _, n := range f.names() {
			out[n] = name
		}
	}
	return out
}()

// checkTwoForms refuses args that set one flag of k3s server by two of its
// names, such as token in config.yaml and t in a drop in: urfave/cli
// refuses that command line ("Cannot use two forms of the same flag"), so
// k3s does not start.
func checkTwoForms(args []arg) error {
	first := map[string]string{}
	for _, a := range args {
		flag, ok := k3sFlagOf[a.name]
		if !ok {
			continue
		}
		if other, seen := first[flag]; !seen {
			first[flag] = a.name
		} else if other != a.name {
			return fmt.Errorf("%s:%d: %s and %s are two names of one flag of k3s server, which refuses a config that sets both", a.t.file, a.node.Line, other, a.name)
		}
	}
	return nil
}

// k3sFlagValues is each value k3s server holds for the flag info names,
// after it drops the flags it does not take: every value of a flag that
// takes a list, else the last.
func k3sFlagValues(args []arg, info k3sFlag) []arg {
	var out []arg
	for _, a := range args {
		if !slices.Contains(info.names(), a.name) {
			continue
		}
		if info.list {
			out = append(out, a)
		} else {
			out = []arg{a}
		}
	}
	return out
}

// badArg is the refusal of a, a value k3s passes as the text Go prints for
// it.
func badArg(a arg) error {
	return fmt.Errorf("%s:%d: %s is %s, which k3s passes as the text Go prints for it; errata does not read that text, so it refuses", a.t.file, a.node.Line, a.name, shapeName(a.node))
}

// shapeName names the shape of n in a message.
func shapeName(n *core.Node) string {
	if n.Shape == core.Scalar {
		return "a scalar"
	}
	return n.Shape.String()
}

// literalArg reports whether k3s holds the value of a, a flag info names,
// as its text: the scalar is one goyaml.v2 prints as written, and a number
// flag's text is a decimal Go prints as written.
func literalArg(a arg, info k3sFlag) bool {
	if a.notLiteral {
		return false
	}
	if a.node.Type == core.TypeNull {
		return !info.number
	}
	if !a.t.literal(a.node, false) {
		return false
	}
	return !info.number || canonicalNumber(a.text, dialect12)
}

// k3sValues is the values of the spec's flag or fact in c.
func (s spec) k3sValues(c k3sConfig, maxBytes int64, spent *core.Spent) ([]check.Value, error) {
	args, err := k3sArgs(c, maxBytes, spent)
	if err != nil {
		return nil, err
	}
	if err := checkTwoForms(args); err != nil {
		return nil, err
	}
	if s.key != "" {
		return flagValues(args, k3sFlags[s.key])
	}
	return k3sFact(args, s.fact)
}

// flagValues is each value of the flag info names in args, as k3s holds it.
func flagValues(args []arg, info k3sFlag) ([]check.Value, error) {
	held := k3sFlagValues(args, info)
	out := make([]check.Value, 0, len(held))
	for _, a := range held {
		if a.bad {
			return nil, badArg(a)
		}
		out = append(out, check.Value{Text: a.text, At: check.Location{File: a.t.file, Line: a.node.Line}, NotLiteral: !literalArg(a, info)})
	}
	return out, nil
}

// overrides are the flags of a component k3s passes its own value of a
// fact to, which an argument the config writes for that component would
// override: k3s's extra args, kubeadm's extraArgs and Talos's.
var overrides = map[string][]override{
	factPodCIDR: {{"kube-controller-manager", "cluster-cidr"}, {"kube-proxy", "cluster-cidr"}},
	factSvcCIDR: {{"kube-apiserver", "service-cluster-ip-range"}, {"kube-controller-manager", "service-cluster-ip-range"}},
	factLabels:  {{"kubelet", "node-labels"}},
	factTaints:  {{"kubelet", "register-with-taints"}},
}

// override is a component and the flag of it that sets a fact.
type override struct{ component, flag string }

// argSets reports whether text, an argument of a component written
// name=value, sets the flag flag: its name with any leading dashes left
// out, or written name+=value to add to it.
func argSets(text, flag string) bool {
	name, _, ok := strings.Cut(strings.TrimLeft(text, "-"), "=")
	return ok && strings.TrimSuffix(name, "+") == flag
}

// k3sFacts are the flags of k3s server each fact reads.
var k3sFacts = map[string]string{
	factPodCIDR: "cluster-cidr",
	factSvcCIDR: "service-cidr",
	factPort:    "https-listen-port",
	factLabels:  "node-label",
	factTaints:  "node-taint",
}

// k3sFact is the values of fact in args, each holding under its arg's
// condition. A flag a component takes from k3s's value of the fact,
// written in that component's extra args, is an error: the component reads
// that one, not k3s's. An extra arg that is a mapping, whose text Go
// prints starting with [{, sets no flag; a list in the list passes its
// first item, which the plugin does not follow.
func k3sFact(args []arg, fact string) ([]check.Value, error) {
	byArg, err := argFactValues(args, fact)
	if err != nil {
		return nil, err
	}
	out := slices.Concat(byArg...)
	if fact == factLabels {
		shadowedByLater(out)
	}
	return out, nil
}

// argFactValues is the values of fact in args, as k3sFact reads them: a
// list for each arg that sets the fact's flag, in the args' order.
func argFactValues(args []arg, fact string) ([][]check.Value, error) {
	for _, o := range overrides[fact] {
		if err := k3sOverride(args, o, fact); err != nil {
			return nil, err
		}
	}
	info := k3sFlags[k3sFacts[fact]]
	var out [][]check.Value
	for _, a := range k3sFlagValues(args, info) {
		if a.bad {
			return nil, badArg(a)
		}
		vs := factValues(fact, a.text, a.t.file, a.node.Line, literalArg(a, info))
		for i := range vs {
			vs[i] = when(vs[i], a.cond)
		}
		out = append(out, vs)
	}
	return out, nil
}

// k3sOverride is an error when an extra arg of o's component in args
// sets o's flag, which the component reads in place of fact.
func k3sOverride(args []arg, o override, fact string) error {
	for _, a := range k3sFlagValues(args, k3sFlags[o.component+"-arg"]) {
		switch {
		case a.bad && a.node.Shape == core.Mapping:
			continue
		case a.bad:
			return badArg(a)
		}
		if argSets(a.text, o.flag) {
			return fmt.Errorf("%s:%d: %s-arg sets --%s of %s, which it reads in place of the %s k3s passes it; errata does not read which of the two holds, so it refuses", a.t.file, a.node.Line, o.component, o.flag, o.component, fact)
		}
	}
	return nil
}

// factValues is the values of fact that one flag's value text states, at
// file and line: a CIDR for each item of the list, a label's or a taint's
// key with the rest, or the port.
func factValues(fact, text, file string, line int, lit bool) []check.Value {
	at := check.Location{File: file, Line: line}
	switch fact {
	case factPodCIDR, factSvcCIDR:
		var out []check.Value
		for _, p := range splitList(text) {
			out = append(out, check.Value{Text: p, At: at, NotLiteral: !lit || padded(p)})
		}
		return out
	case factLabels, factTaints:
		var out []check.Value
		for _, p := range splitList(text) {
			out = append(out, pairValue(fact, p, at, lit && !padded(p)))
		}
		return out
	}
	return []check.Value{{Text: text, At: at, NotLiteral: !lit}}
}

// pairValue is a label written key=value, or a taint written
// key=value:Effect or key:Effect, as a value: each whole, as a rule
// compares it, under its key. One with no key is not literal:
// the kubelet refuses it. Nor is a label the kubelet holds otherwise
// (labelAsWritten), nor a taint the kubelet refuses (taintAsWritten).
func pairValue(fact, p string, at check.Location, lit bool) check.Value {
	if fact == factLabels {
		k, v, ok := strings.Cut(p, "=")
		return keyed(check.Value{Text: p, At: at, NotLiteral: !lit || !ok || !labelAsWritten(k, v)}, k)
	}
	kv, effect, ok := strings.Cut(p, ":")
	k, v, _ := strings.Cut(kv, "=")
	return keyed(check.Value{Text: p, At: at, NotLiteral: !lit || !ok || !taintAsWritten(k, v, effect)}, k)
}

// taintAsWritten reports whether kubelet v1.38.0 does not refuse the taint
// of key k, value v and effect effect in its --register-with-taints for
// the reasons it checks: its parser trims nothing, so it refuses a key, a
// value or an effect with a blank at either end ("invalid taint spec",
// "invalid taint effect"), an empty key, an effect other than NoSchedule,
// PreferNoSchedule and NoExecute (a second : among them), and a value
// holding =. It does not check the key's and the value's syntax, their
// length, an empty part or a taint written twice, which the kubelet also
// refuses.
func taintAsWritten(k, v, effect string) bool {
	return k != "" && !padded(k) && !padded(v) && !padded(effect) &&
		slices.Contains(taintEffects, effect) && !strings.Contains(v, "=")
}

// taintEffects are the effects the kubelet takes.
var taintEffects = []string{"NoSchedule", "PreferNoSchedule", "NoExecute"}

// k3sFlag is a flag of k3s server: its name, the other names it takes,
// and whether it takes a list of values or a number.
type k3sFlag struct {
	name    string
	aliases []string
	list    bool
	number  bool
}

// names is every name the flag takes, as a key of the config.
func (f k3sFlag) names() []string { return append([]string{f.name}, f.aliases...) }

// checkK3sKey refuses a key that names no flag of k3s server by its own
// name; an alias is refused with the name to write.
func checkK3sKey(key string) error {
	if _, ok := k3sFlags[key]; ok {
		return nil
	}
	for _, f := range k3sFlags {
		if slices.Contains(f.aliases, key) {
			return fmt.Errorf("key is %s, which k3s takes for %s; write %s", strconv.Quote(key), strconv.Quote(f.name), strconv.Quote(f.name))
		}
	}
	return fmt.Errorf("key is %s, which names no flag of k3s server %s; k3s drops such a key from its config", strconv.Quote(key), k3sVersion)
}
