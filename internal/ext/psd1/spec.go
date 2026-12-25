package psd1

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the psd1 kind: the path it selects, and whether
// each node selected is read as a module specification.
type spec struct {
	steps  []pathstep.Step
	module bool
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path *string `json:"path"`
	As   *string `json:"as"`
}

// asModule is the one value as takes.
const asModule = "module"

// moduleFields are the fields of a module record, sorted by name as a
// built in kind's record fields are.
var moduleFields = []string{"MaximumVersion", "ModuleName", "ModuleVersion", "RequiredVersion"}

// paths is the grammar of a path: names of letters, digits, _ and -
// after a dot, any other key in quotes in brackets, an index and [*].
var paths = pathstep.Grammar{
	Noun:    "path",
	Empty:   `path is ""; name a key, such as ModuleVersion or PrivateData.PSData.Tags[*]`,
	Example: "PSDeploy.Version",
	Name:    pathstep.Word,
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
	if r.Path == nil {
		return spec{}, errors.New("path is required: the key to read, such as ModuleVersion or PrivateData.PSData.Tags[*]")
	}
	steps, err := paths.Parse(*r.Path)
	if err != nil {
		return spec{}, err
	}
	s := spec{steps: steps}
	if r.As != nil {
		if *r.As != asModule {
			return spec{}, fmt.Errorf("as is %s; write module to read each node as a module specification, or leave it out", strconv.Quote(*r.As))
		}
		s.module = true
	}
	return s, nil
}

// written is the spec as a build reply carries it: the path written one
// way, so two entries that read one place are one place, and as only
// when it is set.
func (s spec) written() json.RawMessage {
	w := struct {
		Path string `json:"path"`
		As   string `json:"as,omitempty"`
	}{Path: paths.Text(s.steps)}
	if s.module {
		w.As = asModule
	}
	out, _ := json.Marshal(w)
	return out
}

// description is what an entry of the spec returns: values that may be
// not literal, each a record of moduleFields when the spec reads modules.
func (s spec) description() wire.Description {
	d := wire.Description{Label: s.label(), NotLiteral: true}
	if s.module {
		d.Shape, d.Fields = wire.ShapeRecord, slices.Clone(moduleFields)
	}
	return d
}

// label is the kind as a message names it, with the path.
func (s spec) label() string {
	l := Name + ", path " + paths.Text(s.steps)
	if s.module {
		l += " as module"
	}
	return l
}

// noValue is why the spec found no value in files.
func (s spec) noValue(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	return "nothing in " + in + " matches the path " + paths.Text(s.steps)
}
