package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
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

// node is a value of a provisioning file or a dashboard as the file wrote
// it.
type node struct {
	kind nodeKind
	text string // a scalar's text, its escapes read
	line int    // the line it starts on, as errata counts lines
	null bool   // a scalar that is null: YAML's empty, ~ or null, JSON's null
	// str marks a scalar Grafana reads as a string: a YAML scalar yaml.v3
	// resolves to !!str and a JSON string.
	str bool
	// odd marks a scalar whose text is not what Grafana keeps: one under a
	// tag, a number or a boolean written another way than Grafana writes it
	// back, and a JSON string that holds U+FFFD, which encoding/json also
	// writes for an escape of a lone surrogate.
	odd   bool
	keys  []*node
	vals  []*node        // a mapping's values, by keys, or a list's items
	index map[string]int // a mapping's key, by its text, to its place in keys
}

// get is the value of the key name in the mapping n, and nil when n is no
// mapping or has no such key, or its value is null, which Grafana reads as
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

// newMapping is a mapping of keys and vals at line.
func newMapping(line int, keys, vals []*node) *node {
	n := &node{kind: mappingNode, line: line, keys: keys, vals: vals, index: make(map[string]int, len(keys))}
	for i, k := range keys {
		n.index[k.text] = i
	}
	return n
}

// shapes names each node kind in a message.
var shapes = map[nodeKind]string{scalarNode: "a scalar", mappingNode: "a mapping", sequenceNode: "a list"}

