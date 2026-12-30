package pyframework

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/ext/dotenv"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// settingsConfig is what a pydantic settings class's model_config, merged
// down its bases, says of where a field's value comes from: the prefix of
// its variable, the env files read before the default, whether names match
// in their case, whether the prefix also goes before an alias, and whether
// a field's own name is read beside its alias.
type settingsConfig struct {
	prefix        string
	envFiles      []string
	caseSensitive bool
	prefixAlias   bool
	byName        bool
	secretsDir    bool
	// extraAllowed is whether model_config's extra lets an env file hold a
	// key no field reads; pydantic-settings' default, forbid, refuses one.
	extraAllowed bool
	// filtering is model_config's dotenv_filtering, "" when unset.
	filtering string
}

// configKeys are the keys of model_config that decide where a value comes
// from, which the reader must read as literal data to read the value.
var configKeys = []string{"env_prefix", "env_file", "case_sensitive", "env_prefix_target", "validate_by_name", "populate_by_name", "secrets_dir", "extra", "dotenv_filtering"}

// pydantic is the value a pydantic settings class takes for the field the
// setting names, from the class the spec names in the module at p: the
// field's default, under the variable pydantic-settings reads first, and
// the env files it reads before the default, each of which the entry
// sends or names as a source it does not read.
func (s spec) pydantic(r *resolver, p string) ([]wire.Value, string, error) {
	ns, err := r.namespace(p)
	if err != nil {
		return nil, "", err
	}
	c, err := classNamed(ns, s.class)
	if err != nil {
		return nil, "", err
	}
	order, rooted, err := r.order(c, pydanticRoots)
	if err != nil {
		return nil, "", err
	}
	if !rooted {
		return nil, "", c.b.mod.lineError(c.b.mod.classes[c.name].line, "%s does not inherit from BaseSettings, so pydantic-settings does not read it", s.class)
	}
	cfg, err := configOf(order)
	if err != nil {
		return nil, "", err
	}
	field, err := fieldOf(order, s.name)
	if err != nil {
		return nil, "", err
	}
	if err := r.extraKeys(order, cfg); err != nil {
		return nil, "", err
	}
	st, err := field.setting(s.name, cfg, r)
	if err != nil {
		return nil, "", err
	}
	vs, err := field.values(st, s.parsed, r.limit)
	return vs, "", err
}

// values are the values the field takes as st says: for a field with no
// default, one that is not literal, which holds while the environment
// sets one of its variables, and pydantic refuses the settings otherwise.
func (f field) values(st setting, p core.Path, limit int64) ([]wire.Value, error) {
	if st.b.node != nil {
		return st.values(p, limit)
	}
	cond := "while the environment sets " + strings.Join(st.env, " or ")
	text := st.env[0]
	return []wire.Value{{Text: &text, File: f.at.mod.path, Line: f.line, NotLiteral: true, Condition: &cond}}, nil
}

// configOf is the model_config of the classes of order merged as pydantic
// merges it, each class's keys over its bases': from model_config, as
// SettingsConfigDict(...), ConfigDict(...), dict(...) or a dict literal, or
// from an inner class Config. A key that decides where a value comes from
// and is not literal is an error.
func configOf(order []classRef) (settingsConfig, error) {
	merged := map[string]binding{}
	for _, c := range slices.Backward(order) {
		if err := c.mergeConfig(merged); err != nil {
			return settingsConfig{}, err
		}
	}
	cfg := settingsConfig{}
	for _, k := range configKeys {
		at, ok := merged[k]
		if !ok {
			continue
		}
		if at.node.NotLiteral || hasCall(at, at.node) {
			return settingsConfig{}, at.mod.lineError(at.node.Line, "model_config's %s is not literal, so errata cannot tell where the fields' values come from", k)
		}
		if err := cfg.set(k, at.node, at.mod); err != nil {
			return settingsConfig{}, err
		}
	}
	return cfg, nil
}

