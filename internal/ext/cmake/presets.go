package cmake

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The files CMake reads configure presets from. A user's presets file
// includes the project's beside it without saying so.
const (
	presetsFile     = "CMakePresets.json"
	userPresetsFile = "CMakeUserPresets.json"
)

// presetFields are the fields of a configure preset the kind reads, each
// a string or, for architecture and toolset, an object whose value is the
// string. cacheVariables.<name> and environment.<name> are read too.
var presetFields = []string{"generator", "binaryDir", "installDir", "toolchainFile", "cmakeExecutable", "architecture", "toolset"}

// presetMaps are the fields of a configure preset that map names to
// values, which a preset inherits name by name.
var presetMaps = []string{"cacheVariables", "environment"}

// preset is one configure preset: the file it is in, that file's
// version and its object.
type preset struct {
	file    string
	version int
	obj     *jnode
}

// presetPool is every configure preset of the files a request carries, by
// name; the files each file includes, the user's presets file the
// project's; the other kinds of presets, whose configurePreset must name
// one of the pool; and why a preset the pool lacks may be in a file the
// request does not carry, or "".
type presetPool struct {
	byName   map[string]preset
	includes map[string][]string
	others   []preset
	missing  string
}

// readPresets reads the configure preset the spec names in the presets
// files of the request, as CMake resolves it: the field from the preset
// itself, else from the first preset of its inherits that gives it, each
// resolved the same way; a variable of cacheVariables or environment the
// same, name by name, where null unsets it. A value holding a $, which
// CMake expands as a macro, such as ${sourceDir}, is not literal.
//
// A file CMake refuses as a whole is refused (checkRoot, checkPreset,
// resolveAll). A preset cmake --preset refuses to use gives no value: a
// hidden one, and one whose condition, its own or the nearest it
// inherits, is false. A condition errata cannot evaluate makes the value
// not literal.
func (s spec) readPresets(files []wire.File) ([]wire.Value, string, error) {
	pool, err := poolOf(files)
	if err != nil {
		return nil, "", err
	}
	p, ok := pool.byName[s.preset]
	if !ok {
		return pool.absent(s.preset, files)
	}
	r := resolver{pool: pool, done: map[string]map[string]found{}, busy: map[string]bool{}}
	if err := r.resolveAll(); err != nil {
		return nil, "", err
	}
	got := r.done[s.preset]
	enabled, why := usable(s.preset, p, got)
	if why != "" {
		return nil, why, nil
	}
	return s.fieldOf(got, enabled == condUnknown)
}

// fieldOf is the value of the field the spec names in got, the fields of
// its preset resolved, or why there is none: not literal when unsure, the
// preset's condition unknown, or when CMake rewrites it (asWritten).
func (s spec) fieldOf(got map[string]found, unsure bool) ([]wire.Value, string, error) {
	f, ok := got[s.field]
	if !ok || f.node.kind == 'l' && f.node.text == "null" {
		return nil, "the configure preset " + strconv.Quote(s.preset) + " sets no " + s.field + ", itself or through its inherits", nil
	}
	v := f.value()
	key := s.field
	v.Key = &key
	v.NotLiteral = v.NotLiteral || unsure || !asWritten(s.field, f, got)
	return []wire.Value{v}, "", nil
}

// pathFields are the fields CMake reads as a path and makes absolute and
// clean before it uses it: a relative path from the source directory,
// toolchainFile's from the build directory first, and /opt/x/../y as
// /opt/y, as measured against CMake 3.31 and 4.5.
var pathFields = map[string]bool{"binaryDir": true, "installDir": true, "toolchainFile": true}

// cachePaths are the path cache variables CMake declares itself, each with
// the field of a preset that takes precedence over it.
var cachePaths = map[string]string{"cacheVariables.CMAKE_INSTALL_PREFIX": "installDir", "cacheVariables.CMAKE_TOOLCHAIN_FILE": "toolchainFile"}

// asWritten reports whether CMake uses the value f gives for field, of a
// preset resolved to got, as the file writes it. A path field is made
// absolute and clean, so it is used as written only when it is both and
// slashClean in each element. A cache variable is used as written when
// cacheKept says so, unless the preset also gives the field that takes
// precedence over it.
func asWritten(field string, f found, got map[string]found) bool {
	text := *f.value().Text
	over, isCache := cachePaths[field]
	switch {
	case isCache && got[over].node != nil:
		return false
	case pathFields[field]:
		return absClean(text) && eachElement(text, slashClean)
	}
	if name, ok := strings.CutPrefix(field, "cacheVariables."); ok {
		return cacheKept(name, f.ctype, text)
	}
	return true
}

