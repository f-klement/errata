package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	slashpath "path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// pins accepts the name .pin.
func pins(_, name string) bool { return name == ".pin" }

// paths is Walk of root with l and want, as the path of each file visited.
func paths(root string, l WalkLimits, want func(dir, name string) bool) ([]string, error) {
	var out []string
	err := Walk(context.Background(), root, l, want, func(dir string, names []string) error {
		for _, n := range names {
			out = append(out, slashpath.Join(dir, n))
		}
		return nil
	})
	return out, err
}

// walk is Walk of root with l and pins, its paths joined by spaces.
func walk(t *testing.T, root string, l WalkLimits) (string, error) {
	t.Helper()
	got, err := paths(root, l, pins)
	return strings.Join(got, " "), err
}

// A walk returns each file want accepts, a directory's before its
// subdirectories', each by name, and enters none of SkippedDirs, nor a
// directory of witnesses spelt in another case, and enters a directory
// witness outside a directory .errata. Planted breaks: read without the
// SkippedDirs test, which returns a pin from each; skipped without
// check.WitnessesIn, which returned .Errata/WITNESS/w/.pin; every
// directory witness skipped in any case, which dropped witness/.pin.
func TestWalkOrderAndSkippedDirs(t *testing.T) {
	files := map[string]string{".pin": "", "b/.pin": "", "a/.pin": "", "a/x": "", "a/c/.pin": "", "a/c/d/.other": "", ".Errata/WITNESS/w/.pin": "", "a/.ERRATA/Witness/.pin": "",
		"witness/.pin": "", "a/witness/.pin": "", "errata/witness/.pin": ""}
	for name := range SkippedDirs {
		files[name+"/.pin"] = ""
		if name != ".git" { // a .git below the root passes over its directory
			files["a/"+name+"/.pin"] = ""
		}
	}
	var visited []string
	err := Walk(t.Context(), extracttest.Repo(t, files), DefaultWalk, pins, func(dir string, names []string) error {
		for _, n := range names {
			visited = append(visited, slashpath.Join(dir, n))
		}
		if len(names) == 0 {
			t.Errorf("%s visited with no files", dir)
		}
		return nil
	})
	if got := strings.Join(visited, " "); err != nil || got != ".pin a/.pin a/c/.pin a/witness/.pin b/.pin errata/witness/.pin witness/.pin" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A symlink to a directory is not entered; a symlink whose name want
// accepts is returned, for the Source to follow or refuse, wherever it
// points.
func TestWalkSymlinks(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"real/.pin": "", "outside/.pin": ""})
	repo := filepath.Join(root, "repo")
	extracttest.Symlink(t, "../real", filepath.Join(repo, "dir"))
	extracttest.Symlink(t, "../../outside/.pin", filepath.Join(repo, "out", ".pin"))
	got, err := walk(t, repo, DefaultWalk)
	if err != nil || got != "out/.pin" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A directory of more entries than one batch is read whole.
func TestWalkReadsAWholeDirectory(t *testing.T) {
	files := map[string]string{}
	for i := range walkBatch*2 + 1 {
		files["d"+strconv.Itoa(i)+"/.pin"] = ""
	}
	got, err := paths(extracttest.Repo(t, files), DefaultWalk, pins)
	if err != nil || len(got) != len(files) {
		t.Errorf("%d of %d, %v", len(got), len(files), err)
	}
}