// mergeConfig sets into merged the keys of the class's own config, its
// model_config or, without one, its inner class Config.
func (c classRef) mergeConfig(merged map[string]binding) error {
	b, ok := c.members.Field["model_config"], true
	if b == nil {
		b, ok = c.members.Field["Config"], false
	}
	if b == nil {
		return nil
	}
	if call, isCall := c.b.tree.Called(b); isCall && ok && !slices.Contains([]string{"SettingsConfigDict", "ConfigDict", "dict"}, lastPart(call.Callee)) {
		return c.b.mod.lineError(b.Line, "model_config is %s, which errata does not read as a settings config", call.Text)
	}
	if b.NotLiteral || b.Shape != core.Mapping {
		return c.b.mod.lineError(b.Line, "model_config of %s is not literal data, so errata cannot tell where its fields' values come from", c.name)
	}
	for i, k := range b.Keys {
		merged[k] = binding{node: b.Vals[i], mod: c.b.mod, tree: c.b.tree}
	}
	return nil
}

// hasCall reports whether n, a node of b's parse, is or holds a call.
func hasCall(b binding, n *core.Node) bool {
	if _, ok := b.tree.Called(n); ok {
		return true
	}
	return slices.ContainsFunc(n.Vals, func(v *core.Node) bool { return hasCall(b, v) }) ||
		slices.ContainsFunc(n.Items, func(v *core.Node) bool { return hasCall(b, v) })
}

// set reads key k of model_config, n, into cfg.
func (cfg *settingsConfig) set(k string, n *core.Node, m *module) error {
	return configSetters[k](cfg, n, m)
}

// configSetters read each of configKeys into a settingsConfig.
var configSetters = map[string]func(cfg *settingsConfig, n *core.Node, m *module) error{
	"env_prefix": func(cfg *settingsConfig, n *core.Node, m *module) error {
		if n.Type != core.TypeString {
			return m.lineError(n.Line, "env_prefix is not a string")
		}
		cfg.prefix = n.Text
		return nil
	},
	"env_file": func(cfg *settingsConfig, n *core.Node, m *module) error {
		files, err := envFiles(n, m)
		cfg.envFiles = files
		return err
	},
	"case_sensitive": func(cfg *settingsConfig, n *core.Node, _ *module) error {
		cfg.caseSensitive = n.Text == "True"
		return nil
	},
	"env_prefix_target": func(cfg *settingsConfig, n *core.Node, _ *module) error {
		cfg.prefixAlias = n.Text == "alias" || n.Text == "all"
		return nil
	},
	"validate_by_name": byName,
	"populate_by_name": byName,
	"secrets_dir": func(cfg *settingsConfig, n *core.Node, _ *module) error {
		cfg.secretsDir = n.Type != core.TypeNull
		return nil
	},
	"extra": func(cfg *settingsConfig, n *core.Node, _ *module) error {
		cfg.extraAllowed = n.Text == "ignore" || n.Text == "allow"
		return nil
	},
	"dotenv_filtering": func(cfg *settingsConfig, n *core.Node, m *module) error {
		if n.Type != core.TypeNull && n.Text != "only_existing" {
			return m.lineError(n.Line, "dotenv_filtering is %s, which errata does not read; only_existing reads only the fields' variables", n.Text)
		}
		cfg.filtering = n.Text
		return nil
	},
}

// byName reads validate_by_name or populate_by_name, either of which,
// True, reads a field by its name beside its alias.
func byName(cfg *settingsConfig, n *core.Node, _ *module) error {
	cfg.byName = cfg.byName || n.Text == "True"
	return nil
}

// envFiles are the files env_file names: one string, a list or tuple of
// them, or None.
func envFiles(n *core.Node, m *module) ([]string, error) {
	if scalarOf(n, core.TypeNull) {
		return nil, nil
	}
	if scalarOf(n, core.TypeString) {
		return []string{n.Text}, nil
	}
	if n.Shape != core.Sequence {
		return nil, m.lineError(n.Line, "env_file is not a literal path or a list of them")
	}
	var out []string
	for _, it := range n.Items {
		if !scalarOf(it, core.TypeString) {
			return nil, m.lineError(it.Line, "env_file holds an item that is not a literal path")
		}
		out = append(out, it.Text)
	}
	return out, nil
}

