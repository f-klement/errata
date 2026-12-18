package openapi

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

// node is a value of a document or of a file a $ref names, in YAML or
// JSON, as the file wrote it.
type node struct {
	kind nodeKind
	text string // a scalar's text, its escapes read
	// str marks a scalar a loader reads as a string: a quoted, block or
	// plain YAML scalar yaml.v3 resolves to !!str, one tagged !!str, and a
	// JSON string. OpenAPI's string fields, such as a server's url, take
	// nothing else, and the loaders differ on what they make of the rest.
	str bool
	// odd marks a scalar whose text is not what a loader reads: one under
	// a tag other than !!str, and a JSON string that holds U+FFFD, which
	// encoding/json also writes for an escape of a lone surrogate.
	odd   bool
	line  int // the line it starts on, as errata counts lines
	keys  []*node
	vals  []*node        // a mapping's values, by keys, or a list's items
	index map[string]int // a mapping's key, by its text, to its place in keys
}

// member is the value of the key k of a mapping, or nil.
func (n *node) member(k string) *node {
	if i, ok := n.index[k]; ok {
		return n.vals[i]
	}
	return nil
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
// walked by recursion, and a real document nests a few dozen levels.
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

// parseFile reads a document or a file a $ref names: JSON when the whole
// file is JSON, and YAML otherwise, as the loaders of OpenAPI tools read a
// file whatever its name. The file must be UTF-8.
func parseFile(file string, data []byte, maxBytes int64) (*node, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: is not UTF-8, which OpenAPI's JSON and YAML are", file)
	}
	l := lines{lineend.Starts(data)}
	if json.Valid(data) {
		return parseJSON(file, data, maxBytes, l)
	}
	return parseYAML(file, data, maxBytes, l)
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
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: holds more than one YAML document; an OpenAPI file is one", file)
	}
	c := yamlConverter{file: file, last: l.last(), anchors: map[*yaml.Node]*node{}}
	return c.convert(doc.Content[0], 0)
}

// yamlConverter turns yaml.v3's nodes into a tree, refusing what OpenAPI's
// loaders read apart: a merge key, which YAML 1.2 does not have, a key
// that repeats another, and a key that is no scalar or carries a tag
// other than !!str. An alias is the node of its anchor, converted once.
type yamlConverter struct {
	file    string
	last    int
	anchors map[*yaml.Node]*node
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
	if y.Kind == yaml.AliasNode {
		return c.alias(y)
	}
	n, err := c.fresh(y, depth)
	if err == nil && y.Anchor != "" {
		c.anchors[y] = n
	}
	return n, err
}

// fresh converts y, which is no alias.
func (c yamlConverter) fresh(y *yaml.Node, depth int) (*node, error) {
	switch y.Kind {
	case yaml.MappingNode:
		return c.mapping(y, depth)
	case yaml.SequenceNode:
		items, err := c.items(y.Content, depth)
		return &node{kind: sequenceNode, line: c.line(y), vals: items}, err
	case yaml.ScalarNode, yaml.AliasNode, yaml.DocumentNode:
		// a scalar: convert takes an alias, and parseYAML hands on a
		// document's content, never the document
	}
	tag := y.ShortTag()
	if y.Style == 0 && tag == "!!merge" {
		return nil, c.fail(y, "a plain << is YAML 1.1's merge, which YAML 1.2 does not have; quote it")
	}
	return &node{kind: scalarNode, text: y.Value, str: tag == "!!str", odd: written(y) && tag != "!!str", line: c.line(y)}, nil
}

// written reports whether the file wrote a tag on y: the tag yaml.v3
// resolves for an untagged node is not the file's.
func written(y *yaml.Node) bool {
	return y.Style&yaml.TaggedStyle != 0 || strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!")
}

// alias is the node of y's anchor, the one tree the anchor converted to
// where it stands, which YAML puts before every alias of it: a value read
// through an alias is at the anchor's line, and a file of aliases of
// aliases costs no more than its nodes.
func (c yamlConverter) alias(y *yaml.Node) (*node, error) {
	if n, ok := c.anchors[y.Alias]; ok {
		return n, nil
	}
	return nil, c.fail(y, "the alias *%s stands inside its own anchor", y.Value)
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

// mapping converts a mapping, refusing a key the loaders would not read
// as the file writes it.
func (c yamlConverter) mapping(y *yaml.Node, depth int) (*node, error) {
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
	return newMapping(c.line(y), ks, vs), nil
}

// decimalKey is a plain key YAML reads as an integer that every loader
// writes back as the same text, such as a status code 200.
var decimalKey = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})$`)

// checkKey refuses k, a key of a mapping whose keys so far are seen: a
// key that is no scalar, carries a tag other than !!str, is a plain
// scalar YAML types as other than a string or a decimal integer, is a
// merge key or repeats one.
func (c yamlConverter) checkKey(k *yaml.Node, seen map[string]bool) error {
	switch {
	case k.Kind != yaml.ScalarNode:
		return c.fail(k, "a key is a mapping, a list or an alias; OpenAPI's keys are strings")
	case written(k) && k.ShortTag() != "!!str":
		return c.fail(k, "the key %s carries the tag %s; write the key without one", strconv.Quote(k.Value), k.Tag)
	case typedKey(k):
		return c.fail(k, "the key %s is a YAML %s, which the loaders write as different strings; quote it", strconv.Quote(k.Value), strings.TrimPrefix(k.ShortTag(), "!!"))
	case k.Value == "<<" && k.Style == 0:
		return c.fail(k, "a merge key (<<): YAML 1.2 has no merge, and OpenAPI's loaders read it apart; write the keys out")
	case seen[k.Value]:
		return c.fail(k, "the key %s is repeated in one mapping, which the loaders read apart: some keep the first, some the last, some refuse the file", strconv.Quote(k.Value))
	}
	seen[k.Value] = true
	return nil
}

// typedKey reports whether k is a plain scalar YAML types as other than a
// string, a merge key or a decimal integer.
func typedKey(k *yaml.Node) bool {
	return !written(k) && k.ShortTag() != "!!str" && k.ShortTag() != "!!merge" && !decimalKey.MatchString(k.Value)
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
		return &node{kind: scalarNode, text: t, str: true, odd: strings.ContainsRune(t, utf8.RuneError), line: line}, nil
	}
	return &node{kind: scalarNode, text: jsonText(tok), line: line}, nil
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
			return nil, fmt.Errorf("%s:%d: the key %s is repeated in one object, which the loaders read apart: some keep the first, some the last, some refuse the file", p.file, k.line, strconv.Quote(k.text))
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
