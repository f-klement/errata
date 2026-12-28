package cue

import (
	"strings"
	"testing"

	"cuelang.org/go/cue/parser"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The guard parses only a source the loader gives it: the parser reads a
// file it is given none for from the machine, by name. Planted break:
// parse without its check, which read this package's own load.go.
func TestTheGuardParsesNoFileOfTheMachine(t *testing.T) {
	g := &guard{files: map[string]parsed{}}
	if _, err := g.parse("load.go", nil, parser.NewConfig()); err == nil || !strings.Contains(err.Error(), "errata reads no file of the machine") {
		t.Fatalf("got %v, want the parse refused", err)
	}
	if f, err := g.parse("x.cue", []byte{}, parser.NewConfig()); err != nil || f == nil {
		t.Fatalf("got %v, want an empty source parsed", err)
	}
}

// What the guard records of a file is what its parses saw together,
// whichever order the loader parses it in: a parse of the imports alone
// sees the file's @if, and only the whole file's sees a field's @embed.
// Planted break: a later parse replacing an earlier one that saw more.
func TestTheGuardRecordsEveryParseOfAFile(t *testing.T) {
	src := []byte("@if(debug)\n\npackage p\n\nv: _ @embed(file=\"x.json\")\n")
	whole, head := parser.NewConfig(), parser.NewConfig().Apply(parser.ImportsOnly)
	for _, order := range [][]parser.Config{{whole, head}, {head, whole}} {
		g := &guard{files: map[string]parsed{}}
		for _, cfg := range order {
			if _, err := g.parse("x.cue", src, cfg); err != nil {
				t.Fatal(err)
			}
		}
		p, _ := g.file("x.cue")
		if p.pkg != "p" || p.tagged != "@if(debug)" || p.refused == nil || !strings.Contains(p.refused.Error(), "@embed") {
			t.Errorf("got %+v, want package p, tagged by @if(debug) and refused for @embed", p)
		}
	}
}

// shapeOf is the cells of an extract of spec over fs, with the request's
// not_dirs given.
func shapeOf(t *testing.T, spec string, notDirs []string, fs ...wire.File) []string {
	t.Helper()
	return cells(ext.WithNotDirs(notDirs...).Extract(t, spec, fs...))
}

// A cue.mod that is a file, which errata's search names in not_dirs, is
// the module's root for the cue command: with no module.cue, a module of
// no name, whose files above the entry's directory belong to the package
// and which offers no import. Planted break: Open taking a path of
// not_dirs as missing, which read the package as one outside any module.
func TestACueModThatIsAFileIsTheRoot(t *testing.T) {
	fs := files("m/env/main.cue", "package cfg\n\na: 1\n", "m/top.cue", "package cfg\n\nb: 2\n")
	want(t, shapeOf(t, specOf("b", opts{}), []string{"m/cue.mod"}, fs...), "m/top.cue:3=2")
	// In the entry's directory it is the root there, so nothing above
	// belongs to the package.
	own := files("m/env/main.cue", "package cfg\n\na: 1\n")
	want(t, shapeOf(t, specOf("[*]", opts{}), []string{"m/env/cue.mod"}, own...), "m/env/main.cue:3=1 key a")
	lib := files("m/env/main.cue", "package cfg\n\nimport \"ex.com/m/lib\"\n\na: lib.n\n", "m/lib/lib.cue", "package lib\n\nn: 7\n")
	wantContains(t, shapeOf(t, specOf("a", opts{imports: []string{"m/lib"}}), []string{"m/cue.mod"}, lib...), "error: ", "imports are unavailable")
}

// A path below a path of not_dirs is no directory's, and fails as a path
// through a file does, never as missing. Planted break: lookedFor
// without throughNotDir, which read the module file below the cue.mod
// file as missing.
func TestAPathThroughAFileIsNoDirectory(t *testing.T) {
	x, err := sentRequest(files("m/env/main.cue", ""), "m/cue.mod")
	if err != nil {
		t.Fatal(err)
	}
	tr := newTree(x, spec{}, "m/env")
	for _, c := range []struct{ name, want string }{
		{"m/cue.mod", "file"},
		{"m/cue.mod/module.cue", "error open m/cue.mod/module.cue: not a directory: m/cue.mod is a file"},
		{"m/cue.mod/gen/ex.com/x", "error open m/cue.mod/gen/ex.com/x: not a directory: m/cue.mod is a file"},
	} {
		if got := what(tr, c.name); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	if _, err := tr.ReadFile("m/cue.mod"); err == nil || !strings.Contains(err.Error(), "errata found it to be a file and did not send it") {
		t.Errorf("read the cue.mod file: %v", err)
	}
	if f, err := tr.Open("m/cue.mod"); err != nil {
		t.Error(err)
	} else if _, err := f.Read(make([]byte, 1)); err == nil {
		t.Error("read the bytes of a file errata did not send")
	}
	if _, err := tr.ReadDir("m/cue.mod"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("listed the cue.mod file: %v", err)
	}
}

// With imports, a module file another walk sent may stand above where the
// entry's own walk stopped, at a cue.mod with no module.cue, which the
// cue command takes for the root: the read is unknown unless not_dirs
// names the module file through throughModule, which only the entry's
// walk names. Without imports the entry's walk sent it, and so reached
// it. Planted break: checkRoot passing a root with a module file, which
// read the import the command cannot make.
func TestARootTheEntrysWalkDidNotReachIsUnknown(t *testing.T) {
	fs := files("m/env/main.cue", "package cfg\n\nimport \"ex.com/m/lib\"\n\na: lib.n\n", "m/cue.mod/module.cue", modFileText, "m/lib/lib.cue", "package lib\n\nn: 7\n")
	o := opts{imports: []string{"m/lib"}}
	wantContains(t, shapeOf(t, specOf("a", o), nil, fs...), "error: ", "errata's search from m/env stopped below the module's root m, whose cue.mod/module.cue it did not reach, at a cue.mod with no module.cue")
	want(t, shapeOf(t, specOf("a", o), []string{"m/cue.mod/module.cue"}, fs...), "m/lib/lib.cue:3=7")
	alone := files("m/env/main.cue", "package cfg\n\na: 1\n", "m/cue.mod/module.cue", modFileText)
	want(t, shapeOf(t, specOf("a", opts{}), nil, alone...), "m/env/main.cue:3=1")
}

// Where the root has no module file, or there is none, a file of the
// package above the entry's directory is read by the cue command when a
// cue.mod with no module.cue stands at or above it, which no search
// shows: the read is unknown, up to the root, or the top with none. One
// of another package, one at or below the entry's directory, and one
// above the root change nothing, nor does a file read alone. Planted
// breaks: checkRoot without packageAbove; packageAbove bounding a walk
// with no root at the entry's directory.
func TestAPackageFileAboveAnUnknownRootIsUnknown(t *testing.T) {
	main := []string{"m/env/main.cue", "package cfg\n\na: 1\n"}
	for _, c := range []struct {
		fs      []wire.File
		notDirs []string
		imports []string
		above   string
	}{
		{fs: files(append(main, "m/top.cue", "package cfg\n\nb: 2\n")...), above: "m/top.cue"},
		{fs: files(append(main, "top.cue", "package cfg\n\nb: 2\n")...), above: "top.cue"},
		{fs: files(append(main, "m/top.cue", "package cfg\n\nb: 2\n", "m/lib/lib.cue", "package lib\n")...), notDirs: []string{"m/cue.mod"}, imports: []string{"m/lib"}, above: "m/top.cue"},
		{fs: files(append(main, "m/bad.cue", "package\n")...), above: "m/bad.cue"},
	} {
		wantContains(t, shapeOf(t, specOf("a", opts{imports: c.imports}), c.notDirs, c.fs...), "error: ", "the cue command reads "+c.above+", above m/env, into package cfg when a cue.mod with no module.cue stands at or above it")
	}
	for _, c := range []struct {
		fs      []wire.File
		notDirs []string
		imports []string
	}{
		{fs: files(append(main, "m/top.cue", "package other\n\nb: 2\n", "m/env/more.cue", "package cfg\n\nc: 3\n", "m/env/sub/x.cue", "package cfg\n\nd: 4\n")...)},
		{fs: files(append(main, "top.cue", "package cfg\n\nb: 2\n", "m/lib/lib.cue", "package lib\n")...), notDirs: []string{"m/cue.mod"}, imports: []string{"m/lib"}},
		{fs: files("m/env/main.cue", "a: 1\n", "m/top.cue", "package cfg\n\nb: 2\n")},
	} {
		if got := shapeOf(t, specOf("a", opts{imports: c.imports}), c.notDirs, c.fs...); len(got) != 1 || !strings.HasPrefix(got[0], "m/env/main.cue:") {
			t.Errorf("%v: got %q, want a read", c.fs, got)
		}
	}
}
