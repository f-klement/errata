package dependency

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// vcpkgManifest is a vcpkg.json with every form of dependency and override.
const vcpkgManifest = `{
  "name": "app",
  "version": "1.0.0",
  "builtin-baseline": "3426db05b996481ca31e95fff3734cf23e0f51bc",
  "dependencies": [
    "zlib",
    { "name": "fmt", "version>=": "10.1.1" },
    { "name": "boost-asio", "version>=": "1.83.0#2", "features": ["ssl"] },
    { "name": "curl", "platform": "windows & !arm", "version>=": "8.0.0" },
    { "name": "curl", "host": true }
  ],
  "overrides": [
    { "name": "zlib", "version": "1.2.13", "port-version": 1 },
    { "name": "fmt", "version": "10.1.1" },
    { "name": "date", "version-date": "2023-01-01" }
  ]
}
`

// vcpkg.json gives a dependency's version>= as a minimum, with its port
// version after the # as vcpkg writes it, and an override's version as
// ==, its port-version joined with a #; a bare name and an entry with no
// version>= give nothing. Planted breaks: the override read as a minimum;
// port-version left off the override; overrides not read at all.
func TestDependencyReadsVcpkg(t *testing.T) {
	run(t, []readCase{
		{"a bare name and an override", "zlib", "vcpkg.json", vcpkgManifest, "==1.2.13#1@vcpkg.json:13 [vcpkg.json overrides (range)]"},
		{"a minimum and an override", "fmt", "vcpkg.json", vcpkgManifest,
			">=10.1.1@vcpkg.json:7 [vcpkg.json dependencies (range)]; ==10.1.1@vcpkg.json:14 [vcpkg.json overrides (range)]"},
		{"a port version", "boost-asio", "vcpkg.json", vcpkgManifest, ">=1.83.0#2@vcpkg.json:8 [vcpkg.json dependencies (range)]"},
		{"a date", "date", "vcpkg.json", vcpkgManifest, "==2023-01-01@vcpkg.json:15 [vcpkg.json overrides (range)]"},
		{"another name", "Zlib", "vcpkg.json", vcpkgManifest, ""},
	})
}

// A dependency's platform is the condition of its version. Planted break:
// the platform left off.
func TestDependencyVcpkgPlatformIsTheCondition(t *testing.T) {
	got := extracttest.MustRun(t, build, of("curl", "vcpkg.json"), extracttest.Tracked(t, map[string]string{"vcpkg.json": vcpkgManifest}))
	if len(got) != 1 || got[0].Text != ">=8.0.0" || got[0].Condition != "windows & !arm" || got[0].At.Line != 9 {
		t.Fatalf("got %s", marked(got))
	}
}

