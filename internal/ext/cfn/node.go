package cfn

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// node is a value of a template, a parameter file or a buildspec, in YAML
// or JSON, as the file wrote it.
type node struct {
	kind  nodeKind
	tag   string // the tag the file wrote on it, such as !Ref or !!str; "" for none
	text  string // a scalar's text, its escapes read
	plain bool   // a scalar a loader types by its text: a plain YAML scalar, or a JSON number, true, false or null
	line  int    // the line it starts on, as errata counts lines
	// lossy marks a JSON string that holds U+FFFD, which encoding/json also
	// writes for an escape of a lone surrogate, so its text may not be the
	// file's.
	lossy bool
	keys  []*node
	vals  []*node        // a mapping's values, by keys, or a list's items
	index map[string]int // a mapping's key, by its text, to its place in keys
	// merged is the two nodes, global and local, a SAM global merges into
	// this one, a mapping or a list; nil for a node the file wrote.
	merged *[2]*node
	// transformed marks a node SAM's merge made that a snippet AWS::Include
	// splices in may set, which a node the file wrote tells by its keys.
	transformed bool
}

// newMapping is a mapping of keys and vals at line.
func newMapping(line int, keys, vals []*node) *node {
	n := &node{kind: mappingNode, line: line, keys: keys, vals: vals, index: make(map[string]int, len(keys))}
	for i, k := range keys {
		n.index[k.text] = i
	}
	return n
}

// The densest file a parser may build a tree of is bounded by max_bytes:
// a file may hold at most one node for every bytesPerNode bytes, counted
// in one pass before it is parsed, as errata's built in yaml, json and
// toml readers count theirs (owner, 2026-11-20). The constants are the
// ones those readers measured with the same parsers, yaml.v3, encoding/json
// and go-toml's unstable parser, over trees of the same size: 7 for YAML,
// 8 for JSON and 3 for TOML (docs/reference.md, Limits).
var (
	yamlNodes = nodeCount{bytesPerNode: 7, starts: "\n\r,:[{", beforeSpace: "-?"}
	jsonNodes = nodeCount{bytesPerNode: 8, starts: ",:[{"}
	tomlNodes = nodeCount{bytesPerNode: 3, starts: "\n=,[{."}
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
// walked by recursion, and a real template nests a few dozen levels.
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

// parseDocument reads a template or a buildspec: JSON when the whole file
// is JSON, as CloudFormation reads it, and YAML otherwise. The file must be
// UTF-8 and hold one mapping.
func parseDocument(file string, data []byte, maxBytes int64) (*node, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: is not UTF-8, which a template is", file)
	}
	l := lines{lineend.Starts(data)}
	var root *node
	var err error
	if json.Valid(data) {
		root, err = parseJSON(file, data, maxBytes, l)
	} else {
		root, err = parseYAML(file, data, maxBytes, l)
	}
	if err != nil {
		return nil, err
	}
	if root.kind != mappingNode || root.tag != "" {
		return nil, fmt.Errorf("%s:%d: the file is no mapping of sections, which a template and a buildspec are", file, root.line)
	}
	return root, nil
}

// yamlBreaks are the line breaks YAML 1.1 reads beside LF and CR, which
// errata does not count: NEL, LS and PS.
var yamlBreaks = []string{"\u0085", " ", " "}

// parseYAML reads data as one YAML document.
func parseYAML(file string, data []byte, maxBytes int64, l lines) (*node, error) {
	for _, b := range yamlBreaks {
		if i := bytes.Index(data, []byte(b)); i >= 0 {
			return nil, fmt.Errorf("%s:%d: holds %s, which YAML 1.1 reads as a line end and errata does not; write it as an escape in a quoted string", file, l.lineAt(i), strconv.QuoteToASCII(b))
		}
	}
	if err := yamlNodes.check(file, data, maxBytes); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: is empty, or holds only comments", file)
	} else if err != nil {
		return nil, fmt.Errorf("%s: %w", file, yamlError(err))
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: holds more than one YAML document; a template is one", file)
	}
	c := yamlConverter{file: file, last: l.last()}
	return c.convert(doc.Content[0], 0)
}

// yamlError is err without yaml.v3's prefix "yaml: ".
func yamlError(err error) error {
	return errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
}

// yamlConverter turns yaml.v3's nodes into a tree, refusing what
// CloudFormation refuses or reads apart from its text: an alias, a merge
// key, a key that repeats another, a key that is no scalar or that carries
// a tag.
type yamlConverter struct {
	file string
	last int
}

// line is where y starts, kept inside the file: yaml.v3 puts an empty
// node at the end of the file one line past it.
func (c yamlConverter) line(y *yaml.Node) int { return max(1, min(y.Line, c.last)) }

// fail is a refusal at y.
func (c yamlConverter) fail(y *yaml.Node, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", c.file, c.line(y), fmt.Sprintf(format, args...))
}

func (c yamlConverter) convert(y *yaml.Node, depth int) (*node, error) {
	if depth > maxDepth {
		return nil, c.fail(y, "nested more than %d levels deep, the limit", maxDepth)
	}
	tag := writtenTag(y)
	if err := c.checkType(y, tag); err != nil {
		return nil, err
	}
	switch y.Kind {
	case yaml.AliasNode:
		return nil, c.fail(y, "alias *%s: CloudFormation reads no YAML alias; write the value out", y.Value)
	case yaml.MappingNode:
		return c.mapping(y, tag, depth)
	case yaml.SequenceNode:
		items, err := c.items(y.Content, depth)
		return &node{kind: sequenceNode, tag: tag, line: c.line(y), vals: items}, err
	default: // a scalar; parseYAML hands on a document's content, never the document
		return &node{kind: scalarNode, tag: tag, text: y.Value, plain: y.Style&^yaml.TaggedStyle == 0, line: c.line(y)}, nil
	}
}

