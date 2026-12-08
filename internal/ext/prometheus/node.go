package prometheus

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// nodeKind is the shape of a node.
type nodeKind int

const (
	scalarNode nodeKind = iota
	mappingNode
	sequenceNode
)

// node is a value of a configuration or a rule file as the file wrote it.
type node struct {
	kind  nodeKind
	text  string // a scalar's text, its escapes read
	line  int    // the line it starts on, as errata counts lines
	null  bool   // a scalar that is YAML's null: empty, ~ or null
	typed bool   // a scalar the tool may read as other than its text
	plain bool   // a scalar written with neither quotes nor a tag
	keys  []*node
	vals  []*node        // a mapping's values, by keys, or a list's items
	index map[string]int // a mapping's key, by its text, to its place in keys
}

// get is the value of the key name in the mapping n, and nil when n is no
// mapping or has no such key, or its value is null, which the tools read as
// a key left out.
func (n *node) get(name string) *node {
	if n == nil || n.kind != mappingNode {
		return nil
	}
	i, ok := n.index[name]
	if !ok || n.vals[i].null {
		return nil
	}
	return n.vals[i]
}

// shapes names each node kind in a message.
var shapes = map[nodeKind]string{scalarNode: "a scalar", mappingNode: "a mapping", sequenceNode: "a list"}

// shaped is the value of the key name in the mapping n, nil when n sets
// none or sets null, and an error naming its line when it is of another
// kind than want. The tools load these keys into typed fields and refuse a
// value of the wrong shape, so the plugin must not read one as left out:
// a scalar matchers would leave a route matching every alert.
func shaped(file string, n *node, name string, want nodeKind) (*node, error) {
	v := n.get(name)
	if v != nil && v.kind != want {
		return nil, fmt.Errorf("%s:%d: %s is %s, where the tool reads %s", file, v.line, name, shapes[v.kind], shapes[want])
	}
	return v, nil
}

// listOf is the items of the list the key name of n holds, by shaped.
func listOf(file string, n *node, name string) ([]*node, error) {
	v, err := shaped(file, n, name, sequenceNode)
	if v == nil {
		return nil, err
	}
	return v.vals, nil
}

// mapOf is the mapping the key name of n holds, by shaped.
func mapOf(file string, n *node, name string) (*node, error) {
	return shaped(file, n, name, mappingNode)
}

// inMessage is n in a message: a scalar's text, quoted, and the shape of
// anything else.
func inMessage(n *node) string {
	if n.kind != scalarNode {
		return shapes[n.kind]
	}
	return q(n.text)
}

// literal reports whether n is a scalar whose text is what the tool reads.
func (n *node) literal() bool { return n.kind == scalarNode && !n.null && !n.typed }

// The densest file yaml.v3 may build a tree of is bounded by max_bytes: a
// file may hold at most one node for every bytesPerNode bytes, counted in
// one pass before it is parsed, as errata's built in yaml reader counts its
// own with the same parser (owner, 2026-11-20; docs/reference.md, Limits).
const bytesPerNode = 7

// nodeStarts are the bytes after which yaml.v3 can start a node, and
// beforeSpace those that start one only before white space.
const (
	nodeStarts  = "\n\r,:[{"
	beforeSpace = "-?"
)

// nodeCount is an upper bound on the nodes yaml.v3 builds from data: two
// for the start of the file and two for each byte after which a node can
// start, since at most two start at one place, a collection and its first
// key or item.
func nodeCount(data []byte) int64 {
	n := int64(2)
	for i, b := range data {
		if strings.IndexByte(nodeStarts, b) >= 0 || strings.IndexByte(beforeSpace, b) >= 0 && (i+1 == len(data) || isBlank(data[i+1])) {
			n++
		}
	}
	return 2 * n
}

