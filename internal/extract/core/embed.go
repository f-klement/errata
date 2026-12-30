package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
)

// Embedded is one step into a document a string holds, as a rule writes it
// under the embedded key of a yaml, json or toml extractor: the format the
// string is parsed in and the path read in the document. Gatus's config.yaml
// in a ConfigMap's data, or a runner's config.toml in a Helm value, is such a
// document.
type Embedded struct {
	Format string `json:"format"`
	Path   string `json:"path"`
	// reader reads the strings of a step whose format is a plugin's kind,
	// such as hcl (ADR 0040), and fields are that step's keys but format
	// as written, for errata list: PluginStep makes such a step. Both are
	// nil for a step of yaml, json or toml. They are unexported, so no
	// walk of a spec's types takes them for keys a config writes.
	reader StringReader
	fields map[string]json.RawMessage
}

// PluginStep is a step whose format is a plugin's kind: config makes it
// once it has decoded the step's keys but format, fields, as an entry of
// the plugin's kind and the plugin has built it, with r, the reader of
// its strings. path is the step's path when the plugin takes one, for a
// message.
func PluginStep(format, path string, fields map[string]json.RawMessage, r StringReader) Embedded {
	return Embedded{Format: format, Path: path, reader: r, fields: fields}
}

// MarshalJSON writes e as the config wrote it: format and path, or for a
// step of a plugin's format, format and every key of the plugin's entry.
func (e Embedded) MarshalJSON() ([]byte, error) {
	if e.fields == nil {
		return json.Marshal(struct {
			Format string `json:"format"`
			Path   string `json:"path"`
		}{e.Format, e.Path})
	}
	out := make(map[string]json.RawMessage, len(e.fields)+1)
	for k, v := range e.fields {
		out[k] = v
	}
	out["format"], _ = json.Marshal(e.Format)
	return json.Marshal(out)
}

// StringReader reads the strings the last embedded step sends a plugin
// whose kind is the step's format, each as one file of one extract
// request (ADR 0040).
type StringReader interface {
	// Describe is what the plugin's values are, as its build reply
	// describes the step's entry.
	Describe() check.Description
	// ReadStrings sends files in one extract request held to maxBytes,
	// and returns the plugin's values, each in one of files at a line of
	// it, checked as the values of an entry of the plugin's kind are.
	ReadStrings(ctx context.Context, files []StringFile, maxBytes int64) ([]check.Value, error)
}

// StringFile is one string a step sends a plugin: the synthetic path it
// is sent under (stringPath) and its text.
type StringFile struct {
	Path string
	Data []byte
}

// EmbedsYAML reports whether steps read a YAML document, where a scalar
// under a tag errata does not know, such as !Ref, is not literal: a kind
// whose own file holds only literal values describes such steps as maybe
// not literal.
func EmbedsYAML(steps []Embedded) bool {
	return slices.ContainsFunc(steps, func(e Embedded) bool { return e.Format == "yaml" })
}

// MaxEmbedded is how many steps embedded takes at most: a document in a
// string of a document in a string, and so on, four deep. The deepest real
// nesting found is two, a JSON value in an env var of a manifest in a Helm
// value. A config that writes more does not load, so a message names a
// chain a reader can follow.
const MaxEmbedded = 4

// Embedding is an extractor's embedded steps, checked, with the parsers each
// step's format is read with, and the plugin that reads the last step when
// its format is a plugin's kind.
type Embedding struct {
	steps  []embedStep
	plugin *pluginStep
}

// pluginStep is the last step of an Embedding when its format is a
// plugin's kind: the format and the path for a message, and the reader.
type pluginStep struct {
	format, path string
	reader       StringReader
}

type embedStep struct {
	format string
	f      *Format
	path   Path
	parse  func(data []byte, expanded int) ([]*Node, int, error)
}

