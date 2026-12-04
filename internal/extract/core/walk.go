package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	slashpath "path"
	"slices"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core/gitindex"
)

// WalkLimits bound a walk of the repository: the files and directories it
// looks at, the directories it enters, how many directories deep it goes,
// and the bytes of the names of the directories it holds to walk next.
type WalkLimits struct {
	Entries int
	Dirs    int
	Depth   int
	Names   int
}

// DefaultWalk are the limits of every walk errata makes. The largest tree
// measured, a Go module cache of the sources of every module several
// projects use, holds 136007 files and directories, a seventh of Entries,
// and 27149 directories, under a seventh of Dirs; the deepest, a GitOps
// repository, nests 17 directories, a quarter of Depth. A directory costs
// the walk an open and a listing, 35 to 50 microseconds on the build node,
// where a file costs 3, so Dirs is the bound on time: a million directories
// took 82 s, and 199000 with a small pin in each take 26 to 30 s. Names
// holds a million directory names of 16 bytes waiting at once, in one
// directory or along the path walked. docs/reference.md#limits gives the
// time and memory a walk at each limit takes.
var DefaultWalk = WalkLimits{Entries: 1_000_000, Dirs: 200_000, Depth: 64, Names: 16 << 20}

// SkippedDirs are the directories a walk does not enter, by name, wherever
// they are, each with the reason. Each holds files the repository installs,
// downloads, builds or keeps for its tools, not files it writes: a pin
// there is another project's. A key with a slash names a directory by its
// parent's name and its own, so .errata/witness is a directory witness in
// any directory .errata, in any case of either name (check.WitnessesIn).
// Every other name matches byte for byte, the same on every OS.
var SkippedDirs = map[string]string{
	".git":             "git's own store: objects, refs and hooks, no file of the working tree",
	"node_modules":     "the packages npm, Yarn and pnpm install, each with pins of its own",
	"bower_components": "the packages Bower installs",
	".yarn":            "Yarn's cache and its own releases",
	".pnpm-store":      "pnpm's store of packages",
	"vendor":           "dependencies Go, Composer and Bundler copy into the repository, each with its own go.mod or version files",
	".venv":            "a Python virtual environment, with the packages installed in it",
	"venv":             "a Python virtual environment, by the other name python -m venv is given",
	".tox":             "the virtual environments tox builds",
	".nox":             "the virtual environments nox builds",
	".direnv":          "the environments direnv builds",
	"__pycache__":      "Python's compiled files",
	".terraform":       "the providers and modules terraform init downloads",
	".gradle":          "Gradle's caches",
	".cache":           "the caches tools keep in the repository",
	"testdata":         "test fixtures, which the go command passes over too: a fixture is no claim of the repository",
	check.WitnessDir:   "the fixtures of witnesses, each a break planted for a check to report false on, which globs pass over too",
}

// skipped reports whether a walk passes over the directory name in the
// directory rel: by its name, or by its parent's name and its own, and a
// directory of witnesses in any case.
func skipped(rel, name string) bool {
	if check.WitnessesIn(slashpath.Base(rel), name) {
		return true
	}
	if _, skip := SkippedDirs[name]; skip {
		return true
	}
	_, skip := SkippedDirs[slashpath.Base(rel)+"/"+name]
	return skip
}

// walkBatch is how many entries of a directory a walk reads at a time, so a
// directory of a million entries is never held whole.
const walkBatch = 1024

