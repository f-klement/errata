package cmake

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// presets is a CMakePresets.json whose presets inherit fields and cache
// variables from one another.
const presets = `{
  "version": 6,
  "configurePresets": [
    {
      "name": "base",
      "hidden": true,
      "generator": "Ninja",
      "binaryDir": "${sourceDir}/build/${presetName}",
      "cacheVariables": {
        "CMAKE_BUILD_TYPE": "Debug",
        "WITH_TESTS": true,
        "OPT": {"type": "STRING", "value": "base"},
        "GONE": "base"
      }
    },
    {
      "name": "clang",
      "hidden": true,
      "generator": "Unix Makefiles",
      "toolset": {"value": "ClangCL", "strategy": "external"},
      "cacheVariables": {"CMAKE_CXX_COMPILER": "clang++", "OPT": "clang", "GONE": null}
    },
    {
      "name": "release",
      "inherits": ["clang", "base"],
      "cacheVariables": {"CMAKE_BUILD_TYPE": "Release"},
      "environment": {"CC": "clang", "PATH": "$penv{PATH}:/opt/bin"}
    },
    {
      "name": "debug",
      "inherits": "base",
      "generator": "Ninja Multi-Config"
    }
  ]
}
`

// presetCells are the cells of the value field of the configure preset
// gives in files.
func presetCells(t *testing.T, preset, field string, files ...wire.File) []string {
	t.Helper()
	return cells(ext.Extract(t, `{"preset": "`+preset+`", "field": "`+field+`"}`, files...))
}

// A preset's field is its own, else the first of its inherits' that gives
// it, each resolved the same way, and a cache variable is resolved name by
// name, null unsetting it; the value is at its line in the file of the
// preset that gives it, true as TRUE, and one holding a macro not literal,
// as is an untyped one that is not a path (TestPresetsPathsCMakeRewrites).
// Planted breaks: inherits read last to first; a parent's null not
// blocking a later parent's value; the line of the preset taken for the
// value's; a cache variable's object read as no string.
func TestPresetsResolveInherits(t *testing.T) {
	f := accepttest.File("CMakePresets.json", presets)
	for _, c := range []struct{ preset, field, want string }{
		{"release", "generator", "CMakePresets.json:19=Unix Makefiles [generator]"},
		{"debug", "generator", "CMakePresets.json:32=Ninja Multi-Config [generator]"},
		{"debug", "binaryDir", "CMakePresets.json:8=${sourceDir}/build/${presetName} [binaryDir] not literal"},
		{"release", "cacheVariables.CMAKE_BUILD_TYPE", "CMakePresets.json:26=Release [cacheVariables.CMAKE_BUILD_TYPE] not literal"},
		{"release", "cacheVariables.CMAKE_CXX_COMPILER", "CMakePresets.json:21=clang++ [cacheVariables.CMAKE_CXX_COMPILER] not literal"},
		{"release", "cacheVariables.OPT", "CMakePresets.json:21=clang [cacheVariables.OPT] not literal"},
		{"debug", "cacheVariables.OPT", "CMakePresets.json:12=base [cacheVariables.OPT]"},
		{"debug", "cacheVariables.WITH_TESTS", "CMakePresets.json:11=TRUE [cacheVariables.WITH_TESTS]"},
		{"release", "cacheVariables.GONE", `no value: the configure preset "release" sets no cacheVariables.GONE, itself or through its inherits`},
		{"release", "toolset", "CMakePresets.json:20=ClangCL [toolset]"},
		{"release", "environment.CC", "CMakePresets.json:27=clang [environment.CC]"},
		{"release", "environment.PATH", "CMakePresets.json:27=$penv{PATH}:/opt/bin [environment.PATH] not literal"},
		{"debug", "installDir", `no value: the configure preset "debug" sets no installDir, itself or through its inherits`},
		{"nope", "generator", `no value: no configure preset named "nope" in CMakePresets.json`},
	} {
		if got := strings.Join(presetCells(t, c.preset, c.field, f), " | "); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.preset, c.field, got, c.want)
		}
	}
}

