package core

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/f-klement/errata/internal/extract/core/gitindex"
)

// A files: key lists entries, each a file or a glob. A glob is matched
// against the files git tracks (runIndex), so it names the files a
// clone holds, in git's order, and never one that is not checked in; in a
// sparse checkout, one that would match a file the checkout leaves out is
// refused. env and the extractors that take a file set (FileSet) read it
// the same way.

// MaxEntries is the most entries files: may list.
const MaxEntries = 64

// MaxMatchBytes is the most bytes of path the globs of one files: key are
// matched against in all: each glob's weight (globWeight) times the bytes
// of the paths it is matched against, which are the files git tracks under
// its literal directory, or every one for a glob whose first segment holds
// a wildcard (gitindex.Paths.Span). path.Match costs time in proportion to the path,
// about 33 ns a byte on a 3 core worker node, and the index may hold 64
// MiB of paths, so 64 globs over it took 167 s. The sum is known once the
// index is read, so a spec over the bound is refused before any glob is
// matched. A dozen globs with a wildcard first fit about 22 MB of paths:
// some 450000 files of 50 bytes, or 320000 of 70; a glob such as
// deploy/*.env is charged only for the paths under deploy/.
const MaxMatchBytes = 256 << 20

// MaxFiles is the most files one files: key names. Each costs an open, a
// stat and a read before its reader runs, even for an empty file, which
// max_bytes does not count, so a glob over the index's million files would
// run for minutes: 10000 empty files take 0.9 s on the build node, with
// the 4 cores its runner pod gets, and allocate 12 KB each.
const MaxFiles = 10_000

// doubleStar is the segment of a glob that matches any number of whole
// segments, none among them.
const doubleStar = "**"

// FileEntry is one entry of a files: key: the file or the glob with
// slashes, cleaned, and, for a glob, its segments and its literal
// directory (literalDir).
type FileEntry struct {
	Clean string
	Glob  bool
	segs  []string
	dir   string
}

// Files is a files: key, checked. Its limits are MaxFiles and
// MaxMatchBytes; a reader's test lowers them to witness the bounds with a
// few files. stated is the file limit a refusal names, which a test's lower
// FileLimit leaves as it is, and WithFileLimit sets with it.
type Files struct {
	kind       string
	Entries    []FileEntry
	FileLimit  int
	MatchLimit int
	stated     int
}

// WithFileLimit is f with n as its file limit, the one it holds the files
// to and the one a refusal names: for a reader whose bound on files is not
// MaxFiles, such as the markers' walk over every file git tracks.
func (f Files) WithFileLimit(n int) Files {
	f.FileLimit, f.stated = n, n
	return f
}

