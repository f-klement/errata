package rego

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// module is one Rego module of a request: the file it came from, where
// in the file for the Rego of a template, the name the parser and the
// compiler know it by, its parse, and the line of the file each byte
// offset of its text is on.
type module struct {
	file, where, name string
	mod               *ast.Module
	lineOf            func(off int) int
}

// kindOf is the kind one ConstraintTemplate defines, in its file.
type kindOf struct {
	file string
	t    template
}

// result is what a read found: its values, or why it found none.
type result struct {
	values []wire.Value
	why    string
}

// read is what the spec selects across files: the modules of the .rego
// files, and of the ConstraintTemplates of the YAML files, are read
// together, since a rule's definitions may span files. A file that does
// not parse, of a kind the plugin does not read, or past the bounds of
// maxBytes is refused, naming it.
func (s spec) read(files []wire.File, maxBytes int64) (result, error) {
	mods, kinds, err := s.load(files, maxBytes)
	if err != nil {
		return result{}, err
	}
	if err := compile(mods, files); err != nil {
		return result{}, err
	}
	var values []wire.Value
	switch {
	case s.key == keyKind:
		values = kindValues(kinds)
	case s.key != "":
		values = s.moduleValues(mods)
	default:
		values = s.ruleValues(mods)
	}
	if len(values) > wire.MaxValues {
		return result{}, fmt.Errorf("%s: the files hold more than %d values, the limit", serve.FilesText(files), wire.MaxValues)
	}
	if len(values) == 0 {
		return result{why: s.why(mods, files)}, nil
	}
	return result{values: values}, nil
}

// testSuffix ends the name of a file of OPA's tests.
const testSuffix = "_test.rego"

// load parses every module the files hold, and the kind of each
// ConstraintTemplate the spec reads. A test file is read only when the
// entry names no other file, as when its file is a test file: a policy's
// values are its own, not the ones its tests mock.
func (s spec) load(files []wire.File, maxBytes int64) ([]*module, []kindOf, error) {
	onlyTests := true
	for _, f := range files {
		onlyTests = onlyTests && strings.HasSuffix(f.Path, testSuffix)
	}
	var mods []*module
	var kinds []kindOf
	b := &budget{left: maxBytes / bytesPerRegoByte, limit: maxBytes / bytesPerRegoByte}
	for _, f := range files {
		switch path.Ext(f.Path) {
		case ".rego":
			m, err := s.regoFile(f, onlyTests, b)
			if err != nil {
				return nil, nil, err
			}
			mods = append(mods, m...)
		case ".yaml", ".yml", ".json":
			m, k, err := s.yamlFile(f, maxBytes, b)
			if err != nil {
				return nil, nil, err
			}
			mods, kinds = append(mods, m...), append(kinds, k...)
		default:
			return nil, nil, fmt.Errorf("%s: is neither a .rego file nor YAML that may hold a ConstraintTemplate (.yaml, .yml, .json)", f.Path)
		}
	}
	return mods, kinds, nil
}

// regoFile is the module of a .rego file, none for a test file the entry
// does not read.
func (s spec) regoFile(f wire.File, onlyTests bool, b *budget) ([]*module, error) {
	if s.template != "" {
		return nil, fmt.Errorf("%s: is a .rego file, and template reads the Rego of a ConstraintTemplate in YAML", f.Path)
	}
	if strings.HasSuffix(f.Path, testSuffix) && !onlyTests {
		return nil, nil
	}
	m, err := b.parse(f.Path, "", string(f.Data), s.syntaxOr(syntaxV1), linesOf(f.Data).line)
	if err != nil {
		return nil, err
	}
	return []*module{m}, nil
}

// yamlFile is the modules of the ConstraintTemplates of a YAML file the
// spec reads, each target's rego and libs in order, and their kinds.
func (s spec) yamlFile(f wire.File, maxBytes int64, b *budget) ([]*module, []kindOf, error) {
	ts, err := templates(f.Path, f.Data, maxBytes)
	if err != nil {
		return nil, nil, err
	}
	var mods []*module
	var kinds []kindOf
	for _, t := range ts {
		if s.template != "" && t.name != s.template {
			continue
		}
		kinds = append(kinds, kindOf{file: f.Path, t: t})
		for _, src := range t.sources {
			m, err := b.parse(f.Path, src.where, src.text, s.syntaxOr(syntaxV0), src.lineOf)
			if err != nil {
				return nil, nil, err
			}
			mods = append(mods, m)
		}
	}
	return mods, kinds, nil
}

