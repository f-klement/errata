package cmake

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values of the argument s names in each call of its command
// in f, in the file's order. A file CMake's parser refuses is an error
// naming the file and the line. So is a value past room, the values the
// request's earlier files left of wire.MaxValues.
func (s spec) read(f wire.File, files []wire.File, room int) ([]wire.Value, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	invs, err := lex(f.Data)
	if err != nil {
		return nil, located(f, err)
	}
	if err := nesting(invs); err != nil {
		return nil, located(f, err)
	}
	parent := parentWhy(f.Path, files)
	st := newState(f.Data, invs)
	st.fails = failsAt(f.Data, invs, parent)
	out := []wire.Value{}
	for _, inv := range invs {
		args, certain := st.args(inv)
		st.admit(inv, args, certain)
		if strings.EqualFold(inv.name, s.command) {
			vs := s.values(st, args, certain)
			if len(out)+len(vs) > room {
				return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files", f.Path, st.line(inv.at), wire.MaxValues)
			}
			for _, v := range vs {
				v.File = f.Path
				out = append(out, v)
			}
		}
		if err := st.applyBefore(inv, args, certain); err != nil {
			return nil, located(f, err)
		}
	}
	return out, nil
}

// applyBefore applies the call inv as apply does, and is its error only
// where inv is not after the end of the reading.
func (st *state) applyBefore(inv invocation, args []earg, certain bool) error {
	if err := st.apply(inv, args, certain); !st.after(inv.at) {
		return err
	}
	return nil
}

// after reports whether the offset at is past the call the reading ended
// at, where CMake refusing a call fails the configure only after every
// value before the end was set.
func (st *state) after(at int) bool {
	return st.stopped != "" && at > st.stoppedAt
}

// failsAt is why no value of the file is one a configure gives, or "":
// a parent, which may write any variable CMake reads before the file
// (parentWhy), or the first call before the end of the reading that the
// model says may fail the configure on CMake 3.31.6 or 4.5.1. It walks
// the file as read does.
func failsAt(data []byte, invs []invocation, parent string) string {
	if parent != "" {
		return parent
	}
	st := newState(data, invs)
	for _, inv := range invs {
		if name, ok := definedName(data, inv); ok {
			st.defines[name] = true
		}
	}
	for _, inv := range invs {
		args, certain := st.args(inv)
		st.admit(inv, args, certain)
		if st.apply(inv, args, certain) != nil {
			break
		}
	}
	if st.failed != "" {
		return st.failed
	}
	return ""
}

// parentWhy is why the file at path, which the request carries with
// files, is not its project's top, or "": the request carries a
// CMakeLists.txt in a directory above it, or for a file of another name
// in its own directory or above, which reads it through
// add_subdirectory() or include() and may set any variable, policy or
// content before it. A file with no such file in the request is read as
// its project's top.
func parentWhy(path string, files []wire.File) string {
	dir := path[:strings.LastIndexByte(path, '/')+1]
	own := path[len(dir):] == "CMakeLists.txt"
	for _, g := range files {
		above, base := g.Path[:strings.LastIndexByte(g.Path, '/')+1], g.Path[strings.LastIndexByte(g.Path, '/')+1:]
		if base == "CMakeLists.txt" && g.Path != path && strings.HasPrefix(dir, above) && (!own || above != dir) {
			return "below " + g.Path + ", which may set the variable, a policy or the content before CMake reads this file"
		}
	}
	return ""
}

// definedName is the name, lowered, a function() or macro() call inv
// defines, when it is literal as written.
func definedName(data []byte, inv invocation) (string, bool) {
	name := strings.ToLower(inv.name)
	if name != "function" && name != "macro" || len(inv.args) == 0 || inv.args[0].kind == aParen {
		return "", false
	}
	text := string(data[inv.args[0].lo:inv.args[0].hi])
	if strings.ContainsAny(text, `${}\;"`) || text == "" {
		return "", false
	}
	return strings.ToLower(text), true
}

