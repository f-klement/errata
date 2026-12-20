package meson

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"

	"github.com/f-klement/errata/internal/plugin/sent"
)

// read is the values of the argument s names in each call of its function
// in f, one of the request's files, in the file's order. A file Meson's
// parser refuses is an error naming the file and the line. So is a value
// past room, the values the request's earlier files left of
// wire.MaxValues.
func (s spec) read(f wire.File, files *sent.Files, room int) ([]wire.Value, error) {
	if !utf8.Valid(f.Data) {
		return nil, fmt.Errorf("%s: the file is not UTF-8, which Meson reads", f.Path)
	}
	calls, err := parse(f.Data)
	if err != nil {
		return nil, located(f, err)
	}
	slices.SortStableFunc(calls, func(a, b call) int { return a.at - b.at })
	afterSubdirDone(calls)
	markRefusals(f, files, calls)
	if s.call == "option" {
		s.options(f, files, calls)
	}
	out := []wire.Value{}
	for _, c := range calls {
		if c.name != s.call {
			continue
		}
		vs := s.values(f.Data, c)
		if len(out)+len(vs) > room {
			return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the files", f.Path, lineend.Line(f.Data, c.at), wire.MaxValues)
		}
		for _, v := range vs {
			v.File = f.Path
			out = append(out, v)
		}
	}
	return out, nil
}

// markRefusals marks the calls of f, one of the request's files, with why
// Meson may refuse it (setupFails, buildFileWhy), and those of a
// meson.build at or after the end of its reading with why it ended
// there.
func markRefusals(f wire.File, files *sent.Files, calls []call) {
	if !strings.HasSuffix("/"+f.Path, "/meson.build") {
		underAll(calls, cmp.Or(setupFails(f.Data, calls, len(f.Data)), buildFileWhy(f, files)))
		return
	}
	underAll(calls, cmp.Or(setupFails(f.Data, calls, buildEnd(f.Data, calls)), buildFileWhy(f, files)))
	end, why := readingEnd(f.Data, calls)
	afterEnd(calls, end, why)
}

// underAll marks every call with why, which keeps any value of the file
// from being literal, unless it stands under something already.
func underAll(calls []call, why string) {
	for i := range calls {
		calls[i].under = cmp.Or(calls[i].under, why)
	}
}

// afterEnd marks each call at or after the offset end, where the reading
// ended, with why.
func afterEnd(calls []call, end int, why string) {
	for i, c := range calls {
		if end >= 0 && c.at >= end {
			calls[i].under = cmp.Or(c.under, why)
		}
	}
}

