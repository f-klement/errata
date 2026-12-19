package meson

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The forms of project() and dependency() the model takes are those
// Meson 1.7.0 and 1.12.1 were both seen to accept in a pod. A meson.build
// is read in order: project() first, then top level statements the model
// takes, a dependency() in such a form and an assignment of a literal or
// of such a dependency(). Any other statement ends the reading: no value
// at or after it is literal, and no statement after it is judged. A form
// before the end that either Meson refuses makes every value of the file
// not literal.

// The verdicts a check gives a call.
const (
	// inModel is a call the reading goes past.
	inModel = iota
	// endsModel is a call whose effect the model does not follow: no
	// value at or after it is literal.
	endsModel
	// failsModel is a call either Meson may refuse: no value of the file
	// is literal.
	failsModel
)

// projectModelWhy is why the project() call c, whose file's bytes are
// data, is outside the model, or "": a literal string name, the
// languages C and C++ in any case, and of its keywords, each judged by
// its last, version as a literal string, meson_version as a literal
// requirement both Mesons meet, license as literal strings and
// subproject_dir as a literal path Meson takes. default_options is
// defaultsModelWhy's.
func projectModelWhy(data []byte, c call) string {
	positional, last := callArgs(c)
	if len(positional) == 0 || positional[0].kind != nScalar || !literalStrings(data, positional[0]) {
		return "a project() whose name is not one literal string"
	}
	for _, p := range positional[1:] {
		if !literalStrings(data, p) || slices.ContainsFunc(p.scalars, func(sc scalar) bool { return !modelLanguages[strings.ToLower(sc.text)] }) {
			return "a project() language other than C and C++, which Meson refuses or whose compiler the model does not assume"
		}
	}
	for _, kw := range sortedKeys(last) {
		if why := projectKeywordWhy(data, kw, last[kw]); why != "" {
			return "project()'s keyword " + kw + ": " + why
		}
	}
	return ""
}

// modelLanguages are the languages a project() of the model names,
// lowered as Meson lowers them.
var modelLanguages = map[string]bool{"c": true, "cpp": true}

// projectKeywordWhy is why the value v of project()'s keyword kw is
// outside the model, or "".
func projectKeywordWhy(data []byte, kw string, v node) string {
	check, ok := projectKeywords[kw]
	switch {
	case !ok:
		return "a keyword the model does not take, as it names a file or Meson refuses it"
	case check == nil:
		return ""
	case !literalStrings(data, v) || kw != "license" && v.kind != nScalar:
		return "a value other than the literal strings the model takes"
	}
	return check(v)
}

// projectKeywords are the keywords of project() the model takes, each
// with why it refuses a value of literal strings, which is one string
// but for license; default_options has none, as defaultsModelWhy judges
// it.
var projectKeywords = map[string]func(v node) string{
	"default_options": nil,
	"version":         func(node) string { return "" },
	"license":         func(node) string { return "" },
	"meson_version":   func(v node) string { return mesonVersionWhy(v.scalars[0].text) },
	"subproject_dir":  func(v node) string { return subprojectDirWhy(v.scalars[0].text) },
}

