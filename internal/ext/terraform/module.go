package terraform

import (
	"fmt"

	hclv2 "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// module is a root module as Terraform loads it from its files: the
// primary files appended in the order of their names, then each override
// file merged into them in that order (Terraform's configs.Module,
// appendFile and mergeFile). It holds only the parts the kind reads.
type module struct {
	versions  []setting // required_version, of every terraform block
	backend   *block
	cloud     *block
	providers map[string]*requirement // required_providers, by local name
	required  *reqBlock               // the primary files' required_providers block
	variables map[string]*variable
	calls     map[string]*call
}

// block is a backend or cloud block: its body, its file, and for a
// backend its type label.
type block struct {
	label   string
	labelAt hclv2.Range
	body    hclv2.Body
	file    wire.File
}

// requirement is one entry of required_providers: its local name, and
// its source and version, or the whole entry when it is the old form, a
// version constraint alone.
type requirement struct {
	name            string
	source, version *setting
}

// variable is a variable block: its name, its default and its type, each
// nil when no file sets it, and where it is declared.
type variable struct {
	name     string
	def, typ *setting
	declared hclv2.Range
	declFile wire.File
}

// call is a module block's source and version.
type call struct {
	source, version *setting
	declared        hclv2.Range
	declFile        wire.File
}

// The schemas of what the kind reads, each partial: a block or an
// argument it does not name is left to Terraform.
var (
	fileSchema = &hclv2.BodySchema{Blocks: []hclv2.BlockHeaderSchema{
		{Type: "terraform"}, {Type: "variable", LabelNames: []string{"name"}}, {Type: "module", LabelNames: []string{"name"}},
	}}
	terraformSchema = &hclv2.BodySchema{
		Attributes: []hclv2.AttributeSchema{{Name: "required_version"}},
		Blocks:     []hclv2.BlockHeaderSchema{{Type: "required_providers"}, {Type: "backend", LabelNames: []string{"type"}}, {Type: "cloud"}},
	}
	variableSchema = &hclv2.BodySchema{Attributes: []hclv2.AttributeSchema{{Name: "default"}, {Name: "type"}}}
	callSchema     = &hclv2.BodySchema{Attributes: []hclv2.AttributeSchema{{Name: "source"}, {Name: "version"}}}
)

// reqBlock is a required_providers block: its entries by local name, and
// where it stands.
type reqBlock struct {
	entries map[string]*requirement
	at      hclv2.Range
	file    wire.File
}

// content is what one file declares, before it is appended or merged.
type content struct {
	versions  []setting
	backends  []block
	clouds    []block
	providers []reqBlock // each required_providers block
	variables []*variable
	calls     []*call
	callNames []string
}

// loadModule is the root module of primary and override, or an error
// naming the first file and line Terraform would refuse it at.
func (r *reader) loadModule(primary, override []wire.File) (*module, error) {
	m := &module{providers: map[string]*requirement{}, variables: map[string]*variable{}, calls: map[string]*call{}}
	for i, f := range append(primary, override...) {
		c, err := r.decode(f)
		if err != nil {
			return nil, err
		}
		if i < len(primary) {
			err = r.appendFile(m, c)
		} else {
			err = r.mergeFile(m, c)
		}
		if err != nil {
			return nil, err
		}
	}
	return m, r.checkDefaults(m)
}

// decode is what f declares.
func (r *reader) decode(f wire.File) (*content, error) {
	body, err := parse(f, r.maxBytes)
	if err != nil {
		return nil, err
	}
	top, _, diags := body.PartialContent(fileSchema)
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	c := &content{}
	for _, b := range top.Blocks {
		switch b.Type {
		case "terraform":
			err = r.decodeTerraform(c, b.Body, f)
		case "variable":
			err = decodeVariable(c, b, f)
		case "module":
			err = decodeCall(c, b, f)
		}
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

// decodeTerraform adds what a terraform block of f declares to c.
func (r *reader) decodeTerraform(c *content, body hclv2.Body, f wire.File) error {
	tb, _, diags := body.PartialContent(terraformSchema)
	if diags.HasErrors() {
		return diagError(f, diags)
	}
	if a, ok := tb.Attributes["required_version"]; ok {
		c.versions = append(c.versions, setting{a.Expr, f})
	}
	for _, b := range tb.Blocks {
		switch b.Type {
		case "backend":
			c.backends = append(c.backends, block{label: b.Labels[0], labelAt: b.LabelRanges[0], body: b.Body, file: f})
		case "cloud":
			c.clouds = append(c.clouds, block{body: b.Body, file: f, labelAt: b.DefRange})
		case "required_providers":
			reqs, err := decodeRequirements(b.Body, f)
			if err != nil {
				return err
			}
			c.providers = append(c.providers, reqBlock{reqs, b.DefRange, f})
		}
	}
	return nil
}

// decodeRequirements is a required_providers block's entries by local
// name. An entry is an object of source and version, or the old form, a
// constraint alone.
func decodeRequirements(body hclv2.Body, f wire.File) (map[string]*requirement, error) {
	attrs, diags := body.JustAttributes()
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	out := map[string]*requirement{}
	for name, a := range attrs {
		req := &requirement{name: name}
		out[name] = req
		pairs, diags := hclv2.ExprMap(a.Expr)
		if diags.HasErrors() {
			req.version = &setting{a.Expr, f}
			continue
		}
		for _, kv := range pairs {
			switch keyName(kv.Key) {
			case "source":
				req.source = &setting{kv.Value, f}
			case "version":
				req.version = &setting{kv.Value, f}
			}
		}
	}
	return out, nil
}

// keyName is an object key's name: a bare name, or a string with no
// interpolation; "" for a key the file computes.
func keyName(e hclv2.Expression) string {
	if kw := hclv2.ExprAsKeyword(e); kw != "" {
		return kw
	}
	if k, ok := e.(*hclsyntax.ObjectConsKeyExpr); ok {
		if k.ForceNonLiteral {
			return ""
		}
		e = k.Wrapped
	}
	if v, ok := constant(e); ok && v.Type() == cty.String {
		return v.AsString()
	}
	return ""
}

// decodeVariable adds a variable block of f to c.
func decodeVariable(c *content, b *hclv2.Block, f wire.File) error {
	vb, _, diags := b.Body.PartialContent(variableSchema)
	if diags.HasErrors() {
		return diagError(f, diags)
	}
	v := &variable{name: b.Labels[0], declared: b.DefRange, declFile: f}
	if a, ok := vb.Attributes["default"]; ok {
		v.def = &setting{a.Expr, f}
	}
	if a, ok := vb.Attributes["type"]; ok {
		v.typ = &setting{a.Expr, f}
	}
	c.variables = append(c.variables, v)
	return nil
}

// decodeCall adds a module block of f to c.
func decodeCall(c *content, b *hclv2.Block, f wire.File) error {
	mb, _, diags := b.Body.PartialContent(callSchema)
	if diags.HasErrors() {
		return diagError(f, diags)
	}
	m := &call{declared: b.DefRange, declFile: f}
	if a, ok := mb.Attributes["source"]; ok {
		m.source = &setting{a.Expr, f}
	}
	if a, ok := mb.Attributes["version"]; ok {
		m.version = &setting{a.Expr, f}
	}
	c.calls = append(c.calls, m)
	c.callNames = append(c.callNames, b.Labels[0])
	return nil
}

// appendFile adds a primary file's content to m, as Terraform's
// appendFile does: required_version is every file's, and a backend, a
// cloud block, a required_providers block, a variable or a module call
// declared twice is refused, and so is a backend beside a cloud block.
func (r *reader) appendFile(m *module, c *content) error {
	m.versions = append(m.versions, c.versions...)
	if err := r.once(&m.backend, c.backends, "a backend"); err != nil {
		return err
	}
	if err := r.once(&m.cloud, c.clouds, "a cloud block"); err != nil {
		return err
	}
	if m.backend != nil && m.cloud != nil {
		return fmt.Errorf("%s:%d: Terraform refuses a backend beside the cloud block at %s:%d", m.backend.file.Path, r.lines.at(m.backend.file, m.backend.labelAt.Start.Byte), m.cloud.file.Path, r.lines.at(m.cloud.file, m.cloud.labelAt.Start.Byte))
	}
	for i := range c.providers {
		rb := &c.providers[i]
		if m.required != nil {
			return r.twice(rb.file, rb.at, "a required_providers block", m.required.file, m.required.at)
		}
		m.required = rb
		copyEntries(m.providers, rb.entries)
	}
	return r.appendDecls(m, c)
}

// once sets *slot to each of blocks in turn, refusing a block when *slot
// holds one already, as what declared twice.
func (r *reader) once(slot **block, blocks []block, what string) error {
	for i := range blocks {
		if old := *slot; old != nil {
			return r.twice(blocks[i].file, blocks[i].labelAt, what, old.file, old.labelAt)
		}
		*slot = &blocks[i]
	}
	return nil
}

// appendDecls adds c's variables and module calls to m, refusing a name
// declared twice.
func (r *reader) appendDecls(m *module, c *content) error {
	for _, v := range c.variables {
		if old, ok := m.variables[v.name]; ok {
			return r.twice(v.declFile, v.declared, "the variable "+v.name, old.declFile, old.declared)
		}
		m.variables[v.name] = v
	}
	for i, mc := range c.calls {
		name := c.callNames[i]
		if old, ok := m.calls[name]; ok {
			return r.twice(mc.declFile, mc.declared, "the module "+name, old.declFile, old.declared)
		}
		m.calls[name] = mc
	}
	return nil
}

// twice is the error of what, declared at at in f after it was declared
// at was in g.
func (r *reader) twice(f wire.File, at hclv2.Range, what string, g wire.File, was hclv2.Range) error {
	return fmt.Errorf("%s:%d: Terraform refuses %s declared twice; it is declared at %s:%d too", f.Path, r.lines.at(f, at.Start.Byte), what, g.Path, r.lines.at(g, was.Start.Byte))
}

// mergeFile merges an override file's content into m, as Terraform's
// mergeFile does: its required_version takes the place of every other, a
// backend takes the place of the backend and of a cloud block and a
// cloud block the place of both, each required_providers entry the place
// of the entry of its local name, and each argument of a variable or a
// module call the place of that argument, which a primary file must
// declare.
func (r *reader) mergeFile(m *module, c *content) error {
	if len(c.versions) > 0 {
		m.versions = c.versions
	}
	if len(c.backends) > 1 || len(c.clouds) > 1 {
		return fmt.Errorf("%s: Terraform refuses an override file with two backends or two cloud blocks", r.contentFile(c))
	}
	if len(c.backends) == 1 {
		m.backend, m.cloud = &c.backends[0], nil
	}
	if len(c.clouds) == 1 {
		m.cloud, m.backend = &c.clouds[0], nil
	}
	for _, rb := range c.providers {
		copyEntries(m.providers, rb.entries)
	}
	return r.mergeDecls(m, c)
}

// mergeDecls merges c's variables and module calls into m's, argument by
// argument, refusing one no primary file declares.
func (r *reader) mergeDecls(m *module, c *content) error {
	for _, v := range c.variables {
		old, ok := m.variables[v.name]
		if !ok {
			return r.noBase(v.declFile, v.declared, "variable", v.name)
		}
		old.def, old.typ = or(v.def, old.def), or(v.typ, old.typ)
	}
	for i, mc := range c.calls {
		old, ok := m.calls[c.callNames[i]]
		if !ok {
			return r.noBase(mc.declFile, mc.declared, "module", c.callNames[i])
		}
		old.source, old.version = or(mc.source, old.source), or(mc.version, old.version)
	}
	return nil
}

// noBase is the error of an override of the block kind name at at in f,
// which no primary file declares.
func (r *reader) noBase(f wire.File, at hclv2.Range, kind, name string) error {
	return fmt.Errorf("%s:%d: Terraform refuses an override of the %s %s, which no primary file declares", f.Path, r.lines.at(f, at.Start.Byte), kind, name)
}

// contentFile names a file of c.
func (r *reader) contentFile(c *content) string {
	if len(c.backends) > 0 {
		return c.backends[0].file.Path
	}
	return c.clouds[0].file.Path
}

// copyEntries sets each entry of from in to, in place of the entry of
// its local name.
func copyEntries(to, from map[string]*requirement) {
	for name, req := range from {
		to[name] = req
	}
}

// or is a when it is set, else b.
func or(a, b *setting) *setting {
	if a != nil {
		return a
	}
	return b
}

// checkDefaults refuses the module, as Terraform does when it loads it,
// when a variable's default is no value Terraform can read without
// variables and functions, or one its type does not take.
func (r *reader) checkDefaults(m *module) error {
	for _, v := range m.variables {
		if v.def == nil {
			continue
		}
		val, diags := v.def.expr.Value(nil)
		if diags.HasErrors() {
			return diagError(v.def.file, diags)
		}
		if _, err := r.convert(v, *v.def, val); err != nil {
			return err
		}
	}
	return nil
}

// convert is val, which st sets for v, converted to v's type, as
// Terraform converts a variable's value; val itself when the type is
// any, left out, or one the kind does not read, which value then marks
// not literal (typed). A value the type does not take is an error naming
// st's line.
func (r *reader) convert(v *variable, st setting, val cty.Value) (cty.Value, error) {
	t, ok := v.primitive()
	if !ok || t == cty.DynamicPseudoType || val.IsNull() || !val.IsWhollyKnown() {
		return val, nil
	}
	out, err := convert.Convert(val, t)
	if err != nil {
		return cty.NilVal, fmt.Errorf("%s:%d: Terraform refuses the value of the variable %s: %w", st.file.Path, r.line(st), v.name, err)
	}
	return out, nil
}

// primitive is v's type when it is string, number, bool or any, or left
// out, which is any; and whether it is one of them.
func (v *variable) primitive() (cty.Type, bool) {
	if v.typ == nil {
		return cty.DynamicPseudoType, true
	}
	switch hclv2.ExprAsKeyword(v.typ.expr) {
	case "string":
		return cty.String, true
	case "number":
		return cty.Number, true
	case "bool":
		return cty.Bool, true
	case "any":
		return cty.DynamicPseudoType, true
	}
	return cty.NilType, false
}