// CheckEmbedded checks the embedded steps of a kind's extractor: at most
// MaxEmbedded of them, each with a format errata reads and a path that
// parses, or a plugin's format, which only the last step may name, as
// a plugin returns values and no string a step after it could read. as
// is the extractor's as key, which shapes what the last step selects and
// so does not apply to a plugin's values. p are the parsers the formats
// are read with.
func CheckEmbedded(kind string, steps []Embedded, as string, p Parsers) (Embedding, error) {
	if len(steps) > MaxEmbedded {
		return Embedding{}, fmt.Errorf("%s: embedded takes %d steps, over the limit of %d", kind, len(steps), MaxEmbedded)
	}
	var e Embedding
	for i, s := range steps {
		at := fmt.Sprintf("%s: embedded[%d]", kind, i)
		if s.reader != nil {
			ps, err := checkPluginStep(at, s, i == len(steps)-1, as)
			if err != nil {
				return Embedding{}, err
			}
			e.plugin = ps
			continue
		}
		st, err := p.step(at, s.Format)
		if err != nil {
			return Embedding{}, err
		}
		if st.path, err = CheckPath(at, s.Path); err != nil {
			return Embedding{}, err
		}
		e.steps = append(e.steps, st)
	}
	return e, nil
}

// checkPluginStep checks s, a step whose format is a plugin's kind, at
// at: the last step, last, of an extractor whose as is unset.
func checkPluginStep(at string, s Embedded, last bool, as string) (*pluginStep, error) {
	if !last {
		return nil, PluginStepNotLast(at, s.Format)
	}
	if as != "" {
		return nil, fmt.Errorf("%s: format %s is a plugin's kind, whose values the plugin shapes as its description says, so as: %s does not apply; leave out as", at, s.Format, as)
	}
	return &pluginStep{format: s.Format, path: s.Path, reader: s.reader}, nil
}

// PluginStepNotLast is the refusal of a step at at whose format, a
// plugin's kind, is not the last step's. config refuses such a step before
// it asks the plugin, and CheckEmbedded refuses one config gave a reader.
func PluginStepNotLast(at, format string) error {
	return fmt.Errorf("%s: format %s is a plugin's kind, which only the last step may name: the plugin returns values, not a string the next step could read", at, format)
}

// DescribeSteps is d, what a kind's extractor returns, with what its
// steps change: when the last step's format is a plugin's kind, the values
// are the plugin's, of the shape and fields its description gives, and
// not literal where the plugin or the string marks them.
func DescribeSteps(d check.Description, steps []Embedded) check.Description {
	if len(steps) == 0 || steps[len(steps)-1].reader == nil {
		return d
	}
	p := steps[len(steps)-1].reader.Describe()
	d.Label += ", then " + p.Label
	d.NotLiteral = true
	d.Shape, d.Fields = p.Shape, slices.Clone(p.Fields)
	return d
}

// step is the step that reads format, with its node limit and its parser.
// An embedded YAML string is read whole, so it holds one document: picking
// one of several would compare the wrong one, as for a file (yaml.Spec). A
// format whose parser p leaves unset is refused here, at load, since a
// reader built without the parsers table would otherwise call nil on the
// first string it reads.
func (p Parsers) step(at, format string) (embedStep, error) {
	if p.unset(format) {
		return embedStep{}, fmt.Errorf("%s: format %s has no parser in this build of the reader; build it with the parsers table", at, format)
	}
	if format == "yaml" {
		return embedStep{format: format, f: YAMLFormat, parse: func(data []byte, expanded int) ([]*Node, int, error) {
			docs, expanded, err := p.YAML(data, expanded)
			if err == nil && len(docs) > 1 {
				err = fmt.Errorf("holds %d documents; an embedded YAML document is read whole, so it holds one", len(docs))
			}
			return docs, expanded, err
		}}, nil
	}
	if format == "json" {
		parse := one(p.JSON)
		return embedStep{format: format, f: JSONFormat, parse: func(data []byte, expanded int) ([]*Node, int, error) {
			if len(bytes.Trim(data, " \t\r\n")) == 0 {
				return nil, expanded, errors.New("the string holds nothing but white space, and no JSON value")
			}
			return parse(data, expanded)
		}}, nil
	}
	if format == "toml" {
		return embedStep{format: format, f: TOMLFormat, parse: one(p.TOML)}, nil
	}
	if format == "" {
		return embedStep{}, fmt.Errorf("%s: format is required; write yaml, json or toml", at)
	}
	return embedStep{}, fmt.Errorf("%s: format %s is not one errata reads; write yaml, json or toml, or the kind of a plugin errata.lock pins", at, Quote(format))
}