// checkBytes refuses a NUL, which CMake's lexer refuses, and text that is
// not UTF-8, since a value is text.
func checkBytes(f wire.File) error {
	if i := bytes.IndexByte(f.Data, 0); i >= 0 {
		return fmt.Errorf("%s:%d: a NUL byte, which CMake's lexer refuses", f.Path, lineend.Line(f.Data, i))
	}
	if !utf8.Valid(f.Data) {
		return fmt.Errorf("%s: the file is not UTF-8", f.Path)
	}
	return nil
}

// located is err with the file's path and, for an error at an offset, the
// offset's line before it.
func located(f wire.File, err error) error {
	var at *errAt
	if errors.As(err, &at) {
		return fmt.Errorf("%s:%d: %s", f.Path, lineend.Line(f.Data, at.off), at.msg)
	}
	return fmt.Errorf("%s: %w", f.Path, err)
}

// picked is one value a call gives, and why it is not literal, or "".
type picked struct {
	arg earg
	why string
}

// values are the values the argument s names gives in a call whose
// arguments are args, with no file: none when the call is not one the spec
// reads or gives no such argument; each literal when CMake hands the
// command its text as errata reads it and the call runs as written, and
// else not literal, written as the file writes it, with why as its
// condition.
func (s spec) values(st *state, args []earg, certain bool) []wire.Value {
	why, ok := s.chosen(args)
	if !ok {
		return nil
	}
	if w := st.within(); w != "" {
		why = w
	} else if w := st.unpoliced(); w != "" && s.command != "cmake_minimum_required" {
		why = w
	}
	if why == "" && !certain {
		why = "an argument errata cannot read, which may stand for any number of arguments"
	}
	got, why := s.picks(st, args, certain, why)
	out := make([]wire.Value, 0, len(got))
	for _, p := range got {
		out = append(out, s.value(st, p, why))
	}
	return out
}

// picks are the arguments the spec reads in a call of its command, with
// why the call's values are not literal, which a call of a command that
// reads keywords takes from any argument errata cannot read.
func (s spec) picks(st *state, args []earg, certain bool, why string) ([]picked, string) {
	switch s.command {
	case "set":
		return s.set(st, args, certain), why
	case "option":
		return s.option(st, args), why
	}
	return s.keywordValues(st, args), cmp.Or(why, keywordWhy(args))
}

// chosen reports whether a call whose arguments are args is one the spec
// reads: any call when the spec gives no name, else one whose first
// argument is the name. A call whose first argument errata cannot read
// may be one, so it counts, and why its values are not literal is the
// string returned.
func (s spec) chosen(args []earg) (string, bool) {
	switch {
	case s.name == "":
		return "", true
	case len(args) == 0:
		return "", false
	case !args[0].literal():
		return "its name is not literal", true
	}
	return "", s.named(args[0].text)
}

// keywordWhy is why the values of a command that reads keywords among its
// arguments are not literal when one argument is not: CMake may read it
// as a keyword.
func keywordWhy(args []earg) string {
	for _, a := range args {
		if !a.literal() {
			return "an argument errata cannot read, which CMake may read as a keyword"
		}
	}
	return ""
}

// value is the wire value of p, keyed by the argument: literal with its
// text, or when either reason says it may not be, not literal with the
// argument as written and the reason as its condition.
func (s spec) value(st *state, p picked, why string) wire.Value {
	key := s.arg
	// The value's own reason comes first: it says what of its text errata
	// cannot read, where the call's says only that another argument may
	// change how CMake reads it.
	if p.arg.why != "" {
		why = p.arg.why
	}
	if why == "" {
		why = p.why
	}
	text := p.arg.text
	if why != "" {
		text = p.arg.raw
	}
	v := wire.Value{Text: &text, Line: st.line(p.arg.at), Key: &key, NotLiteral: why != ""}
	if why != "" {
		v.Condition = &why
	}
	return v
}

// set is the value of a set() call: its values joined by ;, none when it
// gives none or, where nothing else stands in the way of the call,
// raises the value nowhere. A cache entry set without FORCE is literal
// only when no call before may have set the variable, which CMake then
// keeps.
func (s spec) set(st *state, args []earg, certain bool) []picked {
	if len(args) < 2 || st.within() == "" && st.raisesNowhere("set", args) {
		return nil
	}
	v, normal := setValue(args[1:], certain)
	p := picked{arg: v}
	if !normal && !isForced(args) && args[len(args)-1].text != "PARENT_SCOPE" && !st.untouched(s.name) {
		p.why = "a cache entry, which CMake leaves as CMake or a call before may have set it"
	}
	return []picked{p}
}

