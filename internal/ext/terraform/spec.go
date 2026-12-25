package terraform

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the terraform kind: the root module's directory,
// the tool that reads it, and the one fact the entry reads there.
type spec struct {
	dir      string   // the root module's directory, "." for the root
	tool     string   // "", toolTerraform or toolOpenTofu
	provider string   // a provider's source address, lower case, or ""
	module   string   // a module call's name, or ""
	variable string   // a variable's name, or ""
	key      string   // what the entry reads of the provider, the module or the terraform block
	varFiles []string // the -var-file arguments, relative to dir, in their order
}

// The tools the tool field names.
const (
	toolTerraform = "terraform"
	toolOpenTofu  = "opentofu"
)

// The keys of a provider: the lock file's version, constraints and
// hashes, and required_providers' constraint and source.
var providerKeys = []string{"version", "constraints", "hashes", "constraint", "source"}

// The keys of a module call.
var moduleKeys = []string{"source", "version"}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Dir      *string  `json:"dir"`
	Tool     *string  `json:"tool"`
	Provider *string  `json:"provider"`
	Module   *string  `json:"module"`
	Variable *string  `json:"variable"`
	Key      *string  `json:"key"`
	VarFiles []string `json:"var_files"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one whose fields do not name one fact of a root module. wire's
// strict decode refuses a member the kind does not declare, one in
// another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Dir == nil {
		return spec{}, errors.New("dir is required: the root module's directory, such as infra/prod, or . for the root")
	}
	dir, err := cleanDir(*r.Dir)
	if err != nil {
		return spec{}, err
	}
	s := spec{dir: dir, tool: deref(r.Tool), provider: deref(r.Provider), module: deref(r.Module), variable: deref(r.Variable), key: deref(r.Key), varFiles: r.VarFiles}
	return s, s.check(r)
}

// deref is *p, or "" when p is nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// cleanDir is dir without a / at its end, refused unless it is . or names
// joined by /, none of them . or .., as errata's searches start from.
func cleanDir(dir string) (string, error) {
	d := strings.TrimSuffix(dir, "/")
	if d == "." {
		return d, nil
	}
	if err := wire.CheckPath(d); err != nil {
		return "", fmt.Errorf("dir is %s; write the module's directory below the root, such as infra/prod, with / between names and no . or .. as a name, or . for the root", strconv.Quote(dir))
	}
	return d, nil
}

// check refuses a spec that names no fact, or more than one, or a key its
// fact does not have.
func (s *spec) check(r rawSpec) error {
	if err := s.checkNames(r); err != nil {
		return err
	}
	switch {
	case r.Provider != nil:
		return s.checkProvider(r.Key)
	case r.Module != nil:
		return s.checkModule(r.Key)
	case r.Variable != nil:
		return s.checkVariable(r.Key)
	}
	return s.checkBlock(r.Key)
}

// checkNames refuses a tool errata does not know, two facts named in one
// spec, and var files without a variable.
func (s *spec) checkNames(r rawSpec) error {
	if s.tool != "" && s.tool != toolTerraform && s.tool != toolOpenTofu {
		return fmt.Errorf("tool is %s; write terraform or opentofu", strconv.Quote(s.tool))
	}
	if named := len(slices.DeleteFunc([]*string{r.Provider, r.Module, r.Variable}, func(p *string) bool { return p == nil })); named > 1 {
		return errors.New("name one of provider, module and variable, not two")
	}
	if r.VarFiles != nil && r.Variable == nil {
		return errors.New("var_files sets a variable's value, so it goes with variable")
	}
	return nil
}

// checkProvider refuses a provider that is no source address or a key a
// provider does not have, and writes the address in lower case, as
// Terraform compares it.
func (s *spec) checkProvider(key *string) error {
	parts := strings.Split(s.provider, "/")
	if len(parts) < 2 || len(parts) > 3 || slices.ContainsFunc(parts, badName) {
		return fmt.Errorf("provider is %s; write a source address, such as hashicorp/aws or registry.terraform.io/hashicorp/aws", strconv.Quote(s.provider))
	}
	s.provider = strings.ToLower(s.provider)
	return oneOf(key, "a provider", providerKeys)
}

// checkModule refuses a module call's name that is empty, or a key a call
// does not have.
func (s *spec) checkModule(key *string) error {
	if badName(s.module) {
		return fmt.Errorf("module is %s; write the name of a module block", strconv.Quote(s.module))
	}
	return oneOf(key, "a module", moduleKeys)
}

// checkVariable refuses a variable's name that is empty, a key, and a var
// file errata cannot search for.
func (s *spec) checkVariable(key *string) error {
	if badName(s.variable) {
		return fmt.Errorf("variable is %s; write the name of a variable block", strconv.Quote(s.variable))
	}
	if key != nil {
		return errors.New("a variable takes no key: its value is what the entry reads")
	}
	for _, f := range s.varFiles {
		if err := wire.CheckPath(f); err != nil || strings.ContainsAny(f, "*{") {
			return fmt.Errorf("the var file %s is not a path below dir; write it as terraform -chdir=<dir> reads -var-file, with / between names, no . or .. as a name, and no * or {", strconv.Quote(f))
		}
	}
	return nil
}

// checkBlock refuses a key the terraform block does not have:
// required_version, backend for the backend's type, and backend. or
// cloud. before the names of an attribute and the blocks above it.
func (s *spec) checkBlock(key *string) error {
	if key == nil {
		return errors.New("key is required: required_version, backend, backend.<argument> or cloud.<argument>, or name a provider, a module or a variable")
	}
	head, rest, nested := strings.Cut(s.key, ".")
	switch {
	case s.key == "required_version", s.key == "backend":
		return nil
	case nested && (head == "backend" || head == "cloud") && !slices.ContainsFunc(strings.Split(rest, "."), badName):
		return nil
	}
	return fmt.Errorf("key is %s; write required_version, backend, backend.<argument> or cloud.<argument>", strconv.Quote(s.key))
}

// oneOf refuses a key left out or not among keys, which of names.
func oneOf(key *string, of string, keys []string) error {
	if key == nil || !slices.Contains(keys, *key) {
		got := "left out"
		if key != nil {
			got = strconv.Quote(*key)
		}
		return fmt.Errorf("key is %s; %s takes %s", got, of, strings.Join(keys, ", "))
	}
	return nil
}

// badName reports whether n cannot name anything: it is empty, or holds a
// control character, a space or a /.
func badName(n string) bool {
	return n == "" || strings.ContainsFunc(n, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '/' })
}

// written is the spec as a build reply carries it, one way for each: the
// directory without a trailing /, the provider in lower case, and only
// the members the entry set.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Dir      string   `json:"dir"`
		Tool     string   `json:"tool,omitempty"`
		Provider string   `json:"provider,omitempty"`
		Module   string   `json:"module,omitempty"`
		Variable string   `json:"variable,omitempty"`
		Key      string   `json:"key,omitempty"`
		VarFiles []string `json:"var_files,omitempty"`
	}{s.dir, s.tool, s.provider, s.module, s.variable, s.key, s.varFiles})
	return out
}

// label is the entry as errata list names it.
func (s spec) label() string {
	switch {
	case s.provider != "":
		return Name + ", provider " + s.provider + " " + s.key
	case s.module != "":
		return Name + ", module " + s.module + " " + s.key
	case s.variable != "":
		return Name + ", variable " + s.variable
	}
	return Name + ", " + s.key
}

// path is name in dir, as errata sends it.
func (s spec) path(name string) string {
	if s.dir == "." {
		return name
	}
	return s.dir + "/" + name
}
