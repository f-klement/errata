package jsonnet

import (
	"os"
	"path/filepath"
	"testing"
)

// An import is looked up as the jsonnet command looks it up: beside the
// importing file first, then in each -J directory from the right-most.
// Planted break: candidates trying the -J directories from the left-most,
// which read vendor's k for lib's.
func TestAnImportIsFoundInJsonnetsOrder(t *testing.T) {
	main := "import 'k.libsonnet'\n"
	o := opts{jpath: []string{"vendor", "lib"}}
	fs := files("env/main.jsonnet", main, "lib/k.libsonnet", "{ v: 'lib' }\n", "vendor/k.libsonnet", "{ v: 'vendor' }\n")
	want(t, read(t, specOf("v", o), fs...), "lib/k.libsonnet:1=lib")
	fs = files("env/main.jsonnet", main, "env/k.libsonnet", "{\n v: 'env' }\n", "lib/k.libsonnet", "{ v: 'lib' }\n")
	want(t, read(t, specOf("v", o), fs...), "env/k.libsonnet:2=env")
	fs = files("env/main.jsonnet", main, "vendor/k.libsonnet", "{ v: 'vendor' }\n")
	want(t, read(t, specOf("v", o), fs...), "vendor/k.libsonnet:1=vendor")
}

// An import errata did not look for before the one it sent stops the
// value, naming what to add to imports: the repository may hold it, and
// jsonnet would take it first. Planted break: resolve passing over an
// unlooked candidate as absent, which read the vendored file.
func TestAnImportErrataDidNotLookForIsUnknown(t *testing.T) {
	main := "import 'github.com/x/k.libsonnet'\n"
	fs := files("env/main.jsonnet", main, "vendor/github.com/x/k.libsonnet", "{ v: 1 }\n")
	o := opts{jpath: []string{"vendor"}, imports: []string{"vendor/github.com/x/*.libsonnet"}}
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "env/github.com/x/k.libsonnet", "add env/github.com/x/k.libsonnet or env/github.com/x/*.libsonnet to imports")
	o.imports = append(o.imports, "env/github.com/x/*.libsonnet")
	want(t, read(t, specOf("v", o), fs...), "vendor/github.com/x/k.libsonnet:1=1")
	// An import beyond any -J directory errata did not look for either.
	fs = files("env/main.jsonnet", "local k = import 'other/k.libsonnet';\n{ v: k.v }\n")
	wantContains(t, read(t, specOf("v", opts{}), fs...), "error: ", "add env/other/k.libsonnet or env/other/*.libsonnet to imports")
	// One errata looked for and the repository lacks is jsonnet's own
	// failure.
	wantContains(t, read(t, specOf("v", opts{imports: []string{"env/other/k.libsonnet"}}), fs...), "error: ", "imports other/k.libsonnet, and the repository holds none of env/other/k.libsonnet")
}