// A user's presets file inherits from the project's beside it, and a
// presets file from those it includes, when the request carries them; when
// it does not, a preset they would hold is an error naming the file to
// add. Planted breaks: the user's file not counted as including the
// project's; an include read from the root, not the file's directory.
func TestPresetsAcrossFiles(t *testing.T) {
	user := accepttest.File("app/CMakeUserPresets.json", `{"version": 6, "configurePresets": [{"name": "mine", "inherits": "shared"}]}`)
	project := accepttest.File("app/CMakePresets.json", `{"version": 6, "include": ["cmake/common.json"], "configurePresets": []}`)
	common := accepttest.File("app/cmake/common.json", "{\"version\": 6,\n\"configurePresets\": [{\"name\": \"shared\", \"generator\": \"Ninja\"}]}")
	if got := strings.Join(presetCells(t, "mine", "generator", user, project, common), " | "); got != "app/cmake/common.json:2=Ninja [generator]" {
		t.Errorf("got %s", got)
	}
	if got := strings.Join(presetCells(t, "mine", "generator", user), " | "); !strings.Contains(got, "app/CMakeUserPresets.json includes app/CMakePresets.json, which the request does not carry") {
		t.Errorf("got %s", got)
	}
	if got := strings.Join(presetCells(t, "mine", "generator", user, project), " | "); !strings.Contains(got, "app/CMakePresets.json includes app/cmake/common.json, which the request does not carry") {
		t.Errorf("got %s", got)
	}
}

