package rego

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// template is one Gatekeeper ConstraintTemplate of a YAML file: its name,
// the kind of Constraint it defines, and the Rego of its targets, each
// target's rego and then its libs.
type template struct {
	name     string
	kind     string
	kindLine int // 0 when the template names no kind
	sources  []source
}

// source is one Rego string of a template: its text, and where it starts.
// A literal block scalar keeps the file's lines, so line k of its text is
// on line at+k of the file; any other style folds or escapes them, so
// every line of its text is placed at at, the line where the string
// starts.
type source struct {
	text    string
	at      int
	literal bool
	where   string // the string's place in the template, such as spec.targets[0].rego
	lines   lines  // the starts of the text's lines
}

// lineOf is the line of the file that holds byte off of the source's text.
func (s source) lineOf(off int) int {
	if !s.literal {
		return s.at
	}
	return s.at + s.lines.line(off)
}

// bytesPerNode is how many bytes of max_bytes a node of YAML takes before
// the file is decoded, as the prometheus and openapi plugins count it:
// yaml.v3 builds a tree of about that many bytes for each node it decodes.
const bytesPerNode = 7

// yamlBreaks are the line breaks YAML reads beside LF and CR, which errata
// does not count: NEL, LS and PS.
var yamlBreaks = []string{"\u0085", " ", " "}

// templateAPI is the group of a ConstraintTemplate's apiVersion.
const templateAPI = "templates.gatekeeper.sh/"

// templates reads the ConstraintTemplates of a YAML file, in the order its
// documents hold them, and passes over every other document. The file
// must be UTF-8, count its lines as errata does, and hold at most the
// nodes maxBytes allows.
func templates(file string, data []byte, maxBytes int64) ([]template, error) {
	if err := checkYAML(file, data, maxBytes); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []template
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
		}
		t, ok, err := readTemplate(yamlFile{file}, doc.Content[0])
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, t)
		}
	}
}

