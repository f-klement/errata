package kubernetes

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/engine"
)

// The paths a varying source writes. reach marks every object of a template
// that can reach a value errata cannot vouch for. For a protocol 6 request
// the plugin narrows that mark to the paths the varying source writes, where
// it can show nothing else of the object varies:
//
//   - The varying source is a cut: an action that declares nothing, calls no
//     mutator and no tpl, includes only with a root for its data, and whose
//     last command, before any quote or squote, is a confined function.
//     Every other part of the template, and every template it includes,
//     reaches nothing errata cannot vouch for, and no template of the render
//     that varies may change a map of the root's (reach.changed).
//   - The chart renders a second time with each varying cut replaced by a
//     marker string, the sentinel render. Each document of the template must
//     then equal its first render everywhere but at scalars that hold a
//     marker, and each marker must land in one; each such scalar is a marked
//     path. A marker in a key, in apiVersion, kind or the object's name or
//     namespace, a sentinel render that fails or grows past max_bytes, and a
//     template whose text already holds the marker's prefix leave the
//     template's objects marked whole.
//
// A branch on a varying value is an if, with or range, never an action, so
// it is no cut, the rest of its template varies and the objects stay whole.

// The kinds of output of a confined function: never empty, empty for a count
// of 0, and empty for an empty input.
const (
	neverEmpty = iota
	emptyForZero
	emptyForEmpty
)

// confined are the template functions whose output, whatever their input,
// is only characters of [A-Za-z0-9+/=-], each with when it may be empty. No
// such text holds YAML's syntax, so a different value in another render
// writes the same structure, unless it is empty: `key: [{{ x }}]` is a list
// of one or of none. So a function that may be empty is cut only behind a
// quote or squote, or for randAlpha, randAlphaNum and randNumeric with a
// count written out above 0 (cuttable). randAscii, now, date and the rest
// of varying write other characters and are no cut.
var confined = map[string]int{
	"sha1sum": neverEmpty, "sha256sum": neverEmpty, "sha512sum": neverEmpty, "adler32sum": neverEmpty,
	"uuidv4": neverEmpty, "randInt": neverEmpty,
	"randAlpha": emptyForZero, "randAlphaNum": emptyForZero, "randNumeric": emptyForZero,
	"b64enc": emptyForEmpty, "b32enc": emptyForEmpty,
}

// markPrefix starts every marker of a sentinel render; markWidth digits
// follow, so no marker is the start of another.
const (
	markPrefix = "errataMark"
	markWidth  = 6
)

// identity are the pointers a selector reads an object by. A marker there
// leaves the object whole: a rule's selector would read a varying value.
var identity = map[string]bool{"/apiVersion": true, "/kind": true, "/metadata/name": true, "/metadata/namespace": true}

// narrow is the marked paths of each template of out, the engine's output by
// template name, whose objects narrow: for each of its documents in order,
// the RFC 6901 pointers of the scalars a varying cut writes. A template not
// in it keeps reach's mark. c and top are the chart and the values out was
// rendered from.
func narrow(c *chart.Chart, top common.Values, out map[string]string, r *reach, maxBytes int64) map[string][][]string {
	if r.changed() {
		return nil
	}
	cuts := cutsOf(out, r)
	if len(cuts) == 0 {
		return nil
	}
	markers, restore := sentinels(c, cuts)
	defer restore()
	sent, err := engine.Engine{CustomTemplateFuncs: offline}.RenderWithContext(context.Background(), c, top)
	if err != nil || outputBound(sent, maxBytes) != nil {
		return nil
	}
	paths := map[string][][]string{}
	for t, ms := range markers {
		if ps, ok := compareDocs(out[t], sent[t], ms); ok {
			paths[t] = ps
		}
	}
	return paths
}

// cutsOf are the positions of the varying cuts of each template of out
// that varies and may narrow, the engine's output by template name: none
// for NOTES.txt, and none for a template whose output holds the marker's
// prefix already, which a marker could not be told from.
func cutsOf(out map[string]string, r *reach) map[string][]parse.Pos {
	cuts := map[string][]parse.Pos{}
	for _, t := range slices.Sorted(maps.Keys(out)) {
		if path.Base(t) == "NOTES.txt" || !r.varies(t) || strings.Contains(out[t], markPrefix) {
			continue
		}
		if pos := r.cuts(t); pos != nil {
			cuts[t] = pos
		}
	}
	return cuts
}

// cuts are the positions of the pipelines of the varying cuts of the
// template file name, nil when its objects cannot narrow: it has no single
// tree, a part of it other than its cuts reaches a value errata cannot vouch
// for, a varying cut includes with data other than a root, or no cut varies.
func (r *reach) cuts(name string) []parse.Pos {
	trees := r.trees[name]
	if len(trees) != 1 {
		return nil
	}
	cands := map[*parse.PipeNode]*reachFacts{}
	for _, a := range actions(trees[0].Root) {
		if cuttable(a.Pipe) {
			cands[a.Pipe] = &reachFacts{}
		}
	}
	dot := rootOf(r.chartOf[name])
	w := walker{r: r, facts: &reachFacts{}, dot: dot, vars: map[string]hold{}, cuts: cands}
	w.walk(trees[0].Root, dot)
	if w.facts.varies || r.findFrom(w.facts.includes, false, varied) {
		return nil
	}
	return r.varyingCuts(cands)
}

