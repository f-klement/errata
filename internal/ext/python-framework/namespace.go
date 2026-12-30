package pyframework

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/litparse"
)

// binding is the value a module ends with for one of its names: the node,
// the module whose text holds it, and that module's parse, which knows the
// calls in the node.
type binding struct {
	node *core.Node
	mod  *module
	tree litparse.Tree
}

// namespace is what a module ends with at its top, once its star imports
// are resolved: each name's binding, in the order the module's parse sets
// them, and open, when the module may also set names the reader does not
// see, naming why.
type namespace struct {
	mod   *module
	keys  []string
	names map[string]binding
	open  string
	// words are the modules the namespace was read from, each of which may
	// write a name in a way the parse does not follow.
	from []*module
}

// resolver reads the namespaces of the modules a request sends, each once.
type resolver struct {
	files map[string][]byte // by path
	mods  map[string]*module
	done  map[string]*namespace
	// reading are the modules being read, outermost first, to refuse a
	// cycle of star imports.
	reading []string
	// nodes is how many more nodes the parses may build: one for every
	// core.LiteralFormat.BytesPerNode bytes of max_bytes, as the literal
	// reader allows, spent by every text the reader parses, the lines it
	// writes for a star import included.
	nodes int64
	// limit is the request's max_bytes, which a path's values are held to.
	limit int64
}

func newResolver(files map[string][]byte, maxBytes int64) *resolver {
	return &resolver{files: files, mods: map[string]*module{}, done: map[string]*namespace{},
		nodes: maxBytes / core.LiteralFormat.BytesPerNode, limit: maxBytes}
}

// spend takes the nodes text can hold from the budget, and refuses it past
// the budget, naming the file it stands for.
func (r *resolver) spend(file, text string) error {
	r.nodes -= int64(core.LiteralFormat.CountNodes([]byte(text)))
	if r.nodes < 0 {
		return fmt.Errorf("%s: the files and the names their star imports bring in can hold more nodes than max_bytes allows, one for every %d bytes; set max_bytes: higher to read them", file, core.LiteralFormat.BytesPerNode)
	}
	return nil
}

// module is the scanned module of the file at p.
func (r *resolver) module(p string) (*module, error) {
	if m := r.mods[p]; m != nil {
		return m, nil
	}
	m, err := scan(p, r.files[p])
	if err != nil {
		return nil, err
	}
	r.mods[p] = m
	return m, nil
}

// sentinel is the text the reader puts in place of the names star import
// i brings in, which no file writes.
func sentinel(i int) string { return "\x00errata star import " + strconv.Itoa(i) }

// namespace is the namespace of the module at p: each star import alone on
// its line at the top is resolved among the request's files, and the names
// it brings in are set where it stands, so an assignment after it wins and
// one before it loses, as Python runs them. A star import of a module the
// request does not hold is an error that names it.
func (r *resolver) namespace(p string) (*namespace, error) {
	if ns := r.done[p]; ns != nil {
		return ns, nil
	}
	if slices.Contains(r.reading, p) {
		return nil, fmt.Errorf("%s imports every name of itself through %s; Python stops on such a cycle with names missing", p, strings.Join(append(r.reading[slices.Index(r.reading, p):], p), " -> "))
	}
	r.reading = append(r.reading, p)
	defer func() { r.reading = r.reading[:len(r.reading)-1] }()
	m, err := r.module(p)
	if err != nil {
		return nil, err
	}
	ns := &namespace{mod: m, names: map[string]binding{}, from: []*module{m}, open: openOf(m)}
	imported, err := r.imports(ns)
	if err != nil {
		return nil, err
	}
	src, lineOf, starAt, err := substituted(m, imported)
	if err != nil {
		return nil, err
	}
	if err := r.spend(m.path, src); err != nil {
		return nil, err
	}
	tree, err := litparse.ParseMembers(m.path, python, []byte(src))
	if err != nil {
		return nil, err
	}
	ns.bind(tree, imported, lineOf, starAt)
	for i, st := range m.stars {
		mayChange(ns, m, st.line, imported[i])
	}
	r.done[p] = ns
	return ns, nil
}

// openOf is why module m may set names errata does not read, "" when it
// sets none.
func openOf(m *module) string {
	switch {
	case m.dynamic != "":
		return fmt.Sprintf("%s calls %s, which may set any name", m.path, m.dynamic)
	case m.loose:
		return m.path + " imports every name of a module inside a block or beside another statement, which errata does not follow"
	}
	return ""
}

