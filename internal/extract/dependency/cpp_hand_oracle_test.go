package dependency

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// handConanPy are the conanfile.py files the review of #83 wrote by hand,
// each a form of Python around a recipe class that the generator of
// TestConanOracle draws rarely or not at all.
var handConanPy = map[string]string{
	"plain":               "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"init_dunder":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    def __init__(self, *a, **k):\n        self.requires = \"x/2.0\"\n        super().__init__(*a, **k)\n",
	"module_reassign":     "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP.requires = \"x/2.0\"\n",
	"module_setattr":      "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nV = \"x/2.0\"\nsetattr(P, \"requires\", V)\n",
	"decorator":           "from conan import ConanFile\ndef d(c):\n    c.requires = \"x/2.0\"\n    return c\n@d\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"underscore_base":     "from conan import ConanFile\nclass _B(ConanFile):\n    requires = \"x/1.0\"\nclass P(_B):\n    requires = \"x/2.0\"\n",
	"underscore_only":     "from conan import ConanFile\nclass _P(ConanFile):\n    requires = \"x/1.0\"\n",
	"subclass_two":        "from conan import ConanFile\nclass B(ConanFile):\n    requires = \"x/1.0\"\nclass P(B):\n    requires = \"x/2.0\"\n",
	"twice_in_body":       "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    requires = \"x/2.0\"\n",
	"if_in_body":          "from conan import ConanFile\nimport os\nclass P(ConanFile):\n    if os.environ.get(\"NOPE\"):\n        requires = \"x/1.0\"\n    else:\n        requires = \"x/2.0\"\n",
	"for_in_body":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    for _i in range(1):\n        requires = \"x/2.0\"\n",
	"del_in_body":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    del requires\n",
	"augmented_list":      "from conan import ConanFile\nclass P(ConanFile):\n    requires = [\"x/1.0\"]\n    requires += [\"y/1\"]\n",
	"walrus_body":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    _z = (requires := \"x/2.0\")\n",
	"tuple_unpack":        "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    requires, _o = \"x/2.0\", 1\n",
	"annotated":           "from conan import ConanFile\nclass P(ConanFile):\n    requires: str = \"x/1.0\"\n",
	"chained":             "from conan import ConanFile\nclass P(ConanFile):\n    tool_requires = requires = \"x/1.0\"\n",
	"nested_class":        "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    class Inner:\n        requires = \"x/2.0\"\n",
	"multiline_header":    "from conan import ConanFile\nclass P(\n    ConanFile\n):\n    requires = \"x/1.0\"\n",
	"conans_import":       "from conans import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"aliased":             "from conan import ConanFile as CF\nclass P(CF):\n    requires = \"x/1.0\"\n",
	"set_name_method":     "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    def configure(self):\n        self.requires = None\n",
	"requirements_dup":    "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    def requirements(self):\n        self.requires(\"x/2.0\")\n",
	"requirements_force":  "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    def requirements(self):\n        self.requires(\"x/2.0\", force=True)\n",
	"build_requires_attr": "from conan import ConanFile\nclass P(ConanFile):\n    build_requires = \"x/1.0\"\n",
	"python_requires_x":   "from conan import ConanFile\nclass P(ConanFile):\n    python_requires = \"x/1.0\"\n",
	"implicit_concat":     "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/\" \"1.0\"\n",
	"raw_string":          "from conan import ConanFile\nclass P(ConanFile):\n    requires = r\"x/1.0\"\n",
	"unicode_prefix":      "from conan import ConanFile\nclass P(ConanFile):\n    requires = u\"x/1.0\"\n",
	"triple_quoted":       "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"\"\"x/1.0\"\"\"\n",
	"docstring_class":     "\"\"\"\nclass Q(ConanFile):\n\"\"\"\nfrom conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"version_range_space": "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/[>=1.0 <2]\"\n",
	"ref_spaces":          "from conan import ConanFile\nclass P(ConanFile):\n    requires = \" x/1.0 \"\n",
	"property":            "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    requires = property(lambda s: \"x/2.0\")\n",
	"class_reopen_dict":   "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    vars()[\"requires\"] = \"x/2.0\"\n",
	"locals_update":       "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    locals().update(requires=\"x/2.0\")\n",
	"exec_body":           "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n    exec('requires = \"x/2.0\"')\n",
	"semicolon":           "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"; requires = \"x/2.0\"\n",
	"bom":                 "\ufefffrom conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"rebound_none":        "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP = None\n",
	"rebound_str":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP = \"p\"\n",
	"rebound_annotated":   "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP: object = None\n",
	"rebound_del":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\ndel P\n",
	"rebound_twice":       "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP = None\nP = 2\n",
	"rebound_beside_q":    "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nclass Q(ConanFile):\n    requires = \"x/1.3\"\nP = None\n",
	"bound_before":        "from conan import ConanFile\nP = None\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"rebound_tuple":       "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nclass _Q(ConanFile):\n    requires = \"x/2.0\"\nP = None\nP, = (_Q,)\n",
	"del_before":          "P = 1\ndel P\nfrom conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\n",
	"rebound_for":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nclass _Q(ConanFile):\n    requires = \"x/2.0\"\nP = None\nfor P in (_Q,):\n    pass\n",
	"rebound_walrus":      "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nclass _Q(ConanFile):\n    requires = \"x/2.0\"\nP = None\n(P := _Q)\n",
	"rebound_use":         "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nP = None\nprint(P)\n",
	"del_then_for":        "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nclass _Q(ConanFile):\n    requires = \"x/2.0\"\ndel P\nfor P in (_Q,):\n    pass\n",
	"keyword_p":           "from conan import ConanFile\nclass P(ConanFile):\n    requires = \"x/1.0\"\nX = dict(\nP = None\n)\n",
}

// handVcpkg are the vcpkg.json manifests the review of #83 wrote by hand:
// fields and formats vcpkg refuses, and port versions.
var handVcpkg = map[string]string{
	"top_unknown":      `{"dependencies": [{"name": "x", "version>=": "1.0"}], "dependecies": []}`,
	"ge_port0":         `{"dependencies": [{"name": "x", "version>=": "1.0#0"}]}`,
	"ge_port2":         `{"dependencies": [{"name": "x", "version>=": "1.0#2"}]}`,
	"ov_hash_in_ver":   `{"dependencies": ["x"], "overrides": [{"name": "x", "version": "1.0#2"}]}`,
	"ov_port0":         `{"dependencies": ["x"], "overrides": [{"name": "x", "version": "1.0", "port-version": 0}]}`,
	"dup_dep":          `{"dependencies": [{"name": "x", "version>=": "1.0"}, {"name": "x", "version>=": "2.0"}]}`,
	"empty_platform":   `{"dependencies": [{"name": "x", "version>=": "1.0", "platform": ""}]}`,
	"bad_platform":     `{"dependencies": [{"name": "x", "version>=": "1.0", "platform": "windows &&& linux"}]}`,
	"bad_ge":           `{"dependencies": [{"name": "x", "version>=": "abc def"}]}`,
	"semver_bad":       `{"dependencies": ["x"], "overrides": [{"name": "x", "version-semver": "1.0"}]}`,
	"date_bad":         `{"dependencies": ["x"], "overrides": [{"name": "x", "version-date": "2024"}]}`,
	"ge_on_bare_dep":   `{"dependencies": ["x", {"name": "x", "version>=": "1.0"}]}`,
	"upper_name":       `{"dependencies": [{"name": "X", "version>=": "1.0"}]}`,
	"ov_not_dep":       `{"overrides": [{"name": "x", "version": "1.0"}]}`,
	"feature_dep":      `{"dependencies": [{"name": "x", "version>=": "1.0", "features": ["a"]}], "features": {"f": {"description": "d", "dependencies": [{"name": "x", "version>=": "3.0"}]}}}`,
	"ge_spaces":        `{"dependencies": [{"name": "x", "version>=": " 1.0 "}]}`,
	"ge_number":        `{"dependencies": [{"name": "x", "version>=": 1.0}]}`,
	"name_dollar_key":  `{"dependencies": [{"name": "x", "version>=": "1.0", "$c": 1}]}`,
	"default_features": `{"dependencies": [{"name": "x", "version>=": "1.0", "default-features": "no"}]}`,
}

// handConanTxt are the conanfile.txt files the review of #83 wrote by hand.
var handConanTxt = map[string]string{
	"comment_space":   "[requires]\nx/1.0 # c\n",
	"comment_nospace": "[requires]\nx/1.0#c\n",
	"comment_tab":     "[requires]\nx/1.0\t# c\n",
	"before_section":  "x/1.0\n[requires]\n",
	"header_comment":  "[requires] # c\nx/1.0\n",
	"header_space":    "[ requires ]\nx/1.0\n",
	"two_refs_line":   "[requires]\nx/1.0 y/2.0\n",
	"user_channel":    "[requires]\nx/1.0@u/c\n",
	"range_spaces":    "[requires]\nx/[ >=1.0 <2 ]\n",
	"options_after":   "[requires]\nx/1.0\n[options]\nx/*:shared=True\n",
	"dup_ref":         "[requires]\nx/1.0\nx/2.0\n",
	"semicolon":       "[requires]\nx/1.0; y/1\n",
	"layout_ref":      "[layout]\nx/1.0\n",
	"crlf":            "[requires]\r\nx/1.0\r\n",
	"bom":             "\ufeff[requires]\nx/1.0\n",
	"bom_blank":       "\ufeff\n[requires]\nx/1.0\n",
	"bom_comment":     "\ufeff# c\n[requires]\nx/1.0\n",
	"bom_two":         "\ufeff\ufeff[requires]\nx/1.0\n",
	"bom_three":       "\ufeff\ufeff\ufeff[requires]\nx/1.0\n",
	"bom_line_two":    "\n\ufeff[requires]\nx/1.0\n",
	"bom_reference":   "[requires]\n\ufeffx/1.0\n",
	"header_trailing": "[requires] junk\nx/1.0\n",
	"imports_section": "[requires]\nx/1.0\n[imports]\nbin, *.dll -> ./bin\n",
}

// TestCppOracleHandCases holds the readers to Conan and vcpkg over the
// hand-written files, as the generated oracles do: no literal value the
// tool does not give, and no value from a file the tool refuses as it
// loads it. Conan's refusals in requirements(), such as a duplicated
// requirement, are logged: errata does not run the method. Before the
// fixes of #83's review it failed on the _ base, the decorator, the
// module setattr, exec and vars() in the body, the lone _ class, two
// recipe classes, Conan 1's import, and on vcpkg's root field, platform,
// default-features and version formats.
func TestCppOracleHandCases(t *testing.T) {
	python, vcpkg := os.Getenv("ERRATA_CONAN_ORACLE"), os.Getenv("ERRATA_VCPKG_ORACLE")
	if python == "" && vcpkg == "" {
		t.Skip("ERRATA_CONAN_ORACLE and ERRATA_VCPKG_ORACLE name no tool")
	}
	root := t.TempDir()
	if err := os.WriteFile(root+"/.vcpkg-root", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range handFiles(python, vcpkg) {
		var want []string
		var refused string
		if c.file == "vcpkg.json" {
			want, refused = vcpkgSays(t, vcpkg, root, c.body)
		} else {
			want, refused = conanSays(t, python, c.file, c.body)
		}
		got, err := fromData(c.file, "x", c.body)
		switch {
		case refused != "" && err == nil && len(got) > 0 && !strings.HasPrefix(refused, "in requirements(): "):
			t.Errorf("%s %s: the tool refuses it (%s) and errata reads %s", c.file, c.name, refused, marked(got))
		case refused != "" || err != nil:
			t.Logf("%s %s: tool %q, errata %v, %s", c.file, c.name, refused, err, marked(got))
		default:
			for _, v := range got {
				text := v.Text
				if c.file == "vcpkg.json" {
					text += "|" + v.Condition
				}
				if !v.NotLiteral && !slices.Contains(want, text) {
					t.Errorf("%s %s: errata reads %s literal, the tool %q", c.file, c.name, text, want)
				}
			}
		}
	}
}

// handFile is one hand-written file of a test: its name, its case and its
// text.
type handFile struct{ file, name, body string }

// handFiles are the hand-written files of the tools named, in a fixed
// order.
func handFiles(python, vcpkg string) []handFile {
	var out []handFile
	add := func(file string, cases map[string]string) {
		names := make([]string, 0, len(cases))
		for n := range cases {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			out = append(out, handFile{file, n, cases[n]})
		}
	}
	if python != "" {
		add("conanfile.py", handConanPy)
		add("conanfile.txt", handConanTxt)
	}
	if vcpkg != "" {
		add("vcpkg.json", handVcpkg)
	}
	return out
}
