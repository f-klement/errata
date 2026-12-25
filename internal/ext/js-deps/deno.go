package jsdeps

import (
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// denoJSON adds the range each entry of f's imports gives the package, f a
// deno.json or a deno.jsonc, which Deno reads alike, as JSONC. An entry
// npm:<name>@<range> or jsr:<name>@<range>, with a subpath after it or
// not, gives the range, with the registry as the condition so an npm and a
// JSR package of one name stay apart; one with no range is written "" and
// not literal, as Deno takes the latest version. An entry of the package's
// name that is a URL or a path names no range, and is its text, not
// literal. A range Deno refuses, such as >=1 <2, and a tag in a jsr:
// specifier, make the rule unknown (importRange). A deno.json that names
// an import map of its own, importMap, is refused: the imports are in a
// file the request does not hold.
func (r *reading) denoJSON(f wire.File) error {
	t, err := jsoncTree(f, r.limit)
	if err != nil {
		return err
	}
	if t.Shape != core.Mapping {
		return fail(f.Path, t, "the file is %s, and Deno reads a mapping of its settings", kindOf(t))
	}
	if m := t.Member("importMap"); m != nil {
		return fail(f.Path, m, "the file names an import map of its own in importMap, which the plugin does not read; move its imports into the imports of the file")
	}
	imports := t.Member("imports")
	if imports == nil || isNull(imports) {
		return nil
	}
	if imports.Shape != core.Mapping {
		return fail(f.Path, imports, "imports is %s, and Deno reads a mapping of each specifier to what it maps to", kindOf(imports))
	}
	for i, key := range imports.Keys {
		if err := r.denoImport(f.Path, key, imports.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// denoImport adds what the import key maps to, n, when it names the
// package. The text is read as a URL first, as Deno reads an import map's
// value (urlText).
func (r *reading) denoImport(file, key string, n *core.Node) error {
	v, ok := str(n)
	ours := key == r.s.name || key == r.s.name+"/"
	if !ok {
		if ours {
			return fail(file, n, "the import %s maps to %s, and Deno reads a string", core.Quote(key), kindOf(n))
		}
		return nil
	}
	registry, name, rng, ok := denoSpecifier(urlText(v))
	switch {
	case ok && name == r.s.name:
		return r.importRange(file, key, n, registry, rng)
	case !ok && ours:
		return r.add(found{file: file, line: n.Line, text: v, notLiteral: true, key: key})
	}
	return nil
}

// importRange adds rng, the range of the import key at n from registry,
// as Deno reads it (denoReq): a range is literal, and a tag, which names
// a version the registry moves, is not; so is no range, which takes the
// latest. A range Deno refuses, and a tag of JSR, which takes none, make
// the rule unknown.
func (r *reading) importRange(file, key string, n *core.Node, registry, rng string) error {
	kind := denoReq(rng)
	if rng == "" {
		kind = tagged
	}
	switch {
	case kind == refused:
		return fail(file, n, "the import %s gives the range %s, which Deno refuses: a specifier's range is a version, a ~ or ^ range of one, an x range such as 3.x, or a tag, and not npm's other ranges, such as >=1 <2", core.Quote(key), core.Quote(rng))
	case kind == tagged && registry == "jsr" && rng != "":
		return fail(file, n, "the import %s gives the tag %s, and Deno refuses a tag in a jsr: specifier", core.Quote(key), core.Quote(rng))
	}
	return r.add(found{file: file, line: n.Line, text: written(rng), notLiteral: kind == tagged, key: key, cond: registry})
}

// urlText is v as the URL parser Deno reads an import map's value with
// gives it: with every tab and line break taken out, and the C0 controls
// and blanks at either end trimmed. So "npm:zod@^3 " is ^3 to Deno, and a
// blank inside a range is kept, for denoReq to refuse.
func urlText(v string) string {
	v = strings.Map(func(c rune) rune {
		if c == '\t' || c == '\n' || c == '\r' {
			return -1
		}
		return c
	}, v)
	return strings.TrimFunc(v, func(c rune) bool { return c <= ' ' })
}

// The readings of a specifier's range, as Deno reads it (denoReq).
const (
	refused = iota // no range or tag; Deno refuses the specifier
	tagged         // a tag, such as latest
	ranged         // a range
)

// denoReq is how Deno reads rng, the range of an npm: or jsr: specifier,
// as deno_semver's parse_version_req_from_specifier does: a range is an
// optional ~ or ^ and a partial version (partial), and nothing may follow
// it; a text that does not start as a range is a tag when every byte of it
// is one a tag holds (tagByte). Deno 1.46.3 and 2.6.0 read each of the
// texts of TestDenoReadsARangeAsDenoDoes so. An empty range is the
// caller's: Deno 1 reads it as a tag and Deno 2 refuses it.
func denoReq(rng string) int {
	body := rng
	if strings.HasPrefix(rng, "~") || strings.HasPrefix(rng, "^") {
		body = rng[1:]
	}
	if rest, ok := partial(body); ok {
		if rest == "" {
			return ranged
		}
		return refused
	}
	for i := range len(rng) {
		if !tagByte(rng[i]) {
			return refused
		}
	}
	return tagged
}

// tagByte reports whether a tag may hold c: a letter or a digit of ASCII,
// -, _, . or ~, as npm's tags are those encodeURIComponent keeps. A
// letter of another script is no tag's: the URL parser percent encodes
// it before Deno reads the range.
func tagByte(c byte) bool {
	return alnum(c) || strings.IndexByte("-_.~", c) >= 0
}

// alnum reports whether c is a letter or a digit of ASCII.
func alnum(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z'
}

// partial is what follows the partial version at the start of s, false
// when s starts with none: one to three numbers or wildcards (xr) joined
// by dots, and after the third a prerelease and a build (qualifier). A
// dot that no number follows ends it, for the caller to refuse.
func partial(s string) (string, bool) {
	s, ok, over := xr(s)
	if !ok || over {
		return s, false
	}
	for range 2 {
		after, dot := strings.CutPrefix(s, ".")
		if !dot {
			return s, true
		}
		rest, ok, over := xr(after)
		if over {
			return s, false
		}
		if !ok {
			return s, true
		}
		s = rest
	}
	return qualifier(s), true
}

// xr is what follows the number or wildcard at the start of s, as
// deno_semver reads one: x, X or *, a 0, or a number of no leading 0.
// ok is false for none; over is true for a number past 64 bits, on which
// deno_semver fails the whole range, and so reads the text as a tag.
func xr(s string) (rest string, ok, over bool) {
	if s == "" {
		return s, false, false
	}
	if strings.IndexByte("xX*0", s[0]) >= 0 {
		return s[1:], true, false
	}
	end := 0
	for end < len(s) && '0' <= s[end] && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return s, false, false
	}
	if _, err := strconv.ParseUint(s[:end], 10, 64); err != nil {
		return s, false, true
	}
	return s[end:], true, false
}

// qualifier is what follows the prerelease, -<parts>, and the build,
// +<parts>, at the start of s, each optional (parts).
func qualifier(s string) string {
	for _, sign := range []string{"-", "+"} {
		if rest, ok := strings.CutPrefix(s, sign); ok {
			if rest, ok = parts(rest); ok {
				s = rest
			}
		}
	}
	return s
}

// parts is what follows the identifiers at the start of s, each a run of
// ASCII letters, digits and -, joined by dots; false when none starts it.
// A dot that no identifier follows is taken, as deno_semver takes it:
// 3.0.0-a. is a range, and 3.0.0-a..b is not.
func parts(s string) (string, bool) {
	rest := identifier(s)
	if rest == s {
		return s, false
	}
	for {
		after, dot := strings.CutPrefix(rest, ".")
		if !dot {
			return rest, true
		}
		if rest = identifier(after); rest == after {
			return after, true
		}
	}
}

// identifier is what follows the run of ASCII letters, digits and - at
// the start of s.
func identifier(s string) string {
	i := 0
	for i < len(s) && (alnum(s[i]) || s[i] == '-') {
		i++
	}
	return s[i:]
}

// denoSpecifier is the registry, the package and the range of a Deno
// specifier npm:<name>@<range>/<subpath> or jsr:<name>@<range>/<subpath>,
// as deno_semver's PackageReqReference reads it (packageReq). false for a
// text of another scheme, a URL or a path, and for one with no name.
func denoSpecifier(v string) (registry, name, rng string, ok bool) {
	registry, rest, ok := strings.Cut(v, ":")
	if !ok || registry != "npm" && registry != "jsr" {
		return "", "", "", false
	}
	name, rng, ok = packageReq(strings.TrimPrefix(rest, "/"))
	return registry, name, rng, ok
}

// packageReq is the package and the range of a specifier's text after its
// registry and an optional /: a scoped name holds one / itself, the range
// follows an @ and ends at the next /, which no range holds, and the range
// and the subpath may be left out. false for a text with no name.
func packageReq(rest string) (name, rng string, ok bool) {
	start := 0
	if strings.HasPrefix(rest, "@") {
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return "", "", false
		}
		start = slash + 1
	}
	end := start + strings.IndexAny(rest[start:]+"/", "@/")
	if end == start {
		return "", "", false
	}
	if end < len(rest) && rest[end] == '@' {
		rng, _, _ = strings.Cut(rest[end+1:], "/")
	}
	return rest[:end], rng, true
}

// denoLock adds the version each entry of f's specifiers gives the
// package, f a deno.lock, with the specifier as the key and the registry
// as the condition. Version 3 nests specifiers in packages and writes each
// version as a specifier, npm:zod@3.25.76; versions 4 and 5 hold them at
// the top and write the version alone, 3.25.76. Either may follow an npm
// version with the peers it was resolved with, _react@18.3.1, which are
// no part of it. A version the plugin does not know is refused, naming it.
func (r *reading) denoLock(f wire.File) error {
	t, err := jsonTree(f, r.limit)
	if err != nil {
		return err
	}
	if t.Shape != core.Mapping {
		return fail(f.Path, t, "the file is %s, and Deno reads a mapping", kindOf(t))
	}
	specifiers, v3, err := lockSpecifiers(f.Path, t)
	if err != nil || specifiers == nil {
		return err
	}
	if specifiers.Shape != core.Mapping {
		return fail(f.Path, specifiers, "specifiers is %s, and Deno reads a mapping of each specifier to its version", kindOf(specifiers))
	}
	for i, key := range specifiers.Keys {
		if err := r.lockEntry(f.Path, key, specifiers.Vals[i], v3); err != nil {
			return err
		}
	}
	return nil
}

// lockSpecifiers is the specifiers of t, a deno.lock, nil when it holds
// none, and whether t is of version 3; or the refusal of a version that is
// not 3, 4 or 5.
func lockSpecifiers(file string, t *core.Node) (*core.Node, bool, error) {
	v := t.Member("version")
	if v == nil {
		return nil, false, fail(file, t, "the file has no version; the plugin reads deno.lock versions 3, 4 and 5")
	}
	text, _ := str(v)
	switch text {
	case "3":
		return t.Member("packages", "specifiers"), true, nil
	case "4", "5":
		return t.Member("specifiers"), false, nil
	}
	return nil, false, fail(file, v, "the version is %s, a deno.lock version the plugin does not know; it reads versions 3, 4 and 5", shownItem(v))
}

// lockEntry adds the version n that the specifier key resolved to, when
// key names the package.
func (r *reading) lockEntry(file, key string, n *core.Node, v3 bool) error {
	registry, name, _, ok := denoSpecifier(key)
	if !ok || name != r.s.name {
		return nil
	}
	version, ok := str(n)
	if !ok {
		return fail(file, n, "the specifier %s resolves to %s, and Deno reads a string", core.Quote(key), kindOf(n))
	}
	if v3 {
		_, _, version, _ = denoSpecifier(version)
	}
	if registry == "npm" {
		version, _, _ = strings.Cut(version, "_")
	}
	return r.add(found{file: file, line: n.Line, text: written(version), notLiteral: version == "" || strings.ContainsAny(version, ":/"), key: key, cond: registry})
}
