// Package yaml is the yaml extractor: it reads a path in a YAML file, from
// the tree of core.Node each of its documents parses into.
package yaml

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads a path in a YAML file. A file holding several documents needs
// Kind or Name, or both, to select one. Embedded reads a path in the
// document each string the path selects holds, and so on, step by step, as
// core.Embedded says.
type Spec struct {
	core.Where
	Path     string          `json:"path"`
	Kind     string          `json:"kind,omitempty"`
	Name     string          `json:"name,omitempty"`
	Embedded []core.Embedded `json:"embedded,omitempty"`
	// As is map to hand assert each mapping the path selects whole, or
	// record to read Fields from each node it selects into one, as
	// core.CheckAs says; "" for each scalar.
	As string `json:"as,omitempty"`
	// Fields names each path read from a selected node into its record,
	// for as: record, as core.CheckFields says.
	Fields map[string]string `json:"fields,omitempty"`
}

// Kind is the yaml kind, which a rule writes under the key yaml.
var Kind = core.Kind[Spec]{Key: "yaml", Place: Place, Resolve: Resolve, Describe: Describe, Steps: func(y *Spec) *[]core.Embedded { return &y.Embedded }}

// Place is y with only what decides where it reads: its where part as
// core.Where.Place writes it.
func Place(y Spec) Spec {
	y.Where = y.Place()
	return y
}

// Resolve is y with its max_bytes written out, and its files, embedded
// steps and fields copied, for errata list.
func Resolve(y Spec) Spec {
	y.Where = y.Resolved()
	y.Embedded, y.Fields = slices.Clone(y.Embedded), maps.Clone(y.Fields)
	return y
}

// Describe is what y's extractor returns: values, each flat, a mapping or
// a record as its as key says. A scalar under a tag errata does not know,
// such as !Ref, is not literal (unknownTag).
func Describe(y Spec) check.Description {
	shape, fields := core.TreeShape(y.As, y.Fields)
	return core.DescribeSteps(check.Description{Label: "yaml", NotLiteral: true, Shape: shape, Fields: fields}, y.Embedded)
}

// yamlExtractor reads a path in the documents of a YAML file that its kind
// and name select, and its embedded steps in the strings the path selects.
// inSet marks a file of a set, where a file with no document they select
// adds no value rather than being refused.
type yamlExtractor struct {
	core.Source
	path       core.Path
	embedded   core.Embedding
	kind, name string
	inSet      bool
	maps       bool
	fields     []core.Field
}

