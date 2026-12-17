package taskrunner

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// format is a task runner whose file a spec reads.
type format string

const (
	formatJust  format = "just"
	formatTask  format = "task"
	formatNinja format = "ninja"
)

// what is what a spec reads: a variable, which is a recipe's parameter
// under in for just; an env entry of a Taskfile; or a justfile's setting.
type what string

const (
	readVar     what = "var"
	readEnv     what = "env"
	readSetting what = "setting"
)

// spec is one entry of the taskrunner kind: the format of its files, what
// it reads and the name of it, the recipe, task or build edge whose view of
// it to read when in is set, and the files the entry sends only for others
// to import or include, which give no values of their own.
type spec struct {
	format  format
	what    what
	name    string
	in      string
	hasIn   bool
	context []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Format  *string   `json:"format"`
	Var     *string   `json:"var"`
	Env     *string   `json:"env"`
	Setting *string   `json:"setting"`
	In      *string   `json:"in"`
	Context *[]string `json:"context"`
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
	if r.Format == nil {
		return spec{}, errors.New("format is required: just, task or ninja, the tool whose files the entry reads")
	}
	s := spec{format: format(*r.Format)}
	if !slices.Contains([]format{formatJust, formatTask, formatNinja}, s.format) {
		return spec{}, fmt.Errorf("format is %s, none of just, task and ninja", strconv.Quote(*r.Format))
	}
	if err := s.pick(r); err != nil {
		return spec{}, err
	}
	if r.In != nil {
		s.in, s.hasIn = *r.In, true
	}
	if r.Context != nil {
		var err error
		if s.context, err = contextFiles(*r.Context); err != nil {
			return spec{}, err
		}
	}
	return s, s.check()
}

// contextFiles is the files context names, cleaned, refusing an empty
// name or one with a control character.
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

// pick sets what s reads from the one of var, env and setting r gives.
func (s *spec) pick(r rawSpec) error {
	var given []string
	for _, c := range []struct {
		w    what
		name *string
	}{{readVar, r.Var}, {readEnv, r.Env}, {readSetting, r.Setting}} {
		if c.name != nil {
			s.what, s.name = c.w, *c.name
			given = append(given, string(c.w))
		}
	}
	if len(given) != 1 {
		return fmt.Errorf("give one of var, env and setting, the name of what to read; the entry gives %d", len(given))
	}
	return nil
}

// check refuses what a format does not have and a name its tool could not
// bind.
func (s spec) check() error {
	switch {
	case s.what == readEnv && s.format != formatTask:
		return fmt.Errorf("env reads a Taskfile's env entries, and a %s file has none; read its variable with var", s.format)
	case s.what == readSetting && s.format != formatJust:
		return fmt.Errorf("setting reads a justfile's set statements, and a %s file has none", s.format)
	case s.what == readSetting && s.hasIn:
		return errors.New("a justfile's settings hold for every recipe; leave in out")
	case s.hasIn && s.in == "":
		return errors.New("in is empty; name the recipe, task or build output whose view to read, or leave in out")
	}
	return s.checkName()
}

// checkNinjaName refuses a name that is no ninja variable name, and an
// edge's $in, $out and $in_newline, which ninja computes.
func (s spec) checkNinjaName(q string) error {
	if !ninjaVarName(s.name) {
		return fmt.Errorf("var is %s, which is no ninja variable name: letters, digits, _, . and -", q)
	}
	if s.hasIn && slices.Contains([]string{"in", "out", "in_newline"}, s.name) {
		return fmt.Errorf("var %s of a build edge is the list of its paths, which ninja computes and the kind does not", q)
	}
	return nil
}

// checkName refuses a name the format's tool could not bind, so that no
// entry reads nothing for a misspelt name: just's identifiers, its
// settings, ninja's variable names, and a Taskfile's names, which are any
// text but an empty one.
func (s spec) checkName() error {
	q := strconv.Quote(s.name)
	switch {
	case s.what == readSetting:
		if !slices.Contains(justSettings, s.name) {
			return fmt.Errorf("setting is %s, none of just's settings: %s", q, strings.Join(justSettings, ", "))
		}
	case s.format == formatJust:
		if !justIdentifier(s.name) {
			return fmt.Errorf("var is %s, which is no just name: a letter or _, then letters, digits, _ and -", q)
		}
	case s.format == formatNinja:
		return s.checkNinjaName(q)
	case s.name == "" || strings.IndexFunc(s.name, unicode.IsControl) >= 0:
		return fmt.Errorf("%s is %s, which names no Taskfile variable", s.what, q)
	}
	return nil
}

// written is the spec as a build reply carries it, with context sorted.
func (s spec) written() json.RawMessage {
	m := map[string]any{"format": string(s.format), string(s.what): s.name}
	if s.hasIn {
		m["in"] = s.in
	}
	if s.context != nil {
		m["context"] = slices.Sorted(slices.Values(s.context))
	}
	out, _ := json.Marshal(m)
	return out
}

// subject names what s reads, for a message: "the variable version in the
// recipe build", "the env entry GOOS", "the setting dotenv-load".
func (s spec) subject() string {
	var b strings.Builder
	switch s.what {
	case readEnv:
		b.WriteString("the env entry ")
	case readSetting:
		b.WriteString("the setting ")
	default:
		if s.format == formatJust && s.hasIn {
			b.WriteString("the parameter ")
		} else {
			b.WriteString("the variable ")
		}
	}
	b.WriteString(s.name)
	if s.hasIn {
		b.WriteString(" " + map[format]string{formatJust: "of the recipe", formatTask: "in the task", formatNinja: "of the build edge of"}[s.format] + " " + s.in)
	}
	return b.String()
}

// nothing is the reason a request whose files set nothing the spec reads
// gives no value.
func (s spec) nothing(files []wire.File) string {
	var roots []string
	for _, f := range files {
		if !slices.Contains(s.context, path.Clean(f.Path)) {
			roots = append(roots, f.Path)
		}
	}
	if len(roots) == 0 {
		return "every file of the entry is context, so none gives a value; name the file to read under file or files and not under context"
	}
	where := roots[0]
	if len(roots) > 1 {
		where = "the " + strconv.Itoa(len(roots)) + " files"
	}
	return "nothing in " + where + " sets " + s.subject()
}