// isForced reports whether a set() of a cache entry ends in FORCE.
func isForced(args []earg) bool {
	n := len(args)
	return n > 0 && args[n-1].literal() && args[n-1].text == "FORCE"
}

// option is the value or help text of an option() call. Its value is
// literal only as ON or OFF, which CMake stores as written, and only when
// no call before may have set the variable, which option() then leaves
// as it is.
func (s spec) option(st *state, args []earg) []picked {
	why := s.optionWhy(st, args)
	if s.arg == "HELP" {
		if len(args) < 2 {
			return nil
		}
		return []picked{{args[1], why}}
	}
	if len(args) < 3 {
		return nil
	}
	if why == "" && args[2].text != "ON" && args[2].text != "OFF" {
		why = "a value other than ON or OFF, which CMake stores as ON or OFF"
	}
	return []picked{{args[2], why}}
}

// optionWhy is why no value of an option() call of args is literal, or
// "".
func (s spec) optionWhy(st *state, args []earg) string {
	switch {
	case len(args) > 3:
		return "more arguments than option() takes, which CMake refuses"
	case !st.untouched(s.name):
		return "CMake or a call before may have set the variable, which option() then leaves as it is"
	}
	return ""
}

// keywordValues are the values of a command whose arguments are its name
// and keywords, each with the values after it.
func (s spec) keywordValues(st *state, args []earg) []picked {
	if len(args) == 0 {
		return nil
	}
	if s.arg == "NAME" {
		return []picked{{args[0], s.nameWhy(st, args[0])}}
	}
	switch s.command {
	case "project":
		return s.project(args)
	case "cmake_minimum_required":
		return minimumRequired(args)
	case "find_package":
		return listed(s.findPackage(args), args)
	}
	return listed(s.fetchContent(st, args), args)
}

// listed marks a value that holds a ; not literal. find_package hands
// its components on as a list, and FetchContent keeps its details as one,
// so a quoted or bracket argument a;b is two elements there; a[b;c]d
// stays one, as splitList reads it. An argument of the call whose
// brackets do not balance joins its neighbours in that list, so it makes
// every value not literal.
func listed(ps []picked, args []earg) []picked {
	why := unbalancedWhy(args)
	for i, p := range ps {
		switch {
		case p.why != "" || !p.arg.literal():
		case why != "":
			ps[i].why = why
		case len(splitList(p.arg.text)) > 1:
			ps[i].why = "a ; inside one argument, which CMake splits there as a list"
		}
	}
	return ps
}

// unbalancedWhy is why an argument of args whose brackets do not balance
// makes the call's values not literal, or "".
func unbalancedWhy(args []earg) string {
	for _, a := range args {
		if a.literal() && !balanced(a.text) {
			return "brackets that do not balance in an argument, which CMake's list of the call's arguments counts as nesting"
		}
	}
	return ""
}

// nameWhy is why the name of a call is not literal, or "": a second
// FetchContent_Declare of a name, or one after a call that may have
// declared it, which FetchContent ignores.
func (s spec) nameWhy(st *state, name earg) string {
	if s.command == "FetchContent_Declare" {
		return declaredWhy(st, name)
	}
	return ""
}

// declaredWhy is why a FetchContent_Declare of name may not be the one
// FetchContent keeps, or "": the first declaration of a name wins.
func declaredWhy(st *state, name earg) string {
	switch {
	case st.anyContent:
		return "a call before may have declared the content, and FetchContent keeps the first declaration"
	case st.declared[strings.ToLower(name.text)]:
		return "a FetchContent_Declare of the same name before it, which FetchContent keeps"
	}
	return ""
}

// projectKeywords are the keywords of project()'s long form.
var projectKeywords = map[string]bool{"VERSION": true, "DESCRIPTION": true, "HOMEPAGE_URL": true, "LANGUAGES": true}

