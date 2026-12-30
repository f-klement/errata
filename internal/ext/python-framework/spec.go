package pyframework

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The frameworks whose settings the kind reads.
const (
	django   = "django"
	flask    = "flask"
	pydantic = "pydantic"
	celery   = "celery"
)

// frameworks are the names framework takes, in the order a message lists
// them.
var frameworks = []string{django, flask, pydantic, celery}

// spec is one entry of the python-framework kind: the framework, the path
// of the value, whose first step is the setting's name, the class a Flask
// or pydantic entry reads, the namespace a Celery entry reads Django's
// settings under, and the files the entry sends only for others to import,
// which give no values of their own.
type spec struct {
	framework string
	path      string
	parsed    core.Path
	name      string
	class     string
	namespace string
	context   []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Framework *string   `json:"framework"`
	Path      *string   `json:"path"`
	Class     *string   `json:"class"`
	Namespace *string   `json:"namespace"`
	Context   *[]string `json:"context"`
}

var (
	// head is the setting's name a path starts with, and what follows it.
	head = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)($|[.\[])`)
	// identifier is a Python name.
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Framework == nil || r.Path == nil {
		return spec{}, errors.New("framework and path are required: the framework whose settings to read, one of " + strings.Join(frameworks, ", ") + ", and the setting's name, with a path into its value after it")
	}
	s := spec{framework: *r.Framework, path: *r.Path}
	if !slices.Contains(frameworks, s.framework) {
		return spec{}, fmt.Errorf("framework is %s; write one of %s", strconv.Quote(s.framework), strings.Join(frameworks, ", "))
	}
	g := head.FindStringSubmatch(s.path)
	if g == nil {
		return spec{}, fmt.Errorf("path is %s; start it with the setting's name, such as DATABASES.default.PORT", strconv.Quote(s.path))
	}
	s.name = g[1]
	var err error
	if s.parsed, err = core.CheckPath(Name, s.path); err != nil {
		return spec{}, err
	}
	if err := s.optional(r); err != nil {
		return spec{}, err
	}
	return s, s.check(r)
}

// optional reads into s the fields r may leave out: class, namespace and
// context.
func (s *spec) optional(r rawSpec) error {
	if r.Class != nil {
		s.class = *r.Class
	}
	if r.Namespace != nil {
		s.namespace = *r.Namespace
	}
	if r.Context == nil {
		return nil
	}
	var err error
	s.context, err = contextFiles(*r.Context)
	return err
}

// contextFiles is the files context names, cleaned, refusing an empty name
// or one with a control character.
func contextFiles(names []string) ([]string, error) {
	var out []string
	for _, f := range names {
		if f == "" || strings.IndexFunc(f, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("context holds %s; name a file of the entry's files", strconv.Quote(f))
		}
		out = append(out, path.Clean(f))
	}
	return out, nil
}

// check refuses a field the framework does not take, a class or a
// namespace that is no name, and a setting's name the framework never
// reads.
func (s spec) check(r rawSpec) error {
	for _, c := range []func(rawSpec) error{s.checkClass, s.checkNamespace, s.checkName} {
		if err := c(r); err != nil {
			return err
		}
	}
	return nil
}

// checkClass refuses a class for a framework that reads none, a class
// that is no name, and pydantic without one.
func (s spec) checkClass(r rawSpec) error {
	switch {
	case r.Class != nil && s.framework != flask && s.framework != pydantic:
		return fmt.Errorf("class names a settings class, which %s does not read; only flask and pydantic take class", s.framework)
	case r.Class != nil && !identifier.MatchString(s.class):
		return fmt.Errorf("class is %s; write the name of a class at the top of the file", strconv.Quote(s.class))
	case s.framework == pydantic && r.Class == nil:
		return errors.New("class is required for pydantic: the name of the settings class, such as Settings")
	}
	return nil
}

// checkNamespace refuses a namespace for a framework other than Celery,
// and one that is no name.
func (s spec) checkNamespace(r rawSpec) error {
	switch {
	case r.Namespace == nil:
		return nil
	case s.framework != celery:
		return errors.New("namespace is Celery's: the prefix config_from_object reads Django's settings under")
	case !identifier.MatchString(s.namespace):
		return fmt.Errorf("namespace is %s; write the prefix as config_from_object takes it, such as CELERY", strconv.Quote(s.namespace))
	}
	return nil
}

// checkName refuses a setting's name the framework never reads: one not
// in upper case where Django or a Flask config class reads only those,
// and one that is no setting of Celery.
func (s spec) checkName(r rawSpec) error {
	upperOnly := s.framework == django || s.framework == flask && r.Class != nil
	if upperOnly && !isUpper(s.name) {
		return fmt.Errorf("path starts with %s, and %s reads only names in upper case from %s", s.name, s.framework, map[bool]string{true: "a settings module", false: "a config class"}[s.framework == django])
	}
	if _, ok := celeryNew(s.name); s.framework == celery && !ok {
		return fmt.Errorf("path starts with %s, which is no setting of Celery 5.7, by its name or its old one", s.name)
	}
	return nil
}

// isUpper reports whether s is upper case as Python's str.isupper reads
// it: it holds a cased letter, and no letter in lower case.
func isUpper(s string) bool {
	cased := false
	for _, r := range s {
		if unicode.IsLower(r) || unicode.IsTitle(r) {
			return false
		}
		cased = cased || unicode.IsUpper(r)
	}
	return cased
}

// written is the spec with every default written out, as a build reply
// carries it.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Framework string   `json:"framework"`
		Path      string   `json:"path"`
		Class     string   `json:"class,omitempty"`
		Namespace string   `json:"namespace,omitempty"`
		Context   []string `json:"context,omitempty"`
	}{s.framework, s.path, s.class, s.namespace, s.context})
	return out
}

// label is the kind as a message names it, with the framework.
func (s spec) label() string { return Name + ", " + s.framework }
