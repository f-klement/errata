package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// maxGlobMatches is the most paths a glob may match. A glob past it is an
// error, never a list cut at the bound, since a rule over the matches
// could pass on those left out.
const maxGlobMatches = 256

// The modes of globScript: paths lists the matches, and contents reads
// each one besides.
const (
	globPaths    = "paths"
	globContents = "contents"
)

// globListing is the reply path of a glob's list of matches, with a /
// before it as Spec's path keeps it: no file on the host holds the JSON.
const globListing = "glob/paths.json"

// globModule is glob: an absolute pattern whose matches the read lists in
// a JSON document, or with contents reads, each as a file.
var globModule = module{
	key: "glob", takes: "an absolute pattern",
	set:       func(s Spec) bool { return s.Glob != "" },
	modifiers: []modifier{{"contents", func(s Spec) bool { return s.Contents }, "reads each file a glob matches"}},
	parse:     parseNothing,
	path:      func(s Spec) (string, error) { return s.Glob, checkGlob(s.Glob) },
	kind:      always(kindGlob),
	tool:      noTool,
	sudo:      sudoNever,
	document:  globDocument,
	exists:    globExists,
}

// globDocument is the document of a glob without contents, its list of
// matches; a glob with contents replies each match's file.
func globDocument(s Spec) document {
	if s.Contents {
		return document{}
	}
	return document{"glob " + s.Glob, "'paths[*]'"}
}

// globExists refuses exists over a glob with contents, which reads each
// match's bytes, so a match the ssh user may not read would skip the rule
// that the glob without contents says true of.
func globExists(s Spec) error {
	if s.Contents {
		return fmt.Errorf("exists asks whether glob %s matches anything, which the glob asks without contents; leave contents out, since a read of each match's bytes skips the rule when the ssh user may not read one", s.Glob)
	}
	return nil
}

// globName is a name of a glob's pattern: the characters of pathName, *,
// ? and bracket expressions of them, [a-z] among them, with no negation,
// since ! would reach a csh's history in the quoted word, and no nested
// [, since [[:alpha:]] differs between shells and Go's path.Match.
var globName = regexp.MustCompile(`^(?:[A-Za-z0-9._+,:@*?-]|\[[A-Za-z0-9._+,:@-]+\])+$`)

// checkGlob refuses p, a glob, unless it is an absolute pattern written
// clean, whose first name holds no wildcard, so no glob walks / itself,
// and whose names are globName's, at least one with a wildcard: a pattern
// with none names one path, which file or stat reads. path.Match must
// take it too, since the plugin holds each match the host gives to it.
func checkGlob(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("glob %q is not an absolute pattern", p)
	case strings.Contains(p, ".."):
		return fmt.Errorf("glob %q holds .., which the plugin does not follow", p)
	case strings.ContainsAny(p, "\n\r"):
		return fmt.Errorf("glob %q holds a line break", p)
	case p == "/" || path.Clean(p) != p:
		return fmt.Errorf("glob %q is not a pattern written clean, with no empty name, no . and no / at the end", p)
	case !strings.ContainsAny(p, "*?["):
		return fmt.Errorf("glob %q holds no *, ? or [...]; name one path with file or stat", p)
	}
	return checkGlobNames(p)
}

// checkGlobNames is checkGlob's check of the names of p, a pattern
// written clean and absolute.
func checkGlobNames(p string) error {
	names := strings.Split(p[1:], "/")
	if strings.ContainsAny(names[0], "*?[") {
		return fmt.Errorf("glob %q has a wildcard in its first name; start it with a directory named in full, such as /sys", p)
	}
	for _, name := range names {
		if !globName.MatchString(name) {
			return fmt.Errorf("glob %q holds a character a shell reads as syntax, or a space; a name takes letters, digits, the characters ._+,:@-, * and ?, and [...] of those", p)
		}
	}
	if _, err := path.Match(p, ""); err != nil {
		return fmt.Errorf("glob %q is no pattern: %w", p, err)
	}
	return nil
}

