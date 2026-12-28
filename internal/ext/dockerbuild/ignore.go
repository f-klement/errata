package dockerbuild

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/moby/patternmatcher"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/dockerfile"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// pattern is one pattern of a .dockerignore as BuildKit reads it, with the
// line it stands on as errata counts lines.
type pattern struct {
	text string
	line int
}

// patternsOf is the patterns of a .dockerignore, as the ignorefile package
// BuildKit's client reads it with (moby/patternmatcher/ignorefile.ReadAll)
// reads them: each line at \n, the first without a UTF-8 byte order mark;
// a line that starts with # skipped; then each trimmed of blanks, an empty
// one skipped, and the rest after a leading ! cleaned as a path, without
// a leading /. A line longer than the scanner holds is refused, as
// ReadAll refuses it. Cleaning is path.Clean's, as filepath.Clean cleans a
// path where docker build runs on Linux or macOS.
func patternsOf(data []byte) ([]pattern, error) {
	starts := lineend.Starts(data)
	var out []pattern
	sc := bufio.NewScanner(bytes.NewReader(data))
	pos, start := 0, 0
	sc.Split(func(d []byte, atEOF bool) (int, []byte, error) {
		adv, tok, err := bufio.ScanLines(d, atEOF)
		if tok != nil {
			start = pos
		}
		pos += adv
		return adv, tok, err
	})
	for n := 0; sc.Scan(); n++ {
		raw := sc.Bytes()
		if n == 0 {
			raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		}
		text := string(raw)
		if strings.HasPrefix(text, "#") {
			continue
		}
		if text = cleanPattern(strings.TrimSpace(text)); text != "" {
			out = append(out, pattern{text: text, line: lineAt(starts, start)})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", lineAt(starts, pos), err)
	}
	return out, nil
}

// cleanPattern is p as ReadAll keeps it: after a leading !, which it keeps,
// cleaned, with no leading / but a lone one.
func cleanPattern(p string) string {
	if p == "" {
		return ""
	}
	invert := p[0] == '!'
	if invert {
		p = strings.TrimSpace(p[1:])
	}
	if p != "" {
		p = path.Clean(p)
		if len(p) > 1 && p[0] == '/' {
			p = p[1:]
		}
	}
	if invert {
		p = "!" + p
	}
	return p
}

// lineAt is the line, as errata counts lines, that holds byte off.
func lineAt(starts []int, off int) int {
	n := 0
	for n < len(starts) && starts[n] <= off {
		n++
	}
	return max(n, 1)
}

// readPatterns is the patterns of the .dockerignore f, each a value at its
// line.
func readPatterns(f wire.File, room int) ([]wire.Value, error) {
	pats, err := patternsOf(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	values := []wire.Value{}
	for _, p := range pats {
		if len(values) == room {
			return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit", f.Path, p.line, wire.MaxValues)
		}
		text := p.text
		values = append(values, wire.Value{Text: &text, File: f.Path, Line: p.line})
	}
	return values, nil
}

// ignoreName is the name of the ignore file BuildKit reads in a build
// context, and the end of the one it reads beside a Dockerfile first.
const ignoreName = ".dockerignore"

// searches are where BuildKit looks for the ignore file of a build of the
// entry's Dockerfile: <Dockerfile>.dockerignore beside it, and the
// context's .dockerignore. Each is a pattern with fold, so errata sends a
// file whose name differs in case too, which docker build may read where
// the file system ignores case, and the kind refuses (ignoreFor).
func (s spec) searches() []wire.Search {
	out := []wire.Search{{Names: []string{}, Patterns: []string{wire.FileToken + ignoreName}, Fold: true}}
	ctx := wire.Search{Names: []string{}, Patterns: []string{ignoreName}, Fold: true}
	if s.context != "" {
		ctx.Dir = ptr(s.context)
	}
	return append(out, ctx)
}

// readCopies is each path the entry's Dockerfile, the request's first
// file, copies from the build context that the ignore file of the build
// excludes, at the line of its word, with the ignore file as its
// condition. A path the ignore file excludes for every file and directory
// it may name is literal. One that names a variable only the build knows,
// one with a wildcard the kind cannot tell is wholly kept, and one a
// pattern with ! may bring back below it are not literal. A path the ignore
// file keeps gives no value.
func (s spec) readCopies(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	if len(files) == 0 {
		return nil, errors.New("ignored: copies reads the Dockerfile an entry's file names, and the entry names none")
	}
	df := files[0]
	ig, err := s.ignoreFor(files)
	if err != nil || ig == nil {
		return []wire.Value{}, err
	}
	sources, err := dockerfile.Sources(df.Data, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", df.Path, err)
	}
	return ig.values(df.Path, sources)
}

// values is each of sources, of the Dockerfile file, that ig does not
// keep, at its line, not literal where ig is unsure.
func (ig *ignoreFile) values(file string, sources []dockerfile.Source) ([]wire.Value, error) {
	values := []wire.Value{}
	for _, src := range sources {
		v, err := ig.judge(src)
		if err != nil {
			return nil, err
		}
		if v == kept {
			continue
		}
		if len(values) == wire.MaxValues {
			return nil, fmt.Errorf("%s:%d: the files hold more than %d values, the limit", file, src.Line, wire.MaxValues)
		}
		text, key, cond := src.Path, src.Instruction, ig.file
		if ig.instead != "" {
			cond += ", if the build runs a frontend image, which reads it in place of the empty " + ig.instead
		}
		values = append(values, wire.Value{Text: &text, File: file, Line: src.Line, NotLiteral: v == unsure || ig.instead != "", Key: &key, Condition: &cond})
	}
	return values, nil
}

// ignoreFor is the ignore file BuildKit reads for a build of files[0], as
// docker build looks for it: <Dockerfile>.dockerignore beside the
// Dockerfile, else the context's .dockerignore, else none. An empty
// <Dockerfile>.dockerignore is the one the dockerfile frontend built into
// BuildKit reads, which excludes nothing; a frontend image, which a #
// syntax= directive or the BUILDKIT_SYNTAX argument runs, receives it as
// no file at all, since the gateway's protocol drops empty bytes, and
// reads the context's (dockerui's dockerIgnorePatterns). Which runs, the
// kind cannot tell, so what the context's file excludes then comes not
// literal (values). A file errata sends whose name differs from the one
// BuildKit opens in case alone is one it may open where the file system
// ignores case, so it is refused.
func (s spec) ignoreFor(files []wire.File) (*ignoreFile, error) {
	df := files[0].Path
	ctx := s.context
	if ctx == "" {
		ctx = path.Dir(df)
	}
	names := []string{df + ignoreName, path.Join(ctx, ignoreName)}
	x, err := sent.Index(files)
	if err != nil {
		return nil, err
	}
	searched := evaltree.NewSearched(names...)
	instead := ""
	for i, name := range names {
		switch evaltree.Look(x, searched, name) {
		case evaltree.Present:
			f, _ := x.File(name)
			if i == 0 && len(f.Data) == 0 {
				instead = name
				continue
			}
			return newIgnoreFile(f, instead)
		case evaltree.Folded:
			other, _ := x.Fold(name)
			return nil, fmt.Errorf("%s: where the file system ignores case, as macOS's does, docker build may open it as %s, and on Linux it does not; rename it, so every build reads the same ignore file", other.Path, name)
		default:
		}
	}
	return nil, nil
}

// ignoreFile is a .dockerignore read, with the matcher BuildKit's walk of
// the context matches its patterns with.
type ignoreFile struct {
	file string
	// instead is the empty <Dockerfile>.dockerignore a frontend image reads
	// this file in place of, "" for none (ignoreFor).
	instead string
	pm      *patternmatcher.PatternMatcher
	// prefixOnly is fsutil's onlyPrefixExcludeExceptions: no pattern with
	// ! holds a byte of pattern syntax but in a trailing /* or /**, so a
	// directory the patterns exclude is skipped when no such pattern
	// starts with its path.
	prefixOnly bool
}

// newIgnoreFile reads the ignore file f, read in place of the empty file
// instead, "" for none, and makes its matcher as fsutil makes it, which
// refuses a pattern Go's path matching refuses.
func newIgnoreFile(f wire.File, instead string) (*ignoreFile, error) {
	name := f.Path
	pats, err := patternsOf(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	texts := make([]string, len(pats))
	for i, p := range pats {
		texts[i] = p.text
	}
	pm, err := patternmatcher.New(texts)
	if err != nil {
		return nil, fmt.Errorf("%s: BuildKit refuses its patterns: %w", name, err)
	}
	ig := &ignoreFile{file: name, instead: instead, pm: pm, prefixOnly: true}
	for _, p := range pm.Patterns() {
		if p.Exclusion() && strings.ContainsAny(withoutTrailingGlob(p), patternBytes) {
			ig.prefixOnly = false
		}
	}
	return ig, nil
}

// patternBytes are the bytes fsutil takes for pattern syntax on Linux.
const patternBytes = `*[]?^\`

// withoutTrailingGlob is p's text without a trailing /** or /*, as fsutil's
// patternWithoutTrailingGlob trims it.
func withoutTrailingGlob(p *patternmatcher.Pattern) string {
	return strings.TrimSuffix(strings.TrimSuffix(p.String(), "/**"), "/*")
}

// verdict is what an ignore file does to a path a COPY reads.
type verdict int

const (
	kept    verdict = iota // the context holds it, if the repository does
	ignored                // the context holds nothing there
	unsure                 // which depends on the files below it, or on what a wildcard matches
)

// judge is what ig does to src, as BuildKit's client walks the context
// (fsutil's filterFS.Walk) and the COPY then looks in what it sent. The
// path is cleaned as BuildKit cleans it, from the context's top. Each
// directory above it the patterns exclude is skipped when no pattern with
// ! can bring back a path below it, and the path itself is gone when the
// patterns exclude it and the same holds below it; when such a pattern may
// bring back a path below, a directory there is in the context and a file
// is not, which the kind cannot tell, so it is unsure. A path with a
// wildcard is kept when no pattern can exclude what it matches or a
// directory above, and unsure otherwise, unless a directory above it is
// skipped. A path with a \ is unsure, since BuildKit reads it as an
// escape where the file system may hold one.
func (ig *ignoreFile) judge(src dockerfile.Source) (verdict, error) {
	if !src.Literal || strings.Contains(src.Path, `\`) {
		return unsure, nil
	}
	p := strings.TrimPrefix(path.Clean("/"+src.Path), "/")
	if p == "" {
		return kept, nil
	}
	return ig.walk(strings.Split(p, "/"))
}

// walk is what ig does to the path of parts, as fsutil's walk reaches it
// directory by directory (judge).
func (ig *ignoreFile) walk(parts []string) (verdict, error) {
	var info patternmatcher.MatchInfo
	for i := range parts {
		if strings.ContainsAny(parts[i], "*?[") {
			return ig.wildcard(parts), nil
		}
		d := strings.Join(parts[:i+1], "/")
		excluded, next, err := ig.pm.MatchesUsingParentResults(d, info)
		if err != nil {
			return kept, fmt.Errorf("%s: BuildKit cannot match its patterns against %s: %w", ig.file, d, err)
		}
		switch {
		case excluded && ig.skipped(d):
			return ignored, nil
		case i == len(parts)-1 && excluded:
			return unsure, nil
		}
		info = next
	}
	return kept, nil
}

// skipped reports whether fsutil's walk skips the directory d, which the
// patterns exclude, with all below it: when no pattern has !, or every one
// that has is a path with no pattern syntax and none starts with d.
func (ig *ignoreFile) skipped(d string) bool {
	if !ig.prefixOnly {
		return false
	}
	for _, p := range ig.pm.Patterns() {
		if p.Exclusion() && strings.HasPrefix(withoutTrailingGlob(p)+"/", d+"/") {
			return false
		}
	}
	return true
}

// wildcard is what ig does to a path with a wildcard, split at its /: kept
// when no pattern without ! can exclude a path it matches or a directory
// above one, and unsure otherwise. A pattern with pattern syntax may
// exclude anything; a plain one excludes what it names and all below it,
// so it can exclude a match only when each of its names matches the
// path's name at that depth.
func (ig *ignoreFile) wildcard(parts []string) verdict {
	for _, p := range ig.pm.Patterns() {
		if p.Exclusion() {
			continue
		}
		text := p.String()
		if strings.ContainsAny(text, patternBytes) {
			return unsure
		}
		names := strings.Split(text, "/")
		if len(names) <= len(parts) && namesMatch(parts, names) {
			return unsure
		}
	}
	return kept
}

// namesMatch reports whether each of names matches the part of parts at
// its depth.
func namesMatch(parts, names []string) bool {
	for i, n := range names {
		if ok, err := path.Match(parts[i], n); err != nil || !ok {
			return err != nil
		}
	}
	return true
}
