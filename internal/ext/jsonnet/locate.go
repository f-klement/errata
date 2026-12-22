package jsonnet

import (
	"strconv"
	"strings"

	"github.com/google/go-jsonnet/ast"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxWalk is the most nodes the walk that places a value passes through:
// a chain of locals, variables and imports could loop, as a variable
// bound to itself does.
const maxWalk = 10000

// spot is where a value stands: a file and a place in it.
type spot struct {
	file string
	loc  ast.Location
}

// scope is the variables a node sees, each bound to the node of its
// value, nil for one the walk does not follow (a function, a parameter),
// and the scope its value sees.
type scope struct {
	up    *scope
	binds map[ast.Identifier]bound
}

// bound is a variable's value and the scope that value sees.
type bound struct {
	node ast.Node
	in   *scope
}

// lookup is the variable id's binding, and whether the walk may follow it.
func (s *scope) lookup(id ast.Identifier) (bound, bool) {
	for ; s != nil; s = s.up {
		if b, ok := s.binds[id]; ok {
			return b, b.node != nil
		}
	}
	return bound{}, false
}

// walker places a value by walking the syntax of the files an evaluation
// read along the value's concrete path.
type walker struct {
	im    *importer
	steps int
	// placers holds the placer of each file a value is placed in.
	placers map[string]placer
}

// placer is the placer of the file f, made once.
func (w *walker) placer(f wire.File) placer {
	p, ok := w.placers[f.Path]
	if !ok {
		p = newPlacer(f.Data)
		w.placers[f.Path] = p
	}
	return p
}

// outcome is where the walk ended: the deepest field it reached, the
// node it landed on when it followed the whole path, and whether the
// object it was in does not hold the step's field (so the left side of a
// + holds it).
type outcome struct {
	deep    *spot
	landed  ast.Node
	landing string
	absent  bool
}

// at is a node to walk from: its file, its node and its scope.
type at struct {
	file string
	node ast.Node
	env  *scope
}

// locate is where the value at segs, whose type is typ and whose text is
// text, stands, and whether that is the literal that writes it: the
// literal's own place when the walk lands on one of the same value,
// otherwise the deepest field the walk reached, or the entry's first line.
// Each value's walk has maxWalk steps of its own.
func (w *walker) locate(entry string, segs []evaltree.Seg, typ, text string) (spot, bool) {
	w.steps = 0
	tree := w.im.tree(entry)
	if tree == nil {
		return spot{file: entry, loc: ast.Location{Line: 1, Column: 1}}, false
	}
	start := at{file: entry, node: tree}
	if fn, ok := w.callee(start); ok {
		start = fn
	}
	o := w.walk(start, segs, nil)
	if o.landed != nil && equal(o.landed, typ, text) {
		return spot{file: o.landing, loc: o.landed.Loc().Begin}, true
	}
	if o.deep != nil {
		return *o.deep, false
	}
	return spot{file: entry, loc: ast.Location{Line: 1, Column: 1}}, false
}

// callee is the body of the function the entry's top level is, with its
// parameters bound to nothing the walk follows, when it is one: the root
// calls it with the entry's tla.
func (w *walker) callee(a at) (at, bool) {
	for w.steps < maxWalk {
		w.steps++
		switch n := a.node.(type) {
		case *ast.Parens:
			a.node = n.Inner
		case *ast.Local:
			a.env = w.locals(n.Binds, a.env)
			a.node = n.Body
		case *ast.Function:
			env := &scope{up: a.env, binds: map[ast.Identifier]bound{}}
			for _, p := range n.Parameters {
				env.binds[p.Name] = bound{}
			}
			return at{file: a.file, node: n.Body, env: env}, true
		default:
			return a, false
		}
	}
	return a, false
}

// locals is the scope below env that the binds of a local add. A local's
// binds see each other, so each value sees the new scope.
func (w *walker) locals(binds ast.LocalBinds, env *scope) *scope {
	s := &scope{up: env, binds: map[ast.Identifier]bound{}}
	for _, b := range binds {
		if b.Fun != nil {
			s.binds[b.Variable] = bound{}
			continue
		}
		s.binds[b.Variable] = bound{node: b.Body, in: s}
	}
	return s
}

// walk follows segs from a, deep the deepest field reached so far.
func (w *walker) walk(a at, segs []evaltree.Seg, deep *spot) outcome {
	for w.steps < maxWalk {
		w.steps++
		next, ok := w.unwrap(a)
		if !ok {
			return outcome{deep: deep}
		}
		if next != nil {
			a = *next
			continue
		}
		if len(segs) == 0 {
			return outcome{deep: deep, landed: a.node, landing: a.file}
		}
		return w.descend(a, segs, deep)
	}
	return outcome{deep: deep}
}

// unwrap is the node a stands for when a is a node that only passes a
// value on (parentheses, a local, a variable, an import), nil when a is
// itself a value, and false when the walk cannot follow it.
func (w *walker) unwrap(a at) (*at, bool) {
	switch n := a.node.(type) {
	case *ast.Parens:
		return &at{file: a.file, node: n.Inner, env: a.env}, true
	case *ast.Local:
		return &at{file: a.file, node: n.Body, env: w.locals(n.Binds, a.env)}, true
	case *ast.Var:
		b, ok := a.env.lookup(n.Id)
		if !ok {
			return nil, false
		}
		return &at{file: a.file, node: b.node, env: b.in}, true
	case *ast.Import:
		written, ok := literalText(n.File)
		if !ok {
			return nil, false
		}
		name, ok := w.im.found[[2]string{a.file, written}]
		if !ok || w.im.tree(name) == nil {
			return nil, false
		}
		return &at{file: name, node: w.im.tree(name)}, true
	}
	return nil, true
}

// descend takes the first of segs from the value node of a.
func (w *walker) descend(a at, segs []evaltree.Seg, deep *spot) outcome {
	seg := segs[0]
	switch n := a.node.(type) {
	case *ast.Object:
		return w.field(a, n, segs, deep)
	case *ast.Binary:
		if n.Op == ast.BopPlus && !seg.IsIndex {
			return w.plus(a, n.Left, n.Right, segs, deep)
		}
	case *ast.ApplyBrace:
		if !seg.IsIndex {
			return w.plus(a, n.Left, n.Right, segs, deep)
		}
	case *ast.Array:
		return w.item(a, n, segs, deep)
	}
	return outcome{deep: deep}
}

// item takes the item segs[0] names from the list n.
func (w *walker) item(a at, n *ast.Array, segs []evaltree.Seg, deep *spot) outcome {
	if !segs[0].IsIndex || segs[0].Index >= len(n.Elements) {
		return outcome{deep: deep}
	}
	return w.walk(at{file: a.file, node: n.Elements[segs[0].Index].Expr, env: a.env}, segs[1:], deep)
}

// plus walks left + right, whose fields right overrides: the right side
// when it holds the field, and the left only when the right is an object
// the walk can read whole that does not.
func (w *walker) plus(a at, left, right ast.Node, segs []evaltree.Seg, deep *spot) outcome {
	o := w.walk(at{file: a.file, node: right, env: a.env}, segs, deep)
	if !o.absent {
		return o
	}
	return w.walk(at{file: a.file, node: left, env: a.env}, segs, deep)
}

// field takes the field segs[0] names from the object n: its body, when
// the object writes it by a literal name and as a plain field; absent when
// the object holds no such field and no field whose name it computes.
func (w *walker) field(a at, n *ast.Object, segs []evaltree.Seg, deep *spot) outcome {
	env := objectScope(a.env, n)
	hit, computed := find(n, segs[0].Name)
	if hit == nil {
		return outcome{deep: deep, absent: !computed}
	}
	here := &spot{file: a.file, loc: hit.LocRange.Begin}
	if hit.SuperSugar || hit.Method != nil {
		return outcome{deep: here}
	}
	return w.walk(at{file: a.file, node: hit.Expr2, env: env}, segs[1:], here)
}

// objectScope is the scope the fields of n see: up, and the object's own
// locals, a method among them not followed.
func objectScope(up *scope, n *ast.Object) *scope {
	env := &scope{up: up, binds: map[ast.Identifier]bound{}}
	for i := range n.Fields {
		f := &n.Fields[i]
		if f.Kind != ast.ObjectLocal {
			continue
		}
		if f.Method != nil {
			env.binds[*f.Id] = bound{}
		} else {
			env.binds[*f.Id] = bound{node: f.Expr2, in: env}
		}
	}
	return env
}

// find is the first field of n written with the literal name name, and
// whether n computes the name of any field.
func find(n *ast.Object, name string) (hit *ast.ObjectField, computed bool) {
	for i := range n.Fields {
		f := &n.Fields[i]
		if f.Kind == ast.ObjectLocal || f.Kind == ast.ObjectAssert {
			continue
		}
		got, ok := fieldName(f)
		if !ok {
			computed = true
		} else if got == name && hit == nil {
			hit = f
		}
	}
	return hit, computed
}

// fieldName is the name an object's field is written with, and whether it
// is written as a literal name rather than computed.
func fieldName(f *ast.ObjectField) (string, bool) {
	switch f.Kind {
	case ast.ObjectFieldID:
		return string(*f.Id), true
	case ast.ObjectFieldStr, ast.ObjectFieldExpr:
		if s, ok := f.Expr1.(*ast.LiteralString); ok {
			return literalText(s)
		}
	case ast.ObjectAssert, ast.ObjectLocal:
	}
	return "", false
}

// literalText is the text the string literal l writes, and whether the
// raw parse holds it: a quoted string with a backslash holds its escapes
// undecoded, so it is not. go-jsonnet decodes a verbatim string's doubled
// quote and a text block's indent in the raw parse already.
func literalText(l *ast.LiteralString) (string, bool) {
	if (l.Kind == ast.StringSingle || l.Kind == ast.StringDouble) && strings.Contains(l.Value, `\`) {
		return "", false
	}
	return l.Value, true
}

// equal reports whether the literal n writes the value of type typ and
// text text the evaluation printed.
func equal(n ast.Node, typ, text string) bool {
	switch l := n.(type) {
	case *ast.LiteralString:
		v, ok := literalText(l)
		return ok && typ == "string" && v == text
	case *ast.LiteralBoolean:
		return typ == "boolean" && strconv.FormatBool(l.Value) == text
	case *ast.LiteralNull:
		return typ == "null"
	case *ast.LiteralNumber:
		return typ == "number" && sameNumber(l.OriginalString, text)
	}
	return false
}

// sameNumber reports whether the number written as a and the number
// printed as b are one number.
func sameNumber(a, b string) bool {
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err1 == nil && err2 == nil && x == y
}
