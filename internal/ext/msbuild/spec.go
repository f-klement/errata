package msbuild

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the msbuild kind: the property whose value it
// returns, or the package whose version it returns, exactly one of them
// set; and imports, the files the project imports by its own Import that
// errata is to send besides the implicit ones (checkImports).
type spec struct {
	property string
	pkg      string
	imports  []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Property *string  `json:"property,omitempty"`
	Package  *string  `json:"package,omitempty"`
	Imports  []string `json:"imports,omitempty"`
}

// maxImports is the most entries imports may hold: each is a path errata
// checks when the config loads, and its searches name at most
// wire.MaxCandidates paths together.
const maxImports = 64

// importBytes are the bytes an entry of imports may not hold: ? [ ] are
// glob syntax a files: key reads and a search's pattern does not, and
// { } , are the bytes errata refuses in a root it searches, which a tool
// may read as a glob; { } would also spell wire.FileToken. A \ errata's
// CheckPath refuses.
const importBytes = "?[]{},"

// propertyName is a name MSBuild takes for a property: a letter or _, then
// letters, digits, _ and -, as XML names an element MSBuild reads.
var propertyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,255}$`)

// packageID is a NuGet package id: letters, digits, ., _ and -, at most 100
// characters, as nuget.org takes one.
var packageID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)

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
	case (r.Property == nil) == (r.Package == nil):
		return spec{}, errors.New("set one of property and package: property: Version returns a property's value, package: Newtonsoft.Json a package's version")
	case r.Property != nil && !propertyName.MatchString(*r.Property):
		return spec{}, fmt.Errorf("property %s is no name MSBuild takes for a property: a letter or _, then letters, digits, _ and -", strconv.Quote(*r.Property))
	case r.Package != nil && !packageID.MatchString(*r.Package):
		return spec{}, fmt.Errorf("package %s is no NuGet package id: letters, digits, ., _ and -, at most 100", strconv.Quote(*r.Package))
	}
	if err := checkImports(r.Imports); err != nil {
		return spec{}, err
	}
	if r.Property != nil {
		return spec{property: *r.Property, imports: r.Imports}, nil
	}
	return spec{pkg: *r.Package, imports: r.Imports}, nil
}

// checkImports refuses imports that errata cannot search as written: more
// than maxImports entries, an entry twice, or one that is not a path from
// the top of the repository (importPath).
func checkImports(imports []string) error {
	if len(imports) > maxImports {
		return fmt.Errorf("imports names %d files, more than %d", len(imports), maxImports)
	}
	for i, e := range imports {
		if err := importPath(e); err != nil {
			return fmt.Errorf("imports: %s %w; write a path from the top of the repository, such as eng/Versions.props, with a * in its last name alone, such as eng/*.props", strconv.Quote(e), err)
		}
		if slices.Contains(imports[:i], e) {
			return fmt.Errorf("imports names %s twice", strconv.Quote(e))
		}
	}
	return nil
}

// importPath refuses e, an entry of imports, when it is not names joined
// by / from the top of the repository (wire.CheckPath: none empty, . or
// .., so it never leaves the repository), starts with a drive, holds one
// of importBytes, or holds a * before its last name, which a search's
// pattern cannot.
func importPath(e string) error {
	if err := wire.CheckPath(e); err != nil {
		return errors.New("is not names joined by / inside the repository, with no name empty, . or .. alone")
	}
	dir, _ := path.Split(e)
	switch {
	case len(e) > 1 && e[1] == ':':
		return errors.New("starts with a drive, outside the repository")
	case strings.ContainsAny(e, importBytes):
		return fmt.Errorf("holds %s, which errata does not take in a path it searches for", strconv.Quote(string(e[strings.IndexAny(e, importBytes)])))
	case strings.Contains(dir, "*"):
		return errors.New("holds a * before its last name")
	}
	return nil
}

// search is the search that has errata send the files imports names,
// each path from the top of the repository: an entry without a * by its
// name, and one with a * as a pattern that matches its last name. It does
// not fold, since MSBuild on Linux imports a path by its own bytes; a file
// the project names in another spelling is not sent, and its import is
// one the kind cannot read. ok is false when imports is empty.
func (s spec) search() (wire.Search, bool) {
	top := "."
	out := wire.Search{Dir: &top, Names: []string{}}
	for _, e := range s.imports {
		if strings.Contains(e, "*") {
			out.Patterns = append(out.Patterns, e)
		} else {
			out.Names = append(out.Names, e)
		}
	}
	return out, len(s.imports) > 0
}

// listed reports whether imports names f: an entry is f, or matches it
// with each * standing for any run of bytes but /. importPath leaves no
// byte path.Match reads as syntax other than *, so it matches as errata's
// search does.
func (s spec) listed(f string) bool {
	for _, e := range s.imports {
		if ok, _ := path.Match(e, f); ok {
			return true
		}
	}
	return false
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	r := rawSpec{Imports: s.imports}
	if s.property != "" {
		r.Property = &s.property
	} else {
		r.Package = &s.pkg
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // two strings always marshal
	return out
}

// what names what s selects, for a message.
func (s spec) what() string {
	if s.property != "" {
		return "the property " + s.property
	}
	return "the package " + s.pkg
}

// nothing is the no_value message when s selects nothing in files.
func (s spec) nothing(files []wire.File) string {
	verb := "references"
	if s.property != "" {
		verb = "sets"
	}
	return fmt.Sprintf("no project of %s %s %s", filesText(files), verb, s.what())
}