// globMode is the mode globScript runs in for s.
func (s Spec) globMode() string {
	if s.Contents {
		return globContents
	}
	return globPaths
}

// globScript is the program the plugin runs on a host for a glob, by sh,
// with the mode as $1, the pattern as $2 and maxGlobMatches as $3. It
// walks the pattern one name at a time from /, holding the directories
// the names so far match as its arguments. sh's own expansion of the
// whole pattern skips a directory it cannot list or search without a
// word, which would read as fewer matches; the walk says so instead.
//
// For a name with a wildcard it enters each directory with cd, writing
// dirdenied with the directory where the ssh user may not search it, or
// may not read it once in, and asks ls to list it, so a listing that
// fails past the permission check, which sh would also skip, ends the
// script with status 1, an error. There it expands the name as an
// unquoted word, the one place the plugin lets the shell read a word of
// the config: an expansion's result is split into fields and matched as
// a pattern, and never read as code, so $(...) or a quote in it would
// stay text, though checkGlob lets none through. For a name written in
// full it needs only to search the directory. A directory that is gone
// when the script comes to it writes vanished, as does a name the
// expansion gave that is gone when the script tests it. sh leaves a name
// that matches nothing as it is, so a word that is not there, or that is
// the name itself and that the name does not match, such as a file named
// [a] beside the name [a], is no match.
//
// A match of a name before the last is followed when it is a directory
// and passed over when it is something else. A link that leads nowhere is
// walked (walk): one that dangles is passed over, and for one that loops,
// that readlink cannot follow or that leads through a directory the ssh
// user may not search, the script writes the walk's word, loop,
// noreadlink or nosearch, with the link. A match of the last name is a
// match whatever it is, a link that dangles included, as the directory
// lists it.
//
// It writes the mark glob; for each match the mark path and the path;
// with contents, the mark data and the file's bytes, or notfile or denied
// for a match that is no regular file or that the ssh user may not read;
// and the mark end. Past $3 matches it writes toomany and stops. A path
// and a file's bytes are written by od as hex, so a name or a file that
// holds a line break or a mark cannot pass for one of the script's; so
// is the path after dirdenied, vanished, loop, noreadlink and nosearch,
// which end the answer. An od that fails ends the script with status 1,
// an error. Like script it holds no single quote, no backslash and no !
// but in !=, which csh reads as no history.
const globScript = `m=$1; g=$2; b=$3; n=0; ` +
	`say() { echo errata-baremetal:$1; exit 0; }; ` +
	`stop() { echo errata-baremetal:$1; printf %s "$2" | od -An -tx1 -v || exit 1; exit 0; }; ` +
	`gone() { [ -d "$1" ] || stop vanished "$1"; stop dirdenied "$1"; }; ` +
	`nosearch() { say nosearch; }; wk() { ` + walk + `; }; ` +
	`echo errata-baremetal:glob; set -- /; r=${g#/}; ` +
	`while [ $# -gt 0 ]; do ` +
	`c=${r%%/*}; l=; case $r in */*) r=${r#*/};; *) l=1;; esac; ` +
	`w=; case $c in *"*"*|*"?"*|*"["*) w=1;; esac; ` +
	`k=$#; while [ $k -gt 0 ]; do d=$1; shift; k=$((k-1)); ` +
	`if [ -n "$w" ]; then cd -- "$d" 2>/dev/null || gone "$d"; [ -r . ] || stop dirdenied "$d"; ls -a . >/dev/null || exit 1; ` +
	`else [ -x "$d" ] || gone "$d"; fi; ` +
	`for q in $c; do p=${d%/}/$q; ` +
	`if [ -e "$p" ] || [ -L "$p" ]; then ` +
	`if [ -n "$w" ] && [ "$q" = "$c" ]; then case $q in $c) ;; *) continue;; esac; fi; ` +
	`else [ -n "$w" ] && [ "$q" != "$c" ] && stop vanished "$p"; continue; fi; ` +
	`if [ -z "$l" ]; then ` +
	`if [ -d "$p" ]; then set -- "$@" "$p"; elif [ -e "$p" ]; then :; else ` +
	`v=$(f=$p; wk); case $v in *:missing) ;; *) stop ${v#*:} "$p";; esac; fi; continue; fi; ` +
	`n=$((n+1)); [ $n -gt $b ] && say toomany; ` +
	`echo errata-baremetal:path; printf %s "$p" | od -An -tx1 -v || exit 1; ` +
	`[ "$m" = contents ] || continue; [ -f "$p" ] || say notfile; [ -r "$p" ] || say denied; ` +
	`echo errata-baremetal:data; od -An -tx1 -v < "$p" || exit 1; done; done; ` +
	`[ -n "$l" ] && break; done; ` +
	`say end`

