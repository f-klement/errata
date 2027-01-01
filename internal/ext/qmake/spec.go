package qmake

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// configVariable is the variable qmake's features rewrite after the
// project.
const configVariable = "CONFIG"

// spec is one entry of the qmake kind: the variable whose list it reads.
type spec struct {
	variable string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Variable *string `json:"variable"`
}

// variableName is a variable's name as qmake's parser reads one before an
// assignment's operator.
var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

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
	case r.Variable == nil:
		return spec{}, errors.New("variable is required: the variable whose list the entry reads, such as VERSION")
	case !variableName.MatchString(*r.Variable):
		return spec{}, fmt.Errorf("variable is %s, which is no name of a qmake variable: a letter or _, then letters, digits, _ and dots", strconv.Quote(*r.Variable))
	}
	return spec{variable: *r.Variable}, nil
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Variable string `json:"variable"`
	}{s.variable})
	return out
}

// label is the kind as a message names it, with the variable.
func (s spec) label() string { return "qmake, " + s.variable }

// noValue is why the spec found no value in the project at file.
func (s spec) noValue(file string) string {
	return file + " and the files it includes leave " + s.variable + " empty, or set it only where qmake reads what errata does not; qmake may set it before or after the project"
}

// values are the elements of the variable's list once e has walked the
// project, each at its file and line, keyed by the variable, and not
// literal where a qmake run may not give it there. No element of CONFIG
// is literal: qmake's features read it after the project and add, remove
// and reorder its elements, so CONFIG = debug release ends without debug
// on qmake 5 and 6. Nor is an element of one of qmake's own variables
// (builtins): PWD = foo leaves PWD empty in qmake -E's dump.
func (s spec) values(e *evaluator) []wire.Value {
	v, ok := e.vars[s.variable]
	if !ok {
		return nil
	}
	out := []wire.Value{}
	for _, el := range v.elems {
		text, key := el.text, s.variable
		out = append(out, wire.Value{Text: &text, File: el.file, Line: el.line, Key: &key, NotLiteral: !el.lit || s.variable == configVariable || builtins[s.variable]})
	}
	return out
}
