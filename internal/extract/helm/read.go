package helm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/yaml11"
)

// extractor reads one chart: its files in the order their values
// override, the file from chooses, the path, the bytes the files hold in
// all, the YAML parser, and the Chart.yaml of the chart it would be a
// subchart of, nil when it stands in no charts/ directory.
type extractor struct {
	files  []core.Source
	from   string
	path   core.Path
	limit  int64
	parse  func(data []byte, expanded int, note func(n *core.Node, tag string, plain bool), meaningful ...string) ([]*core.Node, int, error)
	parent *core.Source
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the chart's files under root and returns the values the
// path selects in what they state: the merged values, the Chart.yaml or
// the Chart.lock.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := x.refuseSubchart(r); err != nil {
		return nil, err
	}
	rd := x.reading()
	for i, src := range x.files {
		if err := rd.load(r, src, i); err != nil {
			return nil, err
		}
	}
	return rd.selected()
}

// refuseSubchart refuses the values of a chart that is a subchart of the
// chart in the directory above its charts/: that chart's values override
// its own under the key it gives the subchart, and its global under every
// subchart's, so its own values.yaml is not what a release of the parent
// holds. The parent changes neither its Chart.yaml nor its Chart.lock,
// which from: chart and from: lock read as they stand.
func (x extractor) refuseSubchart(r *core.Reader) error {
	if x.parent == nil || x.from != FromValues {
		return nil
	}
	_, err := r.Stat(*x.parent)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	return fmt.Errorf("helm: %s is a subchart of the chart %s, whose values override its own; read the parent's values with file: %s and, before the path, the subchart's alias in the parent's dependencies or else the name its %s gives, as in <name>.image.tag",
		x.files[0].File, x.parent.File, x.parent.File, chartFile)
}

// reading is a new reading of the extractor's files.
func (x *extractor) reading() *reading {
	return &reading{x: x, left: x.limit, origin: map[*core.Node]int{}, notes: map[*core.Node]note{}, overridden: map[*core.Node]bool{}}
}

// selected is the values the path selects in the files read.
func (rd *reading) selected() ([]check.Value, error) {
	nodes, err := rd.x.path.Eval(rd.document())
	if errors.Is(err, core.ErrTooManyValues) {
		return nil, core.TooManyValues(rd.files[len(rd.files)-1].src.File)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rd.x.files[0].File, err)
	}
	return rd.values(nodes)
}

// reading is one extraction: the files read so far, each with its
// document, the bytes the files may still hold, the nodes aliases have
// added, the file each node was read from, by its index in files, the tag
// and style each node was written with, the nodes a parent's global
// overrides or Helm refuses, and the versions of the dependencies.
type reading struct {
	x          *extractor
	files      []loaded
	left       int64
	expanded   int
	origin     map[*core.Node]int
	notes      map[*core.Node]note
	overridden map[*core.Node]bool
	// versions are the dependencies' versions of the Chart.yaml or the
	// Chart.lock read, nil until ranged first asks.
	versions map[*core.Node]bool
}

// note is how a node was written: the tag the file wrote on it, "" for
// none, and whether it is a plain scalar.
type note struct {
	tag   string
	plain bool
}

// loaded is a file read and parsed: its source, bytes and top mapping,
// whether it is the chart's values.yaml, and a template's blocks once
// computed has scanned them.
type loaded struct {
	src      core.Source
	data     []byte
	doc      *core.Node
	defaults bool
	blocks   *core.Blocks
}

// load reads and parses the file src names, the i-th of the extractor's,
// through r. values.yaml may be missing, since a chart need not have one;
// every other file must be there.
func (rd *reading) load(r *core.Reader, src core.Source, i int) error {
	defaults := rd.x.from == FromValues && i == 1
	src.Limit = rd.left
	data, err := r.Read(src)
	switch {
	case errors.Is(err, fs.ErrNotExist) && defaults:
		return nil
	case errors.Is(err, core.ErrTooLarge):
		return fmt.Errorf("helm: %w; the files of the chart the extractor reads hold at most max_bytes, %d, in all", err, rd.x.limit)
	case err != nil:
		return err
	}
	rd.left -= int64(len(data))
	return rd.add(src, data, defaults)
}