// project is the value the spec's keyword gives a project() call, as
// cmProjectCommand reads it: the argument after the keyword, none when no
// argument follows it. A call that gives the keyword twice, puts a
// language before LANGUAGES or an argument after the value, which CMake
// refuses or reads as a language, is not literal.
func (s spec) project(args []earg) []picked {
	at, first := s.projectPlaces(args)
	if len(at) == 0 {
		return nil
	}
	i := at[len(at)-1]
	if i+1 == len(args) || projectKeywords[args[i+1].text] {
		return nil
	}
	v := args[i+1]
	if s.arg == "VERSION" {
		v.text = writtenOut(v.text)
	}
	return []picked{{v, s.projectWhy(args, len(at), first, i)}}
}

// writtenOut is v, a project's version, with zeros added up to three
// numbers when it has one or two numbers and nothing else. CMake compares
// 1.2 as 1.2.0 (measured with CMake 4.3.4: 1.2 VERSION_EQUAL 1.2.0, and
// 1.2 VERSION_LESS 1.2.3), where errata's semver reads a version of one or
// two numbers as every release it starts. Any other text is v. A version
// CMake refuses or rewrites is not literal (projectVersionWhy), and a value
// that is not literal is given as written.
func writtenOut(v string) string {
	for shortVersion.MatchString(v) {
		v += ".0"
	}
	return v
}

// shortVersion is a version of one or two numbers and nothing else.
var shortVersion = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

// projectPlaces are the places of the spec's keyword in a project() call,
// and the place of its first keyword, or 0.
func (s spec) projectPlaces(args []earg) ([]int, int) {
	var at []int
	first := 0
	for i := 1; i < len(args); i++ {
		if !projectKeywords[args[i].text] {
			continue
		}
		if first == 0 {
			first = i
		}
		if args[i].text == s.arg {
			at = append(at, i)
		}
	}
	return at, first
}

// projectWhy is why the value after the keyword at i is not literal,
// given the keyword n times and the first keyword at first, or "".
func (s spec) projectWhy(args []earg, n, first, i int) string {
	switch {
	case n > 1:
		return s.arg + " given twice, which CMake refuses"
	case first > 1:
		return "a language before " + args[first].text + ", which CMake refuses"
	case i+2 < len(args) && !projectKeywords[args[i+2].text]:
		return "an argument after the value, which CMake reads as a language"
	case s.arg == "VERSION":
		return projectVersionWhy(args[i+1].text)
	}
	return ""
}

// projectVersionWhy is why CMake would not store the version v of a
// project() as written, or "": it refuses one that is not up to four
// numbers between dots, and writes each number without leading zeros.
func projectVersionWhy(v string) string {
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return "a version CMake refuses: more than four numbers"
	}
	for _, p := range parts {
		if !isNumber(p) {
			return "a version CMake refuses: not numbers between dots"
		}
		if len(p) > 1 && p[0] == '0' {
			return "a number with a leading zero, which CMake drops under policy CMP0096's OLD behaviour"
		}
	}
	return ""
}

// isNumber reports whether p is decimal digits, at most 9 of them, so no
// count CMake reads them into overflows.
func isNumber(p string) bool {
	if p == "" || len(p) > 9 {
		return false
	}
	for i := range len(p) {
		if !isDigit(p[i]) {
			return false
		}
	}
	return true
}

// minimumRequired is the version a cmake_minimum_required() call gives:
// the argument after VERSION. Any argument but VERSION, its value and
// FATAL_ERROR makes CMake refuse the call.
func minimumRequired(args []earg) []picked {
	at := -1
	why := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i].text == "VERSION" && at < 0 && i+1 < len(args):
			at = i + 1
			i++
		case args[i].text != "FATAL_ERROR":
			why = "an argument cmake_minimum_required() does not take, which CMake refuses"
		}
	}
	if at < 0 {
		return nil
	}
	return []picked{{args[at], why}}
}

// isVersionRange reports whether v is a version CMake reads in
// cmake_minimum_required and find_package: up to four numbers between
// dots, and for a range, ... and another, with < before it in
// find_package's.
func isVersionRange(v string) bool {
	lo, hi, isRange := strings.Cut(v, "...")
	if isRange {
		hi = strings.TrimPrefix(hi, "<")
		return isVersion(lo) && isVersion(hi)
	}
	return isVersion(lo)
}

// isVersion reports whether v is numbers between dots.
func isVersion(v string) bool {
	for _, p := range strings.Split(v, ".") {
		if !isNumber(p) {
			return false
		}
	}
	return true
}