// globCommand is the command ssh sends the host for the glob pattern in
// mode: sh running globScript with mode, pattern and maxGlobMatches as
// its arguments, every word quoted.
func globCommand(mode, pattern string) string {
	return strings.Join([]string{"sh", "-c", quote(globScript), "sh", quote(mode), quote(pattern), quote(strconv.Itoa(maxGlobMatches))}, " ")
}

// pathMax is the longest path Linux takes, PATH_MAX, which bounds the
// path globScript writes after a mark that ends its walk.
const pathMax = 4096

// globBound is the bound on what globScript may write for a reply of at
// most maxBytes: od writes a byte as three characters, and at most one
// line break for each, so four for each byte of the paths and the files;
// the marks of maxGlobMatches matches and of the script's start and end;
// and a path after a mark that ends the walk, which is no match's.
func globBound(maxBytes int64) int64 {
	return 4*(maxBytes+pathMax) + int64(maxGlobMatches+2)*int64(len(mark+"toomany\n"+mark+"notfile\n"))
}

// match is one match of a glob as the script wrote it: its path, and with
// contents the file's bytes, which read says came.
type match struct {
	path []byte
	data []byte
	read bool
}

// globAnswer is the reply of a glob that exited 0: no file when it matched
// nothing, which exists reads as false and any other reader as unknown;
// with contents each match's file under its path; else the list of the
// paths under globListing; or a gap or an error.
func (r run) globAnswer(maxBytes int64) ([]wire.File, string, error) {
	g := globReader{r: r, cur: -1}
	gap, err := g.readAll()
	if err != nil || gap != "" {
		return nil, gap, err
	}
	paths, err := g.check()
	switch {
	case err != nil:
		return nil, "", err
	case len(paths) == 0:
		return []wire.File{}, "", nil
	case r.spec.Contents:
		return r.globFiles(g.ms, maxBytes)
	}
	doc, err := json.Marshal(struct {
		Paths []string `json:"paths"`
	}{paths})
	if err != nil {
		return nil, "", err
	}
	return r.within([]wire.File{{Path: replyPath(globListing), Data: doc}}, maxBytes)
}

// globFiles are the files of ms, each under its path, in the order of
// their paths.
func (r run) globFiles(ms []match, maxBytes int64) ([]wire.File, string, error) {
	files := make([]wire.File, len(ms))
	for i, m := range ms {
		files[i] = wire.File{Path: replyPath(string(m.path)), Data: m.data}
	}
	slices.SortFunc(files, func(a, b wire.File) int { return strings.Compare(a.Path, b.Path) })
	return r.within(files, maxBytes)
}

// within is files, or the error of a reply whose paths and bytes together
// come to more than maxBytes.
func (r run) within(files []wire.File, maxBytes int64) ([]wire.File, string, error) {
	var total int64
	for _, f := range files {
		total += int64(len(f.Path) + len(f.Data))
	}
	if total > maxBytes {
		return nil, "", r.pastMaxBytes(maxBytes)
	}
	return files, "", nil
}

// globReader reads globScript's answer line by line: ms the matches so
// far, cur the one whose od lines come, -1 before the first, inData
// whether they are its file's bytes, end whether the mark end came, and
// halt the word of a mark that names a path and ends the walk, such as
// dirdenied, with at the path that comes after it.
type globReader struct {
	r      run
	ms     []match
	cur    int
	inData bool
	end    bool
	halt   string
	at     []byte
}

