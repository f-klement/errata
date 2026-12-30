package sent

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// files are the files of a request at paths, each holding its own path.
func files(paths ...string) []wire.File {
	out := make([]wire.File, len(paths))
	for i, p := range paths {
		out[i] = wire.File{Path: p, Data: []byte(p)}
	}
	return out
}

// index is files at paths, which Index takes.
func index(t *testing.T, paths ...string) *Files {
	t.Helper()
	x, err := Index(files(paths...))
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// The one cleaning rule: a file sent under ./, a doubled slash or a ..
// that stays inside is found under its clean name and keeps the path it
// was sent under; a lookup written so is cleaned the same way; a name in
// another case is another file unless the lookup folds. Planted breaks:
// Index keying the files by the path as sent; File looking up its
// argument as written; Fold returning a file only on an exact match.
func TestEachFileIsFoundUnderItsCleanName(t *testing.T) {
	x := index(t, "./src/a.toml", "src//b.toml", "src/../c.toml", "Src/D.toml")
	for name, sentAs := range map[string]string{
		"src/a.toml": "./src/a.toml", "./src/a.toml": "./src/a.toml", "src/./a.toml": "./src/a.toml",
		"src/b.toml": "src//b.toml", "c.toml": "src/../c.toml", "x/../c.toml": "src/../c.toml",
		"Src/D.toml": "Src/D.toml",
	} {
		f, ok := x.File(name)
		if !ok || f.Path != sentAs || string(f.Data) != sentAs {
			t.Errorf("File(%q) = %q, %v; want the file sent as %q", name, f.Path, ok, sentAs)
		}
	}
	for _, name := range []string{"src/d.toml", "src/A.toml", "a.toml", "src", ".", ""} {
		if f, ok := x.File(name); ok {
			t.Errorf("File(%q) = %q; want none, since no file of that name in that case was sent", name, f.Path)
		}
	}
	for name, want := range map[string]string{"src/d.toml": "Src/D.toml", "SRC/A.TOML": "./src/a.toml", "Src/D.toml": "Src/D.toml"} {
		if f, ok := x.Fold(name); !ok || f.Path != want {
			t.Errorf("Fold(%q) = %q, %v; want %q", name, f.Path, ok, want)
		}
	}
	if f, ok := x.Fold("src/e.toml"); ok {
		t.Errorf("Fold(%q) = %q; want none", "src/e.toml", f.Path)
	}
	if got, want := strings.Join(x.Names(), " "), "src/a.toml src/b.toml c.toml Src/D.toml"; got != want {
		t.Errorf("Names() = %s, want %s, the clean names in the request's order", got, want)
	}
}

// Has is whether File finds a file, in any spelling path.Clean makes the
// name of, and in no other case. Planted break: Has reporting true for a
// name the request does not hold.
func TestHasIsWhetherFileFindsIt(t *testing.T) {
	x := index(t, "./src/a.toml", "B.toml")
	for name, want := range map[string]bool{
		"src/a.toml": true, "src//./a.toml": true, "x/../B.toml": true,
		"b.toml": false, "src": false, "src/c.toml": false, "": false,
	} {
		if got := x.Has(name); got != want {
			t.Errorf("Has(%q) = %v, want %v", name, got, want)
		}
	}
}

// Names is a slice of the caller's own: changing it changes neither a
// later Names nor a lookup. Planted break: Names returning the index's
// own slice.
func TestNamesIsTheCallersOwn(t *testing.T) {
	x := index(t, "a.toml", "b.toml")
	n := x.Names()
	n[0] = "c.toml"
	if got := strings.Join(x.Names(), " "); got != "a.toml b.toml" {
		t.Errorf("Names() after a caller changed an earlier one = %s, want a.toml b.toml", got)
	}
	if !x.Has("a.toml") || x.Has("c.toml") {
		t.Errorf("a caller's change to Names() changed a lookup")
	}
}

// Of two names that differ in case alone, Fold takes the exact one, and
// for any other spelling the later in the request. Planted break: Fold
// keeping the first name of each folded key.
func TestFoldPrefersTheExactNameThenTheLater(t *testing.T) {
	x := index(t, "a.props", "A.props")
	for name, want := range map[string]string{"a.props": "a.props", "A.props": "A.props", "A.PROPS": "A.props"} {
		if f, _ := x.Fold(name); f.Path != want {
			t.Errorf("Fold(%q) = %q, want %q", name, f.Path, want)
		}
	}
}

// A path relative to a file's directory is cleaned as errata cleans the
// paths it sends; one that starts at / or whose .. names climb above the
// top is outside the repository, whatever it would name below. Planted
// breaks: Name passing a leading /; Name passing a path that climbs to
// .. or below it; Name refusing a .. that stays inside.
func TestNameCleansAPathAndRefusesOneOutside(t *testing.T) {
	for _, c := range []struct{ dir, written, want string }{
		{".", "a.toml", "a.toml"},
		{"", "a.toml", "a.toml"},
		{"src", "./a.toml", "src/a.toml"},
		{"src", "x//a.toml", "src/x/a.toml"},
		{"src/x", "../a.toml", "src/a.toml"},
		{"src", "../a.toml", "a.toml"},
		{"src", "x/", "src/x"},
		{"src", "", "src"},
		{"src", "A.toml", "src/A.toml"},
	} {
		got, err := Name(c.dir, c.written)
		if err != nil || got != c.want {
			t.Errorf("Name(%q, %q) = %q, %v; want %q", c.dir, c.written, got, err, c.want)
		}
	}
	for _, c := range []struct{ dir, written string }{
		{".", "/a.toml"}, {"src", "/src/a.toml"}, {"src", "//a.toml"},
		{".", "../a.toml"}, {"src", "../../a.toml"}, {"src", "x/../../.."}, {".", ".."},
	} {
		_, err := Name(c.dir, c.written)
		var out *Outside
		if !errors.As(err, &out) || out.Path != c.written {
			t.Errorf("Name(%q, %q): %v; want an *Outside error naming %q", c.dir, c.written, err, c.written)
			continue
		}
		if want := `the path "` + c.written + `" names a file outside the repository, which errata never reads`; err.Error() != want {
			t.Errorf("Name(%q, %q): %q, want %q", c.dir, c.written, err, want)
		}
	}
}

// Resolve is the file a relative path names, an *Outside error for one
// outside the repository, and a *NotSent error naming the clean name of
// one the request does not hold. Planted breaks: Resolve looking the
// path up as written; Resolve returning no error for a path not sent.
func TestResolveFindsTheFileOrSaysWhyNot(t *testing.T) {
	x := index(t, "src/a.toml", "b.toml")
	for _, c := range []struct{ dir, written, want string }{{"src", "a.toml", "src/a.toml"}, {"src", "../b.toml", "b.toml"}, {"src/x", ".//../a.toml", "src/a.toml"}} {
		f, err := x.Resolve(c.dir, c.written)
		if err != nil || f.Path != c.want {
			t.Errorf("Resolve(%q, %q) = %q, %v; want %q", c.dir, c.written, f.Path, err, c.want)
		}
	}
	_, err := x.Resolve("src", "./x/../c.toml")
	var ns *NotSent
	if !errors.As(err, &ns) || err.Error() != "src/c.toml, which the entry does not send" {
		t.Errorf("Resolve of a file not sent: %v; want a *NotSent error naming src/c.toml", err)
	}
	_, err = x.Resolve("src", "../../b.toml")
	var out *Outside
	if !errors.As(err, &out) {
		t.Errorf("Resolve of a path outside: %v; want an *Outside error", err)
	}
}

// Index refuses a path that starts at /, which errata never sends and an
// upward walk from would never reach the top, and two paths that clean to
// one name, either of which a lookup would have to choose. Planted
// breaks: Index taking an absolute path; Index keeping the later of two
// files of one clean name.
func TestIndexRefusesAnAbsolutePathAndOneNameTwice(t *testing.T) {
	for paths, want := range map[string]string{
		"/a.csproj":           "/a.csproj: an absolute path, and errata sends each file's path from the top of the repository",
		"b /etc/x":            "/etc/x: an absolute path, and errata sends each file's path from the top of the repository",
		"src/a ./src/a":       "src/a and ./src/a name one file, src/a, and errata sends each file once",
		"src//a b src/x/../a": "src//a and src/x/../a name one file, src/a, and errata sends each file once",
	} {
		_, err := Index(files(strings.Fields(paths)...))
		if err == nil || err.Error() != want {
			t.Errorf("Index(%s): %v; want %q", paths, err, want)
		}
	}
	x := index(t, "a", "A")
	if got := len(x.Names()); got != 2 {
		t.Errorf("Index(a, A) holds %d names; two names that differ in case are two files", got)
	}
	if x := index(t); len(x.Names()) != 0 {
		t.Errorf("Index of no files holds %v", x.Names())
	}
}

// Up is the directory and each above it, nearest first, ending at the
// top, and at / for a path that starts there. Planted breaks: Up leaving
// out the directory itself; Up stopping before the top.
func TestUpWalksToTheTop(t *testing.T) {
	for dir, want := range map[string]string{
		"a/b/c": "a/b/c a/b a .", "a": "a .", ".": ".", "": ".", "./a//b/": "a/b a .", "/a": "/a /",
	} {
		if got := strings.Join(Up(dir), " "); got != want {
			t.Errorf("Up(%q) = %s, want %s", dir, got, want)
		}
	}
}

// Request indexes a request's files as Index does and holds its not_dirs:
// NotDir finds each under any spelling path.Clean makes of it, and no
// other path, a file sent included; FoldNotDir finds it in another case
// too, the exact one first. Planted breaks: Request dropping not_dirs;
// NotDir not cleaning its argument; FoldNotDir not folding; FoldNotDir
// preferring the folded entry to an exact one.
func TestARequestsNotDirsAreFoundAsItsFilesAre(t *testing.T) {
	req := wire.ExtractRequest{Protocol: wire.Protocol7, Files: files("env/main.jsonnet"), NotDirs: []string{"lib", "env/a", "LIB"}}
	x, err := Request(req)
	if err != nil {
		t.Fatal(err)
	}
	if !x.Has("env/main.jsonnet") {
		t.Fatal("Request dropped the files")
	}
	for name, want := range map[string]bool{"lib": true, "./lib": true, "env/x/../a": true, "LIB": true, "Lib": false, "env": false, "env/main.jsonnet": false} {
		if got := x.NotDir(name); got != want {
			t.Errorf("NotDir(%q) = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]string{"lib": "lib", "LIB": "LIB", "Lib": "LIB", "ENV/A": "env/a", "./env/A": "env/a", "env": ""} {
		got, ok := x.FoldNotDir(name)
		if got != want || ok != (want != "") {
			t.Errorf("FoldNotDir(%q) = %q, %v, want %q", name, got, ok, want)
		}
	}
	if _, err := Request(wire.ExtractRequest{Files: files("/abs")}); err == nil {
		t.Error("Request took a file Index refuses")
	}
}

// Request holds a request's dirs apart from its not_dirs: Dir finds each
// under any spelling path.Clean makes of it, and no other path, a path of
// not_dirs and a file sent included. Planted breaks: Request dropping
// dirs; Dir not cleaning its argument; Dir reading not_dirs.
func TestARequestsDirsAreFoundApartFromItsNotDirs(t *testing.T) {
	req := wire.ExtractRequest{Protocol: wire.Protocol8, Files: files("m/a.cue"), NotDirs: []string{"lib"}, Dirs: []string{"m/cue.mod", "cue.mod"}}
	x, err := Request(req)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"m/cue.mod": true, "./m/x/../cue.mod": true, "cue.mod": true, "CUE.MOD": false, "lib": false, "m/a.cue": false, "m": false} {
		if got := x.Dir(name); got != want {
			t.Errorf("Dir(%q) = %v, want %v", name, got, want)
		}
	}
	if x.NotDir("cue.mod") {
		t.Error("a path of dirs reads as one of not_dirs")
	}
}
