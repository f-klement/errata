package plugin

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxMatches is the most files an entry's patterns may match, the bound
// on the files one files: key names (core.MaxFiles): each costs an open and
// a read, which max_bytes does not count for an empty file. maxListed is
// the most entries their listings may read, a walk's (core.Reader.Matching).
// A test lowers them to witness the bounds with a few files.
var (
	maxMatches = core.MaxFiles
	maxListed  = core.DefaultWalk.Entries
)

// pattern is one of a search's patterns as errata matches it: each of its
// names, with wire.FileToken written out as the name of the entry's file.
// text is the pattern with the token written out and each * as it is, the
// path checkPaths checks.
type pattern struct {
	names []name
	fold  bool
	text  string
}

// name is one name of a pattern split at its * into the literal parts
// around them. Under fold, parts are folded (foldCase), and keys are the
// parts as macOS keys a name (macKey): a file system that ignores case on
// macOS ignores normalisation too, so Äpp.csproj written in NFC opens a
// .user file whose name is in NFD, and Straße.csproj one named
// STRASSE.csproj.user. A name matches by either, so fold never takes less
// than no fold does: an a and a combining ring that a * splits are one
// character to macOS, and match only by parts.
type name struct {
	parts, keys []string
}

// patterns are search's patterns as errata matches them, the token written
// out as the name of the entry's file. A pattern that holds the token on an
// entry with no file does not load: the name it stands for is that file's.
func (s *Spec) patterns(search wire.Search) ([]pattern, error) {
	out := make([]pattern, 0, len(search.Patterns))
	file := path.Base(path.Clean(s.where.File))
	for _, p := range search.Patterns {
		if strings.Contains(p, wire.FileToken) && s.where.File == "" {
			return nil, fmt.Errorf("%s: plugin %s searches for %s, a name made from the entry's file, and %s", s.plugin.pin.Name, s.plugin.exe.label, p, s.noFile())
		}
		out = append(out, compile(p, file, search.Fold))
	}
	return out, nil
}

// noFile says why an entry with no file: holds no name for wire.FileToken,
// and what to write instead.
func (s *Spec) noFile() string {
	if s.where.Files != nil {
		return "the entry names no single file (a files: entry names many); write one entry with file: per file"
	}
	return "the entry names no file:; write file: for the file the tool reads"
}

// compile is p as a pattern: each name split at its *, wire.FileToken
// written out as file in each part, after the split, so a * in file is
// a byte of the name, and each part folded when fold is set, as it is and
// as macOS keys it.
func compile(p, file string, fold bool) pattern {
	out := pattern{fold: fold, text: strings.ReplaceAll(p, wire.FileToken, file)}
	for n := range strings.SplitSeq(p, "/") {
		parts := strings.Split(n, "*")
		for i, part := range parts {
			parts[i] = strings.ReplaceAll(part, wire.FileToken, file)
		}
		out.names = append(out.names, compileName(parts, fold))
	}
	return out
}

// compileName is the name of the literal parts, folded under fold.
func compileName(parts []string, fold bool) name {
	if !fold {
		return name{parts: parts}
	}
	out := name{parts: make([]string, len(parts)), keys: make([]string, len(parts))}
	for i, part := range parts {
		out.parts[i] = foldCase(part)
		out.keys[i] = macKey(part)
	}
	return out
}

// matches reports whether s, the name of an entry of a directory, matches
// n, one name of the pattern. Under fold s matches when it does folded, or
// keyed as macOS keys it (name).
func (p pattern) matches(n name, s string) bool {
	if !p.fold {
		return wild(n.parts, s)
	}
	return wild(n.parts, foldCase(s)) || wild(n.keys, macKey(s))
}

// macKey is s as the file systems of macOS that ignore case compare it:
// HFS+'s ignored code points dropped (hfsIgnored), then Unicode's NFD,
// then the letters HFS+ folds where Unicode does not (hfsRune), then full
// case folding, which is APFS's key (Apple's APFS reference, "Filesystem
// Objects", whose fold the linux-apfs-rw driver's apfs_cf table spells
// out: ß folds to ss). x/text's full fold is not one rune per orbit
// (Cherokee ꭰ folds to Ꭰ and Ꭰ to ꭰ, where APFS folds both to Ꭰ), so
// foldCase runs over it last. A name that is no UTF-8 keys as foldCase
// does: neither file system stores one, and NFD and the fold would write
// each bad byte as U+FFFD, so two different bad bytes would match.
func macKey(s string) string {
	if !utf8.ValidString(s) {
		return foldCase(s)
	}
	d := norm.NFD.String(strings.Map(hfsIgnored, s))
	return foldCase(cases.Fold().String(strings.Map(hfsRune, d)))
}

// hfsIgnored drops (-1 to strings.Map) the 16 code points HFS+'s case
// folding table, gLowerCaseTable, folds to zero (Apple's TN1150, "Unicode
// Subtleties"). Any other rune is as it is.
func hfsIgnored(r rune) rune {
	if r >= 0x200C && r <= 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x206A && r <= 0x206F || r == 0xFEFF {
		return -1
	}
	return r
}

