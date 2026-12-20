package cfn

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the cfn kind: what it selects, and the key below it.
type spec struct {
	selector string   // a field of selectors, or "" for the template's top
	name     string   // the logical id or the part the selector names; "*" for every one
	key      []step   // the steps below what the selector selects
	names    string   // one of namesKinds, in place of a selector and a key
	params   []string // the entry's files that are parameter files, cleaned
	env      string   // the samconfig.toml environment the parameter files are read in
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Resource   *string   `json:"resource,omitempty"`
	Parameter  *string   `json:"parameter,omitempty"`
	Output     *string   `json:"output,omitempty"`
	Mapping    *string   `json:"mapping,omitempty"`
	Condition  *string   `json:"condition,omitempty"`
	Buildspec  *string   `json:"buildspec,omitempty"`
	Key        *string   `json:"key,omitempty"`
	Names      *string   `json:"names,omitempty"`
	Parameters *[]string `json:"parameters,omitempty"`
	ConfigEnv  *string   `json:"config_env,omitempty"`
}

// sections are the template sections a selector reads, by its field.
var sections = map[string]string{
	"resource":  "Resources",
	"parameter": "Parameters",
	"output":    "Outputs",
	"mapping":   "Mappings",
	"condition": "Conditions",
}

// buildspecParts are the parts of a buildspec the buildspec field names,
// each the path from the file's top to it.
var buildspecParts = map[string][]string{
	"variables":          {"env", "variables"},
	"parameter-store":    {"env", "parameter-store"},
	"secrets-manager":    {"env", "secrets-manager"},
	"exported-variables": {"env", "exported-variables"},
	"runtime-versions":   {"phases", "install", "runtime-versions"},
	"install":            {"phases", "install"},
	"pre_build":          {"phases", "pre_build"},
	"build":              {"phases", "build"},
	"post_build":         {"phases", "post_build"},
}

// namesKinds are what the names field lists.
var namesKinds = []string{"refs", "targets", "conditions", "defined_conditions"}

// selectorOf is the one selector r sets, with its name, or an error when it
// sets more than one.
func (r rawSpec) selectorOf() (string, string, error) {
	set := map[string]*string{"resource": r.Resource, "parameter": r.Parameter, "output": r.Output, "mapping": r.Mapping, "condition": r.Condition, "buildspec": r.Buildspec}
	var chosen []string
	for _, f := range []string{"resource", "parameter", "output", "mapping", "condition", "buildspec"} {
		if set[f] != nil {
			chosen = append(chosen, f)
		}
	}
	switch len(chosen) {
	case 0:
		return "", "", nil
	case 1:
		return chosen[0], *set[chosen[0]], nil
	}
	return "", "", fmt.Errorf("%s and %s are set; an entry reads one of resource, parameter, output, mapping, condition and buildspec", chosen[0], chosen[1])
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or that does not say one thing
// to read. wire's strict decode refuses a member the kind does not
// declare, one in another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	selector, name, err := r.selectorOf()
	if err != nil {
		return spec{}, err
	}
	s := spec{selector: selector, name: name}
	if err := s.checkName(); err != nil {
		return spec{}, err
	}
	if r.Names != nil {
		return s.withNames(r)
	}
	if err := s.withKey(r.Key); err != nil {
		return spec{}, err
	}
	return s, s.withParameters(r.Parameters, r.ConfigEnv)
}

// checkName refuses a selector's name that is empty or holds a control
// character, and a buildspec part that is not one.
func (s spec) checkName() error {
	switch {
	case s.selector == "":
		return nil
	case s.selector == "buildspec" && buildspecParts[s.name] == nil:
		return fmt.Errorf("buildspec is %s; name one of %s", strconv.Quote(s.name), strings.Join(mapKeys(buildspecParts), ", "))
	case s.name == "":
		return fmt.Errorf(`%s is ""; name a logical id, or "*" for every one`, s.selector)
	case strings.IndexFunc(s.name, unicode.IsControl) >= 0:
		return fmt.Errorf("%s %s holds a control character", s.selector, strconv.Quote(s.name))
	}
	return nil
}

// mapKeys is the keys of m, sorted.
func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// withNames is s listing the names r's names field asks for, which takes
// no selector, key or parameter file.
func (s spec) withNames(r rawSpec) (spec, error) {
	if s.selector != "" || r.Key != nil || r.Parameters != nil || r.ConfigEnv != nil {
		return spec{}, errors.New("names takes no resource, parameter, output, mapping, condition, buildspec, key, parameters or config_env")
	}
	if !slices.Contains(namesKinds, *r.Names) {
		return spec{}, fmt.Errorf("names is %s; name one of %s", strconv.Quote(*r.Names), strings.Join(namesKinds, ", "))
	}
	s.names = *r.Names
	return s, nil
}

// withKey sets s's key from key, which an entry with no selector needs.
func (s *spec) withKey(key *string) error {
	if key == nil {
		if s.selector == "" {
			return errors.New("key is required without a resource, parameter, output, mapping, condition or buildspec; name a key of the template's top, such as Transform")
		}
		return nil
	}
	steps, err := parsePath(*key)
	s.key = steps
	return err
}