// afterSubdirDone marks each top level call after the first
// subdir_done(), in the file's order, which need not run.
func afterSubdirDone(calls []call) {
	done := false
	for i, c := range calls {
		if done && c.under == "" {
			calls[i].under = "after subdir_done()"
		}
		done = done || c.name == "subdir_done"
	}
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

// values are the values the argument s names gives in the call c, with no
// file: none when c is not a call the spec reads or has no such argument;
// one for a scalar and one for each element of an array of scalars, each
// literal when Meson reads it as written; and else one not literal, with
// the argument as written.
func (s spec) values(data []byte, c call) []wire.Value {
	a, why, found := s.chosen(c)
	if !found {
		return nil
	}
	if why == "" && c.name == "dependency" {
		why = emptyName(c)
	}
	if why == "" {
		why = s.writtenWhy(data, c, a)
	}
	if why == "" {
		return s.scalars(data, a)
	}
	text := strings.TrimRight(string(data[a.lo:a.hi]), " \t\r\n")
	return []wire.Value{s.value(data, text, a.lo, why, true)}
}

// writtenWhy is why the argument a of c, which no call around it makes
// not literal, is still not literal as written, or "".
func (s spec) writtenWhy(data []byte, c call, a node) string {
	switch {
	case a.kind != nScalar && a.kind != nArray:
		return "an expression Meson evaluates, which errata does not"
	case a.kind == nArray && s.positional >= 0:
		return cmp.Or(s.typeWhy(data, c, a), "an array, which Meson flattens among the positional arguments")
	}
	return s.typeWhy(data, c, a)
}

// chosen is the argument the spec names in c, the first reason the call
// or the argument gives for its values to be not literal, and whether c
// is a call the spec reads that has the argument.
func (s spec) chosen(c call) (node, string, bool) {
	why, ok := s.matches(c)
	if !ok {
		return node{}, "", false
	}
	a, why2, found := s.argumentOf(c)
	return a, cmp.Or(why, c.under, why2), found
}

// matches reports whether c is a call the spec reads: one of its
// function, whose first positional argument is the spec's name when it
// names one. A call whose first positional argument Meson computes may be
// one, so it counts, and the reason its values are not literal is the
// string returned.
func (s spec) matches(c call) (string, bool) {
	if c.name != s.call {
		return "", false
	}
	if s.name == "" {
		return "", true
	}
	if len(c.args) == 0 || c.args[0].kw != "" {
		return "", false
	}
	first := c.args[0].expr
	if first.kind != nScalar || !first.scalars[0].literal {
		return "its name is not literal", true
	}
	return "", first.scalars[0].text == s.name
}

// argumentOf is the expression of c's argument the spec names, why its
// values are not literal, if Meson could read another, and whether c has
// such an argument. Meson flattens an array among the positional
// arguments into them, so a positional argument after one that is not a
// scalar may stand at another place; and it keeps the last of a keyword
// argument given twice, which errata reads as not literal.
func (s spec) argumentOf(c call) (node, string, bool) {
	if s.positional < 0 {
		return s.keywordOf(c)
	}
	var positional []node
	for _, a := range c.args {
		if a.kw == "" {
			positional = append(positional, a.expr)
		}
	}
	if s.positional >= len(positional) {
		return node{}, "", false
	}
	for _, p := range positional[:s.positional] {
		if p.kind != nScalar {
			return positional[s.positional], "an argument before it may be an array, which Meson flattens", true
		}
	}
	return positional[s.positional], "", true
}

// keywordOf is argumentOf for a keyword argument.
func (s spec) keywordOf(c call) (node, string, bool) {
	var found []node
	for _, a := range c.args {
		if a.kw == s.kwarg {
			found = append(found, a.expr)
		}
	}
	switch len(found) {
	case 0:
		return node{}, "", false
	case 1:
		return found[0], "", true
	}
	return found[len(found)-1], "the keyword argument is given more than once", true
}

// scalars are the values of a literal argument a: one for each scalar,
// each at its own line, not literal when errata could not decode it as
// Meson does.
func (s spec) scalars(data []byte, a node) []wire.Value {
	out := make([]wire.Value, 0, len(a.scalars))
	for _, sc := range a.scalars {
		if sc.literal {
			out = append(out, s.value(data, sc.text, sc.at, "", false))
			continue
		}
		end := scalarEnd(data, sc.at)
		why := "an escape errata does not decode"
		if isDigit(data[sc.at]) {
			why = "an integer past 64 bits, which errata does not read"
		}
		out = append(out, s.value(data, string(data[sc.at:end]), sc.at, why, true))
	}
	return out
}

// scalarEnd is the end of the string or number written at at.
func scalarEnd(data []byte, at int) int {
	t, err := next(data, at)
	if err != nil {
		return len(data)
	}
	return t.hi
}

// value is a value with its text, at the line of the offset at, keyed by
// the argument, with why it is not literal as its condition.
func (s spec) value(data []byte, text string, at int, why string, notLiteral bool) wire.Value {
	key := s.key()
	v := wire.Value{Text: &text, Line: lineend.Line(data, at), Key: &key, NotLiteral: notLiteral}
	if why != "" {
		v.Condition = &why
	}
	return v
}

// typeWhy is why the literal argument a of c is a value Meson refuses or
// converts, for the arguments whose type the kind knows: project()'s
// version, a string or an array of one; dependency()'s version, strings;
// and option()'s value, of the option's type. Any other gives "".
func (s spec) typeWhy(data []byte, c call, a node) string {
	switch {
	case s.kwarg == "version":
		return versionWhy(s.call, data, a)
	case s.call == "option" && s.kwarg == "value":
		return optionWhy(data, c, a)
	}
	return ""
}

// versionWhy is why a, the version keyword of a call of fn, is a value
// Meson refuses there, or "".
func versionWhy(fn string, data []byte, a node) string {
	switch {
	case fn == "project" && a.kind == nArray:
		return "an array, which project()'s version takes only of a File"
	case fn == "project" && !allStrings(data, a):
		return "a version Meson refuses: it takes a string"
	case fn == "dependency" && !allStrings(data, a):
		return "a version requirement Meson refuses: it takes strings"
	}
	return ""
}

// optionWhy is why the value a of the option() call c is not one its
// type takes as written, or "".
func optionWhy(data []byte, c call, a node) string {
	typ, ok := optionType(data, c)
	if !ok {
		return "an option whose type errata cannot read"
	}
	takes, known := optionTypes[typ]
	switch {
	case !known:
		return "an option of a type errata does not read"
	case a.kind == nArray && typ != "array", a.kind == nScalar && typ == "array", !takes(data, c, a):
		return "a value of another type than the option's " + typ + ", which Meson refuses or converts"
	}
	return boundsWhy(data, c, a, typ)
}

// boundsWhy is why the value a of the option() call c, of a type it
// takes, is outside the bounds the call sets, which Meson refuses, or "":
// an integer below min or above max, an array element outside choices.
func boundsWhy(data []byte, c call, a node, typ string) string {
	for _, kw := range []string{"min", "max"} {
		if why := boundWhy(data, c, a, typ, kw); why != "" {
			return why
		}
	}
	if a.kind != nArray || !hasKwarg(c, "choices") {
		return ""
	}
	return choicesWhy(data, c, a)
}

// boundWhy is why the value a of the option() call c of type typ is past
// its bound kw, min or max, or errata cannot read the bound, or "".
func boundWhy(data []byte, c call, a node, typ, kw string) string {
	bound, ok, given := kwargInt(data, c, kw)
	switch {
	case !given:
	case !ok || typ != "integer":
		return "a " + kw + " errata cannot read"
	case kw == "min" && compareInt(a.scalars[0].text, bound) < 0, kw == "max" && compareInt(a.scalars[0].text, bound) > 0:
		return "a value past the option's " + kw
	}
	return ""
}

// choicesWhy is why an element of the array a is outside the choices of
// the option() call c, or "".
func choicesWhy(data []byte, c call, a node) string {
	allowed := choices(data, c)
	for _, sc := range a.scalars {
		if !slices.Contains(allowed, sc.text) {
			return "an element outside the option's choices"
		}
	}
	return ""
}

// kwargInt is the literal integer the keyword argument kw of c gives in
// decimal, whether it is one, and whether c gives kw at all.
func kwargInt(data []byte, c call, kw string) (string, bool, bool) {
	var found []node
	for _, a := range c.args {
		if a.kw == kw {
			found = append(found, a.expr)
		}
	}
	if len(found) == 0 {
		return "", false, false
	}
	ok := len(found) == 1 && found[0].kind == nScalar && found[0].scalars[0].literal && isDigit(data[found[0].scalars[0].at])
	if !ok {
		return "", false, true
	}
	return found[0].scalars[0].text, true, true
}

// compareInt compares two decimal integers without leading zeros, as
// cmp.Compare does.
func compareInt(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

// hasKwarg reports whether c gives the keyword argument kw.
func hasKwarg(c call, kw string) bool {
	return slices.ContainsFunc(c.args, func(a arg) bool { return a.kw == kw })
}

// optionTypes says, for each type of option errata reads, whether a
// value, a scalar for all but an array, is one the type takes as written.
var optionTypes = map[string]func(data []byte, c call, a node) bool{
	"string": func(data []byte, _ call, a node) bool { return allStrings(data, a) },
	"array":  func(data []byte, _ call, a node) bool { return allStrings(data, a) },
	"integer": func(data []byte, _ call, a node) bool {
		return isDigit(data[a.scalars[0].at])
	},
	"boolean": func(data []byte, _ call, a node) bool {
		text := a.scalars[0].text
		return (text == "true" || text == "false") && data[a.scalars[0].at] != '\''
	},
	"combo": func(data []byte, c call, a node) bool {
		return allStrings(data, a) && slices.Contains(choices(data, c), a.scalars[0].text)
	},
	"feature": func(data []byte, _ call, a node) bool {
		return allStrings(data, a) && slices.Contains([]string{"enabled", "disabled", "auto"}, a.scalars[0].text)
	},
}

// allStrings reports whether every scalar of a is a string, which starts
// with a quote.
func allStrings(data []byte, a node) bool {
	for _, sc := range a.scalars {
		if data[sc.at] != '\'' {
			return false
		}
	}
	return true
}

// optionType is the literal string the type keyword of the option()
// call c gives, when c gives it once.
func optionType(data []byte, c call) (string, bool) {
	var found []node
	for _, a := range c.args {
		if a.kw == "type" {
			found = append(found, a.expr)
		}
	}
	if len(found) != 1 || found[0].kind != nScalar || !found[0].scalars[0].literal || data[found[0].scalars[0].at] != '\'' {
		return "", false
	}
	return found[0].scalars[0].text, true
}

// choices are the literal strings of a combo option's choices.
func choices(data []byte, c call) []string {
	var out []string
	for _, a := range c.args {
		if a.kw != "choices" || a.expr.kind != nArray || !allStrings(data, a.expr) {
			continue
		}
		for _, sc := range a.expr.scalars {
			if sc.literal {
				out = append(out, sc.text)
			}
		}
	}
	return out
}

// options marks the option() calls of f that a setup may not give the
// value they declare: each when optionsWhy says the file is outside the
// model; each that project()'s default_options set; and each that a
// later option() of the same name replaces, as Meson keeps the last.
func (s spec) options(f wire.File, files *sent.Files, calls []call) {
	fileWhy, named := optionsWhy(f, files, calls)
	for i, c := range calls {
		if c.name != "option" {
			continue
		}
		why := cmp.Or(fileWhy, named[optionName(c)])
		if why == "" && slices.ContainsFunc(calls[i+1:], func(d call) bool { return d.name == "option" && optionName(d) == optionName(c) }) {
			why = "a later option() of the same name, which Meson keeps"
		}
		calls[i].under = cmp.Or(c.under, why)
	}
}

// optionName is the literal name an option() call declares, or "".
func optionName(c call) string {
	if len(c.args) == 0 || c.args[0].kw != "" || c.args[0].expr.kind != nScalar || !c.args[0].expr.scalars[0].literal {
		return ""
	}
	return c.args[0].expr.scalars[0].text
}

// reservedNames are the names of Meson's own options, which an option()
// may not take, in Meson 1.7.0 or 1.12.1; reservedPrefixes start the
// names of its base, backend and compiler options, which it may not take
// either.
var (
	reservedNames = strings.Fields(`auto_features backend bindir buildtype cmake_prefix_path datadir debug
		default_both_libraries default_library errorlogs force_fallback_for genvslite includedir infodir
		install_umask layout libdir libexecdir licensedir localedir localstatedir mandir namingscheme
		optimization os2_emxomf pkg_config_path prefer_static prefix sbindir sharedstatedir stdsplit strip
		sysconfdir unity unity_size vsenv warning_level werror wrap_mode`)
	reservedPrefixes = strings.Fields(`b_ backend_ c_ cpp_ cs_ cuda_ cython_ d_ fortran_ java_ linearasm_
		masm_ nasm_ objc_ objcpp_ rust_ swift_ vala_`)
)

// reserved reports whether Meson reserves the option name.
func reserved(name string) bool {
	return slices.Contains(reservedNames, name) || slices.ContainsFunc(reservedPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

// literalStrings reports whether a is a string or an array of strings,
// each literal.
func literalStrings(data []byte, a node) bool {
	return (a.kind == nArray || a.kind == nScalar) && allStrings(data, a) && !slices.ContainsFunc(a.scalars, func(sc scalar) bool { return !sc.literal })
}