// Build checks y and returns its extractor, which reads the documents
// embedded names with p: of File, or a core.FileSet of one for each file
// Files names.
func Build(y Spec, p core.Parsers) (check.Extractor, error) {
	return core.BuildOneOrSet(Kind.Key, y.Where, func(src core.Source, inSet bool) (core.FileReader, error) {
		path, err := core.CheckPath("yaml", y.Path)
		if err != nil {
			return nil, err
		}
		embedded, err := core.CheckEmbedded("yaml", y.Embedded, y.As, p)
		if err != nil {
			return nil, err
		}
		maps, err := core.CheckAs("yaml", y.As)
		if err != nil {
			return nil, err
		}
		fields, err := core.CheckFields("yaml", y.As, y.Fields)
		if err != nil {
			return nil, err
		}
		return yamlExtractor{Source: src, path: path, embedded: embedded, kind: y.Kind, name: y.Name, inSet: inSet, maps: maps, fields: fields}, nil
	})
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e yamlExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract reads the file under root, selects its documents and returns every
// scalar the path selects in them.
func (e yamlExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return core.ExtractOne(ctx, root, e.Source, e)
}

// FromData returns the values in data, the bytes of the file, as Extract
// does once it has read them.
func (e yamlExtractor) FromData(data []byte) ([]check.Value, error) {
	return e.FromShared(data, &core.Spent{})
}

// FromShared is FromData with the budgets the files of a set read before
// it have spent: the nodes aliases and merge keys added, and the filter
// work, which it adds to.
func (e yamlExtractor) FromShared(data []byte, spent *core.Spent) ([]check.Value, error) {
	if err := e.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, err
	}
	docs, expanded, err := ParseNoted(data, spent.Expanded, nil)
	spent.Expanded = expanded
	if err != nil && e.inSet && expanded > core.MaxExpanded {
		return nil, fmt.Errorf("%s: %w; the files of a set share the limits on aliases and merge keys", e.File, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	docs, err = e.selectDocs(docs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	vs, err := e.EmbeddedValues(e.path, e.embedded, core.Reading{Last: core.LastLine(data), Maps: e.maps, Fields: e.fields}, spent, docs...)
	return vs, spent.SharedAliases(err)
}

// selectDocs keeps the documents whose kind and metadata.name match. Without
// a selector, a file must hold at most one document: picking one of several
// for the user could compare the wrong object, so that is an error, and so is
// a selector that matches nothing, but in a file of a set, which then adds
// no value: a glob over every manifest selects the kind in some of them.
func (e yamlExtractor) selectDocs(docs []*core.Node) ([]*core.Node, error) {
	if e.kind == "" && e.name == "" {
		if len(docs) > 1 {
			return nil, fmt.Errorf("holds %d documents; set kind or name to select one", len(docs))
		}
		return docs, nil
	}
	var out []*core.Node
	for _, d := range docs {
		if e.selects(d) {
			out = append(out, e.chosen(d))
		}
	}
	if len(out) == 0 && !e.inSet {
		return nil, fmt.Errorf("no document has kind %s and name %s", core.Quote(e.kind), core.Quote(e.name))
	}
	return out, nil
}

// selects reports whether the document d may have the kind and the
// metadata.name the extractor selects, each when it is set: it has them,
// or the file only computes them (chosen). Passing over a document of kind
// !Ref B would read the others as all the file's documents of kind A,
// though the program that loads the file may make it an A too.
func (e yamlExtractor) selects(d *core.Node) bool {
	return mayBe(d, e.kind, "kind") && mayBe(d, e.name, "metadata", "name")
}

// mayBe reports whether the node at keys in d may be want: want is unset,
// the file only computes the node, or it is the scalar want.
func mayBe(d *core.Node, want string, keys ...string) bool {
	n := nodeAt(d, keys...)
	return want == "" || n.NotLiteral || n.Shape == core.Scalar && n.Text == want
}

// chosen is d, a document the extractor selects, with every node marked not
// literal when it was chosen by a kind or a name the file only computes,
// such as kind: !Ref B: the program that loads the file may read another
// document as that kind, so no value read from d is the file's. A field
// the extractor does not select by changes nothing. d was parsed for this
// read alone, so it is marked in place.
func (e yamlExtractor) chosen(d *core.Node) *core.Node {
	if e.kind != "" && nodeAt(d, "kind").NotLiteral || e.name != "" && nodeAt(d, "metadata", "name").NotLiteral {
		core.MarkComputed(d)
	}
	return d
}

// nodeAt returns the node at keys in n, or an empty mapping when there is
// none, not literal when the node that would hold it is: a tag errata does
// not know, such as metadata: !Ref m, may write it.
func nodeAt(n *core.Node, keys ...string) *core.Node {
	for _, k := range keys {
		if n.Shape != core.Mapping || n.Field[k] == nil {
			return &core.Node{Shape: core.Mapping, NotLiteral: n.NotLiteral}
		}
		n = n.Field[k]
	}
	return n
}

// Parse reads every document in data into a tree. yaml.v3 parses a
// document into its node tree in time linear in the file, and checks no key
// there. Decoding the document would check them, but its repeated key check
// compares every key of a mapping with every later key. So errata never
// decodes a document: one walk over the node tree does what the decode did,
// with a hash map per mapping. An empty document, such as the one after a
// trailing ---, is skipped.
func Parse(data []byte) ([]*core.Node, error) {
	docs, _, err := ParseNoted(data, 0, nil)
	return docs, err
}

// ParseNoted is Parse for a reader of a format built on YAML, such as GitLab
// CI's, that reads several files as one. It starts the count of nodes
// aliases and merge keys add at expanded, the count the files before used,
// so core.MaxExpanded bounds them all together, and returns the count it
// ends at. It calls note, when it is not nil, once for each node of the
// tree: with the node, the tag the file wrote on it, such as !reference or
// !!float, or "" for none, and whether it is a plain scalar with no tag,
// which a YAML 1.1 loader types by its text. The tree keeps neither, but
// marks NotLiteral each node under a tag errata does not know, each node
// below a mapping, a sequence or a key under one, and each mapping that
// holds such a key or merges a marked mapping (unknownTag).
// meaningful are the tags the reader gives a meaning, such as compose's
// !override, which mark nothing: the reader reads such a tag here, beside
// the node, and the text the file wrote in the node. An alias is noted
// once, as its anchor.
func ParseNoted(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), meaningful ...string) ([]*core.Node, int, error) {
	return parseNoted(data, expanded, note, nil, nil, nil, meaningful)
}

// Key is a mapping key as the file wrote it, which the tree keeps as its
// text alone: a reader whose format's loader types a plain key by its text
// tells "1.10" from 1.10 by it.
type Key struct {
	// Map is the mapping that holds the key, and Text the key's name in
	// it, as Field and Keys have it.
	Map  *core.Node
	Text string
	// Tag is the tag the file wrote on the key, such as !!str, in yaml.v3's
	// short form, "" for none: yaml.v3 resolves the non-specific tag ! as
	// no tag. Quoted is whether the key's own style writes it as a string:
	// quoted, or a literal or folded block scalar. A key under a tag alone
	// is not: js-yaml drops a tag that ends its line before a plain scalar
	// on the next, so where the tag stands decides it. An alias key has
	// its anchor's tag and quoting, since a loader names it by the
	// anchor's scalar.
	Tag    string
	Quoted bool
	// Resolved is the tag yaml.v3 resolves the key to, short as Tag: the
	// tag the file wrote, !!str for a quoted key, and for a plain key the
	// type its text has in yaml.v3's schema, such as !!bool for True,
	// !!null for ~ and !!int for 0x10. A tool that loads the file with
	// yaml.v3 into values of any type reads such a key as that value, not
	// as Text: sops refuses a key that is no string. A loader of another
	// schema types a plain key by its own rules, which its reader applies
	// to Text (testdata/keys holds what each loader measured makes of one).
	Resolved string
	// Line and Column are where yaml.v3 places the key, counted from 1,
	// the column in runes: at its tag or its anchor when it has one.
	Line, Column int
	// Alias is whether the key is an alias, such as *a, and Merge whether
	// it is yaml.v3's merge key (isMerge).
	Alias, Merge bool
}

// Tagged is a scalar the file wrote under a tag, outside a key: the node,
// the tag as Key has it, whether its own style writes a string as Key's
// Quoted, and where yaml.v3 places it, at its tag or its anchor, as Key's
// Line and Column. A reader whose format's loader drops a tag in some
// places tells them apart by it.
type Tagged struct {
	Node         *core.Node
	Tag          string
	Quoted       bool
	Line, Column int
}

// ParseKeyed is ParseNoted that also calls key, when it is not nil, once
// for each key a mapping of the file writes, and tagged, when it is not
// nil, once for each scalar outside a key the file writes under a tag, in
// the file's order: a key before its value and before the keys of mappings
// below that value. A key a merge key adds, and a key or a scalar a
// mapping an alias names holds, is not noted where it is added: the place
// that writes it notes it once.
func ParseKeyed(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), key func(Key), tagged func(Tagged), meaningful ...string) ([]*core.Node, int, error) {
	return parseNoted(data, expanded, note, key, tagged, nil, meaningful)
}

// ParseNotedBools is ParseNoted for a format whose loader reads a scalar
// tagged !!bool by the words of YAML 1.1, as GitLab's loader, Psych, does:
// a !!bool scalar whose text bools takes, such as yes or On, loads as a
// boolean that keeps its text, where YAML 1.2, and so ParseNoted, refuses
// all but true and false. A !!bool key is still read as YAML 1.2 reads it.
func ParseNotedBools(bools func(text string) bool) func(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), meaningful ...string) ([]*core.Node, int, error) {
	return func(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), meaningful ...string) ([]*core.Node, int, error) {
		return parseNoted(data, expanded, note, nil, nil, bools, meaningful)
	}
}