// scalarOf reports whether n is a scalar of type t.
func scalarOf(n *core.Node, t core.ScalarType) bool {
	return n.Shape == core.Scalar && n.Type == t
}

// extraKeys refuses an env file the request sends that sets, to a value
// that is not empty, a key no field of the class reads, as
// pydantic-settings 2.16.4 refuses it unless model_config's extra is ignore
// or allow or its dotenv_filtering is only_existing. Under a prefix it
// passes over a key that is a field's own name, in the file's case when
// case_sensitive and in lower case when not.
func (r *resolver) extraKeys(order []classRef, cfg settingsConfig) error {
	if !cfg.refusesExtra() {
		return nil
	}
	names, fields, err := fieldNames(order, cfg)
	if err != nil {
		return err
	}
	for _, file := range cfg.envFiles {
		vs, p, err := r.envValues(file)
		if err != nil || p == "" {
			return err
		}
		for _, v := range vs {
			if !read(v, names, fields, cfg) {
				return fmt.Errorf("%s:%d: %s is no field's variable, and pydantic-settings refuses a key of an env file no field reads unless model_config's extra is ignore or allow", p, v.Line, *v.Key)
			}
		}
	}
	return nil
}

// refusesExtra reports whether pydantic-settings refuses a key of an env
// file no field reads: with an env file, under extra forbid and without
// dotenv_filtering only_existing.
func (cfg settingsConfig) refusesExtra() bool {
	return !cfg.extraAllowed && cfg.filtering != "only_existing" && len(cfg.envFiles) > 0
}

// fieldNames are the variables the fields of the class whose order is
// given are read by, and the fields' names.
func fieldNames(order []classRef, cfg settingsConfig) (names, fields []string, err error) {
	for _, c := range order {
		anns := annotations(c)
		for _, name := range slices.Sorted(maps.Keys(anns)) {
			if strings.HasPrefix(anns[name], "ClassVar") || strings.HasPrefix(name, "_") {
				continue
			}
			alias, err := aliasOf(order, name)
			if err != nil {
				return nil, nil, err
			}
			names = append(names, envNames(name, alias, cfg)...)
			fields = append(fields, name)
		}
	}
	return names, fields, nil
}

// aliasOf is the alias of the field name of the class whose order is given.
func aliasOf(order []classRef, name string) (string, error) {
	f, err := fieldOf(order, name)
	if err != nil {
		return "", err
	}
	_, alias, err := f.defaultAndAlias()
	return alias, err
}

// read reports whether pydantic-settings passes over the env file's value
// v when it refuses a key no field reads: an empty value, a field's own
// name under a prefix, or a key one of names matches.
func read(v wire.Value, names, fields []string, cfg settingsConfig) bool {
	if v.Text != nil && *v.Text == "" && !v.NotLiteral {
		return true
	}
	key := *v.Key
	if !cfg.caseSensitive {
		key = strings.ToLower(key)
	}
	if cfg.prefix != "" && slices.Contains(fields, key) {
		return true // a field's own name, which pydantic-settings passes over under a prefix
	}
	return slices.ContainsFunc(names, func(n string) bool { return keyMatches(*v.Key, n, cfg.caseSensitive) })
}

// keyMatches reports whether an env file's key names the variable env: the
// same name, or the same in another case when names do not match in case.
func keyMatches(key, env string, caseSensitive bool) bool {
	return key == env || !caseSensitive && strings.EqualFold(key, env)
}

// envValues are the values the env file named file holds, read as
// python-dotenv reads them, and the path of the request's file that is it,
// "" when the request holds none.
func (r *resolver) envValues(file string) ([]wire.Value, string, error) {
	p, err := r.envFile(file)
	if err != nil || p == "" {
		return nil, "", err
	}
	vs, err := dotenv.PythonValues(wire.File{Path: p, Data: r.files[p]}, r.limit)
	return vs, p, err
}

