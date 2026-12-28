package dockerbuild

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/f-klement/errata/internal/ext/hcl"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A bake definition is the files of an entry read together, in the order
// the request sends them, as docker buildx bake -f reads each file it is
// given: buildx merges them into one body, so a variable one file declares
// is used in another and a target two files define is the two merged.

// node is one value as a bake file writes it, before it is evaluated: a
// list, a map or a leaf, an expression whose value is one scalar or, as a
// variable's name, any value the variable holds.
type node struct {
	kind  nodeKind
	items []*node
	keys  []string
	vals  []*node
	expr  hclsyntax.Expression // a leaf's
	at
	// computed marks a map whose keys the file computes, and text is the
	// map as the file writes it.
	computed bool
	text     string
}

// nodeKind is what a node is.
type nodeKind int

const (
	leaf nodeKind = iota
	list
	mapping
)

// at is where something is written: its file and the line it starts on,
// as errata counts lines.
type at struct {
	file string
	line int
}

// definition is a bake definition: its variables and top level attributes
// by name, each of the latter in place of a variable of its name, as buildx
// takes an attribute first; the names a variable block declares; and its
// targets, each with the blocks that define it in order.
type definition struct {
	vars    map[string]*variable
	order   []string // variables' names in the order first written
	blocks  map[string]bool
	targets map[string][]*block
	names   []string // targets' names in the order first written
}

// overrides are the environment variables that replace the value of the
// variable name when docker buildx bake runs (hclparser's resolveValue and
// valueHasOverride): for a name a variable block declares, the name, and
// the name with _JSON appended unless a variable block declares that too.
// The environment replaces a top level attribute only where a variable
// block of its name is declared as well, so a bare attribute has none.
func (d *definition) overrides(name string) []string {
	switch {
	case !d.blocks[name]:
		return nil
	case d.blocks[name+"_JSON"]:
		return []string{name}
	}
	return []string{name, name + "_JSON"}
}

// variable is a variable block, or a top level attribute, which bake
// reads as a variable whose default is its value: its default, nil for
// none, and the type its type attribute names.
type variable struct {
	name    string
	def     *node
	typ     cty.Type
	typed   bool // a type other than any's absence is written: bake converts the default to typ
	unread  bool // a type is written that the plugin does not read, a JSON file's
	attr    bool // a top level attribute
	defined at
}

// block is one target block: its attributes by name, the type of the
// first block it holds, "" for none, and where it starts.
type block struct {
	attrs map[string]*node
	inner string
	at
}

// targetName is a target's name as bake takes it.
var targetName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// builtins are the variables bake sets itself, which a file cannot declare
// and whose values depend on where bake runs.
var builtins = map[string]bool{"BAKE_CMD_CONTEXT": true, "BAKE_LOCAL_PLATFORM": true}

