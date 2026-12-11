package kubernetes

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// The reach of a template: whether what it renders rests on anything but
// the files errata sent. Comparing renders can show that a value varies,
// never that it does not, so errata reads the templates' parse trees
// instead and marks every object of a template that can reach a value it
// cannot vouch for, on any branch:
//
//   - a call of a varying function;
//   - a field or a key named in cluster: the Capabilities, and the parts
//     of the release a cluster's history decides;
//   - a value that may hold the root of the values, the release or the
//     subcharts' values whole, handed to a function, written out or
//     branched on, since each holds the Capabilities or the release;
//   - a template it includes, by include or template, that reaches one, or
//     an include whose name is not written out, which may name any. A name
//     printed from the root's .Template.BasePath and a path written out,
//     as in a checksum annotation, names one template, which is followed;
//   - a tpl over a string that is not written out, which may call
//     anything, and the reach of one that is;
//   - a read of the chart's files (.Files) that errata cannot hold to the
//     files it was sent: a Get, GetBytes or Lines of a path the chart does
//     not hold or that is not written out, any Glob, or .Files read any
//     other way. Helm gives "" for a file the chart does not hold, and the
//     cluster's copy of the chart may hold it. A Glob may match a file the
//     cluster's copy holds and errata was not sent, such as a dependency's
//     archive git ignores, and the files sent cannot say whether it does.
//
// Each value is read for what of the root it may hold (hold): nothing, the
// root itself, a dict whose named keys hold it, or anything. A named
// template is read once for each hold its dot may have, so a helper handed
// (dict "root" $ "name" "x") reaches what it reads through .root, and
// writing .name out reaches nothing.
//
// A value written out whole that holds a pointer, such as printf "%p" or
// .Chart when the chart names maintainers, prints a memory address that
// differs from run to run; errata does not read for it, and no chart is
// known to write one.

// cluster are the names whose value a cluster decides: the Capabilities
// and their parts, and the parts of the release that differ on an
// upgrade. A field, a variable's field or a string of the name is a read
// of it, the last for index, get, pluck and dig.
var cluster = map[string]bool{
	"Capabilities": true, "KubeVersion": true, "APIVersions": true, "HelmVersion": true,
	"IsUpgrade": true, "IsInstall": true, "Revision": true,
}

// fixedTops are the parts of the root whose values are the files'.
var fixedTops = map[string]bool{"Values": true, "Chart": true, "Files": true}

// templateData are the keys Helm sets in the root's .Template. fields reads
// any other field of it as .Template read whole: a method of the map, of
// which AsMap returns the map itself, or a key a later Helm adds.
var templateData = map[string]bool{"Name": true, "BasePath": true}

// reads are the methods of .Files that read the chart's files by a path
// or a pattern.
var reads = map[string]bool{"Get": true, "GetBytes": true, "Lines": true, "Glob": true}

// listing are the functions that only gather their arguments into a list,
// so what they return may hold the root when an argument does.
var listing = map[string]bool{"list": true, "tuple": true}

// holdKind is what of the root a value may hold.
type holdKind int

const (
	// holdUnset is no value: a pipeline's input before its first command.
	holdUnset holdKind = iota
	// holdKeys is a value whose keys named in hold.keys may hold the root,
	// and no other part of which may; with no keys it holds nothing of it.
	holdKeys
	// holdRoot is the root itself, of the chart hold.chart names by its
	// full path.
	holdRoot
	// holdAll may be or hold the root anywhere.
	holdAll
)

// hold is what of the root a value may hold. Only the root's own fixed
// tops are known to be the files'; a field of a value that may hold the
// root somewhere errata cannot name may be the root, so it holds all.
type hold struct {
	kind  holdKind
	chart string
	keys  map[string]hold
}

// The holds that need no building.
var (
	unset   = hold{kind: holdUnset}
	nothing = hold{kind: holdKeys}
	all     = hold{kind: holdAll}
)

