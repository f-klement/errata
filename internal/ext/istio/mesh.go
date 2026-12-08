package istio

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
	ejson "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The kinds the plugin reads.
const (
	kindVS      = "VirtualService"
	kindDR      = "DestinationRule"
	kindGateway = "Gateway"
	kindSE      = "ServiceEntry"
	kindService = "Service"
)

// group is the API group of Istio's networking objects, and versions the
// versions of it the plugin reads, which Istio serves alike.
const group = "networking.istio.io"

var versions = []string{"v1", "v1beta1", "v1alpha3"}

// istioKinds are the kinds of group the plugin reads.
var istioKinds = []string{kindVS, kindDR, kindGateway, kindSE}

// parsers are the k8s kind's: the yaml reader's parse and the json
// reader's, which workload.Parse picks between by the file's name.
var parsers = core.Parsers{
	YAML: func(data []byte, expanded int) ([]*core.Node, int, error) {
		return yaml.ParseNoted(data, expanded, nil)
	},
	JSON: ejson.Parse,
}

// object is one object of the manifests the plugin reads: a Service or one
// of istioKinds, or one whose kind or apiVersion the file only computes
// (kind ""), which may be any of them.
type object struct {
	kind     string
	ns, name string
	node     *core.Node
	spec     *core.Node
	file     string
	marks    *marks
	// computed is set when a field that decides what the object is or what
	// it answers is not literal: its kind, namespace or name, and the
	// hosts, exports, subsets or ports of its kind (decides).
	computed bool
}

// line is where the object names itself: its name's line, or the object's.
func (o *object) line() int {
	if n := o.node.Member("metadata", "name"); n != nil {
		return n.Line
	}
	return o.node.Line
}

// String names the object for a value's condition: VirtualService
// "shop/reviews".
func (o *object) String() string {
	kind := o.kind
	if kind == "" {
		kind = "object"
	}
	return kind + " " + core.Quote(o.ns+"/"+o.name)
}

// mesh is every object the request's files hold, in the files' order.
type mesh struct {
	objs []*object
}

// load reads every file of files into a mesh, its work held to maxBytes as
// a set of the k8s kind's is. A file that does not parse, that hides an
// object behind a node it only computes (workload.Hidden), or that holds
// an object of Istio's group at a version the plugin does not read, is an
// error naming the file.
func load(files []wire.File, maxBytes int64) (*mesh, error) {
	m := &mesh{}
	spent := &core.Spent{}
	for _, f := range files {
		docs, err := workload.Parse(core.Source{File: f.Path, Limit: maxBytes}, parsers, f.Data, spent)
		if err != nil {
			return nil, err
		}
		if err := workload.Hidden(docs); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		mk, err := newMarks(f.Path, f.Data)
		if err != nil {
			return nil, err
		}
		for _, n := range workload.Objects(docs) {
			o, err := classify(n, f.Path, mk)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			if o != nil {
				m.objs = append(m.objs, o)
			}
		}
	}
	return m, nil
}

// classify is n as an object the plugin reads, or nil for any other kind.
func classify(n *core.Node, file string, mk *marks) (*object, error) {
	o := &object{node: n, spec: mapping(n.Member("spec")), file: file, marks: mk}
	o.ns, o.name = namespace(n), text(n.Member("metadata"), "name")
	if mk.computed(n) || mk.computed(n.Member("kind")) || mk.computed(n.Member("apiVersion")) {
		return o.uncertain()
	}
	kind, err := readKind(n)
	if err != nil || kind == "" {
		return nil, err
	}
	o.kind = kind
	o.computed = slices.ContainsFunc(decides(o), mk.computed)
	return o, nil
}

// readKind is the kind of n when the plugin reads it, a v1 Service or one
// of istioKinds in Istio's group, and "" for any other. One of istioKinds
// at a version of the group the plugin does not read is an error, since
// passing over it would leave its references out.
func readKind(n *core.Node) (string, error) {
	kind, apiVersion := text(n, "kind"), text(n, "apiVersion")
	g, v, _ := strings.Cut(apiVersion, "/")
	switch {
	case apiVersion == "v1" && kind == kindService:
		return kind, nil
	case g != group || !slices.Contains(istioKinds, kind):
		return "", nil
	case !slices.Contains(versions, v):
		return "", fmt.Errorf("line %d: a %s of %s, a version errata-ext-istio does not read; it reads %s", n.Line, kind, core.Quote(apiVersion), strings.Join(versions, ", "))
	}
	return kind, nil
}