// imports are the namespaces of the modules ns's module imports every
// name of, in the order of its star imports. Each module they read joins
// ns's, and the first that is open makes ns open.
func (r *resolver) imports(ns *namespace) ([]*namespace, error) {
	m := ns.mod
	imported := make([]*namespace, len(m.stars))
	for i, s := range m.stars {
		target, err := r.locate(m, s)
		if err != nil {
			return nil, err
		}
		if imported[i], err = r.namespace(target); err != nil {
			return nil, err
		}
		ns.from = append(ns.from, imported[i].from...)
		if ns.open == "" {
			ns.open = imported[i].open
		}
	}
	return imported, nil
}

// bind sets into ns each name the parse of the module's substituted text,
// tree, sets at its top, at the file's line: a star import's binding where
// the sentinel still stands, and not literal where code that may run after
// the assignment may set it again.
func (ns *namespace) bind(tree litparse.Tree, imported []*namespace, lineOf, starAt []int) {
	m := ns.mod
	for i, k := range tree.Root.Keys {
		n := tree.Root.Vals[i]
		s := starAt[min(max(n.Line, 0), len(starAt)-1)] // before the lines are mapped back
		remap(n, lineOf)
		b := binding{node: n, mod: m, tree: tree}
		if s >= 0 {
			b = brought(imported[s], k, n, m, s)
		}
		if m.dynamic != "" || m.globals[k] {
			b = unknownName(k, n.Line, m)
		}
		ns.keys = append(ns.keys, k)
		ns.names[k] = b
	}
}

// unknownName is a binding of name k at line of m whose value is not
// literal.
func unknownName(k string, line int, m *module) binding {
	return binding{node: &core.Node{Shape: core.Scalar, Type: core.TypeString, NotLiteral: true, Text: k, Line: line}, mod: m}
}

// mayChange marks not literal each name m binds itself before the star
// import at line that brings in imp, where imp may set the name in code
// errata does not read as setting it, such as X, Y = 1, 2, or anywhere,
// when imp is open: the import may set it again.
func mayChange(ns *namespace, m *module, line int, imp *namespace) {
	for k, b := range ns.names {
		if b.mod != m || b.node.NotLiteral || b.node.Line >= line {
			continue
		}
		if _, set := imp.names[k]; set && imp.open == "" {
			continue // the import's own binding, which brought put in place if it exports it
		}
		if imp.open != "" || slices.ContainsFunc(imp.from, func(f *module) bool { return f.word(k) }) {
			ns.names[k] = unknownName(k, b.node.Line, m)
		}
	}
}

// brought is the binding a module ends with for k, a name star import s
// brought in as n: the imported module's binding while n is still the
// import's sentinel, else, when a later statement changed the name, a
// value not literal at the import's line.
func brought(from *namespace, k string, n *core.Node, m *module, s int) binding {
	if n.NotLiteral || n.Shape != core.Scalar || n.Text != sentinel(s) {
		return unknownName(k, n.Line, m)
	}
	return from.names[k]
}

// exported are the names a star import of ns brings in: those __all__
// lists, when the module sets it to a literal list of strings, else each
// name that does not start with _. An __all__ the reader cannot read is an
// error.
func exported(ns *namespace) ([]string, error) {
	all, ok := ns.names["__all__"]
	if !ok {
		return slices.DeleteFunc(slices.Clone(ns.keys), func(k string) bool { return strings.HasPrefix(k, "_") }), nil
	}
	n := all.node
	if n.NotLiteral || n.Shape != core.Sequence {
		return nil, all.mod.lineError(n.Line, "__all__ is not a literal list of names, so errata cannot tell which names a star import of %s brings in", all.mod.path)
	}
	var out []string
	for _, it := range n.Items {
		if !literalName(it) {
			return nil, all.mod.lineError(it.Line, "__all__ holds an item that is not a literal name")
		}
		if _, ok := ns.names[it.Text]; !ok {
			return nil, all.mod.lineError(it.Line, "__all__ names %s, which %s does not set where errata can read it", it.Text, all.mod.path)
		}
		out = append(out, it.Text)
	}
	return out, nil
}

// literalName reports whether n is a literal string that is a name.
func literalName(n *core.Node) bool {
	return scalarOf(n, core.TypeString) && !n.NotLiteral && dotted.MatchString(n.Text) && !strings.Contains(n.Text, ".")
}

