package meson

import (
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// optionRule is an options file, the meson.build beside it, a spec and
// the cells the kind reads from them.
type optionRule struct {
	spec, options, build string
	want                 []string
}

func checkOptionRules(t *testing.T, rules map[string]optionRule) {
	t.Helper()
	for name, r := range rules {
		files := []wire.File{accepttest.File("meson_options.txt", r.options)}
		if r.build != "" {
			files = append(files, accepttest.File("meson.build", r.build))
		}
		got := cells(ext.Extract(t, r.spec, files...))
		if strings.Join(got, "\n") != strings.Join(r.want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, strings.Join(got, "\n  "), strings.Join(r.want, "\n  "))
		}
	}
}

// An option() value is literal only when its options file is option()
// calls of the model alone, and the meson.build beside it has a
// project() first whose default_options the model takes, and nothing
// either Meson refuses. Each row is a form both Mesons were seen to
// accept, refuse or read otherwise in a pod. Planted breaks, each failing
// its row: optionsFileWhy passing a statement other than option();
// optionModelWhy passing a name with a dot, or an empty one;
// keywordModelWhy passing deprecated; optionsWhy passing both options
// files; entryWhy passing a key no option() names; entryWhy passing a
// builtin's value outside builtinValues; options judging each option()
// by the spec's name; setupFails passing a dependency() named twice;
// emptyName passing an empty name; reserved passing a name or a prefix;
// boundsWhy passing a value past max or an element outside choices;
// options passing a repeated name; optionTypes passing a feature's 'on',
// a boolean's 'true' or a string option's array; optionWhy passing a
// boolean for an integer option.
func TestOptionModel(t *testing.T) {
	plain := "project('p')\n"
	str := "option('o', type: 'string', value: 'x')\n"
	checkOptionRules(t, map[string]optionRule{
		"literal":       {optO, str, plain, []string{"meson_options.txt:1=x [value]"}},
		"builtin entry": {optO, str, "project('p', default_options: ['warning_level=2', 'buildtype=release'])\n", []string{"meson_options.txt:1=x [value]"}},
		"own entry":     {optO, str, "project('p', default_options: ['o=b'])\n", []string{"meson_options.txt:1='x' [value] (project()'s default_options, which set the option) not literal"}},
		"unnamed spec, own entry": {`{"call": "option", "kwarg": "value"}`,
			"option('a', type: 'string', value: 'x')\noption('b', type: 'string', value: 'y')\n", "project('p', default_options: ['b=z'])\n", []string{"meson_options.txt:1=x [value]", "meson_options.txt:2='y' [value] (project()'s default_options, which set the option) not literal"}},
		"unknown entry":           {optO, str, "project('p', default_options: ['zz=1'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"zz=1\", which names no option() of the options file and no builtin the model takes, which Meson refuses) not literal"}},
		"entry in caps":           {optO, str, "project('p', default_options: ['O=b'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"O=b\", which names no option() of the options file and no builtin the model takes, which Meson refuses) not literal"}},
		"entry with a space":      {optO, str, "project('p', default_options: ['o =b'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"o =b\", which names no option() of the options file and no builtin the model takes, which Meson refuses) not literal"}},
		"entry twice":             {optO, str, "project('p', default_options: ['o=b', 'o=a'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"o=a\", no =, or a name given twice) not literal"}},
		"builtin bad value":       {optO, str, "project('p', default_options: ['warning_level=9'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"warning_level=9\", a value of a builtin option the model does not take) not literal"}},
		"subproject entry":        {optO, str, "project('p', default_options: ['sub:o=b'])\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \"sub:o=b\", which names no option() of the options file and no builtin the model takes, which Meson refuses) not literal"}},
		"entry a string":          {optO, str, "project('p', default_options: 'o=b')\n", []string{"meson_options.txt:1='x' [value] (project()'s default_options, which set the option) not literal"}},
		"dotted name":             {optO, str + "option('a.b', type: 'string', value: 'y')\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: a name with other than letters, digits, _ and -, which Meson refuses) not literal"}},
		"empty name":              {optO, str + "option('', type: 'string', value: 'y')\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: other than one literal name, which the model does not take) not literal"}},
		"deprecated":              {optO, "option('o', type: 'string', value: 'x', deprecated: 'n')\noption('n', type: 'string')\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 1: the keyword deprecated with other than true or false, which renames or maps values) not literal"}},
		"assignment":              {optO, str + "x = 1\n", plain, []string{"meson_options.txt:1='x' [value] (the statement at line 2: a statement other than an option() call, which Meson refuses in an options file) not literal"}},
		"call in a value":         {optO, "option('o', type: 'string', value: get_option('p'))\n", plain, []string{"meson_options.txt:1=get_option('p') [value] (the option() at line 1: the keyword value with a value errata cannot read) not literal"}},
		"boolean for an integer":  {optO, "option('o', type: 'integer', value: true)\n", plain, []string{"meson_options.txt:1=true [value] (the option() at line 1: a value of another type than the option's integer, which Meson refuses or converts) not literal"}},
		"value by name":           {optO, "option('o', type: 'integer', value: x)\n", plain, []string{"meson_options.txt:1=x [value] (the option() at line 1: the keyword value with a value errata cannot read) not literal"}},
		"array from a string":     {optO, "option('o', type: 'array', value: 'a,b')\n", plain, []string{"meson_options.txt:1='a,b' [value] (the option() at line 1: a value of another type than the option's array, which Meson refuses or converts) not literal"}},
		"integer from a string":   {optO, "option('o', type: 'integer', value: '5')\n", plain, []string{"meson_options.txt:1='5' [value] (the option() at line 1: a value of another type than the option's integer, which Meson refuses or converts) not literal"}},
		"error beside":            {optO, str, plain + "error('stop')\n", []string{"meson_options.txt:1=x [value]"}},
		"dependency twice beside": {optO, str, plain + "dependency('z', 'z', required: false)\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: the dependency() at line 2, which names a dependency twice, which Meson refuses) not literal"}},
		"project not first":       {optO, str, "x = 1\nproject('p')\n", []string{"meson_options.txt:1='x' [value] (the meson.build beside the file: a file whose first statement is not a project() call) not literal"}},
		"reserved":                {optO, str + "option('prefix', type: 'string', value: 'x')\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: a name Meson reserves) not literal"}},
		"reserved prefix":         {optO, str + "option('b_x', type: 'string', value: 'x')\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: a name Meson reserves) not literal"}},
		"past max":                {optO, "option('o', type: 'integer', min: 1, max: 5, value: 9)\n", plain, []string{"meson_options.txt:1=9 [value] (the option() at line 1: a value past the option's max) not literal"}},
		"within bounds":           {optO, "option('o', type: 'integer', min: 1, max: 50, value: 9)\n", plain, []string{"meson_options.txt:1=9 [value]"}},
		"array choices":           {optO, "option('o', type: 'array', choices: ['a', 'b'], value: ['a', 'c'])\n", plain, []string{"meson_options.txt:1=['a', 'c'] [value] (the option() at line 1: an element outside the option's choices) not literal"}},
		"repeated":                {optO, str + "option('o', type: 'string', value: 'y')\n", plain, []string{"meson_options.txt:1='x' [value] (a later option() of the same name, which Meson keeps) not literal", "meson_options.txt:2=y [value]"}},
		"feature on":              {optO, "option('o', type: 'feature', value: 'on')\n", plain, []string{"meson_options.txt:1='on' [value] (the option() at line 1: a value of another type than the option's feature, which Meson refuses or converts) not literal"}},
		"boolean string":          {optO, "option('o', type: 'boolean', value: 'true')\n", plain, []string{"meson_options.txt:1='true' [value] (the option() at line 1: a value of another type than the option's boolean, which Meson refuses or converts) not literal"}},
		"string array":            {optO, "option('o', type: 'string', value: ['a'])\n", plain, []string{"meson_options.txt:1=['a'] [value] (the option() at line 1: a value of another type than the option's string, which Meson refuses or converts) not literal"}},
		"combo without choices":   {optO, "option('o', type: 'combo', value: 'a')\n", plain, []string{"meson_options.txt:1='a' [value] (the option() at line 1: a value of another type than the option's combo, which Meson refuses or converts) not literal"}},
		"big integer":             {optO, "option('o', type: 'integer', value: 99999999999999999999)\n", plain, []string{"meson_options.txt:1=99999999999999999999 [value] (the option() at line 1: the keyword value with a value errata cannot read) not literal"}},
	})
}