// uncertain is o, whose kind or apiVersion the file only computes, as an
// object that may be any kind the plugin reads, so it may answer any host,
// subset, port or gateway: every field of it is taken as computed. One
// that holds routes or binds gateways is refused, since it may be a
// VirtualService whose references errata cannot list, and so is one whose
// whole spec the file only computes, which may hold them.
func (o *object) uncertain() (*object, error) {
	if n := o.node.Member("spec"); present(n) && o.marks.computed(n) {
		return nil, fmt.Errorf("the object at line %d holds the value %s under spec, which the file only computes, as it does the object's kind or apiVersion, so it may be a VirtualService with routes; errata cannot tell, so it refuses", o.node.Line, core.Quote(n.Text))
	}
	for _, k := range []string{"http", "tcp", "tls", "gateways"} {
		if o.spec != nil && o.spec.Field[k] != nil {
			return nil, fmt.Errorf("the object at line %d holds %s under spec, but the file only computes its kind or apiVersion, so it may be a VirtualService; errata cannot tell, so it refuses", o.node.Line, k)
		}
	}
	o.computed = true
	return o, nil
}

// decides is every node of o that decides what o is or what it answers:
// its metadata, namespace and name, and by its kind the Service's export
// annotation and ports, the ServiceEntry's hosts, exports and ports, the
// DestinationRule's host, exports and subsets' names.
func decides(o *object) []*core.Node {
	meta := o.node.Member("metadata")
	out := []*core.Node{meta, meta.Member("namespace"), meta.Member("name"), o.node.Member("spec")}
	switch o.kind {
	case kindService:
		ann := meta.Member("annotations")
		out = append(out, ann, ann.Member(exportAnnotation))
		out = append(out, listAndKeys(o.spec.Member("ports"), "port")...)
	case kindSE:
		out = append(out, listAndKeys(o.spec.Member("hosts"))...)
		out = append(out, listAndKeys(o.spec.Member("exportTo"))...)
		out = append(out, listAndKeys(o.spec.Member("ports"), "number")...)
	case kindDR:
		out = append(out, o.spec.Member("host"))
		out = append(out, listAndKeys(o.spec.Member("exportTo"))...)
		out = append(out, listAndKeys(o.spec.Member("subsets"), "name")...)
	}
	return out
}

// listAndKeys is the list l, each of its items, and the node under each of
// keys in each item.
func listAndKeys(l *core.Node, keys ...string) []*core.Node {
	out := []*core.Node{l}
	for _, it := range items(l) {
		out = append(out, it)
		for _, k := range keys {
			out = append(out, it.Member(k))
		}
	}
	return out
}

// marks is which nodes of one file the file only computes: a node under a
// tag errata does not know, which the yaml reader marks, a scalar that
// holds {{ (helmTemplated), and in a template
// file a scalar that holds the engine's tags or lies inside one of its
// blocks, as workload.MarkTemplated marks a value.
type marks struct {
	test    func(*core.Entry) bool
	inBlock []bool // by line, from 1
}

// newMarks is the marks of file, whose bytes are data.
func newMarks(file string, data []byte) (*marks, error) {
	test := core.TemplateNotLiteral(file, nil)
	if test == nil {
		return &marks{}, nil
	}
	blocks, err := core.TemplateBlocks(file, data, core.NewMeter(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	// Holds scans again from the top when asked about an earlier line, so
	// each line is asked once, in order, rather than as the walk meets it.
	last := core.LastLine(data)
	in := make([]bool, last+1)
	for line := 1; line <= last; line++ {
		if in[line], err = blocks.Holds(line); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	}
	return &marks{test: test, inBlock: in}, nil
}

// computed reports whether n is a node the file only computes.
func (m *marks) computed(n *core.Node) bool {
	switch {
	case n == nil:
		return false
	case n.NotLiteral, helmTemplated(n.Text):
		return true
	case m.test == nil:
		return false
	}
	in := n.Line > 0 && n.Line < len(m.inBlock) && m.inBlock[n.Line]
	return m.test(&core.Entry{Value: []byte(n.Text), InBlock: in})
}

// helmTemplated reports whether text holds {{, the mark of a Helm
// template, which a file of any name may hold when it is a chart's
// template: the chart computes such a value, as the gitops kinds read it.
func helmTemplated(text string) bool {
	return strings.Contains(text, "{{")
}

// text is the text of the scalar under key in the mapping n, or "" for
// none or a null, which Kubernetes reads as a field left out.
func text(n *core.Node, key string) string {
	v := n.Member(key)
	if v == nil || v.Shape != core.Scalar || v.Type == core.TypeNull {
		return ""
	}
	return v.Text
}

// namespace is the namespace obj writes, or default, where kubectl apply
// puts an object that writes none, as the k8s kind reads it.
func namespace(obj *core.Node) string {
	if ns := text(obj.Member("metadata"), "namespace"); ns != "" {
		return ns
	}
	return "default"
}

// mapping is n when it is a mapping, else nil.
func mapping(n *core.Node) *core.Node {
	if n == nil || n.Shape != core.Mapping {
		return nil
	}
	return n
}

// items are the items of the sequence n, or none when n is no sequence.
func items(n *core.Node) []*core.Node {
	if n == nil || n.Shape != core.Sequence {
		return nil
	}
	return n.Items
}

// scalars are the texts of the scalar items of the sequence n.
func scalars(n *core.Node) []string {
	var out []string
	for _, it := range items(n) {
		if it.Shape == core.Scalar && it.Type != core.TypeNull {
			out = append(out, it.Text)
		}
	}
	return out
}