func parseNoted(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), key func(Key), tagged func(Tagged), bools func(string) bool, meaningful []string) ([]*core.Node, int, error) {
	w := yamlWalker{
		bools:      bools,
		meaningful: meaningful,
		markedAll:  map[*core.Node]bool{},
		expanded:   expanded,
		note:       note,
		keyNote:    key,
		taggedNote: tagged,
		last:       core.LastLine(data),
		blocks:     newBlocks(data),
		anchors:    map[*yaml.Node]converted{},
		merges:     map[*core.Node]mergeable{},
		ids:        map[*yaml.Node]any{},
		unmerged:   map[*core.Node]error{},
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []*core.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, w.expanded, nil
		}
		if err != nil {
			return nil, w.expanded, core.ClipError(err)
		}
		if len(doc.Content) == 0 {
			continue
		}
		// The content is converted even when it is empty, since a later
		// document may name an anchor on it.
		tree, _, err := w.convert(doc.Content[0], 0, false, false)
		if err != nil {
			return nil, w.expanded, err
		}
		if !isEmptyDoc(doc.Content[0]) {
			docs = append(docs, tree)
		}
	}
}

// nullTag is YAML's tag of a null.
const nullTag = "!!null"

func isEmptyDoc(c *yaml.Node) bool {
	return c.Kind == yaml.ScalarNode && c.Tag == nullTag && c.Value == "" && c.Style == 0
}

// yamlWalker turns yaml.v3 nodes into a tree, refusing what decoding the
// document would refuse: a repeated key, a key that is a mapping or a
// sequence, a scalar that its tag does not fit, a merge key that does not
// name mappings, an alias inside the anchor it names, and a merged key it
// cannot name apart from another key (see mergeKeys). It replaces the
// decode's ratio of aliased to decoded nodes with a count, against
// maxExpanded, of the nodes aliases and merge keys add.
//
// An alias becomes the node its anchor names, converted once, so its values
// keep the anchor's line and the tree does not grow; it counts the nodes it
// stands for, as a decode would make them. The anchors carry over from one
// document to the next, as in yaml.v3, and so does the count.
type yamlWalker struct {
	last       int                      // the file's last line
	anchors    map[*yaml.Node]converted // each anchored node, once converted
	expanded   int                      // the nodes aliases and merge keys added so far
	merges     map[*core.Node]mergeable // each converted mapping, as a merge key adds it
	ids        map[*yaml.Node]any       // a key as yaml.v3 decodes it into any, once decoded
	unmerged   map[*core.Node]error     // a merged mapping's refusal, made if an alias decodes it on its own
	note       func(n *core.Node, tag string, plain bool)
	keyNote    func(Key)
	taggedNote func(Tagged)
	blocks     *blocks           // the lines of the | of literal block scalars
	bools      func(string) bool // the words a !!bool value may hold beside true and false, or nil
	// meaningful are the tags the reader gives a meaning, which unknownTag
	// does not mark, and markedAll each node markAll has marked all of.
	meaningful []string
	markedAll  map[*core.Node]bool
}