// haltWords are the words of globScript's marks that end its walk at a
// path that comes after them (globReader.halted).
var haltWords = []string{"dirdenied", "nosearch", "vanished", "loop", "noreadlink"}

// readAll reads every line of the answer, or returns the gap or the error
// of the first that ends it. An answer with no end mark was cut short.
func (g *globReader) readAll() (string, error) {
	lines, err := tableLines(g.r.out, "the answer of "+g.r.spec.subject()+" on "+g.r.spec.Host)
	if err != nil {
		return "", err
	}
	if len(lines) == 0 || lines[0] != mark+"glob" {
		return "", g.r.unmarked()
	}
	for _, line := range lines[1:] {
		if gap, err := g.line(line); err != nil || gap != "" {
			return gap, err
		}
	}
	if g.halt != "" {
		return g.halted()
	}
	if !g.end {
		return "", fmt.Errorf("the answer of %s on %s has no end mark, so it was cut short", g.r.spec.subject(), g.r.spec.Host)
	}
	return "", nil
}

// line reads one line of the answer after its first.
func (g *globReader) line(line string) (string, error) {
	word, isMark := strings.CutPrefix(line, mark)
	if g.halt != "" {
		return "", g.haltLine(line, isMark)
	}
	switch {
	case g.end:
		return "", g.r.unmarked()
	case !isMark:
		return "", g.hex(line)
	case slices.Contains(haltWords, word):
		g.halt = word
		return "", nil
	case word == "path":
		g.ms = append(g.ms, match{})
		g.cur, g.inData = len(g.ms)-1, false
		return "", nil
	case word == "data" && g.dataDue():
		g.ms[g.cur].read, g.inData = true, true
		return "", nil
	case word == "end":
		g.end = true
		return "", nil
	}
	return g.refusal(word)
}

// dataDue reports whether a file's bytes may come now: a match's path
// came, and no data mark since.
func (g *globReader) dataDue() bool {
	return g.cur >= 0 && !g.ms[g.cur].read
}

// refusal is the reply of the script's mark word that ends a glob: toomany,
// an error, and for the match whose path came last, notfile, an error,
// and denied, a gap. Any other word is no mark of the script's.
func (g *globReader) refusal(word string) (string, error) {
	r := g.r
	switch {
	case word == "toomany":
		return "", fmt.Errorf("%s on %s matches more than %d paths, which the plugin does not read; name a narrower pattern", r.spec.subject(), r.spec.Host, maxGlobMatches)
	case g.cur < 0:
	case word == "notfile":
		return "", fmt.Errorf("%s on %s matches %q, which is not a regular file, so contents cannot read it", r.spec.subject(), r.spec.Host, g.ms[g.cur].path)
	case word == "denied":
		return fmt.Sprintf("the ssh user on %s may not read %q, which %s matches", r.spec.Host, g.ms[g.cur].path, r.spec.subject()), nil
	}
	return "", r.unmarked()
}

// haltLine reads a line after a mark that ends the walk: od's bytes of
// the path, and no mark, since the script writes none after it.
func (g *globReader) haltLine(line string, isMark bool) error {
	if isMark {
		return g.r.unmarked()
	}
	return g.hex(line)
}

