package cue

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// treeOf is the tree of a request holding names, for an entry in dir with
// imports.
func treeOf(t *testing.T, dir string, imports []string, names ...string) *tree {
	t.Helper()
	var pairs []string
	for _, n := range names {
		pairs = append(pairs, n, "")
	}
	x, err := sent.Index(files(pairs...))
	if err != nil {
		t.Fatal(err)
	}
	return newTree(x, spec{imports: imports}, dir)
}

// sentRequest is the index of a request of fs with notDirs.
func sentRequest(fs []wire.File, notDirs ...string) (*sent.Files, error) {
	return sent.Request(wire.ExtractRequest{Protocol: wire.Protocol7, Files: fs, NotDirs: notDirs})
}

// what is how the tree answers a stat of name: "file", "dir", "missing",
// or the error of what it cannot answer.
func what(tr *tree, name string) string {
	info, err := fs.Stat(tr, name)
	var nl *notLooked
	switch {
	case err == nil && info.IsDir():
		return "dir"
	case err == nil:
		return "file"
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	case errors.As(err, &nl):
		return "unlooked " + nl.dir
	}
	return "error " + err.Error()
}

// The tree answers only what errata looked at: a file it sent, a file of a
// pattern or a name it searched for as missing, a directory it listed or
// that holds a file it sent, and nothing else. A cue.mod in a listed
// directory that holds no file sent, and a package below a module's
// cue.mod/gen, usr or pkg that holds none, are missing, since no search
// can look at them. Planted break: lookedFor taking every path it cannot
// answer as missing.
func TestTheTreeAnswersOnlyWhatErrataLookedAt(t *testing.T) {
	tr := treeOf(t, "m/app", []string{"m/lib"}, "m/app/main.cue", "m/cue.mod/module.cue", "m/lib/lib.cue", "m/lib/sub/deep.cue")
	for _, c := range []struct{ name, want string }{
		{"m/app/main.cue", "file"},
		{"m/app/other.cue", "missing"},
		{"m/other.cue", "missing"},
		{"other.cue", "missing"},
		{"m/app", "dir"},
		{"m", "dir"},
		{".", "dir"},
		{"m/cue.mod", "dir"},
		{"m/app/cue.mod", "missing"},
		{"cue.mod", "missing"},
		{"m/app/cue.mod/module.cue", "missing"},
		{"m/cue.mod/module.cue", "file"},
		{"m/cue.mod/local-module.cue", "missing"},
		{"m/cue.mod/pkg/ex.com/x", "missing"},
		{"m/cue.mod/gen/k8s.io/api", "missing"},
		{"m/lib/cue.mod/module.cue", "missing"},
		{"m/lib/sub", "dir"},
		{"m/lib/sub/deep.cue", "file"},
		{"m/lib/sub/more.cue", "unlooked m/lib/sub"},
		{"m/other", "unlooked m/other"},
		{"m/other/cue.mod/module.cue", "unlooked m/other"},
		{"m/app/data.json", "unlooked m/app/data.json"},
	} {
		if got := what(tr, c.name); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// A directory errata listed lists the files errata sent there and the
// directories that hold one, sorted; one it did not list, though it holds
// a file sent, it cannot list. Planted break: ReadDir listing a directory
// that only holds a file sent, which left out what errata never looked
// for.
func TestADirectoryListsWhatErrataSentThere(t *testing.T) {
	tr := treeOf(t, "m/app", []string{"m/lib"}, "m/app/main.cue", "m/app/b.cue", "m/cue.mod/module.cue", "m/lib/lib.cue", "m/lib/sub/deep.cue")
	var got []string
	entries, err := fs.ReadDir(tr, "m")
	for _, e := range entries {
		got = append(got, e.Name()+map[bool]string{true: "/"}[e.IsDir()])
	}
	if err != nil || strings.Join(got, " ") != "app/ cue.mod/ lib/" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := fs.ReadDir(tr, "m/lib/sub"); !strings.Contains(err.Error(), "errata did not look at m/lib/sub") {
		t.Fatalf("got %v, want m/lib/sub unlooked", err)
	}
	if _, err := fs.ReadDir(tr, "m/app/main.cue"); err == nil {
		t.Fatal("a file listed as a directory")
	}
	data, err := fs.ReadFile(tr, "m/app/main.cue")
	if err != nil || len(data) != 0 {
		t.Fatalf("got %q, %v", data, err)
	}
	if _, err := fs.ReadFile(tr, "m/app"); err == nil {
		t.Fatal("a directory read as a file")
	}
	if _, err := tr.Open("/m/app"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("got %v, want an invalid path", err)
	}
}

// A path errata looked for that the repository holds in another case
// alone is unknown, naming the file the repository holds. Planted break:
// lookedFor taking a folded path as missing.
func TestAPathInAnotherCaseIsUnknown(t *testing.T) {
	tr := treeOf(t, "m/app", nil, "m/app/main.cue", "m/cue.mod/Module.cue")
	_, err := fs.Stat(tr, "m/cue.mod/module.cue")
	if err == nil || !strings.Contains(err.Error(), "the repository holds m/cue.mod/Module.cue, which differs from it in case alone") {
		t.Fatalf("got %v", err)
	}
}
