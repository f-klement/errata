package terraform

import (
	"fmt"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// reader is one extract request's read.
type reader struct {
	s        spec
	tree     *tree
	maxBytes int64
	lines    lines
}

// read is what s reads in files: the lock file's pin, the module's
// required_providers, a module call, a variable's value or a setting of
// the terraform block.
func (s spec) read(files []wire.File, maxBytes int64) (result, error) {
	t, err := index(s, files)
	if err != nil {
		return result{}, err
	}
	r := &reader{s: s, tree: t, maxBytes: maxBytes, lines: lines{}}
	res, err := r.reading()()
	if err == nil && len(res.values) > wire.MaxValues {
		return result{}, fmt.Errorf("%s:%d: the files hold more than %d values, the limit", res.values[wire.MaxValues].File, res.values[wire.MaxValues].Line, wire.MaxValues)
	}
	return res, err
}

// reading is the read the spec asks for.
func (r *reader) reading() func() (result, error) {
	switch {
	case r.s.provider != "" && isLockKey(r.s.key):
		return r.lock
	case r.s.provider != "":
		return r.requirement
	case r.s.module != "":
		return r.call
	case r.s.variable != "":
		return r.variable
	}
	return r.terraformBlock
}

// isLockKey reports whether key is one the lock file holds.
func isLockKey(key string) bool { return key == "version" || key == "constraints" || key == "hashes" }

// none is a result of no value, saying why.
func none(format string, args ...any) result { return result{nothing: fmt.Sprintf(format, args...)} }

// where is the spec's directory as a message names it.
func (r *reader) where() string {
	if r.s.dir == "." {
		return "the root"
	}
	return r.s.dir
}

// module is the request's root module, or why it has none.
func (r *reader) module() (*module, string, error) {
	primary, override, err := r.tree.moduleFiles()
	if err != nil {
		return nil, "", err
	}
	if len(primary)+len(override) == 0 {
		return nil, r.where() + " holds no .tf or .tf.json file, so it is no Terraform module", nil
	}
	m, err := r.loadModule(primary, override)
	return m, "", err
}

// call is the source or version of the module call the spec names.
func (r *reader) call() (result, error) {
	m, why, err := r.module()
	if err != nil || m == nil {
		return none("%s", why), err
	}
	c, ok := m.calls[r.s.module]
	if !ok {
		return none("no module block %s is declared in %s", r.s.module, r.where()), nil
	}
	st := c.source
	if r.s.key == "version" {
		st = c.version
	}
	if st == nil {
		return none("the module block %s sets no %s", r.s.module, r.s.key), nil
	}
	v, err := r.value(*st, r.s.key, "the module's "+r.s.key)
	if r.s.key == "version" {
		return result{values: versions([]wire.Value{v}, coreReader)}, err
	}
	return result{values: []wire.Value{v}}, err
}

// terraformBlock is the module's required_version, each terraform
// block's, or its backend's type or a setting of its backend or cloud
// block.
func (r *reader) terraformBlock() (result, error) {
	m, why, err := r.module()
	if err != nil || m == nil {
		return none("%s", why), err
	}
	if r.s.key == "required_version" {
		res, err := r.settings(m.versions, "no terraform block of %s sets required_version", r.where())
		res.values = versions(res.values, coreReader)
		return res, err
	}
	head, rest, _ := strings.Cut(r.s.key, ".")
	b := m.backend
	if head == "cloud" {
		b = m.cloud
	}
	if b == nil {
		return none("%s declares no %s block", r.where(), head), nil
	}
	if rest == "" {
		return result{values: []wire.Value{r.at(b.file, b.labelAt.Start.Byte, "backend", b.label, true)}}, nil
	}
	found, err := r.nested(b.body, b.file, strings.Split(rest, "."))
	if err != nil {
		return result{}, err
	}
	return r.settings(found, "the %s block sets no %s", head, rest)
}

// nested is the settings of the attribute path names in body, the names
// before the last each naming a block inside the one before.
func (r *reader) nested(body hclv2.Body, f wire.File, path []string) ([]setting, error) {
	name := path[0]
	schema := &hclv2.BodySchema{Attributes: []hclv2.AttributeSchema{{Name: name}}}
	if len(path) > 1 {
		schema = &hclv2.BodySchema{Blocks: []hclv2.BlockHeaderSchema{{Type: name}}}
	}
	content, _, diags := body.PartialContent(schema)
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	if len(path) == 1 {
		if a, ok := content.Attributes[name]; ok {
			return []setting{{a.Expr, f}}, nil
		}
		return nil, nil
	}
	var out []setting
	for _, b := range content.Blocks {
		found, err := r.nested(b.Body, f, path[1:])
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// settings is a value of each of sts under the spec's key, or no value
// when there is none, saying so in the words of format.
func (r *reader) settings(sts []setting, format string, args ...any) (result, error) {
	if len(sts) == 0 {
		return none(format, args...), nil
	}
	var out []wire.Value
	for _, st := range sts {
		v, err := r.value(st, r.s.key, r.s.key)
		if err != nil {
			return result{}, err
		}
		out = append(out, v)
	}
	return result{values: out}, nil
}
