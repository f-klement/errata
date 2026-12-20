package hcl

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the hcl kind: the path of steps that selects its
// values.
type spec struct {
	steps []step
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path *string `json:"path"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or whose path does not parse.
// wire's strict decode refuses a member the kind does not declare, one in
// another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required")
	}
	steps, err := parsePath(*r.Path)
	return spec{steps: steps}, err
}

// written is the spec as a build reply carries it: its path written one
// way, so two entries that select one place are one place.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path string `json:"path"`
	}{pathText(s.steps)})
	return out
}

// fans reports whether the path holds [*], so it may select many values,
// each of which then names the steps it took.
func (s spec) fans() bool {
	for _, st := range s.steps {
		if st.kind == stepAll {
			return true
		}
	}
	return false
}

// nothing is why the spec found no value in files: nothing matches its
// path.
func (s spec) nothing(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	return "nothing in " + in + " matches the path " + pathText(s.steps)
}

// stepKind is what a step of a path selects.
type stepKind = pathstep.Kind

const (
	stepName  = pathstep.Name  // a block type, a label, an attribute or a key, by name
	stepIndex = pathstep.Index // an element of a list, by its index from 0
	stepAll   = pathstep.All   // [*]: every label, every attribute, every key or every element
)

// step is one step of a path.
type step struct {
	kind  stepKind
	name  string
	index int
}

// named reports whether st is a name step that names name.
func (st step) named(name string) bool { return st.kind == stepName && st.name == name }

// paths is the grammar of a path, whose names are written as HCL writes an
// identifier.
var paths = pathstep.Grammar{
	Noun:    "path",
	Empty:   `path is ""; name an attribute, such as variable.region.default`,
	Example: "web",
	Name:    ident,
}

// parsePath reads a path: steps after one another, each a name after a
// dot (the first without one), a quoted name, an index or [*] in brackets:
// resource.aws_instance["web"].tags.Name, ingress[*].from_port. A path
// that does not parse is refused, naming the column where it stops.
func parsePath(text string) ([]step, error) {
	steps, err := paths.Parse(text)
	return fromSteps(steps), err
}

// ident reads the name that starts at byte i of text: a letter or _, then
// letters, digits, _ and -, as HCL writes an identifier.
func ident(text string, i int) (int, error) {
	rest := text[i:]
	if first, _ := utf8.DecodeRuneInString(rest); !identRune(first, true) {
		return i, errors.New(`a name starts with a letter or _; write ["..."] for a label or a key that does not`)
	}
	n := strings.IndexFunc(rest, func(r rune) bool { return !identRune(r, false) })
	if n == -1 {
		n = len(rest)
	}
	return i + n, nil
}

// identRune reports whether r may stand in an identifier, first or later.
func identRune(r rune, first bool) bool {
	if unicode.IsLetter(r) || r == '_' {
		return true
	}
	return !first && (unicode.IsDigit(r) || r == '-')
}

// pathText writes steps as a path, one way for each: a name that is an
// identifier after a dot, any other name in double quotes.
func pathText(steps []step) string { return paths.Text(toSteps(steps)) }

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