// envNames are the variables pydantic-settings reads a field by, in its
// order: the alias, with the prefix when the prefix goes before an alias,
// and the prefixed name, when the field has no alias or is read by name.
func envNames(name, alias string, cfg settingsConfig) []string {
	var out []string
	if alias != "" {
		p := ""
		if cfg.prefixAlias {
			p = cfg.prefix
		}
		out = append(out, p+alias)
	}
	if alias == "" || cfg.byName {
		out = append(out, cfg.prefix+name)
	}
	return out
}

// lastPart is the name after a dotted name's last dot.
func lastPart(name string) string {
	return name[strings.LastIndex(name, ".")+1:]
}

// field is a field of a settings class: the class that annotates it, its
// annotation, the line it stands on, and its default's binding, a nil node
// for a field with none.
type field struct {
	at         binding
	annotation string
	line       int
	def        binding
}

// fieldOf is the field name of the class whose order is given: the first
// class that annotates it. A name a class sets without annotating it, and
// a name no class annotates, are errors, as pydantic refuses the first and
// the settings have no such field.
func fieldOf(order []classRef, name string) (field, error) {
	for _, c := range order {
		ann, annotatedHere := annotations(c)[name]
		n, setHere := c.members.Field[name]
		switch {
		case setHere && !annotatedHere:
			return field{}, c.b.mod.lineError(n.Line, "%s sets %s without annotating it, which pydantic refuses or reads as no field", c.name, name)
		case !annotatedHere:
			continue
		case strings.HasPrefix(ann, "ClassVar") || strings.HasPrefix(name, "_"):
			return field{}, c.b.mod.lineError(c.b.mod.classes[c.name].line, "%s is no field of %s: pydantic reads a ClassVar or a name that starts with _ as none", name, c.name)
		}
		f := field{at: c.b, annotation: ann, line: c.b.mod.classes[c.name].line}
		if setHere {
			f.def = binding{node: n, mod: c.b.mod, tree: c.b.tree}
			f.line = n.Line
		}
		return f, nil
	}
	return field{}, fmt.Errorf("%s has no field %s that errata can read: no class of it annotates the name at its top level", order[0].name, name)
}

// setting is the value pydantic-settings takes for the field: its
// default, or Field's default, under its variables and env files. A
// default_factory, an alias errata cannot read, and a secrets_dir make the
// value not literal.
func (f field) setting(name string, cfg settingsConfig, r *resolver) (setting, error) {
	def, alias, err := f.defaultAndAlias()
	if err != nil {
		return setting{}, err
	}
	envs := envNames(name, alias, cfg)
	st := setting{b: def, name: name, env: envs, fold: !cfg.caseSensitive}
	for _, file := range slices.Backward(cfg.envFiles) {
		got, found, err := r.dotenvValue(file, envs, cfg.caseSensitive, f.annotation)
		if err != nil {
			return setting{}, err
		}
		if found {
			st.b = got
			return st, nil
		}
		if got.mod == nil {
			st.also = joinOr(st.also, file)
		}
	}
	if cfg.secretsDir {
		st.also = joinOr(st.also, "the secrets_dir")
	}
	return st, nil
}

// joinOr joins b to a with "or".
func joinOr(a, b string) string {
	if a == "" {
		return b
	}
	return a + " or " + b
}

// defaultAndAlias is the field's default, a nil node for none, and the
// alias it is read by, "" for none: Field(default, ...) or default=, and
// alias= or validation_alias= as a literal string. Ellipsis is no default.
func (f field) defaultAndAlias() (binding, string, error) {
	d := f.def
	if d.node == nil {
		return d, "", nil
	}
	if required.MatchString(d.node.Text) {
		return binding{}, "", nil // Field(...) and Field(default=...) have no default
	}
	call, ok := d.tree.Called(d.node)
	if !ok || lastPart(call.Callee) != "Field" {
		return plainDefault(d), "", nil
	}
	alias, err := fieldAlias(d)
	if err != nil {
		return binding{}, "", err
	}
	return fieldDefault(d, call.Text), alias, nil
}

