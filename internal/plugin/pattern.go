package plugin

import (
	"fmt"
	"path"
	"slices"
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
// maxDepth is the most directories a recursive pattern goes down below
// the directory its wire.Recursive stands in, a walk's
// (core.DefaultWalk.Depth). maxDirs is the most directories the walks of
// an entry's recursive patterns enter together, a walk's
// (core.DefaultWalk.Dirs), the bound on their time: a diamond of links
// makes a walk enter each directory once by every path to it, and so
// twice as often at each level, from a few dozen names.
var (
	maxMatches = core.MaxFiles
	maxListed  = core.DefaultWalk.Entries
	maxDepth   = core.DefaultWalk.Depth
	maxDirs    = core.DefaultWalk.Dirs
)

// pattern is one of a search's patterns as errata matches it: each of its
// names, with wire.FileToken written out as the name of the entry's file.
// text is the pattern with the token written out and each * as it is, the
// path checkPaths checks. deep is set for a pattern of protocol 8 that
// holds wire.Recursive: names then holds the names before it and, last,
// the name after it, or * when it is the last, and the last name matches
// a file at any depth below the directory the names before it lead to.
type pattern struct {
	names []name
	fold  bool
	deep  bool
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
		out = append(out, compile(p, file, search.Fold, s.plugin.desc.Protocol >= wire.Protocol8))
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
// as macOS keys it. With recursive, the pattern of a protocol that gives
// wire.Recursive its meaning, a name that is wire.Recursive makes the
// pattern deep and is left out of its names; when it is the last name, *
// stands in its place.
func compile(p, file string, fold, recursive bool) pattern {
	out := pattern{fold: fold, text: strings.ReplaceAll(p, wire.FileToken, file)}
	last := ""
	for n := range strings.SplitSeq(p, "/") {
		last = n
		if recursive && n == wire.Recursive {
			out.deep = true
			continue
		}
		parts := strings.Split(n, "*")
		for i, part := range parts {
			parts[i] = strings.ReplaceAll(part, wire.FileToken, file)
		}
		out.names = append(out.names, compileName(parts, fold))
	}
	if out.deep && last == wire.Recursive {
		out.names = append(out.names, compileName([]string{"", ""}, fold))
	}
	return out
}

// matchesPath reports whether rel, a path relative to a directory of the
// search, is one p matches there: each of its names by the name of p in
// its place, or for a deep pattern, its first names by the names before
// wire.Recursive and its last name by p's last, with any names between.
// The walk of a deep pattern sends a file it finds below when this holds
// (x.descend).
func (p pattern) matchesPath(rel string) bool {
	got := strings.Split(rel, "/")
	head := len(p.names) - 1
	if !p.deep && len(got) != len(p.names) || p.deep && len(got) < len(p.names) {
		return false
	}
	for i, n := range p.names[:head] {
		if !p.matches(n, got[i]) {
			return false
		}
	}
	return p.matches(p.names[head], got[len(got)-1])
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
// from is the directory of the search the pattern is matched in. A name
// that is not there, or is no directory where one would be, is passed
// over, as the tool passes over it; anything else errata cannot list or
// read refuses the entry (core.Reader.Matching). A dir that is there and
// is no directory is recorded: a pattern holds a * in its last name alone
// (wire.Search's check), so the tool opens a path through dir, and fails
// on it. A deep pattern's last name is matched at any depth below dir
// (descend).
func (x *extractor) matchIn(r *core.Reader, s *sending, from, dir string, p pattern, names []name) error {
	if p.deep && len(names) == 1 {
		return x.deepIn(r, s, from, dir, p)
	}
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
		if err := x.matched(r, s, from, path.Join(dir, n), p, names[1:]); err != nil {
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
func (x *extractor) matched(r *core.Reader, s *sending, from, at string, p pattern, rest []name) error {
	if err := x.checkMatch(at, p); err != nil {
		return err
	}
	if len(rest) > 0 {
		return x.matchIn(r, s, from, at, p, rest)
	}
	return x.sendMatch(r, s, found{at, at}, p)
}

// checkMatch refuses at, a path p matched, that an entry's file could not
// be (checkListed).
func (x *extractor) checkMatch(at string, p pattern) error {
	if err := checkListed(x.s.plugin.pin.Name, at); err != nil {
		return fmt.Errorf("plugin %s searches for %s, which matches a path errata does not read: %w", x.s.plugin.exe.label, p.text, err)
	}
	return nil
}

// checkListed refuses at, a path a listing gave, that an entry's file
// could not be (core.CheckSource), or that is no UTF-8. A request carries
// paths as JSON strings, which write each byte that is no UTF-8 as U+FFFD,
// so the plugin would be sent a path that is not the file's, and two files
// a\xfe.yml and a\xff.yml under one name.
func checkListed(kind, at string) error {
	if !utf8.ValidString(at) {
		return fmt.Errorf("%s: file %s is no UTF-8, and a request's JSON would carry another name in its place; rename the file", kind, core.Quote(at))
	}
	_, err := core.CheckSource(kind, at, 0)
	return err
}

// checkDir refuses at, a directory a deep walk would go down into, whose
// path no file below it could have (checkListed), naming it a directory.
func checkDir(kind, at string) error {
	if !utf8.ValidString(at) {
		return fmt.Errorf("%s: directory %s is no UTF-8; rename the directory", kind, core.Quote(at))
	}
	return core.CheckDir(kind, at)
}

// found is a file a pattern matched: its path, which the request names,
// and the path errata reads it by, the same file with the links of the
// directories on the way resolved (descend).
type found struct{ at, real string }

// sendMatch sends the file f, which p matched, counting it toward
// maxMatches, and refuses it when it leads nowhere.
func (x *extractor) sendMatch(r *core.Reader, s *sending, f found, p pattern) error {
	if s.matches++; s.matches > maxMatches {
		return x.tooManyMatches()
	}
	if err := x.addSearchedAs(r, s, f.at, f.real); err != nil || s.sent[f.at] {
		return err
	}
	return fmt.Errorf("%s: plugin %s searches for %s, which matches %s, a name that leads nowhere: a tool that lists the directory takes the name and cannot read it", x.s.plugin.pin.Name, x.s.plugin.exe.label, p.text, f.at)
}

// tooManyMatches is the refusal of an entry whose patterns match more
// than maxMatches files.
func (x *extractor) tooManyMatches() error {
	return fmt.Errorf("%s: plugin %s searches for patterns that match more than %d files", x.s.plugin.pin.Name, x.s.plugin.exe.label, maxMatches)
}

// deepIn sends each file below base, at any depth, whose path from the
// search's directory from p matches (pattern.matchesPath), sorted by the
// bytes of its path, so the request is the same whatever order the
// directories list their entries in. base that is not there, or is no
// directory, is passed over as matchIn passes over it. A base errata
// cannot resolve is listed by its own path, so the listing refuses it or
// passes over it.
func (x *extractor) deepIn(r *core.Reader, s *sending, from, base string, p pattern) error {
	w := r.Descend()
	defer w.Close()
	d := descent{r: r, w: w, s: s, p: p, from: from, chain: map[string]bool{}}
	real, err := r.Resolved(core.Source{File: base})
	if err != nil {
		real = base
	}
	if err := x.descend(&d, base, real, 0, r.Matching); err != nil {
		return err
	}
	slices.SortFunc(d.files, func(a, b found) int { return strings.Compare(a.at, b.at) })
	for _, f := range d.files {
		if err := x.sendMatch(r, s, f, p); err != nil {
			return err
		}
	}
	return nil
}

// descent is one walk of a deep pattern: the files it found so far and the
// directories, as their links resolve, from its base down to the one it
// lists, which a directory that leads back to one of them would loop
// through. w holds the directories on the way open (core.Descent).
type descent struct {
	r     *core.Reader
	w     *core.Descent
	s     *sending
	p     pattern
	from  string
	files []found
	chain map[string]bool
}

// lister lists a directory a deep walk stands in: Reader.Matching for its
// base, which may be any path, and Descent.Matching below it, for a
// directory Descent.Look found.
type lister func(dir string, match func(name string) bool, left *int) ([]string, error)

// descend lists dir, depth directories below the deep pattern's base, with
// list, and goes down into each directory it holds, links followed, and
// takes each other name whose path from the search's directory the
// pattern matches. real is dir as its links resolve: the walk lists it and
// looks at each of its names from it, through the directories the descent
// holds open (core.Descent), so a look costs the name's own route and
// grows with the resolved path's bytes alone, about 0.55 us a directory
// for each directory of depth on the slower build node. A look from the
// root costs a lookup for each directory on the way: by dir's path a
// directory of a diamond of links 16 deep cost 1.4 ms, and by real one at
// a resolved depth of 128 cost 28 ms on the small node and 90 ms on the
// slower build node (TestADeepPatternsWalkIsBoundedInTime). It refuses a
// directory more than maxDepth below the base, more than
// maxDirs directories entered by the entry's walks together, one a link
// leads back up the chain to (a loop), more files than maxMatches leaves,
// and what a read refuses: a link out of the repository, a listing a
// sparse checkout leaves short. A name that leads nowhere is taken as a
// file, so sendMatch refuses it when the pattern matches it.
func (x *extractor) descend(d *descent, dir, real string, depth int, list lister) error {
	if depth > maxDepth {
		return fmt.Errorf("%s: plugin %s searches for %s, and %s is nested more than %d directories below where it starts, the limit of a walk", x.s.plugin.pin.Name, x.s.plugin.exe.label, d.p.text, dir, maxDepth)
	}
	if d.s.entered++; d.s.entered > maxDirs {
		return fmt.Errorf("%s: plugin %s searches for patterns whose walks enter more than %d directories, the limit of a walk; the walk stopped at %s", x.s.plugin.pin.Name, x.s.plugin.exe.label, maxDirs, dir)
	}
	if d.chain[real] {
		return fmt.Errorf("%s: plugin %s searches for %s, and %s leads back to %s, a directory it is below: a symlink loop, which errata does not walk", x.s.plugin.pin.Name, x.s.plugin.exe.label, d.p.text, dir, real)
	}
	names, err := list(real, func(string) bool { return true }, &d.s.listed)
	switch {
	case notThere(err):
		if noDir(d.r, real) {
			d.s.notDir(dir)
		}
		return nil
	case err != nil:
		return x.readError(err)
	}
	d.chain[real] = true
	defer delete(d.chain, real)
	for _, n := range names {
		if err := x.below(d, path.Join(dir, n), real, n, depth); err != nil {
			return err
		}
	}
	return nil
}

// below takes at, the name n descend listed in dir, looked at from real,
// dir with its links resolved: it goes down into a directory and takes any
// other name the pattern matches, to be read by its path in real. A
// directory whose path an entry's file could not be is refused, since no
// file below it could be sent, and a file only once the pattern matches
// it.
func (x *extractor) below(d *descent, at, real, n string, depth int) error {
	info, next, err := d.w.Look(real, n)
	switch {
	case err == nil && info.IsDir():
		return x.belowDir(d, at, next, depth)
	case err != nil && !notThere(err):
		return x.readError(err)
	case !d.p.matchesPath(relTo(d.from, at)):
		return nil
	}
	if err := x.checkMatch(at, d.p); err != nil {
		return err
	}
	if d.s.matches+len(d.files) >= maxMatches {
		return fmt.Errorf("%w; the walk stopped at %s", x.tooManyMatches(), at)
	}
	d.files = append(d.files, found{at, path.Join(real, n)})
	return nil
}

// belowDir goes down into at, a directory below, which real is with its
// links resolved, once its path is one errata reads.
func (x *extractor) belowDir(d *descent, at, real string, depth int) error {
	if err := checkDir(x.s.plugin.pin.Name, at); err != nil {
		return fmt.Errorf("plugin %s searches for %s, and its walk goes down into a directory whose path errata does not read: %w", x.s.plugin.exe.label, d.p.text, err)
	}
	return x.descend(d, at, real, depth+1, d.w.Matching)
}

// relTo is at, a path below dir, relative to dir.
func relTo(dir, at string) string {
	if dir == "." {
		return at
	}
	return at[len(dir)+1:]
}