// varyingCuts are the positions of the cuts of cands, each read into its
// own facts, that vary or include a template that does, in order; nil when
// none does or one that does includes with data other than a root.
func (r *reach) varyingCuts(cands map[*parse.PipeNode]*reachFacts) []parse.Pos {
	var out []parse.Pos
	for p, f := range cands {
		if !f.varies && !r.findFrom(f.includes, false, varied) {
			continue
		}
		if f.impure {
			return nil
		}
		out = append(out, p.Position())
	}
	slices.Sort(out)
	return out
}

// actions are the actions of l and of every if, with and range in it, at
// any depth, in order.
func actions(l *parse.ListNode) []*parse.ActionNode {
	if l == nil {
		return nil
	}
	var out []*parse.ActionNode
	for _, n := range l.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			out = append(out, n)
		case *parse.IfNode:
			out = append(append(out, actions(n.List)...), actions(n.ElseList)...)
		case *parse.WithNode:
			out = append(append(out, actions(n.List)...), actions(n.ElseList)...)
		case *parse.RangeNode:
			out = append(append(out, actions(n.List)...), actions(n.ElseList)...)
		}
	}
	return out
}

// cuttable reports whether the pipeline p of an action may be a cut: it
// declares nothing, is pure, and its last command before any quoting ones
// is a confined function that cannot write an empty text there.
func cuttable(p *parse.PipeNode) bool {
	if len(p.Decl) > 0 || !pure(p) {
		return false
	}
	cmds, quoted := unquoted(p.Cmds)
	last := cmds[len(cmds)-1]
	id, ok := last.Args[0].(*parse.IdentifierNode)
	if !ok {
		return false
	}
	kind, ok := confined[id.Ident]
	switch {
	case !ok:
		return false
	case quoted || kind == neverEmpty:
		return true
	case kind == emptyForZero:
		return positiveCount(last.Args[1:])
	}
	return false
}

// unquoted are cmds without the quote and squote commands at their end
// that take only the piped value, and whether there was one. One command is
// always left.
func unquoted(cmds []*parse.CommandNode) ([]*parse.CommandNode, bool) {
	quoted := false
	for len(cmds) > 1 && quoting(cmds[len(cmds)-1]) {
		cmds, quoted = cmds[:len(cmds)-1], true
	}
	return cmds, quoted
}

// quoting reports whether c is a quote or squote of the piped value alone.
func quoting(c *parse.CommandNode) bool {
	id, ok := c.Args[0].(*parse.IdentifierNode)
	return ok && len(c.Args) == 1 && (id.Ident == "quote" || id.Ident == "squote")
}

// positiveCount reports whether args are one integer written out above 0.
func positiveCount(args []parse.Node) bool {
	if len(args) != 1 {
		return false
	}
	n, ok := args[0].(*parse.NumberNode)
	return ok && n.IsInt && n.Int64 > 0
}

// pure reports whether n, a part of a pipeline, declares or assigns no
// variable and calls no mutator and no tpl. A cut is left out of the
// sentinel render, so what it would change elsewhere must be nothing.
func pure(n parse.Node) bool {
	switch n := n.(type) {
	case *parse.PipeNode:
		return len(n.Decl) == 0 && allPure(n.Cmds)
	case *parse.CommandNode:
		return allPure(n.Args)
	case *parse.ChainNode:
		return pure(n.Node)
	case *parse.IdentifierNode:
		_, mutates := mutators[n.Ident]
		return !mutates && n.Ident != "tpl"
	}
	return true
}

// allPure reports whether every node of ns is pure.
func allPure[N parse.Node](ns []N) bool {
	for _, n := range ns {
		if !pure(n) {
			return false
		}
	}
	return true
}

// sentinels writes the sentinel text of each template of cuts into c, and
// returns each template's markers, and a func that writes the templates'
// own text back. A template's text is its parse tree written out, with the
// pipeline of each cut at the positions given replaced by a marker string,
// before any quoting commands it ends with, and each template it defines
// written after it. Should the tree not write out as Helm reads it, the
// sentinel render differs beyond the markers, and compareDocs leaves the
// objects whole.
func sentinels(c *chart.Chart, cuts map[string][]parse.Pos) (map[string][]string, func()) {
	markers := map[string][]string{}
	var undo []func()
	n := 0
	for _, t := range slices.Sorted(maps.Keys(cuts)) {
		f := templateFile(c, t)
		if f == nil {
			continue
		}
		text, ms, ok := sentinelText(t, string(f.Data), cuts[t], &n)
		if !ok {
			continue
		}
		own := f.Data
		f.Data = []byte(text)
		undo = append(undo, func() { f.Data = own })
		markers[t] = ms
	}
	return markers, func() {
		for _, u := range undo {
			u()
		}
	}
}