// writtenTag is the tag the file wrote on y, such as !Ref or !!str, and ""
// when it wrote none: the tag yaml.v3 resolves for an untagged node is not
// the file's.
func writtenTag(y *yaml.Node) string {
	if y.Style&yaml.TaggedStyle != 0 || strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!") {
		return y.Tag
	}
	return ""
}

// checkType refuses y, under the tag the file wrote on it, when
// CloudFormation's loaders refuse it: a plain <<, which YAML 1.1 types as
// a merge, outside a key; a mapping or a list under a tag of a scalar
// type; and a scalar under one whose type does not read its text.
func (c yamlConverter) checkType(y *yaml.Node, tag string) error {
	reads, core := coreTypes[tag]
	switch {
	case y.Kind == yaml.ScalarNode && tag == "" && y.Style == 0 && y.Value == "<<":
		return c.fail(y, "a plain << is YAML 1.1's merge, which CloudFormation's loaders refuse as a value; quote it")
	case !core:
		return nil
	case y.Kind != yaml.ScalarNode:
		return c.fail(y, "the tag %s types a scalar, and CloudFormation's loaders refuse it on a mapping or a list; write the value without it", tag)
	case !reads(y.Value):
		return c.fail(y, "%s %s is no value of its type that CloudFormation's loaders both read; write it without the tag", tag, strconv.Quote(y.Value))
	}
	return nil
}

// items converts each of ys one level deeper.
func (c yamlConverter) items(ys []*yaml.Node, depth int) ([]*node, error) {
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

// mapping converts a mapping, refusing a key CloudFormation would not read
// as the file writes it.
func (c yamlConverter) mapping(y *yaml.Node, tag string, depth int) (*node, error) {
	var keys, vals []*yaml.Node
	seen := map[string]bool{}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k := y.Content[i]
		if err := c.checkKey(k, seen); err != nil {
			return nil, err
		}
		keys, vals = append(keys, k), append(vals, y.Content[i+1])
	}
	ks, err := c.items(keys, depth)
	if err != nil {
		return nil, err
	}
	vs, err := c.items(vals, depth)
	if err != nil {
		return nil, err
	}
	n := newMapping(c.line(y), ks, vs)
	n.tag = tag
	return n, nil
}

// checkKey refuses k, a key of a mapping whose keys so far are seen: a
// key that is no scalar, carries a tag, is a merge key, is a plain key
// YAML 1.1 may type (typedKey) or repeats one.
func (c yamlConverter) checkKey(k *yaml.Node, seen map[string]bool) error {
	switch {
	case k.Kind != yaml.ScalarNode:
		return c.fail(k, "a key is a mapping, a list or an alias; CloudFormation reads only a string as a key")
	case writtenTag(k) != "":
		return c.fail(k, "the key %s carries the tag %s; write the key without one", strconv.Quote(k.Value), k.Tag)
	case k.Value == "<<" && k.Style == 0:
		return c.fail(k, "a merge key (<<): CloudFormation reads no YAML merge; write the keys out")
	case k.Style == 0 && typedKey(k.Value):
		return c.fail(k, "the key %s, not quoted, may be a boolean, a number, a date or a null to CloudFormation's YAML loaders, which then name it by another text or refuse it; quote it", strconv.Quote(k.Value))
	case seen[k.Value]:
		return c.fail(k, "the key %s is repeated in one mapping, which CloudFormation leaves undefined", strconv.Quote(k.Value))
	}
	seen[k.Value] = true
	return nil
}

// parseJSON reads data, which json.Valid holds JSON, token by token, so
// each node keeps the line it starts on.
func parseJSON(file string, data []byte, maxBytes int64, l lines) (*node, error) {
	if err := jsonNodes.check(file, data, maxBytes); err != nil {
		return nil, err
	}
	p := &jsonParser{file: file, data: data, l: l, dec: json.NewDecoder(bytes.NewReader(data))}
	p.dec.UseNumber()
	return p.value(0)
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
		return &node{kind: scalarNode, text: t, line: line, lossy: strings.ContainsRune(t, utf8.RuneError)}, nil
	}
	return &node{kind: scalarNode, text: jsonText(tok), plain: true, line: line}, nil
}

// jsonText is the text of a number, true, false or null as the file wrote
// it.
func jsonText(tok json.Token) string {
	switch t := tok.(type) {
	case json.Number:
		return string(t)
	case bool:
		return strconv.FormatBool(t)
	}
	return "null"
}

// object reads the members of an object that starts at line, refusing a
// key it repeats.
func (p *jsonParser) object(line, depth int) (*node, error) {
	var keys, vals []*node
	seen := map[string]bool{}
	for p.dec.More() {
		k, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		if seen[k.text] {
			return nil, fmt.Errorf("%s:%d: the key %s is repeated in one object, which CloudFormation leaves undefined", p.file, k.line, strconv.Quote(k.text))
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
