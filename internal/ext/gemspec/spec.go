package gemspec

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the gemspec kind: the attribute whose value it
// reads, such as version, or the dependency whose requirements it reads,
// such as rails. Exactly one is set.
type spec struct {
	attribute  string
	dependency string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Attribute  *string `json:"attribute"`
	Dependency *string `json:"dependency"`
}

// notAttributes are the names an attribute may not be that a gemspec
// writes, each with what to read instead.
var notAttributes = map[string]string{
	"files":                      "RubyGems' reader of files adds test_files, executables, extra_rdoc_files and extensions to what s.files = sets, so the reader does not read it",
	"dependencies":               "read one dependency with dependency: and its name",
	"runtime_dependencies":       "read one dependency with dependency: and its name",
	"development_dependencies":   "read one dependency with dependency: and its name",
	"add_dependency":             "read one dependency with dependency: and its name",
	"add_runtime_dependency":     "read one dependency with dependency: and its name",
	"add_development_dependency": "read one dependency with dependency: and its name",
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
	switch {
	case (r.Attribute == nil) == (r.Dependency == nil):
		return spec{}, errors.New("set one of attribute, such as version, and dependency, such as rails")
	case r.Dependency != nil:
		if *r.Dependency == "" {
			return spec{}, errors.New(`dependency is ""; name the gem, such as rails`)
		}
		return spec{dependency: *r.Dependency}, nil
	}
	return spec{attribute: *r.Attribute}, checkAttribute(*r.Attribute)
}

// checkAttribute refuses a name the reader does not read: a singular such
// as author, whose plural reads what it sets, one of notAttributes, and
// any other.
func checkAttribute(name string) error {
	if _, ok := attributes[name]; ok {
		return nil
	}
	if one, ok := singulars[name]; ok {
		return fmt.Errorf("attribute is %s; read %s, which %s= sets too", name, one.plural, name)
	}
	if instead, ok := notAttributes[name]; ok {
		return fmt.Errorf("attribute is %s; %s", name, instead)
	}
	return fmt.Errorf("attribute is %s; the reader reads %s", strconv.Quote(name), names())
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	var out []byte
	if s.dependency != "" {
		out, _ = json.Marshal(struct {
			Dependency string `json:"dependency"`
		}{s.dependency})
		return out
	}
	out, _ = json.Marshal(struct {
		Attribute string `json:"attribute"`
	}{s.attribute})
	return out
}

// nothing is why the spec found no value in files: no file sets the
// attribute or adds the dependency.
func (s spec) nothing(files []wire.File) string {
	verb, what := "sets", s.attribute
	if s.dependency != "" {
		verb, what = "adds", "the dependency "+strconv.Quote(s.dependency)
	}
	if len(files) == 1 {
		return files[0].Path + " " + verb + " no " + strings.TrimPrefix(what, "the ")
	}
	return "none of the " + strconv.Itoa(len(files)) + " files " + verb + " " + what
}
