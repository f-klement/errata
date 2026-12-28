package cue

import (
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// modFileText is the module file of the module ex.com/m.
const modFileText = "module: \"ex.com/m\"\nlanguage: version: \"v0.18.0\"\n"

// app is a module m whose package app, in m/app, has a file above it and
// imports the module's library package.
func app(main string) []string {
	return []string{
		"m/app/main.cue", main,
		"m/cue.mod/module.cue", modFileText,
		"m/top.cue", "package app\n\ntop: \"root\"\n",
		"m/lib/lib.cue", "package lib\n\nimage: \"api:1.4\"\nreplicas: 2 + 1\n",
	}
}

// A literal field reads its value at its own line, across the files of
// the package in the directory and above it, and through an import: as a
// conjunct among others, as a default, and through a reference. Planted
// break: literal taking no conjunct of an &, which put wide at its field.
func TestALiteralValueIsReadAtItsLine(t *testing.T) {
	fs := files(app("package app\n\nimport \"ex.com/m/lib\"\n\nreplicas: 3\nimage: lib.image\nport: int\nport: 8080\nmode: *\"fast\" | string\nmin: >=1 & 7\nalias: replicas\nlist: [1, \"two\"]\nwide: >=1 &\n\t7\n")...)
	o := opts{imports: []string{"m/lib"}}
	want(t, read(t, specOf("replicas", o), fs...), "m/app/main.cue:5=3")
	want(t, read(t, specOf("image", o), fs...), "m/lib/lib.cue:3=api:1.4")
	want(t, read(t, specOf("port", o), fs...), "m/app/main.cue:8=8080")
	want(t, read(t, specOf("mode", o), fs...), "m/app/main.cue:9=fast")
	want(t, read(t, specOf("min", o), fs...), "m/app/main.cue:10=7")
	want(t, read(t, specOf("alias", o), fs...), "m/app/main.cue:5=3")
	want(t, read(t, specOf("list[1]", o), fs...), "m/app/main.cue:12=two")
	want(t, read(t, specOf("wide", o), fs...), "m/app/main.cue:14=7")
	want(t, read(t, specOf("top", o), fs...), "m/top.cue:3=root")
}

// A value CUE computes is the value the cue command prints, placed at the
// line CUE gives it: the field or the expression that computes it.
func TestAComputedValueIsPlacedAtItsField(t *testing.T) {
	main := "package app\n\nimport \"ex.com/m/lib\"\n\n" +
		"sum: 1 +\n  2\n" +
		"name: \"v-\\(sum)\"\n" +
		"doubled: [for i in [1, 2] {i * 2}]\n" +
		"pick: *sum | 9\n" +
		"from: lib.replicas\n"
	fs := files(app(main)...)
	o := opts{imports: []string{"m/lib"}}
	want(t, read(t, specOf("sum", o), fs...), "m/app/main.cue:5=3")
	want(t, read(t, specOf("name", o), fs...), "m/app/main.cue:7=v-3")
	want(t, read(t, specOf("doubled[*]", o), fs...), "m/app/main.cue:8=2 key doubled[0]", "m/app/main.cue:8=4 key doubled[1]")
	want(t, read(t, specOf("pick", o), fs...), "m/app/main.cue:9=3")
	want(t, read(t, specOf("from", o), fs...), "m/app/main.cue:10=3")
}

// Selection is lazy at the top alone, as `cue export -e` reads a path: a
// top-level field that fails, or that is not concrete, stops only the
// paths into it, while a struct or a list that CUE cannot finish, or one
// of whose values fails, is an error to every path into it. Planted
// breaks: Kind taking such a struct for an object, and Fields listing a
// root CUE could not finish.
func TestOnlyTheSelectedValueIsEvaluated(t *testing.T) {
	fs := files("main.cue", "package p\n\na: 1\nbad: 1 & 2\nopen: int\nnested: {ok: \"x\", no: string}\n")
	want(t, read(t, specOf("a", opts{}), fs...), "main.cue:3=1")
	want(t, read(t, specOf("nested.ok", opts{}), fs...), "main.cue:6=x")
	wantContains(t, read(t, specOf("bad", opts{}), fs...), "error: ", "conflicting values 2 and 1")
	wantContains(t, read(t, specOf("open", opts{}), fs...), "error: ", "int is not concrete")
	wantContains(t, read(t, specOf("nested[*]", opts{}), fs...), "error: ", "string is not concrete")
}

// Each row is a path `cue export -e` v0.18.1 fails on (the review of #405
// ran each in a pod), with the error it printed: a comprehension, an if
// or a dynamic field over a value that is not concrete, a sibling that
// conflicts, deeper or in a list, and a disjunction CUE cannot resolve. A
// wildcard over such a value never reads a part of it.
func TestAPathIntoAValueCueCannotFinishFails(t *testing.T) {
	main := "package p\n\ny: _\nys: string\n" +
		"c1: {for k, v in y {(k): v}, b: 1}\n" +
		"c2: [1, for v in y {v}]\n" +
		"c3: {(ys): 1, b: 2}\n" +
		"c4: {if y.on {x: 1}, b: 3}\n" +
		"c5: [1, if y.on {2}]\n" +
		"c6: {a: 1, b: 1 & 2}\n" +
		"c7: {a: 1, z: {b: 1 & 2}}\n" +
		"c8: [1, 1 & 2]\n" +
		"c9: [{a: 1}, {b: 1 & 2}]\n" +
		"d1: {a: 1} | {b: 2}\n" +
		"d2: [1, 2] | [3]\n"
	fs := files("main.cue", main)
	for _, c := range []struct {
		paths []string
		err   string
	}{
		{[]string{"c1.b", "c1[*]"}, "cannot range over y"},
		{[]string{"c2[0]", "c2[*]", "c2[?@.a == 1].a"}, "cannot range over y"},
		{[]string{"c3.b", "c3[*]"}, "key value of dynamic field must be concrete"},
		{[]string{"c4.b", "c4[*]"}, "y.on undefined"},
		{[]string{"c5[0]", "c5[*]"}, "y.on undefined"},
		{[]string{"c6.a", "c6[*]"}, "conflicting values"},
		{[]string{"c7.a", "c7[*]"}, "conflicting values"},
		{[]string{"c8[0]", "c8[*]"}, "conflicting values"},
		{[]string{"c9[0].a", "c9[*].a"}, "conflicting values"},
		{[]string{"d1.a", "d1[*]", "d2[0]", "d2[*]"}, "is not concrete"},
	} {
		for _, p := range c.paths {
			t.Run(p, func(t *testing.T) {
				wantContains(t, read(t, specOf(p, opts{}), fs...), "error: ", c.err)
			})
		}
	}
	// The root is read lazily as the command reads it, though CUE cannot
	// finish it; a wildcard over it reads no part as the whole.
	top := files("main.cue", "package p\n\ny: _\na: 1\nfor k, v in y {(k): v}\n")
	want(t, read(t, specOf("a", opts{}), top...), "main.cue:4=1")
	wantContains(t, read(t, specOf("[*]", opts{}), top...), "error: ", "cannot range over y")
	// A name the root does not hold is not absent there: the comprehension
	// or the if could add it. Planted break: Field not asking the root's
	// error once the name is not found.
	wantContains(t, read(t, specOf("zz", opts{}), top...), "error: ", "cannot range over y")
	cond := files("main.cue", "package p\n\ny: _\na: 1\nif y.on {zz: 1}\n")
	want(t, read(t, specOf("a", opts{}), cond...), "main.cue:4=1")
	wantContains(t, read(t, specOf("zz", opts{}), cond...), "error: ", "undefined field: on")
	// A struct that is not concrete all through is still read where it is.
	part := files("main.cue", "package p\n\nx: {a: 1, b: int, z: {for k, v in y {(k): v}}}\ny: _\n")
	want(t, read(t, specOf("x.a", opts{}), part...), "main.cue:3=1")
	wantContains(t, read(t, specOf("x[*]", opts{}), part...), "error: ")
}

// What the cue command does not export, a definition, a hidden field and
// an optional one, a path does not reach; a path that ends at a struct or
// a list says to add a step.
func TestWhatCueDoesNotExportIsNotReached(t *testing.T) {
	fs := files("main.cue", "package p\n\n#D: {x: 1}\n_h: 2\no?: 3\nv: #D\nl: [1]\n")
	for _, p := range []string{"['#D'].x", "_h", "o"} {
		wantContains(t, read(t, specOf(p, opts{}), fs...), "no value: the path "+p+" selects nothing")
	}
	want(t, read(t, specOf("[*]", opts{}), fs...), "error: the path ends at an object at v; add a step to read one of its values")
	want(t, read(t, specOf("v.x", opts{}), fs...), "main.cue:3=1")
	want(t, read(t, specOf("l", opts{}), fs...), "error: the path ends at a list at l; add a step to read one of its values")
}

// A filter compares by kind, and a number by its exact decimal, as CUE's
// own == does: 1 equals 1.0, and a number past a double's precision
// equals only itself.
func TestAFilterComparesAsCueDoes(t *testing.T) {
	main := "package p\n\nl: [\n" +
		"  {p: 80, n: \"num\"},\n" +
		"  {p: \"80\", n: \"str\"},\n" +
		"  {p: 1.0, n: \"float\"},\n" +
		"  {p: 0.1, n: \"tenth\"},\n" +
		"  {p: 123456789012345678901234567890, n: \"big\"},\n" +
		"  {p: true, n: \"yes\"},\n" +
		"]\n"
	fs := files("main.cue", main)
	want(t, read(t, specOf("l[?@.p == 80].n", opts{}), fs...), "main.cue:4=num key l[0].n")
	want(t, read(t, specOf("l[?@.p == '80'].n", opts{}), fs...), "main.cue:5=str key l[1].n")
	want(t, read(t, specOf("l[?@.p == 1].n", opts{}), fs...), "main.cue:6=float key l[2].n")
	want(t, read(t, specOf("l[?@.p == 1e-1].n", opts{}), fs...), "main.cue:7=tenth key l[3].n")
	want(t, read(t, specOf("l[?@.p == 123456789012345678901234567890].n", opts{}), fs...), "main.cue:8=big key l[4].n")
	wantContains(t, read(t, specOf("l[?@.p == 123456789012345678901234567891].n", opts{}), fs...), "no value: ")
	want(t, read(t, specOf("l[?@.p == true].n", opts{}), fs...), "main.cue:9=yes key l[5].n")
}

// The values print as the cue command prints them in JSON: a number in
// CUE's own decimal form, a string decoded, bytes in base64.
func TestEachValueIsPrintedAsCuePrintsIt(t *testing.T) {
	main := "package p\n\n" +
		"f: 1.0\ne: 1e3\nh: 0x1f\nk: 2Ki\nd: 10 / 4\nbig: 123456789012345678901234567890\n" +
		"s: \"<a&b> \\u00e9\"\nr: #\"raw\\n\"#\nm: \"\"\"\n\tblock\n\t\"\"\"\nb: 'hi'\nn: null\nt: true\n"
	fs := files("main.cue", main)
	got := read(t, specOf("[*]", opts{}), fs...)
	want(t, got,
		"main.cue:3=1.0 key f", "main.cue:4=1E+3 key e", "main.cue:5=31 key h", "main.cue:6=2048 key k",
		"main.cue:7=2.5 key d", "main.cue:8=123456789012345678901234567890 key big",
		"main.cue:9=<a&b> é key s", "main.cue:10=raw\\n key r", "main.cue:11=block key m",
		"main.cue:14=aGk= key b", "main.cue:15=null key n", "main.cue:16=true key t")
}

// A file reads its whole package: the files of its package in its
// directory and in each above it up to the module's root, and none of
// another package, a file whose name starts with _ or ., a test or a tool
// file. A file that names no package is read alone.
func TestAFileReadsItsWholePackage(t *testing.T) {
	fs := files(
		"m/a/b/main.cue", "package p\n\nv: 1\n",
		"m/cue.mod/module.cue", modFileText,
		"m/a/b/more.cue", "package p\n\nw: v + 1\n",
		"m/a/up.cue", "package p\n\nx: 3\n",
		"m/a/other.cue", "package q\n\nx: 4\n",
		"m/a/b/_skip.cue", "package p\n\ny: 5\n",
		"m/a/b/.hidden.cue", "package p\n\ny: 6\n",
		"m/a/b/x_test.cue", "package p\n\ny: 7\n",
		"m/a/b/x_tool.cue", "package p\n\ny: 8\n",
		"m/up.cue", "package p\n\nz: 9\n",
		"above.cue", "package p\n\nq: 10\n",
	)
	want(t, read(t, specOf("[*]", opts{}), fs...),
		"m/a/b/main.cue:3=1 key v", "m/a/b/more.cue:3=2 key w", "m/a/up.cue:3=3 key x", "m/up.cue:3=9 key z")
	alone := files("a/one.cue", "v: 1\n", "a/two.cue", "w: 2\n")
	want(t, read(t, specOf("[*]", opts{}), alone...), "a/one.cue:1=1 key v")
	// Outside a module the package is the directory's alone, though errata
	// cannot tell that from a cue.mod with no module.cue above it, which
	// reads the files above (checkRoot).
	flat := files("a/main.cue", "package p\n\nv: 1\n", "up.cue", "package q\n\nw: 2\n")
	want(t, read(t, specOf("[*]", opts{}), flat...), "a/main.cue:3=1 key v")
}

// An import of a package whose directory imports does not name is
// unknown, naming the directory to add. Planted break: lookedFor taking a
// path errata did not look at as missing.
func TestAnImportErrataDidNotLookForIsUnknown(t *testing.T) {
	fs := files(app("package app\n\nimport \"ex.com/m/lib\"\n\nimage: lib.image\n")...)
	wantContains(t, read(t, specOf("image", opts{}), fs...), "error: ", "errata did not look at m/lib", "add m/lib to imports")
	want(t, read(t, specOf("image", opts{imports: []string{"m/lib"}}), fs...), "m/lib/lib.cue:3=api:1.4")
	// A package the module does not hold is missing, as for the cue
	// command, once errata looked where it would be.
	gone := files(app("package app\n\nimport \"ex.com/m/gone\"\n\nimage: gone.image\n")...)
	wantContains(t, read(t, specOf("image", opts{}), gone...), "error: ", "errata did not look at m/gone", "add m/gone to imports")
	wantContains(t, read(t, specOf("image", opts{imports: []string{"m/gone"}}), gone...), "error: ", "ex.com/m/gone")
}

// A package of a module the entry's module depends on is the registry's,
// which errata never asks, so a value that needs it is unknown. Planted
// break: newConfig leaving Registry nil, which built the cue command's own
// registry client from the environment.
func TestAModuleDependencyIsUnknown(t *testing.T) {
	mod := "module: \"ex.com/m\"\nlanguage: version: \"v0.18.0\"\ndeps: \"ex.org/dep@v0\": v: \"v0.1.0\"\n"
	fs := files("m/main.cue", "package p\n\nimport \"ex.org/dep\"\n\nv: dep.v\nw: 1\n", "m/cue.mod/module.cue", mod)
	wantContains(t, read(t, specOf("v", opts{}), fs...), "error: ", "errata reads no registry")
}

// A dependency cue.mod/local-module.cue replaces with a directory outside
// the repository, absolute or above its top, is refused: the cue command
// reads that directory of the machine, which the loader would read as the
// repository's own dep, and a Windows drive or share is absolute where the
// command runs on Windows. One inside the repository is read, from a
// module below the top too. Planted breaks: checkReplacements returning
// nil, and outside without its Windows test.
func TestAReplacementOutsideTheRepositoryIsRefused(t *testing.T) {
	dep := []string{"dep/cue.mod/module.cue", "module: \"ex.org/dep\"\nlanguage: version: \"v0.18.0\"\n", "dep/x.cue", "package dep\n\nx: \"inside\"\n"}
	at := func(root, repl string) []wire.File {
		mod := "module: \"ex.com/m\"\nlanguage: version: \"v0.18.0\"\ndeps: \"ex.org/dep@v0\": v: \"v0.1.0\"\n"
		local := "deps: \"ex.org/dep@v0\": replaceWith: " + strconv.Quote(repl) + "\n"
		return files(append([]string{path.Join(root, "main.cue"), "package p\n\nimport \"ex.org/dep\"\n\nv: dep.x\n",
			path.Join(root, "cue.mod/module.cue"), mod, path.Join(root, "cue.mod/local-module.cue"), local}, dep...)...)
	}
	o := opts{imports: []string{"dep"}}
	for _, c := range []struct{ root, repl string }{{".", "../dep"}, {".", "/dep"}, {"m", "../../dep"}, {".", ".."}, {".", "C:/dep"}, {".", "c:dep"}, {".", "c:"}, {".", `\\host\share\dep`}, {".", `\/host/dep`}} {
		for _, o := range []opts{{}, o} {
			wantContains(t, read(t, specOf("v", o), at(c.root, c.repl)...), "error: ", "local-module.cue replaces ex.org/dep@v0 with the directory "+strconv.Quote(c.repl)+", outside the repository")
		}
	}
	want(t, read(t, specOf("v", o), at(".", "./dep")...), "dep/x.cue:3=inside")
	want(t, read(t, specOf("v", o), at("m", "../dep")...), "dep/x.cue:3=inside")
	// A module file that does not parse fails, as the command's load does.
	bad := at(".", "./dep")
	bad[2] = accepttest.File("cue.mod/local-module.cue", "deps: 1\n")
	wantContains(t, read(t, specOf("v", o), bad...), "error: ", "conflicting values 1")
	bad = at(".", "./dep")
	bad[1] = accepttest.File("cue.mod/module.cue", "module: 1\n")
	wantContains(t, read(t, specOf("v", o), bad...), "error: ")
}

// The tags: a file that uses @if or @tag is unknown unless the entry
// gives tags, which it then passes as the cue command's -t; tags: [] is
// none. Planted break: check skipping the files an @if left out.
func TestTheTagsAreTheCommandsArguments(t *testing.T) {
	tagged := files("main.cue", "package p\n\nenv: *\"dev\" | string @tag(env)\nv: 1\n")
	wantContains(t, read(t, specOf("v", opts{}), tagged...), "error: ", "main.cue uses @tag(env)", "give them in tags, or tags: [] for none")
	want(t, read(t, specOf("env", opts{tags: []string{}}), tagged...), "main.cue:3=dev")
	want(t, read(t, specOf("env", opts{tags: []string{"env=prod"}}), tagged...), "main.cue:3=prod")
	wantContains(t, read(t, specOf("env", opts{tags: []string{"zone=eu"}}), tagged...), "error: ", "no tag for \"zone\"")
	kept := files("main.cue", "package p\n\nv: 1\n", "debug.cue", "@if(debug)\n\npackage p\n\nd: true\n")
	wantContains(t, read(t, specOf("v", opts{}), kept...), "error: ", "debug.cue uses @if(debug)")
	want(t, read(t, specOf("[*]", opts{tags: []string{}}), kept...), "main.cue:3=1 key v")
	want(t, read(t, specOf("[*]", opts{tags: []string{"debug"}}), kept...), "debug.cue:5=true key d", "main.cue:3=1 key v")
	// A tag in another package of the directory changes nothing, nor
	// one in a file `cue export` never reads, a _tool.cue or a _test.cue.
	other := files("main.cue", "package p\n\nv: 1\n", "other.cue", "package q\n\nx: string @tag(x)\n")
	want(t, read(t, specOf("v", opts{}), other...), "main.cue:3=1")
	for _, name := range []string{"x_tool.cue", "x_test.cue"} {
		unread := files("main.cue", "package p\n\nv: 1\n", name, "@if(debug)\n\npackage p\n\nv: 2\n")
		want(t, read(t, specOf("v", opts{}), unread...), "main.cue:3=1")
	}
	// A package the entry imports takes the tags as well, after one that
	// passes too.
	imported := files(twoImports("package b\n\nw: *1 | int\n", "m/b/debug.cue", "@if(debug)\n\npackage b\n\nw: 2\n")...)
	o := opts{imports: []string{"m/a", "m/b"}}
	wantContains(t, read(t, specOf("w", o), imported...), "error: ", "m/b/debug.cue uses @if(debug)")
	o.tags = []string{}
	want(t, read(t, specOf("w", o), imported...), "m/b/b.cue:3=1")
	o.tags = []string{"debug"}
	want(t, read(t, specOf("w", o), imported...), "m/b/debug.cue:5=2")
}

// A file that reads files by itself, through @extern or @embed, is
// refused. Planted break: inspect leaving out the extern attribute.
func TestExternAndEmbedAreRefused(t *testing.T) {
	fs := files("main.cue", "@extern(embed)\n\npackage p\n\nv: _ @embed(file=\"data.json\")\nw: 1\n", "data.json", "{\"a\": 1}\n")
	wantContains(t, read(t, specOf("w", opts{}), fs...), "error: ", "main.cue:1:1: @extern(embed)", "errata reads no file through @extern or @embed")
	field := files("main.cue", "package p\n\nv: _ @embed(file=\"data.json\")\nw: 1\n")
	wantContains(t, read(t, specOf("w", opts{}), field...), "error: ", "@embed(file=\"data.json\")")
	// In a package the entry imports, after one that passes, too.
	imported := files(twoImports("@extern(embed)\n\npackage b\n\nv: _ @embed(file=\"data.json\")\nw: 2\n", "m/b/data.json", "{\"a\": 1}\n")...)
	wantContains(t, read(t, specOf("w", opts{imports: []string{"m/a", "m/b"}}), imported...), "error: ", "m/b/b.cue:1:1: @extern(embed)")
}

// twoImports is a module m whose package app, in m/app, imports the
// package a, in m/a, which passes every guard, and then b, in m/b, whose
// file b.cue is b, with the files more.
func twoImports(b string, more ...string) []string {
	return append([]string{
		"m/app/main.cue", "package app\n\nimport (\n\t\"ex.com/m/a\"\n\t\"ex.com/m/b\"\n)\n\nv: a.v\nw: b.w\n",
		"m/cue.mod/module.cue", modFileText,
		"m/a/a.cue", "package a\n\nv: 1\n",
		"m/b/b.cue", b,
	}, more...)
}

// The plugin refuses to run when CUE_EXPERIMENT or CUE_DEBUG is set, each
// of which changes what cuelang.org/go evaluates. Planted break: settled
// returning nil.
func TestAnUnsettlingVariableRefusesTheRead(t *testing.T) {
	defer func(f func(string) (string, bool)) { lookupEnv = f }(lookupEnv)
	fs := files("main.cue", "package p\n\nv: 1\n")
	for _, k := range unsettling {
		lookupEnv = func(name string) (string, bool) { return "", name == k }
		wantContains(t, read(t, specOf("v", opts{}), fs...), "error: the environment sets "+k)
	}
	lookupEnv = func(string) (string, bool) { return "", false }
	want(t, read(t, specOf("v", opts{}), fs...), "main.cue:3=1")
}

// A path that selects nothing finds no value, naming the path.
func TestAPathThatSelectsNothingFindsNoValue(t *testing.T) {
	got := read(t, specOf("a.missing", opts{}), files("x/main.cue", "package p\n\na: {b: 1}\n")...)
	want(t, got, "no value: the path a.missing selects nothing in what the package of x/main.cue evaluates to")
}

// A file that does not parse is unknown, with CUE's own message and the
// file it names. Planted break: extract replying with CUE's error as it
// is, which named no file.
func TestAFileThatDoesNotParseIsUnknown(t *testing.T) {
	wantContains(t, read(t, specOf("a", opts{}), files("main.cue", "package p\n\na: {\n")...), "error: ")
	wantContains(t, read(t, specOf("a", opts{}), files("main.cue", "package p\n\na: 1\n", "more.cue", "package p\n\nb: [\n")...), "error: ", "more.cue")
}

// A line ends at a LF, a CRLF or a lone CR, as errata counts lines. CUE
// itself ends a line at a LF alone, so a lone CR is a blank to it, and a
// comment runs on past one.
func TestLinesAreCountedAsErrataCountsThem(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n", "\r"} {
		code := "package p\n" + strings.ReplaceAll("\na: 1,\nb: \"x\"\n", "\n", nl)
		got := read(t, specOf("b", opts{}), files("main.cue", code)...)
		want(t, got, "main.cue:4=x")
	}
	got := read(t, specOf("b", opts{}), files("main.cue", "package p\r// note\rb: 1\n")...)
	wantContains(t, got, "no value: ")
}