// checkYAML refuses a file yaml.v3 would read other than errata: not
// UTF-8, with a line break errata does not count, or with more nodes than
// maxBytes allows.
func checkYAML(file string, data []byte, maxBytes int64) error {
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

// nodeCount is an upper bound on the nodes yaml.v3 builds from data: two
// for the start of the file and two for each byte after which a node can
// start, since at most two start at one place, a collection and its first
// key or item.
func nodeCount(data []byte) int64 {
	n := int64(2)
	for i, b := range data {
		starts := strings.IndexByte("\n\r,:[{", b) >= 0
		beforeSpace := (b == '-' || b == '?') && (i+1 == len(data) || strings.IndexByte(" \t\n\r", data[i+1]) >= 0)
		if starts || beforeSpace {
			n++
		}
	}
	return 2 * n
}

// yamlFile names the file a template comes from in a refusal.
type yamlFile struct{ name string }

// fail is a refusal at y.
func (f yamlFile) fail(y *yaml.Node, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", f.name, max(1, y.Line), fmt.Sprintf(format, args...))
}

// readTemplate is the ConstraintTemplate root holds, and whether it holds
// one: a mapping whose apiVersion is templates.gatekeeper.sh's and whose
// kind is ConstraintTemplate. Any other document is no template.
func readTemplate(f yamlFile, root *yaml.Node) (template, bool, error) {
	if root.Kind != yaml.MappingNode {
		return template{}, false, nil
	}
	kind, err := f.text(root, "kind")
	if err != nil || kind == nil || kind.Value != "ConstraintTemplate" {
		return template{}, false, err
	}
	api, err := f.text(root, "apiVersion")
	if err != nil || api == nil || !strings.HasPrefix(api.Value, templateAPI) {
		return template{}, false, err
	}
	t, err := f.templateOf(root)
	return t, err == nil, err
}

// templateOf reads a ConstraintTemplate's name, its kind and its Rego.
func (f yamlFile) templateOf(root *yaml.Node) (template, error) {
	var t template
	name, err := f.path(root, "metadata", "name")
	if err != nil {
		return t, err
	}
	if name == nil || name.Kind != yaml.ScalarNode {
		return t, f.fail(root, "the ConstraintTemplate has no metadata.name")
	}
	t.name = name.Value
	kind, err := f.text(root, "spec", "crd", "spec", "names", "kind")
	if err != nil {
		return t, err
	}
	if kind != nil {
		t.kind, t.kindLine = kind.Value, kind.Line
	}
	t.sources, err = f.targets(root)
	return t, err
}

// targets reads the Rego of every target of a template.
func (f yamlFile) targets(root *yaml.Node) ([]source, error) {
	var out []source
	targets, err := f.path(root, "spec", "targets")
	if err != nil || targets == nil {
		return nil, err
	}
	if targets.Kind != yaml.SequenceNode {
		return nil, f.fail(targets, "spec.targets is no list")
	}
	for i, target := range targets.Content {
		srcs, err := f.target(target, "spec.targets["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		out = append(out, srcs...)
	}
	return out, nil
}

// target reads one target's rego and libs. A target whose code holds a
// Rego engine is refused: Gatekeeper reads that Rego in place of rego, or
// beside it, and the plugin does not read it, so a rule it defines would
// be missed.
func (f yamlFile) target(target *yaml.Node, where string) ([]source, error) {
	if target.Kind != yaml.MappingNode {
		return nil, f.fail(target, "%s is no mapping", where)
	}
	if err := f.noRegoCode(target, where); err != nil {
		return nil, err
	}
	var out []source
	rego, err := f.path(target, "rego")
	if err != nil {
		return nil, err
	}
	if rego != nil {
		src, err := f.source(rego, where+".rego")
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	libs, err := f.libs(target, where)
	return append(out, libs...), err
}

// libs reads a target's libs, each a string of Rego.
func (f yamlFile) libs(target *yaml.Node, where string) ([]source, error) {
	var out []source
	libs, err := f.path(target, "libs")
	if err != nil || libs == nil {
		return out, err
	}
	if libs.Kind != yaml.SequenceNode {
		return nil, f.fail(libs, "%s.libs is no list", where)
	}
	for i, lib := range libs.Content {
		src, err := f.source(lib, where+".libs["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, nil
}

// noRegoCode refuses a target whose code names the Rego engine.
func (f yamlFile) noRegoCode(target *yaml.Node, where string) error {
	code, err := f.path(target, "code")
	if err != nil || code == nil || code.Kind != yaml.SequenceNode {
		return err
	}
	for _, c := range code.Content {
		engine, err := f.text(c, "engine")
		if err != nil {
			return err
		}
		if engine != nil && engine.Value == "Rego" {
			return f.fail(engine, "%s.code holds the Rego engine, whose source the plugin does not read; write the Rego in %s.rego", where, where)
		}
	}
	return nil
}

// source is the Rego string y holds, at where.
func (f yamlFile) source(y *yaml.Node, where string) (source, error) {
	if y.Kind != yaml.ScalarNode || y.Tag != "!!str" {
		return source{}, f.fail(y, "%s is no string", where)
	}
	return source{text: y.Value, at: y.Line, literal: y.Style == yaml.LiteralStyle, where: where, lines: linesOf([]byte(y.Value))}, nil
}

// text is the scalar the keys lead to from m, as path follows them, or
// nil when there is none or the node there is no scalar.
func (f yamlFile) text(m *yaml.Node, keys ...string) (*yaml.Node, error) {
	y, err := f.path(m, keys...)
	if err != nil || y == nil || y.Kind != yaml.ScalarNode {
		return nil, err
	}
	return y, nil
}

// path is the node the keys lead to from m, one mapping after another, or
// nil when one of them is missing or a step is no mapping. An alias, a
// merge key and a key written twice on the way are refused: Kubernetes
// reads a manifest strictly and the plugin does not follow aliases.
func (f yamlFile) path(m *yaml.Node, keys ...string) (*yaml.Node, error) {
	for _, key := range keys {
		found, err := f.under(m, key)
		if found == nil || err != nil {
			return nil, err
		}
		m = found
	}
	return m, nil
}

// under is the value of key in mapping m, or nil when m is no mapping or
// holds no such key, refusing what path refuses.
func (f yamlFile) under(m *yaml.Node, key string) (*yaml.Node, error) {
	if m.Kind != yaml.MappingNode {
		return nil, nil
	}
	var found *yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch {
		case k.Kind == yaml.AliasNode:
			return nil, f.fail(k, "an alias as a key: the plugin reads no YAML alias in a ConstraintTemplate; write the key out")
		case k.Tag == "!!merge":
			return nil, f.fail(k, "a merge key: the plugin reads no YAML merge in a ConstraintTemplate; write the keys out")
		case k.Value != key:
			continue
		case v.Kind == yaml.AliasNode:
			return nil, f.fail(v, "an alias under %s: the plugin reads no YAML alias in a ConstraintTemplate; write the value out", strconv.Quote(key))
		case found != nil:
			return nil, f.fail(k, "the key %s is written twice", strconv.Quote(key))
		}
		found = v
	}
	return found, nil
}
