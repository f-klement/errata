package jsonnet

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the jsonnet kind: the path to read in the
// evaluated value, the -J directories in the order a command line writes
// them, the imports errata is to search for, and the top-level arguments
// and external variables the pipeline passes. tlaSet records whether the
// entry gives tla at all: a file whose top level is a function is read
// only when it does.
type spec struct {
	path    string
	sel     evaltree.Selector
	jpath   []string
	imports []string
	tla     []wire.KeyValue
	tlaSet  bool
	extVars []wire.KeyValue
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path    *string          `json:"path"`
	Jpath   []string         `json:"jpath,omitempty"`
	Imports []string         `json:"imports,omitempty"`
	Tla     *[]wire.KeyValue `json:"tla,omitempty"`
	ExtVars *[]wire.KeyValue `json:"ext_vars,omitempty"`
}

// maxJpath is the most -J directories an entry may give. Each adds three
// patterns to the entry's searches, which name at most
// wire.MaxCandidates paths together.
const maxJpath = 64

// maxArgs is the most top-level arguments or external variables an entry
// may give.
const maxArgs = 256

// identifier is a Jsonnet identifier, the name a top-level argument is
// passed by.
var identifier = regexp.MustCompile(`^[_a-zA-Z][_a-zA-Z0-9]*$`)

// keywords are Jsonnet's reserved words, which no parameter is named.
var keywords = []string{"assert", "else", "error", "false", "for", "function", "if", "import", "importstr", "importbin", "in", "local", "null", "tailstrict", "then", "self", "super", "true"}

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
		return spec{}, errors.New("path is required: the field of the evaluated value to read, such as spec.replicas")
	}
	sel, err := evaltree.Parse(*r.Path)
	if err != nil {
		return spec{}, err
	}
	s := spec{path: *r.Path, sel: sel, jpath: r.Jpath, imports: r.Imports}
	if err := checkJpath(r.Jpath); err != nil {
		return spec{}, err
	}
	if err := evaltree.CheckImports(r.Imports); err != nil {
		return spec{}, err
	}
	if err := s.args(r); err != nil {
		return spec{}, err
	}
	return s, nil
}

// args takes the top-level arguments and external variables of r into s,
// and refuses ones the kind cannot pass.
func (s *spec) args(r rawSpec) error {
	if r.Tla != nil {
		s.tla, s.tlaSet = *r.Tla, true
		if err := checkArgs("tla", s.tla, true); err != nil {
			return err
		}
	}
	if r.ExtVars != nil {
		s.extVars = *r.ExtVars
		return checkArgs("ext_vars", s.extVars, false)
	}
	return nil
}

// checkJpath refuses -J directories errata cannot search: more than
// maxJpath, one twice, or one that is not names joined by / inside the
// repository, or . for its top.
func checkJpath(dirs []string) error {
	if len(dirs) > maxJpath {
		return fmt.Errorf("jpath names %d directories, more than %d", len(dirs), maxJpath)
	}
	for i, d := range dirs {
		if d != "." {
			if err := evaltree.CheckPattern(d); err != nil {
				return fmt.Errorf("jpath: %s %w; write a directory from the top of the repository, such as vendor, or . for the top", strconv.Quote(d), err)
			}
		}
		if containsStar(d) {
			return fmt.Errorf("jpath: %s holds a *, and a -J directory is a directory, not a pattern", strconv.Quote(d))
		}
		if slices.Contains(dirs[:i], d) {
			return fmt.Errorf("jpath names %s twice", strconv.Quote(d))
		}
	}
	return nil
}

// containsStar reports whether s holds a *.
func containsStar(s string) bool { return slices.Contains([]byte(s), '*') }

// checkArgs refuses the arguments of field: more than maxArgs, a name
// twice, and, for top-level arguments (ident), a name that is no Jsonnet
// identifier, since the plugin passes each by its name.
func checkArgs(field string, args []wire.KeyValue, ident bool) error {
	if len(args) > maxArgs {
		return fmt.Errorf("%s gives %d values, more than %d", field, len(args), maxArgs)
	}
	for i, a := range args {
		if ident && (!identifier.MatchString(a.Key) || slices.Contains(keywords, a.Key)) {
			return fmt.Errorf("%s: %s is no parameter name: a top-level argument is named by a Jsonnet identifier, such as cluster", field, strconv.Quote(a.Key))
		}
		if slices.ContainsFunc(args[:i], func(b wire.KeyValue) bool { return b.Key == a.Key }) {
			return fmt.Errorf("%s gives %s twice", field, strconv.Quote(a.Key))
		}
	}
	return nil
}

// codeExts are the names of the files a Jsonnet tree imports most: the
// patterns the plugin searches each directory it knows imports start from
// with, so an import there that the request lacks is a file the
// repository lacks.
var codeExts = []string{"*.jsonnet", "*.libsonnet", "*.json"}

// searches are the searches of s's entry: the code files beside the
// entry's file, the code files of each -J directory and each entry of
// imports, those from the top of the repository, each pattern once. Each
// folds case, so errata sends a file that differs from a candidate in case
// alone, which the import of that candidate cannot then read
// (importer.try).
func (s spec) searches() []wire.Search {
	out := []wire.Search{{Names: []string{}, Patterns: slices.Clone(codeExts), Fold: true}}
	var top []string
	for _, d := range s.jpath {
		for _, e := range codeExts {
			top = appendNew(top, path.Join(d, e))
		}
	}
	for _, e := range s.imports {
		top = appendNew(top, e)
	}
	return append(out, evaltree.Searches(top)...)
}

// appendNew appends e to list unless list holds it.
func appendNew(list []string, e string) []string {
	if slices.Contains(list, e) {
		return list
	}
	return append(list, e)
}

// searched is the record of the paths s's searches looked at, for an entry
// whose file is in the directory dir.
func (s spec) searched(dir string) evaltree.Searched {
	r := evaltree.NewSearched(s.imports...)
	for _, e := range codeExts {
		r.Add(path.Join(dir, e))
		for _, d := range s.jpath {
			r.Add(path.Join(d, e))
		}
	}
	return r
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	r := rawSpec{Path: &s.path, Jpath: s.jpath, Imports: s.imports}
	if s.tlaSet {
		tla := s.tla
		if tla == nil {
			tla = []wire.KeyValue{}
		}
		r.Tla = &tla
	}
	if s.extVars != nil {
		r.ExtVars = &s.extVars
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}
