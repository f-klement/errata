package cmake

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// How a command takes the spec's name.
const (
	noName        = iota // the command has no name to choose a call by
	needsName            // the name is the variable the call sets, and required
	choosesByName        // the name, when given, chooses the calls by their first argument
)

// command is a command the kind reads: its name as CMake's documentation
// spells it, the arguments of it the kind reads, and how it takes a name.
type command struct {
	args []string
	name int
	// fold says the name compares in any case, as FetchContent lowers a
	// content's name.
	fold bool
}

// commands are the commands the kind reads, by their name.
var commands = map[string]command{
	"project":                {args: []string{"NAME", "VERSION", "DESCRIPTION", "HOMEPAGE_URL"}},
	"cmake_minimum_required": {args: []string{"VERSION"}},
	"set":                    {args: []string{"VALUE"}, name: needsName},
	"option":                 {args: []string{"VALUE", "HELP"}, name: needsName},
	"find_package":           {args: []string{"NAME", "VERSION", "COMPONENTS", "OPTIONAL_COMPONENTS"}, name: choosesByName},
	"FetchContent_Declare":   {args: []string{"NAME", "GIT_REPOSITORY", "GIT_TAG", "URL", "URL_HASH"}, name: choosesByName, fold: true},
}

// spec is one entry of the cmake kind: the command whose calls it reads,
// the argument of each call, and the name that chooses the calls, or ""
// for every call; or, in place of all three, the configure preset of a
// presets file it reads and the field of it.
type spec struct {
	command string
	arg     string
	name    string
	preset  string
	field   string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Command *string `json:"command"`
	Arg     *string `json:"arg"`
	Name    *string `json:"name"`
	Preset  *string `json:"preset"`
	Field   *string `json:"field"`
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
	if r.Preset != nil || r.Field != nil {
		return presetSpec(r)
	}
	return commandSpec(r)
}

// commandSpec is the spec of r, which names a command and not a preset.
func commandSpec(r rawSpec) (spec, error) {
	if r.Command == nil {
		return spec{}, errors.New("command is required: the command whose calls the entry reads, such as project, or preset and field for a configure preset")
	}
	c, ok := commands[*r.Command]
	if !ok {
		return spec{}, fmt.Errorf("command is %s, which the kind does not read; write one of %s", strconv.Quote(*r.Command), strings.Join(commandNames(), ", "))
	}
	s := spec{command: *r.Command}
	switch {
	case r.Arg == nil && len(c.args) > 1:
		return spec{}, fmt.Errorf("arg is required for %s: write one of %s", s.command, strings.Join(c.args, ", "))
	case r.Arg == nil:
		s.arg = c.args[0]
	case !slices.Contains(c.args, *r.Arg):
		return spec{}, fmt.Errorf("arg is %s, which %s does not have or the kind does not read; write one of %s", strconv.Quote(*r.Arg), s.command, strings.Join(c.args, ", "))
	default:
		s.arg = *r.Arg
	}
	return s.withName(c, r.Name)
}

// presetSpec is the spec of r, which names a configure preset: its name
// and a field the kind reads, and no command, argument or name.
func presetSpec(r rawSpec) (spec, error) {
	switch {
	case r.Command != nil || r.Arg != nil || r.Name != nil:
		return spec{}, errors.New("preset and field read a configure preset, and command, arg and name a call; write one or the other")
	case r.Preset == nil:
		return spec{}, errors.New("preset is required with field: the name of the configure preset to read")
	case *r.Preset == "" || strings.ContainsFunc(*r.Preset, actedOn):
		return spec{}, fmt.Errorf("preset is %s; write the name of a configure preset", strconv.Quote(*r.Preset))
	}
	field, err := checkField(r.Field)
	if err != nil {
		return spec{}, err
	}
	if strings.ContainsFunc(field, actedOn) {
		return spec{}, fmt.Errorf("field %s holds a control character, a direction control or a line or paragraph separator", strconv.Quote(field))
	}
	return spec{preset: *r.Preset, field: field}, nil
}

// withName is s with the name a spec gives, which the command must take,
// and which a command that sets a variable requires.
func (s spec) withName(c command, name *string) (spec, error) {
	switch {
	case name == nil && c.name == needsName:
		return spec{}, fmt.Errorf("name is required for %s: the variable whose calls the entry reads", s.command)
	case name == nil:
		return s, nil
	case c.name == noName:
		return spec{}, fmt.Errorf("name is for a command whose calls a name chooses, and %s takes none", s.command)
	case *name == "":
		return spec{}, errors.New(`name is ""; write the first argument of the calls to read`)
	case strings.ContainsFunc(*name, actedOn):
		return spec{}, fmt.Errorf("name %s holds a control character, a direction control or a line or paragraph separator", strconv.Quote(*name))
	}
	s.name = *name
	return s, nil
}

// actedOn reports whether r is a rune errata refuses in a build reply's
// label (check.ActedOn there): a control character, a direction control,
// or a line or paragraph separator. The label names the name, so a spec whose
// name holds one is refused here, saying what to write; serve would
// refuse the entry too, with errata's reason alone.
func actedOn(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// commandNames are the commands the kind reads, sorted.
func commandNames() []string {
	out := make([]string, 0, len(commands))
	for n := range commands {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// written is the spec as a build reply carries it: the argument always,
// and name only when it gives one.
func (s spec) written() json.RawMessage {
	if s.preset != "" {
		out, _ := json.Marshal(struct {
			Preset string `json:"preset"`
			Field  string `json:"field"`
		}{s.preset, s.field})
		return out
	}
	out, _ := json.Marshal(struct {
		Command string `json:"command"`
		Arg     string `json:"arg"`
		Name    string `json:"name,omitempty"`
	}{s.command, s.arg, s.name})
	return out
}

// label is the kind as a message names it, with the command, the argument
// and the name.
func (s spec) label() string {
	if s.preset != "" {
		return "cmake, configure preset " + s.preset + ", " + s.field
	}
	l := "cmake, " + s.command + " " + s.arg
	if s.name != "" {
		l += ", name " + s.name
	}
	return l
}

// noValue is why the spec found no value in files.
func (s spec) noValue(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	of := "no call of " + s.command
	if s.name != "" {
		of += " for " + strconv.Quote(s.name)
	}
	return of + " in " + in + " gives a value of its " + s.arg + " argument"
}

// named reports whether a call's first argument, text, is the spec's
// name, in any case when the command folds it.
func (s spec) named(text string) bool {
	if commands[s.command].fold {
		return strings.EqualFold(text, s.name)
	}
	return text == s.name
}