// syntaxOr is the syntax the spec sets, or def, the source's own.
func (s spec) syntaxOr(def string) string {
	if s.syntax != "" {
		return s.syntax
	}
	return def
}

// budget is what is left of the Rego a request may parse, of limit.
type budget struct{ left, limit int64 }

// parse is the module text holds, as OPA's parser reads it in syntax. A
// text that does not parse is refused at the line of file of the
// parser's first error, naming where in the file the text is when it is
// a string of a template, and so is a text past what is left of b, one
// that nests past parseDepth, one whose METADATA comments hold a YAML
// alias, and one whose METADATA declares schemas. A text that holds no
// statement does not parse: OPA refuses it as an empty module.
//
// The text is parsed twice. The first parse bounds the parser's
// recursion and leaves the METADATA comments unread, so a deep module
// and an alias are refused before the second, ParseModuleWithOpts, reads
// the annotations as opa does: yaml.v3 copies what an alias names for
// each use, and ParseModuleWithOpts takes no bound of its recursion.
func (b *budget) parse(file, where, text, syntax string, lineOf func(int) int) (*module, error) {
	if b.left -= int64(len(text)); b.left < 0 {
		return nil, fmt.Errorf("%s:%d: %sthe Rego of the files passes %d bytes, the limit, one for every %d bytes of max_bytes; raise max_bytes to read more", file, lineOf(0), whereText(where), b.limit, bytesPerRegoByte)
	}
	version := ast.RegoV1
	if syntax == syntaxV0 {
		version = ast.RegoV0
	}
	name := file
	if where != "" {
		name += " " + where
	}
	_, comments, errs := ast.NewParser().WithFilename(name).WithReader(strings.NewReader(text)).
		WithRegoVersion(version).WithMaxRecursionDepth(parseDepth).Parse()
	if len(errs) > 0 {
		return nil, parseError(file, where, errs, lineOf)
	}
	if c := aliasedMetadata(comments); c != nil {
		return nil, fmt.Errorf("%s:%d: %sthe METADATA block holds a YAML alias, which the plugin refuses: OPA's parser copies what an alias names for each use, so a block of a few KiB can take GiB", file, lineOf(offsetOf(c.Location)), whereText(where))
	}
	m, err := ast.ParseModuleWithOpts(name, text, ast.ParserOptions{RegoVersion: version, ProcessAnnotation: true})
	if err != nil {
		return nil, parseError(file, where, err, lineOf)
	}
	if at := schemaBlock(m); at != nil {
		return nil, fmt.Errorf("%s:%d: %sthe METADATA block declares schemas, which the plugin refuses: errata does not type check against annotation schemas, as opa check and opa eval do", file, lineOf(offsetOf(at)), whereText(where))
	}
	return &module{file: file, where: where, name: name, mod: m, lineOf: lineOf}, nil
}

// schemaBlock is where the first METADATA block of m that declares
// schemas starts, or nil for none. A schema of any kind counts: a
// definition inline, a $ref or a $schema in one, or a path under schema.
// opa check and opa eval type check the rules against such a schema,
// resolving a $ref over HTTP or from a file, and the plugin compiles
// without them (compile.go), so it would read a rule opa refuses. A
// refusal is the reading that never differs from opa's.
func schemaBlock(m *ast.Module) *ast.Location {
	for _, a := range m.Annotations {
		if len(a.Schemas) > 0 {
			return a.Location
		}
	}
	return nil
}

// whereText is where as the start of a message, or "" for a .rego file.
func whereText(where string) string {
	if where == "" {
		return ""
	}
	return where + ": "
}

// parseError is err, the parser's, at the line of file of its first error.
func parseError(file, where string, err error, lineOf func(int) int) error {
	var errs ast.Errors
	var one *ast.Error
	switch {
	case errors.As(err, &errs):
	case errors.As(err, &one):
		errs = ast.Errors{one}
	}
	if len(errs) == 0 {
		return fmt.Errorf("%s:%d: %s%w", file, lineOf(0), whereText(where), err)
	}
	first := errs[0]
	msg := first.Message
	if len(errs) > 1 {
		msg += fmt.Sprintf(" (the first of %d errors)", len(errs))
	}
	return fmt.Errorf("%s:%d: %s%s", file, lineOf(offsetOf(first.Location)), whereText(where), msg)
}

