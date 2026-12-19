package meson

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The model is what the kind reads options from. An option() value is
// literal only when its options file is option() calls alone, each in a
// form optionKeywords takes, the request carries no second options file
// beside it, and the meson.build beside it has a project() first whose
// default_options are entries the model takes and nothing before the end
// of its reading that either Meson refuses, such as a dependency() that
// names a dependency twice. Anything else makes every option value of the
// file not literal; a refusal at or after the end leaves them literal,
// since Meson has read the options by then. A meson.build's own values
// are not literal under the same default_options and refusals.

// optionKeywords are the keyword arguments of option() the model takes
// beside type, by the option's type, each with what its value must be:
// the option's value, a literal string, a literal boolean, a literal
// integer, or an array of literal strings. deprecated is in it as true or
// false, which only warn; a string, an array or a dictionary renames or
// maps values, and is outside it.
var optionKeywords = map[string]map[string]string{
	"string":  {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag"},
	"boolean": {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag"},
	"feature": {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag"},
	"combo":   {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag", "choices": "strings"},
	"array":   {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag", "choices": "strings"},
	"integer": {"value": "value", "description": "string", "yield": "boolean", "deprecated": "flag", "min": "integer", "max": "integer"},
}

// builtinValues are Meson's own options a default_options entry of the
// model may set, each with the values Meson 1.7.0 and 1.12.1 both take.
// The language options are those both took in a project() of C, C++, both
// or neither (the sixth round's measurement): where the project names the
// language, Meson checks the value, so only these are in the model; where
// it does not, Meson takes any, but the model still takes only these.
var builtinValues = map[string][]string{
	"b_ndebug": {"true", "false", "if-release"},
	"c_std": {"none", "c89", "c99", "c11", "c17", "c18", "c2x", "c23", "gnu89", "gnu99", "gnu11", "gnu17", "gnu18",
		"gnu2x", "gnu23", "gnu99,c99", "c11,c99"},
	"cpp_eh": {"none", "default", "a", "s", "sc"},
	"cpp_std": {"none", "c++98", "c++03", "c++11", "c++14", "c++17", "c++1z", "c++20", "c++2a", "c++23", "c++26",
		"gnu++11", "gnu++14", "gnu++17", "gnu++20", "c++11,c++14"},
	"buildtype":       {"plain", "debug", "debugoptimized", "release", "minsize", "custom"},
	"debug":           {"true", "false"},
	"default_library": {"shared", "static", "both"},
	"optimization":    {"plain", "0", "g", "1", "2", "3", "s"},
	"strip":           {"true", "false"},
	"warning_level":   {"0", "1", "2", "3", "everything"},
	"werror":          {"true", "false"},
}

// optionsWhy is why no option value of f, an options file, is literal, or
// "", and the options the default_options beside it set, by name, each
// with why.
func optionsWhy(f wire.File, files []wire.File, calls []call) (string, map[string]string) {
	cut := strings.LastIndexByte(f.Path, '/') + 1
	dir, base := f.Path[:cut], f.Path[cut:]
	other := map[string]string{"meson_options.txt": "meson.options", "meson.options": "meson_options.txt"}[base]
	switch {
	case other == "":
		return "an option() outside an options file, which Meson refuses", nil
	case slices.ContainsFunc(files, func(g wire.File) bool { return g.Path == dir+other }):
		return "both meson.options and meson_options.txt beside each other, which Meson refuses", nil
	}
	if why := optionsFileWhy(f.Data, calls); why != "" {
		return why, nil
	}
	if why := parentWhy(f.Path, files); why != "" {
		return why, nil
	}
	i := slices.IndexFunc(files, func(g wire.File) bool { return g.Path == dir+"meson.build" })
	if i < 0 {
		return "the request carries no meson.build beside the file, whose project() default_options may set the option", nil
	}
	why, named := buildWhy(files[i].Data, f.Data, calls)
	if why != "" {
		return "the meson.build beside the file: " + why, nil
	}
	return "", named
}

// optionsFileWhy is why the calls of an options file whose bytes are data
// are not all option() calls in a form of the model, or "".
func optionsFileWhy(data []byte, calls []call) string {
	for _, c := range calls {
		why := "a statement other than an option() call, which Meson refuses in an options file"
		what := "statement"
		if c.name != looseStatement {
			what = c.name + "()"
		}
		if c.name == "option" {
			why = optionModelWhy(data, c)
		}
		if why != "" {
			return fmt.Sprintf("the %s at line %d: %s", what, lineend.Line(data, c.at), why)
		}
	}
	return ""
}

// optionModelWhy is why the option() call c is outside the model, or "":
// it names one option, with a name Meson takes, and gives a type and the
// keywords optionKeywords takes for it, once each, each of its kind.
func optionModelWhy(data []byte, c call) string {
	if why := optionNameWhy(c); why != "" {
		return why
	}
	typ, _ := optionType(data, c)
	kinds, known := optionKeywords[typ]
	if !known {
		return "a type errata cannot read or does not take"
	}
	seen := map[string]bool{}
	for _, a := range c.args[1:] {
		if why := keywordModelWhy(data, c, a, kinds, seen); why != "" {
			return why
		}
	}
	switch {
	case typ == "combo" && !seen["choices"]:
		return "a combo without choices, which Meson refuses"
	case typ == "integer" && !seen["value"]:
		return defaultBoundWhy(data, c)
	}
	return ""
}

// integerDefault is the value Meson 1.7.0 and 1.12.1 give an integer
// option() without a value: its value keyword's default is true, which
// the option reads as 1.
const integerDefault = "1"

// defaultBoundWhy is why Meson refuses the integer option() call c,
// which gives no value, or "": its default, integerDefault, below its min
// or above its max, as Meson checks it, or a bound errata cannot read.
func defaultBoundWhy(data []byte, c call) string {
	for _, kw := range []string{"min", "max"} {
		bound, ok, given := kwargInt(data, c, kw)
		switch {
		case !given:
		case !ok:
			return "a " + kw + " errata cannot read"
		case kw == "min" && compareInt(integerDefault, bound) < 0, kw == "max" && compareInt(integerDefault, bound) > 0:
			return "no value, whose default 1 is past the option's " + kw + ", which Meson refuses"
		}
	}
	return ""
}

// optionNameWhy is why the option() call c does not name one option as
// Meson takes it, or "": one literal positional name, of letters,
// digits, _ and -, that Meson does not reserve.
func optionNameWhy(c call) string {
	name := optionName(c)
	switch {
	case slices.IndexFunc(c.args, func(a arg) bool { return a.kw == "" }) != 0 || name == "" ||
		slices.ContainsFunc(c.args[1:], func(a arg) bool { return a.kw == "" }):
		return "other than one literal name, which the model does not take"
	case strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "":
		return "a name with other than letters, digits, _ and -, which Meson refuses"
	case reserved(name):
		return "a name Meson reserves"
	}
	return ""
}

// keywordModelWhy is why the keyword argument a of the option() call c is
// outside the model, or "", given the kinds of its type's keywords and
// the keywords seen before it.
func keywordModelWhy(data []byte, c call, a arg, kinds map[string]string, seen map[string]bool) string {
	kind, ok := kinds[a.kw]
	if a.kw == "type" {
		kind, ok = "string", true
	}
	if !ok || seen[a.kw] {
		return "the keyword " + a.kw + ", which the model does not take here or takes once"
	}
	seen[a.kw] = true
	if !literalValue(a.expr) {
		return "the keyword " + a.kw + " with a value errata cannot read"
	}
	if kind == "value" {
		return optionWhy(data, c, a.expr)
	}
	return keywordKindWhy(data, a, kind)
}

// keywordKindWhy is why the literal value of the option() keyword a is
// not of kind, or "".
func keywordKindWhy(data []byte, a arg, kind string) string {
	switch {
	case kind == "flag" && !keywordKinds["boolean"](data, a.expr):
		return "the keyword " + a.kw + " with other than true or false, which renames or maps values"
	case kind != "flag" && !keywordKinds[kind](data, a.expr):
		return "the keyword " + a.kw + " with other than " + kind + ", which Meson refuses"
	}
	return ""
}

// literalValue reports whether v is a literal as written: a string,
// number or boolean, or an array of them.
func literalValue(v node) bool {
	return (v.kind == nScalar || v.kind == nArray) && !slices.ContainsFunc(v.scalars, func(sc scalar) bool { return !sc.literal })
}

// keywordKinds say whether a literal value is of each kind
// optionKeywords names.
var keywordKinds = map[string]func(data []byte, a node) bool{
	"string": func(data []byte, a node) bool { return a.kind == nScalar && allStrings(data, a) },
	"boolean": func(data []byte, a node) bool {
		return a.kind == nScalar && !allStrings(data, a) && (a.scalars[0].text == "true" || a.scalars[0].text == "false")
	},
	"integer": func(data []byte, a node) bool { return a.kind == nScalar && isDigit(data[a.scalars[0].at]) },
	"strings": func(data []byte, a node) bool { return a.kind == nArray && len(a.scalars) > 0 && allStrings(data, a) },
}

// buildWhy is why a meson.build, whose bytes are data, takes a setup
// outside the model, or "", and the options of the options file beside
// it, whose bytes are odata and calls ocalls, that its default_options
// set. ocalls is nil when the request carries no options file.
func buildWhy(data, odata []byte, ocalls []call) (string, map[string]string) {
	calls, err := parse(data)
	if err != nil || !utf8.Valid(data) {
		return "a file errata cannot read", nil
	}
	slices.SortStableFunc(calls, func(a, b call) int { return a.at - b.at })
	if why := setupFails(data, calls, buildEnd(data, calls)); why != "" {
		return why, nil
	}
	if len(calls) == 0 || calls[0].name != "project" {
		return "a file whose first statement is not a project() call", nil
	}
	if why := projectModelWhy(data, calls[0]); why != "" {
		return why, nil
	}
	return defaultsModelWhy(data, calls[0], odata, ocalls)
}

// setupFails is why both Mesons refuse a setup of the file whose bytes
// are data and calls calls before the offset end, where its reading ends,
// or "": a token tokensWhy names, a dependency() that names a dependency
// twice, or a top level statement topFails names. A statement Meson
// refuses at or after the end fails the setup after every value before
// the end was set.
func setupFails(data []byte, calls []call, end int) string {
	if why := tokensWhy(data, end); why != "" {
		return why
	}
	if why := topFails(data, calls, end); why != "" {
		return why
	}
	for _, c := range calls {
		if c.at < end && c.name == "dependency" && repeatsName(c) {
			return fmt.Sprintf("the dependency() at line %d, which names a dependency twice, which Meson refuses", lineend.Line(data, c.at))
		}
	}
	return ""
}

// buildEnd is the offset at which the reading of a meson.build whose
// bytes are data and calls calls ends (readingEnd), or its length.
func buildEnd(data []byte, calls []call) int {
	if end, _ := readingEnd(data, calls); end >= 0 {
		return end
	}
	return len(data)
}

// builtinObjects are the names Meson 1.7.0 and 1.12.1 keep their own
// objects under, in the interpreter's builtin table: set_variable(), which
// an assignment goes through, refuses each ("Tried to overwrite internal
// variable").
var builtinObjects = map[string]bool{"meson": true, "build_machine": true, "host_machine": true, "target_machine": true}

// tokensWhy is why Meson refuses the file whose bytes are data, by its
// tokens, or "": a string with an escape outside the model (escape),
// which its lexer refuses before any statement runs, and before the
// offset end an assignment, = or +=, or a foreach loop variable, of one
// of builtinObjects.
func tokensWhy(data []byte, end int) string {
	toks, err := lex(data)
	if err != nil {
		return ""
	}
	for i, t := range toks {
		switch {
		case t.escaped:
			return fmt.Sprintf("the string at line %d, with an escape outside the model, which Meson's lexer may refuse", lineend.Line(data, t.lo))
		case t.lo < end && t.kind == tName && builtinObjects[t.text] && assignedAt(toks, i):
			return fmt.Sprintf("the assignment of %s at line %d, an object Meson keeps, which it refuses", t.text, lineend.Line(data, t.lo))
		}
	}
	return ""
}

// assignedAt reports whether the name token toks[i] is assigned by =. An
// assignment by += and a foreach's loop variable stand in a statement the
// model does not follow, so at or after the end of the reading.
func assignedAt(toks []token, i int) bool {
	next := toks[i+1]
	return next.kind == tPunct && next.text == "="
}

// repeatsName reports whether the dependency() call c gives a literal
// name twice among its positional arguments.
func repeatsName(c call) bool {
	var names []string
	for _, a := range c.args {
		if a.kw != "" {
			continue
		}
		for _, sc := range a.expr.scalars {
			if sc.literal && sc.text != "" && slices.Contains(names, sc.text) {
				return true
			}
			names = append(names, sc.text)
		}
	}
	return false
}

// emptyName is why the dependency() call c gives no literal value, or "":
// a literal empty string among its names, which Meson drops before it reads the
// others, so a name's place is not the one written.
func emptyName(c call) string {
	for _, a := range c.args {
		if a.kw == "" && slices.ContainsFunc(a.expr.scalars, func(sc scalar) bool { return sc.literal && sc.text == "" }) {
			return "a '' among the names, which dependency() drops before it reads the others"
		}
	}
	return ""
}

// defaultsModelWhy is why the default_options of the project() call c are
// outside the model, or "", and the options of the options file whose
// bytes are odata and calls ocalls they set: each entry is name=value, for
// a builtin of builtinValues with a value it takes, or an option() of
// that file with a value its type takes, each name once.
func defaultsModelWhy(data []byte, c call, odata []byte, ocalls []call) (string, map[string]string) {
	a, twice, found := (spec{call: "project", kwarg: "default_options", positional: -1}).keywordOf(c)
	switch {
	case c.under != "":
		return "a project() errata cannot read", nil
	case !found:
		return "", map[string]string{}
	case twice != "" || !literalStrings(data, a):
		return "project()'s default_options, which errata cannot read", nil
	}
	named := map[string]string{}
	for _, sc := range a.scalars {
		key, value, ok := strings.Cut(sc.text, "=")
		why := entryWhy(key, value, odata, ocalls)
		if !ok || named[key] != "" {
			why = "no =, or a name given twice"
		}
		if why != "" {
			return fmt.Sprintf("project()'s default_options entry %q, %s", sc.text, why), nil
		}
		named[key] = "project()'s default_options, which set the option"
	}
	return "", named
}

// entryWhy is why a default_options entry key=value is outside the
// model, or "", given the options file whose bytes are odata and calls
// ocalls.
func entryWhy(key, value string, odata []byte, ocalls []call) string {
	if values, builtin := builtinValues[key]; builtin {
		if slices.Contains(values, value) {
			return ""
		}
		return "a value of a builtin option the model does not take"
	}
	i := slices.IndexFunc(ocalls, func(c call) bool { return c.name == "option" && optionName(c) == key })
	if i < 0 {
		return "which names no option() of the options file and no builtin the model takes, which Meson refuses"
	}
	return ownEntryWhy(odata, ocalls[i], value)
}

// ownEntryWhy is why value, the value a default_options entry gives the
// option() call c of the options file whose bytes are odata, is outside
// the model, or "": any for a string, true or false for a boolean, a
// choice for a combo, and enabled, disabled or auto for a feature.
func ownEntryWhy(odata []byte, c call, value string) string {
	typ, _ := optionType(odata, c)
	switch {
	case typ == "string",
		typ == "boolean" && (value == "true" || value == "false"),
		typ == "combo" && slices.Contains(choices(odata, c), value),
		typ == "feature" && slices.Contains([]string{"enabled", "disabled", "auto"}, value):
		return ""
	}
	return "a value for the option's type the model does not take"
}

// buildFileWhy is why no value of f, a meson.build, is literal, or "":
// a setup of it is outside the model, with the options file beside it
// when the request carries one.
func buildFileWhy(f wire.File, files []wire.File) string {
	cut := strings.LastIndexByte(f.Path, '/') + 1
	if f.Path[cut:] != "meson.build" {
		return ""
	}
	var odata []byte
	var ocalls []call
	for _, base := range []string{"meson.options", "meson_options.txt"} {
		i := slices.IndexFunc(files, func(g wire.File) bool { return g.Path == f.Path[:cut]+base })
		if i < 0 {
			continue
		}
		calls, err := parse(files[i].Data)
		if why := optionsRefusedWhy(files[i].Data, calls, err); why != "" {
			return "the options file " + base + " beside it, which project() reads: " + why
		}
		if odata == nil {
			odata, ocalls = files[i].Data, calls
		}
	}
	why, _ := buildWhy(f.Data, odata, ocalls)
	return why
}

// optionsRefusedWhy is why Meson refuses, at project(), the options file
// whose bytes are data and calls calls, which its parser read with the
// error err, by what the model checks of it, or "": an error, a token
// tokensWhy names, or an integer option() whose default is past its
// bounds (defaultBoundWhy).
func optionsRefusedWhy(data []byte, calls []call, err error) string {
	if err != nil {
		return "a file Meson's parser refuses"
	}
	if why := tokensWhy(data, len(data)); why != "" {
		return why
	}
	for _, c := range calls {
		typ, _ := optionType(data, c)
		if c.name == "option" && typ == "integer" && !hasKwarg(c, "value") {
			if why := defaultBoundWhy(data, c); why != "" {
				return why
			}
		}
	}
	return ""
}