// load reads files into one definition, each as bake reads it: JSON when
// its name ends .json, HCL when it ends .hcl, and otherwise HCL, then JSON
// when it is no HCL. A file of neither, one that declares what bake
// refuses, and one past a bound of maxBytes, is an error naming it.
func load(files []wire.File, maxBytes int64) (*definition, error) {
	d := &definition{vars: map[string]*variable{}, blocks: map[string]bool{}, targets: map[string][]*block{}}
	for _, f := range files {
		if err := d.file(f, maxBytes); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// file reads f into d.
func (d *definition) file(f wire.File, maxBytes int64) error {
	switch {
	case strings.HasSuffix(f.Path, ".json"):
		return d.jsonFile(f, maxBytes)
	case strings.HasSuffix(f.Path, ".hcl"):
		return d.hclFile(f, maxBytes)
	}
	body, err := hcl.Parse(f, maxBytes)
	if err != nil {
		if jerr := d.jsonFile(f, maxBytes); jerr == nil {
			return nil
		}
		return err
	}
	return d.hclBody(f, body)
}

// hclFile reads f as HCL, through the hcl plugin's bounded parse.
func (d *definition) hclFile(f wire.File, maxBytes int64) error {
	body, err := hcl.Parse(f, maxBytes)
	if err != nil {
		return err
	}
	return d.hclBody(f, body)
}

// hclBody reads the top of an HCL file, in the file's order: its
// attributes, each a variable, and its blocks.
func (d *definition) hclBody(f wire.File, body *hclsyntax.Body) error {
	r := hclReader{f: f, starts: lineend.Starts(f.Data)}
	tops := make([]hclsyntax.Node, 0, len(body.Attributes)+len(body.Blocks))
	for _, a := range body.Attributes {
		tops = append(tops, a)
	}
	for _, b := range body.Blocks {
		tops = append(tops, b)
	}
	slices.SortFunc(tops, func(x, y hclsyntax.Node) int { return x.Range().Start.Byte - y.Range().Start.Byte })
	for _, top := range tops {
		var err error
		switch top := top.(type) {
		case *hclsyntax.Attribute:
			d.attr(top.Name, r.node(top.Expr), r.at(top.NameRange.Start.Byte))
		case *hclsyntax.Block:
			err = d.hclBlock(r, top)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// hclBlock reads one top block of an HCL file: a variable, a target, or a
// group or function, which hold nothing the kind reads.
func (d *definition) hclBlock(r hclReader, b *hclsyntax.Block) error {
	where := r.at(b.TypeRange.Start.Byte)
	if len(b.Labels) != 1 {
		return where.errorf("a %s block takes one label, and bake refuses this one", b.Type)
	}
	name := b.Labels[0]
	switch b.Type {
	case "variable":
		return d.hclVariable(r, name, where, b)
	case "target":
		return d.target(name, r.block(b))
	case "group", "function":
		return nil
	}
	return where.errorf("a %s block is none bake reads; it reads variable, target, group and function", b.Type)
}

// hclVariable reads the variable block b, name at where: its default and
// its type.
func (d *definition) hclVariable(r hclReader, name string, where at, b *hclsyntax.Block) error {
	v := &variable{name: name, defined: where}
	for _, a := range b.Body.Attributes {
		switch a.Name {
		case "default":
			v.def = r.node(a.Expr)
		case "type":
			if err := v.typeOf(r, a.Expr); err != nil {
				return err
			}
		}
	}
	d.variable(v)
	return nil
}

// attr adds a top level attribute, which bake reads as a variable. One a
// later file sets again replaces it, as buildx's merge of the files keeps
// the last (hclparser's mergedBodies.JustAttributes), and drops the error
// HCL would give for it (removeAttributesDiags).
func (d *definition) attr(name string, n *node, where at) {
	d.variable(&variable{name: name, def: n, attr: true, defined: where})
}

// variable adds v, unless a top level attribute of its name is set: bake
// takes the attribute. A later variable block of a name replaces an
// earlier one, as buildx keeps the last it decodes.
func (d *definition) variable(v *variable) {
	if !v.attr {
		d.blocks[v.name] = true
	}
	old, ok := d.vars[v.name]
	if ok && old.attr && !v.attr {
		return
	}
	if !ok {
		d.order = append(d.order, v.name)
	}
	d.vars[v.name] = v
}

// target adds a block of the target name, after checking it as bake
// checks it: a name bake takes and attributes it knows. A target with a
// matrix is one target for each of its values, named as the file computes,
// which the plugin does not expand, so it is refused.
func (d *definition) target(name string, b *block) error {
	if !targetName.MatchString(name) {
		return b.errorf("the target %s has a name bake refuses; it takes letters, digits, _ and -", strconv.Quote(name))
	}
	if b.inner != "" {
		return b.errorf("the target %s holds a %s block, which bake refuses", name, b.inner)
	}
	for attr := range b.attrs {
		if !slices.Contains(bakeAttrs, attr) {
			return b.errorf("the target %s sets %s, an attribute bake does not know", name, attr)
		}
	}
	if _, ok := b.attrs["matrix"]; ok {
		return b.errorf("the target %s has a matrix, which makes a target of each of its values; the kind does not expand a matrix", name)
	}
	if _, ok := d.targets[name]; !ok {
		d.names = append(d.names, name)
	}
	d.targets[name] = append(d.targets[name], b)
	return nil
}

// bakeAttrs are the attributes of a target bake 0.39 knows (bake.Target's
// hcl tags), matrix and name among them.
var bakeAttrs = []string{"description", "inherits", "annotations", "attest", "context", "contexts", "dockerfile",
	"dockerfile-inline", "args", "labels", "tags", "cache-from", "cache-to", "target", "secret", "ssh", "platforms",
	"output", "pull", "no-cache", "network", "no-cache-filter", "shm-size", "ulimits", "resources", "call",
	"entitlements", "extra-hosts", "policy", "matrix", "name"}

// typeOf sets v's type from the type constraint e, as bake reads it
// (hclparser's typeConstraint): a constraint typeexpr refuses is refused,
// unless e is null, which is no type; any is a type, under which the
// default is kept as written.
func (v *variable) typeOf(r hclReader, e hclsyntax.Expression) error {
	t, diags := typeexpr.TypeConstraint(e)
	if diags.HasErrors() {
		if val, err := e.Value(nil); err == nil && val.IsNull() {
			return nil
		}
		return r.at(e.Range().Start.Byte).errorf("the variable %s has the type %s, which bake refuses: %s", v.name, r.text(e), diags[0].Summary)
	}
	v.typ, v.typed = t, !t.Equals(cty.DynamicPseudoType) || hclv2.ExprAsKeyword(e) == "any"
	return nil
}

// hclReader turns an HCL file's expressions into nodes.
type hclReader struct {
	f      wire.File
	starts []int
}

// at is where byte off of the file is.
func (r hclReader) at(off int) at {
	n, _ := slices.BinarySearch(r.starts, min(off, len(r.f.Data))+1)
	return at{file: r.f.Path, line: n}
}

// block is b's attributes as nodes, and the type of the first block it
// holds, which bake refuses in a target.
func (r hclReader) block(b *hclsyntax.Block) *block {
	out := &block{attrs: map[string]*node{}, at: r.at(b.TypeRange.Start.Byte)}
	for _, a := range b.Body.Attributes {
		out.attrs[a.Name] = r.node(a.Expr)
	}
	if len(b.Body.Blocks) > 0 {
		out.inner = b.Body.Blocks[0].Type
	}
	return out
}

// node is e as a node: a list for a tuple, a map for an object, and a leaf
// for any other expression. A key an object writes twice takes the later
// value, as HCL's evaluation of the object takes it; an object with a key
// the file computes is a map the file computes.
func (r hclReader) node(e hclsyntax.Expression) *node {
	n := &node{at: r.at(e.Range().Start.Byte), text: r.text(e)}
	switch e := e.(type) {
	case *hclsyntax.TupleConsExpr:
		n.kind = list
		for _, item := range e.Exprs {
			n.items = append(n.items, r.node(item))
		}
	case *hclsyntax.ObjectConsExpr:
		n.kind = mapping
		for _, item := range e.Items {
			key, ok := r.key(item.KeyExpr)
			if !ok {
				return &node{kind: mapping, computed: true, text: r.text(e), at: n.at}
			}
			if i := slices.Index(n.keys, key); i >= 0 {
				n.vals[i] = r.node(item.ValueExpr)
				continue
			}
			n.keys = append(n.keys, key)
			n.vals = append(n.vals, r.node(item.ValueExpr))
		}
	default:
		n.expr = e
	}
	return n
}

// key is the text of an object's key and whether it is one the file
// writes: a bare name or a string with no interpolation.
func (r hclReader) key(e hclsyntax.Expression) (string, bool) {
	k, ok := e.(*hclsyntax.ObjectConsKeyExpr)
	if !ok || k.ForceNonLiteral {
		return "", false
	}
	if kw := hclv2.ExprAsKeyword(k.Wrapped); kw != "" {
		return kw, true
	}
	t, ok := k.Wrapped.(*hclsyntax.TemplateExpr)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, p := range t.Parts {
		lit, ok := p.(*hclsyntax.LiteralValueExpr)
		if !ok || !lit.Val.Type().Equals(cty.String) {
			return "", false
		}
		b.WriteString(lit.Val.AsString())
	}
	return b.String(), true
}

// text is e as the file writes it.
func (r hclReader) text(e hclsyntax.Expression) string {
	rg := e.Range()
	return string(r.f.Data[rg.Start.Byte:rg.End.Byte])
}

// errorf is an error at a, naming its file and line.
func (a at) errorf(format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", a.file, a.line, fmt.Sprintf(format, args...))
}