// Each limit holds at its value and refuses one past it: entries counts
// every file and directory read, the skipped directories too but nothing
// in them, and depth the directories below the root. The planted breaks:
// the count of entries and the depth test each removed.
func TestWalkLimits(t *testing.T) {
	// a, a/b, a/b/.pin, c, node_modules: five entries; a/b is two deep.
	root := extracttest.Repo(t, map[string]string{"a/b/.pin": "", "c": "", "node_modules/x/y": ""})
	for _, c := range []struct {
		l    WalkLimits
		want string
	}{
		{WalkLimits{Entries: 5, Dirs: 2, Depth: 2, Names: 100}, ""},
		// Each limit exactly: five entries, two directories, two deep, and
		// one byte of names waiting at a time.
		{WalkLimits{Entries: 5, Dirs: 2, Depth: 2, Names: 1}, ""},
		{WalkLimits{Entries: 4, Dirs: 2, Depth: 2, Names: 100}, `walk: the repository holds more than 4 files and directories outside the directories errata passes over, the limit, and stopped in "a/b"; name the files to read in files`},
		// The directories entered: a and a/b.
		{WalkLimits{Entries: 5, Dirs: 1, Depth: 2, Names: 100}, `walk: the repository holds more than 1 directories outside the directories errata passes over, the limit, and stopped at "a/b"; name the files to read in files`},
		// The names waiting: a, 1 byte, at the root, then b below it.
		{WalkLimits{Entries: 5, Dirs: 2, Depth: 2, Names: 0}, `walk: the directories waiting to be walked have names of more than 0 bytes in all, the limit, in "."; name the files to read in files`},
		{WalkLimits{Entries: 5, Dirs: 2, Depth: 1, Names: 100}, `walk: "a/b" is nested more than 1 directories deep, the limit; name the files to read in files`},
	} {
		got, err := walk(t, root, c.l)
		switch {
		case c.want == "" && (err != nil || got != "a/b/.pin"):
			t.Errorf("%+v: %q, %v", c.l, got, err)
		case c.want != "" && (err == nil || err.Error() != c.want):
			t.Errorf("%+v: %v, want %q", c.l, err, c.want)
		}
	}
}

// deepTree makes 20 directories of 200 bytes, one inside the other, a path
// of 4019 bytes, and in the last one the file or directory last names. The
// directories are made through os.Root, since the whole path is past what
// one call may name.
func deepTree(t *testing.T, last string, dir bool) string {
	t.Helper()
	root := t.TempDir()
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		name := strings.Repeat("d", 200)
		if err := r.Mkdir(name, 0o750); err != nil {
			t.Fatal(err)
		}
		next, err := r.OpenRoot(name)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		r = next
	}
	if dir {
		err = r.Mkdir(last, 0o750)
	} else {
		err = r.WriteFile(last, nil, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return root
}

// A path of 4096 bytes is walked, and a longer one is refused, not passed
// over. Linux refuses a name over 255 bytes, so the paths are many
// directories. The planted breaks: the length test removed, and > as >=.
func TestWalkLongPaths(t *testing.T) {
	l := WalkLimits{Entries: 100, Dirs: 100, Depth: 100, Names: 1 << 20}
	pin := strings.Repeat("p", 76)
	got, err := paths(deepTree(t, pin, false), l, func(_, name string) bool { return name == pin })
	if err != nil || len(got) != 1 || len(got[0]) != maxFileName {
		t.Errorf("a path of %d bytes: %d found, %v", maxFileName, len(got), err)
	}
	_, err = walk(t, deepTree(t, strings.Repeat("e", 80), true), l)
	extracttest.WantError(t, err, "is 4100 bytes long, over the limit of 4096")
}

// A directory the walk cannot read is refused. Root reads every directory,
// so the test needs another user.
func TestWalkRefusesAnUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of mode 000")
	}
	root := extracttest.Repo(t, map[string]string{"a/.pin": ""})
	if err := os.Chmod(filepath.Join(root, "a"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "a"), 0o750) })
	_, err := walk(t, root, DefaultWalk)
	extracttest.WantError(t, err, `walk: read "a": permission denied`)
}

// A root that does not exist is refused.
func TestWalkRefusesAMissingRoot(t *testing.T) {
	_, err := walk(t, filepath.Join(t.TempDir(), "gone"), DefaultWalk)
	extracttest.WantError(t, err, "open the repository root: no such file or directory")
}