// Two options files beside each other fail the setup, whichever the
// request names first.
func TestBothOptionsFiles(t *testing.T) {
	reply := ext.Extract(t, optO, accepttest.File("meson_options.txt", "option('o', type: 'string', value: 'old')\n"),
		accepttest.File("meson.options", "option('o', type: 'string', value: 'new')\n"), accepttest.File("meson.build", "project('p')\n"))
	if got := cells(reply); slices.ContainsFunc(got, func(c string) bool { return !strings.HasSuffix(c, "not literal") }) {
		t.Errorf("got %q, want every value not literal", got)
	}
}

// A dependency() with an empty string among its names gives no literal value, since
// Meson drops it before it reads the others; one that names a dependency
// twice fails the setup, and with it every value of the file.
func TestDependencyNames(t *testing.T) {
	first := `{"call": "dependency", "positional": 0}`
	checkRules(t, map[string]rule{
		"empty first":  {first, "project('p')\ndependency('', 'z', required: false)\n", []string{"c:2='' [0] (a '' among the names, which dependency() drops before it reads the others) not literal"}},
		"empty alone":  {first, "project('p')\ndependency('', required: false)\n", []string{"c:2='' [0] (a '' among the names, which dependency() drops before it reads the others) not literal"}},
		"named twice":  {dep, "project('p', version: '1')\ndependency('z', 'z', version: '>=1', required: false)\n", []string{"c:2='>=1' [version] (the dependency() at line 2, which names a dependency twice, which Meson refuses) not literal"}},
		"twice, other": {version, "project('p', version: '1')\ndependency('z', 'z', required: false)\n", []string{"c:1='1' [version] (the dependency() at line 2, which names a dependency twice, which Meson refuses) not literal"}},
	})
}