// holdDepth and holdText bound a hold: a dict nested deeper, or a hold
// that writes longer, holds all. A template that wraps its dot in a dict
// and includes itself would otherwise be read for ever.
const (
	holdDepth = 4
	holdText  = 512
)

// rootOf is the root of the chart at the full path c.
func rootOf(c string) hold {
	return hold{kind: holdRoot, chart: c}
}

// holds reports whether h may hold the root anywhere.
func (h hold) holds() bool {
	return h.kind == holdRoot || h.kind == holdAll || len(h.keys) > 0
}

// rootLike reports whether h may be the root itself, whose fields include
// .Files.
func (h hold) rootLike() bool {
	return h.kind == holdRoot || h.kind == holdAll
}

// String writes h as one text for each hold: the key a template is read
// under (reachKey).
func (h hold) String() string {
	if h.kind == holdRoot {
		return "$" + strconv.Quote(h.chart)
	}
	if h.kind == holdAll {
		return "*"
	}
	var b strings.Builder
	b.WriteString("{")
	for _, k := range slices.Sorted(maps.Keys(h.keys)) {
		b.WriteString(strconv.Quote(k) + ":" + h.keys[k].String() + ",")
	}
	b.WriteString("}")
	return b.String()
}

// depth is how deep h's dicts nest.
func (h hold) depth() int {
	d := 0
	for _, v := range h.keys {
		d = max(d, v.depth()+1)
	}
	return d
}

// dictOf is the hold of a dict whose keys hold keys, those that hold
// nothing left out, and all past holdDepth or holdText.
func dictOf(keys map[string]hold) hold {
	h := hold{kind: holdKeys}
	for k, v := range keys {
		if !v.holds() {
			continue
		}
		if h.keys == nil {
			h.keys = map[string]hold{}
		}
		h.keys[k] = v
	}
	if h.depth() > holdDepth || len(h.String()) > holdText {
		return all
	}
	return h
}

// join is the hold of a value that may be one of a or b. The roots of two
// charts join to all, though no reading of a tree meets two: a named
// template is read for each root it is handed.
func join(a, b hold) hold {
	if a.kind == holdUnset {
		return b
	}
	if b.kind == holdUnset {
		return a
	}
	if a.rootLike() || b.rootLike() {
		return joinRoots(a, b)
	}
	return joinKeys(a, b)
}

// joinRoots is the join of a and b when one may be the root: the root of
// one chart when both are it, and all otherwise.
func joinRoots(a, b hold) hold {
	if a.kind == holdRoot && b.kind == holdRoot && a.chart == b.chart {
		return a
	}
	return all
}

// joinKeys is the join of two dicts' holds: each key holds what either
// holds there.
func joinKeys(a, b hold) hold {
	keys := map[string]hold{}
	for k, v := range a.keys {
		keys[k] = join(v, b.field(k, false))
	}
	for k, v := range b.keys {
		keys[k] = join(a.field(k, false), v)
	}
	return dictOf(keys)
}

// field is the hold of the field f of a value of hold h, last when f is
// the last field read. A fixed top of the root holds nothing, and so do
// its release and its template when a field of them is read (fields reads
// a field of the template other than templateData as the template read
// whole). Either one read whole holds all: set or merge may change it,
// and a changed .Template.BasePath names a template other than the one
// basePath resolves. Any other field of the root may hold it.
func (h hold) field(f string, last bool) hold {
	if h.kind == holdRoot && (fixedTops[f] || (f == "Release" || f == "Template") && !last) {
		return nothing
	}
	if h.rootLike() {
		return all
	}
	if v, ok := h.keys[f]; ok {
		return v
	}
	return nothing
}

// reachKey is a named template, and the hold of its dot as String writes it.
type reachKey struct {
	name string
	dot  string
}

// reachCall is a named template a template includes, and the hold of the
// dot it hands it.
type reachCall struct {
	name string
	dot  hold
}

