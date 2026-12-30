package pyframework

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// classRef is a class at the top of a module: its name, its members as the
// parse reads them, and the binding that holds them, whose module writes
// the class.
type classRef struct {
	name    string
	members *core.Node
	b       binding
}

// key is the class as one value: its module and its name, or for a root,
// its name alone.
func (c classRef) key() string {
	if c.root() {
		return c.name
	}
	return c.b.mod.path + ":" + c.name
}

// root reports whether c is a root, a class no file of the request writes.
func (c classRef) root() bool { return c.b.mod == nil }

// rootClass is the root a base names, with no members errata reads.
func rootClass(name string) classRef { return classRef{name: name, members: core.NewMapping(0)} }

// roots are the bases a framework's classes may stand on that are no class
// the request holds: object for any class, and BaseSettings for pydantic's,
// which the class must reach.
var roots = map[string]bool{"object": true}

// pydanticRoots are the names a pydantic settings class's root is written
// with.
var pydanticRoots = map[string]bool{"BaseSettings": true, "pydantic_settings.BaseSettings": true}

// classNamed is the class ns binds name to: a class statement at the top of
// the module that holds the binding. A name bound to anything else is an
// error.
func classNamed(ns *namespace, name string) (classRef, error) {
	b, found, err := ns.lookup(name)
	switch {
	case err != nil:
		return classRef{}, err
	case !found:
		return classRef{}, fmt.Errorf("%s holds no class %s at its top, nor does a module it imports every name of", ns.mod.path, name)
	}
	if _, ok := b.mod.classes[name]; !ok || b.node.Shape != core.Mapping || b.node.NotLiteral {
		return classRef{}, b.mod.lineError(b.node.Line, "%s is not a class statement at the top of the file, or the file changes it after, so errata cannot read its members", name)
	}
	return classRef{name: name, members: b.node, b: b}, nil
}

// order is the classes c and its bases, in the order Python looks a member
// up (C3, the method resolution order), and whether a root in roots is
// among them. A base that is none of the request's classes and no root,
// and bases no order can merge, are errors.
func (r *resolver) order(c classRef, rootNames map[string]bool) ([]classRef, bool, error) {
	return r.linearize(c, rootNames, nil)
}

// linearize is order, with the classes being linearized, to refuse a class
// that is its own base.
func (r *resolver) linearize(c classRef, rootNames map[string]bool, seen []string) ([]classRef, bool, error) {
	if slices.Contains(seen, c.key()) {
		return nil, false, c.lineError("%s inherits from itself", c.name)
	}
	seen = append(seen, c.key())
	ns, err := r.namespace(c.b.mod.path)
	if err != nil {
		return nil, false, err
	}
	var seqs [][]classRef
	var direct []classRef
	rooted := false
	bases := c.b.mod.classes[c.name].bases
	if len(bases) == 0 {
		bases = []string{"object"} // as Python gives a class with none
	}
	for _, base := range bases {
		o, bc, root, err := r.baseOrder(c, ns, base, rootNames, seen)
		if err != nil {
			return nil, false, err
		}
		rooted = rooted || root
		seqs = append(seqs, o)
		direct = append(direct, bc)
	}
	merged, ok := merge(append(seqs, direct))
	if !ok {
		return nil, false, c.lineError("the bases of %s have no order Python can merge, so Python refuses the class", c.name)
	}
	return append([]classRef{c}, merged...), rooted, nil
}

// baseOrder is the order of c's base named base, a name of ns, the class
// it names, and whether a root in rootNames is in the order. A root's own
// bases stand for its order: the root, then object.
func (r *resolver) baseOrder(c classRef, ns *namespace, base string, rootNames map[string]bool, seen []string) ([]classRef, classRef, bool, error) {
	object := rootClass("object")
	switch {
	case roots[base]:
		return []classRef{object}, object, false, nil
	case rootNames[base]:
		return []classRef{rootClass(base), object}, rootClass(base), true, nil
	case base == "" || strings.Contains(base, "."):
		return nil, classRef{}, false, c.lineError("%s has a base errata cannot read as a class of the entry's files", c.name)
	}
	bc, err := classNamed(ns, base)
	if err != nil {
		return nil, classRef{}, false, c.lineError("%s's base %s is no class errata reads in the request's files: %v", c.name, base, err)
	}
	o, root, err := r.linearize(bc, rootNames, seen)
	return o, bc, root, err
}

// lineError is an error at the line of c's header.
func (c classRef) lineError(format string, args ...any) error {
	return c.b.mod.lineError(c.b.mod.classes[c.name].line, format, args...)
}

// merge is C3's merge of seqs: the head of the first sequence that is in
// no other sequence's tail, again and again; false when none is.
func merge(seqs [][]classRef) ([]classRef, bool) {
	var out []classRef
	for {
		seqs = slices.DeleteFunc(seqs, func(s []classRef) bool { return len(s) == 0 })
		if len(seqs) == 0 {
			return out, true
		}
		var next *classRef
		for _, s := range seqs {
			if !inTail(seqs, s[0]) {
				next = &s[0]
				break
			}
		}
		if next == nil {
			return nil, false
		}
		out = append(out, *next)
		k := next.key()
		for i, s := range seqs {
			if s[0].key() == k {
				seqs[i] = s[1:]
			}
		}
	}
}

// inTail reports whether c stands in the tail of any of seqs.
func inTail(seqs [][]classRef, c classRef) bool {
	for _, s := range seqs {
		for _, o := range s[1:] {
			if o.key() == c.key() {
				return true
			}
		}
	}
	return false
}

// member is the binding of the first class of order that sets name, and
// whether one does.
func member(order []classRef, name string) (binding, bool) {
	for _, c := range order {
		if n, ok := c.members.Field[name]; ok {
			return binding{node: n, mod: c.b.mod, tree: c.b.tree}, true
		}
	}
	return binding{}, false
}

// annotated matches a statement of a class's body that annotates a name:
// its indent, the name, and the rest of the line after the colon.
var annotated = regexp.MustCompile(`^([ \t]+)([A-Za-z_][A-Za-z0-9_]*)[ \t]*:([^=].*|)$`)

// annotations are the names c's body annotates, at its own level, each
// with its annotation as the file writes it, up to its =.
func annotations(c classRef) map[string]string {
	if c.root() {
		return nil
	}
	m := c.b.mod
	ls := lines(m.code)
	start := m.classes[c.name].line // the header's line, from 1
	out := map[string]string{}
	indent := ""
	for i := start; i < len(ls); i++ {
		l := ls[i]
		if strings.TrimSpace(l) == "" || m.cont[i] {
			continue
		}
		if indentOf(l) == 0 {
			break
		}
		if name, ann, ok := annotationOf(l, &indent); ok {
			out[name] = ann
		}
	}
	return out
}

// annotationOf is the name line l of a class's body annotates and its
// annotation, when l stands at the body's own indent, which the body's
// first line sets.
func annotationOf(l string, indent *string) (name, ann string, ok bool) {
	lead := l[:indentOf(l)]
	if *indent == "" {
		*indent = lead
	}
	g := annotated.FindStringSubmatch(l)
	if lead != *indent || g == nil || g[1] != *indent {
		return "", "", false
	}
	ann, _, _ = strings.Cut(g[3], "=")
	return g[2], strings.Join(strings.Fields(ann), " "), true
}