// Walk calls visit once for each directory below root, the root too, that
// holds files want accepts, with the directory's path relative to root and
// written with slashes ("." for the root) and the names of those files,
// sorted. want sees each file's directory and name. A directory's files come
// before its subdirectories, and the subdirectories in the order of their
// names. The walk enters none of the directories SkippedDirs names, nor a
// directory below the root that holds an entry named .git, a submodule, a
// worktree or a repository of its own. A symlink is a file to Walk: a
// symlink to a directory is not entered, and one whose name want accepts is
// visited, for the Source that reads it to follow or refuse.
//
// Walk opens each directory by its name from the open directory above it,
// never by its whole path, and holds the names of the directories it has
// still to walk, not their paths, so a long path costs its length once. A
// walk past a limit, a path longer than a file may be, a directory Walk
// cannot open or read, or an error visit returns ends the walk with that
// error: a walk is refused, never cut short. On a witness's run the walk
// lists what git's index lists below the fixture, as a clone holds it, and
// never the disk (tree.top), so it names no untracked file.
//
// In a sparse checkout the walk is refused, as unknown, at a directory it
// reaches where the checkout leaves out what it would have walked or
// visited (walker.leftOut): the directory itself, a file of it want
// accepts, or a subdirectory it would enter that the working tree lacks,
// wholly or with paths left out below it. A clone holds them, so a walk
// that passed over them would name fewer files than the clone holds. What
// is left out below a directory the walk passes over, or of a file want
// does not accept, changes nothing. git's index says what is left out, as
// for a read (leftOutError): on a real run the index of the repository
// that holds root, read once for the walk, and a walk is refused when it
// cannot be read; on a witness's run the fixture's.
func Walk(ctx context.Context, root string, l WalkLimits, want func(dir, name string) bool, visit func(dir string, names []string) error) error {
	t, err := openTree(ctx, root)
	if err != nil {
		return err
	}
	defer t.close()
	ix, below, err := t.sparseIndex()
	if err != nil {
		return fmt.Errorf("walk: git's index, which says what a sparse checkout leaves out of the walk, cannot be read: %w", err)
	}
	w := walker{limits: l, want: want, visit: visit, index: ix, below: below}
	return w.dir(t.top(), ".", 0)
}

// walker is one walk's state.
type walker struct {
	limits  WalkLimits
	want    func(dir, name string) bool
	visit   func(dir string, names []string) error
	entries int
	dirs    int // the directories entered
	names   int // the bytes of the names of the directories waiting
	// What a sparse checkout leaves out (leftOut): git's index, nil where
	// no repository holds the root, and the root's path below its top.
	index *gitindex.Index
	below string
}

// dir walks the directory d, at rel, depth directories below the root.
func (w *walker) dir(d folder, rel string, depth int) error {
	files, dirs, err := w.list(d, rel)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		if err := w.visit(rel, files); err != nil {
			return err
		}
	}
	for i, name := range dirs {
		w.names -= len(name)
		dirs[i] = ""
		p := slashpath.Join(rel, name)
		if depth+1 > w.limits.Depth {
			return fmt.Errorf("walk: %s is nested more than %d directories deep, the limit; name the files to read in files", Quote(p), w.limits.Depth)
		}
		if w.dirs++; w.dirs > w.limits.Dirs {
			return fmt.Errorf("walk: the repository holds more than %d directories outside the directories errata passes over, the limit, and stopped at %s; name the files to read in files", w.limits.Dirs, Quote(p))
		}
		child, err := d.enter(name)
		if err != nil {
			return fmt.Errorf("walk: read %s: %w", Quote(p), bare(err))
		}
		err = w.dir(child, p, depth+1)
		child.close()
		if err != nil {
			return err
		}
	}
	return nil
}

// list is what read lists of the directory d, at rel, refused where a
// sparse checkout leaves out what a walk of a clone reads there (leftOut).
func (w *walker) list(d folder, rel string) (files, dirs []string, err error) {
	files, dirs, err = w.read(d, rel)
	if err != nil {
		return nil, nil, err
	}
	if err := w.leftOut(rel, files, dirs); err != nil {
		return nil, nil, fmt.Errorf("walk: %w", err)
	}
	return files, dirs, nil
}

// leftOut refuses the directory rel, which the walk lists as files and
// dirs (read), where a sparse checkout leaves out what the walk would read
// there in a clone (Walk): rel itself or a directory above it, a file of
// rel that want accepts and the listing lacks, or a subdirectory the walk
// would enter that the listing lacks. A subdirectory the listing holds is
// asked when the walk enters it. It passes anything where no index says.
func (w *walker) leftOut(rel string, files, dirs []string) error {
	if w.index == nil {
		return nil
	}
	if err := leftAtError(w.index, w.below, rel); err != nil {
		return err
	}
	for _, e := range w.index.LeftIn(slashpath.Join(w.below, rel)) {
		if !w.missed(rel, e, files, dirs) {
			continue
		}
		if err := leftOutError(w.index, w.below, slashpath.Join(rel, e.Path)); err != nil {
			return err
		}
	}
	return nil
}

