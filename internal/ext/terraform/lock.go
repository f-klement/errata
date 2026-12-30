package terraform

import (
	"slices"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The registries a source address of two parts, namespace/type, stands
// for: Terraform's, and OpenTofu's, which Terraform's documentation and
// OpenTofu's each name as the default host.
var defaultHosts = []string{"registry.terraform.io", "registry.opentofu.org"}

// lockSchema is what the lock file declares: a provider block for each
// provider, labelled by its full address.
var (
	lockSchema     = &hclv2.BodySchema{Blocks: []hclv2.BlockHeaderSchema{{Type: "provider", LabelNames: []string{"address"}}}}
	lockProvSchema = &hclv2.BodySchema{Attributes: []hclv2.AttributeSchema{{Name: "version"}, {Name: "constraints"}, {Name: "hashes"}}}
)

// lock is the version, the constraints or each hash the lock file pins
// for the spec's provider, from each provider block whose address it
// names. A lock file whose name differs from .terraform.lock.hcl in case
// alone may be the one Terraform reads, so its values are then not
// literal.
func (r *reader) lock() (result, error) {
	f, ok := r.tree.file(lockName)
	if !ok {
		return none("%s holds no %s; terraform init writes it", r.where(), lockName), nil
	}
	out, err := r.lockValues(f)
	if err != nil || len(out) == 0 {
		return none("%s pins no %s of the provider %s", f.Path, r.s.key, r.s.provider), err
	}
	if r.tree.folded(lockName) {
		for i := range out {
			out[i].NotLiteral = true
		}
	}
	return result{values: out}, nil
}

// lockValues is the spec's key of each provider block of f, the lock
// file, whose address the spec names.
func (r *reader) lockValues(f wire.File) ([]wire.Value, error) {
	body, err := parse(f, r.maxBytes)
	if err != nil {
		return nil, err
	}
	top, _, diags := body.PartialContent(lockSchema)
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	var out []wire.Value
	for _, b := range top.Blocks {
		if !matches(r.s.provider, b.Labels[0]) {
			continue
		}
		vals, err := r.pinned(b, f)
		if err != nil {
			return nil, err
		}
		out = append(out, vals...)
	}
	return out, nil
}

// pinned is the spec's key of the lock file's provider block b: one value
// for version and constraints, and one for each hash.
func (r *reader) pinned(b *hclv2.Block, f wire.File) ([]wire.Value, error) {
	content, _, diags := b.Body.PartialContent(lockProvSchema)
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	a, ok := content.Attributes[r.s.key]
	if !ok {
		return nil, nil
	}
	if r.s.key != "hashes" {
		v, err := r.value(setting{a.Expr, f}, r.s.key, r.s.key)
		return versions([]wire.Value{v}, providerReader), err
	}
	list, ok := a.Expr.(*hclsyntax.TupleConsExpr)
	if !ok {
		return []wire.Value{r.make(setting{a.Expr, f}, "hashes", setting{a.Expr, f}.written(), false)}, nil
	}
	var out []wire.Value
	for _, e := range list.Exprs {
		v, err := r.value(setting{e, f}, "hashes", "a hash")
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// requirement is the constraint or the source required_providers writes
// for the spec's provider, from each entry whose source names it: its
// source, or, left out, hashicorp/ and the entry's local name, as
// Terraform implies it.
func (r *reader) requirement() (result, error) {
	m, why, err := r.module()
	if err != nil || m == nil {
		return none("%s", why), err
	}
	var out []wire.Value
	for _, name := range sortedNames(m.providers) {
		req := m.providers[name]
		if !matches(r.s.provider, req.address()) {
			continue
		}
		st := req.setting(r.s.key)
		if st == nil {
			continue
		}
		v, err := r.value(*st, r.s.key, "the provider's "+r.s.key)
		if err != nil {
			return result{}, err
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return none("the required_providers of %s set no %s for the provider %s", r.where(), r.s.key, r.s.provider), nil
	}
	if r.s.key != "source" {
		out = versions(out, providerReader)
	}
	return result{values: out}, nil
}

// setting is what req sets for key: its source for "source", its
// version for any other key; nil when the entry leaves it out.
func (req *requirement) setting(key string) *setting {
	if key == "source" {
		return req.source
	}
	return req.version
}

// address is req's source address, or "" when the file computes it.
func (req *requirement) address() string {
	if req.source == nil {
		return "hashicorp/" + req.name
	}
	v, ok := constant(req.source.expr)
	if !ok || v.IsNull() || v.Type() != cty.String {
		return ""
	}
	return v.AsString()
}

// sortedNames are the local names of providers in the order of their
// bytes, so values come in one order whatever the map's.
func sortedNames(providers map[string]*requirement) []string {
	out := make([]string, 0, len(providers))
	for n := range providers {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// matches reports whether want, the spec's provider, names the provider
// at addr: the same namespace and type, in any case, as Terraform
// compares them, and the same host, where an address of two parts stands
// for either default registry.
func matches(want, addr string) bool {
	w, a := split(want), split(strings.ToLower(addr))
	if w == nil || a == nil || w[1] != a[1] || w[2] != a[2] {
		return false
	}
	return w[0] == a[0] || w[0] == "" && isDefault(a[0]) || a[0] == "" && isDefault(w[0])
}

// split is addr as host, namespace and type, the host "" for an address
// of two parts; nil for an address of another shape.
func split(addr string) []string {
	parts := strings.Split(addr, "/")
	switch len(parts) {
	case 2:
		return []string{"", parts[0], parts[1]}
	case 3:
		return parts
	}
	return nil
}

// isDefault reports whether host is a default registry, or "" for one.
func isDefault(host string) bool {
	return host == "" || host == defaultHosts[0] || host == defaultHosts[1]
}