// kindValues are the kinds the templates define, each at its line, none
// for a template that names no kind.
func kindValues(kinds []kindOf) []wire.Value {
	var out []wire.Value
	for _, k := range kinds {
		if k.t.kindLine == 0 {
			continue
		}
		text, key := k.t.kind, keyKind
		out = append(out, wire.Value{Text: &text, File: k.file, Line: k.t.kindLine, Key: &key})
	}
	return out
}

// moduleValues are the packages or the imports of the modules, of those
// that define the rule when the spec names one.
func (s spec) moduleValues(mods []*module) []wire.Value {
	var out []wire.Value
	for _, m := range mods {
		if s.rule != nil && !s.defines(m) {
			continue
		}
		if s.key == keyPackage {
			text, key := packageOf(m.mod), keyPackage
			out = append(out, wire.Value{Text: &text, File: m.file, Line: m.lineOf(offsetOf(m.mod.Package.Location)), Key: &key})
			continue
		}
		for _, imp := range m.mod.Imports {
			text, key := imp.Path.String(), "import"
			if imp.Alias != "" {
				key = string(imp.Alias)
			}
			out = append(out, wire.Value{Text: &text, File: m.file, Line: m.lineOf(offsetOf(imp.Location)), Key: &key})
		}
	}
	return out
}

// defines reports whether a rule of m relates to the rule the spec names.
func (s spec) defines(m *module) bool {
	for _, r := range m.mod.Rules {
		if relate(r, s.rule) != unrelated {
			return true
		}
	}
	return false
}

// rule is the definitions of the rule named in one package, its defaults
// apart, each with the module it is in.
type rule struct {
	pkg      string
	defaults []defined
	others   []defined
}

// defined is one definition and its module.
type defined struct {
	m   *module
	def definition
}

// ruleValues are the values of the rule the spec names, package by
// package in the order the files first define it.
func (s spec) ruleValues(mods []*module) []wire.Value {
	var out []wire.Value
	for _, r := range s.rules(mods) {
		out = append(out, s.valuesOfRule(r)...)
	}
	return out
}

// rules gathers the definitions of the rule named, by package.
func (s spec) rules(mods []*module) []*rule {
	var out []*rule
	byPkg := map[string]*rule{}
	key := s.ruleText()
	for _, m := range mods {
		for _, r := range m.mod.Rules {
			rel := relate(r, s.rule)
			if rel == unrelated {
				continue
			}
			pkg := packageOf(m.mod)
			g := byPkg[pkg]
			if g == nil {
				g = &rule{pkg: pkg}
				byPkg[pkg] = g
				out = append(out, g)
			}
			d := defined{m: m, def: define(m, r, rel, key)}
			if r.Default && rel == exact {
				g.defaults = append(g.defaults, d)
			} else {
				g.others = append(g.others, d)
			}
		}
	}
	return out
}

// valuesOfRule are the values of one package's rule: its default's when
// the spec asks for the default, or when no other definition gives it a
// value; otherwise its definitions', literal only when every one of them
// is and together they give the rule one value.
func (s spec) valuesOfRule(r *rule) []wire.Value {
	defs, defaults := r.others, s.dflt || len(r.others) == 0
	if defaults {
		defs = r.defaults
	}
	// OPA refuses a rule with two defaults.
	lit := consistent(definitions(defs)) && allLiteral(defs) && (!defaults || len(defs) <= 1)
	var out []wire.Value
	for _, d := range defs {
		out = append(out, valuesOf(d.m.file, d.def.items, lit)...)
	}
	return out
}

// allLiteral reports whether every item of every definition is literal.
func allLiteral(ds []defined) bool {
	for _, d := range ds {
		for _, it := range d.def.items {
			if !it.literal {
				return false
			}
		}
	}
	return true
}

// definitions are the definitions of ds.
func definitions(ds []defined) []definition {
	out := make([]definition, len(ds))
	for i, d := range ds {
		out[i] = d.def
	}
	return out
}

// why is the reason the read found no value: the rule is there and holds
// no element, or nothing matches.
func (s spec) why(mods []*module, files []wire.File) string {
	if s.rule != nil && s.key == "" {
		for _, r := range s.rules(mods) {
			if len(r.others) > 0 && !s.dflt || len(r.defaults) > 0 {
				return "the rule " + s.ruleText() + " of package " + r.pkg + " in " + serve.FilesText(files) + " holds no element"
			}
		}
	}
	return s.nothing(files)
}