// add parses data, the bytes of the file src names, and keeps its
// documents folded into one mapping; defaults marks the chart's
// values.yaml.
func (rd *reading) add(src core.Source, data []byte, defaults bool) error {
	r := rd.next()
	docs, err := rd.parse(src, data, r)
	if err != nil {
		return err
	}
	rd.files = append(rd.files, loaded{src: src, data: data, defaults: defaults})
	at := len(rd.files) - 1
	for _, d := range docs {
		rd.own(d, at)
	}
	rd.files[at].doc = rd.fold(docs, r)
	return nil
}

// parse is the documents of data, the bytes of the file src names, in the
// role r, each a mapping, with those that hold nothing left out. A file
// that does not parse, one of whose documents is no mapping, a Chart.yaml
// whose first document holds nothing, which names no chart, a values file
// checkSeparators refuses, and a key checkKeys refuses are errors, as Helm
// refuses each or reads it otherwise.
func (rd *reading) parse(src core.Source, data []byte, r role) ([]*core.Node, error) {
	if err := src.CheckNodes(data, core.YAMLFormat); err != nil {
		return nil, err
	}
	var err error
	if r == roleValues {
		err = checkSeparators(data)
	}
	var docs []*core.Node
	if err == nil {
		docs, rd.expanded, err = rd.x.parse(data, rd.expanded, func(n *core.Node, tag string, plain bool) {
			rd.notes[n] = note{tag: tag, plain: plain}
		})
	}
	if err == nil {
		err = rd.checkKeys(data, r)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src.File, err)
	}
	if r != roleValues && yaml11.FirstDocumentEmpty(data) {
		docs = nil
	}
	return mappings(src, docs, r)
}

// checkKeys refuses, in data, a file in the role r whose values the path
// reads, a plain key YAML 1.1 renames, such as yes, which Helm reads as
// the key true. The Chart.yaml of from: values, read for its dependencies
// alone, is not held to it.
func (rd *reading) checkKeys(data []byte, r role) error {
	if rd.x.from == FromValues && r == roleChart {
		return nil
	}
	line, key, loads, found := yaml11.RenamedKey(data)
	switch {
	case !found:
		return nil
	case loads == "":
		return fmt.Errorf("line %d: Helm reads YAML 1.1, and errata cannot tell what it makes of the key %s; quote it: %s", line, core.Quote(key), strconv.Quote(key))
	}
	return fmt.Errorf("line %d: Helm reads YAML 1.1, which makes the key %s the key %s, so no path names it as written; quote it: %s", line, core.Quote(key), core.Quote(loads), strconv.Quote(key))
}

// checkSeparators refuses a line of data, a values file, that starts with
// --- and holds more after it than blanks and a comment: Helm splits a
// values file into documents at such lines, and refuses one that holds
// more, as in --- {a: 1}, which YAML reads.
func checkSeparators(data []byte) error {
	for i, line := range bytes.Split(data, []byte("\n")) {
		rest, ok := bytes.CutPrefix(line, []byte("---"))
		if !ok {
			continue
		}
		if rest = bytes.TrimSpace(rest); len(rest) > 0 && rest[0] != '#' {
			return fmt.Errorf("line %d: the line starts a document and holds %s after its ---, which Helm refuses; put it on a line of its own", i+1, core.Quote(core.Clip(string(rest))))
		}
	}
	return nil
}

// mappings is docs, the documents of the file src names, without those
// that hold nothing. A document that is no mapping, and a Chart.yaml that
// holds none, are errors.
func mappings(src core.Source, docs []*core.Node, r role) ([]*core.Node, error) {
	var out []*core.Node
	for _, d := range docs {
		switch {
		case d == nil || isNull(d):
		case d.Shape == core.Scalar:
			return nil, fmt.Errorf("%s: line %d: the document is a scalar, not a mapping of keys, which Helm refuses", src.File, d.Line)
		case d.Shape != core.Mapping:
			return nil, fmt.Errorf("%s: line %d: the document is %s, not a mapping of keys, which Helm refuses", src.File, d.Line, d.Shape)
		default:
			out = append(out, d)
		}
	}
	if len(out) == 0 && r == roleChart {
		return nil, fmt.Errorf("%s: the file's first document is empty, and Helm reads the chart's name and version from it", src.File)
	}
	return out, nil
}

// fold is the one mapping docs, the documents of a file in the role r,
// make. Helm merges the documents of a values file in turn, as it merges
// the files of -f, and reads only the first of a Chart.yaml or a
// Chart.lock. A file that holds none is an empty mapping.
func (rd *reading) fold(docs []*core.Node, r role) *core.Node {
	if len(docs) == 0 {
		empty := core.NewMapping(1)
		rd.origin[empty] = len(rd.files) - 1
		return empty
	}
	if r != roleValues {
		return docs[0]
	}
	var out *core.Node
	for _, d := range docs {
		out = rd.mergeValues(out, d)
	}
	return out
}