// The reference's table of the directories a walk passes over is SkippedDirs,
// row for row, so the list has one home and the reference cannot drift from
// it. The planted break: a directory added to SkippedDirs alone.
func TestSkippedDirsAreTheReferences(t *testing.T) {
	data, err := os.ReadFile("../../../docs/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(data), "| Directory | Why |\n|---|---|\n")
	if !ok {
		t.Fatal("the reference has no table of skipped directories")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	rows := map[string]string{}
	for line := range strings.SplitSeq(table, "\n") {
		name, why, _ := strings.Cut(strings.TrimPrefix(line, "| `"), "` | ")
		rows[name] = strings.TrimSuffix(why, " |")
	}
	if len(rows) != len(SkippedDirs) {
		t.Errorf("the reference lists %d directories, SkippedDirs %d", len(rows), len(SkippedDirs))
	}
	for name, why := range SkippedDirs {
		if rows[name] != why {
			t.Errorf("%s: the reference says %q, SkippedDirs %q", name, rows[name], why)
		}
	}
}

// A directory below the root that holds .git, a file for a submodule or a
// worktree and a directory for a repository of its own, is not entered: its
// pins are another project's. The root's own .git is the repository's;
// here it is no git directory, so as git's discovery finds no repository
// the walk asks no index. Planted breaks: read without the .git test; load
// reading the index of a root whose .git is no git directory, which
// refused the walk.
func TestWalkPassesOverNestedRepositories(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		".pin": "", ".git/HEAD": "", "sub/.git": "gitdir: ../.git/modules/sub\n", "sub/.pin": "",
		"nested/.git/HEAD": "", "nested/.pin": "", "nested/a/.pin": "", "own/.pin": "",
	})
	got, err := walk(t, root, DefaultWalk)
	if err != nil || got != ".pin own/.pin" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A directory that is no longer one when the walk opens it is refused: the
// test swaps a for a symlink out of the repository once the root is listed,
// which os.Root refuses to open, as root too. The planted break: read
// passing over a directory it cannot open.
func TestWalkRefusesADirectoryItCannotOpen(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"a/.pin": "", "x": ""})
	elsewhere := t.TempDir()
	swap := func(dir, name string) bool {
		if dir == "." && name == "x" {
			if err := os.RemoveAll(filepath.Join(root, "a")); err != nil {
				t.Fatal(err)
			}
			extracttest.Symlink(t, elsewhere, filepath.Join(root, "a"))
		}
		return name == ".pin"
	}
	_, err := paths(root, DefaultWalk, swap)
	extracttest.WantError(t, err, `walk: read "a": `)
}

// failingDir lists one batch of a directory, then fails.
type failingDir struct{ calls int }

func (f *failingDir) ReadDir(int) ([]fs.DirEntry, error) {
	if f.calls++; f.calls == 1 {
		return []fs.DirEntry{fs.FileInfoToDirEntry(fakeInfo(".pin"))}, nil
	}
	return nil, errors.New("input/output error")
}

func (*failingDir) Close() error { return nil }

// fakeInfo is a file's FileInfo, by name.
type fakeInfo string

func (n fakeInfo) Name() string     { return string(n) }
func (fakeInfo) Size() int64        { return 0 }
func (fakeInfo) Mode() fs.FileMode  { return 0 }
func (fakeInfo) ModTime() time.Time { return time.Time{} }
func (fakeInfo) IsDir() bool        { return false }
func (fakeInfo) Sys() any           { return nil }

// failingFolder is a directory whose listing fails (failingDir).
type failingFolder struct{}

func (failingFolder) list() (Listing, error)       { return &failingDir{}, nil }
func (failingFolder) enter(string) (folder, error) { return failingFolder{}, nil }
func (failingFolder) close()                       {}

// A directory whose listing fails partway is refused, not read as the
// entries before the failure. The planted break: read ending the listing at
// any error.
func TestWalkRefusesAListingThatFails(t *testing.T) {
	w := walker{limits: DefaultWalk, want: pins, visit: func(string, []string) error { return nil }}
	err := w.dir(failingFolder{}, ".", 0)
	extracttest.WantError(t, err, `walk: read ".": input/output error`)
}