// mergeable is what a merge key adds of a mapping, as yaml.v3 decodes it:
// the mapping's own keys in the file's order, then what its own merge key
// names, each in turn. The keys are kept as the file has them, since which
// of them a merge adds depends on the mapping it merges into.
type mergeable struct {
	keys    []mergedKey
	sources []*core.Node // the mappings its merge key names
}

type mergedKey struct {
	key  *yaml.Node // the scalar, the anchor's for an alias key
	name string     // the key's text in the tree
	null bool       // whether it decodes to null
	val  *core.Node
}

// converted is a node of the tree, with its size: the nodes it stands for,
// with every alias and merge key under it expanded.
type converted struct {
	n    *core.Node
	size int
}

// line is where y starts. yaml.v3 puts an empty node at the end of the file
// one line past it (the value of a lone ? does), so a line is kept inside
// the file.
func (w *yamlWalker) line(y *yaml.Node) int {
	return max(1, min(y.Line, w.last))
}

// convert turns y into a node. merged is whether y is what a merge key
// names or an item of that, which yaml.v3 decodes into the map of the
// mapping that merges it rather than on its own. marked is whether y is
// below a mapping, a sequence or a key under a tag errata does not know
// (unknownTag), which makes y and every node of it not literal.
func (w *yamlWalker) convert(y *yaml.Node, depth int, merged, marked bool) (*core.Node, int, error) {
	if depth > core.MaxDepth {
		return nil, 0, core.TooDeep(y.Line)
	}
	marked = marked || w.unknownTag(y)
	c, err := w.convertKind(y, depth, merged, marked)
	if err != nil {
		return nil, 0, err
	}
	// A mapping or a sequence under the mark is not the file's either: what
	// it holds, or that it holds nothing, is the loader's.
	c.n.NotLiteral = c.n.NotLiteral || marked
	w.noteNode(c.n, y)
	if y.Anchor != "" {
		w.anchors[y] = c
	}
	return c.n, c.size, nil
}

// noteNode calls note, when it is set, with n, converted from y, unless
// y is an alias, and taggedNote, when it is set, when y is a scalar the
// file wrote under a tag.
func (w *yamlWalker) noteNode(n *core.Node, y *yaml.Node) {
	tag := writtenTag(y)
	if w.note != nil && y.Kind != yaml.AliasNode {
		w.note(n, tag, y.Kind == yaml.ScalarNode && y.Style == 0)
	}
	if w.taggedNote != nil && y.Kind == yaml.ScalarNode && tag != "" {
		w.taggedNote(Tagged{Node: n, Tag: tag, Quoted: y.Style&stringStyles != 0, Line: y.Line, Column: y.Column})
	}
}

// convertKind turns y into a node by its kind: an alias, a sequence, a
// mapping or a scalar. marked is convert's, or y's own tag unknown.
func (w *yamlWalker) convertKind(y *yaml.Node, depth int, merged, marked bool) (converted, error) {
	switch y.Kind {
	case yaml.AliasNode:
		c, err := w.alias(y, merged)
		if err == nil {
			err = w.expand(c.size, y.Line)
		}
		if err == nil && marked {
			w.markAll(c.n)
		}
		return c, err
	case yaml.SequenceNode:
		return w.sequence(y, depth, merged, marked)
	case yaml.MappingNode:
		return w.mapping(y, depth, merged, marked)
	default:
		// A scalar keeps the text the file wrote: 1.0 stays 1.0, and a null
		// is null, ~ or the empty string, as written.
		return converted{&core.Node{Type: yamlType(y), Form: yamlForm(y), NotLiteral: marked, Block: w.blocks.lineOf(y), Text: y.Value, Line: w.line(y)}, 1}, w.checkValueTag(y)
	}
}

// markAll marks every node of n not literal: n is an alias's anchor, met
// below a mapping, a sequence or a key under a tag errata does not know.
// The anchor and each of its aliases are one node, so its other uses are
// marked too, which makes a rule over them unknown rather than wrong. A
// node is walked once, however many aliases name it, so the marks cost no
// more than the file's nodes.
func (w *yamlWalker) markAll(n *core.Node) {
	stack := []*core.Node{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if w.markedAll[n] {
			continue
		}
		w.markedAll[n] = true
		n.NotLiteral = true
		stack = append(append(stack, n.Vals...), n.Items...)
	}
}