// subprojectDirWhy is why Meson refuses dir as a subproject_dir, or "":
// a dir that starts with a period, is absolute or holds a .. segment.
func subprojectDirWhy(dir string) string {
	if strings.HasPrefix(dir, ".") || strings.HasPrefix(dir, "/") || strings.Contains(dir, `\`) || slices.Contains(strings.Split(dir, "/"), "..") {
		return "a path that starts with a period, is absolute or holds a .. segment, which Meson refuses"
	}
	return ""
}

// mesonReleases are the Mesons checked, by their version's numbers.
var mesonReleases = [][]int{{1, 7, 0}, {1, 12, 1}}

// mesonVersionWhy is why Meson 1.7.0 or 1.12.1 refuses the requirement
// req of a meson_version, or "": an operator, or none for ==, and numbers
// between dots, which both meet as Meson compares versions.
func mesonVersionWhy(req string) string {
	op := "=="
	for _, o := range []string{">=", "<=", "!=", "==", ">", "<"} {
		if rest, ok := strings.CutPrefix(req, o); ok {
			op, req = o, strings.TrimLeft(rest, " ")
			break
		}
	}
	want, ok := versionNumbers(req)
	if !ok {
		return "a requirement other than an operator and numbers between dots, which the model does not take"
	}
	for _, r := range mesonReleases {
		if !meets(compareMesonVersions(r, want), op) {
			return fmt.Sprintf("a requirement Meson %d.%d.%d does not meet, which fails the setup", r[0], r[1], r[2])
		}
	}
	return ""
}

// versionNumbers are the numbers of v, when it is numbers between dots.
func versionNumbers(v string) ([]int, bool) {
	var out []int
	for p := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || p == "" || strings.Trim(p, "0123456789") != "" {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// compareMesonVersions is a's order against b as Meson compares versions:
// number by number, and the longer after when one starts the other.
func compareMesonVersions(a, b []int) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return len(a) - len(b)
}

// meets reports whether an order c, as compareMesonVersions gives it,
// meets the operator op.
func meets(c int, op string) bool {
	switch op {
	case ">=":
		return c >= 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	case "<":
		return c < 0
	case "!=":
		return c != 0
	}
	return c == 0
}

// dependencyKinds are the keywords of dependency() the model takes, each
// with what its value must be; dependencyOthers are the keywords both
// Mesons have whose values the model does not judge, which end the
// reading. Both Mesons refuse any other keyword.
var (
	dependencyKinds = map[string]string{
		"version": "strings", "modules": "strings", "required": "boolean", "native": "boolean", "static": "boolean",
		"method": "method", "include_type": "include_type",
	}
	dependencyOthers = strings.Fields(`allow_fallback cmake_args cmake_module_path cmake_package_version
		components default_options disabler fallback language main not_found_message optional_modules
		private_headers`)
	dependencyChoices = map[string][]string{
		"method":       {"auto", "pkg-config", "cmake", "config-tool", "system"},
		"include_type": {"preserve", "system", "non-system"},
	}
)

// dependencyForm is the verdict of the dependency() call c, whose file's
// bytes are data, and why: in the model with literal string names and
// keywords of dependencyKinds with values of their kind, each judged by
// its last; a failure for no name, a literal of another kind, an array
// in an array, or a keyword Meson does not have; and the end of the
// reading for a value errata cannot read or a keyword of
// dependencyOthers.
func dependencyForm(data []byte, c call) (int, string) {
	names, last := callArgs(c)
	if len(names) == 0 {
		return failsModel, "no name, which Meson refuses"
	}
	for _, n := range names {
		if verdict, why := literalForm(data, n, "strings"); verdict != inModel {
			return verdict, "a name that is " + why
		}
	}
	verdict, why := inModel, ""
	for _, kw := range sortedKeys(last) {
		v, w := dependencyKeywordForm(data, kw, last[kw])
		switch v {
		case failsModel:
			return v, w
		case endsModel:
			verdict, why = v, w
		}
	}
	if verdict == inModel {
		return factoryForm(names, last)
	}
	return verdict, why
}

// factoryForm is the verdict of a dependency() of the literal names and
// the keywords last, which the model takes: a failure for the empty name
// alone with required other than false, which both Mesons refuse as a
// dependency with no candidates; and for a name whose factory refuses the
// method, or every method (dependencyFactories).
func factoryForm(names []node, last map[string]node) (int, string) {
	required, given := last["required"]
	needed := !given || required.scalars[0].text != "false"
	if len(names) == 1 && names[0].scalars[0].text == "" && needed {
		return failsModel, "the name '' and required true, which Meson refuses as a dependency with no candidates"
	}
	return namesForm(names, last, needed, needed && !slices.ContainsFunc(names, hasPackage))
}

// namesForm is the verdict of each of the names of a dependency() with
// the keywords last (nameForm): the first failure, else the last end of
// the reading, else in the model.
func namesForm(names []node, last map[string]node, needed, nowhere bool) (int, string) {
	verdict, why := inModel, ""
	for _, n := range names {
		for _, sc := range n.scalars {
			switch v, w := nameForm(sc.text, last, needed, nowhere); v {
			case failsModel:
				return v, w
			case endsModel:
				verdict, why = v, w
			}
		}
	}
	return verdict, why
}

// hasPackage reports whether the names n of a dependency() hold one of
// Meson's own dependencies (dependencyPackages).
func hasPackage(n node) bool {
	return slices.ContainsFunc(n.scalars, func(sc scalar) bool { return slices.Contains(dependencyPackages, strings.ToLower(sc.text)) })
}

// nameForm is the verdict of the dependency name, given with the keywords
// last, and needed when its required is not false: a method Meson
// refuses for it fails (methodWhy), and a version that the lookup of one
// of Meson's own dependencies must meet ends the reading. nowhere says
// the call is needed and names none of Meson's own dependencies
// (foundNowhere).
func nameForm(name string, last map[string]node, needed, nowhere bool) (int, string) {
	method, given := last["method"]
	lower := strings.ToLower(name)
	if why := methodWhy(name, lower, method, given, nowhere); why != "" {
		return failsModel, why
	}
	if _, versioned := last["version"]; versioned && needed && slices.Contains(dependencyPackages, lower) {
		return endsModel, "a required version of " + name + ", one of Meson's own dependencies, some of which know no version, such as threads, whose lookup then fails"
	}
	return inModel, ""
}

// methodWhy is why Meson refuses a dependency() of name, lower being it
// lowered, with the method keyword, when given, or "": by the factory
// Meson keeps for the name, a method it refuses, or any for a name whose
// factory refuses every method; and, when nowhere, a method that finds
// the name nowhere (foundNowhere).
func methodWhy(name, lower string, method node, given, nowhere bool) string {
	allowed, factory := dependencyFactories[lower]
	switch {
	case factory && allowed == "":
		return "the name " + name + ", whose factory needs a language the model's project() does not name, which Meson refuses"
	case factory && given && !strings.Contains(" "+allowed+" ", " "+method.scalars[0].text+" "):
		return "the method " + method.scalars[0].text + ", which Meson's factory for " + name + " refuses"
	case foundNowhere(method, given, nowhere):
		return "the method " + method.scalars[0].text + " for " + name + ", a name outside Meson's own dependencies, which that method finds nowhere, so Meson refuses it unless a wrap provides the name"
	}
	return ""
}

// foundNowhere reports whether a dependency() with the method keyword,
// given, finds its names on no machine, when nowhere says it is needed
// and every name is outside Meson's own dependencies. Such a name is
// looked up only through pkg-config, CMake, a macOS framework or dub
// (_build_external_dependency_list, the same on 1.7.0 and 1.12.1), so
// the method system or config-tool finds it nowhere. Meson looks up each
// name but the last with required false and takes the first it finds, so
// a call fails only when it finds none: one name of Meson's own may be
// found, depending on the machine. A wrap in subprojects/ that provides
// the name would still satisfy it; the kind reads no wrap, so it fails
// such a file too.
func foundNowhere(method node, given, nowhere bool) bool {
	if !nowhere || !given {
		return false
	}
	return method.scalars[0].text == "system" || method.scalars[0].text == "config-tool"
}

// dependencyPackages are the names of Meson's own dependency classes and
// factories, mesonbuild.dependencies.packages, the same on Meson 1.7.0
// and 1.12.1.
var dependencyPackages = strings.Fields(`appleframeworks atomic blocks boost coarray cuda cups curses diasdk dl gl
	gmock gnustep gpgme gtest hdf5 iconv intl jdk jni libcrypto libgcrypt libssl libwmf llvm mpi netcdf numpy
	objfw openmp openssl pcap pybind11 python3 qt4 qt5 qt6 scalapack sdl2 shaderc threads valgrind vulkan
	wxwidgets zlib`)

// dependencyFactories are the names of Meson's own dependency classes and
// factories (mesonbuild.dependencies.packages, the same 46 names on Meson
// 1.7.0 and 1.12.1) whose methods are fewer than the model's five, each
// with the methods both Mesons take for it, measured with each method and
// required: false in a project of C and C++. coarray needs Fortran, which
// a project() of the model does not name, so Meson refuses it whatever the
// method. Any other name takes each method of the model.
var dependencyFactories = map[string]string{
	"atomic": "auto system", "coarray": "", "cups": "auto pkg-config cmake config-tool",
	"curses": "auto pkg-config config-tool system", "dl": "auto system", "gl": "auto pkg-config system",
	"gmock": "auto pkg-config system", "gpgme": "auto pkg-config config-tool", "gtest": "auto pkg-config system",
	"hdf5": "auto pkg-config config-tool", "iconv": "auto system", "intl": "auto system",
	"libcrypto": "auto pkg-config cmake system", "libgcrypt": "auto pkg-config config-tool",
	"libssl": "auto pkg-config cmake system", "libwmf": "auto pkg-config config-tool", "llvm": "auto cmake config-tool",
	"mpi": "auto pkg-config config-tool system", "netcdf": "auto pkg-config cmake", "numpy": "auto pkg-config config-tool",
	"openssl": "auto pkg-config cmake system", "pcap": "auto pkg-config config-tool",
	"pybind11": "auto pkg-config cmake config-tool", "python3": "auto pkg-config system",
	"qt4": "auto pkg-config config-tool", "qt5": "auto pkg-config config-tool", "qt6": "auto pkg-config config-tool",
	"scalapack": "auto pkg-config cmake", "sdl2": "auto pkg-config cmake config-tool", "shaderc": "auto pkg-config system",
	"threads": "auto cmake system", "vulkan": "auto pkg-config system", "zlib": "auto pkg-config cmake system",
}

// dependencyKeywordForm is the verdict of dependency()'s keyword kw of
// value v, whose file's bytes are data, and why.
func dependencyKeywordForm(data []byte, kw string, v node) (int, string) {
	kind, ok := dependencyKinds[kw]
	switch {
	case !ok && slices.Contains(dependencyOthers, kw):
		return endsModel, "the keyword " + kw + ", whose effect the model does not follow"
	case !ok:
		return failsModel, "the keyword " + kw + ", which Meson does not have"
	}
	if verdict, why := literalForm(data, v, kind); verdict != inModel {
		return verdict, "the keyword " + kw + " with " + why
	}
	return inModel, ""
}

// callArgs are the positional arguments of the call c, in order, and the
// value of each keyword it gives, its last where it gives one twice, as
// Meson keeps the last.
func callArgs(c call) ([]node, map[string]node) {
	var positional []node
	last := map[string]node{}
	for _, a := range c.args {
		if a.kw == "" {
			positional = append(positional, a.expr)
		} else {
			last[a.kw] = a.expr
		}
	}
	return positional, last
}

// sortedKeys are the keys of m in order.
func sortedKeys(m map[string]node) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// literalForm is the verdict of a value v that must be of kind, and why:
// strings a string or an array of strings, boolean true or false, and a
// choice of dependencyChoices one of its strings. An array in an array
// fails, as Meson 1.7.0 refuses one; any other expression ends the
// reading.
func literalForm(data []byte, v node, kind string) (int, string) {
	switch {
	case v.kind == nOther && data[v.lo] == '[':
		return failsModel, "an array inside an array, which Meson 1.7.0 refuses"
	case !literalValue(v):
		return endsModel, "a value errata cannot read"
	case !ofKind(data, v, kind):
		return failsModel, "a value other than " + kindNames[kind] + ", which Meson refuses"
	}
	return inModel, ""
}

// ofKind reports whether the literal value v, whose file's bytes are
// data, is of kind, as literalForm reads kinds.
func ofKind(data []byte, v node, kind string) bool {
	switch kind {
	case "strings":
		return allStrings(data, v)
	case "boolean":
		return keywordKinds["boolean"](data, v)
	}
	return v.kind == nScalar && allStrings(data, v) && slices.Contains(dependencyChoices[kind], v.scalars[0].text)
}

// kindNames are what a value of each kind of literalForm is.
var kindNames = map[string]string{
	"strings": "strings", "boolean": "true or false", "method": "a method the model takes", "include_type": "preserve, system or non-system",
}

// statementCall is the call a top level statement c makes the model
// judge: c for a plain call, the call it assigns for an assignment of
// one, and false for any other.
func statementCall(calls []call, c call) (call, bool) {
	switch {
	case c.name != looseStatement:
		return c, true
	case c.assigns == assignCall:
		if i := slices.IndexFunc(calls, func(d call) bool { return d.at == c.rhs && d.name != looseStatement }); i >= 0 {
			return calls[i], true
		}
	}
	return call{}, false
}

// readingEnd is the offset at which the reading of a meson.build, whose
// bytes are data and calls calls in the file's order, ends, and why: its
// first top level statement after project() outside the model; or -1.
func readingEnd(data []byte, calls []call) (int, string) {
	for i, c := range calls {
		if followed(data, calls, i) {
			continue
		}
		what := "statement"
		if c.name != looseStatement {
			what = c.name + "()"
		}
		return c.at, fmt.Sprintf("at or after the %s at line %d, which the model does not follow", what, lineend.Line(data, c.at))
	}
	return -1, ""
}

// followed reports whether the model follows calls[i] of a meson.build
// whose bytes are data: a call under a block, which the block's own
// statement stands for, the first project(), an assignment of a literal,
// and a dependency() of the model, called or assigned, in a form a Meson
// may refuse too, which then fails the setup (topFails).
func followed(data []byte, calls []call, i int) bool {
	c := calls[i]
	if !c.top || i == 0 && c.name == "project" || c.assigns == assignLiteral {
		return true
	}
	if d, ok := statementCall(calls, c); ok && d.name == "dependency" {
		verdict, _ := dependencyForm(data, d)
		return verdict != endsModel
	}
	return false
}

// topFails is why both Mesons refuse a top level statement of calls
// before the offset end, or "": a second project() or a dependency() in a
// form either refuses.
func topFails(data []byte, calls []call, end int) string {
	for i, c := range calls {
		d, ok := statementCall(calls, c)
		if !c.top || !ok || c.at >= end {
			continue
		}
		if why := topCallWhy(data, d, i > 0 && calls[0].name == "project"); why != "" {
			return why
		}
	}
	return ""
}

// topCallWhy is why both Mesons refuse the top level call d, whose file's
// bytes are data, or "": a project() after the file's first, when
// projected, or a dependency() in a form either refuses.
func topCallWhy(data []byte, d call, projected bool) string {
	switch {
	case d.name == "project" && projected:
		return fmt.Sprintf("the second project() at line %d, which Meson refuses", lineend.Line(data, d.at))
	case d.name == "dependency":
		if verdict, why := dependencyForm(data, d); verdict == failsModel {
			return fmt.Sprintf("the dependency() at line %d: %s", lineend.Line(data, d.at), why)
		}
	}
	return ""
}

// parentWhy is why the options file at path, which the request carries
// with files, is not its project's top, or "": the request carries a
// meson.build in a directory above its own, whose project may set its
// options first, through subproject()'s or its own default_options.
func parentWhy(path string, files []wire.File) string {
	dir := path[:strings.LastIndexByte(path, '/')+1]
	for _, g := range files {
		above, base := g.Path[:strings.LastIndexByte(g.Path, '/')+1], g.Path[strings.LastIndexByte(g.Path, '/')+1:]
		if base == "meson.build" && above != dir && strings.HasPrefix(dir, above) {
			return "below " + g.Path + ", whose project may set the option first through subproject() or its default_options"
		}
	}
	return ""
}