// CMake rewrites a path before it uses it, so such a value is literal
// only when CMake leaves it as written (asWritten), as measured against
// CMake 3.31.6 and 4.5.1 and read in their cmCacheManager::AddCacheEntry,
// cmMakefile::AddCacheDefinition and ConvertToUnixSlashes. binaryDir,
// installDir and toolchainFile are made absolute and clean: installDir
// "rel/inst" installs to <source>/rel/inst, "/opt/x/../y" to /opt/y and
// "/opt/a\\b" to /opt/a/b. A PATH or FILEPATH cache value has its slashes
// converted in each element: "/opt/x/" is /opt/x and "~/x" $HOME/x. An
// untyped one becomes a path when CMakeLists.txt declares the variable
// CACHE PATH, which the kind does not read: "ON" is then <cwd>/ON, so an
// untyped value is literal only when each element is a false constant or
// an absolute and clean path. A typed one of another type is kept, unless
// the preset, itself or through its inherits, gives the field that takes
// precedence over it. A value NOTFOUND or ending -NOTFOUND, of any type,
// is searched over by a find_program on the variable: x-NOTFOUND becomes
// V4-NOTFOUND or the program found.
// Planted breaks: asWritten taking any path field as written; absClean
// passing a relative path or a backslash; mapField never setting ctype;
// asWritten ignoring the field that takes precedence; cacheType taking
// the type "" for one; cacheAsWritten keeping a PATH value; eachElement
// testing the whole text; isOff taking "F" for false; asWritten keeping
// a typed x-NOTFOUND.
func TestPresetsPathsCMakeRewrites(t *testing.T) {
	file := func(body string) wire.File {
		return accepttest.File("CMakePresets.json", `{"version": 6, "configurePresets": [{"name": "b", "hidden": true, "installDir": "/opt/b"}, `+body+`]}`)
	}
	for _, c := range []struct{ body, field, want string }{
		{`{"name": "a", "installDir": "rel/inst"}`, "installDir", "=rel/inst [installDir] not literal"},
		{`{"name": "a", "binaryDir": "build"}`, "binaryDir", "=build [binaryDir] not literal"},
		{`{"name": "a", "toolchainFile": "t.cmake"}`, "toolchainFile", "=t.cmake [toolchainFile] not literal"},
		{`{"name": "a", "installDir": "/opt/x/../y"}`, "installDir", "=/opt/x/../y [installDir] not literal"},
		{`{"name": "a", "installDir": "/opt/x/"}`, "installDir", "=/opt/x/ [installDir] not literal"},
		{`{"name": "a", "installDir": "C:/x"}`, "installDir", "=C:/x [installDir] not literal"},
		{`{"name": "a", "installDir": "/opt/a\\b"}`, "installDir", "=/opt/a\\b [installDir] not literal"},
		{`{"name": "a", "binaryDir": "/tmp/bb\\c"}`, "binaryDir", "=/tmp/bb\\c [binaryDir] not literal"},
		{`{"name": "a", "toolchainFile": "/tmp/tt\\x.cmake"}`, "toolchainFile", "=/tmp/tt\\x.cmake [toolchainFile] not literal"},
		{`{"name": "a", "installDir": "/opt/a;~/x"}`, "installDir", "=/opt/a;~/x [installDir] not literal"},
		{`{"name": "a", "installDir": "/opt/a;;/opt/b"}`, "installDir", "=/opt/a;;/opt/b [installDir] not literal"},
		{`{"name": "a", "installDir": "/opt/x"}`, "installDir", "=/opt/x [installDir]"},
		{`{"name": "a", "binaryDir": "/tmp/b"}`, "binaryDir", "=/tmp/b [binaryDir]"},
		{`{"name": "a", "installDir": "/opt/a;/opt/b"}`, "installDir", "=/opt/a;/opt/b [installDir]"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "rel/p"}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=rel/p [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"value": "rel/p"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=rel/p [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/p"}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/p [cacheVariables.CMAKE_INSTALL_PREFIX]"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "rel/p"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=rel/p [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "inherits": "b", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/p"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/p [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_TOOLCHAIN_FILE": "t.cmake"}}`, "cacheVariables.CMAKE_TOOLCHAIN_FILE", "=t.cmake [cacheVariables.CMAKE_TOOLCHAIN_FILE] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/x/"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/x/ [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt//x"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt//x [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "/opt/a\\b"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/a\\b [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "PATH", "value": "~/x"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=~/x [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "FILEPATH", "value": "rel\\v"}}}`, "cacheVariables.V2", "=rel\\v [cacheVariables.V2] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "PATH", "value": "/opt/x/"}}}`, "cacheVariables.V2", "=/opt/x/ [cacheVariables.V2] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "PATH", "value": "~"}}}`, "cacheVariables.V2", "=~ [cacheVariables.V2] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "PATH", "value": "/opt/a;;/opt/b"}}}`, "cacheVariables.V2", "=/opt/a;;/opt/b [cacheVariables.V2] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "PATH", "value": "rel;/opt/b"}}}`, "cacheVariables.V2", "=rel;/opt/b [cacheVariables.V2] not literal"},
		{`{"name": "a", "cacheVariables": {"V2": {"type": "PATH", "value": "/"}}}`, "cacheVariables.V2", "=/ [cacheVariables.V2]"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "STRING", "value": "/opt/x/"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/x/ [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "path", "value": "rel"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=rel [cacheVariables.CMAKE_INSTALL_PREFIX]"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/a;rel"}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/a;rel [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": "/opt/a;/opt/b"}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=/opt/a;/opt/b [cacheVariables.CMAKE_INSTALL_PREFIX]"},
		{`{"name": "a", "cacheVariables": {"CMAKE_INSTALL_PREFIX": {"type": "", "value": "rel/p"}}}`, "cacheVariables.CMAKE_INSTALL_PREFIX", "=rel/p [cacheVariables.CMAKE_INSTALL_PREFIX] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": {"type": "UNINITIALIZED", "value": "rel/p"}}}`, "cacheVariables.V1", "=rel/p [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "ON"}}`, "cacheVariables.V1", "=ON [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "Release"}}`, "cacheVariables.V1", "=Release [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "a;/opt/b/"}}`, "cacheVariables.V1", "=a;/opt/b/ [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "/opt/x/"}}`, "cacheVariables.V1", "=/opt/x/ [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "F"}}`, "cacheVariables.V1", "=F [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "notfound"}}`, "cacheVariables.V1", "=notfound [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "notfound;/opt/a"}}`, "cacheVariables.V1", "=notfound;/opt/a [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": {"value": true}}}`, "cacheVariables.V1", "=TRUE [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "OFF"}}`, "cacheVariables.V1", "=OFF [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": "off;0;n;No;FALSE;ignore"}}`, "cacheVariables.V1", "=off;0;n;No;FALSE;ignore [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": "NOTFOUND;V1-NOTFOUND;/opt/a"}}`, "cacheVariables.V1", "=NOTFOUND;V1-NOTFOUND;/opt/a [cacheVariables.V1] not literal"},
		{`{"name": "a", "cacheVariables": {"V1": "NOTFOUND;V1-NOTFOUND;OFF"}}`, "cacheVariables.V1", "=NOTFOUND;V1-NOTFOUND;OFF [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": ""}}`, "cacheVariables.V1", "= [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": {"value": false}}}`, "cacheVariables.V1", "=FALSE [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": true}}`, "cacheVariables.V1", "=TRUE [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V1": {"type": "STRING", "value": "Release"}}}`, "cacheVariables.V1", "=Release [cacheVariables.V1]"},
		{`{"name": "a", "cacheVariables": {"V4": "V4-NOTFOUND"}}`, "cacheVariables.V4", "=V4-NOTFOUND [cacheVariables.V4] not literal"},
		{`{"name": "a", "cacheVariables": {"V4": {"type": "STRING", "value": "x-NOTFOUND"}}}`, "cacheVariables.V4", "=x-NOTFOUND [cacheVariables.V4] not literal"},
		{`{"name": "a", "cacheVariables": {"V4": {"type": "BOOL", "value": "NOTFOUND"}}}`, "cacheVariables.V4", "=NOTFOUND [cacheVariables.V4] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_MAKE_PROGRAM": "ninja"}}`, "cacheVariables.CMAKE_MAKE_PROGRAM", "=ninja [cacheVariables.CMAKE_MAKE_PROGRAM] not literal"},
		{`{"name": "a", "cacheVariables": {"CMAKE_MAKE_PROGRAM": {"type": "STRING", "value": "ninja"}}}`, "cacheVariables.CMAKE_MAKE_PROGRAM", "=ninja [cacheVariables.CMAKE_MAKE_PROGRAM]"},
	} {
		got := strings.Join(presetCells(t, "a", c.field, file(c.body)), " | ")
		if !strings.HasSuffix(got, c.want) {
			t.Errorf("%s %s: got %s, want %s", c.body, c.field, got, c.want)
		}
	}
}

// CMake's own modules rewrite some cache variables whatever their type,
// and a find_* of the project rewrites a value that holds a /, as
// measured against CMake 3.31.6 and 4.5.1 (cacheKept). A compiler, linker,
// manifest tool or toolchain file is literal only as one absolute and
// clean path: STRING gcc becomes /usr/bin/gcc and "/usr/bin/gcc;-m64"
// /usr/bin/gcc. CMAKE_RANLIB, CMAKE_EXECUTABLE_FORMAT, CMAKE_MAKE_PROGRAM
// and others are replaced or refused when false. CMAKE_Rust_COMPILER is
// replaced by the rustc rustup names. CMAKE_<LANG>_COMPILER_WORKS has no
// cache entry after configure, whatever the preset gives, and the
// variable reads TRUE. A value of any type that holds a / is literal only
// when each element is absolute and clean: STRING sub/tool2 under
// find_program becomes <cwd>/sub/tool2 and /usr/./bin/sh /usr/bin/sh. An
// element . or .. under find_path becomes <cwd>/ or its parent. A bare
// name stays literal (CMAKE_AR "ar").
// Planted breaks: toolPath missing a compiler; toolPaths missing
// CMAKE_MT; toolPath passing a list; replacedWhenOff ignored;
// replaced ignored; alwaysReplaced ignoring _COMPILER_WORKS; the slash
// rule dropped; the slash rule taking a bare name; dotElement dropped.
func TestPresetsCMakeModuleRewrites(t *testing.T) {
	cell := func(name, v string) string {
		body := `{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"` + name + `": ` + v + `}}]}`
		return strings.Join(presetCells(t, "a", "cacheVariables."+name, accepttest.File("CMakePresets.json", body)), " | ")
	}
	for _, c := range []struct{ name, value, want string }{
		{"CMAKE_C_COMPILER", `{"type": "STRING", "value": "gcc"}`, "=gcc [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "FILEPATH", "value": "gcc"}`, "=gcc [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "FILEPATH", "value": "/usr/bin/../bin/gcc"}`, "=/usr/bin/../bin/gcc [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "STRING", "value": "/usr/bin/gcc;-m64"}`, "=/usr/bin/gcc;-m64 [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "STRING", "value": "/usr/bin/gcc;/usr/bin/cc"}`, "=/usr/bin/gcc;/usr/bin/cc [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "STRING", "value": ""}`, "= [cacheVariables.CMAKE_C_COMPILER] not literal"},
		{"CMAKE_CXX_COMPILER", `{"type": "STRING", "value": "g++"}`, "=g++ [cacheVariables.CMAKE_CXX_COMPILER] not literal"},
		{"CMAKE_CUDA_HOST_COMPILER", `{"type": "STRING", "value": "g++"}`, "=g++ [cacheVariables.CMAKE_CUDA_HOST_COMPILER] not literal"},
		{"CMAKE_C_COMPILER", `{"type": "STRING", "value": "/usr/bin/gcc"}`, "=/usr/bin/gcc [cacheVariables.CMAKE_C_COMPILER]"},
		{"CMAKE_C_COMPILER", `"/usr/bin/cc"`, "=/usr/bin/cc [cacheVariables.CMAKE_C_COMPILER]"},
		{"CMAKE_C_COMPILER_LAUNCHER", `{"type": "STRING", "value": "env"}`, "=env [cacheVariables.CMAKE_C_COMPILER_LAUNCHER]"},
		{"CMAKE__COMPILER", `{"type": "STRING", "value": "x"}`, "=x [cacheVariables.CMAKE__COMPILER]"},
		{"CMAKE_LINKER", `{"type": "FILEPATH", "value": "ld"}`, "=ld [cacheVariables.CMAKE_LINKER] not literal"},
		{"CMAKE_LINKER", `{"type": "STRING", "value": "/usr/bin/ld;/usr/bin/ld"}`, "=/usr/bin/ld;/usr/bin/ld [cacheVariables.CMAKE_LINKER] not literal"},
		{"CMAKE_LINKER", `{"type": "STRING", "value": "/usr/bin/ld"}`, "=/usr/bin/ld [cacheVariables.CMAKE_LINKER]"},
		{"CMAKE_MT", `{"type": "STRING", "value": "ld"}`, "=ld [cacheVariables.CMAKE_MT] not literal"},
		{"CMAKE_MT", `{"type": "STRING", "value": "/usr/bin/ld"}`, "=/usr/bin/ld [cacheVariables.CMAKE_MT]"},
		{"CMAKE_LINKER_LINK", `{"type": "STRING", "value": "link"}`, "=link [cacheVariables.CMAKE_LINKER_LINK] not literal"},
		{"CMAKE_LINKER_LLD", `{"type": "STRING", "value": "lld-link"}`, "=lld-link [cacheVariables.CMAKE_LINKER_LLD] not literal"},
		{"CMAKE_LINKER_TYPE", `{"type": "STRING", "value": "LLD"}`, "=LLD [cacheVariables.CMAKE_LINKER_TYPE]"},
		{"CMAKE_TOOLCHAIN_FILE", `{"type": "STRING", "value": "tc.cmake"}`, "=tc.cmake [cacheVariables.CMAKE_TOOLCHAIN_FILE] not literal"},
		{"CMAKE_TOOLCHAIN_FILE", `{"type": "STRING", "value": "/tmp/tcd/tc.cmake"}`, "=/tmp/tcd/tc.cmake [cacheVariables.CMAKE_TOOLCHAIN_FILE]"},
		{"CMAKE_RANLIB", `{"type": "STRING", "value": "OFF"}`, "=OFF [cacheVariables.CMAKE_RANLIB] not literal"},
		{"CMAKE_RANLIB", `{"type": "STRING", "value": ""}`, "= [cacheVariables.CMAKE_RANLIB] not literal"},
		{"CMAKE_RANLIB", `{"type": "STRING", "value": "ranlib"}`, "=ranlib [cacheVariables.CMAKE_RANLIB]"},
		{"CMAKE_EXECUTABLE_FORMAT", `{"type": "STRING", "value": ""}`, "= [cacheVariables.CMAKE_EXECUTABLE_FORMAT] not literal"},
		{"CMAKE_EXECUTABLE_FORMAT", `{"type": "STRING", "value": "X"}`, "=X [cacheVariables.CMAKE_EXECUTABLE_FORMAT]"},
		{"CMAKE_MAKE_PROGRAM", `{"type": "STRING", "value": "OFF"}`, "=OFF [cacheVariables.CMAKE_MAKE_PROGRAM] not literal"},
		{"CMAKE_TAPI", `{"type": "STRING", "value": ""}`, "= [cacheVariables.CMAKE_TAPI] not literal"},
		{"CMAKE_HIP_PLATFORM", `{"type": "STRING", "value": "OFF"}`, "=OFF [cacheVariables.CMAKE_HIP_PLATFORM] not literal"},
		{"CMAKE_HIP_PLATFORM", `{"type": "STRING", "value": "amd"}`, "=amd [cacheVariables.CMAKE_HIP_PLATFORM]"},
		{"CMAKE_HIP_ARCHITECTURES", `{"type": "STRING", "value": ""}`, "= [cacheVariables.CMAKE_HIP_ARCHITECTURES] not literal"},
		{"CMAKE_Rust_COMPILER", `{"type": "FILEPATH", "value": "/root/.cargo/bin/rustc"}`, "=/root/.cargo/bin/rustc [cacheVariables.CMAKE_Rust_COMPILER] not literal"},
		{"CMAKE_AR", `{"type": "STRING", "value": "ar"}`, "=ar [cacheVariables.CMAKE_AR]"},
		{"CMAKE_AR", `{"type": "FILEPATH", "value": "/usr/bin/../bin/ar"}`, "=/usr/bin/../bin/ar [cacheVariables.CMAKE_AR] not literal"},
		{"V5", `{"type": "STRING", "value": "sub/tool2"}`, "=sub/tool2 [cacheVariables.V5] not literal"},
		{"V5", `{"type": "FILEPATH", "value": "sub/tool2"}`, "=sub/tool2 [cacheVariables.V5] not literal"},
		{"V5", `{"type": "STRING", "value": "/usr/./bin/sh"}`, "=/usr/./bin/sh [cacheVariables.V5] not literal"},
		{"V5", `{"type": "BOOL", "value": "a/b"}`, "=a/b [cacheVariables.V5] not literal"},
		{"V5", `{"type": "STRING", "value": "/opt/a;b"}`, "=/opt/a;b [cacheVariables.V5] not literal"},
		{"V5", `{"type": "STRING", "value": "/opt/a;/opt/b"}`, "=/opt/a;/opt/b [cacheVariables.V5]"},
		{"V5", `{"type": "STRING", "value": "tool"}`, "=tool [cacheVariables.V5]"},
		{"V5", `"/usr/bin/sh"`, "=/usr/bin/sh [cacheVariables.V5]"},
		{"CMAKE_C_COMPILER_WORKS", `{"type": "BOOL", "value": "ON"}`, "=ON [cacheVariables.CMAKE_C_COMPILER_WORKS] not literal"},
		{"CMAKE_C_COMPILER_WORKS", `{"type": "BOOL", "value": "OFF"}`, "=OFF [cacheVariables.CMAKE_C_COMPILER_WORKS] not literal"},
		{"CMAKE_C_COMPILER_WORKS", `true`, "=TRUE [cacheVariables.CMAKE_C_COMPILER_WORKS] not literal"},
		{"CMAKE_CXX_COMPILER_WORKS", `{"type": "STRING", "value": "TRUE"}`, "=TRUE [cacheVariables.CMAKE_CXX_COMPILER_WORKS] not literal"},
		{"CMAKE__COMPILER_WORKS", `{"type": "STRING", "value": "TRUE"}`, "=TRUE [cacheVariables.CMAKE__COMPILER_WORKS]"},
		{"CMAKE_C_COMPILER_WORKS_X", `{"type": "STRING", "value": "TRUE"}`, "=TRUE [cacheVariables.CMAKE_C_COMPILER_WORKS_X]"},
		{"V7", `{"type": "STRING", "value": "."}`, "=. [cacheVariables.V7] not literal"},
		{"V7", `{"type": "STRING", "value": ".."}`, "=.. [cacheVariables.V7] not literal"},
		{"V7", `{"type": "PATH", "value": "."}`, "=. [cacheVariables.V7] not literal"},
		{"V7", `{"type": "PATH", "value": ".."}`, "=.. [cacheVariables.V7] not literal"},
		{"V7", `{"type": "STRING", "value": "a;.."}`, "=a;.. [cacheVariables.V7]"},
		{"V7", `{"type": "STRING", "value": "..;.."}`, "=..;.. [cacheVariables.V7]"},
		{"V7", `{"type": "STRING", "value": "..."}`, "=... [cacheVariables.V7]"},
		{"V7", `{"type": "STRING", "value": "a;;b"}`, "=a;;b [cacheVariables.V7]"},
	} {
		if got := cell(c.name, c.value); !strings.HasSuffix(got, c.want) {
			t.Errorf("%s %s: got %s, want %s", c.name, c.value, got, c.want)
		}
	}
}