// writtenTag is the tag the file wrote on y, such as !reference or !!str,
// and "" when it wrote none: the tag yaml.v3 resolves for an untagged node
// is not the file's.
func writtenTag(y *yaml.Node) string {
	if y.Style&yaml.TaggedStyle != 0 || (strings.HasPrefix(y.Tag, "!") && !strings.HasPrefix(y.Tag, "!!")) {
		return y.Tag
	}
	return ""
}

// knownTags are the tags whose node errata reads as the file writes it:
// those of YAML's core schema, !!map and !!seq, and the !!timestamp
// yaml.v3 resolves, each as yaml.v3 shortens it. A !!binary is not among
// them: every loader decodes it, so its text is not its value.
var knownTags = map[string]bool{
	"!!str": true, "!!int": true, "!!float": true, "!!bool": true, nullTag: true, "!!timestamp": true, "!!map": true, "!!seq": true,
}

// unknownTag reports whether the file wrote on y a tag errata does not
// know and the reader gives no meaning: a local tag such as !Ref or !ENV,
// a tag of another domain, or one of YAML's own that is not in knownTags.
// The program that loads the file gives such a node its meaning, so the
// text of a scalar under it, or below it, is not its value. yaml.v3
// resolves the non-specific tag ! as it resolves no tag, so writtenTag
// returns "" for it.
func (w *yamlWalker) unknownTag(y *yaml.Node) bool {
	tag := writtenTag(y)
	return tag != "" && !knownTags[y.ShortTag()] && !slices.Contains(w.meaningful, tag)
}

// unknownKeyTag is unknownTag for the key k, which a value below it takes
// the mark of. A !!binary key is not among them: errata names it by the
// text it decodes to, as every loader does (keyName).
func (w *yamlWalker) unknownKeyTag(k *yaml.Node) bool {
	return k.ShortTag() != "!!binary" && w.unknownTag(k)
}

// alias returns what an alias names. Its anchor comes before it in the file,
// so the anchor is converted unless the alias is inside it. Unless merged,
// the alias decodes the anchor on its own, so a refusal that waited for that
// (see mapping) is made here.
func (w *yamlWalker) alias(y *yaml.Node, merged bool) (converted, error) {
	c, ok := w.anchors[y.Alias]
	if !ok {
		return c, fmt.Errorf("line %d: alias *%s is inside the anchor it names", y.Line, core.Clip(y.Value))
	}
	if merged {
		return c, nil
	}
	if err := w.unmerged[c.n]; err != nil {
		return c, err
	}
	for _, item := range c.n.Items {
		if err := w.unmerged[item]; err != nil {
			return c, err
		}
	}
	return c, nil
}

// expand counts n nodes an alias adds, at line, and refuses them past
// maxExpanded, before anything is built from them.
func (w *yamlWalker) expand(n, line int) error {
	w.expanded += n
	if w.expanded > core.MaxExpanded {
		return fmt.Errorf("line %d: aliases and merge keys expand to more than %d nodes, the limit; write the repeated part out, or %s",
			line, core.MaxExpanded, core.OtherWay)
	}
	return nil
}

func (w *yamlWalker) sequence(y *yaml.Node, depth int, merged, marked bool) (converted, error) {
	c := converted{&core.Node{Shape: core.Sequence, Line: w.line(y)}, 1}
	for _, item := range y.Content {
		v, size, err := w.convert(item, depth+1, merged, marked)
		if err != nil {
			return c, err
		}
		c.n.Items = append(c.n.Items, v)
		c.size += size
	}
	return c, nil
}

// mapping converts a mapping, refusing a key it repeats. A key repeats
// another when they have one text, which is how yaml.v3 refuses a repeated
// key too; keys of one value written differently, such as 1 and 0x1, are two
// keys, each named by its text. yaml.v3 compares the text as written, so a
// !!binary key repeats a key of its base64 text, though errata names it by
// the bytes it decodes to (writtenKey). A merge key (<<) adds the keys of the
// mappings it names that the mapping does not have (see mergeKeys). The
// merge key's value is converted where the file has it, so a later key may
// alias an anchor inside it, and its keys are added once the mapping's own
// are known.
//
// A mapping a merge key names (merged) is decoded into the map that merges
// it, not on its own, so a refusal its own merge makes waits until an alias
// decodes it on its own, and is not made if none does. marked is convert's;
// a value under a key whose tag errata does not know is marked too, and
// so is the mapping (setOwn). A merge key's own tag (!!merge, in any of its
// forms) marks nothing: it gives the key the meaning errata reads it by.
func (w *yamlWalker) mapping(y *yaml.Node, depth int, merged, marked bool) (converted, error) {
	c := converted{core.NewMapping(w.line(y)), 1}
	var own mergeable
	var merge *yaml.Node
	var mergeVal *core.Node
	written := map[writtenKey]bool{}
	for i := 0; i < len(y.Content); i += 2 {
		k, v := y.Content[i], y.Content[i+1]
		key, err := w.mapKey(c.n, k, merge != nil, written, marked)
		if err != nil {
			return c, err
		}
		w.noteKey(c.n, k, key)
		val, size, err := w.convert(v, depth+1, isMerge(k), marked || !isMerge(k) && w.unknownKeyTag(keyScalar(k)))
		if err != nil {
			return c, err
		}
		if isMerge(k) {
			merge, mergeVal = v, val
			c.size += size
			continue
		}
		w.setOwn(c.n, &own, k, v, key, val)
		c.size += 1 + size
	}
	if merge != nil {
		if err := w.merge(c.n, y, &own, merge, mergeVal, merged); err != nil {
			return c, err
		}
	}
	w.merges[c.n] = own
	return c, nil
}

