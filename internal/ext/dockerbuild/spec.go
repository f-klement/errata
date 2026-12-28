package dockerbuild

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// mode is what an entry reads, by the one selector it sets.
type mode int

const (
	modeTarget    mode = iota // a target's attribute in a bake file
	modeVariable              // a variable's default in a bake file
	modeDirective             // a parser directive of a Dockerfile
	modePatterns              // the patterns of a .dockerignore
	modeCopies                // the paths a Dockerfile copies that its .dockerignore excludes
)

// spec is one entry of the dockerbuild kind: what it reads and, for a
// bake file, the name and the steps from it to the values.
type spec struct {
	mode mode
	// name is the target or the variable, "*" for every one, or the
	// directive, "*" for every one.
	name  string
	steps []pathstep.Step
	// context is the directory of the build context for copies, from the
	// root, "." for the root and "" for the directory of the entry's
	// Dockerfile.
	context string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Target    *string `json:"target"`
	Variable  *string `json:"variable"`
	Key       *string `json:"key"`
	Directive *string `json:"directive"`
	Ignored   *string `json:"ignored"`
	Context   *string `json:"context"`
}

// selectors are the fields of which an entry sets exactly one.
const selectors = "target, variable, directive or ignored"

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent, one that sets no selector or
// two, a key or a context its selector does not take, and a name or a
// key that does not parse. wire's strict decode refuses a member the kind
// does not declare, one in another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	set := slices.DeleteFunc([]*string{r.Target, r.Variable, r.Directive, r.Ignored}, func(p *string) bool { return p == nil })
	if len(set) != 1 {
		return spec{}, fmt.Errorf("set one of %s", selectors)
	}
	return r.spec()
}

// spec is the spec of r, which sets one selector.
func (r rawSpec) spec() (spec, error) {
	if r.Context != nil && (r.Ignored == nil || *r.Ignored != "copies") {
		return spec{}, errors.New("context is for ignored: copies alone")
	}
	switch {
	case r.Target != nil:
		return bakeSpec(modeTarget, *r.Target, r.Key)
	case r.Variable != nil:
		return bakeSpec(modeVariable, *r.Variable, r.Key)
	case r.Key != nil:
		return spec{}, errors.New("key is for target and variable alone")
	case r.Directive != nil:
		return directiveSpec(*r.Directive)
	}
	return ignoredSpec(*r.Ignored, r.Context)
}

// bakeSpec is the spec of a target or a variable named name, "*" for every
// one, with the steps of key, which a target needs and a variable may
// leave out. A target's key starts at an attribute bake reads that the
// plugin selects (readAttrs).
func bakeSpec(m mode, name string, key *string) (spec, error) {
	s := spec{mode: m, name: name}
	if name != "*" && !targetName.MatchString(name) {
		return spec{}, fmt.Errorf("%s %s is no name bake takes; write letters, digits, _ and -, or \"*\" for every one", m.noun(), strconv.Quote(name))
	}
	if key == nil {
		if m == modeTarget {
			return spec{}, fmt.Errorf("key is required with target; name an attribute, such as tags[*] or args.VERSION, one of %s", strings.Join(readAttrNames(), ", "))
		}
		return s, nil
	}
	steps, err := keys.Parse(*key)
	if err != nil {
		return spec{}, err
	}
	if m == modeTarget {
		if first := steps[0]; first.Kind != pathstep.Name || readAttrs[first.Name] == 0 {
			return spec{}, fmt.Errorf("key %s starts at no attribute the kind reads; start it at one of %s", strconv.Quote(*key), strings.Join(readAttrNames(), ", "))
		}
	}
	s.steps = steps
	return s, nil
}

// directives are the parser directives BuildKit reads.
var directives = []string{"syntax", "escape", "check"}

// directiveSpec is the spec of the directive name, in any case as BuildKit
// takes it, or "*" for every one.
func directiveSpec(name string) (spec, error) {
	lower := strings.ToLower(name)
	if lower != "*" && !slices.Contains(directives, lower) {
		return spec{}, fmt.Errorf("directive %s is none BuildKit reads; write one of %s, or \"*\" for every one", strconv.Quote(name), strings.Join(directives, ", "))
	}
	return spec{mode: modeDirective, name: lower}, nil
}

