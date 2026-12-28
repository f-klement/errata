package dockerbuild

import (
	"fmt"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/f-klement/errata/internal/extract/core"
	ej "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxTemplate is the longest JSON string the kind parses as a template.
// buildx parses each string of a JSON bake file as an HCL template, and
// the parser joins a template's literal parts at a cost that grows with
// the square of their count, which the hcl plugin bounds for a whole file
// before it parses it. A string of a bake file is a tag or an argument, so
// a longer one that holds ${ or %{ is returned as written, not literal.
const maxTemplate = 4096

// jsonFile reads f as a JSON bake file, which buildx reads through HCL's
// JSON syntax: its top object's variable and target objects, each by
// name, and its other keys, each a variable as a top level attribute is.
// The JSON is parsed by the json kind's parser, which refuses a key
// written twice, after the json kind's node limit of maxBytes.
func (d *definition) jsonFile(f wire.File, maxBytes int64) error {
	if err := (core.Source{File: f.Path, Limit: maxBytes}).CheckNodes(f.Data, core.JSONFormat); err != nil {
		return err
	}
	root, err := ej.Parse(f.Data)
	if err != nil {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	r := jsonReader{file: f.Path}
	if root.Shape != core.Mapping {
		return r.at(root).errorf("a JSON bake file is an object")
	}
	for i, key := range root.Keys {
		if err := d.jsonTop(r, key, root.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// jsonTop reads one key of a JSON bake file's top object.
func (d *definition) jsonTop(r jsonReader, key string, v *core.Node) error {
	switch key {
	case "variable", "target":
		if v.Shape != core.Mapping {
			return r.at(v).errorf("%s is an object of blocks by name; the kind does not read another form", key)
		}
		for i, name := range v.Keys {
			if err := d.jsonBlock(r, key, name, v.Vals[i]); err != nil {
				return err
			}
		}
		return nil
	case "group", "function", "//":
		return nil
	}
	d.attr(key, r.node(v), r.at(v))
	return nil
}

// jsonBlock reads the variable or the target name, whose body is v.
func (d *definition) jsonBlock(r jsonReader, kind, name string, v *core.Node) error {
	where := r.at(v)
	if v.Shape != core.Mapping {
		return where.errorf("the %s %s is no object", kind, name)
	}
	if kind == "target" {
		b := &block{attrs: map[string]*node{}, at: where}
		for i, key := range v.Keys {
			if key != "//" {
				b.attrs[key] = r.node(v.Vals[i])
			}
		}
		return d.target(name, b)
	}
	vr := &variable{name: name, defined: where}
	for i, key := range v.Keys {
		switch key {
		case "default":
			vr.def = r.node(v.Vals[i])
		case "type":
			vr.unread = true
		}
	}
	d.variable(vr)
	return nil
}

// jsonReader turns a JSON file's values into nodes.
type jsonReader struct {
	file string
}

// at is where v starts.
func (r jsonReader) at(v *core.Node) at { return at{file: r.file, line: v.Line} }

// node is v as a node: an array a list, an object a map, and a scalar a
// leaf, a string parsed as an HCL template as HCL's JSON syntax parses it.
// An object whose keys the file computes, a key that holds ${ or %{, is a
// map the file computes.
func (r jsonReader) node(v *core.Node) *node {
	n := &node{at: r.at(v)}
	switch v.Shape {
	case core.Sequence:
		n.kind, n.text = list, "[...]"
		for _, item := range v.Items {
			n.items = append(n.items, r.node(item))
		}
	case core.Mapping:
		n.kind, n.text = mapping, "{...}"
		for i, key := range v.Keys {
			if templated(key) {
				return &node{kind: mapping, computed: true, text: "{...}", at: n.at}
			}
			n.keys = append(n.keys, key)
			n.vals = append(n.vals, r.node(v.Vals[i]))
		}
	default:
		n.expr, n.text = r.scalar(v)
	}
	return n
}

// scalar is the expression of a JSON scalar: a string with no ${ or %{ is
// its text, a longer one than maxTemplate the text as written, which no
// expression evaluates, and any other string the template HCL parses it
// as; a number, true, false and null their values.
func (r jsonReader) scalar(v *core.Node) (hclsyntax.Expression, string) {
	switch v.Type {
	case core.TypeNumber:
		num, err := cty.ParseNumberVal(v.Text)
		if err != nil {
			return nil, v.Text
		}
		return &hclsyntax.LiteralValueExpr{Val: num}, v.Text
	case core.TypeBool:
		return &hclsyntax.LiteralValueExpr{Val: cty.BoolVal(v.Text == "true")}, v.Text
	case core.TypeNull:
		return &hclsyntax.LiteralValueExpr{Val: cty.NullVal(cty.DynamicPseudoType)}, v.Text
	default:
	}
	if !templated(v.Text) {
		return &hclsyntax.LiteralValueExpr{Val: cty.StringVal(v.Text)}, v.Text
	}
	if len(v.Text) > maxTemplate {
		return nil, v.Text
	}
	e, diags := hclsyntax.ParseTemplate([]byte(v.Text), r.file, hclv2.InitialPos)
	if diags.HasErrors() {
		return nil, v.Text
	}
	return e, v.Text
}

// templated reports whether s holds the start of an interpolation or a
// directive, without which an HCL template is its own text: an escape,
// $${ or %%{, holds one too.
func templated(s string) bool {
	return strings.Contains(s, "${") || strings.Contains(s, "%{")
}