// noteKey calls keyNote, when it is set, with k, the key of text key of
// the mapping n.
func (w *yamlWalker) noteKey(n *core.Node, k *yaml.Node, key string) {
	if w.keyNote == nil {
		return
	}
	named := keyScalar(k)
	w.keyNote(Key{
		Map: n, Text: key, Tag: writtenTag(named), Quoted: named.Style&stringStyles != 0, Resolved: named.ShortTag(),
		Line: k.Line, Column: k.Column, Alias: k.Kind == yaml.AliasNode, Merge: isMerge(k),
	})
}

// stringStyles are the scalar styles that write a string whatever the
// text: quoted, and the literal and folded block scalars.
const stringStyles = yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle

// writtenKey is a key as yaml.v3's repeated key check compares it: its
// kind, scalar or alias, and its text as the file writes it, an alias's
// name for an alias.
type writtenKey struct {
	kind yaml.Kind
	text string
}

// mapKey is the text of the key k of the mapping n, refusing a key n has
// already, a second merge key (merging says n has one), and a key written
// as one that written holds already. marked is the mapping's, as key
// takes it.
func (w *yamlWalker) mapKey(n *core.Node, k *yaml.Node, merging bool, written map[writtenKey]bool, marked bool) (string, error) {
	key, err := w.key(k, marked)
	if err != nil {
		return "", err
	}
	if _, repeated := n.Field[key]; repeated || (key == "<<" && merging) {
		return "", fmt.Errorf("line %d: key %s is repeated in one mapping", k.Line, core.Quote(key))
	}
	// yaml.v3 compares an alias key by the alias's name, so two aliases
	// of one name repeat a key even when the anchor was defined again
	// between them and they name different text; and a scalar key by its
	// text as written, before a !!binary tag decodes it.
	id := writtenKey{k.Kind, k.Value}
	if written[id] && k.Kind == yaml.AliasNode {
		return "", fmt.Errorf("line %d: alias key *%s is repeated in one mapping", k.Line, core.Clip(k.Value))
	}
	if written[id] {
		return "", fmt.Errorf("line %d: key %s, as written, is repeated in one mapping", k.Line, core.Quote(k.Value))
	}
	written[id] = true
	return key, nil
}

// setOwn sets the key k, of text key, of the mapping n to val, converted
// from v, and adds it to own, the keys a merge of n copies. A key under a
// tag errata does not know marks n not literal: which key the loader makes
// of it is not the file's, so neither is the mapping's set of keys.
func (w *yamlWalker) setOwn(n *core.Node, own *mergeable, k, v *yaml.Node, key string, val *core.Node) {
	// An alias is its anchor's node, which keeps the line of the key the
	// anchor stands under, as it keeps its Line.
	if v.Kind != yaml.AliasNode {
		val.KeyLine = int32(w.line(k)) //nolint:gosec // a line of a file of at most MaxMaxBytes, under 2^31
	}
	n.Set(key, val)
	scalar := keyScalar(k)
	n.NotLiteral = n.NotLiteral || w.unknownKeyTag(scalar)
	own.keys = append(own.keys, mergedKey{key: scalar, name: key, null: scalar.ShortTag() == nullTag, val: val})
}

// merge adds to n, the mapping y, the keys its merge key names, and
// records the mappings it names in own: written is that merge key's value
// as the file writes it, converted to mergeVal. A clash in a mapping a merge
// key names itself (merged) waits, as mapping says.
func (w *yamlWalker) merge(n *core.Node, y *yaml.Node, own *mergeable, written *yaml.Node, mergeVal *core.Node, merged bool) error {
	sources, err := mergeSources(written, mergeVal)
	own.sources = sources
	// A merged mapping errata cannot vouch for gives n keys it cannot
	// vouch for, and may lack one the loader gives it.
	n.NotLiteral = n.NotLiteral || slices.ContainsFunc(sources, func(s *core.Node) bool { return s.NotLiteral })
	if err != nil {
		return err
	}
	var clash *mergeClash
	if err := w.mergeKeys(n, y, sources, written.Line); errors.As(err, &clash) && merged {
		w.unmerged[n] = err
	} else if err != nil {
		return err
	}
	return nil
}

