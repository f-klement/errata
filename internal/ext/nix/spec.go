package nix

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the nix kind: the attribute path to read, in the
// file's value when let is false, or starting at a let binding of the
// file's top when let is true.
type spec struct {
	steps []step
	let   bool
}

// step is one name of a spec's path, or every attribute when all.
type step struct {
	name string
	all  bool
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path *string `json:"path"`
	Let  *string `json:"let"`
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
	case r.Path != nil && r.Let != nil:
		return spec{}, errors.New("path and let are both given; write one: path for an attribute of the file's value, let for a let binding at the file's top")
	case r.Path == nil && r.Let == nil:
		return spec{}, errors.New("path or let is required: the attribute path to read, such as inputs.nixpkgs.url, or the let binding, such as version")
	}
	key, text := "path", r.Path
	if r.Let != nil {
		key, text = "let", r.Let
	}
	steps, err := parsePath(*text)
	if err != nil {
		return spec{}, fmt.Errorf("%s %s: %w", key, strconv.Quote(*text), err)
	}
	return spec{steps: steps, let: r.Let != nil}, nil
}

// parsePath reads an attribute path: names joined by dots, each written as
// Nix writes an identifier, or in double quotes with \" and \\ for a quote
// and a backslash, or * for every attribute.
func parsePath(s string) ([]step, error) {
	if strings.ContainsFunc(s, actedOn) {
		return nil, errors.New("it holds a control character, a direction control or a line or paragraph separator")
	}
	var steps []step
	for i := 0; ; {
		st, n, err := pathStep(s, i)
		if err != nil {
			return nil, err
		}
		steps = append(steps, st)
		i += n
		if i == len(s) {
			return steps, nil
		}
		if s[i] != '.' {
			return nil, fmt.Errorf("%s at byte %d is no dot; join names with dots", strconv.Quote(s[i:i+1]), i)
		}
		i++
	}
}

// pathStep is the step of a path that starts at byte i of s, and its
// length.
func pathStep(s string, i int) (step, int, error) {
	switch {
	case i == len(s):
		return step{}, 0, errors.New("it ends where a name should be; write a name after each dot")
	case s[i] == '*':
		return step{all: true}, 1, nil
	case s[i] == '"':
		return quotedStep(s, i)
	}
	n := matchID([]byte(s), i)
	if n == 0 {
		return step{}, 0, fmt.Errorf("%s at byte %d starts no name; write an identifier, a name in double quotes or *", strconv.Quote(s[i:i+1]), i)
	}
	return step{name: s[i : i+n]}, n, nil
}

// quotedStep is the name in double quotes at byte i of s, and its length.
func quotedStep(s string, i int) (step, int, error) {
	var b strings.Builder
	for j := i + 1; j < len(s); j++ {
		switch {
		case s[j] == '"':
			return step{name: b.String()}, j + 1 - i, nil
		case s[j] == '\\' && j+1 < len(s):
			j++
			b.WriteByte(s[j])
		default:
			b.WriteByte(s[j])
		}
	}
	return step{}, 0, fmt.Errorf("the quote at byte %d is not closed", i)
}

// actedOn reports whether r is a rune errata refuses in a build reply's
// label (check.ActedOn there): a control character, a direction control,
// or a line or paragraph separator. The label names the path, so a spec
// whose path holds one is refused here, saying what to write; serve would
// refuse the entry too, with errata's reason alone.
func actedOn(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// written is the spec as a build reply carries it, its path written one
// way, so two spellings of one path read one place.
func (s spec) written() json.RawMessage {
	w := map[string]string{"path": s.path()}
	if s.let {
		w = map[string]string{"let": s.path()}
	}
	out, _ := json.Marshal(w)
	return out
}

// path is the spec's path, each name bare when it is an identifier and
// quoted otherwise.
func (s spec) path() string { return showSteps(s.steps) }

// showSteps is a path of steps as a spec writes it.
func showSteps(steps []step) string {
	parts := make([]string, len(steps))
	for i, st := range steps {
		parts[i] = "*"
		if !st.all {
			parts[i] = quoteName(st.name)
		}
	}
	return strings.Join(parts, ".")
}

// quoteName is name bare when it is an identifier, else in double quotes
// with its quotes and backslashes escaped.
func quoteName(name string) string {
	if name != "" && matchID([]byte(name), 0) == len(name) {
		return name
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(name) + `"`
}

// label is the kind as a message names it.
func (s spec) label() string {
	if s.let {
		return "nix, let " + s.path()
	}
	return "nix, path " + s.path()
}

// noValue is why the spec found no value in files.
func (s spec) noValue(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	if s.let {
		return "no let at the top of " + in + " binds " + s.path()
	}
	return "no attribute " + s.path() + " in the value of " + in
}