// A version that is no string, a port-version that is no whole number, a
// field vcpkg does not read, an override with no version or two, and a
// second override of one port are refused, as vcpkg format-manifest
// refuses them; so are a field at the top vcpkg does not read, a name in
// upper case, a platform vcpkg cannot parse, a default-features that is
// no boolean, a version-date that is no date and a version-semver that is
// no semantic version. Planted breaks: the port-version's check passing a
// fraction; vcpkgEntry passing every field; vcpkgRefuses passing every
// field at the top; vcpkgPlatform passing an empty platform and one that
// mixes & and |; vcpkgValues passing a string default-features.
func TestDependencyVcpkgRefusesWhatVcpkgRefuses(t *testing.T) {
	for body, want := range map[string]string{
		`{"dependencies": [{"name": "x", "version>=": 1}]}`:                   "vcpkg.json: line 1: version>= of the package is a number, not a string",
		`{"overrides": [{"name": "x", "version": "1", "port-version": 1.5}]}`: "vcpkg.json: line 1: port-version of the override is a number, not a whole number",
		`{"overrides": [{"name": "x", "version": "1", "port-version": "1"}]}`: "port-version of the override is a string, not a whole number",
		`{"dependencies": [{"name": "x", "version>=": "1", "platform": []}]}`: "platform of the package is a list, not a string",
		`["x"]`: "the file is no mapping of keys",
		`{"dependencies": [{"name": "x", "version>=": "1", "unknown": 1}]}`:                        `the dependency holds the field "unknown", which vcpkg refuses`,
		`{"overrides": [{"name": "x", "version": "1", "extra": 1}]}`:                               `the override holds the field "extra", which vcpkg refuses`,
		`{"overrides": [{"name": "x"}]}`:                                                           "the override holds 0 of version",
		`{"overrides": [{"name": "x", "version": "1", "version-string": "2"}]}`:                    "the override holds 2 of version",
		`{"overrides": [{"name": "y", "version": "1"}, {"name": "y", "version": "2"}]}`:            "a second override of y, which vcpkg refuses",
		`{"dependencies": [{"name": "x", "version>=": "1"}], "dependecies": []}`:                   `the manifest holds the field "dependecies", which vcpkg refuses`,
		`{"dependencies": [{"name": "X", "version>=": "1"}]}`:                                      `the dependency's name is "X", which vcpkg refuses`,
		`{"dependencies": [{"name": "x", "version>=": "1", "platform": ""}]}`:                      `the dependency's platform "" is no platform expression`,
		`{"dependencies": [{"name": "x", "version>=": "1", "platform": "windows &&& linux"}]}`:     `the dependency's platform "windows &&& linux"`,
		`{"dependencies": [{"name": "x", "version>=": "1", "platform": "windows & arm | linux"}]}`: `the dependency's platform "windows & arm | linux"`,
		`{"dependencies": [{"name": "x", "version>=": "1", "platform": "(windows"}]}`:              `the dependency's platform "(windows"`,
		`{"dependencies": [{"name": "x", "version>=": "1", "default-features": "no"}]}`:            "the dependency's default-features is a string, not a boolean",
		`{"overrides": [{"name": "x", "version-date": "2024"}]}`:                                   `the override's version-date is "2024", which vcpkg refuses`,
		`{"overrides": [{"name": "x", "version-semver": "1.0"}]}`:                                  `the override's version-semver is "1.0", which vcpkg refuses`,
	} {
		if got := refusal(t, map[string]string{"vcpkg.json": body}, of("x", "vcpkg.json")); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}

// conanfile.txt gives each reference of [requires], [tool_requires] and
// [test_requires], a bare version as ==, a range as the text inside its
// brackets, and a range with options not literal; [options] and comments
// give nothing, and neither does a reference after " #". A header's text
// after its ] is ignored, as Conan 2.36 ignores it, and a reference a byte
// order mark starts names another package. Conan 1's [imports] is read
// and ignored, as Conan 2.36 reads and ignores it. Planted breaks: a
// reference in [options] read; the user and channel left on the version;
// the brackets left on; header taking the text after ] into the name;
// conanSections missing imports.
func TestDependencyReadsConanfileTxt(t *testing.T) {
	body := "[requires]\nzlib/1.2.13\nfmt/[>=8 <10]\n  boost/1.83.0@user/stable#abc  # c\n# openssl/3.0\nlz4/[~1.9, include_prerelease]\n" +
		"[tool_requires]\ncmake/3.27.0 # pinned\n[options]\nzlib/*:shared=True\nzlib/1.0\n[test_requires]\n\tgtest/cci.20230101\n"
	run(t, []readCase{
		{"a bare version", "zlib", "conanfile.txt", body, "==1.2.13@conanfile.txt:2 [conanfile.txt requires (range)]"},
		{"a range", "fmt", "conanfile.txt", body, ">=8 <10@conanfile.txt:3 [conanfile.txt requires (range)]"},
		{"user, channel and revision", "boost", "conanfile.txt", body, "==1.83.0@conanfile.txt:4 [conanfile.txt requires (range)]"},
		{"a commented line", "openssl", "conanfile.txt", body, ""},
		{"a range with options", "lz4", "conanfile.txt", body, "[~1.9, include_prerelease]!@conanfile.txt:6 [conanfile.txt requires (range)]"},
		{"a comment after it", "cmake", "conanfile.txt", body, "==3.27.0@conanfile.txt:8 [conanfile.txt tool_requires (range)]"},
		{"a version of no numbers", "gtest", "conanfile.txt", body, "cci.20230101@conanfile.txt:13 [conanfile.txt test_requires (range)]"},
		{"a header with text after it", "zlib", "conanfile.txt", "[requires] # c\nzlib/1.0\n", "==1.0@conanfile.txt:2 [conanfile.txt requires (range)]"},
		{"a mark that starts a reference", "zlib", "conanfile.txt", "[requires]\n\ufeffzlib/1.0\n", ""},
		{"Conan 1's imports", "zlib", "conanfile.txt", "[requires]\nzlib/1.3.1\n[imports]\nbin, *.dll -> ./bin\nzlib/9.0\n", "==1.3.1@conanfile.txt:2 [conanfile.txt requires (range)]"},
	})
}

// A conanfile.txt Conan 2 refuses is refused: a section it does not know,
// Conan 1's [build_requires] among them, one written twice, a line before
// the first section, a byte order mark that starts a later line among
// them, and a reference with no version. Planted breaks: header passing
// an unknown section; seen never set; line passing a bare name; line
// passing a line before the first section.
func TestDependencyConanfileTxtRefusesWhatConanRefuses(t *testing.T) {
	for body, want := range map[string]string{
		"[build_requires]\nzlib/1.0\n":              `"[build_requires]" is no section Conan 2 reads`,
		"[Requires]\nzlib/1.0\n":                    `"[Requires]" is no section Conan 2 reads`,
		"foo\n[requires]\nzlib/1.0\n":               `"foo" comes before any section`,
		"\n\ufeff[requires]\nzlib/1.3.1\n":          `"\ufeff[requires]" comes before any section`,
		"[requires]\nzlib/1.0\n[requires]\nfmt/1\n": "the section [requires] is written twice",
		"[layout]\ncmake_layout\n[layout]\n":        "the section [layout] is written twice",
		"[requires]\nzlib\n":                        `"zlib" is no reference of the form name/version`,
	} {
		if got := refusal(t, map[string]string{"conanfile.txt": body}, of("zlib", "conanfile.txt")); !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// A conanfile.txt that starts with one or two byte order marks is read as
// one without: Conan 2.36's loader reads the file with load_user_encoded,
// which drops a mark from the bytes and decodes the rest as utf_8_sig,
// which drops a second, and conan graph info resolves its requirements.
// A third mark is refused, as Conan refuses the line it starts. Planted
// breaks: readConanfileTxt keeping the mark; dropping only one.
func TestDependencyConanfileTxtDropsTheBOM(t *testing.T) {
	run(t, []readCase{
		{"a mark before the section", "zlib", "conanfile.txt", "\ufeff[requires]\nzlib/1.3.1\n", "==1.3.1@conanfile.txt:2 [conanfile.txt requires (range)]"},
		{"a mark before a blank line", "zlib", "conanfile.txt", "\ufeff\n[requires]\nzlib/1.3.1\n", "==1.3.1@conanfile.txt:3 [conanfile.txt requires (range)]"},
		{"two marks before the section", "zlib", "conanfile.txt", "\ufeff\ufeff[requires]\nzlib/1.3.1\n", "==1.3.1@conanfile.txt:2 [conanfile.txt requires (range)]"},
	})
	if got := refusal(t, map[string]string{"conanfile.txt": "\ufeff\ufeff\ufeff[requires]\nzlib/1.3.1\n"}, of("zlib", "conanfile.txt")); !strings.Contains(got, "comes before any section") {
		t.Errorf("three marks: got %q", got)
	}
}

// A conanfile.txt holding a control character, or a line end Python
// splits at and errata does not, is refused. Planted break: pythonBreak
// passing a form feed.
func TestDependencyConanfileTxtRefusesOtherLineEnds(t *testing.T) {
	for _, body := range []string{"[requires]\nzlib/1.0\fx/1\n", "[requires]\nzlib/1.0 \n", "[requires]\x00\n"} {
		if got := refusal(t, map[string]string{"conanfile.txt": body}, of("zlib", "conanfile.txt")); !strings.Contains(got, "a line end Python splits at") {
			t.Errorf("%q: got %q", body, got)
		}
	}
}

// conanPy is a conanfile.py with a literal attribute of each form, and
// requirements the recipe computes.
const conanPy = `from conan import ConanFile


class Helper:
    requires = "zlib/9.9"


class Pkg(ConanFile):
    name = "pkg"
    requires = "zlib/1.2.13", "fmt/[>=8 <10]"
    tool_requires = ["cmake/3.27.0",
                     'ninja/1.11.1']
    test_requires = ("gtest/1.14.0",)
    build_requires = f"meson/{V}"
    python_requires = "base/1.0"
    url = "https://example.com/zlib/1.0"

    def requirements(self):
        self.requires("boost/1.83.0")
        if self.options.ssl:
            self.requires("openssl/[>=3 <4]", force=True)
        # self.requires("lz4/1.9")
        self.requires(DEP)
`

// A conanfile.py's ConanFile class gives each literal string of its
// requires, tool_requires, build_requires, test_requires and
// python_requires; a tuple with no brackets, an f-string and a call in a
// method give their versions not literal; a comment, a string in no
// statement that requires, and another class give nothing literal.
// Planted breaks: Helper's attribute read as literal; the call in
// requirements() read as literal; the statement not ended at a line end, so
// url's string counts as a requirement.
func TestDependencyReadsConanfilePy(t *testing.T) {
	run(t, []readCase{
		{"another class and a tuple without brackets", "zlib", "conanfile.py", conanPy,
			"9.9!@conanfile.py:5 [conanfile.py (range)]; 1.2.13!@conanfile.py:10 [conanfile.py (range)]"},
		{"a list over two lines", "ninja", "conanfile.py", conanPy, "==1.11.1@conanfile.py:12 [conanfile.py (range)]"},
		{"a tuple", "gtest", "conanfile.py", conanPy, "==1.14.0@conanfile.py:13 [conanfile.py (range)]"},
		{"an f-string", "meson", "conanfile.py", conanPy, "{V}!@conanfile.py:14 [conanfile.py (range)]"},
		{"python_requires", "base", "conanfile.py", conanPy, "==1.0@conanfile.py:15 [conanfile.py (range)]"},
		{"a call in a method", "boost", "conanfile.py", conanPy, "1.83.0!@conanfile.py:19 [conanfile.py (range)]"},
		{"a call under an if", "openssl", "conanfile.py", conanPy, "[>=3 <4]!@conanfile.py:21 [conanfile.py (range)]"},
		{"a comment", "lz4", "conanfile.py", conanPy, ""},
	})
}

// A bytes literal is no reference Conan reads, so its version is not
// literal; a raw or a unicode string without a backslash is the string it
// writes. Planted break: isBytes reporting false.
func TestDependencyConanfilePyStringPrefixes(t *testing.T) {
	body := func(q string) string {
		return "from conan import ConanFile\n\nclass P(ConanFile):\n    requires = " + q + "\n"
	}
	run(t, []readCase{
		{"bytes", "x", "conanfile.py", body(`b"x/1.0"`), "1.0!@conanfile.py:4 [conanfile.py (range)]"},
		{"raw bytes", "x", "conanfile.py", body(`Rb'x/1.0'`), "1.0!@conanfile.py:4 [conanfile.py (range)]"},
		{"raw", "x", "conanfile.py", body(`r"x/1.0"`), "==1.0@conanfile.py:4 [conanfile.py (range)]"},
		{"unicode", "x", "conanfile.py", body(`u"x/1.0"`), "==1.0@conanfile.py:4 [conanfile.py (range)]"},
		{"triple quotes", "x", "conanfile.py", body(`"""x/1.0"""`), "1.0!@conanfile.py:4 [conanfile.py (range)]"},
	})
}

// A recipe errata cannot read the class of for sure gives no literal
// value: a method init, a decorator on the class, its name in code other
// than its header, a base errata does not know, code that sets names
// behind the literal reader. Measured against Conan 2.36's loader and
// requirements(): with each of these Conan used x/2.0 where errata had
// read x/1.0 literal, or the reverse. A class whose name starts with _ is
// passed over, as Conan passes it over, and a class in a docstring is no
// class. Planted breaks: conanRecipe taking a _ class; conanDecorated
// never finding the decorator; conanUses counting the header alone.
func TestDependencyConanfilePyRecipeClass(t *testing.T) {
	head := "from conan import ConanFile\n"
	run(t, []readCase{
		{"init", "x", "conanfile.py", head + "class A(ConanFile):\n    requires = 'x/1.0'\n    def init(self):\n        pass\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"_ base", "x", "conanfile.py", head + "class _B(ConanFile):\n    requires = \"x/1.0\"\nclass P(_B):\n    requires = \"x/2.0\"\n", "1.0!@conanfile.py:3 [conanfile.py (range)]; ==2.0@conanfile.py:5 [conanfile.py (range)]"},
		{"decorator", "x", "conanfile.py", head + "def d(c):\n    c.requires = \"x/2.0\"\n    return c\n@d\nclass P(ConanFile):\n    requires = \"x/1.0\"\n", "2.0!@conanfile.py:3 [conanfile.py (range)]; 1.0!@conanfile.py:7 [conanfile.py (range)]"},
		{"module setattr", "x", "conanfile.py", head + "class P(ConanFile):\n    requires = \"x/1.0\"\nV = \"x/2.0\"\nsetattr(P, \"requires\", V)\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"name used", "x", "conanfile.py", head + "class P(ConanFile):\n    requires = \"x/1.0\"\nQ = P\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"exec in body", "x", "conanfile.py", head + "class P(ConanFile):\n    requires = \"x/1.0\"\n    exec('requires = \"x/2.0\"')\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"vars in body", "x", "conanfile.py", head + "class P(ConanFile):\n    requires = \"x/1.0\"\n    vars()[\"requires\"] = \"x/2.0\"\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"unknown base", "x", "conanfile.py", "from conan import ConanFile as CF\nclass P(CF):\n    requires = \"x/1.0\"\n", "1.0!@conanfile.py:3 [conanfile.py (range)]"},
		{"docstring", "x", "conanfile.py", "\"\"\"\nclass Q(ConanFile):\n\"\"\"\n" + head + "class P(ConanFile):\n    requires = \"x/1.0\"\n", "==1.0@conanfile.py:6 [conanfile.py (range)]"},
		{"plain", "x", "conanfile.py", head + "class P(ConanFile):\n    requires = \"x/1.0\"\n", "==1.0@conanfile.py:3 [conanfile.py (range)]"},
	})
}

// A conanfile.py Conan refuses is refused, as measured against Conan 2.36:
// two classes that derive from ConanFile, a recipe class whose name starts
// with _ alone, an import of conans, Conan 1's module, a package required
// twice in one context, and a requirement attribute that is a property.
// A package required in both contexts, and an attribute assigned twice,
// whose second assignment replaces the first, are read. Planted breaks:
// conanRecipe passing two recipes; the _ class alone read as the recipe;
// add never starting a statement's references afresh; duplicate counting
// across contexts; conanProperty never matching; inherited ignoring the
// base class; inherited following one of two bases; conanRecipe taking a
// recipe with two bases for one errata follows; conanRebound never
// reporting a class rebound; conanRebound taking a del the code names the
// class after; conanRebound never taking a del, or taking a name that
// starts with del for one; conanRebound taking the first binding for the
// last; conanUnbound keeping every class.
// The recipe class bound to a constant after its body, P = None, is
// refused (Conan: no subclass of ConanFile), and beside a second recipe
// class Conan reads that one.
func TestDependencyConanfilePyRefusesWhatConanRefuses(t *testing.T) {
	head := "from conan import ConanFile\n"
	for body, want := range map[string]string{
		"class A(ConanFile):\n    requires = 'zlib/1.0'\nclass B(conan.ConanFile):\n    requires = 'zlib/2.0'\n": "line 3: a second class that derives from ConanFile, B after A",
		head + "class B(ConanFile):\n    requires = 'zlib/1.0'\nclass P(B):\n    requires = 'zlib/2.0'\n":        "a second class that derives from ConanFile, P after B",
		head + "class _P(ConanFile):\n    requires = 'zlib/1.0'\n":                                               "line 2: no class whose name does not start with _ derives from ConanFile",
		"from conans import ConanFile\nclass P(ConanFile):\n    requires = 'zlib/1.0'\n":                         "line 1: the recipe imports conans, Conan 1's module",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\n    test_requires = 'zlib/2.0'\n":                "line 4: the class P requires zlib twice in one context (requires and test_requires)",
		head + "class P(ConanFile):\n    tool_requires = ['zlib/1.0', f'zlib/{V}']\n":                            "line 3: the class P requires zlib twice in one context (tool_requires and build_requires)",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\n    requires = property(lambda s: 'zlib/2.0')\n": "line 4: a requirement attribute is a property",
		head + "class _P(ConanFile):\n    requires = 'zlib/1.0'\nsetattr(_P, 'requires', 'zlib/2.0')\n":          "no class whose name does not start with _",
		head + "class _B(ConanFile):\n    requires = 'zlib/8.0'\nclass P(_B):\n    test_requires = 'zlib/1.0'\n": "line 5: the class P requires zlib twice in one context (requires and test_requires)",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nP = None\n":                                      "line 4: the recipe class P is bound to a constant or deleted after its body",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nP = 'p'\n":                                       "line 4: the recipe class P is bound to a constant or deleted after its body",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\ndel P\n":                                         "line 4: the recipe class P is bound to a constant or deleted after its body",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nP = None\nprint(P)\n":                            "line 4: the recipe class P is bound to a constant or deleted after its body",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nP = None\nP = 2\n":                               "line 5: the recipe class P is bound to a constant or deleted after its body",
	} {
		if got := refusal(t, map[string]string{"conanfile.py": body}, of("zlib", "conanfile.py")); !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
	for _, body := range []string{head + "class _P(ConanFile):\n    requires = 'zlib/1.0'\nP = _P\n", head + "class _P(ConanFile):\n    requires = 'zlib/1.0'\nif True:\n    class P(_P):\n        pass\n",
		head + "class P(ConanFile):\n    tool_requires = requires = 'zlib/1.0'\n", head + "class P(ConanFile):\n    requires = 'zlib/1.0'\n    requires = 'zlib/2.0'\n",
		head + "class _B(ConanFile):\n    requires = 'zlib/8.0'\nclass P(_B):\n    requires = ('y/' + '1.0',)\n    test_requires = 'zlib/1.0'\n",
		"P = None\n" + head + "class P(ConanFile):\n    requires = 'zlib/1.0'\n", "P = 1\ndel P\n" + head + "class P(ConanFile):\n    requires = 'zlib/1.0'\n",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nclass _Q(ConanFile):\n    requires = 'zlib/2.0'\nP = None\nfor P in (_Q,):\n    pass\n",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nclass _Q(ConanFile):\n    requires = 'zlib/2.0'\nP = None\n(P := _Q)\n",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nclass _Q(ConanFile):\n    requires = 'zlib/2.0'\ndel P\nfor P in (_Q,):\n    pass\n",
		head + "class delta(ConanFile):\n    requires = 'zlib/1.0'\ndelta = make()\n", head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nX = dict(\nP = None\n)\n",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nclass _Q(ConanFile):\n    requires = 'zlib/2.0'\nP = None\nP, = (_Q,)\n",
		head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nP = None\nP = Q\n"} {
		if _, err := fromData("conanfile.py", "zlib", body); err != nil {
			t.Errorf("%q: refused (%v), which Conan may read", body, err)
		}
	}
	rebound := head + "class P(ConanFile):\n    requires = 'zlib/1.0'\nclass Q(ConanFile):\n    requires = 'zlib/1.3'\nP = None\n"
	if got, want := values(t, map[string]string{"conanfile.py": rebound}, of("zlib", "conanfile.py")), "==1.3@conanfile.py:5"; !strings.Contains(got, want) {
		t.Errorf("a recipe class rebound beside another: got %s, want Q's %s", got, want)
	}
	two := head + "class _A(ConanFile):\n    requires = 'zlib/8.0'\nclass _C(ConanFile):\n    pass\nclass P(_A, _C):\n    test_requires = 'zlib/1.0'\n"
	if got, want := values(t, map[string]string{"conanfile.py": two}, of("zlib", "conanfile.py")), "1.0!@conanfile.py:7"; !strings.HasPrefix(got, "8.0!") || !strings.Contains(got, want) {
		t.Errorf("a recipe with two bases: got %s, want every value not literal, with %s", got, want)
	}
}

// Each reference of the package in a conanfile.txt's [requires], among
// other packages', comments and other sections, each written once, as
// Conan demands, comes back at its own line with its version, whatever the
// line ends and the blanks around it.
// Planted break: eachLine reading \r\n as two line ends.
func TestPropertyConanReferenceSitsAtItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		end := rapid.SampledFrom(lineEnds).Draw(t, "end")
		var b strings.Builder
		var want []string
		line := 1
		section := "requires"
		seen := map[string]bool{section: true}
		b.WriteString("[requires]" + end)
		for range rapid.IntRange(0, 8).Draw(t, "lines") {
			line++
			switch rapid.IntRange(0, 4).Draw(t, "form") {
			case 0:
				next := rapid.SampledFrom([]string{"requires", "options", "generators", "tool_requires"}).Draw(t, "section")
				if seen[next] {
					b.WriteString("# " + next + end)
					continue
				}
				section, seen[next] = next, true
				b.WriteString("[" + section + "]" + end)
			case 1:
				b.WriteString(rapid.SampledFrom([]string{"# x/9", "", "  ", "y/1.0", "y/*:shared=True"}).Draw(t, "other") + end)
			default:
				v := rapid.StringMatching(`[0-9]{1,2}\.[0-9]{1,2}`).Draw(t, "version")
				pad := rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "pad")
				b.WriteString(pad + "x/" + v + rapid.SampledFrom([]string{"", "@u/c", "#r", " # c"}).Draw(t, "tail") + pad + end)
				if section == "requires" || section == "tool_requires" {
					want = append(want, "=="+v+"@"+strconv.Itoa(line))
				}
			}
		}
		got, err := fromData("conanfile.txt", "x", b.String())
		if err != nil {
			t.Fatalf("%v\n%q", err, b.String())
		}
		var texts []string
		for _, v := range got {
			texts = append(texts, v.Text+"@"+strconv.Itoa(v.At.Line))
		}
		if strings.Join(texts, " ") != strings.Join(want, " ") {
			t.Fatalf("got %q, want %q\n%q", texts, want, b.String())
		}
	})
}