// plainDefault is the default a field's binding d gives when it is no
// Field call errata reads: none for Ellipsis, a value that is not literal
// for a Field call the parse did not read, and d otherwise.
func plainDefault(d binding) binding {
	if d.node.NotLiteral && d.node.Text == "..." {
		return binding{}
	}
	if strings.HasPrefix(d.node.Text, "Field(") && d.node.NotLiteral {
		return binding{node: computed(d.node.Text, d.node.Line), mod: d.mod}
	}
	return d
}

// fieldAlias is the alias the Field call d reads its field by:
// validation_alias=, else alias=, as a literal string; "" for none.
func fieldAlias(d binding) (string, error) {
	for _, k := range []string{"validation_alias", "alias"} {
		a, ok := d.node.Field[k]
		if !ok {
			continue
		}
		if a.Type != core.TypeString || a.NotLiteral {
			return "", d.mod.lineError(a.Line, "%s is not a literal name, so errata cannot tell which variable sets the field", k)
		}
		return a.Text, nil
	}
	return "", nil
}

// fieldDefault is the default the Field call d, whose text is text, gives:
// its first argument or default=, not literal for a default_factory, and
// none for Ellipsis or no default.
func fieldDefault(d binding, text string) binding {
	args := d.node
	def, hasPos := args.Field["0"]
	if kw, ok := args.Field["default"]; ok {
		def, hasPos = kw, true
	}
	if _, factory := args.Field["default_factory"]; factory {
		return binding{node: computed(text, d.node.Line), mod: d.mod}
	}
	if !hasPos || def.NotLiteral && def.Text == "..." {
		return binding{}
	}
	return binding{node: def, mod: d.mod, tree: d.tree}
}

// dotenvValue is the value the env file named file gives the first of
// envs, as python-dotenv 1.0.1 reads it, found reporting whether it gives
// one. The file is the one of the request's files whose path is file or
// ends with it, since pydantic-settings reads it from the directory the
// program runs in; a file the request does not hold is a source errata
// does not read, which the returned binding's nil module says. A value of
// a field that is no str is not literal, since pydantic converts it.
func (r *resolver) dotenvValue(file string, envs []string, caseSensitive bool, annotation string) (binding, bool, error) {
	vs, p, err := r.envValues(file)
	if err != nil || p == "" {
		return binding{}, false, err
	}
	m := &module{path: p}
	v, found := lastFor(vs, envs, caseSensitive)
	if !found {
		return binding{mod: m}, false, nil
	}
	n := &core.Node{Shape: core.Scalar, Type: core.TypeString, Text: *v.Text, Line: v.Line,
		NotLiteral: v.NotLiteral || !isStr(annotation)}
	return binding{node: n, mod: m}, true, nil
}

// lastFor is the last of vs that sets the first of envs any of them sets.
func lastFor(vs []wire.Value, envs []string, caseSensitive bool) (wire.Value, bool) {
	for _, e := range envs {
		for _, v := range slices.Backward(vs) {
			if keyMatches(*v.Key, e, caseSensitive) {
				return v, true
			}
		}
	}
	return wire.Value{}, false
}

// envFile is the path of the request's file that is the env file named
// file: the one whose path is file or ends with it, since pydantic-settings
// reads it from the directory the program runs in; "" for none. Two such
// files are an error.
func (r *resolver) envFile(file string) (string, error) {
	match := r.endingWith(path.Clean(file))
	slices.Sort(match)
	switch len(match) {
	case 0:
		return "", nil
	case 1:
		return match[0], nil
	}
	return "", fmt.Errorf("env_file %s may be any of %s, which the entry sends; pydantic-settings reads it from the directory the program runs in, which errata does not know", file, strings.Join(match, ", "))
}

// required is a Field call whose default is ..., which pydantic reads as
// a field with none, the value the parse leaves not literal.
var required = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*\.)*Field\(\s*(?:default\s*=\s*)?\.\.\.\s*[,)]`)

// isStr reports whether a field annotated so takes an env file's text as
// it is: str, or str or None.
func isStr(annotation string) bool {
	a := strings.ReplaceAll(annotation, " ", "")
	return slices.Contains([]string{"str", "str|None", "None|str", "Optional[str]", "typing.Optional[str]"}, a)
}