// findPackageFlags are find_package's keywords that take no value; each
// ends a list of components.
var findPackageFlags = map[string]bool{
	"EXACT": true, "QUIET": true, "MODULE": true, "CONFIG": true, "NO_MODULE": true, "NO_POLICY_SCOPE": true,
	"GLOBAL": true, "BYPASS_PROVIDER": true, "NO_DEFAULT_PATH": true, "NO_PACKAGE_ROOT_PATH": true,
	"NO_CMAKE_PATH": true, "NO_CMAKE_ENVIRONMENT_PATH": true, "NO_SYSTEM_ENVIRONMENT_PATH": true,
	"NO_CMAKE_PACKAGE_REGISTRY": true, "NO_CMAKE_BUILDS_PATH": true, "NO_CMAKE_SYSTEM_PATH": true,
	"NO_CMAKE_INSTALL_PREFIX": true, "NO_CMAKE_SYSTEM_PACKAGE_REGISTRY": true,
	"CMAKE_FIND_ROOT_PATH_BOTH": true, "ONLY_CMAKE_FIND_ROOT_PATH": true, "NO_CMAKE_FIND_ROOT_PATH": true,
}

// findPackageLists are find_package's keywords that take values, each
// with the argument of the kind its values are, or "" for those it does
// not read.
var findPackageLists = map[string]string{
	"REQUIRED": "COMPONENTS", "COMPONENTS": "COMPONENTS", "OPTIONAL_COMPONENTS": "OPTIONAL_COMPONENTS",
	"NAMES": "", "CONFIGS": "", "HINTS": "", "PATHS": "", "PATH_SUFFIXES": "", "REGISTRY_VIEW": "",
}

// findPackage is the value the spec's argument gives a find_package()
// call, as cmFindPackageCommand reads it: the version, the second
// argument when it is one; or each component, after COMPONENTS or
// REQUIRED, and each optional one, after OPTIONAL_COMPONENTS. An argument
// find_package does not take, which CMake refuses, makes every value not
// literal.
func (s spec) findPackage(args []earg) []picked {
	out, why, i := s.findPackageVersion(args)
	more, why2 := s.components(args, i)
	out, why = append(out, more...), cmp.Or(why, why2)
	for j := range out {
		out[j].why = why
	}
	return out
}

// badFindPackage is why an argument find_package does not take makes
// every value of the call not literal.
const badFindPackage = "an argument find_package() does not take, which CMake refuses"

// findPackageVersion is the version of a find_package() call when the
// spec reads it, why the call is not literal, and the place of the
// argument after the version, or after the name when there is none.
func (s spec) findPackageVersion(args []earg) ([]picked, string, int) {
	if len(args) < 2 || findPackageFlags[args[1].text] || hasKey(findPackageLists, args[1].text) {
		return nil, "", 1
	}
	why := ""
	if !isVersionRange(args[1].text) {
		why = badFindPackage
	}
	if s.arg == "VERSION" {
		return []picked{{arg: args[1]}}, why, 2
	}
	return nil, why, 2
}

// components are the arguments from i in the lists the spec reads, and
// why the call is not literal.
func (s spec) components(args []earg, i int) ([]picked, string) {
	var out []picked
	why := ""
	doing := "none"
	for ; i < len(args); i++ {
		t := args[i].text
		switch {
		case findPackageFlags[t]:
			doing = "none"
		case hasKey(findPackageLists, t):
			doing = findPackageLists[t]
		case doing == "none":
			why = badFindPackage
		case doing == s.arg:
			out = append(out, picked{arg: args[i]})
		}
	}
	return out, why
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}

// fetchContentKeywords are the keywords FetchContent_Declare passes on to
// ExternalProject, with its own, which end the values of the keyword
// before them.
var fetchContentKeywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(fetchContentKeywordList) {
		fetchContentKeywords[k] = true
	}
}