// What vcpkg reads stays read: a platform of each form vcpkg documents is
// the condition, a date and a semantic version of each form are the
// override's version, and port version 0 is left out, as vcpkg writes it.
// Planted breaks: vcpkgPlatform refusing a negated parenthesis;
// vcpkgOverride writing #0.
func TestDependencyVcpkgReadsWhatVcpkgReads(t *testing.T) {
	dep := func(platform string) string {
		return `{"dependencies": [{"name": "x", "version>=": "1.0#0", "platform": "` + platform + `"}]}`
	}
	run(t, []readCase{
		{"and", "x", "vcpkg.json", dep("windows & !arm"), ">=1.0@vcpkg.json:1 [vcpkg.json dependencies (range)]"},
		{"or in parentheses", "x", "vcpkg.json", dep("!(osx | ios) & x64"), ">=1.0@vcpkg.json:1 [vcpkg.json dependencies (range)]"},
		{"port version 0", "x", "vcpkg.json", `{"overrides": [{"name": "x", "version": "1.0", "port-version": 0}]}`, "==1.0@vcpkg.json:1 [vcpkg.json overrides (range)]"},
		{"date", "x", "vcpkg.json", `{"overrides": [{"name": "x", "version-date": "2024-01-02.1"}]}`, "==2024-01-02.1@vcpkg.json:1 [vcpkg.json overrides (range)]"},
		{"semver", "x", "vcpkg.json", `{"overrides": [{"name": "x", "version-semver": "1.0.0-rc.1+b2"}]}`, "==1.0.0-rc.1+b2@vcpkg.json:1 [vcpkg.json overrides (range)]"},
	})
	for _, platform := range []string{"windows & !arm", "!(osx | ios) & x64"} {
		got, err := fromData("vcpkg.json", "x", dep(platform))
		if err != nil || len(got) != 1 || got[0].Condition != platform {
			t.Errorf("%s: got %+v, %v", platform, got, err)
		}
	}
}