// CheckFiles checks the entries of a files: key of an extractor of kind:
// at least one, at most MaxEntries, each a file CheckSource takes, none
// named twice once cleaned, and each glob's segments patterns path.Match
// reads. maxBytes is the spec's, which CheckSource checks too.
func CheckFiles(kind string, files []string, maxBytes int64) (Files, error) {
	if len(files) > MaxEntries {
		return Files{}, fmt.Errorf("%s: files lists %d entries, over the limit of %d; a glob such as config/*.env names many files in one", kind, len(files), MaxEntries)
	}
	out := Files{kind: kind, FileLimit: MaxFiles, MatchLimit: MaxMatchBytes, stated: MaxFiles}
	listed := map[string]bool{}
	for _, f := range files {
		if _, err := CheckSource(kind, f, maxBytes); err != nil {
			return Files{}, err
		}
		e := FileEntry{Clean: path.Clean(filepath.ToSlash(f)), Glob: HasGlob(f)}
		if listed[e.Clean] {
			return Files{}, fmt.Errorf("%s: files names %s twice", kind, Quote(f))
		}
		listed[e.Clean] = true
		if e.Glob {
			e.segs = globSegments(e.Clean)
			e.dir = literalDir(e.segs)
		}
		for _, s := range e.segs {
			if _, err := path.Match(s, ""); err != nil {
				return Files{}, fmt.Errorf("%s: files entry %s is no glob: %w", kind, Quote(f), err)
			}
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// globSegments is a cleaned glob split at each /, with a run of ** segments
// written as one, which matches what the run does.
func globSegments(glob string) []string {
	var out []string
	for _, s := range strings.Split(glob, "/") {
		if s == doubleStar && len(out) > 0 && out[len(out)-1] == doubleStar {
			continue
		}
		out = append(out, s)
	}
	return out
}

// literalDir is the leading segments of a glob that hold no *, ?, [ or \,
// joined with /: "deploy" for deploy/*.env, "" for one whose first segment
// holds one, such as */*.env or **/x. Such a segment matches only itself,
// so every path the glob matches is the directory or below it
// (gitindex.Paths.Span). A glob holds a segment with *, ? or [ (HasGlob), so
// the loop stops there.
func literalDir(segs []string) string {
	k := 0
	for k < len(segs) && !strings.ContainsAny(segs[k], `*?[\`) {
		k++
	}
	return strings.Join(segs[:k], "/")
}

// globWeight is how many times matching a glob may read a path's bytes:
// once for a glob without **, and once for each segment that is not ** for
// one with it, since a ** retries what follows it at each later segment of
// the path and the match retries from the last ** only. That times one for
// each starBytes of its longest segment that holds a *, since path.Match
// tries what follows a * at each byte the * could end at: a segment of a *
// and 251 more bytes took 655 ns a byte of path on the build node at a
// weight of 1. A segment's length is weighed by starLen, which counts a
// character class as more bytes than it holds.
func globWeight(segs []string) int {
	stars, other, longest := 0, 0, 0
	for _, s := range segs {
		if s == doubleStar {
			stars++
			continue
		}
		other++
		if strings.Contains(s, "*") {
			longest = max(longest, starLen(s))
		}
	}
	weight := 1
	if stars > 0 {
		weight = max(other, 1)
	}
	return weight * max(1, (longest+starBytes-1)/starBytes)
}

// starBytes is the bytes of a segment that holds a * that weigh as one
// more pass over the path.
const starBytes = 8

// classFactor is how many bytes each byte of a character class, its
// brackets included, counts as in starLen. path.Match reads a class again
// at each byte it tests, rune by rune and range by range, so a class costs
// more for each of its bytes than a literal: twenty classes of 13 bytes
// after a * took 72 ns a weighed byte at a factor of 1, over the 33 the
// bound assumes, and take 21 ns at 3.
const classFactor = 3

// starLen is the length of seg for its weight: its bytes, with each byte of
// a character class counted classFactor times. A byte after a \ is a
// literal, so \[ starts no class. The segment was checked when the glob
// was built, so every class ends.
func starLen(seg string) int {
	n, class := 0, false
	for i := 0; i < len(seg); i++ {
		var w int
		w, i, class = starByte(seg, i, class)
		n += w
	}
	return n
}

// starByte weighs byte i of seg, in a class when class is true, and
// returns its weight, the last byte it took, which is the byte after a \,
// and whether a class is open after it.
func starByte(seg string, i int, class bool) (int, int, bool) {
	c, w := seg[i], 1
	if class || c == '[' {
		w = classFactor
	}
	switch {
	case c == '\\' && i+1 < len(seg):
		return w * 2, i + 1, class
	case c == '[' && !class:
		return w, i, true
	case c == ']' && class:
		return w, i, false
	}
	return w, i, class
}

// matchGlob reports whether name, a path with slashes as git's index writes
// it, matches the glob of segs: a segment ** matches zero or more whole
// segments, and any other segment matches one segment as path.Match does,
// so * never crosses a /. It retries from the last ** it passed, which is
// enough: a later ** can match whatever an earlier one would have.
func matchGlob(segs []string, name string) bool {
	p := 0                   // the next segment of the glob
	rest, more := name, true // the part of name still to match, and whether it holds a segment
	star := -1               // the last ** passed
	var starRest string      // rest when it was passed
	for more {
		// Every turn either moves p on while rest stays, cuts a segment
		// off rest, or cuts one off starRest, so the loop ends.
		seg, after, found := strings.Cut(rest, "/")
		if p < len(segs) && segs[p] == doubleStar {
			star, starRest = p, rest
			p++
			continue
		}
		if p < len(segs) {
			// The segments were checked when the glob was built, so Match
			// returns no error here.
			if ok, _ := path.Match(segs[p], seg); ok {
				p++
				rest, more = after, found
				continue
			}
		}
		if star < 0 {
			return false
		}
		// The ** takes one more segment of name, and the glob after it
		// starts again from the segment after that.
		_, starRest, more = strings.Cut(starRest, "/")
		p, rest = star+1, starRest
	}
	for p < len(segs) && segs[p] == doubleStar {
		p++
	}
	return p == len(segs)
}

// matchesBelow reports whether the glob of segs may match a path below the
// directory dir, written with slashes: whether its segments can match dir's
// names, a ** taking any number of them, with a segment of the glob left
// for the names below. A segment left is taken to match some name, so the
// answer errs toward yes, which makes a glob over a directory a sparse
// checkout leaves out unknown (gitindex.Span.Match) rather than a set
// that may lack a file. A ** stays a place the match may be at after every
// name, and is a segment left, so a ** reached answers yes, and the match
// need not try it as matching no name.
func matchesBelow(segs []string, dir string) bool {
	// at[p] reports that segs[:p] can match the names of dir read so far.
	at := make([]bool, len(segs)+1)
	at[0] = true
	for _, name := range strings.Split(dir, "/") {
		next := make([]bool, len(segs)+1)
		for p, ok := range at[:len(segs)] {
			switch {
			case !ok:
			case segs[p] == doubleStar:
				next[p] = true
			default:
				// The segments were checked when the glob was built.
				if m, _ := path.Match(segs[p], name); m {
					next[p+1] = true
				}
			}
		}
		at = next
	}
	return slices.Contains(at[:len(segs)], true)
}

// Named is one file a files: key names, and the indexes in Entries of the
// entries that name it, in their order. Link is whether git tracks it as a
// symlink, for a file a glob matched; a file only entries naming it outright
// name is never marked, since such an entry asks for what it leads to.
type Named struct {
	File string
	By   []int
	Link bool
}

// List is the files the entries name, each once, in the entries' order: a
// file, which need not exist until it is read, or the files git tracks that
// a glob matches, in git's order, but those of witnesses (Index), each
// glob matched only against its span. The index is read once, and only
// when an entry is a glob. A glob that matches no file names none, and one
// that matches a path holding a control character is refused
// (gitindex.Span.Match), as is one that matches a file a sparse checkout
// leaves out or may match a path below a directory it leaves out
// (matchesBelow), since the set would lack what a clone holds; a file:
// entry was checked at load (CheckSource), and a read of it in a sparse
// checkout is refused (tree.leftOut).
func (f Files) List(ctx context.Context, root string) ([]Named, error) {
	return f.list(root, func() (gitindex.Index, error) { return runIndex(ctx, root) })
}

// Tracked lists files: keys under one root against one read of git's
// index, for a reader that builds a files: key for each of several names
// as it reads, such as gitlab-ci's wildcard includes. The index is read at
// the first glob, as List reads it, and kept with its error. Safe for
// concurrent use, as the marker walks of a run share one (check.Shared)
// while their checks run at once.
type Tracked struct {
	ctx  context.Context
	root string
	once sync.Once
	ix   gitindex.Index
	err  error
}

// NewTracked is a Tracked at root, which reads under ctx.
func NewTracked(ctx context.Context, root string) *Tracked {
	return &Tracked{ctx: ctx, root: root}
}

// List is f.List under t's root, with t's read of the index.
func (t *Tracked) List(f Files) ([]Named, error) {
	return f.list(t.root, t.index)
}

// index is git's index as a run at t's root reads it (runIndex), read once.
func (t *Tracked) index() (gitindex.Index, error) {
	t.once.Do(func() { t.ix, t.err = runIndex(t.ctx, t.root) })
	return t.ix, t.err
}

// Submodule is the path of the first submodule t's index lists at dir,
// below it or above it, and whether it lists one. dir is relative to the
// root and cleaned here. A glob matches no file of a submodule, since the
// index holds none (gitindex.Index.Submodule); a reader that must have
// every file under a directory, as a render does, asks this first.
func (t *Tracked) Submodule(dir string) (string, bool, error) {
	ix, err := t.index()
	if err != nil {
		return "", false, err
	}
	sub, ok := ix.Submodule(path.Clean(filepath.ToSlash(dir)))
	return sub, ok, nil
}

// Stray is a file a files: key names whose read takes what git's index
// does not list: File, as the key names it, and At, the path the read
// passes that the index lacks, File itself or a symlink or a target on
// its way. Left is the directory above At that a sparse index lists as one
// entry, when there is one: the index then cannot say whether git tracks
// what the disk holds at At.
type Stray struct {
	File, At, Left string
}

// Untracked is the first of files, clean paths relative to t's root, whose
// read takes a path t's index does not list, and whether one does. A
// files: entry that names a file reads it from the disk whether git tracks
// it or not, and a read follows a symlink git tracks to wherever it leads,
// so the symlink and every target on its way, each hop resolved as Read
// resolves it (tree.walk), and the file it ends at, must each be listed; a
// reader whose result must be what a clone gives, as a render's is, asks
// this of the files it was named. Only a path the disk holds is asked: a
// file not there, a sparse checkout's or any other, is the read's to
// refuse (tree.leftOut). A file git marks skip-worktree is listed, as git
// tracks it.
func (t *Tracked) Untracked(files []string) (Stray, bool, error) {
	ix, err := t.index()
	if err != nil {
		return Stray{}, false, err
	}
	tr, err := openTree(t.ctx, t.root)
	if err != nil {
		return Stray{}, false, err
	}
	defer tr.close()
	for _, f := range files {
		if s, ok := stray(ix, tr, f, false); ok {
			return s, true, nil
		}
	}
	return Stray{}, false, nil
}

// UntrackedIn is Untracked for the one file, read through r's open tree, so
// a reader that asks it of many files opens the root once, and it asks the
// directory a read ends at too: a clone holds a directory only where git
// tracks a path below it (gitindex.Index.Form), so one that holds no such
// path, the root's aside, is a Stray at itself.
func (t *Tracked) UntrackedIn(r *Reader, file string) (Stray, bool, error) {
	ix, err := t.index()
	if err != nil {
		return Stray{}, false, err
	}
	s, ok := stray(ix, r.t, file, true)
	return s, ok, nil
}

// stray is where the read of f in tr takes a path ix does not list, and
// whether it takes one: a link on its way, or the file it ends at, and with
// dirs the directory it ends at. A route that ends in an error has the
// links before the error asked, and the error is left to the read.
func stray(ix gitindex.Index, tr tree, f string, dirs bool) (Stray, bool) {
	r, err := tr.walk(".", f, f)
	at := r.via
	if err == nil && !r.mode.IsDir() {
		at = append(at, r.rel)
	}
	for _, p := range at {
		p = filepath.ToSlash(p)
		if _, listed := ix.Lookup(p); listed {
			continue
		}
		if left, _ := ix.LeftOut(p); left != p {
			return Stray{File: f, At: p, Left: left}, true
		}
	}
	if err == nil && dirs {
		return strayDir(ix, f, r)
	}
	return Stray{}, false
}

// strayDir is the Stray of f when its read r ends at a directory ix lists
// no path below (holdsDir), and whether it is one.
func strayDir(ix gitindex.Index, f string, r route) (Stray, bool) {
	at := filepath.ToSlash(r.rel)
	if !r.mode.IsDir() || holdsDir(ix, at) {
		return Stray{}, false
	}
	return Stray{File: f, At: at}, true
}

// holdsDir reports whether ix lists a path below the directory dir, or at
// the root any path, so a clone holds the directory.
func holdsDir(ix gitindex.Index, dir string) bool {
	if dir == "." {
		return len(ix.Dir(".")) > 0
	}
	e, ok := ix.Form(dir)
	return ok && e.Dir()
}

// list is List under root, with the index index gives.
func (f Files) list(root string, index func() (gitindex.Index, error)) ([]Named, error) {
	l := listed{index: index, seen: map[string]int{}}
	for k, e := range f.Entries {
		files := []string{e.Clean}
		if e.Glob {
			var err error
			if files, err = f.globFiles(&l, k, e, root); err != nil {
				return nil, err
			}
		}
		if err := f.addFiles(&l, k, e, files); err != nil {
			return nil, err
		}
	}
	return l.out, nil
}

// listed is a list under way: the files so far, and git's index once a
// glob has read it.
type listed struct {
	index func() (gitindex.Index, error)
	spans []gitindex.Span // each entry's, nil until the index is read
	ix    gitindex.Index  // read with spans
	seen  map[string]int  // each file's index in out
	out   []Named
}

// globFiles lists the files the glob e, entry k, matches under root,
// reading the index at the first glob.
func (f Files) globFiles(l *listed, k int, e FileEntry, root string) ([]string, error) {
	if l.spans == nil {
		if err := f.readSpans(l, e); err != nil {
			return nil, err
		}
	}
	match := func(t string) bool { return matchGlob(e.segs, t) }
	under := func(dir string) bool { return matchesBelow(e.segs, dir) }
	files, err := l.spans[k].Match(match, under, onDisk(root))
	if err != nil {
		return nil, fmt.Errorf("%s: files lists the glob %s, which %w", f.kind, Quote(e.Clean), err)
	}
	return files, nil
}

// readSpans reads the index for the glob e, the first, and each entry's
// span of it, and refuses globs that match too much of it.
func (f Files) readSpans(l *listed, e FileEntry) error {
	ix, err := l.index()
	if err != nil {
		return fmt.Errorf("%s: files lists the glob %s: %w", f.kind, Quote(e.Clean), err)
	}
	spans, whole := f.spans(ix.Paths())
	l.ix, l.spans = ix, spans
	return f.checkMatch(spans, whole)
}

// addFiles adds files, those entry k, e, names, to the list: a file named
// before takes k as one more entry that names it, and a new one counts
// against the limit.
func (f Files) addFiles(l *listed, k int, e FileEntry, files []string) error {
	for _, file := range files {
		link := false
		if e.Glob {
			entry, _ := l.ix.Lookup(file)
			link = entry.Symlink()
		}
		if i, ok := l.seen[file]; ok {
			l.out[i].By = append(l.out[i].By, k)
			l.out[i].Link = l.out[i].Link || link
			continue
		}
		if len(l.out) == f.FileLimit {
			return fmt.Errorf("%s: files names more than %d files, the limit, at %s; narrow the glob", f.kind, f.stated, Quote(e.Clean))
		}
		l.seen[file] = len(l.out)
		l.out = append(l.out, Named{File: file, By: []int{k}, Link: link})
	}
	return nil
}

// onDisk reports whether the working tree at root holds something at p, a
// path git's index lists, by Lstat: a file git marks skip-worktree that is
// there is listed as any other (gitindex.Span.Match), and read, with every
// check a read makes, through Source.
func onDisk(root string) func(string) bool {
	return func(p string) bool {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
		return err == nil
	}
}

// spans is the span of each entry that is a glob in t, by the entry's
// index; an entry that is a file has none. whole reports an index out of
// git's order where a glob has a literal directory, which then spans every
// path too (gitindex.Paths.Span).
func (f Files) spans(t gitindex.Paths) (out []gitindex.Span, whole bool) {
	whole = !t.Sorted() && slices.ContainsFunc(f.Entries, func(e FileEntry) bool { return e.dir != "" })
	out = make([]gitindex.Span, len(f.Entries))
	for k, e := range f.Entries {
		if e.Glob {
			out[k] = t.Span(e.dir)
		}
	}
	return out, whole
}

// checkMatch refuses entries whose globs, each matched against its span,
// would read more than MatchLimit bytes of path, before the first is
// matched: the bytes are each glob's weight times its span's bytes. whole
// says the index is out of git's order, so each glob was charged for every
// path, and the message says so rather than naming a directory.
func (f Files) checkMatch(spans []gitindex.Span, whole bool) error {
	globs, read := 0, 0
	for k, e := range f.Entries {
		if e.Glob {
			globs++
			read += globWeight(e.segs) * spans[k].Bytes()
		}
	}
	if read > f.MatchLimit && whole {
		return fmt.Errorf("%s: files lists %d globs, and matching each against every path git tracks, since the index is out of git's order and a glob's directory cannot be found in it, reads %d bytes of path, more than %d, the limit; list fewer globs, and look at the index, which git itself refuses to read out of its order", f.kind, globs, read, MaxMatchBytes)
	}
	if read > f.MatchLimit {
		return fmt.Errorf("%s: files lists %d globs, and matching each against the paths git tracks, below its directory when it starts with one, reads %d bytes of path, more than %d, the limit; list fewer globs, or start each with its directory", f.kind, globs, read, MaxMatchBytes)
	}
	return nil
}

// Clean is files with each entry cleaned as CheckFiles cleans it, for a
// spec's place.
func Clean(files []string) []string {
	var out []string
	for _, f := range files {
		out = append(out, path.Clean(filepath.ToSlash(f)))
	}
	return out
}
