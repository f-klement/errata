package kubernetes

import (
	"path"
	"slices"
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
//   - the root of the values, the release or the subcharts' values whole,
//     handed to a function, written out or branched on, since each holds
//     the Capabilities or the release;
//   - a template it includes, by include or template, that reaches one, or
//     an include whose name is not written out, which may name any;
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
// A named template is read once for each way its dot may stand: as the
// root, or a value built from it, or as neither.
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
var fixedTops = map[string]bool{"Values": true, "Chart": true, "Files": true, "Template": true}

// reads are the methods of .Files that read the chart's files by a path
// or a pattern.
var reads = map[string]bool{"Get": true, "GetBytes": true, "Lines": true, "Glob": true}

// containers are the functions that only gather their arguments, so what
// they return holds the root when an argument does, as in include's
// (dict "context" $).
var containers = map[string]bool{"dict": true, "list": true, "tuple": true}

// reachKey is a named template, and whether its dot may hold the root.
type reachKey struct {
	name string
	root bool
}

// reachFacts are what one reading of a template finds: whether it reads a
// value errata cannot vouch for itself, and the templates it includes.
type reachFacts struct {
	varies   bool
	includes []reachKey
}

// reach is the reach of every template of a chart and its subcharts.
// held are the names of the files of the chart whose root a tree is read
// with: a template file's own chart, and every chart for a define, which
// any chart may include with its root.
type reach struct {
	trees map[string][]*parse.Tree
	held  map[*parse.Tree][][]string
	all   [][]string
	facts map[reachKey]*reachFacts
}

// newReach is the reach of c's templates, each named as Helm's engine
// names it: its path under the chart's full path. A template errata cannot
// parse has no tree, so it and every template that includes it vary.
func newReach(c *chart.Chart) *reach {
	r := &reach{trees: map[string][]*parse.Tree{}, held: map[*parse.Tree][][]string{}, facts: map[reachKey]*reachFacts{}}
	r.add(c)
	return r
}

// add parses the templates of c and of its subcharts into r.trees, a
// name defined twice holding both trees.
func (r *reach) add(c *chart.Chart) {
	for _, d := range c.Dependencies() {
		r.add(d)
	}
	var names []string
	for _, f := range c.Files {
		names = append(names, f.Name)
	}
	r.all = append(r.all, names)
	for _, t := range c.Templates {
		file := path.Join(c.ChartFullPath(), t.Name)
		set, err := parseTemplate(file, string(t.Data))
		if err != nil {
			continue
		}
		for name, tree := range set {
			r.trees[name] = append(r.trees[name], tree)
			if name == file {
				r.held[tree] = [][]string{names}
			}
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

// varies reports whether the template name, rendered with the root for its
// dot, reaches a value errata cannot vouch for.
func (r *reach) varies(name string) bool {
	seen := map[reachKey]bool{}
	next := []reachKey{{name, true}}
	for len(next) > 0 {
		k := next[len(next)-1]
		next = next[:len(next)-1]
		if seen[k] {
			continue
		}
		seen[k] = true
		f := r.read(k)
		if f.varies {
			return true
		}
		next = append(next, f.includes...)
	}
	return false
}

// read is what the trees of k find, read once.
func (r *reach) read(k reachKey) *reachFacts {
	if f, ok := r.facts[k]; ok {
		return f
	}
	f := &reachFacts{varies: len(r.trees[k.name]) == 0}
	r.facts[k] = f
	for _, t := range r.trees[k.name] {
		held, ok := r.held[t]
		if !ok {
			held = r.all
		}
		w := walker{facts: f, dot: k.root, vars: map[string]bool{}, held: held}
		w.walk(t.Root, k.root)
	}
	return f
}

// walker reads one tree into facts. dot is whether the dot may hold the
// root, and vars the variables that may; variables are read without their
// scopes, so one that may hold the root anywhere in the tree may
// everywhere. held are the names of the files of each chart whose .Files
// the tree may read.
type walker struct {
	facts *reachFacts
	dot   bool
	vars  map[string]bool
	held  [][]string
}

// walk reads root, a tree's list, with $ holding the root when dollar is,
// again until no more variables may hold the root: in a range, a
// variable that takes the root late in one pass holds it early in the
// next, where a single reading has passed it by. vars only grows, so this
// ends.
func (w *walker) walk(root *parse.ListNode, dollar bool) {
	if dollar {
		w.vars["$"] = true
	}
	for n := -1; n < len(w.vars); {
		n = len(w.vars)
		w.node(root)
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
	if w.pipe(p) && len(p.Decl) == 0 {
		w.facts.varies = true
	}
}

// template follows a template action, its data holding the root when its
// pipeline may.
func (w *walker) template(n *parse.TemplateNode) {
	w.facts.includes = append(w.facts.includes, reachKey{n.Name, n.Pipe != nil && w.pipe(n.Pipe)})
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
// is true, and its else list with the dot as it was.
func (w *walker) branch(b *parse.BranchNode, rebind bool) {
	root := w.pipe(b.Pipe)
	if root {
		w.facts.varies = true
	}
	dot := w.dot
	if rebind {
		w.dot = root
	}
	w.list(b.List)
	w.dot = dot
	w.list(b.ElseList)
}

// pipe reads p and reports whether its value may hold the root; each
// variable it declares or assigns then may.
func (w *walker) pipe(p *parse.PipeNode) bool {
	root := false
	for _, c := range p.Cmds {
		root = w.command(c, root)
	}
	for _, v := range p.Decl {
		if root {
			w.vars[v.Ident[0]] = true
		}
	}
	return root
}

// command reads c, whose piped argument may hold the root when in is, and
// reports whether its value may.
func (w *walker) command(c *parse.CommandNode, in bool) bool {
	if id, ok := c.Args[0].(*parse.IdentifierNode); ok {
		return w.call(id.Ident, c.Args[1:], in)
	}
	if m := w.filesMethod(c.Args[0]); m != "" {
		w.filesRead(m, c.Args[1:])
		return false
	}
	root := w.operand(c.Args[0])
	for _, a := range c.Args[1:] {
		w.operand(a)
	}
	return root
}

// call reads a call of the function name with args, and the piped
// argument that may hold the root when in is, and reports whether its
// value may. include and tpl are followed; a container's value holds the
// root when an argument does; any other function that is handed the root
// may read what errata cannot vouch for.
func (w *walker) call(name string, args []parse.Node, in bool) bool {
	if _, ok := varying[name]; ok {
		w.facts.varies = true
	}
	root := in
	for _, a := range args {
		root = w.operand(a) || root
	}
	switch {
	case name == "include":
		w.include(args, root)
		return false
	case name == "tpl":
		w.tpl(args)
		return false
	case containers[name]:
		return root
	case root:
		w.facts.varies = true
	}
	return false
}

// include follows an include of args, its data holding the root when root
// is: a name not written out varies.
func (w *walker) include(args []parse.Node, root bool) {
	if len(args) == 0 {
		w.facts.varies = true
		return
	}
	s, ok := args[0].(*parse.StringNode)
	if !ok {
		w.facts.varies = true
		return
	}
	w.facts.includes = append(w.facts.includes, reachKey{s.Text, root})
}

// tpl reads a tpl of args: a template string written out is read as part
// of this template, with the root for its dot; any other, or one that
// defines a template of its own, varies.
func (w *walker) tpl(args []parse.Node) {
	var s *parse.StringNode
	if len(args) > 0 {
		s, _ = args[0].(*parse.StringNode)
	}
	if s == nil {
		w.facts.varies = true
		return
	}
	set, err := parseTemplate("tpl", s.Text)
	if err != nil || len(set) > 1 {
		w.facts.varies = true
		return
	}
	inner := walker{facts: w.facts, dot: true, vars: map[string]bool{}, held: w.held}
	inner.walk(set["tpl"].Root, true)
}

// filesMethod is the method of .Files that n calls, when n is a field of
// the root's Files named in reads, and "" otherwise.
func (w *walker) filesMethod(n parse.Node) string {
	var root bool
	var names []string
	switch n := n.(type) {
	case *parse.FieldNode:
		root, names = w.dot, n.Ident
	case *parse.VariableNode:
		root, names = w.vars[n.Ident[0]], n.Ident[1:]
	default:
		return ""
	}
	k := len(names)
	if !root || k != 2 || names[0] != "Files" || !reads[names[1]] {
		return ""
	}
	return names[1]
}

// filesRead reads a call of the method m of .Files with args: a Glob
// varies, and a read by path varies unless its one argument is a string
// written out that every chart of w.held holds. A piped path is no
// argument of args, so it varies.
func (w *walker) filesRead(m string, args []parse.Node) {
	var s *parse.StringNode
	if len(args) == 1 {
		s, _ = args[0].(*parse.StringNode)
	}
	if s == nil || m == "Glob" {
		w.facts.varies = true
		return
	}
	for _, names := range w.held {
		if !slices.Contains(names, s.Text) {
			w.facts.varies = true
		}
	}
}

// operand reads n, an argument, and reports whether its value may hold
// the root.
func (w *walker) operand(n parse.Node) bool {
	switch n := n.(type) {
	case *parse.DotNode:
		return w.dot
	case *parse.VariableNode:
		return w.fields(w.vars[n.Ident[0]], n.Ident[1:])
	case *parse.FieldNode:
		return w.fields(w.dot, n.Ident)
	case *parse.ChainNode:
		return w.fields(w.operand(n.Node), n.Field)
	case *parse.PipeNode:
		return w.pipe(n)
	case *parse.StringNode:
		w.facts.varies = w.facts.varies || cluster[n.Text]
	case *parse.IdentifierNode:
		return w.call(n.Ident, nil, false)
	}
	return false
}

// fields reads the fields names of a value that may hold the root when
// root is, and reports whether the field they reach may: a field of a
// fixed top or of the release does not, any other of such a value may.
// .Files read here is read otherwise than by filesMethod's calls, so it
// varies.
func (w *walker) fields(root bool, names []string) bool {
	for i, f := range names {
		if cluster[f] || root && f == "Files" {
			w.facts.varies = true
		}
		if fixedTops[f] || f == "Release" && i < len(names)-1 {
			root = false
		}
	}
	return root
}
