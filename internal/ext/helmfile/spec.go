package helmfile

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// what is the kind of thing a spec reads a field of.
type what string

const (
	readRelease     what = "release"
	readRepository  what = "repository"
	readEnvironment what = "environment"
)

// fieldsOf are the fields each kind of thing has, as the spec's field names
// them.
var fieldsOf = map[what][]string{
	readRelease:     {"chart", "version", "namespace", "values"},
	readRepository:  {"url"},
	readEnvironment: {"values"},
}

// spec is one entry of the helmfile kind: the release, repository or
// environment it reads, by name, the field of it, and the files the entry
// sends only as bases, which give no values of their own.
type spec struct {
	what    what
	name    string
	field   string
	context []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Release     *string   `json:"release"`
	Repository  *string   `json:"repository"`
	Environment *string   `json:"environment"`
	Field       *string   `json:"field"`
	Context     *[]string `json:"context"`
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
	var s spec
	if err := s.pick(r); err != nil {
		return spec{}, err
	}
	if r.Field == nil {
		return spec{}, fmt.Errorf("field is required: one of %s", strings.Join(fieldsOf[s.what], ", "))
	}
	s.field = *r.Field
	if !slices.Contains(fieldsOf[s.what], s.field) {
		return spec{}, fmt.Errorf("field is %s, which a %s has not: one of %s", strconv.Quote(s.field), s.what, strings.Join(fieldsOf[s.what], ", "))
	}
	if r.Context != nil {
		var err error
		if s.context, err = contextFiles(*r.Context); err != nil {
			return spec{}, err
		}
	}
	return s, nil
}

// pick sets what s reads, and its name, from the one of release,
// repository and environment r gives.
func (s *spec) pick(r rawSpec) error {
	var given []string
	for _, c := range []struct {
		w    what
		name *string
	}{{readRelease, r.Release}, {readRepository, r.Repository}, {readEnvironment, r.Environment}} {
		if c.name != nil {
			s.what, s.name = c.w, *c.name
			given = append(given, string(c.w))
		}
	}
	switch {
	case len(given) != 1:
		return fmt.Errorf("give one of release, repository and environment, the name of what to read; the entry gives %d", len(given))
	case s.name == "" || strings.IndexFunc(s.name, unicode.IsControl) >= 0 || strings.TrimSpace(s.name) != s.name:
		return fmt.Errorf("%s is %s, which names no %s: Helmfile trims a name of its white space", s.what, strconv.Quote(s.name), s.what)
	}
	return nil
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

// written is the spec as a build reply carries it, with context sorted.
func (s spec) written() json.RawMessage {
	m := map[string]any{string(s.what): s.name, "field": s.field}
	if s.context != nil {
		m["context"] = slices.Sorted(slices.Values(s.context))
	}
	out, _ := json.Marshal(m)
	return out
}

// subject names what s reads, for a message: "the version of the release
// web".
func (s spec) subject() string {
	return "the " + s.field + " of the " + string(s.what) + " " + s.name
}

// nothing is the reason a request whose files declare nothing the spec
// reads gives no value.
func (s spec) nothing(files []wire.File) string {
	var roots []string
	for _, f := range files {
		if !slices.Contains(s.context, path.Clean(f.Path)) {
			roots = append(roots, f.Path)
		}
	}
	if len(roots) == 0 {
		return "every file of the entry is context, so none gives a value; name the state file to read under file or files and not under context"
	}
	where := roots[0]
	if len(roots) > 1 {
		where = "the " + strconv.Itoa(len(roots)) + " files"
	}
	return "nothing in " + where + " declares " + s.subject()
}