// cacheKept reports whether CMake keeps text, the value of the cache
// variable name whose type in the preset is ctype, as written, in CMake
// 3.31 and 4.5. CMake's own modules rewrite some variables whatever their
// type (toolPath, replacedWhenOff, alwaysReplaced). A find_program,
// find_file, find_path or find_library of the project, of any type,
// searches over a value isNotFound takes, and with CMP0125 NEW makes a
// value it finds the file of absolute and clean, so a value that holds a
// / is kept only when each element is absClean, and one with an element
// . or .., which always exist, is not kept. Otherwise cacheAsWritten
// decides.
func cacheKept(name, ctype, text string) bool {
	switch {
	case alwaysReplaced(name), isNotFound(text):
		return false
	case toolPath(name):
		return !strings.Contains(text, ";") && absClean(text)
	case replacedWhenOff[name] && isOff(text):
		return false
	case strings.Contains(text, "/") && !eachElement(text, absClean), dotElement(text):
		return false
	}
	return cacheAsWritten(ctype, text)
}

// dotElement reports whether text is . or .., which find_path makes the
// directory cmake runs in or its parent. CMake keeps a . or .. inside a
// longer list as written.
func dotElement(text string) bool {
	return text == "." || text == ".."
}

// alwaysReplaced reports whether CMake may replace the cache variable name
// whatever its value: one of replaced, or CMAKE_<LANG>_COMPILER_WORKS,
// which CMakeTest<LANG>Compiler.cmake unsets from the cache, or for ASM,
// Java and RC forces INTERNAL to its own result, unless
// CMAKE_<LANG>_COMPILER_FORCED is set.
func alwaysReplaced(name string) bool {
	const pre, suf = "CMAKE_", "_COMPILER_WORKS"
	return replaced[name] || len(name) > len(pre+suf) && strings.HasPrefix(name, pre) && strings.HasSuffix(name, suf)
}

// toolPath reports whether CMake's modules resolve the cache variable name
// to a full path whatever its type: CMakeDetermineCompiler.cmake's
// _cmake_find_compiler_path takes CMAKE_<LANG>_COMPILER through cmake_path
// NORMALIZE, keeps the first element of a list and looks a bare name up
// on the PATH, forcing the result into the cache, and
// CMakeDetermineCUDACompiler.cmake and CMakeDetermineHIPCompiler.cmake do
// the same for CMAKE_CUDA_HOST_COMPILER and CMAKE_HIP_HOST_COMPILER, which
// end in _COMPILER too. CMakeFindBinUtils.cmake's __resolve_tool_path
// looks up a bare CMAKE_LINKER, CMAKE_MT, CMAKE_LINKER_LINK and
// CMAKE_LINKER_LLD, and CMakeDetermineSystem.cmake forces the full path of
// the CMAKE_TOOLCHAIN_FILE it includes. So each is kept only when it is
// one absolute and clean path.
func toolPath(name string) bool {
	const pre, suf = "CMAKE_", "_COMPILER"
	return toolPaths[name] || len(name) > len(pre+suf) && strings.HasPrefix(name, pre) && strings.HasSuffix(name, suf)
}

// toolPaths are the variables toolPath takes that are no compiler.
var toolPaths = map[string]bool{"CMAKE_LINKER": true, "CMAKE_MT": true, "CMAKE_LINKER_LINK": true, "CMAKE_LINKER_LLD": true, "CMAKE_TOOLCHAIN_FILE": true}

// replacedWhenOff are the cache variables CMake's modules replace when the
// value is false: CMakeFindBinUtils.cmake sets CMAKE_RANLIB to : and
// CMAKE_TAPI to what xcrun finds, CMakeDetermineCompilerId.cmake sets
// CMAKE_EXECUTABLE_FORMAT, CMakeDetermineHIPCompiler.cmake sets
// CMAKE_HIP_PLATFORM and an empty CMAKE_HIP_ARCHITECTURES, and
// cmGlobalGenerator::FindMakeProgram looks CMAKE_MAKE_PROGRAM up or fails.
var replacedWhenOff = map[string]bool{"CMAKE_RANLIB": true, "CMAKE_TAPI": true, "CMAKE_EXECUTABLE_FORMAT": true, "CMAKE_HIP_PLATFORM": true, "CMAKE_HIP_ARCHITECTURES": true, "CMAKE_MAKE_PROGRAM": true}

// replaced are the cache variables CMake may replace whatever their value:
// CMakeDetermineRustCompiler.cmake (CMake 4) sets CMAKE_Rust_COMPILER to
// the rustc that rustup names when the path given is rustup's.
var replaced = map[string]bool{"CMAKE_Rust_COMPILER": true}

