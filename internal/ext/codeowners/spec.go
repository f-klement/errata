package codeowners

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// forge is one forge the kind reads for: its name in a spec, as a message
// names it, and the paths it looks for its CODEOWNERS at, in the order it
// looks, reading the first one there is.
type forge struct {
	name, title string
	locations   []string
}

// GitHub looks in .github/, the root and docs/, in that order, and reads
// the first CODEOWNERS it finds (docs, About code owners, "CODEOWNERS file
// location"). GitLab looks in the root, docs/ and .gitlab/, in that order:
// Gitlab::CodeOwners::FILE_PATHS, whose blobs Repository#code_owners_blob
// takes the first of.
var (
	github = forge{name: "github", title: "GitHub", locations: []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"}}
	gitlab = forge{name: "gitlab", title: "GitLab", locations: []string{"CODEOWNERS", "docs/CODEOWNERS", ".gitlab/CODEOWNERS"}}
)

// spec is one entry of the codeowners kind: the path whose owners it
// reads, relative to the root with / between names and a / at its end for
// a directory, the forge whose reading it asks for, and whether only the
// owners of sections GitLab requires an approval from count.
type spec struct {
	path     string
	forge    forge
	required bool
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path     *string `json:"path"`
	Forge    *string `json:"forge"`
	Required *bool   `json:"required"`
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
		return spec{}, errors.New("path is required: the file, from the root, whose owners to read, or a directory with a / at its end")
	}
	if r.Forge == nil {
		return spec{}, errors.New("forge is required: github or gitlab, whose reading of CODEOWNERS to follow")
	}
	s := spec{path: *r.Path}
	switch *r.Forge {
	case github.name:
		s.forge = github
	case gitlab.name:
		s.forge = gitlab
	default:
		return spec{}, fmt.Errorf("forge is %s, neither github nor gitlab", strconv.Quote(*r.Forge))
	}
	if r.Required != nil {
		s.required = *r.Required
	}
	return s, s.check()
}

// check refuses a path that is not names joined by /, a directory's path
// on GitHub, and required on GitHub.
func (s spec) check() error {
	if err := checkPath(s.path); err != nil {
		return err
	}
	if s.forge.name != github.name {
		return nil
	}
	if strings.HasSuffix(s.path, "/") {
		return fmt.Errorf("path %s is a directory, and GitHub assigns owners to files alone; name a file in it", strconv.Quote(s.path))
	}
	if s.required {
		return errors.New("required reads GitLab's optional sections, and GitHub has none: every owner GitHub assigns counts")
	}
	return nil
}

// checkPath refuses a path that is not names joined by /, with one / at
// its end at most, none of them empty, . or .., or that holds a \, a
// control character or a blank outside ASCII: a forge matches a path of
// the repository, which such a path does not name, and errata refuses a
// file whose rules hold such a blank.
func checkPath(p string) error {
	q := strconv.Quote(p)
	if len(p) > wire.MaxPath {
		return fmt.Errorf("path is %d bytes, longer than %d", len(p), wire.MaxPath)
	}
	if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || r == '\\' || r > 0x7f && unicode.IsSpace(r) }) {
		return fmt.Errorf("path %s holds a \\, a control character or a blank outside ASCII; write names joined by /", q)
	}
	if !namesJoined(strings.TrimSuffix(p, "/")) {
		return fmt.Errorf("path %s is not names joined by / from the root, none of them empty, a . or a .. name", q)
	}
	return nil
}

// namesJoined reports whether p is names joined by /, none of them empty,
// . or ...
func namesJoined(p string) bool {
	for name := range strings.SplitSeq(p, "/") {
		if name == "" || name == "." || name == ".." {
			return false
		}
	}
	return true
}

// written is the spec as a build reply carries it, required written out.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path     string `json:"path"`
		Forge    string `json:"forge"`
		Required bool   `json:"required"`
	}{s.path, s.forge.name, s.required})
	return out
}
