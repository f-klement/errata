package jsonl

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the jsonl kind: the path read in each line's
// document, the top level members a document must hold (where), and what it
// hands over, as the json kind's as and fields say.
type spec struct {
	text      string
	path      core.Path
	where     []wire.KeyValue
	as        string
	fields    []wire.KeyValue
	maps      bool
	recordsOf []core.Field
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path   *string         `json:"path"`
	Where  []wire.KeyValue `json:"where"`
	As     *string         `json:"as"`
	Fields []wire.KeyValue `json:"fields"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice; the path, as and fields are checked as the
// json kind checks its own.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required; write $ for each line's whole document")
	}
	s := spec{text: *r.Path, where: r.Where, fields: r.Fields}
	if r.As != nil {
		s.as = *r.As
	}
	if err := s.check(); err != nil {
		return spec{}, err
	}
	return s, nil
}

// check reads the path, as and fields with core's checks, the json kind's,
// and refuses a where or a fields key written twice.
func (s *spec) check() error {
	var err error
	if s.path, err = core.CheckPath(Name, s.text); err != nil {
		return err
	}
	if s.maps, err = core.CheckAs(Name, s.as); err != nil {
		return err
	}
	if err := once("where names the member", s.where); err != nil {
		return err
	}
	if err := once("fields names the field", s.fields); err != nil {
		return err
	}
	s.recordsOf, err = core.CheckFields(Name, s.as, s.fieldMap())
	return err
}

// once refuses a key that kvs holds twice.
func once(what string, kvs []wire.KeyValue) error {
	for i, kv := range kvs {
		if slices.ContainsFunc(kvs[:i], func(o wire.KeyValue) bool { return o.Key == kv.Key }) {
			return fmt.Errorf("%s %s twice", what, strconv.Quote(kv.Key))
		}
	}
	return nil
}

// fieldMap is fields as the json kind takes them, nil when the spec sets
// none.
func (s spec) fieldMap() map[string]string {
	if s.fields == nil {
		return nil
	}
	m := make(map[string]string, len(s.fields))
	for _, kv := range s.fields {
		m[kv.Key] = kv.Value
	}
	return m
}

// description is what the spec's values are: literal, and flat, mappings or
// records as its as says, as the json kind describes its own.
func (s spec) description() wire.Description {
	_, names := core.TreeShape(s.as, s.fieldMap())
	if names == nil {
		names = []string{}
	}
	shape := wire.ShapeFlat
	switch s.as {
	case "map":
		shape = wire.ShapeMap
	case "record":
		shape = wire.ShapeRecord
	}
	return wire.Description{Label: Name, Shape: shape, Fields: names, Reads: []string{}}
}

// written is the spec as a build reply carries it: where, as and fields
// only when the spec sets them.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path   string          `json:"path"`
		Where  []wire.KeyValue `json:"where,omitempty"`
		As     string          `json:"as,omitempty"`
		Fields []wire.KeyValue `json:"fields,omitempty"`
	}{s.text, s.where, s.as, s.fields})
	return out
}

// condition is what the document of each value holds, as a report names it
// beside the place: each where member and its text, such as type=audit.
// It is empty for a spec with no where.
func (s spec) condition() string {
	parts := make([]string, len(s.where))
	for i, kv := range s.where {
		parts[i] = kv.Key + "=" + kv.Value
	}
	return strings.Join(parts, ", ")
}

// noDocument is why the spec found no value in files: no line's document
// matched its where.
func (s spec) noDocument(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	return "no line of " + in + " holds a document with " + s.condition()
}