// reachFacts are what one reading of a template finds: whether it reads a
// value errata cannot vouch for itself, and the templates it includes.
type reachFacts struct {
	varies   bool
	includes []reachCall
}

// reachDots bounds how many holds of its dot a named template is read
// with; past it, a template is read with all, which holds every one.
const reachDots = 16

// reach is the reach of every template of a chart and its subcharts.
// files are the names of the files of each chart by its full path;
// chartOf is the chart of each template file, and
// dots how many holds of its dot each template has been read with.
type reach struct {
	trees   map[string][]*parse.Tree
	files   map[string][]string
	chartOf map[string]string
	facts   map[reachKey]*reachFacts
	dots    map[string]int
}

// newReach is the reach of c's templates, each named as Helm's engine
// names it: its path under the chart's full path. A template errata cannot
// parse has no tree, so it and every template that includes it vary.
func newReach(c *chart.Chart) *reach {
	r := &reach{trees: map[string][]*parse.Tree{}, files: map[string][]string{}, chartOf: map[string]string{}, facts: map[reachKey]*reachFacts{}, dots: map[string]int{}}
	r.add(c)
	return r
}

// add parses the templates of c and of its subcharts into r.trees, a
// name defined twice holding both trees.
func (r *reach) add(c *chart.Chart) {
	for _, d := range c.Dependencies() {
		r.add(d)
	}
	names := []string{}
	for _, f := range c.Files {
		names = append(names, f.Name)
	}
	full := c.ChartFullPath()
	r.files[full] = names
	for _, t := range c.Templates {
		file := path.Join(full, t.Name)
		r.chartOf[file] = full
		set, err := parseTemplate(file, string(t.Data))
		if err != nil {
			continue
		}
		for name, tree := range set {
			r.trees[name] = append(r.trees[name], tree)
		}
	}
}

// parseTemplate is the trees of text, the template name and each it
// defines, parsed as text/template parses them without the functions.
func parseTemplate(name, text string) (map[string]*parse.Tree, error) {
	t := parse.New(name)
	t.Mode = parse.SkipFuncCheck
	set := map[string]*parse.Tree{}
	_, err := t.Parse(text, "", "", set)
	return set, err
}

// varies reports whether the template name, rendered as Helm renders a
// template file, with its chart's root for its dot, reaches a value errata
// cannot vouch for.
func (r *reach) varies(name string) bool {
	seen := map[reachKey]bool{}
	next := []reachCall{{name, rootOf(r.chartOf[name])}}
	for len(next) > 0 {
		c := next[len(next)-1]
		next = next[:len(next)-1]
		k := r.key(c)
		if seen[k] {
			continue
		}
		seen[k] = true
		f := r.read(k, c.dot)
		if f.varies {
			return true
		}
		next = append(next, f.includes...)
	}
	return false
}

// key is the key c is read under: its own, or all's once its template has
// been read with reachDots holds of its dot.
func (r *reach) key(c reachCall) reachKey {
	k := reachKey{c.name, c.dot.String()}
	if _, ok := r.facts[k]; ok || r.dots[c.name] < reachDots {
		return k
	}
	return reachKey{c.name, all.String()}
}

// read is what the trees of k's template find with a dot of hold dot, or
// of all when k is all's, read once.
func (r *reach) read(k reachKey, dot hold) *reachFacts {
	if f, ok := r.facts[k]; ok {
		return f
	}
	if k.dot != dot.String() {
		dot = all
	}
	f := &reachFacts{varies: len(r.trees[k.name]) == 0}
	r.facts[k] = f
	r.dots[k.name]++
	for _, t := range r.trees[k.name] {
		w := walker{r: r, facts: f, dot: dot, vars: map[string]hold{}}
		w.walk(t.Root, dot)
	}
	return f
}

// walker reads one tree into facts. dot is the hold of the dot, and vars
// of each variable; variables are read without their scopes, so a
// variable holds everywhere in the tree what it may hold anywhere.
// changed is whether a pass grew a variable's hold.
type walker struct {
	r       *reach
	facts   *reachFacts
	dot     hold
	vars    map[string]hold
	changed bool
}