// unset is whether format is one errata reads and p has no parser for it.
func (p Parsers) unset(format string) bool {
	switch format {
	case "yaml":
		return p.YAML == nil
	case "json":
		return p.JSON == nil
	case "toml":
		return p.TOML == nil
	}
	return false
}

// one is a parser of one document, as a step calls it. JSON and TOML have
// no aliases, so the count of what aliases add passes through.
func one(parse func([]byte) (*Node, error)) func([]byte, int) ([]*Node, int, error) {
	return func(data []byte, expanded int) ([]*Node, int, error) {
		root, err := parse(data)
		return []*Node{root}, expanded, err
	}
}

// reading is one run of an extractor's path and embedded steps over its
// file. The bounds a file has are counted over every document its strings
// hold, together: their bytes and the nodes they can hold against max_bytes,
// as for one more file, and the nodes YAML aliases and merge keys add, the
// filters' work and the values against the file's own counts.
type reading struct {
	Source
	Reading
	chain    string // every path of the reading, for a message
	m        meter
	expanded int             // the nodes YAML aliases and merge keys added so far
	bytes    int64           // the bytes of the documents in strings parsed so far
	nodes    int64           // the nodes they can hold, each counted as its format's bytes per node
	limit    int64           // what bytes and nodes may reach: the file's max_bytes, or its set's
	owners   []*Node         // the object of each node the path selected, for Reading.Objects; nil without
	ctx      context.Context // the read's, which bounds a plugin's step
}

// lineMap gives the line of the file a line of a document stands at. A
// document in a YAML literal block scalar keeps its lines, so its line k is
// the file's line offset+k. Any other string folds or escapes its lines, so
// every line of its document is reported at fixed, the line where the
// string starts. The zero lineMap is the file's own.
type lineMap struct {
	offset int
	fixed  int
}

// line is the file's line for line k of the document.
func (m lineMap) line(k int) int {
	if m.fixed != 0 {
		return m.fixed
	}
	return m.offset + k
}

// into is the lineMap of the document the string n holds, n being a node
// of the document m maps.
func (m lineMap) into(n *Node) lineMap {
	if m.fixed == 0 && n.Block != 0 {
		return lineMap{offset: m.offset + int(n.Block)}
	}
	return lineMap{fixed: m.line(n.Line)}
}

// Reading is what a reader knows of its file that a reading needs: the
// line it ends on, which no line a value is reported at passes, and
// whether the spec hands over each mapping whole. A zero Last reports
// every line as the tree has it.
type Reading struct {
	Last int
	// Maps hands each node the path selects whole, as a mapping (as: map),
	// where false turns each into its scalar.
	Maps bool
	// Fields turns each node the path selects into a record of these
	// fields (as: record), in place of Maps; nil for no record.
	Fields []Field
	// Objects, when set, holds the object each root is part of, in the
	// order of the roots, for a reader whose roots may be parts of an
	// object, as k8s's containers are. A field of object_fields
	// (CheckObjectFields) then reads from the object of the root its
	// element was selected in, so a record of a container can name its
	// object; every other field, $ included, reads from the element. It
	// applies with no embedded step only; nil reads object_fields from
	// the element.
	Objects []*Node
}

// line is the file's line for line k of the document m maps, kept inside
// the file. A block scalar's lines are yaml.v3's, which also breaks a line
// on a CR, a NEL, an LS or a PS, so in a file with such breaks before it a
// value could otherwise land below the file's last line.
func (r *reading) line(m lineMap, k int) int {
	if r.Last == 0 {
		return m.line(k)
	}
	return min(m.line(k), r.Last)
}