// role is what a file is to the chart: its Chart.yaml, its Chart.lock or
// a values file.
type role uint8

const (
	roleChart role = iota
	roleLock
	roleValues
)

// next is the role of the next file add reads: the first file is the
// Chart.yaml, or the Chart.lock for from: lock, and every later one a
// values file.
func (rd *reading) next() role {
	switch {
	case len(rd.files) > 0:
		return roleValues
	case rd.x.from == FromLock:
		return roleLock
	}
	return roleChart
}

// own records that n, and every node below it not recorded yet, was read
// from the file at index i. A node an alias repeats is walked once.
func (rd *reading) own(n *core.Node, i int) {
	if _, ok := rd.origin[n]; ok {
		return
	}
	rd.origin[n] = i
	for _, c := range n.Vals {
		rd.own(c, i)
	}
	for _, c := range n.Items {
		rd.own(c, i)
	}
}

// document is the tree the path is read in: the one file's for from: chart
// and from: lock, and for from: values the values files merged in turn,
// then coalesced over values.yaml's, as Helm does; an empty mapping for a
// chart with no values file at all.
func (rd *reading) document() *core.Node {
	if rd.x.from != FromValues {
		return rd.files[0].doc
	}
	var chart, user *core.Node
	for _, f := range rd.files[1:] {
		if f.defaults {
			chart = f.doc
			continue
		}
		user = rd.mergeValues(user, f.doc)
	}
	if doc := rd.coalesce(user, chart, true); doc != nil {
		rd.overrideGlobals(doc)
		rd.markMismatches(doc)
		return doc
	}
	return rd.mapping(rd.files[0].doc, nil, nil)
}

// mergeValues is src merged over dst, as Helm merges the files of -f, and
// the documents of one, in turn: a mapping over a mapping merges key by
// key, and any other value of src, null among them, takes the place of
// dst's.
func (rd *reading) mergeValues(dst, src *core.Node) *core.Node {
	if !isMapping(dst) || !isMapping(src) {
		return src
	}
	out := rd.mapping(src, dst.Keys, dst.Vals)
	for i, k := range src.Keys {
		v := src.Vals[i]
		if d := out.Field[k]; d != nil {
			v = rd.mergeValues(d, v)
		}
		out.Set(k, v)
	}
	return out
}

// coalesce is user, the values of the -f files merged, over chart, the
// chart's values.yaml, as Helm 4 coalesces them; top is whether they are
// the top mappings. A key user leaves out takes the chart's value, and a
// mapping over a mapping coalesces key by key; any other value of user's
// wins. A null removes the key: the user's one the chart sets, and the
// chart's own. A null user writes where the chart sets nothing stays, and
// so does one below the top where the chart writes a null, since Helm
// removes the chart's nulls there first.
func (rd *reading) coalesce(user, chart *core.Node, top bool) *core.Node {
	if chart == nil {
		return user
	}
	like := chart
	if user != nil {
		like = user
	}
	out := rd.mapping(like, nil, nil)
	for i, k := range chart.Keys {
		if v := rd.coalesced(user.Member(k), chart.Vals[i], top); v != nil {
			out.Set(k, v)
		}
	}
	if user != nil {
		for i, k := range user.Keys {
			if _, ok := chart.Field[k]; !ok {
				out.Set(k, user.Vals[i])
			}
		}
	}
	return out
}

// coalesced is the value of a key the chart sets to c and the user to u,
// nil when the user leaves it out, or nil for a key the value removes;
// top is whether the key is at the top.
func (rd *reading) coalesced(u, c *core.Node, top bool) *core.Node {
	switch {
	case u == nil && isNull(c):
		return nil
	case u != nil && isNull(u):
		return rd.userNull(u, c, top)
	case isMapping(c) && (u == nil || isMapping(u)):
		return rd.coalesce(u, c, false)
	case u == nil:
		return c
	}
	return u
}

// userNull is the value of a key the user sets to the null u and the
// chart to c: removed, but below the top, where Helm has removed the
// chart's nulls before it coalesces, a null over a null stays.
func (rd *reading) userNull(u, c *core.Node, top bool) *core.Node {
	if !top && isNull(c) {
		return u
	}
	return nil
}