// The oracle answers the first name a call looked up, none when Meson
// dropped every name, and the version requirements, and refuses any other
// spec rather than judge it against versions.
func TestDependencyValues(t *testing.T) {
	record := []byte(`{"names": [], "version": null}` + "\n" + `{"names": ["z"], "version": [">=1"]}` + "\n")
	got, err := dependencyValues(spec{call: "dependency", positional: 0}, record)
	if err != nil || !slices.Equal(got, []string{"z"}) {
		t.Errorf("positional 0: got %q, %v", got, err)
	}
	got, err = dependencyValues(spec{call: "dependency", kwarg: "version", positional: -1, name: "z"}, record)
	if err != nil || !slices.Equal(got, []string{">=1"}) {
		t.Errorf("version: got %q, %v", got, err)
	}
	for _, s := range []spec{{call: "dependency", kwarg: "method", positional: -1}, {call: "dependency", positional: 1}} {
		if _, err := dependencyValues(s, record); err == nil {
			t.Errorf("%s: the oracle answers it", s.written())
		}
	}
}

// checkBuildRules is checkRules for texts the request carries as a
// meson.build, which a setup reads.
func checkBuildRules(t *testing.T, rules map[string]rule) {
	t.Helper()
	for name, r := range rules {
		got := cells(ext.Extract(t, r.spec, accepttest.File("meson.build", r.text)))
		if strings.Join(got, "\n") != strings.Join(r.want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, strings.Join(got, "\n  "), strings.Join(r.want, "\n  "))
		}
	}
}

