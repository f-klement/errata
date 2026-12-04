package autotools

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values of the argument s names in each call of its macro in
// f, in the file's order. A file autoconf would read otherwise than errata
// does is an error naming the file and the line. So is a value past room,
// the values the request's earlier files left of wire.MaxValues.
func (s spec) read(f wire.File, room int) ([]wire.Value, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	sc, err := scan(f.Data, s.macro)
	if err != nil {
		return nil, located(f, err)
	}
	out := []wire.Value{}
	for i, c := range sc.calls {
		vs, err := s.values(sc, c, i == 0)
		if err != nil {
			return nil, located(f, err)
		}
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

// checkBytes refuses a file with a CR, which m4 reads as a blank and
// errata ends a line at; a NUL; and text that is not UTF-8, since a value
// is text.
func checkBytes(f wire.File) error {
	if i := bytes.IndexByte(f.Data, '\r'); i >= 0 {
		return fmt.Errorf("%s:%d: a CR: m4 reads it as a blank and errata ends a line at it; save the file with LF line ends", f.Path, lineend.Line(f.Data, i))
	}
	if i := bytes.IndexByte(f.Data, 0); i >= 0 {
		return fmt.Errorf("%s:%d: a NUL byte, which a configure.ac does not hold", f.Path, lineend.Line(f.Data, i))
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

// values are the values the argument s names gives in the call c, with no
// file: none when the call has no such argument, one not literal with the
// argument as written when m4 could change it, else one for the scalar,
// each word or each module. first is whether c is the file's first call
// of the macro.
func (s spec) values(sc *scanner, c call, first bool) ([]wire.Value, error) {
	if s.arg.pos >= len(c.args) {
		return nil, nil
	}
	if err := s.checkForm(sc, c); err != nil {
		return nil, err
	}
	a := c.args[s.arg.pos]
	t := sc.arg(a)
	if !s.callLiteral(sc, c, first) || !textLiteral(t, s.arg.kind) {
		return []wire.Value{s.asWritten(sc, c, a)}, nil
	}
	switch s.arg.kind {
	case words:
		return s.words(sc, c, t), nil
	case modules:
		return s.modules(sc, c, t)
	}
	return []wire.Value{s.value(sc, c, string(t.text), sc.argStart(c, t), "", false)}, nil
}

// checkForm refuses to read AM_INIT_AUTOMAKE's options from its old form,
// a call with a second argument that is not empty: automake reads the
// first as the package's name and the second as its version.
func (s spec) checkForm(sc *scanner, c call) error {
	if s.macro != "AM_INIT_AUTOMAKE" || len(c.args) < 2 || len(sc.arg(c.args[1]).text) == 0 {
		return nil
	}
	return errorAt(c.at, "AM_INIT_AUTOMAKE has a second argument, so automake reads the old form: the package's name and its version, and no options")
}

// callLiteral reports whether m4 hands the macro the call c's arguments
// as written: the call stands at the top level, where m4 expands it once;
// no argument holds a name outside quotes, which may be a macro; no call
// of the read macro in the file hands m4 text errata never sees, which can
// define any macro, even one autoconf expands at AC_OUTPUT from what an
// earlier call stored; and for AC_INIT, c is the first call, since autoconf
// keeps the values the first one defines.
func (s spec) callLiteral(sc *scanner, c call, first bool) bool {
	if c.within != "" || sc.unseen || (s.macro == "AC_INIT" && !first) {
		return false
	}
	for _, a := range c.args {
		if sc.arg(a).unquoted {
			return false
		}
	}
	return true
}

// scalarBytes are the bytes besides digits that a literal scalar may
// hold. m4 reads none of them as a name, a quote, a comment, a parameter
// or an argument's end, and the shell reads none of them as code. A
// letter or _ starts a name, which a macro errata does not see may define;
// @ can make a quadrigraph such as @<:@, which autom4te turns into [;
// AC_INIT hands its arguments unquoted to a later macro, where ( opens an
// argument list nothing closes. Some macros write a scalar into the
// configure script with no quotes, as PKG_PROG_PKG_CONFIG writes
// _pkg_min_version=$1 and autoconf 2.69's AC_CONFIG_AUX_DIR a for list,
// so a blank splits it, ~ is the home directory, and < and > redirect.
const scalarBytes = ".-+/:=,"

// wordBytes are those of a literal word list: a scalar's and the blanks
// between words. The configure script writes each word between double
// quotes, and config.status reads the list again through an unquoted eval
// and for, so the shell expands $, ` and quotes, globs *, joins lines at
// \, fails on ), expands ~ and redirects at < and >.
const wordBytes = scalarBytes + " \t\n"

// moduleBytes are those of a literal module list: a word list's and the
// bytes of a comparison. pkg.m4 hands the list to pkg-config inside
// double quotes, where the shell reads none of them.
const moduleBytes = wordBytes + "<>~"

// argBytes are the bytes besides digits that the literal text of an
// argument of kind may hold.
var argBytes = [...]string{scalar: scalarBytes, words: wordBytes, modules: moduleBytes}

// textLiteral reports whether m4, the configure script and config.status
// read the argument t, of kind, as written: it holds only digits and the
// kind's argBytes, or for a version m4 compares, it is one m4 reads as
// written.
func textLiteral(t argText, kind int) bool {
	switch kind {
	case varPrefix:
		return false
	case m4Version:
		return m4VersionLiteral(t.text)
	}
	for _, c := range t.text {
		if !isDigit(c) && strings.IndexByte(argBytes[kind], c) < 0 {
			return false
		}
	}
	return true
}

// m4VersionLiteral reports whether m4_version_compare, which AC_PREREQ
// and pkg.m4's PKG_PREREQ call, reads the version v as written: fields of
// digits between single dots. It turns each - and , into a dot as well,
// so [2-80] compares as 2.80, and hands each field to m4's eval, which
// computes 1+2 and 1/2, stops on : and =, and stops on an empty field,
// as in [.2] or [2..69]. eval is 32-bit signed and wraps a field past
// 2147483647, so [2.4294967365] compares as 2.69: a field of at most 9
// digits is below that.
func m4VersionLiteral(v []byte) bool {
	for _, field := range bytes.Split(v, []byte(".")) {
		if len(field) == 0 || len(field) > 9 || len(bytes.TrimLeft(field, "0123456789")) > 0 {
			return false
		}
	}
	return true
}

// asWritten is the value of an argument m4 could change: its text as the
// file writes it, quotes and all, without the blanks at its end, not
// literal.
func (s spec) asWritten(sc *scanner, c call, a span) wire.Value {
	text := strings.TrimRight(string(sc.data[a.lo:a.hi]), " \t\n\v\f")
	return s.value(sc, c, text, a.lo, "", true)
}

// words are the values of a list argument t, one for each word, split at
// blanks as m4_foreach_w and automake split it.
func (s spec) words(sc *scanner, c call, t argText) []wire.Value {
	var out []wire.Value
	for _, w := range runs(t.text, " \t\n") {
		out = append(out, s.value(sc, c, string(t.text[w.lo:w.hi]), t.at[w.lo], "", false))
	}
	return out
}

// value is a value with its text, at the line of the offset at, keyed by
// the argument's name or by its module, with the condition the call stands
// under and cond after it.
func (s spec) value(sc *scanner, c call, text string, at int, cond string, notLiteral bool) wire.Value {
	key := s.arg.name
	if s.module != "" {
		key = s.module
	}
	v := wire.Value{Text: &text, Line: lineend.Line(sc.data, at), Key: &key, NotLiteral: notLiteral}
	var parts []string
	for _, p := range []string{c.condition(), cond} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) > 0 {
		joined := strings.Join(parts, ", ")
		v.Condition = &joined
	}
	return v
}

// condition is what the call stands inside, as a value's condition names
// it, or "" at the top level.
func (c call) condition() string {
	switch c.within {
	case "":
		return ""
	case "quotes":
		return "inside quotes"
	}
	return "inside " + c.within
}

// argStart is the offset of t's first byte, or the call's for an empty
// argument.
func (sc *scanner) argStart(c call, t argText) int {
	if len(t.at) == 0 {
		return c.at
	}
	return t.at[0]
}

// runs are the runs of text between the bytes of seps, as spans of it.
func runs(text []byte, seps string) []span {
	var out []span
	lo := -1
	for i := 0; i <= len(text); i++ {
		sep := i == len(text) || strings.IndexByte(seps, text[i]) >= 0
		switch {
		case sep && lo >= 0:
			out = append(out, span{lo, i})
			lo = -1
		case !sep && lo < 0:
			lo = i
		}
	}
	return out
}