// isBlank reports whether b is white space to YAML.
func isBlank(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// maxDepth is how deep a file may nest its mappings and lists. The tree is
// walked by recursion, and a real configuration nests a dozen levels.
const maxDepth = 1000

// yamlBreaks are the line breaks YAML reads beside LF and CR, which errata
// does not count: NEL, LS and PS.
var yamlBreaks = []string{"\u0085", " ", " "}

// parseFile reads a file's YAML documents, each a mapping, or none for a
// file that holds only comments. The file must be UTF-8, hold at most the
// nodes maxBytes allows, and count its lines as errata does.
func parseFile(file string, data []byte, maxBytes int64) ([]*node, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: is not UTF-8, which YAML is", file)
	}
	last := len(lineend.Starts(data))
	for _, b := range yamlBreaks {
		if i := bytes.Index(data, []byte(b)); i >= 0 {
			return nil, fmt.Errorf("%s:%d: holds %s, which YAML reads as a line end and errata does not; write it as an escape in a quoted string", file, lineend.Line(data, i), strconv.QuoteToASCII(b))
		}
	}
	if n, limit := nodeCount(data), maxBytes/bytesPerNode; n > limit {
		return nil, fmt.Errorf("%s: may hold %d nodes, past the limit of %d, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", file, n, limit, bytesPerNode)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	c := converter{file: file, last: last}
	var docs []*node
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return docs, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
		}
		root, err := c.document(&doc)
		if err != nil {
			return nil, err
		}
		docs = append(docs, root)
	}
}

// converter turns yaml.v3's nodes into a tree, refusing what the tools
// read apart from the file's text: an alias, a merge key, a key that
// repeats another or is no plain string.
type converter struct {
	file string
	last int
}

// document is the mapping a document holds, refusing one that holds
// anything else; an empty document is an empty mapping, as the tools read
// an empty configuration.
func (c converter) document(doc *yaml.Node) (*node, error) {
	y := doc.Content[0]
	if y.Kind == yaml.ScalarNode && y.Tag == "!!null" {
		return &node{kind: mappingNode, line: c.line(y), index: map[string]int{}}, nil
	}
	if y.Kind != yaml.MappingNode {
		return nil, c.fail(y, "the document is no mapping of keys, which a configuration, a rule file and a manifest are")
	}
	return c.convert(y, 0)
}

// line is where y starts, kept inside the file: yaml.v3 puts an empty node
// at the end of the file one line past it.
func (c converter) line(y *yaml.Node) int { return max(1, min(y.Line, c.last)) }

// fail is a refusal at y.
func (c converter) fail(y *yaml.Node, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", c.file, c.line(y), fmt.Sprintf(format, args...))
}

func (c converter) convert(y *yaml.Node, depth int) (*node, error) {
	if depth > maxDepth {
		return nil, c.fail(y, "nested more than %d levels deep, the limit", maxDepth)
	}
	switch y.Kind {
	case yaml.AliasNode:
		return nil, c.fail(y, "alias *%s: the plugin reads no YAML alias; write the value out", y.Value)
	case yaml.MappingNode:
		return c.mapping(y, depth)
	case yaml.SequenceNode:
		items, err := c.items(y.Content, depth)
		return &node{kind: sequenceNode, line: c.line(y), vals: items}, err
	default: // a scalar; document hands on a document's content, never the document
		return c.scalar(y), nil
	}
}

// scalar is the node of a scalar y. A scalar that holds {{ is a template:
// a Go template the tool fills per alert, or a Helm template that parsed
// as YAML, whose value only the chart's render gives. No other field holds
// {{ in a rendered configuration, since PromQL, a duration and an address
// cannot.
func (c converter) scalar(y *yaml.Node) *node {
	n := &node{kind: scalarNode, text: y.Value, line: c.line(y)}
	written := y.Style&yaml.TaggedStyle != 0 || strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!")
	plain := y.Style&^yaml.TaggedStyle == 0
	switch {
	case written:
		n.typed = y.Tag != "!!str"
	case plain:
		n.plain = true
		n.null = yaml11Null.MatchString(y.Value)
		n.typed = yaml11Typed(y.Value)
	}
	n.typed = n.typed || strings.Contains(y.Value, "{{")
	return n
}

