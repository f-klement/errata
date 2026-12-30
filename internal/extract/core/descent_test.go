package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// descend is a Descent of a Reader of root, both closed when t ends.
func descend(t *testing.T, root string) (*Reader, *Descent) {
	t.Helper()
	r, err := OpenReader(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	w := r.Descend()
	t.Cleanup(func() { w.Close(); r.Close() })
	return r, w
}

// A descent looks at a name from the directory that holds it, by that
// directory's resolved path: a link in d to ../other lands in other, a
// directory and a file land where they are, a link out of the repository is
// refused and a dangling one is not there. A listing of where the link
// lands is what it holds. Planted breaks: Look starting the route at the
// root, which found no l there; Look giving the path as it was named,
// which said d/l.
func TestADescentLooksFromTheDirectory(t *testing.T) {
	root := repo(t, map[string]string{"d/a.x": "", "d/sub/f": "", "other/o.x": "", "other/p.x": ""})
	extracttest.Symlink(t, "../other", filepath.Join(root, "d", "l"))
	extracttest.Symlink(t, t.TempDir(), filepath.Join(root, "d", "out"))
	extracttest.Symlink(t, "nowhere", filepath.Join(root, "d", "dang"))
	_, w := descend(t, root)
	for _, c := range []struct {
		name, rel string
		dir       bool
	}{{"l", "other", true}, {"sub", "d/sub", true}, {"a.x", "d/a.x", false}} {
		info, rel, err := w.Look("d", c.name)
		if err != nil || rel != c.rel || info.IsDir() != c.dir {
			t.Errorf("%s: %v, %q, %v; want %q, a directory %v", c.name, info, rel, err, c.rel, c.dir)
		}
	}
	_, _, err := w.Look("d", "out")
	extracttest.WantError(t, err, "stat d/out: a symlink leads outside the repository")
	if _, _, err := w.Look("d", "dang"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dang: %v; want not there", err)
	}
	left := DefaultWalk.Entries
	if got, err := w.Matching("other", func(string) bool { return true }, &left); err != nil || !slices.Equal(got, []string{"o.x", "p.x"}) {
		t.Errorf("other: %q, %v", got, err)
	}
}

// A descent holds open every directory of the path it stands in, past the
// maxChain a Reader holds, so a look 70 deep is one lookup, and it holds
// them apart from the Reader's, which a read between looks would move;
// Close closes them. Planted breaks: the descent's limit at maxChain,
// which held 64; the descent sharing the Reader's chain, which the Reader
// then held too; Close leaving them open.
func TestADescentHoldsADeepPathOpen(t *testing.T) {
	root := repo(t, map[string]string{strings.Repeat("d/", 70) + "z.x": ""})
	r, w := descend(t, root)
	at := "."
	for range 70 {
		_, rel, err := w.Look(at, "d")
		if err != nil {
			t.Fatal(err)
		}
		at = rel
	}
	left := DefaultWalk.Entries
	if got, err := w.Matching(at, func(string) bool { return true }, &left); err != nil || !slices.Equal(got, []string{"z.x"}) {
		t.Fatalf("the deepest directory: %q, %v", got, err)
	}
	if n := heldOpen(w.t.dirs); n != 70 {
		t.Errorf("the descent holds %d directories open, want 70", n)
	}
	if n := heldOpen(r.t.dirs); n != 0 {
		t.Errorf("the reader holds %d directories open, want none", n)
	}
	w.Close()
	if n := heldOpen(w.t.dirs); n != 0 {
		t.Errorf("the descent holds %d directories open after Close, want none", n)
	}
}

// On a witness a descent lists what git's index lists, as Matching does,
// and a look at a directory the disk lost is refused, as a read in it is.
// Planted break: folderAt reading the disk on a witness, which listed u.x
// and no gone.
func TestADescentOnAWitnessListsTheIndex(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{
		".errata/witness/w/a.x":      "a",
		".errata/witness/w/gone/c.x": "c",
	})
	fixture := filepath.Join(root, ".errata", "witness", "w")
	if err := os.RemoveAll(filepath.Join(fixture, "gone")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, fixture, "u.x", "u")
	held, err := os.OpenRoot(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, err := OnFixture(check.OnWitness(t.Context(), root), fixture, held)
	if err != nil {
		t.Fatal(err)
	}
	r, err := OpenReader(ctx, fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w := r.Descend()
	defer w.Close()
	left := DefaultWalk.Entries
	if got, err := w.Matching(".", func(string) bool { return true }, &left); err != nil || !slices.Equal(got, []string{"a.x", "gone"}) {
		t.Errorf("the fixture's top: %q, %v", got, err)
	}
	_, _, err = w.Look(".", "gone")
	extracttest.WantError(t, err, "gone is a directory in git's index below the fixture, and the disk does not hold it as one")
}

// CheckDir refuses a directory's path where CheckSource refuses a file's,
// and names a directory, as CheckSource names a file. Planted break:
// checkPath writing file whatever its noun, which named the directory a
// file.
func TestCheckDirNamesADirectory(t *testing.T) {
	extracttest.WantError(t, CheckDir("k", "a\x01"), "k: directory "+Quote("a\x01")+` holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on; rename the directory`)
	extracttest.WantError(t, CheckDir("k", ""), "k: directory is required")
	_, err := CheckSource("k", "a\x01", 0)
	extracttest.WantError(t, err, "k: file "+Quote("a\x01")+` holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on; rename the file`)
}

// Past its limit a descent closes the shallowest directories it holds and
// keeps the deepest open, and lists and looks in them still. Planted
// break: open closing none past the limit, which held 5.
func TestADescentPastItsLimitHoldsTheDeepest(t *testing.T) {
	root := repo(t, map[string]string{"a/b/c/d/e/z.x": ""})
	_, w := descend(t, root)
	w.t.dirs.most = 2
	at := "."
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		_, rel, err := w.Look(at, n)
		if err != nil {
			t.Fatal(err)
		}
		at = rel
	}
	left := DefaultWalk.Entries
	if got, err := w.Matching(at, func(string) bool { return true }, &left); err != nil || !slices.Equal(got, []string{"z.x"}) {
		t.Errorf("a/b/c/d/e: %q, %v", got, err)
	}
	if n := heldOpen(w.t.dirs); n != 2 || w.t.dirs.roots[3] == nil || w.t.dirs.roots[4] == nil {
		t.Errorf("the descent holds %d directories open, want the deepest 2: %v", n, w.t.dirs.roots)
	}
}

// A chain finds a held directory by the path it joins, so a part closed
// is cut from that path too: after looks in a/b and a/c, the chain holds a
// and a/c, and a look in a/b/c goes down a/b again, not into a/c. Planted
// break: truncate keeping the joined path, which looked for z.x in a/c.
func TestAChainForgetsTheDirectoriesItCloses(t *testing.T) {
	root := repo(t, map[string]string{"a/b/x.x": "b", "a/c/y.x": "c", "a/b/c/z.x": "z"})
	_, w := descend(t, root)
	for _, f := range []struct{ dir, name string }{{"a/b", "x.x"}, {"a/c", "y.x"}, {"a/b/c", "z.x"}} {
		if _, rel, err := w.Look(f.dir, f.name); err != nil || rel != f.dir+"/"+f.name {
			t.Errorf("%s in %s: %q, %v", f.name, f.dir, rel, err)
		}
	}
}

// heldOpen is how many directories c holds open.
func heldOpen(c *chain) int {
	n := 0
	for _, r := range c.roots {
		if r != nil {
			n++
		}
	}
	return n
}

// A descent's listing of a directory that is not there, or of one below a
// file, is refused as nothing there, a directory a later listing opens
// again; one beside them still lists. Planted break: folderAt giving the
// root's folder where the rest of the path cannot be opened, which listed
// the root.
func TestADescentRefusesAListingOfNothingThere(t *testing.T) {
	root := repo(t, map[string]string{"a/f.x": "f", "a/b/g.x": "g"})
	_, w := descend(t, root)
	for _, dir := range []string{"a/nope", "a/f.x/b", "a/nope/b"} {
		left := DefaultWalk.Entries
		if got, err := w.Matching(dir, func(string) bool { return true }, &left); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %q, %v; want nothing there", dir, got, err)
		}
	}
	left := DefaultWalk.Entries
	if got, err := w.Matching("a/b", func(string) bool { return true }, &left); err != nil || !slices.Equal(got, []string{"g.x"}) {
		t.Errorf("a/b: %q, %v", got, err)
	}
}
