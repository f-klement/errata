package jsdeps

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/check/acted"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the js-deps kind: the package whose versions it
// reads. A JSR package is named with its scope, @std/assert; its values
// carry the registry as their condition, so an npm and a JSR package of
// one name stay apart in a report.
type spec struct {
	name string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Name *string `json:"name"`
}

// maxName is the longest name that loads, in bytes, the dependency
// extractor's bound: the longest npm name is 214 bytes.
const maxName = 1024

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read: no
// name, or a name no package holds, as the dependency extractor refuses
// it. wire's strict decode refuses a member the kind does not declare.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	switch {
	case r.Name == nil || *r.Name == "":
		return spec{}, errors.New("name is required: write the package's name, such as zod or @std/assert")
	case len(*r.Name) > maxName:
		return spec{}, fmt.Errorf("name is %d bytes long, over the limit of %d", len(*r.Name), maxName)
	case strings.ContainsFunc(*r.Name, func(c rune) bool { return unicode.IsSpace(c) || acted.On(c) }):
		return spec{}, fmt.Errorf("name %q holds a blank or a character a terminal acts on, which no package's name holds", *r.Name)
	}
	return spec{name: *r.Name}, nil
}

// description is what the spec's values are: flat, some not literal, since
// a range such as workspace:* or an import of a URL names no version in
// the file.
func (s spec) description() wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Shape: wire.ShapeFlat, Fields: []string{}, Reads: []string{}}
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Name string `json:"name"`
	}{s.name})
	return out
}
