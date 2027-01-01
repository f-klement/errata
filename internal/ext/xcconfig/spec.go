package xcconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the xcconfig kind: the build setting it reads; the
// SDK, configuration and architecture a condition is matched against, each
// empty when the entry leaves it out; the directory Xcode last looks in for
// an include, the project's source root, empty when left out; and includes,
// the files errata is to send for the entry's includes (checkIncludes).
type spec struct {
	setting  string
	params   map[string]string // sdk, config and arch, as the entry gives them
	srcroot  string
	includes []string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Setting  *string  `json:"setting,omitempty"`
	SDK      *string  `json:"sdk,omitempty"`
	Config   *string  `json:"config,omitempty"`
	Arch     *string  `json:"arch,omitempty"`
	SrcRoot  *string  `json:"srcroot,omitempty"`
	Includes []string `json:"includes,omitempty"`
}

// maxIncludes is the most entries includes may hold: each is a pattern
// errata checks when the config loads, and its searches name at most
// wire.MaxCandidates paths together.
const maxIncludes = 64

// includeBytes are the bytes an entry of includes may not hold: ? [ ] are
// glob syntax a files: key reads and a search's pattern does not, and
// { } , are the bytes errata refuses in a root it searches. A \ errata's
// CheckPath refuses.
const includeBytes = "?[]{},"

// maxName is the longest setting name or parameter value a spec may give.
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
	if r.Setting == nil {
		return spec{}, errors.New("setting is required; name the build setting to read, such as MARKETING_VERSION")
	}
	if !isName(*r.Setting) || len(*r.Setting) > maxName {
		return spec{}, fmt.Errorf("setting %s is no build setting name an xcconfig assigns: a letter or _, then letters, digits and _, at most %d bytes", strconv.Quote(*r.Setting), maxName)
	}
	params, err := readParams(r)
	if err != nil {
		return spec{}, err
	}
	s := spec{setting: *r.Setting, params: params, includes: r.Includes}
	if r.SrcRoot != nil {
		if *r.SrcRoot != "." && wire.CheckPath(*r.SrcRoot) != nil {
			return spec{}, fmt.Errorf("srcroot %s is not names joined by / from the top of the repository, or . for the top", strconv.Quote(*r.SrcRoot))
		}
		s.srcroot = *r.SrcRoot
	}
	return s, checkIncludes(r.Includes)
}

// readParams are the condition parameters r gives, each checked.
func readParams(r rawSpec) (map[string]string, error) {
	params := map[string]string{}
	for _, p := range []struct {
		name  string
		value *string
	}{{"sdk", r.SDK}, {"config", r.Config}, {"arch", r.Arch}} {
		if p.value == nil {
			continue
		}
		if err := checkParam(p.name, *p.value); err != nil {
			return nil, err
		}
		if err := checkSDK(p.name, *p.value); err != nil {
			return nil, err
		}
		params[p.name] = *p.value
	}
	return params, nil
}

// checkParam refuses a condition parameter's value that is empty, longer
// than maxName, or holds a byte outside printable ASCII: Xcode compares a
// value with a condition's pattern as Swift compares characters, which
// takes canonically equivalent Unicode as equal where bytes differ.
func checkParam(name, value string) error {
	if value == "" || len(value) > maxName {
		return fmt.Errorf("%s is %d bytes; give 1 to %d", name, len(value), maxName)
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' }) {
		return fmt.Errorf("%s %s holds a byte outside printable ASCII", name, strconv.Quote(value))
	}
	return nil
}

// checkSDK refuses an sdk that is no SDK's canonical name, which ends in
// its version, such as iphoneos18.2. Xcode matches an [sdk=...] condition
// against the canonical name and then the SDK's fallback names, so the
// alias iphoneos, which xcodebuild -sdk takes, never matches
// [sdk=iphoneos] in Xcode as it would here, and what does match depends on
// fallback names errata cannot see.
func checkSDK(name, value string) error {
	if last := value[len(value)-1]; name == "sdk" && (last < '0' || last > '9') {
		return fmt.Errorf("sdk %s is no SDK's canonical name, which ends in its version; give the name xcodebuild -showsdks prints, such as iphoneos18.2", strconv.Quote(value))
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
			return fmt.Errorf("includes: %s %w; write a path from the top of the repository, such as Config/Base.xcconfig, with a * in its last name alone, such as Config/*.xcconfig", strconv.Quote(e), err)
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

// searches are the searches of s's entry: the files includes names, from
// the top of the repository, matched in any case as macOS matches a name,
// so a file Xcode would open there under another spelling is sent too and
// the reader can see it. An entry without includes searches nothing.
func (s spec) searches() []wire.Search {
	if len(s.includes) == 0 {
		return nil
	}
	top := "."
	return []wire.Search{{Dir: &top, Names: []string{}, Patterns: slices.Clone(s.includes), Fold: true}}
}

// listed reports whether includes names f: an entry is f, or matches it
// with each * standing for any run of bytes but /. includePath leaves no
// byte path.Match reads as syntax other than *, so it matches as errata's
// search does, which sends every file that matches.
func (s spec) listed(f string) bool {
	for _, e := range s.includes {
		if ok, _ := path.Match(e, f); ok {
			return true
		}
	}
	return false
}

// written is s as the build reply writes it out.
func (s spec) written() json.RawMessage {
	r := rawSpec{Setting: &s.setting, Includes: s.includes}
	if v, ok := s.params["sdk"]; ok {
		r.SDK = &v
	}
	if v, ok := s.params["config"]; ok {
		r.Config = &v
	}
	if v, ok := s.params["arch"]; ok {
		r.Arch = &v
	}
	if s.srcroot != "" {
		r.SrcRoot = &s.srcroot
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}

// isName reports whether n is a name an xcconfig assigns: a letter or _,
// then letters, digits and _ (MacroConfigFileParser's
// isValidMacroName1stChar and isValidMacroNameNthChar).
func isName(n string) bool {
	if n == "" {
		return false
	}
	for i := range len(n) {
		c := n[i]
		if !isNameByte(c) || i == 0 && c >= '0' && c <= '9' {
			return false
		}
	}
	return true
}

// isAlpha reports whether c is an ASCII letter.
func isAlpha(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }

// isNameByte reports whether c may stand in a build setting name: a letter,
// a digit or _.
func isNameByte(c byte) bool { return isAlpha(c) || c == '_' || c >= '0' && c <= '9' }