// halted is the reply of an answer that a halt mark ended: a gap for a
// directory the ssh user may not list or search, or for a link that leads
// through one he may not search, and an error for a match that vanished
// while the script read it, and for a link that loops or that readlink
// cannot follow. Each names the path that came after the mark, which must
// be an absolute path.
func (g *globReader) halted() (string, error) {
	r, at := g.r, string(g.at)
	if !strings.HasPrefix(at, "/") || strings.ToValidUTF8(at, "") != at {
		return "", r.unmarked()
	}
	switch g.halt {
	case "dirdenied":
		return fmt.Sprintf("the ssh user on %s may not list or search %q, so %s cannot tell what it matches there", r.spec.Host, at, r.spec.subject()), nil
	case "nosearch":
		return fmt.Sprintf("the ssh user on %s may not search a directory on the way to %q, which %s reaches", r.spec.Host, at, r.spec.subject()), nil
	case "vanished":
		return "", fmt.Errorf("%q on %s vanished while %s read it", at, r.spec.Host, r.spec.subject())
	case "loop":
		return "", fmt.Errorf("%q on %s, which %s reaches, leads through more than 40 links, a loop of links", at, r.spec.Host, r.spec.subject())
	}
	return "", fmt.Errorf("%q on %s, which %s reaches, leads through a link the host's readlink cannot follow", at, r.spec.Host, r.spec.subject())
}

// hex adds the bytes od wrote on line to the path or the file of the
// current match, or to the path after a halt mark.
func (g *globReader) hex(line string) error {
	if g.cur < 0 && g.halt == "" {
		return g.r.unmarked()
	}
	b, err := odBytes(line)
	if err != nil {
		return fmt.Errorf("the answer of %s on %s %w", g.r.spec.subject(), g.r.spec.Host, err)
	}
	if g.halt != "" {
		g.at = append(g.at, b...)
		return nil
	}
	m := &g.ms[g.cur]
	if g.inData {
		m.data = append(m.data, b...)
	} else {
		m.path = append(m.path, b...)
	}
	return nil
}

// odBytes are the bytes of line, a line od -An -tx1 writes: one or more
// bytes, each two hex digits after a space. Its error completes "the
// answer of ...".
func odBytes(line string) ([]byte, error) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil, errors.New("has an empty line where od's bytes are due")
	}
	out := make([]byte, len(fields))
	for i, f := range fields {
		b, err := strconv.ParseUint(f, 16, 8)
		if len(f) != 2 || err != nil {
			return nil, fmt.Errorf("has the line %q, which is not od's bytes in hex", line)
		}
		out[i] = byte(b)
	}
	return out, nil
}

// check refuses the matches the script wrote unless each is a path the
// pattern matches, once, that a reply may name, at most maxGlobMatches of
// them, each read exactly when the glob asks for contents; and returns
// their paths in order. A path that is not the pattern's was not written
// by the glob, and is never replied.
func (g *globReader) check() ([]string, error) {
	r := g.r
	if len(g.ms) > maxGlobMatches {
		return nil, fmt.Errorf("%s on %s matches more than %d paths, which the plugin does not read; name a narrower pattern", r.spec.subject(), r.spec.Host, maxGlobMatches)
	}
	paths := make([]string, len(g.ms))
	for i, m := range g.ms {
		if err := r.checkMatch(m); err != nil {
			return nil, err
		}
		paths[i] = string(m.path)
	}
	slices.Sort(paths)
	for i := 1; i < len(paths); i++ {
		if paths[i] == paths[i-1] {
			return nil, fmt.Errorf("%s on %s matches %q twice", r.spec.subject(), r.spec.Host, paths[i])
		}
	}
	return paths, nil
}

// checkMatch refuses m unless its path is UTF-8, absolute, one a reply may
// name, and matched by the glob, and it was read exactly when the glob asks
// for contents.
func (r run) checkMatch(m match) error {
	p := string(m.path)
	ok, _ := path.Match(r.spec.Glob, p)
	switch {
	case strings.ToValidUTF8(p, "") != p || !strings.HasPrefix(p, "/") || wire.CheckPath(replyPath(p)) != nil:
		return fmt.Errorf("%s on %s matches %q, which is no path a reply may name: not UTF-8, not absolute, or holding a control character", r.spec.subject(), r.spec.Host, p)
	case !ok:
		return fmt.Errorf("%s on %s answered with %q, which the pattern does not match", r.spec.subject(), r.spec.Host, p)
	case m.read != r.spec.Contents:
		return fmt.Errorf("%s on %s answered %q with its file's bytes where the glob asks for none, or without them where it asks for contents", r.spec.subject(), r.spec.Host, p)
	}
	return nil
}