// EmbeddedValues evaluates p on roots, then reads each of e's steps in turn
// in the strings the step before selected, and turns what the last selects
// into values, as Values does. f is what the reader knows of the file, as
// Reading says. spent is the work the file's own parse and the files of a
// set read before it spent: the reading starts the nodes YAML aliases and
// merge keys add and the filters' work at it, and leaves it at what they
// reach, so the documents in strings and the files of a set share them.
// A node a step reads that is not a string of text (a number, a bool,
// null, a container, a date or time, binary data), a string that does not
// parse in the step's format, and a document past a bound are errors, each
// naming every path of the reading. A value is at the line of the file it
// stands at when every string on its way is a YAML literal block scalar,
// and at the line where the outermost string that is not starts otherwise.
func (s Source) EmbeddedValues(p Path, e Embedding, f Reading, spent *Spent, roots ...*Node) ([]check.Value, error) {
	r := &reading{Source: s, Reading: f, chain: "path " + Quote(p.text), m: meter(spent.Filter), expanded: spent.Expanded,
		bytes: spent.stringBytes, nodes: spent.stringNodes, limit: s.Limit, ctx: spent.context()}
	if spent.stringLimit != 0 {
		r.limit = spent.stringLimit
	}
	defer func() {
		spent.Filter, spent.Expanded = int64(r.m), r.expanded
		spent.stringBytes, spent.stringNodes = r.bytes, r.nodes
	}()
	r.chain += e.chain()
	nodes, err := r.selectNodes(p, len(e.steps) > 0 || e.plugin != nil, roots)
	if err != nil {
		return nil, err
	}
	at := make([]lineMap, len(nodes))
	var names []string // the key of each node, for the synthetic path a plugin's step sends it under
	if e.plugin != nil {
		names = keyNames(roots, nodes, "")
	}
	for _, st := range e.steps {
		if nodes, at, names, err = r.step(st, nodes, at, names); err != nil {
			return nil, err
		}
	}
	return r.emit(e.plugin, nodes, at, names)
}

// emit is the values of nodes, the strings or nodes the last step reached:
// what plugin reads from the strings when a plugin's step ends the chain,
// and otherwise the records, whole maps or values the reading asks for.
func (r *reading) emit(plugin *pluginStep, nodes []*Node, at []lineMap, names []string) ([]check.Value, error) {
	switch {
	case plugin != nil:
		return r.fromPlugin(*plugin, nodes, at, names)
	case r.Fields != nil:
		return r.records(nodes, at)
	case r.Maps:
		return r.whole(nodes, at)
	}
	return r.values(nodes, at)
}

// chain is every step of e, as a message names them after the path.
func (e Embedding) chain() string {
	var b strings.Builder
	for _, st := range e.steps {
		b.WriteString(" then " + st.format + " path " + Quote(st.path.text))
	}
	if e.plugin != nil {
		b.WriteString(" then " + e.plugin.format)
		if e.plugin.path != "" {
			b.WriteString(" path " + Quote(e.plugin.path))
		}
	}
	return b.String()
}

// selectNodes evaluates p on roots, as eval does. For records whose
// roots are parts of objects (Reading.Objects), read with no embedded
// step, it evaluates p on each root in turn and keeps the object of each
// node it selects in r.owners, in the order of the nodes; the order of
// the nodes is eval's, which also takes the roots in turn.
func (r *reading) selectNodes(p Path, embedded bool, roots []*Node) ([]*Node, error) {
	if r.Objects == nil || r.Fields == nil || embedded {
		return r.eval(p, roots)
	}
	var nodes []*Node
	for i, root := range roots {
		sel, err := r.eval(p, []*Node{root})
		if err != nil {
			return nil, err
		}
		if nodes = append(nodes, sel...); len(nodes) > MaxValues {
			return nil, TooManyValues(r.File)
		}
		for range sel {
			r.owners = append(r.owners, r.Objects[i])
		}
	}
	return nodes, nil
}

// eval evaluates p on roots against the reading's filter budget.
func (r *reading) eval(p Path, roots []*Node) ([]*Node, error) {
	nodes, err := p.eval(&r.m, roots)
	if errors.Is(err, ErrTooManyValues) {
		return nil, TooManyValues(r.File)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", r.File, r.chain, err)
	}
	return nodes, nil
}