// fetchContentKeywordList are the keywords of ExternalProject_Add in
// CMake 3.31.6 and 4.5.1, and those FetchContent_Declare adds.
const fetchContentKeywordList = `
PREFIX TMP_DIR STAMP_DIR LOG_DIR DOWNLOAD_DIR SOURCE_DIR BINARY_DIR INSTALL_DIR
DOWNLOAD_COMMAND DOWNLOAD_EXTRACT_TIMESTAMP DOWNLOAD_NO_EXTRACT DOWNLOAD_NO_PROGRESS NETRC NETRC_FILE
CVS_REPOSITORY CVS_MODULE CVS_TAG SVN_REPOSITORY SVN_REVISION SVN_USERNAME SVN_PASSWORD SVN_TRUST_CERT
GIT_REPOSITORY GIT_TAG GIT_REMOTE_NAME GIT_SUBMODULES GIT_SUBMODULES_RECURSE GIT_SHALLOW GIT_PROGRESS
GIT_CONFIG GIT_REMOTE_UPDATE_STRATEGY HG_REPOSITORY HG_TAG URL URL_HASH URL_MD5 DOWNLOAD_NAME
HTTP_USERNAME HTTP_PASSWORD HTTP_HEADER INACTIVITY_TIMEOUT TIMEOUT TLS_VERSION TLS_VERIFY TLS_CAINFO
UPDATE_COMMAND UPDATE_DISCONNECTED PATCH_COMMAND CONFIGURE_COMMAND CMAKE_COMMAND CMAKE_GENERATOR
CMAKE_GENERATOR_PLATFORM CMAKE_GENERATOR_TOOLSET CMAKE_GENERATOR_INSTANCE CMAKE_ARGS CMAKE_CACHE_ARGS
CMAKE_CACHE_DEFAULT_ARGS SOURCE_SUBDIR CONFIGURE_HANDLED_BY_BUILD BUILD_COMMAND BUILD_IN_SOURCE
BUILD_ALWAYS BUILD_BYPRODUCTS BUILD_JOB_SERVER_AWARE INSTALL_COMMAND INSTALL_BYPRODUCTS
INSTALL_JOB_SERVER_AWARE TEST_COMMAND TEST_BEFORE_INSTALL TEST_AFTER_INSTALL TEST_EXCLUDE_FROM_MAIN
LOG_DOWNLOAD LOG_UPDATE LOG_PATCH LOG_CONFIGURE LOG_BUILD LOG_INSTALL LOG_TEST LOG_MERGED_STDOUTERR
LOG_OUTPUT_ON_FAILURE USES_TERMINAL_DOWNLOAD USES_TERMINAL_UPDATE USES_TERMINAL_PATCH
USES_TERMINAL_CONFIGURE USES_TERMINAL_BUILD USES_TERMINAL_INSTALL USES_TERMINAL_TEST DEPENDS
EXCLUDE_FROM_ALL STEP_TARGETS INDEPENDENT_STEP_TARGETS LIST_SEPARATOR COMMAND
SUBBUILD_DIR OVERRIDE_FIND_PACKAGE FIND_PACKAGE_ARGS SYSTEM
`

// fetchContentSingle are the keywords whose one value the kind reads; URL
// takes a list.
var fetchContentSingle = map[string]bool{"GIT_REPOSITORY": true, "GIT_TAG": true, "URL_HASH": true}

// fetchContent is the value the spec's keyword gives a
// FetchContent_Declare() call: each value after it up to the next keyword.
// More than one value of a keyword that takes one, a keyword given twice,
// and a declaration FetchContent may ignore are not literal.
func (s spec) fetchContent(st *state, args []earg) []picked {
	out, seen := s.fetchValues(args)
	why := declaredWhy(st, args[0])
	switch {
	case why != "":
	case seen > 1:
		why = s.arg + " given twice"
	case fetchContentSingle[s.arg] && len(out) > 1:
		why = s.arg + " with more than one value"
	}
	for j := range out {
		out[j].why = why
	}
	return out
}

// fetchValues are the values after each of the spec's keyword up to the
// next keyword, and the times the keyword is given.
func (s spec) fetchValues(args []earg) ([]picked, int) {
	var out []picked
	seen := 0
	for i := 1; i < len(args); i++ {
		if args[i].text != s.arg {
			continue
		}
		seen++
		for i+1 < len(args) && !fetchContentKeywords[args[i+1].text] {
			i++
			out = append(out, picked{arg: args[i]})
		}
	}
	return out, seen
}