// withParameters sets the parameter files of s, and the samconfig.toml
// environment they are read in, "default" when config_env is left out.
func (s *spec) withParameters(files *[]string, env *string) error {
	if files == nil {
		if env != nil {
			return errors.New("config_env takes parameters, the samconfig.toml it names the environment of")
		}
		return nil
	}
	if s.selector == "buildspec" {
		return errors.New("a buildspec takes no parameters; they are a template's")
	}
	for _, f := range *files {
		if f == "" || strings.IndexFunc(f, unicode.IsControl) >= 0 {
			return fmt.Errorf("parameters holds %s; name a file of the entry's files", strconv.Quote(f))
		}
		s.params = append(s.params, path.Clean(f))
	}
	return s.withEnv(env)
}

// withEnv sets the samconfig.toml environment of s from env, "default"
// when it is left out.
func (s *spec) withEnv(env *string) error {
	s.env = "default"
	if env != nil {
		s.env = *env
	}
	if s.env == "" || strings.IndexFunc(s.env, unicode.IsControl) >= 0 {
		return fmt.Errorf("config_env is %s; name an environment of samconfig.toml, such as default", strconv.Quote(s.env))
	}
	return nil
}

// written is the spec as a build reply carries it: its key written one
// way and its parameter files cleaned and sorted, with config_env written
// out beside them, so two entries that read one place are one place.
func (s spec) written() json.RawMessage {
	var r rawSpec
	if s.selector != "" {
		name := s.name
		r.selectorPtr(s.selector, &name)
	}
	if s.key != nil {
		k := pathText(s.key)
		r.Key = &k
	}
	if s.names != "" {
		r.Names = &s.names
	}
	if s.params != nil {
		p := slices.Sorted(slices.Values(s.params))
		r.Parameters, r.ConfigEnv = &p, &s.env
	}
	out, _ := json.Marshal(r)
	return out
}

// selectorPtr sets the member of r that field names to name.
func (r *rawSpec) selectorPtr(field string, name *string) {
	*map[string]**string{"resource": &r.Resource, "parameter": &r.Parameter, "output": &r.Output, "mapping": &r.Mapping, "condition": &r.Condition, "buildspec": &r.Buildspec}[field] = name
}

// what is what s reads, as a message names it.
func (s spec) what() string {
	var parts []string
	if s.names != "" {
		parts = append(parts, "names "+s.names)
	}
	if s.selector != "" {
		parts = append(parts, s.selector+" "+strconv.Quote(s.name))
	}
	if s.key != nil {
		parts = append(parts, "key "+pathText(s.key))
	}
	return strings.Join(parts, ", ")
}

// fans reports whether s may select many values, each of which then names
// the steps it took: a selector of every logical id, or a key with [*].
func (s spec) fans() bool {
	return s.name == "*" || slices.ContainsFunc(s.key, func(st step) bool { return st.kind == stepAll })
}

// nothing is why the spec found no value in files.
func (s spec) nothing(files []wire.File) string {
	return "nothing in " + filesText(files) + " matches " + s.what()
}

// stepKind is what a step of a path selects.
type stepKind = pathstep.Kind

const (
	stepName  = pathstep.Name  // a key of a mapping, by name
	stepIndex = pathstep.Index // an item of a list, by its index from 0
	stepAll   = pathstep.All   // [*]: every key of a mapping or every item of a list
)

// step is one step of a path.
type step struct {
	kind  stepKind
	name  string
	index int
}

// nameStep is the step that names name.
func nameStep(name string) step { return step{kind: stepName, name: name} }

// keys is the grammar of a key, whose names are written as a logical id,
// a property and a mapping's key are.
var keys = pathstep.Grammar{
	Noun:    "key",
	Empty:   `key is ""; name a key, such as Properties.Runtime`,
	Example: "Fn::Sub",
	Name:    pathstep.Word,
}

// parsePath reads a key: steps after one another, each a name after a dot
// (the first without one), a quoted name, an index or [*] in brackets:
// Properties.Environment.Variables.STAGE, Properties.Layers[0],
// Properties.Tags[*].Value. A path that does not parse is refused, naming
// the column where it stops.
func parsePath(text string) ([]step, error) {
	steps, err := keys.Parse(text)
	return fromSteps(steps), err
}

// pathText writes steps as a key, one way for each: a name of name runes
// after a dot, any other name in double quotes.
func pathText(steps []step) string { return keys.Text(toSteps(steps)) }

// fromSteps is the leaf's steps as this package's.
func fromSteps(in []pathstep.Step) []step {
	var out []step
	for _, st := range in {
		out = append(out, step{kind: st.Kind, name: st.Name, index: st.Index})
	}
	return out
}

// toSteps is steps as the leaf's.
func toSteps(steps []step) []pathstep.Step {
	var out []pathstep.Step
	for _, st := range steps {
		out = append(out, pathstep.Step{Kind: st.kind, Name: st.name, Index: st.index})
	}
	return out
}