// walk reads root, a tree's list, with $ of hold dollar, again until no
// variable's hold grows: in a range, a variable that takes the root late
// in one pass holds it early in the next, where a single reading has
// passed it by. A hold only grows, and is bounded (holdDepth), so this
// ends.
func (w *walker) walk(root *parse.ListNode, dollar hold) {
	w.vars["$"] = dollar
	for {
		w.changed = false
		w.node(root)
		if !w.changed {
			return
		}
	}
}

// assign joins h into what the variable v holds.
func (w *walker) assign(v string, h hold) {
	old, ok := w.vars[v]
	if ok {
		h = join(old, h)
	}
	if !ok || h.String() != old.String() {
		w.vars[v] = h
		w.changed = true
	}
}

// node reads n, a node of a template's list.
func (w *walker) node(n parse.Node) {
	switch n := n.(type) {
	case *parse.ListNode:
		w.list(n)
	case *parse.ActionNode:
		w.action(n.Pipe)
	case *parse.IfNode:
		w.branch(&n.BranchNode, false)
	case *parse.WithNode:
		w.branch(&n.BranchNode, true)
	case *parse.RangeNode:
		w.branch(&n.BranchNode, true)
	case *parse.TemplateNode:
		w.template(n)
	}
}

// action reads an action's pipeline p, which varies when it writes out a
// value that may hold the root.
func (w *walker) action(p *parse.PipeNode) {
	if w.pipe(p).holds() && len(p.Decl) == 0 {
		w.facts.varies = true
	}
}

// template follows a template action, its data of its pipeline's hold.
func (w *walker) template(n *parse.TemplateNode) {
	dot := nothing
	if n.Pipe != nil {
		dot = w.pipe(n.Pipe)
	}
	w.facts.includes = append(w.facts.includes, reachCall{n.Name, dot})
}

// list reads each node of l, which may be nil.
func (w *walker) list(l *parse.ListNode) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		w.node(n)
	}
}

// branch reads an if, with or range: its pipeline, which varies when it
// may hold the root, its list with the dot the pipeline sets when rebind
// is true, and its else list with the dot as it was. A range's element
// is read as the ranged value: it holds nothing when that holds nothing,
// and otherwise the template varies already.
func (w *walker) branch(b *parse.BranchNode, rebind bool) {
	h := w.pipe(b.Pipe)
	if h.holds() {
		w.facts.varies = true
	}
	dot := w.dot
	if rebind {
		w.dot = h
	}
	w.list(b.List)
	w.dot = dot
	w.list(b.ElseList)
}

// pipe reads p and returns the hold of its value, which each variable it
// declares or assigns joins.
func (w *walker) pipe(p *parse.PipeNode) hold {
	h := unset
	for _, c := range p.Cmds {
		h = w.command(c, h)
	}
	if h.kind == holdUnset {
		h = nothing
	}
	for _, v := range p.Decl {
		w.assign(v.Ident[0], h)
	}
	return h
}

// command reads c, whose piped argument is of hold in, unset when none is
// piped, and returns the hold of its value.
func (w *walker) command(c *parse.CommandNode, in hold) hold {
	if id, ok := c.Args[0].(*parse.IdentifierNode); ok {
		return w.call(id.Ident, c.Args[1:], in)
	}
	if m, files := w.filesMethod(c.Args[0]); m != "" {
		w.filesRead(m, files, c.Args[1:])
		return nothing
	}
	h := w.operand(c.Args[0])
	for _, a := range c.Args[1:] {
		w.operand(a)
	}
	return h
}