// hfsRune is r, a rune of a name in NFD, as HFS+ takes it where Unicode's
// folding does not (TN1150's gLowerCaseTable and decomposition table).
// Georgian Asomtavruli U+10A0 to U+10C5 folds to Mkhedruli U+10D0 to
// U+10F5 there, and APFS folds it to Nuskhuri U+2D00 to U+2D25, so
// Nuskhuri goes to Mkhedruli too and the three forms share one key. HFS+
// decomposes eight Cyrillic letters to Latin ones (Unicode 1.1's
// mappings): Ӕ ӕ to Æ æ, Ә ә to Ə ə, Ӡ ӡ to Ʒ ʒ, Ө ө to Ɵ ɵ. The four with
// a diaeresis, Ӛ ӛ Ӫ ӫ, are Ә ә Ө ө and U+0308 in NFD, so they follow.
// Any other rune is as it is.
func hfsRune(r rune) rune {
	switch {
	case r >= 0x10A0 && r <= 0x10C5:
		return r - 0x10A0 + 0x10D0
	case r >= 0x2D00 && r <= 0x2D25:
		return r - 0x2D00 + 0x10D0
	}
	if l, ok := hfsLatin[r]; ok {
		return l
	}
	return r
}

// hfsLatin is each Cyrillic letter HFS+ decomposes to a Latin one, and
// that letter (hfsRune).
var hfsLatin = map[rune]rune{
	'\u04d4': '\u00c6', '\u04d5': '\u00e6', // Ӕ ӕ, Æ æ
	'\u04d8': '\u018f', '\u04d9': '\u0259', // Ә ә, Ə ə
	'\u04e0': '\u01b7', '\u04e1': '\u0292', // Ӡ ӡ, Ʒ ʒ
	'\u04e8': '\u019f', '\u04e9': '\u0275', // Ө ө, Ɵ ɵ
}

// wild reports whether name matches parts: the first part at its start,
// the last at its end, and the parts between in order, each * taking any
// run of bytes. The leftmost place of each middle part is the one to take,
// since a later place leaves less room for the rest.
func wild(parts []string, name string) bool {
	if len(parts) == 1 {
		return name == parts[0]
	}
	rest, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}
	last := len(parts) - 1
	for _, part := range parts[1:last] {
		i := strings.Index(rest, part)
		if i < 0 {
			return false
		}
		rest = rest[i+len(part):]
	}
	return strings.HasSuffix(rest, parts[last])
}

// foldCase is s with each rune written as the least rune of its case
// orbit (unicode.SimpleFold), so two names fold to one string when, and
// only when, strings.EqualFold takes them as equal rune for rune. A byte
// that is no UTF-8 stays as it is.
func foldCase(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			b.WriteByte(s[i])
		} else {
			b.WriteRune(leastFold(r))
		}
		i += n
	}
	return b.String()
}

// leastFold is the least rune of r's case orbit, r among them.
func leastFold(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// matchIn sends each file in the directory dir that names, the names of
// p left to match, leads to: a name the first of them matches is a file
// to send when it is the last, and else a directory to match the rest in.
// A name that is not there, or is no directory where one would be, is
// passed over, as the tool passes over it; anything else errata cannot
// list or read refuses the entry (core.Reader.Matching). A dir that is
// there and is no directory is recorded: a pattern holds a * in its last
// name alone (wire.Search's check), so the tool opens a path through dir,
// and fails on it.
func (x *extractor) matchIn(r *core.Reader, s *sending, dir string, p pattern, names []name) error {
	found, err := r.Matching(dir, func(n string) bool { return p.matches(names[0], n) }, &s.listed)
	switch {
	case notThere(err):
		if noDir(r, dir) {
			s.notDir(dir)
		}
		return nil
	case err != nil:
		return x.readError(err)
	}
	for _, n := range found {
		if err := x.matched(r, s, path.Join(dir, n), p, names[1:]); err != nil {
			return err
		}
	}
	return nil
}

// matched sends the file at, which a name of p matched, or matches rest,
// the names of p left, in it. A path an entry's file could not be, such as
// one with a control character, refuses the entry, as a glob that matches
// one is refused, and so do more than maxMatches files that patterns
// match. So does a file the listing holds that leads nowhere, a dangling
// link: MSBuild fails on one a wildcard import matches (MSB4024).
func (x *extractor) matched(r *core.Reader, s *sending, at string, p pattern, rest []name) error {
	if _, err := core.CheckSource(x.s.plugin.pin.Name, at, 0); err != nil {
		return fmt.Errorf("plugin %s searches for %s, which matches a path errata does not read: %w", x.s.plugin.exe.label, p.text, err)
	}
	if len(rest) > 0 {
		return x.matchIn(r, s, at, p, rest)
	}
	if s.matches++; s.matches > maxMatches {
		return fmt.Errorf("%s: plugin %s searches for patterns that match more than %d files", x.s.plugin.pin.Name, x.s.plugin.exe.label, maxMatches)
	}
	if err := x.addSearched(r, s, at); err != nil || s.sent[at] {
		return err
	}
	return fmt.Errorf("%s: plugin %s searches for %s, which matches %s, a name that leads nowhere: a tool that lists the directory takes the name and cannot read it", x.s.plugin.pin.Name, x.s.plugin.exe.label, p.text, at)
}