// templateFile is the template of c or of a subchart whose full name is
// name, nil when none is.
func templateFile(c *chart.Chart, name string) *common.File {
	for _, t := range c.Templates {
		if path.Join(c.ChartFullPath(), t.Name) == name {
			return t
		}
	}
	for _, d := range c.Dependencies() {
		if f := templateFile(d, name); f != nil {
			return f
		}
	}
	return nil
}

// sentinelText is the sentinel text of the template name, whose own text is
// text, with a marker for each cut at the positions pos, numbered on from
// *n, and the markers; false when the text does not parse or a position
// names no action of it.
func sentinelText(name, text string, pos []parse.Pos, n *int) (string, []string, bool) {
	set, err := parseTemplate(name, text)
	if err != nil || set[name] == nil {
		return "", nil, false
	}
	at := map[parse.Pos]*parse.PipeNode{}
	for _, a := range actions(set[name].Root) {
		at[a.Pipe.Position()] = a.Pipe
	}
	var ms []string
	for _, p := range pos {
		pipe, ok := at[p]
		if !ok {
			return "", nil, false
		}
		m := fmt.Sprintf("%s%0*d", markPrefix, markWidth, *n)
		*n++
		ms = append(ms, m)
		cmds, _ := unquoted(pipe.Cmds)
		mark := &parse.CommandNode{NodeType: parse.NodeCommand, Args: []parse.Node{&parse.StringNode{NodeType: parse.NodeString, Quoted: strconv.Quote(m), Text: m}}}
		pipe.Cmds = append([]*parse.CommandNode{mark}, pipe.Cmds[len(cmds):]...)
	}
	var b strings.Builder
	b.WriteString(set[name].Root.String())
	for _, d := range slices.Sorted(maps.Keys(set)) {
		if d != name {
			b.WriteString("{{define " + strconv.Quote(d) + "}}" + set[d].Root.String() + "{{end}}")
		}
	}
	return b.String(), ms, true
}

// compareDocs is the marked paths of each document of own, a template's
// output, against sent, its output in the sentinel render, whose markers
// are ms: the pointers of the scalars of sent that hold a marker. false
// when the two hold different numbers of documents, differ anywhere else,
// mark a key, a container or an identity pointer, or a marker lands in no
// scalar.
func compareDocs(own, sent string, ms []string) ([][]string, bool) {
	a, err := documents(own)
	if err != nil {
		return nil, false
	}
	b, err := documents(sent)
	if err != nil || len(a) != len(b) {
		return nil, false
	}
	cmp := comparison{markers: ms, landed: map[string]bool{}}
	out := make([][]string, len(a))
	for i := range a {
		cmp.paths = nil
		if !cmp.same(a[i], b[i], "") {
			return nil, false
		}
		out[i] = cmp.paths
	}
	for _, m := range ms {
		if !cmp.landed[m] {
			return nil, false
		}
	}
	return out, true
}

// comparison is one compareDocs: its markers, those that landed, and the
// marked paths of the document it compares.
type comparison struct {
	markers []string
	landed  map[string]bool
	paths   []string
}

// same reports whether x, a node of a template's own output at the pointer
// at, equals y, the node of the sentinel render there, but for scalars of y
// that hold a marker, whose pointers it adds to paths. A scalar of a
// document is a string, a number, a bool or nil, as YAML decodes it
// through JSON, so == compares two of them; y is one, so == never
// compares two maps.
func (c *comparison) same(x, y any, at string) bool {
	if s, ok := y.(string); ok && strings.Contains(s, markPrefix) {
		return c.mark(x, s, at)
	}
	switch y := y.(type) {
	case map[string]any:
		x, ok := x.(map[string]any)
		return ok && c.sameMap(x, y, at)
	case []any:
		x, ok := x.([]any)
		return ok && c.sameList(x, y, at)
	}
	return x == y
}

// sameMap is same of two mappings: the same keys, each value the same.
func (c *comparison) sameMap(x, y map[string]any, at string) bool {
	if len(x) != len(y) {
		return false
	}
	for _, k := range slices.Sorted(maps.Keys(y)) {
		v, ok := x[k]
		if !ok || !c.same(v, y[k], at+"/"+pointerToken(k)) {
			return false
		}
	}
	return true
}

// sameList is same of two sequences: as long, each element the same.
func (c *comparison) sameList(x, y []any, at string) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range y {
		if !c.same(x[i], y[i], at+"/"+strconv.Itoa(i)) {
			return false
		}
	}
	return true
}

// mark adds at, the pointer of s, a scalar of the sentinel render that
// holds a marker, to paths, where x, the own output there, is a scalar and
// at no identity pointer, and notes the markers s holds as landed.
func (c *comparison) mark(x any, s, at string) bool {
	switch x.(type) {
	case map[string]any, []any:
		return false
	}
	if identity[at] {
		return false
	}
	for _, m := range c.markers {
		c.landed[m] = c.landed[m] || strings.Contains(s, m)
	}
	c.paths = append(c.paths, at)
	return true
}

// pointerToken is the key k as a token of an RFC 6901 pointer: ~ as ~0 and
// / as ~1.
func pointerToken(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}