// substituted is m's text with each star import's line replaced by one
// assignment of a sentinel to each name the import brings in, and for an
// import of a module that may set names errata does not see, the import
// itself first, so the parse marks the names before it as it marks them
// for any star import. lineOf maps each line of the text, from 1, to the
// line of m's file it stands for, and starAt to the star import whose
// names it assigns, -1 for a line of the file's own.
func substituted(m *module, imported []*namespace) (src string, lineOf, starAt []int, err error) {
	at := map[int]int{}
	for i, s := range m.stars {
		at[s.line] = i
	}
	var b strings.Builder
	lineOf, starAt = []int{0}, []int{-1}
	add := func(text string, line, s int) {
		b.WriteString(text + "\n")
		lineOf, starAt = append(lineOf, line), append(starAt, s)
	}
	for i, l := range lines(m.data) {
		line := i + 1
		s, ok := at[line]
		if !ok {
			add(l, line, -1)
			continue
		}
		names, err := exported(imported[s])
		if err != nil {
			return "", nil, nil, err
		}
		if imported[s].open != "" {
			add(l, line, -1)
		} else {
			add("pass", line, -1) // the import's own line, which sets nothing
		}
		for _, k := range names {
			add(k+" = "+strconv.Quote(sentinel(s)), line, s)
		}
	}
	return b.String(), lineOf, starAt, nil
}

// remap moves each line of n and the nodes below it from the substituted
// text's lines to the file's.
func remap(n *core.Node, lineOf []int) {
	switch {
	case n.Line >= len(lineOf):
		// the line end the substitution adds after a last line without one,
		// where an unclosed string ends
		n.Line = lineOf[len(lineOf)-1]
	case n.Line > 0:
		n.Line = lineOf[n.Line]
	}
	for _, v := range n.Vals {
		remap(v, lineOf)
	}
	for _, it := range n.Items {
		remap(it, lineOf)
	}
}

// locate is the path of the file star import s of m names, among the
// request's files: relative to m's package for a relative import, else
// the one file whose path ends with the module's, as a package on any
// sys.path entry. A module the request does not hold, or two that match,
// is an error.
func (r *resolver) locate(m *module, s star) (string, error) {
	rel := strings.ReplaceAll(s.name, ".", "/")
	if s.level > 0 {
		return r.locateRelative(m, s, rel)
	}
	var found []string
	for _, c := range candidates(rel, false) {
		found = append(found, r.endingWith(c)...)
	}
	slices.Sort(found)
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", m.lineError(s.line, "%s imports every name of %s, and the entry sends no %s; list it in the entry's files and in context", m.path, s.name, strings.Join(candidates(rel, false), " or "))
	}
	return "", m.lineError(s.line, "%s imports every name of %s, which more than one file the entry sends may be: %s; Python takes the one its path finds first, which errata does not know", m.path, s.name, strings.Join(found, ", "))
}

// endingWith are the paths of the request's files that are c or end with
// it after a slash, in no order.
func (r *resolver) endingWith(c string) []string {
	var out []string
	for p := range r.files {
		if p == c || strings.HasSuffix(p, "/"+c) {
			out = append(out, p)
		}
	}
	return out
}

// locateRelative is the path of the file the relative star import s of m
// names, whose module path is rel, relative to m's package.
func (r *resolver) locateRelative(m *module, s star, rel string) (string, error) {
	dir := path.Dir(m.path)
	for range s.level - 1 {
		dir = path.Dir(dir)
	}
	for _, c := range candidates(path.Join(dir, rel), rel == "") {
		if _, ok := r.files[c]; ok {
			return c, nil
		}
	}
	return "", m.lineError(s.line, "%s imports every name of %s, and the entry sends no %s; list it in the entry's files and in context", m.path, strings.Repeat(".", s.level)+s.name, strings.Join(candidates(path.Join(dir, rel), rel == ""), " or "))
}

// candidates are the files module path p may be: p.py, or the package
// p/__init__.py; for a package alone, its __init__.py.
func candidates(p string, pkg bool) []string {
	if pkg {
		return []string{path.Join(p, "__init__.py")}
	}
	return []string{p + ".py", path.Join(p, "__init__.py")}
}

// lookup is the binding ns ends with for name, found reporting whether it
// sets one. A name ns does not set is an error when ns may set it where
// errata does not look: a module it reads may set any name, or one of its
// modules writes the name in code the parse does not read as setting it,
// such as a list of names one assignment sets, an import, or a block.
func (ns *namespace) lookup(name string) (binding, bool, error) {
	if b, ok := ns.names[name]; ok {
		return b, true, nil
	}
	if ns.open != "" {
		return binding{}, false, fmt.Errorf("%s, so errata cannot tell whether it sets %s", ns.open, name)
	}
	for _, m := range ns.from {
		if m.word(name) {
			return binding{}, false, fmt.Errorf("%s names %s in code errata does not read as setting it at the top, such as an import, a list of names one assignment sets, or a block, so errata cannot tell whether it sets it", m.path, name)
		}
	}
	return binding{}, false, nil
}