// overrideGlobals marks every value doc, the coalesced values, holds
// under a key global other than the top one: Helm copies the chart's own
// global over the global of each subchart it loads, nested ones too,
// whether the Chart.yaml lists it or not, so a value the chart writes
// there itself is not what the subchart reads.
func (rd *reading) overrideGlobals(doc *core.Node) {
	for i, k := range doc.Keys {
		if k != "global" {
			rd.markGlobals(doc.Vals[i], false)
		}
	}
}

// markMismatches marks every value doc, the coalesced values, holds under
// the key of one of the Chart.yaml's dependencies when that is no
// mapping, as in redis: off or a values file's redis: null: Helm refuses
// the chart's dependencies then, so no release holds it.
func (rd *reading) markMismatches(doc *core.Node) {
	for _, d := range rd.dependencies() {
		if v := doc.Member(d); v != nil && !isMapping(v) {
			rd.markGlobals(v, true)
		}
	}
}

// dependencies are the keys the dependencies of the chart's Chart.yaml
// take their values under: each one's alias, or its name.
func (rd *reading) dependencies() []string {
	deps := rd.files[0].doc.Member("dependencies")
	if deps == nil {
		return nil
	}
	var out []string
	for _, d := range deps.Items {
		for _, k := range []string{"alias", "name"} {
			if v := d.Member(k); v != nil && v.Shape == core.Scalar && v.Text != "" {
				out = append(out, v.Text)
				break
			}
		}
	}
	return out
}

// markGlobals marks each node under n that stands under a key global,
// inside is whether n itself does. A node an alias repeats is walked
// again, so it is marked wherever it stands under a global.
func (rd *reading) markGlobals(n *core.Node, inside bool) {
	if n == nil {
		return
	}
	if inside {
		rd.overridden[n] = true
	}
	for i, k := range n.Keys {
		rd.markGlobals(n.Vals[i], inside || k == "global")
	}
	for _, c := range n.Items {
		rd.markGlobals(c, inside)
	}
}

// mapping is a new mapping at the line of like, from the file like was
// read from, holding keys and their values vals.
func (rd *reading) mapping(like *core.Node, keys []string, vals []*core.Node) *core.Node {
	out := core.NewMapping(like.Line)
	out.KeyLine = like.KeyLine
	for i, k := range keys {
		out.Set(k, vals[i])
	}
	rd.origin[out] = rd.origin[like]
	return out
}

// isMapping reports whether n is a mapping.
func isMapping(n *core.Node) bool { return n != nil && n.Shape == core.Mapping }

// isNull reports whether n is a null scalar, as ~, null or a key with no
// value writes it.
func isNull(n *core.Node) bool { return n.Shape == core.Scalar && n.Type == core.TypeNull }

// values are the scalars nodes, each at the file it was read from and its
// line there, with what a template file's engine computes marked not
// literal. A node that is no scalar, and more bytes in all than the
// extractor's max_bytes, are errors.
func (rd *reading) values(nodes []*core.Node) ([]check.Value, error) {
	out := make([]check.Value, 0, len(nodes))
	var total int64
	for _, n := range nodes {
		f := &rd.files[rd.origin[n]]
		line := min(n.Line, core.LastLine(f.data))
		if n.Shape != core.Scalar {
			return nil, fmt.Errorf("%s: the path selects %s at line %d, not a scalar; add [*] to take its members", f.src.File, n.Shape, line)
		}
		if total += int64(len(n.Text)); total > rd.x.limit {
			return nil, fmt.Errorf("%s: the values the path selects hold more than %d bytes in all, the extractor's max_bytes; narrow the path, or set max_bytes: higher", f.src.File, rd.x.limit)
		}
		notLiteral, err := rd.notLiteral(f, n, line)
		if err != nil {
			return nil, err
		}
		out = append(out, check.Value{Text: n.Text, At: check.Location{File: f.src.File, Line: line}, NotLiteral: notLiteral})
	}
	return out, nil
}

// notLiteral reports whether n, a scalar of f at line, is not literal: one
// a template file computes, one a parent overrides or Helm refuses, one
// YAML 1.1 reads as other text, a version that names no one release, or
// one tpl may render.
func (rd *reading) notLiteral(f *loaded, n *core.Node, line int) (bool, error) {
	computed, err := f.computed(n.Text, line)
	if err != nil {
		return false, err
	}
	return n.NotLiteral || computed || rd.overridden[n] || !rd.kept(n) || rd.unpinned(n) || rd.tpl(n), nil
}