// mergeSources are the mappings a merge key's value names, mergeVal
// converted from written: the mapping, or each of a sequence, refusing any
// other node.
func mergeSources(written *yaml.Node, mergeVal *core.Node) ([]*core.Node, error) {
	sources := []*core.Node{mergeVal}
	if written.Kind == yaml.SequenceNode {
		sources = mergeVal.Items
	}
	for _, f := range sources {
		if f.Shape != core.Mapping {
			return sources, fmt.Errorf("line %d: a merge key (<<) takes a mapping, an alias of one, or a sequence of those", written.Line)
		}
	}
	return sources, nil
}

// keyScalar is the scalar a key names: the anchor's for an alias key.
func keyScalar(k *yaml.Node) *yaml.Node {
	if k.Kind == yaml.AliasNode {
		return k.Alias
	}
	return k
}

// mergeKeyBytes is how many bytes of a key a merge key copies, or an alias
// key stands for, count as one node against maxExpanded (see mergeKeys and
// key).
const mergeKeyBytes = 64

// expandKey counts n nodes for the bytes of a key that an alias or a merge
// makes a mapping hash, at line, and refuses them past maxExpanded before
// the key is hashed.
func (w *yamlWalker) expandKey(n, line int) error {
	if w.expanded += n; w.expanded > core.MaxExpanded {
		return fmt.Errorf("line %d: aliases and merge keys expand to more than %d nodes, the limit, counting an alias key or a merged key as a node for every %d bytes; write the repeated part out, or %s",
			line, core.MaxExpanded, mergeKeyBytes, core.OtherWay)
	}
	return nil
}

// mergeKeys adds to n, the mapping y, the keys of sources, the mappings its
// merge key names, that n does not have, at line. It adds them as yaml.v3
// decodes a merge: each source's own keys in order, then what the source's
// own merge key names, at any depth, an earlier key winning over a later
// one. The keys of each source are its own, as the file has them, not those
// its merges gave it, since which keys a merge adds depends on the map it
// decodes into.
//
// yaml.v3 decodes y into a map of string keys when every key of y is a
// string, and into a map of any keys otherwise, and a merge adds a key the
// map does not have yet. In a map of string keys a key is its text, and a
// null key decodes to no string, so the merge drops it. In a map of any keys
// a key is its value: 0x1 is the key 1, ~ is null, and '~' is a string. The
// tree names a key by its text, so it cannot hold two keys of one text that
// yaml.v3 tells apart this way, and that is refused.
//
// The keys it copies are no more than the nodes of the sources, which the
// file holds or its aliases counted, so the copies stay inside the file's
// size and maxExpanded too. Each key it looks at is hashed, twice when it is
// copied, so a merge costs the bytes of its keys as well as their number. A
// key counts one node against maxExpanded for every mergeKeyBytes bytes it
// holds, before it is hashed, so merging is linear in the bytes merged, and
// a file that merges long keys many times is refused rather than slow: 50000
// merges of nine keys of 2 MB took 212 s. A key shorter than mergeKeyBytes
// counts nothing more, since the alias or the file that holds it counted it
// already.
func (w *yamlWalker) mergeKeys(n *core.Node, y *yaml.Node, sources []*core.Node, line int) error {
	stringKeys := yamlStringKeys(y)
	seen := map[any]bool{}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k := keyScalar(y.Content[i])
		seen[w.keyID(k, keyName(k), stringKeys)] = true
	}
	stack := slices.Clone(sources)
	slices.Reverse(stack)
	for len(stack) > 0 {
		f := w.merges[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if err := w.mergeFrom(n, f, seen, stringKeys, line); err != nil {
			return err
		}
		for i := len(f.sources) - 1; i >= 0; i-- {
			stack = append(stack, f.sources[i])
		}
	}
	return nil
}

// mergeFrom adds to n the own keys of f, a source of n's merge key, that a
// key seen before does not hide, at line.
func (w *yamlWalker) mergeFrom(n *core.Node, f mergeable, seen map[any]bool, stringKeys bool, line int) error {
	for _, k := range f.keys {
		if err := w.expandKey(len(k.name)/mergeKeyBytes, line); err != nil {
			return err
		}
		if stringKeys && k.null {
			continue
		}
		id := w.keyID(k.key, k.name, stringKeys)
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, set := n.Field[k.name]; set {
			return &mergeClash{line, k.name}
		}
		n.Set(k.name, k.val)
	}
	return nil
}

// mergeClash is a merged key that yaml.v3 tells apart from the key of the
// same text the mapping has.
type mergeClash struct {
	line int
	key  string
}

func (e *mergeClash) Error() string {
	return fmt.Sprintf("line %d: the merge key (<<) adds key %s, which YAML tells apart from the key of that text the mapping has; errata names a key by its text",
		e.line, core.Quote(e.key))
}

