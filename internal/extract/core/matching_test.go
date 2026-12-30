package core

import (
	"context"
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

// matching is r.Matching of dir in a Reader of root under ctx, with the
// names that hold sub matched and the limit of a walk.
func matching(t *testing.T, ctx context.Context, root, dir, sub string) ([]string, error) {
	t.Helper()
	r, err := OpenReader(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	left := DefaultWalk.Entries
	return r.Matching(dir, func(n string) bool { return strings.Contains(n, sub) }, &left)
}

// Matching lists the names of a directory that match accepts, files and
// directories alike, sorted by their bytes, through a link inside the
// repository. A directory that is not there, or is a file, reads as not
// there, and one through a link out of the repository is refused. Planted
// breaks: the names left unsorted; match ignored, which gave every name;
// the type check dropped, which listed a file as a directory.
func TestMatchingListsWhatADirectoryHolds(t *testing.T) {
	root := repo(t, map[string]string{"d/b.x": "", "d/a.x": "", "d/c.y": "", "d/sub.x/f": "", "f.x": ""})
	extracttest.Symlink(t, "d", filepath.Join(root, "link"))
	extracttest.Symlink(t, t.TempDir(), filepath.Join(root, "out"))
	for _, dir := range []string{"d", "link"} {
		if got, err := matching(t, t.Context(), root, dir, ".x"); err != nil || !slices.Equal(got, []string{"a.x", "b.x", "sub.x"}) {
			t.Errorf("%s: %q, %v", dir, got, err)
		}
	}
	for _, dir := range []string{"gone", "f.x", "f.x/y"} {
		if got, err := matching(t, t.Context(), root, dir, ""); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %q, %v; want a directory that is not there", dir, got, err)
		}
	}
	_, err := matching(t, t.Context(), root, "out", "")
	extracttest.WantError(t, err, "list out: a symlink leads outside the repository")
}

// The listings of one caller read at most the entries it gives them,
// counted across listings, and one that would read more is refused, not
// cut short. Planted break: the count dropped, which listed every entry.
func TestMatchingIsBounded(t *testing.T) {
	root := repo(t, map[string]string{"a/1": "", "a/2": "", "b/3": ""})
	r, err := OpenReader(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	left := 2
	all := func(string) bool { return true }
	if got, err := r.Matching("a", all, &left); err != nil || len(got) != 2 || left != 0 {
		t.Fatalf("a: %q, %v, %d left", got, err, left)
	}
	_, err = r.Matching("b", all, &left)
	extracttest.WantError(t, err, "list b: the directories listed hold more than 1000000 entries, the limit of a walk of the repository")
	if _, err := r.Matching("b", all, new(1)); err != nil {
		t.Errorf("b with one entry left: %v", err)
	}
}

// A listing in a sparse checkout is refused where the checkout leaves out
// a name match accepts, since a clone holds it: a directory the working
// tree lacks (cone, with and without a sparse index), a file git marks
// skip-worktree in a directory the working tree holds, and a directory a
// sparse index lists as one entry that the disk holds with an untracked
// file. A name left out that match does not accept leaves the listing as
// it is. A listing where git's index cannot be read is refused. Planted
// breaks: Matching asking no index, which listed what the checkout keeps;
// leftInError passing a name left out that match accepts; leftAtError not
// asked of the directory itself; the index's error taken as no index.
func TestMatchingRefusesWhatASparseCheckoutLeavesOut(t *testing.T) {
	files := map[string]string{"p/App.csproj": "", "p/keep/x": "", "p/obj/App.csproj.nuget.g.props": ""}
	for _, index := range []bool{false, true} {
		set := []string{"--cone", "p/keep"}
		want := `list p: a clone holds "p/obj" as a directory, and the sparse checkout leaves out "p/obj/App.csproj.nuget.g.props" below it`
		if index {
			set = append(set, "--sparse-index")
			want = `list p: the sparse checkout leaves out "p/obj/", the directory that holds it, which git's sparse index lists as one entry`
		}
		root := sparseWalkRepo(t, files, set...)
		_, err := matching(t, t.Context(), root, "p", "obj")
		extracttest.WantError(t, err, want)
		if got, err := matching(t, t.Context(), root, "p", ".csproj"); err != nil || !slices.Equal(got, []string{"App.csproj"}) {
			t.Errorf("sparse index %v: a name not left out: %q, %v", index, got, err)
		}
	}
	file := sparseWalkRepo(t, files, "--no-cone", "/*", "!/p/obj/App.csproj.nuget.g.props")
	if err := os.MkdirAll(filepath.Join(file, "p", "obj"), 0o750); err != nil {
		t.Fatal(err)
	}
	_, err := matching(t, t.Context(), file, "p/obj", ".props")
	extracttest.WantError(t, err, `list p/obj: git marks "p/obj/App.csproj.nuget.g.props" skip-worktree and the working tree does not hold it`)
	held := sparseWalkRepo(t, files, "--cone", "--sparse-index", "p/keep")
	if err := os.MkdirAll(filepath.Join(held, "p", "obj"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, held, "p/obj/untracked", "")
	_, err = matching(t, t.Context(), held, "p/obj", "")
	extracttest.WantError(t, err, `list p/obj: the sparse checkout leaves out "p/obj/", the directory that holds it`)
	bad := repo(t, map[string]string{"p/a": ""})
	writeFile(t, bad, ".git/index", "not an index")
	_, err = matching(t, t.Context(), bad, "p", "")
	extracttest.WantError(t, err, "list p: git's index, which says what a sparse checkout leaves out of the directory, cannot be read")
}

// On a witness a listing is what git's index lists in the fixture: a
// directory the disk lost is listed as the clone holds it, and an untracked
// file is not listed; a listing of the lost directory is refused, as a read
// in it is, since the clone holds what the disk does not. Planted break:
// Matching reading the disk on a witness (diskDir{t.Root} for t.top()), which
// listed u.x and no gone.
func TestMatchingOnAWitnessListsTheIndex(t *testing.T) {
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
	if got, err := matching(t, ctx, fixture, ".", ""); err != nil || !slices.Equal(got, []string{"a.x", "gone"}) {
		t.Errorf("the fixture's top: %q, %v", got, err)
	}
	_, err = matching(t, ctx, fixture, "gone", "")
	extracttest.WantError(t, err, "list gone: gone is a directory in git's index below the fixture, and the disk does not hold it as one")
}

// A listing that fails partway is refused, not read as the entries before
// the failure. Planted break: listIn ending the listing at any error.
func TestMatchingRefusesAListingThatFails(t *testing.T) {
	left := DefaultWalk.Entries
	got, err := listIn(failingFolder{}, "d", func(string) bool { return true }, &left)
	if err == nil {
		t.Fatalf("listed %q, want the listing refused", got)
	}
	extracttest.WantError(t, err, "input/output error")
}

// A file git marks skip-worktree that the working tree holds all the same,
// as in a sparse checkout whose file was put back, is listed and does not
// refuse the listing: the disk holds what a clone holds. Planted break:
// leftInError asking leftOutError of a name the listing holds.
func TestMatchingListsASkippedFileTheDiskHolds(t *testing.T) {
	files := map[string]string{"p/obj/a.props": "", "p/obj/b.props": ""}
	root := sparseWalkRepo(t, files, "--no-cone", "/*", "!/p/obj/a.props")
	writeFile(t, root, "p/obj/a.props", "")
	if got, err := matching(t, t.Context(), root, "p/obj", ".props"); err != nil || !slices.Equal(got, []string{"a.props", "b.props"}) {
		t.Errorf("%q, %v", got, err)
	}
}