// call reads a call of the function name with args, and a piped argument
// of hold in, and returns the hold of its value. include and tpl are
// followed; dict, list and tuple hold what their arguments hold; any other
// function that is handed a value that may hold the root may read what
// errata cannot vouch for.
func (w *walker) call(name string, args []parse.Node, in hold) hold {
	if _, ok := varying[name]; ok {
		w.facts.varies = true
	}
	switch name {
	case "include":
		w.include(args, in)
		return nothing
	case "tpl":
		w.tpl(args, in)
		return nothing
	case "dict":
		return w.dict(args, in)
	}
	h := w.operands(args, in)
	switch {
	case listing[name] && h.holds():
		return all
	case h.holds():
		w.facts.varies = true
	}
	return nothing
}

// operands is the join of the holds of args and of in, nothing for none.
func (w *walker) operands(args []parse.Node, in hold) hold {
	h := in
	for _, a := range args {
		h = join(h, w.operand(a))
	}
	if h.kind == holdUnset {
		return nothing
	}
	return h
}

// dict reads a dict of args, with in piped as its last argument, and
// returns its hold: each key written out holds what its value holds. A
// key not written out may be any key, so its value may be anywhere in the
// dict, and a key that may hold the root writes the root out as its name.
func (w *walker) dict(args []parse.Node, in hold) hold {
	vals := make([]hold, len(args))
	for i, a := range args {
		vals[i] = w.operand(a)
	}
	if in.kind != holdUnset {
		args, vals = append(args, nil), append(vals, in)
	}
	keys := map[string]hold{}
	loose := nothing
	for i := 0; i < len(args); i += 2 {
		v := nothing
		if i+1 < len(args) {
			v = vals[i+1]
		}
		if vals[i].holds() {
			w.facts.varies = true
		}
		if s, ok := args[i].(*parse.StringNode); ok {
			keys[s.Text] = join(keys[s.Text], v)
			continue
		}
		loose = join(loose, v)
	}
	if loose.holds() {
		return all
	}
	return dictOf(keys)
}

// include follows an include of args, with in piped as its data: a name
// that includeNames cannot resolve varies.
func (w *walker) include(args []parse.Node, in hold) {
	if len(args) == 0 {
		w.facts.varies = true
		return
	}
	w.operand(args[0])
	dot := w.operands(args[1:], in)
	names := w.includeNames(args[0])
	if names == nil {
		w.facts.varies = true
	}
	for _, n := range names {
		w.facts.includes = append(w.facts.includes, reachCall{n, dot})
	}
}

// includeNames are the templates an include's name n may name: a string
// written out names itself, and (print R.Template.BasePath "/p"), where R
// is the root, names the template p of R's chart (basePath), since Helm
// sets each root's BasePath to its own chart's templates directory. Any
// other name may name any template, and is nil.
func (w *walker) includeNames(n parse.Node) []string {
	if s, ok := n.(*parse.StringNode); ok {
		return []string{s.Text}
	}
	args := oneCall(n)
	if len(args) != 3 {
		return nil
	}
	fn, _ := args[0].(*parse.IdentifierNode)
	suffix, _ := args[2].(*parse.StringNode)
	chart, ok := w.basePath(args[1])
	if fn == nil || fn.Ident != "print" || suffix == nil || !ok {
		return nil
	}
	return []string{path.Join(chart, "templates") + suffix.Text}
}

// oneCall is the arguments of n's one command, function first, when n is
// a pipeline of one command that declares nothing, and nil otherwise.
func oneCall(n parse.Node) []parse.Node {
	p, ok := n.(*parse.PipeNode)
	if !ok || len(p.Decl) > 0 || len(p.Cmds) != 1 {
		return nil
	}
	return p.Cmds[0].Args
}

// basePath is the full path of the chart whose root's .Template.BasePath
// n reads, and whether n reads a .Template.BasePath of the dot or of a
// variable. Only a root's hold names a chart, so the base path of any
// other value is not resolved, and an include of it varies.
func (w *walker) basePath(n parse.Node) (string, bool) {
	var h hold
	var names []string
	switch n := n.(type) {
	case *parse.FieldNode:
		h, names = w.dot, n.Ident
	case *parse.VariableNode:
		h, names = w.variable(n.Ident[0]), n.Ident[1:]
	default:
		return "", false
	}
	if h.kind != holdRoot {
		return "", false
	}
	return h.chart, slices.Equal(names, []string{"Template", "BasePath"})
}

