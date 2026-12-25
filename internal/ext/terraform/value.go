package terraform

import (
	"fmt"
	"slices"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hcljson "github.com/hashicorp/hcl/v2/json"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// setting is an expression and the file that writes it.
type setting struct {
	expr hclv2.Expression
	file wire.File
}

// lines counts the lines of the files of one read, each file's starts
// made once, so a lock file of many hashes costs one pass.
type lines map[string][]int

// at is the line, counted from 1 as errata counts lines, that holds byte
// off of f.
func (l lines) at(f wire.File, off int) int {
	starts, ok := l[f.Path]
	if !ok {
		starts = lineend.Starts(f.Data)
		l[f.Path] = starts
	}
	n, _ := slices.BinarySearch(starts, min(max(off, 0), len(f.Data))+1)
	return n
}

// constant is e's value and whether e is a literal: in the native syntax
// a number, a string with no interpolation or directive, true, false,
// null, or a minus sign before a number, as the hcl kind reads a literal;
// in JSON a number, a string with no ${ or %{, true, false, null, an
// array or an object. Anything else, a reference, a function call or an
// interpolation, is not, and is never evaluated.
func constant(e hclv2.Expression) (cty.Value, bool) {
	if !literalShape(e) {
		return cty.NilVal, false
	}
	v, diags := e.Value(nil)
	if diags.HasErrors() || !v.IsWhollyKnown() {
		return cty.NilVal, false
	}
	if hcljson.IsJSONExpression(e) && v.Type() == cty.String && interpolates(v.AsString()) {
		return cty.NilVal, false
	}
	return v, true
}

// literalShape reports whether e is written as a literal (constant).
func literalShape(e hclv2.Expression) bool {
	switch x := e.(type) {
	case *hclsyntax.LiteralValueExpr:
		return true
	case *hclsyntax.TemplateExpr:
		return !slices.ContainsFunc(x.Parts, func(p hclsyntax.Expression) bool {
			lit, ok := p.(*hclsyntax.LiteralValueExpr)
			return !ok || lit.Val.Type() != cty.String
		})
	case *hclsyntax.UnaryOpExpr:
		n, ok := x.Val.(*hclsyntax.LiteralValueExpr)
		return ok && x.Op == hclsyntax.OpNegate && n.Val.Type() == cty.Number
	}
	return hcljson.IsJSONExpression(e)
}

// interpolates reports whether s holds a ${ or a %{, which Terraform may
// read as a template in a JSON file.
func interpolates(s string) bool {
	return strings.Contains(s, "${") || strings.Contains(s, "%{")
}

// compound is what e is when it writes a list or an object, or v, its
// value, is one; "" otherwise.
func compound(e hclv2.Expression, v cty.Value) string {
	switch e.(type) {
	case *hclsyntax.TupleConsExpr:
		return "a list"
	case *hclsyntax.ObjectConsExpr:
		return "an object"
	}
	if v == cty.NilVal || v.IsNull() || v.Type().IsPrimitiveType() {
		return ""
	}
	if v.Type().IsObjectType() || v.Type().IsMapType() {
		return "an object"
	}
	return "a list"
}

// text is v, a known value of a primitive type, as Terraform writes it
// into a string: a number in its shortest decimal form, so 1.50 is 1.5
// and 1e3 is 1000, and true or false.
func text(v cty.Value) string {
	s, err := convert.Convert(v, cty.String)
	if err != nil {
		return v.GoString()
	}
	return s.AsString()
}

// written is e as its file writes it.
func (st setting) written() string {
	r := st.expr.Range()
	return string(st.file.Data[r.Start.Byte:r.End.Byte])
}

// value is st as a value under key: its text as Terraform reads it when
// it is a literal that is not null, else its text as written, not
// literal. A list or an object is an error, since it holds no value to
// compare.
func (r *reader) value(st setting, key string, what string) (wire.Value, error) {
	v, ok := constant(st.expr)
	if c := compound(st.expr, v); c != "" {
		return wire.Value{}, fmt.Errorf("%s:%d: %s is %s, which is no value to compare", st.file.Path, r.line(st), what, c)
	}
	if !ok || v.IsNull() {
		return r.make(st, key, st.written(), false), nil
	}
	return r.make(st, key, text(v), true), nil
}

// make is a value of text under key at st's line.
func (r *reader) make(st setting, key, text string, literal bool) wire.Value {
	return r.at(st.file, st.expr.Range().Start.Byte, key, text, literal)
}

// at is a value of text under key at the line of byte off of f.
func (r *reader) at(f wire.File, off int, key, text string, literal bool) wire.Value {
	return wire.Value{Text: &text, File: f.Path, Line: r.lines.at(f, off), NotLiteral: !literal, Key: &key}
}

// line is the line st's expression starts on.
func (r *reader) line(st setting) int { return r.lines.at(st.file, st.expr.Range().Start.Byte) }
