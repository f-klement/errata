package cue

import (
	"bytes"
	"slices"

	gocue "cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/token"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// placer places values in the files the request sent, counting lines as
// errata counts them, with each file's line starts read once.
type placer struct {
	ctx    *gocue.Context
	files  *sent.Files
	starts map[string][]int
}

// newPlacer is the placer of the request x, building literals in ctx.
func newPlacer(ctx *gocue.Context, x *sent.Files) *placer {
	return &placer{ctx: ctx, files: x, starts: map[string][]int{}}
}

// at is the file and line of pos, when pos stands in a file the request
// sent.
func (p *placer) at(pos token.Pos) (wire.File, int, bool) {
	if !pos.IsValid() {
		return wire.File{}, 0, false
	}
	f, ok := p.files.File(pos.Filename())
	if !ok {
		return wire.File{}, 0, false
	}
	starts, ok := p.starts[pos.Filename()]
	if !ok {
		starts = lineend.Starts(f.Data)
		p.starts[pos.Filename()] = starts
	}
	off := max(0, min(pos.Offset(), len(f.Data)))
	n, found := slices.BinarySearch(starts, off)
	if found {
		n++
	}
	return f, n, true
}

// place is the file and line of the value v, whose exported JSON is text,
// reached by the values on the way to it, the root first, and whether that
// is the literal that writes it: the literal's own line when CUE's sources
// of v name a literal of the same value, otherwise the line CUE gives the
// value, or the nearest value above it that it gives one in a sent file,
// or the entry's first line.
func (p *placer) place(entry wire.File, v gocue.Value, way []gocue.Value, text []byte) (wire.File, int, bool) {
	d, isDefault := v.Default()
	for _, src := range []ast.Node{d.Source(), v.Source()} {
		if lit := literal(src, isDefault); lit != nil && p.writes(lit, text) {
			if f, line, ok := p.at(lit.Pos()); ok {
				return f, line, true
			}
		}
	}
	for i := len(way) - 1; i >= 0; i-- {
		if f, line, ok := p.at(way[i].Pos()); ok {
			return f, line, false
		}
	}
	return entry, 1, false
}

// literal is the literal the source src of a value writes it with, or
// nil: src itself, or the value of a field that is a literal, in
// parentheses, one of the conjuncts of an & that is the only literal
// among them, or, when the value is its default (isDefault), the one
// default of a disjunction that is marked with *.
func literal(src ast.Node, isDefault bool) *ast.BasicLit {
	switch n := src.(type) {
	case *ast.BasicLit:
		return n
	case *ast.Field:
		return literal(n.Value, isDefault)
	case *ast.ParenExpr:
		return literal(n.X, isDefault)
	case *ast.BinaryExpr:
		return only(operands(n, isDefault), isDefault)
	}
	return nil
}

// operands are the expressions of n one of which may write its value: the
// conjuncts of an &, or, when the value is its default, the operands of a
// | marked with *.
func operands(n *ast.BinaryExpr, isDefault bool) []ast.Expr {
	switch {
	case n.Op == token.AND:
		return conjuncts(n, token.AND)
	case n.Op != token.OR || !isDefault:
		return nil
	}
	var ops []ast.Expr
	for _, x := range conjuncts(n, token.OR) {
		if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.MUL {
			ops = append(ops, u.X)
		}
	}
	return ops
}

// only is the literal of ops when exactly one of them is a literal.
func only(ops []ast.Expr, isDefault bool) *ast.BasicLit {
	var hit *ast.BasicLit
	for _, x := range ops {
		if lit := literal(x, isDefault); lit != nil {
			if hit != nil {
				return nil
			}
			hit = lit
		}
	}
	return hit
}

// conjuncts are the operands of the chain of op that n is, flattened.
func conjuncts(n *ast.BinaryExpr, op token.Token) []ast.Expr {
	var out []ast.Expr
	for _, x := range []ast.Expr{n.X, n.Y} {
		if b, ok := x.(*ast.BinaryExpr); ok && b.Op == op {
			out = append(out, conjuncts(b, op)...)
		} else {
			out = append(out, x)
		}
	}
	return out
}

// writes reports whether the literal lit, evaluated alone, exports as
// text, the value's JSON.
func (p *placer) writes(lit *ast.BasicLit, text []byte) bool {
	out, err := p.ctx.BuildExpr(lit).MarshalJSON()
	return err == nil && bytes.Equal(out, text)
}