// What CMake refuses is an error: a preset that inherits itself, one it
// inherits that no file defines, a preset defined twice, a field of
// another type, a cache variable whose type is no string or whose value
// is null, and a file that is not JSON as the plugin reads it.
// Planted breaks: busy never set, so a cycle recurses without end; the
// second definition replacing the first; cacheValue taking a type of
// another kind; cacheValue taking a null value.
func TestPresetsRefuseWhatCMakeRefuses(t *testing.T) {
	for body, want := range map[string]string{
		`{"version": 6, "configurePresets": [{"name": "a", "inherits": "b"}, {"name": "b", "inherits": ["a"]}]}`:          `the configure preset "a" inherits itself`,
		`{"version": 6, "configurePresets": [{"name": "a", "inherits": "c"}]}`:                                            `inherits "c", which no file defines`,
		`{"version": 6, "configurePresets": [{"name": "a"}, {"name": "a"}]}`:                                              `the configure preset "a" is defined twice`,
		`{"version": 6, "configurePresets": [{"name": "a", "generator": 1}]}`:                                             "generator is no string",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": 1}}]}`:                                 "cacheVariables.X is neither a string nor null",
		`{"version": 6, "configurePresets": [{"name": "a", "environment": {"X": true}}]}`:                                 "environment.X is neither a string nor null",
		`{"version": 6, "configurePresets": [{"name": "a", "inherits": 1}]}`:                                              "inherits is neither a string nor an array",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": {"type": 5, "value": "x"}}}]}`:         "holds a type that is not a string",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": {"type": null, "value": "x"}}}]}`:      "holds a type that is not a string",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": {"type": {}, "value": "x"}}}]}`:        "holds a type that is not a string",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": {"type": "STRING", "value": null}}}]}`: "holds the value null",
		`{"version": 6, "configurePresets": [{"name": "a", "cacheVariables": {"X": {"value": null}}}]}`:                   "holds the value null",
		`{"version": 6, "configurePresets": [{"name": "a"}]} // c`:                                                        "the file is not JSON",
		`{"a": 1, "a": 2}`: `the key "a" is written twice`,
		`[]`:               "the file is no JSON object",
	} {
		got := strings.Join(presetCells(t, "a", "generator", accepttest.File("CMakePresets.json", body)), " | ")
		if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, want) {
			t.Errorf("%s: got %s, want %s", body, got, want)
		}
	}
}

// A preset spec takes preset and field and nothing of a call's, and only a
// field the kind reads. Planted break: presetSpec passing a command.
func TestPresetSpecs(t *testing.T) {
	b := ext.Build(t, `{"preset": "rel", "field": "cacheVariables.X"}`)
	if b.Error != nil || string(b.Spec) != `{"preset":"rel","field":"cacheVariables.X"}` || b.Description.Label != "cmake, configure preset rel, cacheVariables.X" {
		t.Fatalf("got %s, %+v, %v", b.Spec, b.Description, b.Error)
	}
	for spec, want := range map[string]string{
		`{"preset": "a", "field": "generator", "command": "project"}`: "write one or the other",
		`{"preset": "a"}`:                             "field is required with preset",
		`{"field": "generator"}`:                      "preset is required with field",
		`{"preset": "", "field": "generator"}`:        `preset is ""`,
		`{"preset": "a", "field": "hidden"}`:          `field is "hidden", which the kind does not read`,
		`{"preset": "a", "field": "cacheVariables."}`: `field is "cacheVariables."`,
		`{}`: "command is required",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}
