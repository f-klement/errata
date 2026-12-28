package cue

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

// spec is one entry of the cue kind: the path to read in the evaluated
// value, the tags the pipeline passes with -t, and the directories, from
// the top of the repository, of the packages the entry's files import.
// tagsSet records whether the entry gives tags at all: a file that uses
// @if or @tag is read only when it does.
type spec struct {
	path    string
	sel     evaltree.Selector
	tags    []string
	tagsSet bool
	imports []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path    *string   `json:"path"`
	Tags    *[]string `json:"tags,omitempty"`
	Imports []string  `json:"imports,omitempty"`
}

// maxTags is the most tags an entry may give.
const maxTags = 256

// maxImports is the most directories imports may name. Each adds a search
// of four paths, and an entry's searches name at most wire.MaxCandidates
// paths together.
const maxImports = 64

// tag is a -t argument as the cue command takes it: a key, a CUE
// identifier, alone for a tag @if reads or a shorthand, or with = and a
// value for one @tag injects.
var tag = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*(=.*)?$`)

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
	s := spec{path: *r.Path, sel: sel, imports: r.Imports}
	if r.Tags != nil {
		s.tags, s.tagsSet = *r.Tags, true
		if err := checkTags(s.tags); err != nil {
			return spec{}, err
		}
	}
	if err := checkImports(r.Imports); err != nil {
		return spec{}, err
	}
	return s, nil
}

// checkTags refuses tags the cue command would not take: more than
// maxTags, one twice, or one that is not a key, alone or with = and a
// value.
func checkTags(tags []string) error {
	if len(tags) > maxTags {
		return fmt.Errorf("tags gives %d tags, more than %d", len(tags), maxTags)
	}
	for i, t := range tags {
		if !tag.MatchString(t) {
			return fmt.Errorf("tags: %s is no -t argument: write a key, such as debug, or a key and its value, such as env=prod", strconv.Quote(t))
		}
		if slices.Contains(tags[:i], t) {
			return fmt.Errorf("tags gives %s twice", strconv.Quote(t))
		}
	}
	return nil
}

// checkImports refuses import directories errata cannot search: more than
// maxImports, one twice, or one that is not names joined by / inside the
// repository with no *, or . for its top.
func checkImports(dirs []string) error {
	if len(dirs) > maxImports {
		return fmt.Errorf("imports names %d directories, more than %d", len(dirs), maxImports)
	}
	for i, d := range dirs {
		if d != "." {
			if err := evaltree.CheckPattern(d); err != nil {
				return fmt.Errorf("imports: %s %w; write the directory of a package from the top of the repository, such as schemas/k8s, or . for the top", strconv.Quote(d), err)
			}
		}
		if slices.Contains([]byte(d), '*') {
			return fmt.Errorf("imports: %s holds a *, and an import names a directory, not a pattern", strconv.Quote(d))
		}
		if slices.Contains(dirs[:i], d) {
			return fmt.Errorf("imports names %s twice", strconv.Quote(d))
		}
	}
	return nil
}

// The names a package's search looks at in each directory from where it
// starts up to the module's root: the module's files, and every CUE file.
const (
	moduleFile = "cue.mod/module.cue"
	localFile  = "cue.mod/local-module.cue"
	cueFiles   = "*.cue"
	modDir     = "cue.mod"
)

// throughModule is a name no file has, since it runs through the module's
// file: errata names that module.cue in not_dirs for the walk that tried
// it there. Only the entry's own search names it, so not_dirs names a
// module.cue only where that walk reached it (checkRoot).
const throughModule = moduleFile + "/errata-walk-reached"

// packageSearch is the search of the package in dir, nil for the entry's
// own directory: what the cue command reads to load it, the CUE files of
// dir and of each directory above it, and the module's files, up to the
// directory that holds the module's cue.mod, where it stops.
func packageSearch(dir *string) wire.Search {
	return wire.Search{Dir: dir, Names: []string{moduleFile, localFile}, Patterns: []string{cueFiles}, Up: true, Stop: []string{modDir}}
}

// searches are the searches of s's entry: its own package's, which also
// names throughModule, then the package of each directory of imports.
func (s spec) searches() []wire.Search {
	own := packageSearch(nil)
	own.Names = append(own.Names, throughModule)
	out := []wire.Search{own}
	for _, d := range s.imports {
		out = append(out, packageSearch(&d))
	}
	return out
}

// searched is the record of the paths s's searches looked at, for an entry
// whose file is in the directory dir: in dir and each directory above it,
// and in each import directory and each directory above it, the module's
// files and the pattern of CUE files. A walk stops at the directory that
// holds a cue.mod, but the cue command never looks above it either.
func (s spec) searched(dir string) evaltree.Searched {
	r := evaltree.NewSearched()
	for _, start := range append([]string{dir}, s.imports...) {
		for d := start; ; d = path.Dir(d) {
			r.Add(path.Join(d, moduleFile), path.Join(d, localFile), path.Join(d, cueFiles))
			if d == "." {
				break
			}
		}
	}
	return r
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	r := rawSpec{Path: &s.path, Imports: s.imports}
	if s.tagsSet {
		tags := s.tags
		if tags == nil {
			tags = []string{}
		}
		r.Tags = &tags
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}
