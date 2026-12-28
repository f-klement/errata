package rego

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The keys an entry may read in place of a rule's value, or beside a rule
// for the modules that define it.
const (
	keyPackage = "package" // the package of each module
	keyImports = "imports" // each import of each module
	keyKind    = "kind"    // the kind of each ConstraintTemplate, spec.crd.spec.names.kind
)

// keys are the keys, in the order a message lists them.
var keys = []string{keyPackage, keyImports, keyKind}

// The syntaxes of Rego a module may be parsed as: OPA 1.0's, its default,
// and the one before it, which opa reads with --v0-compatible.
const (
	syntaxV0 = "v0"
	syntaxV1 = "v1"
)

// spec is one entry of the rego kind: the rule whose value it reads, or
// its default value; the ConstraintTemplate it reads the Rego of; the key
// it reads in place of a rule's value; and the syntax every module is
// parsed as, "" for each source's own (v1 for a .rego file, v0 for a
// ConstraintTemplate, as Gatekeeper parses its rego).
type spec struct {
	rule     []string
	dflt     bool
	template string
	key      string
	syntax   string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Rule     *string `json:"rule"`
	Default  *bool   `json:"default"`
	Template *string `json:"template"`
	Key      *string `json:"key"`
	Syntax   *string `json:"syntax"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	var s spec
	if r.Rule != nil {
		parts, err := parseRule(*r.Rule)
		if err != nil {
			return spec{}, err
		}
		s.rule = parts
	}
	s.dflt = r.Default != nil && *r.Default
	if r.Template != nil {
		if err := checkTemplate(*r.Template); err != nil {
			return spec{}, err
		}
		s.template = *r.Template
	}
	if r.Key != nil {
		s.key = *r.Key
	}
	if r.Syntax != nil {
		s.syntax = *r.Syntax
	}
	return s, s.check()
}

// check refuses a spec that reads nothing, or whose members do not go
// together.
func (s spec) check() error {
	switch {
	case s.dflt && s.rule == nil:
		return errors.New("default reads a rule's default value; name the rule")
	case s.rule == nil && s.key == "":
		return fmt.Errorf("rule or key is required: the rule whose value to read, such as allowed_registries, or one of %s", strings.Join(keys, ", "))
	case s.dflt && s.key != "":
		return errors.New("default reads the rule's default value and key reads something else; write one of them")
	case s.key == keyKind && s.rule != nil:
		return errors.New("kind is a ConstraintTemplate's, not a rule's; leave rule out")
	}
	return s.checkValues()
}

// checkValues refuses a key or a syntax the plugin does not know.
func (s spec) checkValues() error {
	if s.key != "" && !oneOf(s.key, keys) {
		return fmt.Errorf("key is %s, none of %s", strconv.Quote(s.key), strings.Join(keys, ", "))
	}
	if s.syntax != "" && !oneOf(s.syntax, []string{syntaxV0, syntaxV1}) {
		return fmt.Errorf("syntax is %s, neither %s nor %s", strconv.Quote(s.syntax), syntaxV0, syntaxV1)
	}
	return nil
}

// oneOf reports whether s is one of list.
func oneOf(s string, list []string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

// parseRule reads a rule's name: Rego names joined by dots, as the head of
// a rule writes it, such as allow or deny.images.registries. A name that
// is no Rego name is refused, naming the column where it stops.
func parseRule(text string) ([]string, error) {
	if text == "" {
		return nil, errors.New(`rule is ""; name a rule, such as allowed_registries`)
	}
	parts := strings.Split(text, ".")
	col := 1
	for _, p := range parts {
		if n := nameEnd(p); n < len(p) || p == "" {
			return nil, fmt.Errorf("rule %s: column %d: a rule's name is Rego names joined by dots, each a letter or _ then letters, digits and _", strconv.Quote(text), col+n)
		}
		col += len(p) + 1
	}
	return parts, nil
}

// nameEnd is how many bytes from the start of p are a Rego name.
func nameEnd(p string) int {
	for i := range len(p) {
		if c := p[i]; !isLetter(c) && (i == 0 || !isDigit(c)) {
			return i
		}
	}
	return len(p)
}

// checkTemplate refuses a template name that no ConstraintTemplate can
// have: Gatekeeper names a template by its kind in lower case, so its
// name is a DNS label of Kubernetes.
func checkTemplate(name string) error {
	ok := name != "" && len(name) <= 63
	for i := 0; ok && i < len(name); i++ {
		ok = labelByte(name, i)
	}
	if !ok {
		return fmt.Errorf("template is %s, which no ConstraintTemplate is named: its name is its kind in lower case, such as k8sallowedrepos", strconv.Quote(name))
	}
	return nil
}

// labelByte reports whether byte i of name may stand there in a DNS
// label: a lower case letter, a digit, or a hyphen inside the name.
func labelByte(name string, i int) bool {
	c := name[i]
	if c == '-' {
		return i > 0 && i < len(name)-1
	}
	return c >= 'a' && c <= 'z' || isDigit(c)
}

// isLetter reports whether c may start a Rego name: a letter or _.
func isLetter(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// ruleText is the rule's name as the spec writes it.
func (s spec) ruleText() string { return strings.Join(s.rule, ".") }

// written is the spec as a build reply carries it, with default written
// out and every member the entry left out omitted.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Rule     string `json:"rule,omitempty"`
		Default  bool   `json:"default"`
		Template string `json:"template,omitempty"`
		Key      string `json:"key,omitempty"`
		Syntax   string `json:"syntax,omitempty"`
	}{s.ruleText(), s.dflt, s.template, s.key, s.syntax})
	return out
}

// nothing is why the spec found no value in files.
func (s spec) nothing(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	if s.template != "" {
		in += " in the ConstraintTemplate " + strconv.Quote(s.template)
	}
	switch {
	case s.key == keyKind:
		return "no ConstraintTemplate in " + in + " names its kind"
	case s.dflt:
		return "no default of the rule " + s.ruleText() + " in " + in
	case s.rule != nil:
		return "no rule " + s.ruleText() + " in " + in
	}
	return "no module in " + in
}