// A meson.build is read in order: project() first, in a form both Mesons
// take, then top level statements of the model, a dependency() of its
// forms and an assignment of a literal or of such a dependency(). Any
// other statement ends the reading, so no value at or after it is literal;
// a form either Meson refuses makes every value of the file not literal.
// Each row is a form both Mesons were seen to accept or refuse in a pod.
// Planted breaks, each failing its row: mesonVersionWhy passing a
// requirement 1.7.0 does not meet; compareMesonVersions ignoring length;
// projectKeywordWhy passing an unknown keyword; projectModelWhy passing a
// language other than C and C++; subprojectDirWhy passing a .. segment;
// followed going past an unknown statement; followed stopping at an
// assignment of a literal; topFails passing a second project();
// dependencyKeywordForm passing an unknown keyword; literalForm passing an
// array inside an array; ofKind passing a string for a boolean; nameForm
// passing the method system for a name outside Meson's own dependencies;
// factoryForm failing a call that names one of Meson's own beside an
// unknown name.
func TestBuildModel(t *testing.T) {
	checkBuildRules(t, map[string]rule{
		"language standards":                   {version, "project('p', 'c', 'cpp', version: '1', default_options: ['c_std=gnu99,c99', 'cpp_std=c++17', 'cpp_eh=none', 'b_ndebug=if-release'])\n", []string{"meson.build:1=1 [version]"}},
		"a standard not measured":              {version, "project('p', 'c', version: '1', default_options: ['c_std=c2y'])\n", []string{"meson.build:1='1' [version] (project()'s default_options entry \"c_std=c2y\", a value of a builtin option the model does not take) not literal"}},
		"meson_version both meet":              {version, "project('p', version: '1', meson_version: '>= 1.0')\n", []string{"meson.build:1=1 [version]"}},
		"meson_version 1.7.0 refuses":          {version, "project('p', version: '1', meson_version: '>=1.10')\n", []string{"meson.build:1='1' [version] (project()'s keyword meson_version: a requirement Meson 1.7.0 does not meet, which fails the setup) not literal"}},
		"meson_version neither meets":          {version, "project('p', version: '1', meson_version: '>=99')\n", []string{"meson.build:1='1' [version] (project()'s keyword meson_version: a requirement Meson 1.7.0 does not meet, which fails the setup) not literal"}},
		"meson_version equal to one":           {version, "project('p', version: '1', meson_version: '==1.7')\n", []string{"meson.build:1='1' [version] (project()'s keyword meson_version: a requirement Meson 1.7.0 does not meet, which fails the setup) not literal"}},
		"meson_version past both":              {version, "project('p', version: '1', meson_version: '>1.7')\n", []string{"meson.build:1=1 [version]"}},
		"meson_version of a word":              {version, "project('p', version: '1', meson_version: 'abc')\n", []string{"meson.build:1='1' [version] (project()'s keyword meson_version: a requirement other than an operator and numbers between dots, which the model does not take) not literal"}},
		"meson_version of an array":            {version, "project('p', version: '1', meson_version: ['>=1.0'])\n", []string{"meson.build:1='1' [version] (project()'s keyword meson_version: a value other than the literal strings the model takes) not literal"}},
		"unknown keyword":                      {version, "project('p', version: '1', bogus: 1)\n", []string{"meson.build:1='1' [version] (project()'s keyword bogus: a keyword the model does not take, as it names a file or Meson refuses it) not literal"}},
		"unknown language":                     {version, "project('p', 'nolang', version: '1')\n", []string{"meson.build:1='1' [version] (a project() language other than C and C++, which Meson refuses or whose compiler the model does not assume) not literal"}},
		"language without a compiler":          {version, "project('p', 'objc', version: '1')\n", []string{"meson.build:1='1' [version] (a project() language other than C and C++, which Meson refuses or whose compiler the model does not assume) not literal"}},
		"languages in caps":                    {version, "project('p', 'C', ['CPP'], version: '1')\n", []string{"meson.build:1=1 [version]"}},
		"license of a number":                  {version, "project('p', version: '1', license: 1)\n", []string{"meson.build:1='1' [version] (project()'s keyword license: a value other than the literal strings the model takes) not literal"}},
		"license given twice":                  {version, "project('p', version: '1', license: 1, license: ['MIT', 'X'])\n", []string{"meson.build:1=1 [version]"}},
		"subproject_dir up":                    {version, "project('p', version: '1', subproject_dir: '../x')\n", []string{"meson.build:1='1' [version] (project()'s keyword subproject_dir: a path that starts with a period, is absolute or holds a .. segment, which Meson refuses) not literal"}},
		"subproject_dir with a dot segment":    {version, "project('p', version: '1', subproject_dir: 'a/../b')\n", []string{"meson.build:1='1' [version] (project()'s keyword subproject_dir: a path that starts with a period, is absolute or holds a .. segment, which Meson refuses) not literal"}},
		"subproject_dir below":                 {version, "project('p', version: '1', subproject_dir: 'a/.b')\n", []string{"meson.build:1=1 [version]"}},
		"license_files":                        {version, "project('p', version: '1', license: 'MIT', license_files: 'L')\n", []string{"meson.build:1='1' [version] (project()'s keyword license_files: a keyword the model does not take, as it names a file or Meson refuses it) not literal"}},
		"name not literal":                     {version, "project(pname, version: '1')\n", []string{"meson.build:1='1' [version] (a project() whose name is not one literal string) not literal"}},
		"version of an array":                  {version, "project('p', version: ['1'])\n", []string{"meson.build:1=['1'] [version] (project()'s keyword version: a value other than the literal strings the model takes) not literal"}},
		"version of a number":                  {version, "project('p', version: 1)\n", []string{"meson.build:1=1 [version] (project()'s keyword version: a value other than the literal strings the model takes) not literal"}},
		"dependency after assert":              {dep, "project('p')\nassert(false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the assert() at line 2, which the model does not follow) not literal"}},
		"dependency after an unknown function": {dep, "project('p')\nfoo()\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the foo() at line 2, which the model does not follow) not literal"}},
		"dependency after subdir":              {dep, "project('p')\nsubdir('nope')\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the subdir() at line 2, which the model does not follow) not literal"}},
		"dependency after an expression":       {dep, "project('p')\nx = 1 + 'a'\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the statement at line 2, which the model does not follow) not literal"}},
		"second project":                       {dep, "project('p')\nproject('q')\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the project() at line 2, which the model does not follow) not literal"}},
		"project version before a second":      {version, "project('p', version: '1')\nproject('q')\n", []string{"meson.build:1=1 [version]"}},
		"project version before assert":        {version, "project('p', version: '1')\nassert(false)\n", []string{"meson.build:1=1 [version]"}},
		"dependency after literals":            {dep, "project('p')\nx = 'a'\ny = ['a', 1]\nw = dependency('y', required: false)\ndependency('y', 'w', native: true, static: false, required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:6=>=1 [version]"}},
		"dependency after an append":           {dep, "project('p')\nx = 'a'\nx += 'b'\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:4='>=1' [version] (at or after the statement at line 3, which the model does not follow) not literal"}},
		"dependency in an assignment":          {dep, "project('p')\nd = dependency('z', version: '>=1', required: false)\n", []string{"meson.build:2=>=1 [version]"}},
		"dependency of an unknown keyword":     {dep, "project('p', version: '1')\ndependency('y', bogus: 1, required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword bogus, which Meson does not have) not literal"}},
		"dependency static of a string":        {dep, "project('p')\ndependency('y', static: 'x', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword static with a value other than true or false, which Meson refuses) not literal"}},
		"dependency version in an array":       {dep, "project('p')\ndependency('y', version: [['>=1']], required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword version with an array inside an array, which Meson 1.7.0 refuses) not literal"}},
		"dependency version of a number":       {dep, "project('p')\ndependency('y', version: 1, required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword version with a value other than strings, which Meson refuses) not literal"}},
		"dependency method of a word":          {dep, "project('p')\ndependency('y', method: 'bogus', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword method with a value other than a method the model takes, which Meson refuses) not literal"}},
		"dependency of no name":                {dep, "project('p')\ndependency(required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: no name, which Meson refuses) not literal"}},
		"dependency of a number":               {dep, "project('p')\ndependency(1, required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: a name that is a value other than strings, which Meson refuses) not literal"}},
		"dependency fallback":                  {dep, "project('p')\ndependency('y', fallback: 'nope', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the dependency() at line 2, which the model does not follow) not literal"}},
		"dependency of a computed version":     {dep, "project('p')\ndependency('y', version: get_option('v'), required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (at or after the dependency() at line 2, which the model does not follow) not literal"}},
		"dependency model keywords":            {dep, "project('p')\ndependency('y', method: 'cmake', include_type: 'system', modules: ['a'], required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3=>=1 [version]"}},
		"method a factory refuses":             {dep, "project('p')\ndependency('threads', method: 'pkg-config', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the method pkg-config, which Meson's factory for threads refuses) not literal"}},
		"method a factory takes":               {dep, "project('p')\ndependency('Zlib', method: 'cmake', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3=>=1 [version]"}},
		"factory of a missing language":        {dep, "project('p')\ndependency('coarray', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the name coarray, whose factory needs a language the model's project() does not name, which Meson refuses) not literal"}},
		"empty name with a keyword":            {dep, "project('p')\ndependency('', version: '>=1')\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the name '' and required true, which Meson refuses as a dependency with no candidates) not literal"}},
		"version of a factory":                 {dep, "project('p')\ndependency('z', version: '>=1', required: false)\ndependency('threads', version: '>=99')\n", []string{"meson.build:2=>=1 [version]"}},
		"version of a factory not required":    {dep, "project('p')\ndependency('threads', version: '>=99', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3=>=1 [version]"}},
		"system of an unknown name":            {version, "project('p', 'c', 'cpp', version: '1')\ndependency('zz', method: 'system')\n", []string{"meson.build:1='1' [version] (the dependency() at line 2: the method system for zz, a name outside Meson's own dependencies, which that method finds nowhere, so Meson refuses it unless a wrap provides the name) not literal"}},
		"config-tool of an unknown name":       {version, "project('p', version: '1')\ndependency('zz', method: 'config-tool', required: true)\n", []string{"meson.build:1='1' [version] (the dependency() at line 2: the method config-tool for zz, a name outside Meson's own dependencies, which that method finds nowhere, so Meson refuses it unless a wrap provides the name) not literal"}},
		"system of an unknown name, then zlib": {version, "project('p', 'c', version: '1')\ndependency('zz', 'zlib', method: 'system')\n", []string{"meson.build:1=1 [version]"}},
		"system of zlib, then an unknown name": {version, "project('p', 'c', version: '1')\ndependency('zlib', 'zz', method: 'system')\n", []string{"meson.build:1=1 [version]"}},
		"system of two unknown names":          {version, "project('p', 'c', version: '1')\ndependency('zz', 'yy', method: 'system')\n", []string{"meson.build:1='1' [version] (the dependency() at line 2: the method system for zz, a name outside Meson's own dependencies, which that method finds nowhere, so Meson refuses it unless a wrap provides the name) not literal"}},
		"system of an unknown name not needed": {version, "project('p', version: '1')\ndependency('zz', method: 'system', required: false)\n", []string{"meson.build:1=1 [version]"}},
		"system of a name of Meson's":          {version, "project('p', version: '1')\ndependency('zlib', method: 'system')\ndependency('Threads', method: 'system')\n", []string{"meson.build:1=1 [version]"}},
		"pkg-config of an unknown name":        {version, "project('p', version: '1')\ndependency('zz', method: 'pkg-config')\n", []string{"meson.build:1=1 [version]"}},
		"empty name not required":              {dep, "project('p')\ndependency('', version: '>=1', required: false)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3=>=1 [version]"}},
		"empty name alone":                     {dep, "project('p')\ndependency('')\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the name '' and required true, which Meson refuses as a dependency with no candidates) not literal"}},
		"dependency required last":             {dep, "project('p')\ndependency('y', required: false, required: 1)\ndependency('z', version: '>=1', required: false)\n", []string{"meson.build:3='>=1' [version] (the dependency() at line 2: the keyword required with a value other than true or false, which Meson refuses) not literal"}},
	})
}