// cacheAsWritten reports whether CMake keeps text, the value of a cache
// variable whose type in the preset is ctype, as written, following
// cmCacheManager::AddCacheEntry and cmMakefile::AddCacheDefinition in
// CMake 3.31 and 4.5. A PATH or FILEPATH value passes each element of the
// list through ConvertToUnixSlashes. An untyped one becomes a path when
// the project declares the variable CACHE PATH or FILEPATH, in a line the
// kind does not read, and then each element that is no false constant is
// made absolute and clean, from the directory cmake runs in. So an untyped
// value is used as written only when each element is a false constant or
// already an absolute and clean path. Any other type is kept.
func cacheAsWritten(ctype, text string) bool {
	switch ctype {
	case "PATH", "FILEPATH":
		return eachElement(text, slashClean)
	case "":
		return eachElement(text, untypedKept)
	}
	return true
}

// untypedKept reports whether e, an element of an untyped cache value, is
// kept when the variable is declared a path: a false constant, which CMake
// leaves, or an absolute and clean path, and slashClean either way.
func untypedKept(e string) bool { return isOff(e) && slashClean(e) || absClean(e) }

// eachElement reports whether keep holds for each element of text as a
// CMake list splits it at ;. The list drops an empty element, so a list
// that holds one is rewritten. A ; in brackets or after a backslash does
// not split in CMake; this splits it all the same, which only gives more
// elements to fail keep.
func eachElement(text string, keep func(string) bool) bool {
	if !strings.Contains(text, ";") {
		return keep(text)
	}
	for _, e := range strings.Split(text, ";") {
		if e == "" || !keep(e) {
			return false
		}
	}
	return true
}

// slashClean reports whether ConvertToUnixSlashes leaves e as it is: no
// backslash, which it makes a slash, no doubled slash, which it may
// collapse, no ~ to start, which it may read as a home directory, and no
// slash to end but the root's.
func slashClean(e string) bool {
	return !strings.ContainsRune(e, '\\') && !strings.Contains(e, "//") && !strings.HasPrefix(e, "~") && (e == "/" || !strings.HasSuffix(e, "/"))
}

// absClean reports whether CMake keeps e as a path it makes absolute and
// clean: absolute, clean and slashClean.
func absClean(e string) bool { return slashClean(e) && path.IsAbs(e) && path.Clean(e) == e }

// offWords are the words cmValue::IsOff reads as false, case ignored.
var offWords = []string{"", "0", "N", "NO", "OFF", "FALSE", "IGNORE"}

// isOff reports whether CMake reads e as false: one of offWords, in ASCII
// letters of either case, or one isNotFound takes.
func isOff(e string) bool {
	for _, w := range offWords {
		// The lengths agree only when e is ASCII too, so EqualFold's
		// Unicode folding, ı for I or ſ for S, cannot match.
		if len(e) == len(w) && strings.EqualFold(e, w) {
			return true
		}
	}
	return isNotFound(e)
}

// isNotFound reports whether CMake reads e as a search that found
// nothing: NOTFOUND or one ending -NOTFOUND, in capitals.
func isNotFound(e string) bool { return e == "NOTFOUND" || strings.HasSuffix(e, "-NOTFOUND") }

// absent is the reply for a preset name no file of files defines: an
// error when a file they include is missing, which may define it.
func (pool presetPool) absent(name string, files []wire.File) ([]wire.Value, string, error) {
	if pool.missing != "" {
		return nil, "", fmt.Errorf("no file the request carries defines the configure preset %s, and %s", strconv.Quote(name), pool.missing)
	}
	return nil, "no configure preset named " + strconv.Quote(name) + " in " + filesNamed(files), nil
}

// usable is whether the configure preset name, p resolved to got, has a
// condition that holds, and why cmake --preset refuses to use it, "" when
// it does not: a hidden preset, or one whose condition is false.
func usable(name string, p preset, got map[string]found) (condValue, string) {
	if hidden(p) {
		return condFalse, "the configure preset " + strconv.Quote(name) + " is hidden, and cmake --preset refuses to use a hidden preset"
	}
	enabled := conditionHolds(got["condition"].node)
	if enabled == condFalse {
		return enabled, "the configure preset " + strconv.Quote(name) + " is disabled by its condition, itself or through its inherits, and cmake --preset refuses to use it"
	}
	return enabled, ""
}

// hidden reports whether p says it is hidden, which a preset does not
// inherit.
func hidden(p preset) bool {
	h := p.obj.member("hidden")
	return h != nil && h.kind == 'l' && h.text == "true"
}