// shaped is the value of the key name in the mapping n, nil when n sets
// none or sets null, and an error naming its line when it is of another
// kind than want: Grafana loads these keys into typed fields and refuses a
// value of the wrong shape, so the plugin must not read one as left out.
func shaped(file string, n *node, name string, want nodeKind) (*node, error) {
	v := n.get(name)
	if v != nil && v.kind != want {
		return nil, fmt.Errorf("%s:%d: %s is %s, where Grafana reads %s", file, v.line, name, shapes[v.kind], shapes[want])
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

// The densest file a parser may build a tree of is bounded by max_bytes:
// a file may hold at most one node for every bytesPerNode bytes, counted
// in one pass before it is parsed, as errata's built in yaml and json
// readers count theirs (owner, 2026-11-20). The constants are the ones
// those readers measured with the same parsers, yaml.v3 and
// encoding/json: 7 for YAML and 8 for JSON (docs/reference.md, Limits).
var (
	yamlNodes = nodeCount{bytesPerNode: 7, starts: "\n\r,:[{", beforeSpace: "-?"}
	jsonNodes = nodeCount{bytesPerNode: 8, starts: ",:[{"}
)

// nodeCount is what the node bound knows of a format: the bytes after which
// its parser can start a node, those that start one only before white
// space, and how many bytes of max_bytes allow one node.
type nodeCount struct {
	bytesPerNode int64
	starts       string
	beforeSpace  string
}

// count is an upper bound on the nodes the parser builds from data: two
// for the start of the file and two for each byte after which a node can
// start, since at most two start at one place, a collection and its first
// key or item.
func (c nodeCount) count(data []byte) int64 {
	n := int64(2)
	for i, b := range data {
		if strings.IndexByte(c.starts, b) >= 0 || strings.IndexByte(c.beforeSpace, b) >= 0 && (i+1 == len(data) || isBlank(data[i+1])) {
			n++
		}
	}
	return 2 * n
}

// isBlank reports whether b is white space to YAML.
func isBlank(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// check refuses data, of the file named file, when it may hold more nodes
// than maxBytes allows.
func (c nodeCount) check(file string, data []byte, maxBytes int64) error {
	if n, limit := c.count(data), maxBytes/c.bytesPerNode; n > limit {
		return fmt.Errorf("%s: may hold %d nodes, past the limit of %d, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", file, n, limit, c.bytesPerNode)
	}
	return nil
}

// maxDepth is how deep a file may nest its mappings and lists. The tree is
// walked by recursion, and a real dashboard nests a few dozen levels.
const maxDepth = 1000

// lines finds the line of a byte offset of one file, as errata counts
// lines.
type lines struct {
	starts []int
}

// lineAt is the line, counted from 1, that holds byte off.
func (l lines) lineAt(off int) int {
	n, _ := slices.BinarySearch(l.starts, off+1)
	return n
}

// last is the file's last line.
func (l lines) last() int { return len(l.starts) }

// yamlBreaks are the line breaks YAML reads beside LF and CR, which errata
// does not count: NEL, LS and PS.
var yamlBreaks = []string{"\u0085", " ", " "}

// parseYAML reads a provisioning file, or a Helm values file when helm is
// set, as one YAML document, a mapping; a file that holds only comments
// is an empty mapping. The file must be UTF-8.
func parseYAML(file string, data []byte, maxBytes int64, helm bool) (*node, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: is not UTF-8, which YAML is", file)
	}
	l := lines{lineend.Starts(data)}
	for _, b := range yamlBreaks {
		if i := bytes.Index(data, []byte(b)); i >= 0 {
			return nil, fmt.Errorf("%s:%d: holds %s, which YAML reads as a line end and errata does not; write it as an escape in a quoted string", file, l.lineAt(i), strconv.QuoteToASCII(b))
		}
	}
	if err := yamlNodes.check(file, data, maxBytes); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return newMapping(1, nil, nil), nil
	} else if err != nil {
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: holds more than one YAML document; Grafana reads the first alone", file)
	}
	c := converter{file: file, last: l.last(), helm: helm}
	return c.document(doc.Content[0])
}

// converter turns yaml.v3's nodes into a tree, refusing what a reader of
// the file would not expect Grafana to read: an alias, a merge key, and a
// key that repeats another, which yaml.v3 refuses, or is no plain string.
// helm marks a Helm values file, which Helm reads as YAML 1.1 and writes
// out again before Grafana reads it.
type converter struct {
	file string
	last int
	helm bool
}

// document is the mapping a document holds, refusing one that holds
// anything else; an empty document is an empty mapping.
func (c converter) document(y *yaml.Node) (*node, error) {
	if y.Kind == yaml.ScalarNode && y.ShortTag() == "!!null" {
		return newMapping(c.line(y), nil, nil), nil
	}
	if y.Kind != yaml.MappingNode {
		return nil, c.fail(y, "the document is no mapping of keys, which a provisioning file and a values file are")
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

// scalar is the node of a scalar y. yaml.v3, which Grafana reads its
// provisioning files with, types a plain scalar: a string is its text, and
// a number or a boolean Grafana keeps as a number or a boolean, which is
// its text only when written as Grafana writes it back. A Helm values file
// is read by Helm as YAML 1.1 first, which types yes, on, 010 and the like
// too.
func (c converter) scalar(y *yaml.Node) *node {
	tag := y.ShortTag()
	n := &node{kind: scalarNode, text: y.Value, line: c.line(y), null: tag == "!!null", str: tag == "!!str"}
	plain := y.Style&^yaml.TaggedStyle == 0
	switch {
	case written(y):
		n.odd = tag != "!!str"
		n.null = false
	case plain && c.helm && yaml11Typed(y.Value):
		n.odd, n.str = true, false
	case !n.str && !n.null:
		n.odd = !canonical.MatchString(y.Value)
	}
	return n
}

// written reports whether the file wrote a tag on y: the tag yaml.v3
// resolves for an untagged node is not the file's.
func written(y *yaml.Node) bool {
	return y.Style&yaml.TaggedStyle != 0 || strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!")
}

// canonical matches a number or a boolean written as encoding/json writes
// it back: true, false, an integer of at most 15 digits, which a float64
// holds exactly, without a sign but minus or leading zeros, and a decimal
// of at most 9 digits before the point and 6 after it, which ends in a
// digit other than 0. encoding/json writes a float below 1e-6 with an
// exponent, and -0 as 0.
var canonical = regexp.MustCompile(`^(true|false|0|-?[1-9][0-9]{0,14}|-?(0|[1-9][0-9]{0,8})\.[0-9]{0,5}[1-9])$`)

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

// mapping converts a mapping, refusing a key Grafana would not read as the
// file writes it.
func (c converter) mapping(y *yaml.Node, depth int) (*node, error) {
	var keys, vals []*node
	seen := map[string]bool{}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k := y.Content[i]
		if err := c.checkKey(k, seen); err != nil {
			return nil, err
		}
		v, err := c.convert(y.Content[i+1], depth+1)
		if err != nil {
			return nil, err
		}
		keys, vals = append(keys, c.scalar(k)), append(vals, v)
	}
	return newMapping(c.line(y), keys, vals), nil
}

// checkKey refuses k, a key of a mapping whose keys so far are seen: a key
// that is no scalar, carries a tag, is a merge key or repeats one, which
// yaml.v3 refuses.
func (c converter) checkKey(k *yaml.Node, seen map[string]bool) error {
	switch {
	case k.Kind != yaml.ScalarNode:
		return c.fail(k, "a key is a mapping, a list or an alias; the plugin reads only a string as a key")
	case written(k):
		return c.fail(k, "the key %s carries the tag %s; write the key without one", strconv.Quote(k.Value), k.Tag)
	case k.Value == "<<" && k.Style == 0:
		return c.fail(k, "a merge key (<<): the plugin reads no YAML merge; write the keys out")
	case seen[k.Value]:
		return c.fail(k, "the key %s is repeated in one mapping, which Grafana refuses", strconv.Quote(k.Value))
	}
	seen[k.Value] = true
	return nil
}

// yaml11Typed reports whether a plain scalar's text is one YAML 1.1, which
// Helm reads a values file as, types as a boolean, a null or a number
// written another way than its decimal digits: Helm writes such a value
// back as true, false, null or the number, and Grafana reads that.
func yaml11Typed(text string) bool {
	return yaml11Bool.MatchString(text) || yaml11Number.MatchString(text)
}

// yaml11Bool matches a plain scalar YAML 1.1 reads as a boolean other than
// true and false as written.
var yaml11Bool = regexp.MustCompile(`^(y|Y|yes|Yes|YES|n|N|no|No|NO|True|TRUE|False|FALSE|on|On|ON|off|Off|OFF)$`)

// yaml11Number matches a plain scalar YAML 1.1 reads as a number written
// another way than its decimal digits: an octal 0 prefix, a base prefix, an
// underscore, base 60, an exponent, or infinity and not a number.
var yaml11Number = regexp.MustCompile(`^[-+]?(0[0-7_]+|0[xob][0-9a-fA-F_]+|[0-9][0-9_]*(:[0-5]?[0-9])+(\.[0-9_]*)?|[0-9][0-9_]*_[0-9_]*(\.[0-9_]*)?|([0-9][0-9_]*)?\.[0-9_]*[eE][-+]?[0-9]+|[0-9][0-9_]*(\.[0-9_]*)?[eE][-+]?[0-9]+|\.(inf|Inf|INF)|\.(nan|NaN|NAN))$`)

// parseJSON reads a dashboard, which Grafana reads as JSON whatever the
// file's name, token by token, so each node keeps the line it starts on.
// The top must be an object.
func parseJSON(file string, data []byte, maxBytes int64) (*node, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, fmt.Errorf("%s: is not JSON, which Grafana reads a dashboard file as", file)
	}
	if err := jsonNodes.check(file, data, maxBytes); err != nil {
		return nil, err
	}
	p := &jsonParser{file: file, data: data, l: lines{lineend.Starts(data)}, dec: json.NewDecoder(bytes.NewReader(data))}
	p.dec.UseNumber()
	top, err := p.value(0)
	if err == nil && top.kind != mappingNode {
		err = fmt.Errorf("%s:%d: the dashboard is %s, where Grafana reads an object", file, top.line, shapes[top.kind])
	}
	return top, err
}

// jsonParser reads a JSON file into a tree.
type jsonParser struct {
	file string
	data []byte
	l    lines
	dec  *json.Decoder
}

// next is the next token and the line it starts on: the first byte past
// the last token that is no white space, comma or colon.
func (p *jsonParser) next() (json.Token, int, error) {
	off := int(p.dec.InputOffset())
	for off < len(p.data) && strings.IndexByte(" \t\r\n,:", p.data[off]) >= 0 {
		off++
	}
	tok, err := p.dec.Token()
	return tok, p.l.lineAt(off), err
}

// value reads the value whose first token is next, at depth.
func (p *jsonParser) value(depth int) (*node, error) {
	tok, line, err := p.next()
	if err != nil {
		return nil, fmt.Errorf("%s:%d: %w", p.file, line, err)
	}
	if depth > maxDepth {
		return nil, fmt.Errorf("%s:%d: nested more than %d levels deep, the limit", p.file, line, maxDepth)
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			return p.object(line, depth)
		}
		return p.array(line, depth)
	case string:
		return &node{kind: scalarNode, text: t, str: true, odd: strings.ContainsRune(t, utf8.RuneError), line: line}, nil
	case nil:
		return &node{kind: scalarNode, text: "null", null: true, line: line}, nil
	}
	text := jsonText(tok)
	return &node{kind: scalarNode, text: text, odd: !canonical.MatchString(text), line: line}, nil
}

// jsonText is the text of a number, true or false as the file wrote it.
func jsonText(tok json.Token) string {
	if b, ok := tok.(bool); ok {
		return strconv.FormatBool(b)
	}
	return string(tok.(json.Number))
}

// object reads the members of an object that starts at line, refusing a
// key it repeats: encoding/json keeps the last, and a reader of the file
// would not know which.
func (p *jsonParser) object(line, depth int) (*node, error) {
	var keys, vals []*node
	seen := map[string]bool{}
	for p.dec.More() {
		k, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		if seen[k.text] {
			return nil, fmt.Errorf("%s:%d: the key %s is repeated in one object; Grafana keeps the last", p.file, k.line, strconv.Quote(k.text))
		}
		seen[k.text] = true
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		keys, vals = append(keys, k), append(vals, v)
	}
	_, _, err := p.next()
	return newMapping(line, keys, vals), err
}

// array reads the items of an array that starts at line.
func (p *jsonParser) array(line, depth int) (*node, error) {
	var items []*node
	for p.dec.More() {
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	_, _, err := p.next()
	return &node{kind: sequenceNode, line: line, vals: items}, err
}