// The options of a project are what its own files set, read as the top:
// deprecated as true or false, which only warns, keeps a value literal; a
// statement outside the model after project() ends the reading after the
// options, which a setup reads at project(); a project() or dependency()
// either Meson refuses makes them not literal; and an options file below
// a meson.build the request carries is a subproject's, whose options that
// project sets first through subproject() or its default_options (both
// Mesons gave a parent's 'o=b' and 's:o=c' over the subproject's own
// value in a pod). Planted breaks, each failing its row: keywordKindWhy
// refusing deprecated: true; parentWhy passing a meson.build in a
// directory above; parentWhy taking the file's own meson.build for its
// parent.
func TestOptionSetup(t *testing.T) {
	o := `{"call": "option", "kwarg": "value", "name": "o"}`
	str := "option('o', type: 'string', value: 'x')\n"
	below := " (below meson.build, whose project may set the option first through subproject() or its default_options) not literal"
	for name, c := range map[string]struct {
		files []wire.File
		want  string
	}{
		"deprecated true":                {[]wire.File{accepttest.File("meson_options.txt", "option('o', type: 'string', value: 'x', deprecated: true)\n"), accepttest.File("meson.build", "project('p')\n")}, "meson_options.txt:1=x [value]"},
		"deprecated false":               {[]wire.File{accepttest.File("meson_options.txt", "option('o', type: 'boolean', value: true, deprecated: false)\n"), accepttest.File("meson.build", "project('p')\n")}, "meson_options.txt:1=true [value]"},
		"before an unmodelled statement": {[]wire.File{accepttest.File("meson_options.txt", str), accepttest.File("meson.build", "project('p')\nassert(false)\n")}, "meson_options.txt:1=x [value]"},
		"beside a requirement 1.7.0 refuses": {[]wire.File{accepttest.File("meson_options.txt", str), accepttest.File("meson.build", "project('p', meson_version: '>=1.10')\n")},
			"meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s keyword meson_version: a requirement Meson 1.7.0 does not meet, which fails the setup) not literal"},
		"beside a refused dependency": {[]wire.File{accepttest.File("meson_options.txt", str), accepttest.File("meson.build", "project('p')\ndependency('y', bogus: 1)\n")},
			"meson_options.txt:1='x' [value] (the meson.build beside the file: the dependency() at line 2: the keyword bogus, which Meson does not have) not literal"},
		"subproject below the root": {[]wire.File{accepttest.File("meson.build", "project('p')\nsubproject('s', default_options: ['o=b'])\n"), accepttest.File("subprojects/s/meson_options.txt", str), accepttest.File("subprojects/s/meson.build", "project('s')\n")},
			"subprojects/s/meson_options.txt:1='x' [value]" + below},
		"subproject alone":             {[]wire.File{accepttest.File("subprojects/s/meson_options.txt", str), accepttest.File("subprojects/s/meson.build", "project('s')\n")}, "subprojects/s/meson_options.txt:1=x [value]"},
		"root beside a subproject":     {[]wire.File{accepttest.File("meson_options.txt", str), accepttest.File("meson.build", "project('p')\n"), accepttest.File("subprojects/s/meson.build", "project('s')\n")}, "meson_options.txt:1=x [value]"},
		"meson.options below the root": {[]wire.File{accepttest.File("meson.build", "project('p')\n"), accepttest.File("s/meson.options", str), accepttest.File("s/meson.build", "project('s')\n")}, "s/meson.options:1='x' [value]" + below},
	} {
		if got := strings.Join(cells(ext.Extract(t, o, c.files...)), "\n"); got != c.want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, got, c.want)
		}
	}
}

