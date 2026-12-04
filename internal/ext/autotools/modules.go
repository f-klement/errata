package autotools

import (
	"bytes"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// moduleBreaks are the bytes that end a module's name in a pkg-config
// module list: a blank or a comma between modules, and the bytes of a
// comparison.
const moduleBreaks = " \t\n,<>="

// comparisons are the comparisons pkg-config and pkgconf read between a
// module and its version. They also read !=, but ! is no byte textLiteral
// lets through, so a list holding it never reaches here.
var comparisons = []string{"=", "<", ">", "<=", ">="}

// token is a run of a module list's text between blanks and commas; comma
// is whether a comma stands between it and the run before it.
type token struct {
	span
	comma bool
}

// module is one module of a module list: its name and, when the list
// names one, its comparison and version.
type module struct {
	name, op, version token
}

// modules are the values of a module list t: each module's name, with its
// comparison and version as the condition, or, for a spec that names a
// module, the version each of its comparisons names, with the comparison
// as the condition.
func (s spec) modules(sc *scanner, c call, t argText) ([]wire.Value, error) {
	mods, err := s.parseModules(t)
	if err != nil {
		return nil, err
	}
	text := func(k token) string { return string(t.text[k.lo:k.hi]) }
	var out []wire.Value
	for _, m := range mods {
		switch {
		case s.module == "":
			out = append(out, s.value(sc, c, text(m.name), t.at[m.name.lo], strings.TrimSpace(text(m.op)+" "+text(m.version)), false))
		case text(m.name) == s.module && m.op.hi > m.op.lo:
			out = append(out, s.value(sc, c, text(m.version), t.at[m.version.lo], text(m.op), false))
		}
	}
	return out, nil
}

// parseModules reads the module list t as pkg-config does: modules
// between blanks and commas, each a name, then maybe a comparison and a
// version after blanks. Anything else is refused, such as a comparison
// written against the name or the version, which pkg-config and pkgconf
// split differently.
func (s spec) parseModules(t argText) ([]module, error) {
	toks := moduleTokens(t.text)
	var out []module
	for i := 0; i < len(toks); i++ {
		k := toks[i]
		word := string(t.text[k.lo:k.hi])
		if !strings.ContainsAny(word, "<>=!") {
			out = append(out, module{name: k})
			continue
		}
		if !slices.Contains(comparisons, word) || !comparable(out, toks, t.text, i) {
			return nil, errorAt(t.at[k.lo], "the %s argument of %s holds %s where errata reads a module, or a comparison between blanks after a module and before its version, as in glib-2.0 >= 2.56", s.arg.name, s.macro, word)
		}
		out[len(out)-1].op, out[len(out)-1].version = k, toks[i+1]
		i++
	}
	return out, nil
}

// comparable reports whether the comparison toks[i] follows a module with
// no comparison yet, and a version follows it, with no comma between them.
func comparable(mods []module, toks []token, text []byte, i int) bool {
	if len(mods) == 0 || mods[len(mods)-1].op.hi > mods[len(mods)-1].op.lo || toks[i].comma || i+1 == len(toks) {
		return false
	}
	next := toks[i+1]
	return !next.comma && !bytes.ContainsAny(text[next.lo:next.hi], "<>=!")
}

// moduleTokens are the runs of text between blanks and commas.
func moduleTokens(text []byte) []token {
	var out []token
	comma := false
	for _, f := range runs(text, " \t\n,") {
		if len(out) > 0 {
			comma = strings.IndexByte(string(text[out[len(out)-1].hi:f.lo]), ',') >= 0
		}
		out = append(out, token{f, comma})
	}
	return out
}