// step parses the document each of nodes holds in st's format and returns
// what st's path selects in them, each with the lineMap of its document,
// and with names, the key of each of nodes, the key of each node it
// selects after its string's; nil names stay nil.
func (r *reading) step(st embedStep, nodes []*Node, at []lineMap, names []string) ([]*Node, []lineMap, []string, error) {
	var next []*Node
	var nextAt []lineMap
	var nextNames []string
	for i, n := range nodes {
		line := r.line(at[i], n.Line)
		if err := r.isText(n, line, st.format); err != nil {
			return nil, nil, nil, err
		}
		docs, err := r.docsIn(st, n, line)
		if err != nil {
			return nil, nil, nil, err
		}
		sel, err := r.eval(st.path, docs)
		if err != nil {
			return nil, nil, nil, err
		}
		inner := at[i].into(n)
		for range sel {
			nextAt = append(nextAt, inner)
		}
		if names != nil {
			nextNames = append(nextNames, keyNames(docs, sel, names[i])...)
		}
		if next = append(next, sel...); len(next) > MaxValues {
			return nil, nil, nil, TooManyValues(r.File)
		}
	}
	return next, nextAt, nextNames, nil
}

// isText refuses n, at line, when it is no string of text that could hold
// a document in format.
func (r *reading) isText(n *Node, line int, format string) error {
	if n.Shape != Scalar || n.Type != TypeString || n.Form != FormText {
		return fmt.Errorf("%s: %s: the value at line %d is %s, not a string that holds a %s document", r.File, r.chain, line, describe(n), format)
	}
	return nil
}

// docsIn parses the documents the string n, at line, holds in st's format,
// each scalar of them not literal when the file only computes n.
func (r *reading) docsIn(st embedStep, n *Node, line int) ([]*Node, error) {
	docs, err := r.parse(st, n.Text, line)
	if err == nil && n.NotLiteral {
		MarkComputed(docs...)
	}
	return docs, err
}

// MarkComputed marks every node of docs not literal: they are documents
// the file only computes, such as the template CloudFormation's !Sub fills
// in, or a document chosen by a kind the file only computes, so no value in
// them is the file's. A caller marks only documents it parsed for this read
// alone, so the marks change no other read; an alias's node is marked once.
func MarkComputed(docs ...*Node) {
	seen := map[*Node]bool{}
	stack := slices.Clone(docs)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		n.NotLiteral = true
		stack = append(append(stack, n.Vals...), n.Items...)
	}
}

// parse reads text, the string at line, as a document in st's format,
// after counting its bytes and the nodes it can hold against the reading's
// bounds.
func (r *reading) parse(st embedStep, text string, line int) ([]*Node, error) {
	if r.bytes += int64(len(text)); r.bytes > r.limit {
		return nil, fmt.Errorf("%s: %s: the documents in strings hold more than %d bytes in all, the extractor's max_bytes; aliases can repeat a string, so narrow the paths, or set max_bytes: higher", r.File, r.chain, r.limit)
	}
	data := []byte(text)
	if r.nodes += int64(st.f.CountNodes(data)) * st.f.BytesPerNode; r.nodes > r.limit {
		return nil, fmt.Errorf("%s: %s: the documents in strings can hold more nodes in all than max_bytes allows, one for every %d bytes of it in %s; set max_bytes: higher to read documents this dense", r.File, r.chain, st.f.BytesPerNode, st.format)
	}
	docs, expanded, err := st.parse(data, r.expanded)
	r.expanded = expanded
	if err != nil {
		return nil, fmt.Errorf("%s: %s: the %s document in the string at line %d: %w", r.File, r.chain, st.format, line, err)
	}
	return docs, nil
}

// describe names what n is, for the message that refuses to read a
// document in it.
func describe(n *Node) string {
	if n.Shape != Scalar {
		return n.Shape.String()
	}
	if n.Type == TypeNumber {
		return "a number"
	}
	if n.Type == TypeBool {
		return "a bool"
	}
	if n.Type == TypeNull {
		return "null"
	}
	switch n.Form {
	case FormDateTime:
		return "a date or time"
	case FormBinary:
		return "binary data, a !!binary"
	case FormText, FormClojure:
		// A string of text holds a document, so step never asks, and
		// FormClojure marks a number, which returned above.
	}
	return fmt.Sprintf("a string of form %d", n.Form)
}