// yamlStringKeys is yaml.v3's test for decoding a mapping into a map of
// string keys: every key's tag is !!str or !!merge.
func yamlStringKeys(y *yaml.Node) bool {
	for i := 0; i < len(y.Content); i += 2 {
		if tag := y.Content[i].ShortTag(); tag != "!!str" && tag != "!!merge" {
			return false
		}
	}
	return true
}

// keyID is the key k, of text name, as a merge into a map of string keys
// or of any keys tells it apart from another: its text, or its value as
// yaml.v3 decodes it into any. A NaN equals no other key, as in yaml.v3's
// map.
func (w *yamlWalker) keyID(k *yaml.Node, name string, stringKeys bool) any {
	if stringKeys {
		return name
	}
	id, ok := w.ids[k]
	if !ok {
		// The key's tag was checked when it was read, so it decodes.
		_ = k.Decode(&id)
		w.ids[k] = id
	}
	return id
}

// keyName is a key's text in the tree: what the file wrote, or for a
// !!binary key the text it decodes to, which is the key yaml.v3 decodes.
// The key's tag was checked when it was read, so it decodes.
func keyName(k *yaml.Node) string {
	if k.ShortTag() != "!!binary" {
		return k.Value
	}
	var s string
	_ = k.Decode(&s)
	return s
}

// isMerge is yaml.v3's test for a merge key: << with no tag but the one it
// resolves to. A quoted "<<" is an ordinary key.
func isMerge(k *yaml.Node) bool {
	return k.Kind == yaml.ScalarNode && k.Value == "<<" && (k.Tag == "" || k.Tag == "!" || k.Tag == "!!merge")
}

// key is the text of a mapping key: a scalar, or an alias of one. A
// !!binary key is the text it decodes to, as yaml.v3 decodes it. A mapping
// or a sequence as a key is refused, as decoding refuses it, and no path
// could name it. An anchor on a key is kept, since a value may name it.
//
// An alias key stands for its anchor's text, which the mapping that uses it
// hashes, so it counts one node against maxExpanded, and one more for every
// mergeKeyBytes bytes of that text. A value that aliases the key's anchor
// is not literal when the key is under a tag errata does not know, or below
// a node under one (marked).
func (w *yamlWalker) key(k *yaml.Node, marked bool) (string, error) {
	named := k
	if k.Kind == yaml.AliasNode {
		named = k.Alias
		if err := w.expandKey(1+len(named.Value)/mergeKeyBytes, k.Line); err != nil {
			return "", err
		}
	}
	if named.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("line %d: a key is a mapping or a sequence; errata reads only scalar keys", k.Line)
	}
	if k.Anchor != "" {
		w.anchors[k] = converted{&core.Node{Type: yamlType(k), Form: yamlForm(k), NotLiteral: marked || w.unknownTag(k), Text: k.Value, Line: w.line(k)}, 1}
	}
	if err := checkTag(named); err != nil {
		return "", err
	}
	return keyName(named), nil
}

// yamlType is the type a filter compares a scalar as, from the tag yaml.v3
// resolves for it: a quoted 8080 is !!str and a plain one !!int.
func yamlType(y *yaml.Node) core.ScalarType {
	switch y.ShortTag() {
	case "!!int", "!!float":
		return core.TypeNumber
	case "!!bool":
		return core.TypeBool
	case nullTag:
		return core.TypeNull
	default:
		return core.TypeString
	}
}

// yamlForm is the Form of a scalar yamlType makes a string, from the tag
// yaml.v3 resolves for it: a plain 2024-01-01 is !!timestamp, and binary
// data is tagged !!binary.
func yamlForm(y *yaml.Node) core.Form {
	switch y.ShortTag() {
	case "!!timestamp":
		return core.FormDateTime
	case "!!binary":
		return core.FormBinary
	default:
		return core.FormText
	}
}

// checkValueTag is checkTag for a scalar value, which takes a !!bool scalar
// of a word w.bools takes too.
func (w *yamlWalker) checkValueTag(y *yaml.Node) error {
	if w.bools != nil && y.Style&yaml.TaggedStyle != 0 && y.ShortTag() == "!!bool" && w.bools(y.Value) {
		return nil
	}
	return checkTag(y)
}

// checkTag refuses a scalar whose explicit tag does not fit its text, such
// as !!int x, as decoding it would. Decoding one scalar is linear in it, and
// a scalar with no tag of its own always resolves. The message is errata's,
// since yaml.v3's quotes the whole text.
func checkTag(y *yaml.Node) error {
	if y.Style&yaml.TaggedStyle == 0 {
		return nil
	}
	var v any
	if err := y.Decode(&v); err != nil {
		return fmt.Errorf("line %d: %s is not a valid %s", y.Line, core.Quote(y.Value), core.Clip(y.Tag))
	}
	return nil
}