// The importer reads only what errata sent: an absolute path and a path
// that leaves the repository are refused, even when the machine holds a
// file there. Planted break: the VM left with go-jsonnet's FileImporter,
// which read the planted file.
func TestTheImporterReadsNothingErrataDidNotSend(t *testing.T) {
	dir := t.TempDir()
	planted := filepath.Join(dir, "planted.libsonnet")
	if err := os.WriteFile(planted, []byte("{ v: 'disk' }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	main := "local k = import '" + planted + "';\n{ v: k.v, s: importstr '" + planted + "' }\n"
	wantContains(t, read(t, specOf("v", opts{}), files("main.jsonnet", main)...), "error: ", "an absolute path")
	wantContains(t, read(t, specOf("s", opts{}), files("main.jsonnet", main)...), "error: ", "an absolute path")
	main = "{ v: (import '../../planted.libsonnet').v }\n"
	wantContains(t, read(t, specOf("v", opts{}), files("a/main.jsonnet", main)...), "error: ", "outside the repository")
	// A -J directory leads nowhere outside either.
	main = "{ v: (import '../x.libsonnet').v }\n"
	wantContains(t, read(t, specOf("v", opts{jpath: []string{"."}}), files("main.jsonnet", main)...), "error: ", "outside the repository")
}

// importstr and importbin read through the importer too, and the guard
// does not parse what they read: a text file that is no Jsonnet, or that
// would be refused as code. A file imported both ways is guarded. Planted
// break: Import guarding every file, which refused the text std.
func TestImportstrReadsTheSentFile(t *testing.T) {
	text := files("main.jsonnet", "{\n  v: importstr 'a.txt',\n  w: importbin 'b.jsonnet',\n  x: importstr 'c.jsonnet',\n}\n", "a.txt", "std", "b.jsonnet", "local s = std; s", "c.jsonnet", "std")
	want(t, read(t, specOf("v", opts{imports: []string{"a.txt"}}), text...), "main.jsonnet:2=std")
	want(t, read(t, specOf("x", opts{}), text...), "main.jsonnet:4=std")
	both := files("main.jsonnet", "{\n  v: importstr 'c.jsonnet',\n  w: import 'c.jsonnet',\n}\n", "c.jsonnet", "local s = std; 1")
	wantContains(t, read(t, specOf("v", opts{}), both...), "error: ", "c.jsonnet:1", "std stands as a value")
	escaped := files("main.jsonnet", "{\n  v: importstr 'c.jsonnet',\n  w: import 'c.json\\u006eet',\n}\n", "c.jsonnet", "local s = std; 1")
	wantContains(t, read(t, specOf("v", opts{}), escaped...), "error: ", "c.jsonnet:1", "std stands as a value")

	main := "{ v: importstr 'version.txt', n: std.length(importbin 'version.txt') }\n"
	fs := files("main.jsonnet", main, "version.txt", "1.2.3 {")
	want(t, read(t, specOf("v", opts{imports: []string{"version.txt"}}), fs...), "main.jsonnet:1=1.2.3 {")
	want(t, read(t, specOf("n", opts{imports: []string{"version.txt"}}), fs...), "main.jsonnet:1=7")
}

// A candidate that is a directory, or that runs through a file, fails the
// import, as reading it fails jsonnet; jsonnet passes on only past a
// missing file. errata knows both from the files it sent. Planted breaks:
// try not asking whether a candidate is a directory; try not asking for a
// file on the candidate's way, which read lib's k through main.jsonnet.
func TestACandidateThatCannotBeAFileFailsTheImport(t *testing.T) {
	o := opts{jpath: []string{"lib"}, imports: []string{"env/k.libsonnet/*.libsonnet", "env/main.jsonnet/*.libsonnet"}}
	fs := files("env/main.jsonnet", "import 'k.libsonnet'\n", "env/k.libsonnet/x.libsonnet", "{}\n", "lib/k.libsonnet", "{ v: 1 }\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "jsonnet tries env/k.libsonnet: it is a directory")
	fs = files("env/main.jsonnet", "import 'main.jsonnet/k.libsonnet'\n", "lib/main.jsonnet/k.libsonnet", "{ v: 1 }\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "jsonnet tries env/main.jsonnet/k.libsonnet: it runs through the file env/main.jsonnet")
	// A missing candidate passes on.
	fs = files("env/main.jsonnet", "import 'k.libsonnet'\n", "lib/k.libsonnet", "{ v: 1 }\n")
	want(t, read(t, specOf("v", o), fs...), "lib/k.libsonnet:1=1")
}

// A candidate the repository holds in another case alone makes the import
// unknown: jsonnet opens that file where the file system ignores case, and
// errata cannot tell which file system it runs on. Planted break: try
// reading a folded candidate as absent, which read lib's K.
func TestACandidateInAnotherCaseIsUnknown(t *testing.T) {
	o := opts{jpath: []string{"lib"}}
	fs := files("env/main.jsonnet", "import 'K.libsonnet'\n", "env/k.libsonnet", "{ v: 'beside' }\n", "lib/K.libsonnet", "{ v: 'lib' }\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "jsonnet tries env/K.libsonnet: the repository holds env/k.libsonnet, which differs from it in case alone")
	fs = files("env/main.jsonnet", "import 'K.libsonnet'\n", "env/K.libsonnet", "{ v: 'beside' }\n", "lib/k.libsonnet", "{ v: 'lib' }\n")
	want(t, read(t, specOf("v", o), fs...), "env/K.libsonnet:1=beside")
}

// A candidate that is a directory, or that runs through a file, in
// another case alone makes the import unknown: jsonnet fails on it where
// the file system ignores case, while errata would pass on to a later
// candidate. Of two directories that differ in case alone, the message
// names the least. Planted breaks: inAnotherCase answering nil, which read
// lib's K; foldDirs keeping the last directory it meets.
func TestACandidateInAnotherCaseThatCannotBeAFileIsUnknown(t *testing.T) {
	o := opts{jpath: []string{"lib"}, imports: []string{"env/k.libsonnet/*.libsonnet", "env/Main.jsonnet/*.libsonnet", "lib/Main.jsonnet/*.libsonnet", "env/x.libsonnet/*.libsonnet"}}
	fs := files("env/main.jsonnet", "import 'K.libsonnet'\n", "env/k.libsonnet/x.libsonnet", "{}\n", "lib/K.libsonnet", "{ v: 1 }\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "jsonnet tries env/K.libsonnet: the repository holds the directory env/k.libsonnet, which differs from it in case alone")
	fs = files("env/main.jsonnet", "import 'Main.jsonnet/k.libsonnet'\n", "lib/Main.jsonnet/k.libsonnet", "{ v: 1 }\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "jsonnet tries env/Main.jsonnet/k.libsonnet: it runs through env/main.jsonnet, a file the repository holds in another case alone")
	for range 5 {
		fs = files("env/main.jsonnet", "import 'X.libsonnet'\n", "env/x.libsonnet/a.libsonnet", "{}\n", "env/x.LIBSONNET/b.libsonnet", "{}\n", "env/X.Libsonnet/c.libsonnet", "{}\n")
		wantContains(t, read(t, specOf("v", o), fs...), "error: ", "the repository holds the directory env/X.Libsonnet, which")
	}
}

// jsonnet reaches a candidate only past every one before it, so one that
// would leave the repository refuses only an import that reaches it.
// Planted break: resolve computing every candidate before trying the
// first, which refused the import found beside the file.
func TestACandidateOutsideIsRefusedOnlyWhenReached(t *testing.T) {
	o := opts{jpath: []string{"."}}
	fs := files("env/main.jsonnet", "import '../k.libsonnet'\n", "k.libsonnet", "{ v: 1 }\n")
	want(t, read(t, specOf("v", o), fs...), "k.libsonnet:1=1")
	fs = files("env/main.jsonnet", "import '../../k.libsonnet'\n")
	wantContains(t, read(t, specOf("v", o), fs...), "error: ", "outside the repository")
}

// A candidate through a path errata's searches found to be no directory,
// which a request of protocol 7 names in not_dirs, fails the import as
// jsonnet fails on ENOTDIR, rather than passing on to a later candidate;
// one through such a path in another case alone makes it unknown. A path
// not_dirs does not name stays absent. Planted breaks: read indexing the
// files alone (sent.Index), which read vendor's k; inAnotherCase not
// asking FoldNotDir, which read vendor's k for LIB.
func TestACandidateThroughANotDirFailsTheImport(t *testing.T) {
	o := opts{jpath: []string{"vendor", "lib"}}
	fs := files("env/main.jsonnet", "import 'k.libsonnet'\n", "vendor/k.libsonnet", "{ v: 1 }\n")
	got := cells(ext.WithNotDirs("lib").Extract(t, specOf("v", o), fs...))
	wantContains(t, got, "error: ", "jsonnet tries lib/k.libsonnet: it runs through lib, which is no directory, and jsonnet fails on such a path")
	got = cells(ext.WithNotDirs("LIB").Extract(t, specOf("v", o), fs...))
	wantContains(t, got, "error: ", "jsonnet tries lib/k.libsonnet: it runs through LIB, which the repository holds in another case alone and is no directory")
	want(t, cells(ext.WithNotDirs("other").Extract(t, specOf("v", o), fs...)), "vendor/k.libsonnet:1=1")
}
