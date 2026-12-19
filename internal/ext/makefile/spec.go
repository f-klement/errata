package makefile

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

// spec is one entry of the make kind: the variable whose value it reads,
// or the target whose prerequisites or recipe lines it reads, exactly one
// of variable and target set; recipe, set with target alone, the pattern
// a recipe line must match; the dialect whose reading it asks for; and
// includes, the files the Makefile includes that errata is to send
// (checkIncludes).
type spec struct {
	variable string
	target   string
	recipe   *regexp.Regexp
	dialect  *dialect
	includes []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Variable *string  `json:"variable,omitempty"`
	Target   *string  `json:"target,omitempty"`
	Recipe   *string  `json:"recipe,omitempty"`
	Dialect  *string  `json:"dialect,omitempty"`
	Includes []string `json:"includes,omitempty"`
}

// maxIncludes is the most entries includes may hold: each is a path errata
// checks when the config loads, and its searches name at most
// wire.MaxCandidates paths together.
const maxIncludes = 64

// includeBytes are the bytes an entry of includes may not hold: ? [ ] are
// glob syntax a files: key reads and a search's pattern does not, and
// { } , are the bytes errata refuses in a root it searches. A \ errata's
// CheckPath refuses.
const includeBytes = "?[]{},"

// maxName is the longest variable or target name a spec may give.
const maxName = 256

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if err := checkSelector(r); err != nil {
		return spec{}, err
	}
	s := spec{dialect: &gnu, includes: r.Includes}
	if r.Dialect != nil {
		d, ok := dialects[*r.Dialect]
		if !ok {
			return spec{}, fmt.Errorf("dialect is %s, neither gnu nor bsd", strconv.Quote(*r.Dialect))
		}
		s.dialect = d
	}
	if r.Variable != nil {
		s.variable = *r.Variable
	} else {
		s.target = *r.Target
	}
	if r.Recipe != nil {
		re, err := regexp.Compile(*r.Recipe)
		if err != nil {
			return spec{}, fmt.Errorf("recipe %s is no regular expression: %w", strconv.Quote(*r.Recipe), err)
		}
		s.recipe = re
	}
	return s, checkIncludes(r.Includes)
}

// checkSelector refuses a spec that sets neither or both of variable and
// target, recipe without target, and a name make could not read as one.
func checkSelector(r rawSpec) error {
	switch {
	case (r.Variable == nil) == (r.Target == nil):
		return errors.New("set one of variable and target: variable: GOLANGCI_LINT_VERSION reads a variable's value, target: build the prerequisites of a target")
	case r.Recipe != nil && r.Target == nil:
		return errors.New("recipe reads the recipe lines of a target, so it needs target")
	case r.Variable != nil:
		return checkName("variable", *r.Variable)
	}
	return checkName("target", *r.Target)
}

// checkName refuses a name that is empty, longer than maxName, or holds a
// blank, a control character, a $, a # or a character make ends a name
// at: a name of the file never holds one, so the entry could match none.
func checkName(field, name string) error {
	if name == "" || len(name) > maxName {
		return fmt.Errorf("%s is %d bytes; give a name of 1 to %d bytes", field, len(name), maxName)
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("$#=:;", r) }) {
		return fmt.Errorf("%s %s holds a blank, a control character or one of $ # = : ;, which no name make reads holds", field, strconv.Quote(name))
	}
	return nil
}

// checkIncludes refuses includes that errata cannot search as written: more
// than maxIncludes entries, an entry twice, or one that is not a path from
// the top of the repository (includePath).
func checkIncludes(includes []string) error {
	if len(includes) > maxIncludes {
		return fmt.Errorf("includes names %d files, more than %d", len(includes), maxIncludes)
	}
	for i, e := range includes {
		if err := includePath(e); err != nil {
			return fmt.Errorf("includes: %s %w; write a path from the top of the repository, such as mk/common.mk, with a * in its last name alone, such as mk/*.mk", strconv.Quote(e), err)
		}
		if slices.Contains(includes[:i], e) {
			return fmt.Errorf("includes names %s twice", strconv.Quote(e))
		}
	}
	return nil
}

// includePath refuses e, an entry of includes, when it is not names joined
// by / from the top of the repository (wire.CheckPath: none empty, . or
// .., so it never leaves the repository), holds one of includeBytes, or
// holds a * before its last name, which a search's pattern cannot.
func includePath(e string) error {
	if err := wire.CheckPath(e); err != nil {
		return errors.New("is not names joined by / inside the repository, with no name empty, . or .. alone")
	}
	dir, _ := path.Split(e)
	switch {
	case strings.ContainsAny(e, includeBytes):
		return fmt.Errorf("holds %s, which errata does not take in a path it searches for", strconv.Quote(string(e[strings.IndexAny(e, includeBytes)])))
	case strings.Contains(dir, "*"):
		return errors.New("holds a * before its last name")
	}
	return nil
}

// searches are the searches of s's entry: the file names make reads before
// the entry's own when no -f names one, in the directory of the entry's
// file; for bmake the depend file it reads after them there (readDepend);
// and the files includes names, from the top of the repository: an entry
// without a * by its name, and one with a * as a pattern of its last name.
func (s spec) searches() []wire.Search {
	out := []wire.Search{{Names: slices.Clone(s.dialect.defaults)}}
	if s.dialect.depend {
		out = append(out, wire.Search{Names: []string{dependFile}})
	}
	if len(s.includes) == 0 {
		return out
	}
	top := "."
	inc := wire.Search{Dir: &top, Names: []string{}}
	for _, e := range s.includes {
		if strings.Contains(e, "*") {
			inc.Patterns = append(inc.Patterns, e)
		} else {
			inc.Names = append(inc.Names, e)
		}
	}
	return append(out, inc)
}

// listedPattern reports whether includes lists the pattern p, or an entry
// of one * in p's directory whose text before and after the * p's own
// name starts and ends with, outside its wildcards, so every file p
// matches is one errata sends.
func (s spec) listedPattern(p string) bool {
	for _, e := range s.includes {
		if e == p || path.Dir(e) == path.Dir(p) && covers(path.Base(e), path.Base(p)) {
			return true
		}
	}
	return false
}

// covers reports whether every name the pattern p matches matches e, a
// name with one *.
func covers(e, p string) bool {
	pre, suf, ok := strings.Cut(e, "*")
	if !ok || strings.Contains(suf, "*") || len(p) < len(pre)+len(suf) {
		return false
	}
	fixed := p[:len(pre)] + p[len(p)-len(suf):]
	return strings.HasPrefix(p, pre) && strings.HasSuffix(p, suf) && !strings.ContainsAny(fixed, "*?[\\")
}

// listed reports whether includes names f: an entry is f, or matches it
// with each * standing for any run of bytes but /. includePath leaves no
// byte path.Match reads as syntax other than *, so it matches as errata's
// search does.
func (s spec) listed(f string) bool {
	for _, e := range s.includes {
		if ok, _ := path.Match(e, f); ok {
			return true
		}
	}
	return false
}

// written is s as the build reply writes it out, its dialect written.
func (s spec) written() json.RawMessage {
	r := rawSpec{Dialect: &s.dialect.name, Includes: s.includes}
	if s.variable != "" {
		r.Variable = &s.variable
	} else {
		r.Target = &s.target
	}
	if s.recipe != nil {
		re := s.recipe.String()
		r.Recipe = &re
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}
