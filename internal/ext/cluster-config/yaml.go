package clusterconfig

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
	ejson "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// dialect is how a tool's loader reads a scalar the file wrote.
type dialect int

const (
	// dialect12 is yaml.v3's reading, the one errata's tree has, which kind,
	// k3d and Talos load with: a plain 0x1F is the number 31 there too.
	dialect12 dialect = iota
	// dialect11 is goyaml.v2's reading, which k3s loads with and kubeadm
	// through sigs.k8s.io/yaml: a plain yes is the bool true, 0777 the
	// number 511. sigs.k8s.io/yaml turns the document into JSON first, so
	// kubeadm refuses a number or a bool where it reads a string.
	dialect11
	// jsonText is encoding/json's, which minikube loads with.
	jsonText
)

// tree is one file as a tool loads it: its documents, in errata's tree,
// and the plain scalars among their nodes, which a YAML 1.1 loader types by
// their text.
type tree struct {
	file  string
	data  []byte
	docs  []*core.Node
	plain map[*core.Node]bool
	d     dialect
	// limit is the entry's max_bytes, which a document a string of the
	// file holds is read within too.
	limit int64
}

// load parses f with the dialect d, its work held to maxBytes as a
// manifest's is (workload.Parse): as JSON for jsonText, else every
// document as YAML. A file that does not parse is an error naming it.
func load(f wire.File, d dialect, maxBytes int64, spent *core.Spent) (*tree, error) {
	t := &tree{file: f.Path, data: f.Data, plain: map[*core.Node]bool{}, d: d, limit: maxBytes}
	src := core.Source{File: f.Path, Limit: maxBytes}
	if d == jsonText {
		if err := src.CheckNodes(f.Data, core.JSONFormat); err != nil {
			return nil, err
		}
		doc, err := ejson.Parse(f.Data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		t.docs = []*core.Node{doc}
		return t, nil
	}
	if err := src.CheckNodes(f.Data, core.YAMLFormat); err != nil {
		return nil, err
	}
	note := func(n *core.Node, tag string, plain bool) {
		if plain && tag == "" {
			t.plain[n] = true
		}
	}
	docs, expanded, err := yaml.ParseNoted(f.Data, spent.Expanded, note)
	spent.Expanded = expanded
	if err != nil {
		return nil, spent.SharedAliases(fmt.Errorf("%s: %w", f.Path, err))
	}
	t.docs = docs
	return t, nil
}

// literal reports whether the tool reads n, a scalar, as the text the file
// wrote, as a string when asString is set. A node the file only computes,
// a null, a date and binary data are not; nor is a number the tool reads
// as another text, such as 0x1F, which yaml.v3 and goyaml.v2 both read as
// 31, nor a plain scalar YAML 1.1 types apart from YAML 1.2, such as yes
// or 1_000.
func (t *tree) literal(n *core.Node, asString bool) bool {
	switch {
	case !written(n):
		return false
	case t.d == dialect11 && t.plain[n]:
		return kept11(n.Text, asString)
	case n.Type == core.TypeNumber:
		return canonicalNumber(n.Text, t.d)
	case n.Type == core.TypeBool:
		return n.Text == "true" || n.Text == "false"
	}
	return true
}

// written reports whether n is a scalar the file writes as text: not a
// null, nor one it computes, nor a date or binary data.
func written(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && !n.NotLiteral && n.Type != core.TypeNull && n.Form == core.FormText
}

// kept11 reports whether a YAML 1.1 loader keeps the plain scalar text as
// written: as a string field when asString is set, else as the value it
// prints.
func kept11(text string, asString bool) bool {
	if asString {
		kept, _ := yaml11.String(text)
		return kept
	}
	return yaml11.Kept(text)
}

// canonicalNumber reports whether text is the way the tool prints the
// number it reads: a decimal integer with no sign, no leading zero and no
// separators for a YAML loader, and for encoding/json the shortest decimal
// form of the float64, as minikube's settings print one.
func canonicalNumber(text string, d dialect) bool {
	if d == jsonText {
		f, err := strconv.ParseFloat(text, 64)
		return err == nil && strconv.FormatFloat(f, 'f', -1, 64) == text
	}
	i, err := strconv.ParseInt(text, 10, 64)
	return err == nil && strconv.FormatInt(i, 10) == text
}

// mapping is n when it is a mapping, and nil otherwise.
func mapping(n *core.Node) *core.Node {
	if n == nil || n.Shape != core.Mapping {
		return nil
	}
	return n
}

// present reports whether n is set to something other than null, which
// every tool here reads as a key left out.
func present(n *core.Node) bool {
	return n != nil && (n.Shape != core.Scalar || n.Type != core.TypeNull)
}

// text is the scalar text of the key name in the mapping n, "" when it is
// not a scalar.
func text(n *core.Node, name string) string {
	v := n.Member(name)
	if v == nil || v.Shape != core.Scalar || v.Type == core.TypeNull {
		return ""
	}
	return v.Text
}

// shapeError is the refusal of n, written at a key, as a shape the tool
// does not read there: the tool refuses the file, or reads the value in a
// way the plugin does not follow.
func (t *tree) shapeError(n *core.Node, at, want string) error {
	got := "a scalar"
	if n.Shape != core.Scalar {
		got = n.Shape.String()
	}
	return fmt.Errorf("%s:%d: %s is %s, where %s", t.file, n.Line, at, got, want)
}

// value is the value text read from n, a scalar of t, literal when the
// tool reads n as its text (literal), under key when hasKey, and holding
// only when cond holds.
func (t *tree) value(n *core.Node, text string, asString bool) check.Value {
	return check.Value{Text: text, At: check.Location{File: t.file, Line: n.Line}, NotLiteral: !t.literal(n, asString)}
}

// keyed is v named by key, a label's or a registry's name.
func keyed(v check.Value, key string) check.Value {
	v.Key, v.HasKey = key, true
	return v
}

// when is v holding only under cond.
func when(v check.Value, cond string) check.Value {
	v.Condition = cond
	return v
}

// splitList is the items of a comma separated list, as k3s and the
// Kubernetes components split --cluster-cidr and --node-labels: each part
// as written, blanks kept, an empty part left out, since it names nothing.
func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// padded reports whether p, a part of a comma separated list, has a blank
// at either end. k3s and kubeadm parse each CIDR part untrimmed (k3s's
// SplitStringSlice, then net.ParseCIDR) and refuse it, so such a part is
// not literal.
func padded(p string) bool { return p != strings.TrimSpace(p) }

// labelAsWritten reports whether the kubelet holds the label of key k and
// value v as written when it reads k=v in its --node-labels. Its parser
// (ConfigurationMap.Set of k8s.io/component-base v0.38.0) splits the flag
// on commas, then each item at its first =, and trims the key and the value
// apart. So a blank at either end of k or v is dropped, a comma in either
// starts another label, and an = in k moves the split. An empty key it
// holds as written, and then refuses to start. Each of these is not
// literal.
func labelAsWritten(k, v string) bool {
	return k != "" && !padded(k) && !padded(v) && !strings.ContainsAny(k, ",=") && !strings.Contains(v, ",")
}

// condKey is a label's key in the kubelet under the condition of the
// values that state it, each condition a node or a flag of its own.
type condKey struct{ cond, key string }

// kubeletKeys is the keys the kubelet holds from a label written text, as
// ConfigurationMap.Set reads it: a key for each item between commas.
func kubeletKeys(text string) []string {
	var out []string
	for _, p := range splitList(text) {
		k, _, _ := strings.Cut(p, "=")
		out = append(out, strings.TrimSpace(k))
	}
	return out
}

// shadowedByLater marks not literal each label of vals whose key a later
// label under the same condition sets again: ConfigurationMap holds the
// last value of a key, so the node does not carry the earlier one.
func shadowedByLater(vals []check.Value) {
	later := map[condKey]bool{}
	for i := len(vals) - 1; i >= 0; i-- {
		v := &vals[i]
		if later[condKey{v.Condition, v.Key}] {
			v.NotLiteral = true
		}
		for _, k := range kubeletKeys(v.Text) {
			later[condKey{v.Condition, k}] = true
		}
	}
}

// shadowedByAny marks not literal each label of vals whose key the
// kubelet sets more than once under the same condition, in any order:
// kind writes a node's labels into --node-labels from a map, in an order
// the plugin does not know, so either value may be the last.
func shadowedByAny(vals []check.Value) {
	count := map[condKey]int{}
	for _, v := range vals {
		for _, k := range kubeletKeys(v.Text) {
			count[condKey{v.Condition, k}]++
		}
	}
	for i := range vals {
		if count[condKey{vals[i].Condition, vals[i].Key}] > 1 {
			vals[i].NotLiteral = true
		}
	}
}