// items converts each of ys one level deeper.
func (c converter) items(ys []*yaml.Node, depth int) ([]*node, error) {
	out := make([]*node, 0, len(ys))
	for _, y := range ys {
		n, err := c.convert(y, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// mapping converts a mapping, refusing a key the tools would not read as
// the file writes it.
func (c converter) mapping(y *yaml.Node, depth int) (*node, error) {
	n := &node{kind: mappingNode, line: c.line(y), index: map[string]int{}}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k := y.Content[i]
		if err := c.checkKey(k, n.index); err != nil {
			return nil, err
		}
		kn := c.scalar(k)
		v, err := c.convert(y.Content[i+1], depth+1)
		if err != nil {
			return nil, err
		}
		n.index[k.Value] = len(n.keys)
		n.keys, n.vals = append(n.keys, kn), append(n.vals, v)
	}
	return n, nil
}

// checkKey refuses k, a key of a mapping whose keys so far are seen: a key
// that is no scalar, carries a tag, is a merge key or repeats one. The
// tools load their files strictly, and a repeated key fails that load.
func (c converter) checkKey(k *yaml.Node, seen map[string]int) error {
	_, repeated := seen[k.Value]
	switch {
	case k.Kind != yaml.ScalarNode:
		return c.fail(k, "a key is a mapping, a list or an alias; the plugin reads only a string as a key")
	case k.Style&yaml.TaggedStyle != 0:
		return c.fail(k, "the key %s carries the tag %s; write the key without one", strconv.Quote(k.Value), k.Tag)
	case k.Value == "<<" && k.Style == 0:
		return c.fail(k, "a merge key (<<): the plugin reads no YAML merge; write the keys out")
	case repeated:
		return c.fail(k, "the key %s is repeated in one mapping, which the tool refuses", strconv.Quote(k.Value))
	}
	return nil
}

// yaml11Null matches a plain scalar YAML 1.1 reads as null.
var yaml11Null = regexp.MustCompile(`^(|~|null|Null|NULL)$`)

// yaml11Bool matches a plain scalar YAML 1.1 reads as a boolean other than
// true and false as written, which a boolean setting reads apart from its
// text.
var yaml11Bool = regexp.MustCompile(`^(y|Y|yes|Yes|YES|n|N|no|No|NO|True|TRUE|False|FALSE|on|On|ON|off|Off|OFF)$`)

// yaml11True matches a plain scalar YAML 1.1 reads as true, and
// yaml11False one it reads as false, as yaml.v2 resolves them.
var (
	yaml11True  = regexp.MustCompile(`^(y|Y|yes|Yes|YES|true|True|TRUE|on|On|ON)$`)
	yaml11False = regexp.MustCompile(`^(n|N|no|No|NO|false|False|FALSE|off|Off|OFF)$`)
)

// boolOf is the boolean the key name of n sets, read as yaml.v2 reads a
// bool, which Alertmanager's loader uses: false when n sets none or null,
// a plain scalar YAML 1.1 reads as a boolean, and an error naming the line
// for anything else, which yaml.v2 refuses, a quoted "true" among them.
func boolOf(file string, n *node, name string) (bool, error) {
	v := n.get(name)
	switch {
	case v == nil:
		return false, nil
	case v.plain && yaml11True.MatchString(v.text):
		return true, nil
	case v.plain && yaml11False.MatchString(v.text):
		return false, nil
	}
	return false, fmt.Errorf("%s:%d: %s is %s, which the tool does not read as a boolean; write true or false without quotes or a tag", file, v.line, name, inMessage(v))
}

// yaml11Number matches a plain scalar YAML 1.1 reads as a number written
// another way than its decimal digits: an octal 0 prefix, a base prefix, an
// underscore, base 60, an exponent, or infinity and not a number. A
// numeric setting reads its value, which is not its text.
var yaml11Number = regexp.MustCompile(`^[-+]?(0[0-7_]+|0[xob][0-9a-fA-F_]+|[0-9][0-9_]*(:[0-5]?[0-9])+(\.[0-9_]*)?|[0-9][0-9_]*_[0-9_]*(\.[0-9_]*)?|([0-9][0-9_]*)?\.[0-9_]*[eE][-+]?[0-9]+|[0-9][0-9_]*(\.[0-9_]*)?[eE][-+]?[0-9]+|\.(inf|Inf|INF)|\.(nan|NaN|NAN))$`)

// yaml11Typed reports whether a plain scalar's text is one YAML 1.1, which
// the tools' loader reads, types as a boolean or a number written another
// way than the text a rule would compare.
func yaml11Typed(text string) bool {
	return yaml11Bool.MatchString(text) || yaml11Number.MatchString(text)
}