// filesNamed names files for a message: the one path, or how many.
func filesNamed(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}

// poolOf reads every configure preset of files, refusing a file that is
// not JSON or not a presets file, and a preset two files or one file
// define twice, which CMake refuses. missing names a file one of them
// includes that the request does not carry.
func poolOf(files []wire.File) (presetPool, error) {
	pool := presetPool{byName: map[string]preset{}, includes: map[string][]string{}}
	carried := map[string]bool{}
	for _, f := range files {
		carried[f.Path] = true
	}
	for _, f := range files {
		root, err := presetsRoot(f)
		if err != nil {
			return pool, err
		}
		version, err := checkRoot(f.Path, root)
		if err != nil {
			return pool, err
		}
		pool.includes[f.Path] = included(f.Path, root)
		for _, inc := range pool.includes[f.Path] {
			if !carried[inc] && pool.missing == "" {
				pool.missing = f.Path + " includes " + inc + ", which the request does not carry; add it to the entry's files"
			}
		}
		if err := pool.add(f.Path, version, root.member("configurePresets")); err != nil {
			return pool, err
		}
		pool.addOthers(f.Path, version, root)
	}
	return pool, nil
}

// presetsRoot is the object a presets file f holds, or why CMake would
// refuse it.
func presetsRoot(f wire.File) (*jnode, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	root, err := parseJSON(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	if root.kind != 'o' {
		return nil, fmt.Errorf("%s:%d: the file is no JSON object, which a presets file is", f.Path, root.line)
	}
	return root, nil
}

// included are the paths of the files the presets file at file, whose
// tree is root, includes: each of its include, from the file's directory,
// and for a user's presets file the project's presets file beside it.
func included(file string, root *jnode) []string {
	dir := path.Dir(file)
	var out []string
	if path.Base(file) == userPresetsFile {
		out = append(out, path.Join(dir, presetsFile))
	}
	if inc := root.member("include"); inc != nil && inc.kind == 'a' {
		for _, it := range inc.items {
			if it.kind == 's' && !path.IsAbs(it.text) && !strings.Contains(it.text, "$") {
				out = append(out, path.Join(dir, it.text))
			} else {
				out = append(out, it.text)
			}
		}
	}
	return out
}

// add adds the configure presets of list, the configurePresets of file
// of version, refusing one CMake refuses (checkPreset).
func (p *presetPool) add(file string, version int, list *jnode) error {
	if list == nil {
		return nil
	}
	if list.kind != 'a' {
		return fmt.Errorf("%s:%d: configurePresets is no array, which CMake refuses", file, list.line)
	}
	for _, it := range list.items {
		name := it.member("name")
		if it.kind != 'o' || name == nil || name.kind != 's' {
			return fmt.Errorf("%s:%d: a configure preset with no name, which CMake refuses", file, it.line)
		}
		if was, ok := p.byName[name.text]; ok {
			return fmt.Errorf("%s:%d: the configure preset %s is defined twice, here and in %s, which CMake refuses", file, it.line, strconv.Quote(name.text), was.file)
		}
		pr := preset{file: file, version: version, obj: it}
		if err := checkPreset(pr); err != nil {
			return err
		}
		p.byName[name.text] = pr
	}
	return nil
}

// found is a field's value as a preset resolves it: the node and the file
// of the preset that gives it, and for a cache variable its type, as
// cacheType reads it (ctype).
type found struct {
	file  string
	node  *jnode
	ctype string
}

// value is f as a value of the kind: a string as written, true and false
// as CMake reads a cache variable's, TRUE and FALSE, and not literal when
// it holds a $, which CMake reads as a macro.
func (f found) value() wire.Value {
	text := f.node.text
	switch text {
	case "true":
		text = "TRUE"
	case "false":
		text = "FALSE"
	}
	if f.node.kind == 's' {
		text = f.node.text
	}
	return wire.Value{Text: &text, File: f.file, Line: f.node.line, NotLiteral: strings.Contains(text, "$")}
}

// resolver resolves presets of a pool, each once: done holds each preset's
// fields once resolved, and busy the presets being resolved, so a preset
// that inherits itself is refused, as CMake refuses it.
type resolver struct {
	pool presetPool
	done map[string]map[string]found
	busy map[string]bool
}

// resolve is every field the preset name gives, itself or through its
// inherits, by its name in a spec: generator, cacheVariables.X.
func (r *resolver) resolve(name string) (map[string]found, error) {
	if got, ok := r.done[name]; ok {
		return got, nil
	}
	p, ok := r.pool.byName[name]
	if !ok {
		return nil, r.undefined(name)
	}
	if r.busy[name] {
		return nil, fmt.Errorf("%s:%d: the configure preset %s inherits itself, which CMake refuses", p.file, p.obj.line, strconv.Quote(name))
	}
	r.busy[name] = true
	got, err := r.own(p)
	if err != nil {
		return nil, err
	}
	parents, err := inherits(p)
	if err != nil {
		return nil, err
	}
	if err := r.inherit(p, got, parents); err != nil {
		return nil, err
	}
	delete(r.busy, name)
	r.done[name] = got
	return got, nil
}

// undefined is why a preset that inherits name, which no file the pool
// holds defines, is refused.
func (r *resolver) undefined(name string) error {
	if r.pool.missing != "" {
		return fmt.Errorf("a configure preset inherits %s, which no file the request carries defines, and %s", strconv.Quote(name), r.pool.missing)
	}
	return fmt.Errorf("a configure preset inherits %s, which no file defines, and CMake refuses that", strconv.Quote(name))
}

// inherit adds to got, the fields of p, each field the presets parents
// resolve to that got does not set, the first parent's before the next.
// A parent in a file p's file cannot reach through its includes, as a
// project's preset that inherits a user's, is refused, as CMake refuses
// it.
func (r *resolver) inherit(p preset, got map[string]found, parents []string) error {
	for _, parent := range parents {
		from, err := r.resolve(parent)
		if err != nil {
			return err
		}
		if pf := r.pool.byName[parent].file; !r.pool.reaches(p.file, pf) {
			return fmt.Errorf("%s:%d: the configure preset inherits %s, which %s defines and %s does not include, which CMake refuses", p.file, p.obj.line, strconv.Quote(parent), pf, p.file)
		}
		for k, v := range from {
			if _, set := got[k]; !set {
				got[k] = v
			}
		}
	}
	return nil
}

// inherits are the presets p names in its inherits, in order.
func inherits(p preset) ([]string, error) {
	n := p.obj.member("inherits")
	switch {
	case n == nil:
		return nil, nil
	case n.kind == 's':
		return []string{n.text}, nil
	case n.kind != 'a':
		return nil, fmt.Errorf("%s:%d: inherits is neither a string nor an array, which CMake refuses", p.file, n.line)
	}
	var out []string
	for _, it := range n.items {
		if it.kind != 's' {
			return nil, fmt.Errorf("%s:%d: an entry of inherits is no string, which CMake refuses", p.file, it.line)
		}
		out = append(out, it.text)
	}
	return out, nil
}

// own is the fields p sets itself, a field the kind reads that holds a
// value CMake refuses refused.
func (r *resolver) own(p preset) (map[string]found, error) {
	got := map[string]found{}
	for i, k := range p.obj.keys {
		v := p.obj.vals[i]
		switch {
		case slices.Contains(presetFields, k):
			n, err := stringField(p.file, k, v)
			if err != nil {
				return nil, err
			}
			got[k] = found{file: p.file, node: n}
		case slices.Contains(presetMaps, k):
			if err := mapField(p.file, k, v, got); err != nil {
				return nil, err
			}
		case k == "condition":
			got[k] = found{file: p.file, node: v}
		}
	}
	return got, nil
}

// stringField is the string field k gives in v, the value of an
// architecture's or a toolset's object, refusing any other.
func stringField(file, k string, v *jnode) (*jnode, error) {
	if (k == "architecture" || k == "toolset") && v.kind == 'o' {
		if inner := v.member("value"); inner != nil {
			v = inner
		}
	}
	if v.kind != 's' {
		return nil, fmt.Errorf("%s:%d: %s is no string, which CMake refuses", file, v.line, k)
	}
	return v, nil
}

// mapField adds each variable v, the cacheVariables or environment k of a
// preset, sets: a string, null, and for a cache variable a boolean or an
// object whose value is one.
func mapField(file, k string, v *jnode, got map[string]found) error {
	if v.kind != 'o' {
		return fmt.Errorf("%s:%d: %s is no object, which CMake refuses", file, v.line, k)
	}
	for i, name := range v.keys {
		val := v.vals[i]
		ctype := ""
		if k == "cacheVariables" {
			ctype = cacheType(val)
			inner, err := cacheValue(file, name, val)
			if err != nil {
				return err
			}
			val = inner
		}
		if !mapValue(k, val) {
			return fmt.Errorf("%s:%d: %s.%s is neither a string nor null, which CMake refuses", file, val.line, k, name)
		}
		got[k+"."+name] = found{file: file, node: val, ctype: ctype}
	}
	return nil
}

// cacheType is the type CMake gives the cache variable val sets: BOOL
// for a boolean, the type an object names, and "" for none, which CMake
// holds as UNINITIALIZED: a string, an object with no type, and the type
// "" or UNINITIALIZED.
func cacheType(val *jnode) string {
	switch {
	case val.kind == 'l' && val.text != "null":
		return "BOOL"
	case val.kind != 'o':
		return ""
	}
	if t := val.member("type"); t != nil && t.kind == 's' && t.text != "UNINITIALIZED" {
		return t.text
	}
	return ""
}

// cacheValue is the value of the cache variable name that val sets: val
// itself, or of an object the field value, which CMake needs and refuses
// as null, beside an optional type, which it refuses as anything but a
// string, and nothing else.
func cacheValue(file, name string, val *jnode) (*jnode, error) {
	if val.kind != 'o' {
		return val, nil
	}
	if err := cacheFields(file, name, val); err != nil {
		return nil, err
	}
	inner := val.member("value")
	switch {
	case inner == nil:
		return nil, fmt.Errorf("%s:%d: the cache variable %s has no value, which CMake refuses", file, val.line, strconv.Quote(name))
	case inner.kind == 'l' && inner.text == "null":
		return nil, fmt.Errorf("%s:%d: the cache variable %s holds the value null, which CMake refuses", file, inner.line, strconv.Quote(name))
	}
	return inner, nil
}

// cacheFields refuses an object for the cache variable name that holds a
// field but type and value, or a type that is not a string, as CMake
// refuses both.
func cacheFields(file, name string, val *jnode) error {
	for _, f := range val.keys {
		if f != "type" && f != "value" {
			return fmt.Errorf("%s:%d: the cache variable %s holds the field %s, which CMake refuses", file, val.line, strconv.Quote(name), strconv.Quote(f))
		}
	}
	if t := val.member("type"); t != nil && t.kind != 's' {
		return fmt.Errorf("%s:%d: the cache variable %s holds a type that is not a string, which CMake refuses", file, t.line, strconv.Quote(name))
	}
	return nil
}

// mapValue reports whether v is a value CMake takes for a variable of the
// map k: a string or null, and for a cache variable a boolean too.
func mapValue(k string, v *jnode) bool {
	switch {
	case v.kind == 's', v.kind == 'l' && v.text == "null":
		return true
	}
	return k == "cacheVariables" && v.kind == 'l' && (v.text == "true" || v.text == "false")
}

// errNoField is the refusal of a field the kind does not read.
var errNoField = errors.New("field is required with preset: the field of the configure preset to read, such as generator, binaryDir or cacheVariables.CMAKE_BUILD_TYPE")

// checkField refuses a field the kind does not read.
func checkField(field *string) (string, error) {
	switch {
	case field == nil:
		return "", errNoField
	case slices.Contains(presetFields, *field):
		return *field, nil
	}
	for _, m := range presetMaps {
		if name, ok := strings.CutPrefix(*field, m+"."); ok && name != "" {
			return *field, nil
		}
	}
	return "", fmt.Errorf("field is %s, which the kind does not read; write one of %s, or cacheVariables.<name> or environment.<name>", strconv.Quote(*field), strings.Join(presetFields, ", "))
}

// The versions of a presets file some CMake reads: CMake 3.31 reads 1 to
// 10, and CMake 4.5 1 to 13. A file of 11 to 13 is read with the fields
// below, and one CMake 4.5 added there is refused as a field errata does
// not know.
const (
	minPresetsVersion = 1
	maxPresetsVersion = 13
)

// newestCMake is the newest CMake errata's reading of presets was
// measured against: a file whose cmakeMinimumRequired asks for a newer
// one is refused, as each older CMake refuses it.
var newestCMake = [3]int{4, 5, 99}

// rootFields are the fields at the top of a presets file, each with the
// version from which CMake reads it; it refuses any other, and one in a
// file of a lower version.
var rootFields = map[string]int{
	"version": 1, "cmakeMinimumRequired": 1, "vendor": 1, "configurePresets": 1, "buildPresets": 2, "testPresets": 2,
	"include": 4, "packagePresets": 6, "workflowPresets": 6, "$schema": 8, "$comment": 10,
}

// configureFields are the fields of a configure preset, each with the
// version from which CMake reads it, as rootFields.
var configureFields = map[string]int{
	"name": 1, "hidden": 1, "inherits": 1, "vendor": 1, "displayName": 1, "description": 1, "generator": 1, "architecture": 1,
	"toolset": 1, "binaryDir": 1, "cmakeExecutable": 1, "cacheVariables": 1, "environment": 1, "warnings": 1, "errors": 1,
	"debug": 1, "installDir": 3, "toolchainFile": 3, "condition": 3, "trace": 7, "graphviz": 10, "$comment": 10,
}

// checkRoot is the version of the presets file at file, whose object is
// root, or why CMake refuses it: no version, one outside what any CMake
// reads, a field it does not read at that version, or a
// cmakeMinimumRequired newer than newestCMake.
func checkRoot(file string, root *jnode) (int, error) {
	v := root.member("version")
	if v == nil {
		return 0, fmt.Errorf("%s:%d: the file has no version, which CMake refuses", file, root.line)
	}
	version, err := strconv.Atoi(v.text)
	if v.kind != 'l' || err != nil || version < minPresetsVersion || version > maxPresetsVersion {
		return 0, fmt.Errorf("%s:%d: version is %s, and no CMake reads a presets file of a version outside %d to %d", file, v.line, v.text, minPresetsVersion, maxPresetsVersion)
	}
	if err := checkFields(file, "the file", root, rootFields, version); err != nil {
		return 0, err
	}
	return version, checkMinimum(file, root.member("cmakeMinimumRequired"))
}

// checkFields is why CMake refuses obj, what of a file of version: a
// field fields does not hold, or one from a later version.
func checkFields(file, what string, obj *jnode, fields map[string]int, version int) error {
	for i, k := range obj.keys {
		since, ok := fields[k]
		switch {
		case !ok:
			return fmt.Errorf("%s:%d: %s holds the field %s, which CMake refuses", file, obj.vals[i].line, what, strconv.Quote(k))
		case version < since:
			return fmt.Errorf("%s:%d: %s holds %s, which CMake reads from version %d, and the file is version %d", file, obj.vals[i].line, what, k, since, version)
		}
	}
	return nil
}

// checkMinimum is why CMake refuses n, a cmakeMinimumRequired: one newer
// than newestCMake, which every CMake errata was measured against
// refuses.
func checkMinimum(file string, n *jnode) error {
	if n == nil || n.kind != 'o' {
		return nil
	}
	for i, part := range []string{"major", "minor", "patch"} {
		p := n.member(part)
		if p == nil {
			return nil
		}
		v, ok := atoi(p.text)
		if !ok || v < newestCMake[i] {
			return nil
		}
		if v > newestCMake[i] {
			return fmt.Errorf("%s:%d: cmakeMinimumRequired asks for a CMake newer than %d.%d, which CMake %d.%d and older refuse", file, n.line, newestCMake[0], newestCMake[1], newestCMake[0], newestCMake[1])
		}
	}
	return nil
}

// checkPreset is why CMake refuses p, a configure preset, before it
// resolves any: a field it does not read at p's file's version.
func checkPreset(p preset) error {
	return checkFields(p.file, "the configure preset", p.obj, configureFields, p.version)
}

// addOthers adds the build, test and package presets of root, the presets
// file at file, whose configurePreset must name a configure preset.
func (p *presetPool) addOthers(file string, version int, root *jnode) {
	for _, kind := range []string{"buildPresets", "testPresets", "packagePresets"} {
		if list := root.member(kind); list != nil && list.kind == 'a' {
			for _, it := range list.items {
				p.others = append(p.others, preset{file: file, version: version, obj: it})
			}
		}
	}
}

// reaches reports whether the file from reaches the file to: it is to, or
// includes a file that reaches it.
func (p *presetPool) reaches(from, to string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(f string) bool {
		if f == to {
			return true
		}
		if seen[f] {
			return false
		}
		seen[f] = true
		for _, inc := range p.includes[f] {
			if walk(inc) {
				return true
			}
		}
		return false
	}
	return walk(from)
}

// resolveAll resolves every configure preset of the pool, as CMake does
// when it reads the files, so a cycle, an undefined parent or a field of
// the wrong type in a preset the spec does not name refuses the files as
// CMake refuses them. In a file of version 1 or 2 a preset that is not
// hidden must give a generator and a binaryDir, itself or through its
// inherits; and the configurePreset of a build, test or package preset
// must name a configure preset.
func (r *resolver) resolveAll() error {
	names := make([]string, 0, len(r.pool.byName))
	for name := range r.pool.byName {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		got, err := r.resolve(name)
		if err != nil {
			return err
		}
		if p := r.pool.byName[name]; p.version < 3 && !hidden(p) {
			for _, f := range []string{"generator", "binaryDir"} {
				if _, ok := got[f]; !ok {
					return fmt.Errorf("%s:%d: the configure preset %s gives no %s, which CMake refuses in a file of version %d", p.file, p.obj.line, strconv.Quote(name), f, p.version)
				}
			}
		}
	}
	return r.checkOthers()
}

// checkOthers is why CMake refuses a build, test or package preset of the
// pool: a configurePreset no file the request carries defines, when the
// request carries every file the pool includes.
func (r *resolver) checkOthers() error {
	for _, o := range r.pool.others {
		c := o.obj.member("configurePreset")
		if c == nil || c.kind != 's' || r.pool.missing != "" {
			continue
		}
		if _, ok := r.pool.byName[c.text]; !ok {
			return fmt.Errorf("%s:%d: a preset names the configure preset %s, which no file defines, and CMake refuses that", o.file, c.line, strconv.Quote(c.text))
		}
	}
	return nil
}

// condValue is what a preset's condition evaluates to, as errata can say.
type condValue int

const (
	condTrue condValue = iota
	condFalse
	condUnknown
)

// conditionHolds evaluates n, a preset's condition, as CMake does where
// errata can: none, null and true hold and false does not; const gives its
// value; equals and notEquals, inList and notInList compare strings with
// no $, which CMake would expand as a macro; anyOf, allOf and not combine
// the conditions they hold. Anything else, matches among them, is
// condUnknown.
func conditionHolds(n *jnode) condValue {
	if n == nil || n.kind != 'o' {
		return literalCondition(n)
	}
	t := n.member("type")
	if t == nil || t.kind != 's' {
		return condUnknown
	}
	return typedCondition(t.text, n)
}

// literalCondition is the condition n that is no object: none, null and
// true hold, false does not, and errata knows no other.
func literalCondition(n *jnode) condValue {
	switch {
	case n == nil || n.kind == 'l' && (n.text == "null" || n.text == "true"):
		return condTrue
	case n.kind == 'l' && n.text == "false":
		return condFalse
	}
	return condUnknown
}

// typedCondition is the condition object n whose type is kind.
func typedCondition(kind string, n *jnode) condValue {
	switch kind {
	case "const":
		return conditionHolds(n.member("value"))
	case "equals", "notEquals":
		return compareCondition(kind == "notEquals", n.member("lhs"), n.member("rhs"))
	case "inList", "notInList":
		return listCondition(kind == "notInList", n.member("string"), n.member("list"))
	case "not":
		return negate(conditionHolds(n.member("condition")))
	case "anyOf", "allOf":
		return combine(kind == "anyOf", n.member("conditions"))
	}
	return condUnknown
}

// plainString is the text of n when it is a string with no $, which CMake
// reads as no macro; ok is false otherwise.
func plainString(n *jnode) (text string, ok bool) {
	if n == nil || n.kind != 's' || strings.Contains(n.text, "$") {
		return "", false
	}
	return n.text, true
}

// compareCondition is lhs equal to rhs, or not, as negated says.
func compareCondition(negated bool, l, r *jnode) condValue {
	lhs, lok := plainString(l)
	rhs, rok := plainString(r)
	if !lok || !rok {
		return condUnknown
	}
	if (lhs == rhs) != negated {
		return condTrue
	}
	return condFalse
}

// listCondition is str in list, or not, as negated says.
func listCondition(negated bool, str, list *jnode) condValue {
	s, ok := plainString(str)
	if !ok || list == nil || list.kind != 'a' {
		return condUnknown
	}
	in := false
	for _, it := range list.items {
		text, ok := plainString(it)
		if !ok {
			return condUnknown
		}
		in = in || text == s
	}
	if in != negated {
		return condTrue
	}
	return condFalse
}

// negate is not v.
func negate(v condValue) condValue {
	switch v {
	case condTrue:
		return condFalse
	case condFalse:
		return condTrue
	case condUnknown:
	}
	return v
}

// combine is anyOf, when anyOf is set, or allOf of the conditions list
// holds: one that decides it decides it, and else an unknown one leaves
// it unknown.
func combine(anyOf bool, list *jnode) condValue {
	if list == nil || list.kind != 'a' {
		return condUnknown
	}
	decides, rest := condFalse, condTrue
	if anyOf {
		decides, rest = condTrue, condFalse
	}
	out := rest
	for _, it := range list.items {
		v := conditionHolds(it)
		if v == decides {
			return decides
		}
		if v == condUnknown {
			out = condUnknown
		}
	}
	return out
}

// atoi is the number text writes and whether it writes one.
func atoi(text string) (int, bool) {
	v, err := strconv.Atoi(text)
	return v, err == nil
}