// tpl reads a tpl of args, with in piped as its data: a template string
// written out is read as part of this template, with its data for its dot
// and its $, as Helm's tpl runs it; any other, or one that defines a
// template of its own, varies.
func (w *walker) tpl(args []parse.Node, in hold) {
	var s *parse.StringNode
	if len(args) > 0 {
		s, _ = args[0].(*parse.StringNode)
		w.operand(args[0])
		args = args[1:]
	}
	dot := w.operands(args, in)
	if s == nil {
		w.facts.varies = true
		return
	}
	set, err := parseTemplate("tpl", s.Text)
	if err != nil || len(set) > 1 {
		w.facts.varies = true
		return
	}
	inner := walker{r: w.r, facts: w.facts, dot: dot, vars: map[string]hold{}}
	inner.walk(set["tpl"].Root, dot)
}

// filesMethod is the method of .Files that n calls, when n is a field of
// a root's Files named in reads, with the names of the files of the chart
// whose root it is; "" when n is no such call.
func (w *walker) filesMethod(n parse.Node) (string, []string) {
	var h hold
	var names []string
	switch n := n.(type) {
	case *parse.FieldNode:
		h, names = w.dot, n.Ident
	case *parse.VariableNode:
		h, names = w.variable(n.Ident[0]), n.Ident[1:]
	default:
		return "", nil
	}
	k := len(names)
	if k < 2 || names[k-2] != "Files" || !reads[names[k-1]] {
		return "", nil
	}
	if h = w.fields(h, names[:k-2]); h.kind != holdRoot {
		return "", nil
	}
	return names[k-1], w.r.files[h.chart]
}

// filesRead reads a call of the method m of .Files of a chart whose files
// are named in held, with args: a Glob varies, and a read by path varies
// unless its one argument is a string written out that held names. A
// piped path is no argument of args, so it varies.
func (w *walker) filesRead(m string, held []string, args []parse.Node) {
	var s *parse.StringNode
	if len(args) == 1 {
		s, _ = args[0].(*parse.StringNode)
	}
	if s == nil || m == "Glob" || !slices.Contains(held, s.Text) {
		w.facts.varies = true
	}
}

// operand reads n, an argument, and returns the hold of its value.
func (w *walker) operand(n parse.Node) hold {
	switch n := n.(type) {
	case *parse.DotNode:
		return w.dot
	case *parse.VariableNode:
		return w.fields(w.variable(n.Ident[0]), n.Ident[1:])
	case *parse.FieldNode:
		return w.fields(w.dot, n.Ident)
	case *parse.ChainNode:
		return w.fields(w.operand(n.Node), n.Field)
	case *parse.PipeNode:
		return w.pipe(n)
	case *parse.StringNode:
		w.facts.varies = w.facts.varies || cluster[n.Text]
	case *parse.IdentifierNode:
		return w.call(n.Ident, nil, unset)
	}
	return nothing
}

// variable is the hold of the variable v, nothing before a pass assigns
// it.
func (w *walker) variable(v string) hold {
	if h, ok := w.vars[v]; ok {
		return h
	}
	return nothing
}

// fields reads the fields names of a value of hold h and returns the hold
// of the field they reach (hold.field). .Files of a value that may be the
// root, read here, is read otherwise than by filesMethod's calls, so it
// varies; for an all hold this is a second line, since the value it
// yields is all.
func (w *walker) fields(h hold, names []string) hold {
	for i, f := range names {
		if cluster[f] || h.rootLike() && f == "Files" {
			w.facts.varies = true
		}
		last := i == len(names)-1 || f == "Template" && !templateData[names[i+1]]
		h = h.field(f, last)
	}
	return h
}