// ignoredSpec is the spec of ignored: patterns or copies, the latter with
// the directory of its build context.
func ignoredSpec(what string, context *string) (spec, error) {
	switch what {
	case "patterns":
		return spec{mode: modePatterns}, nil
	case "copies":
		s := spec{mode: modeCopies}
		if context != nil {
			c := strings.TrimSuffix(*context, "/")
			if err := wire.CheckPath(c); err != nil && c != "." {
				return spec{}, fmt.Errorf("context is %s; write a directory from the root, such as services/api, with / between names and no . or .. as a name", strconv.Quote(*context))
			}
			s.context = c
		}
		return s, nil
	}
	return spec{}, fmt.Errorf("ignored is %s; write patterns, the .dockerignore's patterns, or copies, each path a Dockerfile copies that its .dockerignore excludes", strconv.Quote(what))
}

// written is the spec as a build reply carries it, every default written
// out: a directive in lower case, and context "." for the root.
func (s spec) written() json.RawMessage {
	var w struct {
		Target    *string `json:"target,omitempty"`
		Variable  *string `json:"variable,omitempty"`
		Key       *string `json:"key,omitempty"`
		Directive *string `json:"directive,omitempty"`
		Ignored   *string `json:"ignored,omitempty"`
		Context   *string `json:"context,omitempty"`
	}
	name := s.name
	switch s.mode {
	case modeTarget:
		w.Target = &name
	case modeVariable:
		w.Variable = &name
	case modeDirective:
		w.Directive = &name
	case modePatterns:
		w.Ignored = ptr("patterns")
	case modeCopies:
		w.Ignored = ptr("copies")
		if s.context != "" {
			w.Context = ptr(s.context)
		}
	}
	if s.steps != nil {
		w.Key = ptr(keys.Text(s.steps))
	}
	out, _ := json.Marshal(w)
	return out
}

// ptr is a pointer to a copy of v.
func ptr[T any](v T) *T { return &v }

// noun is what the mode names, as a message writes it.
func (m mode) noun() string {
	if m == modeVariable {
		return "variable"
	}
	return "target"
}

// fans reports whether the spec may select many values, each of which
// then names the steps it took: a name of "*", or a key with [*].
func (s spec) fans() bool {
	if s.name == "*" {
		return true
	}
	return slices.ContainsFunc(s.steps, func(st pathstep.Step) bool { return st.Kind == pathstep.All })
}

// keys is the grammar of a key, whose names are written as a bake
// attribute, an argument's name and a context's name are: letters, digits,
// _ and -, any other name in quotes.
var keys = pathstep.Grammar{
	Noun:    "key",
	Empty:   `key is ""; name an attribute, such as tags[*] or args.VERSION`,
	Example: "BUILDKIT_INLINE_CACHE",
	Name:    pathstep.Word,
}

// atKey is " at the key" and the spec's key, for a message, or "" when it
// has none.
func (s spec) atKey() string {
	if len(s.steps) == 0 {
		return ""
	}
	return " at the key " + keys.Text(s.steps)
}

// nothing is why the spec found no value in files.
func (s spec) nothing(files []wire.File) string {
	in := serve.FilesText(files)
	what := "every one"
	if s.name != "*" {
		what = strconv.Quote(s.name)
	}
	switch s.mode {
	case modeTarget:
		return fmt.Sprintf("no target of %s, %s, sets a value at the key %s", in, what, keys.Text(s.steps))
	case modeVariable:
		return fmt.Sprintf("no variable of %s, %s, has a value%s", in, what, s.atKey())
	case modeDirective:
		return fmt.Sprintf("%s sets no parser directive, %s", in, what)
	case modePatterns:
		return in + " holds no pattern"
	default:
	}
	if len(files) > 0 {
		in = files[0].Path
	}
	return "the ignore file of the build excludes nothing that " + in + " copies from its build context"
}