// unpinned reports whether n is a version of the Chart.yaml or the
// Chart.lock read that names no one release: a dependency's (ranged), or
// the chart's own.
func (rd *reading) unpinned(n *core.Node) bool {
	return rd.ranged(n) || rd.ownVersion(n)
}

// ownVersion reports whether n is the version at the top of the first
// file read, the chart's own in a Chart.yaml, and names no one release
// (core.ChartVersion). Helm refuses a chart whose version Masterminds
// semver does not parse, such as abc, and keeps the text of one it does,
// 1.2.3+b with its build. A version such as 1.2, which Masterminds reads
// as 1.2.0, is marked too: Helm takes it, and the mark is the safe side.
func (rd *reading) ownVersion(n *core.Node) bool {
	return n == rd.files[0].doc.Member("version") && !core.ChartVersion(n.Text)
}

// tpl reports whether n, a value of the chart's values, holds a
// template's {{: the release's values hold the text as the file writes
// it, but a chart that passes it through tpl renders it, as many charts
// do with an image's tag, so the manifest may hold other text. The mark
// is the safe side for a value no template renders.
func (rd *reading) tpl(n *core.Node) bool {
	return rd.x.from == FromValues && strings.Contains(n.Text, "{{")
}

// ranged reports whether n is the version of a dependency of the
// Chart.yaml or the Chart.lock read that names no one release, such as
// ~17.3.0, which Helm resolves against a repository's index
// (core.ChartRelease), or one of a Chart.yaml of apiVersion v1, whose
// dependencies Helm takes from a requirements.yaml when the chart has
// one. A values file has no dependencies.
func (rd *reading) ranged(n *core.Node) bool {
	if rd.x.from == FromValues {
		return false
	}
	if rd.versions == nil {
		rd.versions = versionsOf(rd.files[0].doc)
	}
	return rd.versions[n] && (rd.x.from == FromChart && !core.ChartDependenciesInFile(rd.files[0].doc) || !core.ChartRelease(n.Text))
}

// versionsOf is the version of each item of the dependencies of doc, a
// Chart.yaml or a Chart.lock, as a set, empty and not nil when it has none,
// so it is made once.
func versionsOf(doc *core.Node) map[*core.Node]bool {
	out := map[*core.Node]bool{}
	if deps := doc.Member("dependencies"); deps != nil {
		for _, d := range deps.Items {
			if v := d.Member("version"); v != nil {
				out[v] = true
			}
		}
	}
	return out
}

// kept reports whether Helm holds the scalar n as the text it writes. Its
// reader, sigs.k8s.io/yaml, reads YAML 1.1 and makes a plain yes the bool
// true, 0777 the number 511 and 1.10 the number 1.1, which a template
// prints otherwise; it reads a Chart.yaml's version into a string, which
// holds 1000000 as written and 0.123456789 as 0.12345679. A quoted scalar
// is kept, and so is a null, which errata reads as Helm does; one with a
// tag other than !!str is not. A node the parse did not note is read as
// plain.
func (rd *reading) kept(n *core.Node) bool {
	w, ok := rd.notes[n]
	switch {
	case n.Type == core.TypeNull:
		return true
	case w.tag != "":
		return w.tag == "!!str"
	case ok && !w.plain:
		return true
	case rd.x.from == FromValues:
		return yaml11.Kept(n.Text)
	}
	return yaml11.Kept(n.Text) && yaml11.KeptAsString(n.Text)
}

// computed reports whether the engine of a template file computes text,
// the value at line: one that holds its tags, or one inside one of its
// blocks, which the rendered file may not hold. A file that is no
// template computes none. The blocks are scanned once, at the first ask.
func (f *loaded) computed(text string, line int) (bool, error) {
	test := core.TemplateNotLiteral(f.src.File, nil)
	if test == nil {
		return false, nil
	}
	if f.blocks == nil {
		b, err := core.TemplateBlocks(f.src.File, f.data, core.NewMeter(len(f.data)))
		if err != nil {
			return false, fmt.Errorf("%s: %w", f.src.File, err)
		}
		f.blocks = b
	}
	in, err := f.blocks.Holds(line)
	if err != nil {
		return false, fmt.Errorf("%s: %w", f.src.File, err)
	}
	return in || test(&core.Entry{Value: []byte(text)}), nil
}