// The walk holds the names of the directories it has still to walk, not
// their paths: 10000 directories below a path of 3000 bytes keep the heap
// in use under 8 MB, sampled inside the walk, where their paths alone are
// 30 MB. The planted break: read keeping each subdirectory's whole path.
// Its 10000 directories took 3.9 s under -race with coverage on the build
// node, so it runs in make slow.
func TestWalkHoldsNamesNotPaths(t *testing.T) {
	slowOnly(t)
	root := t.TempDir()
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	for range 15 {
		name := strings.Repeat("d", 200)
		if err := r.Mkdir(name, 0o750); err != nil {
			t.Fatal(err)
		}
		next, err := r.OpenRoot(name)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		r = next
	}
	for i := range 10000 {
		d := fmt.Sprintf("%05d", i)
		if err := r.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := r.WriteFile(d+"/f", nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = r.Close()
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	base, peak, calls := m.HeapAlloc, uint64(0), 0
	sample := func(string, string) bool {
		if calls++; calls%1000 == 0 {
			runtime.GC()
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapAlloc)
		}
		return false
	}
	if err := Walk(t.Context(), root, DefaultWalk, sample, func(string, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if calls != 10000 {
		t.Fatalf("want called %d times", calls)
	}
	if peak > base+8<<20 {
		t.Errorf("the heap in use rose %d bytes during the walk", peak-base)
	}
}

// DefaultWalk holds the values the reference's Limits rows give, so a limit
// raised or removed in one place and not the other fails here. The planted
// break: DefaultWalk unbounded, every limit 1 << 40.
func TestDefaultWalkIsTheReferences(t *testing.T) {
	data, err := os.ReadFile("../../../docs/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	row := func(name string) int {
		_, rest, ok := strings.Cut(string(data), "\n| "+name+" | ")
		if !ok {
			t.Fatalf("the reference has no Limits row %q", name)
		}
		cell, _, _ := strings.Cut(rest, " |")
		number, unit, _ := strings.Cut(cell, " ")
		n, err := strconv.Atoi(number)
		if err != nil {
			t.Fatalf("row %q: %v", name, err)
		}
		if unit == "MiB" {
			n <<= 20
		}
		return n
	}
	readme := WalkLimits{Entries: row("walk entries"), Dirs: row("walk directories"), Depth: row("walk depth"), Names: row("walk names")}
	if DefaultWalk != readme {
		t.Errorf("DefaultWalk is %+v, the reference's Limits rows say %+v", DefaultWalk, readme)
	}
}

// sparseWalkRepo is a repository of files, committed, with the sparse
// checkout git sparse-checkout set makes of args.
func sparseWalkRepo(t *testing.T, files map[string]string, args ...string) string {
	t.Helper()
	root := repo(t, files)
	git(t, root, "commit", "-q", "-m", "files")
	git(t, root, append([]string{"sparse-checkout", "set"}, args...)...)
	return root
}

// A walk in a sparse checkout is refused as unknown at a directory it
// reaches where the checkout leaves out what a walk of a clone reads: a
// directory the working tree lacks, at the top or below the root (cone,
// with and without a sparse index), one a sparse index lists as one entry
// that the working tree holds with an untracked file, one the working tree
// holds with a directory left out below it, and a file want accepts
// (non-cone), each
// named from the root. What is left out of a skipped directory, or a file
// want does not accept, leaves the walk as a clone's, and so does a file
// marked skip-worktree by hand that the working tree keeps. Planted breaks:
// Walk asking no index, which gave the pins the checkout keeps; the root's
// path below the top dropped from LeftIn's directory, which walked
// past b; missed
// taking every file, which refused a/other; missed taking a file want
// accepts whether or not the listing holds it, which refused the
// a/.pin marked by hand; missed taking every directory,
// which refused testdata; leftOut not asking about the directory itself,
// which walked the sparse index's b.
func TestAWalkRefusesWhatASparseCheckoutLeavesOut(t *testing.T) {
	files := map[string]string{
		"s/.pin": "", "s/a/.pin": "", "s/a/other": "", "s/b/.pin": "", "s/b/c/.pin": "", "s/d/.pin": "", "s/testdata/.pin": "",
	}
	refused := func(name, root, want string) {
		t.Helper()
		got, err := walk(t, root, DefaultWalk)
		extracttest.WantError(t, err, want)
		if err == nil {
			t.Errorf("%s: the walk gave %q, want it refused", name, got)
		}
	}
	for _, index := range []bool{false, true} {
		set := []string{"--cone", "s/a"}
		if index {
			set = append(set, "--sparse-index")
		}
		top := sparseWalkRepo(t, files, set...)
		want := map[bool]string{
			false: `walk: a clone holds "%[1]s" as a directory, and the sparse checkout leaves out "%[1]s/.pin" below it`,
			true:  `walk: the sparse checkout leaves out "%[1]s/", the directory that holds it, which git's sparse index lists as one entry`,
		}[index]
		refused("cone at the top", top, fmt.Sprintf(want, "s/b"))
		refused("cone below the top", filepath.Join(top, "s"), fmt.Sprintf(want, "b"))
	}
	// git keeps a directory it takes out that holds an untracked file.
	held := sparseWalkRepo(t, files, "--cone", "--sparse-index", "s/a", "s/d")
	if err := os.MkdirAll(filepath.Join(held, "s", "b"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, held, "s/b/untracked", "")
	refused("a sparse index's directory on disk", filepath.Join(held, "s"), `walk: the sparse checkout leaves out "b/", the directory that holds it, which git's sparse index lists as one entry`)
	kept := sparseWalkRepo(t, files, "--no-cone", "/*", "!/s/a/other", "!/s/testdata/")
	if got, err := walk(t, filepath.Join(kept, "s"), DefaultWalk); err != nil || got != ".pin a/.pin b/.pin b/c/.pin d/.pin" {
		t.Errorf("a file the walk does not want and a skipped directory left out: %q, %v; want every pin", got, err)
	}
	below := sparseWalkRepo(t, files, "--no-cone", "/*", "!/s/b/c/")
	refused("a directory left out below one on disk", filepath.Join(below, "s"), `walk: a clone holds "b/c" as a directory, and the sparse checkout leaves out "b/c/.pin" below it`)
	file := sparseWalkRepo(t, files, "--no-cone", "/*", "!/s/b/.pin")
	refused("a file the walk wants left out", filepath.Join(file, "s"), `walk: git marks "b/.pin" skip-worktree and the working tree does not hold it`)
	// git update-index --skip-worktree keeps a local edit out of git status.
	byHand := repo(t, files)
	git(t, byHand, "commit", "-q", "-m", "files")
	git(t, byHand, "update-index", "--skip-worktree", "s/a/.pin")
	if got, err := walk(t, filepath.Join(byHand, "s"), DefaultWalk); err != nil || got != ".pin a/.pin b/.pin b/c/.pin d/.pin" {
		t.Errorf("a file marked skip-worktree by hand and kept: %q, %v; want every pin", got, err)
	}
}

// Under GIT_DIR or GIT_WORK_TREE, a root that no .git holds may be the
// work tree of a repository elsewhere, whose sparse checkout errata cannot
// see, so a walk and a read that misses are refused there. Planted break:
// noRepository giving gitindex.ErrNoRepository whatever is set, which
// walked the root and gave a missing file.
func TestARootGitIsSteeredToIsRefused(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{".pin": ""})
	for _, v := range steeringVars {
		t.Run(v, func(t *testing.T) {
			t.Setenv(v, filepath.Join(t.TempDir(), "dotfiles.git"))
			why := v + " is set and no .git holds the root or a directory above it, so git may take a repository errata does not read"
			got, err := walk(t, root, DefaultWalk)
			extracttest.WantError(t, err, "walk: git's index, which says what a sparse checkout leaves out of the walk, cannot be read: "+why)
			if err == nil {
				t.Errorf("the walk gave %q", got)
			}
			_, err = Source{File: "gone", Limit: DefaultMaxBytes}.Stat(t.Context(), root)
			extracttest.WantError(t, err, "stat gone: it is not in the working tree, and git's index, which says whether a sparse checkout leaves it out, cannot be read: "+why)
		})
	}
}

// A walk of a root whose git index cannot be read is refused, since the
// index cannot say what a sparse checkout leaves out. Planted break: the
// index's error taken as no index, which walked it.
func TestAWalkRefusesWhereTheIndexCannotBeRead(t *testing.T) {
	root := repo(t, map[string]string{".pin": ""})
	writeFile(t, root, ".git/index", "not an index")
	got, err := walk(t, root, DefaultWalk)
	extracttest.WantError(t, err, "walk: git's index, which says what a sparse checkout leaves out of the walk, cannot be read: read git's index: it does not start with DIRC")
	if err == nil {
		t.Errorf("the walk gave %q", got)
	}
}
