package azurepipelines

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

// node is a value of a pipeline or a template as the file wrote it.
type node struct {
	kind  nodeKind
	file  string // the file that writes it
	text  string // a scalar's text, its escapes read
	line  int    // the line it starts on, as errata counts lines
	null  bool   // a plain scalar YAML reads as null: empty, ~ or null
	typed bool   // a scalar Azure Pipelines reads as other than its text
	keys  []*node
	vals  []*node        // a mapping's values, by keys, or a list's items
	index map[string]int // a mapping's key, by its text, to its place in keys
}

// get is the value of the key name in the mapping n, and nil when n is no
// mapping, has no such key, or sets it to null.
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

// at is where n is written, as a message names a place.
func (n *node) at() string { return n.file + ":" + strconv.Itoa(n.line) }

// expression is the first key of the mapping n that holds a template
// expression, such as ${{ if eq(...) }}, ${{ each x in y }} or
// pre_${{ parameters.p }}, which decides at compile time what n holds;
// nil when n holds none.
func (n *node) expression() *node {
	if n == nil || n.kind != mappingNode {
		return nil
	}
	for _, k := range n.keys {
		if strings.Contains(k.text, "${{") {
			return k
		}
	}
	return nil
}

// shapes names each node kind in a message.
var shapes = map[nodeKind]string{scalarNode: "a scalar", mappingNode: "a mapping", sequenceNode: "a list"}

// The densest file yaml.v3 may build a tree of is bounded by max_bytes: a
// file may hold at most one node for every bytesPerNode bytes, counted in
// one pass before it is parsed, as errata's built in yaml reader counts its
// own with the same parser (docs/reference.md, Limits).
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
// walked by recursion, and a real pipeline nests a dozen levels.
const maxDepth = 1000

// yamlBreaks are the line breaks YAML reads beside LF and CR, which errata
// does not count: NEL, LS and PS.
var yamlBreaks = []string{"\u0085", "\u2028", "\u2029"}

// parseFile reads a file's one YAML document, which must be a mapping; a
// file that holds only comments is an empty mapping. The file must be
// UTF-8, hold at most the nodes maxBytes allows, and count its lines as
// errata does. Azure Pipelines reads one document of a pipeline or a
// template, so a second one is refused.
func parseFile(file string, data []byte, maxBytes int64) (*node, error) {
	if err := checkBytes(file, data, maxBytes); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	c := converter{file: file, last: len(lineend.Starts(data))}
	var doc yaml.Node
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return &node{kind: mappingNode, file: file, line: 1, index: map[string]int{}}, nil
	} else if err != nil {
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	root, err := c.document(&doc)
	if err != nil {
		return nil, err
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: holds more than one YAML document, and Azure Pipelines reads one", file)
	}
	return root, nil
}

// checkBytes refuses data that is not UTF-8, holds a line break errata
// does not count, or may hold more nodes than maxBytes allows.
func checkBytes(file string, data []byte, maxBytes int64) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("%s: is not UTF-8, which YAML is", file)
	}
	for _, b := range yamlBreaks {
		if i := bytes.Index(data, []byte(b)); i >= 0 {
			return fmt.Errorf("%s:%d: holds %s, which YAML reads as a line end and errata does not; write it as an escape in a quoted string", file, lineend.Line(data, i), strconv.QuoteToASCII(b))
		}
	}
	if n, limit := nodeCount(data), maxBytes/bytesPerNode; n > limit {
		return fmt.Errorf("%s: may hold %d nodes, past the limit of %d, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", file, n, limit, bytesPerNode)
	}
	return nil
}

// converter turns yaml.v3's nodes into a tree, refusing what Azure
// Pipelines reads apart from the file's text: an alias, a merge key, and a
// key that repeats another or is no plain string.
type converter struct {
	file string
	last int
}

// document is the mapping a document holds, refusing one that holds
// anything else; an empty document is an empty mapping.
func (c converter) document(doc *yaml.Node) (*node, error) {
	y := doc.Content[0]
	if y.Kind == yaml.ScalarNode && y.Tag == "!!null" {
		return &node{kind: mappingNode, file: c.file, line: c.line(y), index: map[string]int{}}, nil
	}
	if y.Kind != yaml.MappingNode {
		return nil, c.fail(y, "the document is no mapping of keys, which a pipeline and a template are")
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
		return &node{kind: sequenceNode, file: c.file, line: c.line(y), vals: items}, err
	default: // a scalar; document hands on a document's content, never the document
		return c.scalar(y), nil
	}
}

// scalar is the node of a scalar y. A plain scalar Azure Pipelines' YAML
// reader types as other than a string, and a scalar under a tag other
// than !!str, is typed: the pipeline sees the value's string form, which
// need not be the text the file writes.
func (c converter) scalar(y *yaml.Node) *node {
	n := &node{kind: scalarNode, file: c.file, text: y.Value, line: c.line(y)}
	written := y.Style&yaml.TaggedStyle != 0 || strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!")
	plain := y.Style&^yaml.TaggedStyle == 0
	switch {
	case written:
		n.typed = y.Tag != "!!str"
	case plain:
		n.null = azureNull.MatchString(y.Value)
		n.typed = azureTyped(y.Value)
	}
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

// mapping converts a mapping, refusing a key Azure Pipelines would not
// read as the file writes it.
func (c converter) mapping(y *yaml.Node, depth int) (*node, error) {
	n := &node{kind: mappingNode, file: c.file, line: c.line(y), index: map[string]int{}}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k := y.Content[i]
		if err := c.checkKey(k, n.index); err != nil {
			return nil, err
		}
		v, err := c.convert(y.Content[i+1], depth+1)
		if err != nil {
			return nil, err
		}
		n.index[k.Value] = len(n.keys)
		n.keys, n.vals = append(n.keys, c.scalar(k)), append(n.vals, v)
	}
	return n, nil
}

// checkKey refuses k, a key of a mapping whose keys so far are seen: a key
// that is no scalar, carries a tag, is a merge key or repeats one, which
// Azure Pipelines refuses.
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
		return c.fail(k, "the key %s is repeated in one mapping, which Azure Pipelines refuses", strconv.Quote(k.Value))
	}
	return nil
}

// azureNull matches a plain scalar Azure Pipelines' YAML reader reads as
// null.
var azureNull = regexp.MustCompile(`^(|~|null|Null|NULL)$`)

// azureTyped reports whether a plain scalar's text is one Azure
// Pipelines' YAML reader types as a boolean or a number whose string form
// may differ from the text: every boolean and number but a decimal
// integer written without a sign or a leading zero, such as 20, whose
// string form is its text.
func azureTyped(text string) bool {
	return azureBool.MatchString(text) || azureNumber.MatchString(text) && !plainInteger.MatchString(text)
}

// azureBool matches a plain scalar the reader may type as a boolean: YAML
// 1.2's and YAML 1.1's words alike, since Azure's YAML reader is not
// published and either may be its schema.
var azureBool = regexp.MustCompile(`^(true|True|TRUE|false|False|FALSE|y|Y|yes|Yes|YES|n|N|no|No|NO|on|On|ON|off|Off|OFF)$`)

// azureNumber matches a plain scalar the reader types as a number, as
// YAML 1.2's core schema does: decimal, octal 0o, hexadecimal 0x, a
// fraction or an exponent, and infinity and not a number.
var azureNumber = regexp.MustCompile(`^([-+]?[0-9]+|0o[0-7]+|0x[0-9a-fA-F]+|[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?|[-+]?\.(inf|Inf|INF)|\.(nan|NaN|NAN))$`)

// plainInteger matches a decimal integer whose string form is its text.
var plainInteger = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})$`)