// missed reports whether a walk of a clone would read e, what a sparse
// checkout leaves out directly in rel (gitindex.Index.LeftIn), where the
// walk of the working tree, which lists rel as files and dirs, does not: a
// file want accepts, or a directory the walk does not pass over by name.
func (w *walker) missed(rel string, e gitindex.Entry, files, dirs []string) bool {
	if !e.Dir() {
		_, listed := slices.BinarySearch(files, e.Path)
		return !listed && w.want(rel, e.Path)
	}
	_, listed := slices.BinarySearch(dirs, e.Path)
	return !listed && !skipped(rel, e.Path)
}

// read lists the directory d, at rel: the names of the files want accepts
// and of the subdirectories to walk, each sorted. A directory below the
// root that holds .git gives neither. The listing is closed before any
// subdirectory is opened.
func (w *walker) read(d folder, rel string) (files, dirs []string, err error) {
	f, err := d.list()
	if err != nil {
		return nil, nil, fmt.Errorf("walk: read %s: %w", Quote(rel), bare(err))
	}
	defer f.Close()
	var l listing
	for {
		batch, err := f.ReadDir(walkBatch)
		if gitDir, berr := w.take(&l, batch, rel); berr != nil || gitDir {
			return nil, nil, berr
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("walk: read %s: %w", Quote(rel), bare(err))
		}
	}
	slices.Sort(l.files)
	slices.Sort(l.dirs)
	return l.files, l.dirs, nil
}

// listing is what read has taken of a directory so far: the files want
// accepts, the subdirectories to walk, and the bytes of their names.
type listing struct {
	files, dirs []string
	held        int
}

// take adds the entries of batch, read from the directory at rel, to l. It
// reports true when the directory holds .git and is below the root, so
// read gives neither files nor directories.
func (w *walker) take(l *listing, batch []fs.DirEntry, rel string) (bool, error) {
	for _, e := range batch {
		if gitDir, err := w.entry(l, e, rel); err != nil || gitDir {
			return gitDir, err
		}
	}
	return false, nil
}

// entry adds e, an entry of the directory at rel, to l, within the walk's
// limits, as take says.
func (w *walker) entry(l *listing, e fs.DirEntry, rel string) (bool, error) {
	if w.entries++; w.entries > w.limits.Entries {
		return false, fmt.Errorf("walk: the repository holds more than %d files and directories outside the directories errata passes over, the limit, and stopped in %s; name the files to read in files", w.limits.Entries, Quote(rel))
	}
	name := e.Name()
	if n := len(rel) + 1 + len(name); n > maxFileName {
		return false, fmt.Errorf("walk: %s is %d bytes long, over the limit of %d", Quote(slashpath.Join(rel, name)), n, maxFileName)
	}
	if name == ".git" && rel != "." {
		w.names -= l.held
		return true, nil
	}
	// ReadDir gives an entry's type as Lstat does, so a symlink is never a
	// directory here, whatever it points at.
	if e.IsDir() {
		return false, w.addDir(l, rel, name)
	}
	if w.want(rel, name) {
		l.files = append(l.files, name)
	}
	return false, nil
}

// addDir adds the subdirectory name of the directory at rel to the ones to
// walk, unless the walk passes over it, within the limit on the names
// waiting.
func (w *walker) addDir(l *listing, rel, name string) error {
	if skipped(rel, name) {
		return nil
	}
	if w.names += len(name); w.names > w.limits.Names {
		return fmt.Errorf("walk: the directories waiting to be walked have names of more than %d bytes in all, the limit, in %s; name the files to read in files", w.limits.Names, Quote(rel))
	}
	l.held += len(name)
	l.dirs = append(l.dirs, name)
	return nil
}