// Meson refuses a file whose tokens it cannot take as the model takes
// them: a string with a numeric or named escape, which its lexer hands
// Python's codec, wherever it stands; before the end of the reading, an
// assignment of an object it keeps; and an options file with an integer
// option() whose default, 1, is past its bounds. Each makes every value
// of the file not literal, and an options file Meson refuses makes every
// value of the meson.build beside it not literal. An assignment at or
// after the end fails the setup after the values before it were set, so
// they stay literal. Each row is a form both Mesons were seen to accept
// or refuse in a pod (testdata/oracle.txtar, the r5- cases). Planted
// breaks, each failing its row: tokensWhy passing an escaped string;
// builtinObjects without host_machine; tokensWhy judging tokens after
// the end; integerDefault 0; defaultBoundWhy passing a default below
// min; buildFileWhy passing an options file Meson refuses.
func TestRefusedSetups(t *testing.T) {
	two := "project('p', version: '1')\n"
	checkBuildRules(t, map[string]rule{
		"meson assigned":            {version, two + "meson = 'x'\n", []string{"meson.build:1='1' [version] (the assignment of meson at line 2, an object Meson keeps, which it refuses) not literal"}},
		"host_machine assigned":     {version, two + "host_machine = dependency('z', required: false)\n", []string{"meson.build:1='1' [version] (the assignment of host_machine at line 2, an object Meson keeps, which it refuses) not literal"}},
		"added to after the end":    {version, two + "if false\n  host_machine += 1\nendif\n", []string{"meson.build:1=1 [version]"}},
		"loop after the end":        {version, two + "foreach build_machine : [1]\nendforeach\n", []string{"meson.build:1=1 [version]"}},
		"assigned after the end":    {version, two + "message('x')\nmeson = 'x'\n", []string{"meson.build:1=1 [version]"}},
		"named twice after the end": {version, two + "message('x')\ndependency('z', 'z', required: false)\n", []string{"meson.build:1=1 [version]"}},
		"a name of no object":       {version, two + "mesonx = 'x'\n", []string{"meson.build:1=1 [version]"}},
		"named escape":              {version, two + "x = '\\N{NOPE}'\n", []string{"meson.build:1='1' [version] (the string at line 2, with an escape outside the model, which Meson's lexer may refuse) not literal"}},
		"escape in an f-string":     {version, two + "x = f'\\x41'\n", []string{"meson.build:1='1' [version] (the string at line 2, with an escape outside the model, which Meson's lexer may refuse) not literal"}},
		"escapes of the model":      {version, two + "x = 'a\\tb\\q\\''\n", []string{"meson.build:1=1 [version]"}},
		"triple quotes keep it":     {version, two + "x = '''\\N{NOPE}'''\n", []string{"meson.build:1=1 [version]"}},
	})
	str := "option('o', type: 'string', value: 'x')\n"
	plain := "project('p')\n"
	checkOptionRules(t, map[string]optionRule{
		"integer default below min": {optO, str + "option('n', type: 'integer', min: 5)\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: no value, whose default 1 is past the option's min, which Meson refuses) not literal"}},
		"integer default above max": {optO, str + "option('n', type: 'integer', max: 0)\n", plain, []string{"meson_options.txt:1='x' [value] (the option() at line 2: no value, whose default 1 is past the option's max, which Meson refuses) not literal"}},
		"integer default inside":    {optO, str + "option('n', type: 'integer', min: 0, max: 5)\n", plain, []string{"meson_options.txt:1=x [value]"}},
		"integer value given":       {optO, str + "option('n', type: 'integer', value: 7, min: 5)\n", plain, []string{"meson_options.txt:1=x [value]"}},
		"escape in a description":   {optO, "option('o', type: 'string', value: 'x', description: '\\N{NOPE}')\n", plain, []string{"meson_options.txt:1='x' [value] (the string at line 1, with an escape outside the model, which Meson's lexer may refuse) not literal"}},
	})
	files := []wire.File{accepttest.File("meson.build", two), accepttest.File("meson_options.txt", str+"option('n', type: 'integer', min: 5)\n")}
	got := strings.Join(cells(ext.Extract(t, version, files...)), "\n")
	want := "meson.build:1='1' [version] (the options file meson_options.txt beside it, which project() reads: no value, whose default 1 is past the option's min, which Meson refuses) not literal"
	if got != want {
		t.Errorf("a meson.build beside an options file Meson refuses: got\n  %s\nwant\n  %s", got, want)
	}
}
