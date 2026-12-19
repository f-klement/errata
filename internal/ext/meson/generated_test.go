package meson

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// testdata/generated.txtar holds files a seeded generator composed from
// Meson's string, number, array and call shapes, the reviewers' probes
// among them: escapes in single and triple quoted strings, integers in
// every base and past 64 bits, a keyword given twice, calls under if,
// foreach, ?: and and, error(), a project() version array, options of
// every type with min, max and choices, reserved and repeated option
// names, and project() default_options; the second verify pass's option
// names, keywords and values, default_options entries Meson refuses, and
// dependency() names empty or given twice; and the later rounds' shapes
// (v3Build, v5Build, v6Build): from each seed of generatedSeeds.
// Each case has what Meson 1.7.0 and 1.12.1 made of it under meson setup,
// as TestRegenerateOracle records it, and no verdict: TestGenerated asks
// the kind and counts. A literal reading that is not what both Mesons
// made of the argument is wrong, and none may be.

const (
	generatedPath  = "testdata/generated.txtar"
	generatedCases = 200 // for each seed
)

// generatedSeeds are the seeds of the corpus, 1729 and 6113 the
// verifiers', 3571 the fifth round's and 7477 the sixth's.
var generatedSeeds = []uint64{61, 1729, 4099, 6113, 8191, 2357, 3571, 7477}

// generatedValues are the argument texts the generator chooses among.
var generatedValues = []string{
	`'1.0'`, `'a\tb'`, `'a\\b'`, `'it\'s'`, `'\x41'`, `'''r\tx'''`, `'''a\nb'''`, `'1' + '2'`,
	`['a', 'b']`, `[['a'], 'b']`, `0x10`, `017`, `99999999999999999999999`, `true`, `f'x'`,
	`'a\qb'`, "'multi\nline'", `'@0@'.format(1)`, `get_option('buildtype')`, `'>=1.2'`, `42`,
	`['>=1', '<2']`, `'\N{DIGIT ONE}'`, `'\101'`, `-1`, `'''x'''`, `['1.0']`, `'auto'`,
	`'enabled'`, `5`, `['a']`, `'on'`, `'b'`, `['a', 'c']`, `false`, `'true'`,
}

// generatedWraps put the call a spec reads, %s, among other statements.
var generatedWraps = []string{
	"%s\n", "w = 'b'\n%s\n", "if x == 'a'\n  %s\nendif\n", "foreach y : ['a']\n  %s\nendforeach\n",
	"d = true ? %s : 1\n", "d = false and %s.found()\n", "subdir_done()\n%s\n", "z = [1,\n  2]\n%s\n",
	"%s\nerror('stop')\n", "if false\n  error('stop')\nendif\n%s\n",
}

// projectWraps put a project() call, %s, first in a meson.build, as Meson
// requires, with statements after it.
var projectWraps = []string{"%s\n", "%s\nerror('stop')\n", "%s\nsubdir_done()\n",
	"%s\ndependency('z', 'z', required: false)\n", "%s\ndependency('', 'z', required: false)\n"}

// projectDefaults are the default_options a project() whose version a
// spec reads may give.
var projectDefaults = []string{
	"", "", ", default_options: ['warning_level=2']", ", default_options: ['warning_level=9']",
	", default_options: ['zz=1']", ", default_options: ['buildtype=release', 'werror=true']", ", default_options: []",
}

// generatedTypes are the option types, each with the keywords it may
// take beside its value.
var generatedTypes = []struct{ name, extra string }{
	{"string", ""}, {"integer", ""}, {"integer", ", min: 1, max: 20"}, {"boolean", ""}, {"array", ""},
	{"array", ", choices: ['a', 'b']"}, {"combo", ", choices: ['1.0', 'x', 'A', 'b']"}, {"feature", ""},
}

// generatedNames are the names an option() declares, Meson's reserved
// among them.
var generatedNames = []string{"o", "o", "o", "o", "prefix", "buildtype", "b_x", "c_y", "opt"}

// generatedProjects are the project() calls of an option's meson.build,
// %s the option's name.
var generatedProjects = []string{
	"project('p')\n", "project('p')\n", "project('p', default_options: ['%s=b'])\n",
	"project('p', default_options: ['warning_level=2'])\n", "project('p', default_options: {'%s': 'b'})\n",
	"project('p', default_options: [':%s=b'])\n",
}

// The second verify pass's shapes: names that break Meson's rules, the
// keywords deprecated and yield, values of another type, and
// default_options entries Meson refuses.
var (
	v2OptNames = []string{"o", "o", "o", "a", "a.b", "o-x", "O", "namingscheme", "msvc_x", "build_x", "python_x", "objc", "werror_x"}
	v2OptTypes = []string{
		"type: 'string'", "type: 'integer', min: 0, max: 9", "type: 'boolean'", "type: 'array'", "type: 'combo', choices: ['a', 'b']",
		"type: 'feature'", "type: 'string', deprecated: true", "type: 'combo', choices: ['a', 'b'], deprecated: {'a': 'b'}",
		"type: 'string', deprecated: 'a'", "type: 'array', choices: ['a', 'b']", "type: 'string', yield: true",
	}
	v2OptValues = []string{
		"'a'", "'b'", "'a,b'", "'[\"a\", \"b\"]'", "'5'", "5", "true", "'enabled'", "['a']", "['a', 'b']", "'x'", "''", "[]", "10",
	}
	v2Projects = []string{
		"project('p')\n", "project('p', default_options: ['zz=1'])\n", "project('p', default_options: ['O=b'])\n",
		"project('p', default_options: ['%[1]s=b', '%[1]s=a'])\n", "project('p', default_options: '%[1]s=b')\n",
		"project('p', default_options: ['warning_level=9'])\n", "project('p', default_options: ['%[1]s =b'])\n",
		"project('p', default_options: ['build.%[1]s=b'])\n", "project('p', default_options: ['sub:%[1]s=b'])\n",
		"project('p', default_options: ['werror=true'])\n", "project('p', default_options: [])\n",
		"project('p', default_options: ['a=b'])\n", "project('p', default_options: ['%[1]s='])\n",
	}
)

// generate composes the corpus's cases from each seed.
func generate() []oracleCase {
	var out []oracleCase
	for _, seed := range generatedSeeds {
		r := rand.New(rand.NewPCG(seed, 0))
		for i := range generatedCases {
			c := generateOne(r)
			c.name = fmt.Sprintf("s%d-g%03d", seed, i)
			out = append(out, c)
		}
	}
	return out
}

// generateOne composes one case from r.
func generateOne(r *rand.Rand) oracleCase {
	pick := func() string { return generatedValues[r.IntN(len(generatedValues))] }
	var c oracleCase
	switch r.IntN(8) {
	case 0:
		c.spec = `{"call": "project", "kwarg": "version"}`
		kw := "version: " + pick()
		if r.IntN(5) == 0 {
			kw += ", version: " + pick()
		}
		kw += projectDefaults[r.IntN(len(projectDefaults))]
		c.build = fmt.Sprintf(projectWraps[r.IntN(len(projectWraps))], "project('p', "+kw+")")
	case 1:
		c.spec = `{"call": "dependency", "kwarg": "version", "name": "z"}`
		call := "dependency('z', version: " + pick() + ", required: false)"
		c.build = "project('p')\nx = 'a'\n" + fmt.Sprintf(generatedWraps[r.IntN(len(generatedWraps))], call)
	case 2:
		c = generateOption(r, pick())
	case 3:
		c = v2Options(r)
	case 4:
		c = v2Dependency(r)
	case 5:
		c = v3Build(r)
	case 6:
		c = v5Build(r)
	default:
		c = v6Build(r)
	}
	return c
}

// The sixth round's shapes: default_options of the language builtins and
// the common ones, dependency() of a name Meson's own factory looks up,
// with a method it may refuse or a version, ” with keywords, and
// statements a Meson refuses after the end of the reading.
var (
	v6Projects = []string{
		"project('p', 'c', version: '1', default_options: ['c_std=c99'])", "project('p', 'c', version: '1', default_options: ['c_std=gnu99,c99'])",
		"project('p', 'c', version: '1', default_options: ['c_std=c23'])", "project('p', 'c', version: '1', default_options: ['c_std=bogus'])",
		"project('p', 'cpp', version: '1', default_options: ['cpp_std=c++11'])", "project('p', 'cpp', version: '1', default_options: ['cpp_std=c++26'])",
		"project('p', 'cpp', version: '1', default_options: ['cpp_eh=none'])", "project('p', 'cpp', version: '1', default_options: ['cpp_eh=bogus'])",
		"project('p', version: '1', default_options: ['c_std=c99'])", "project('p', 'c', version: '1', default_options: ['cpp_std=c++17'])",
		"project('p', 'c', 'cpp', version: '1', default_options: ['warning_level=everything', 'b_ndebug=if-release', 'werror=true', 'buildtype=release', 'default_library=static'])",
		"project('p', 'c', version: '1', default_options: ['b_ndebug=bogus'])", "project('p', version: '1')",
	}
	v6Statements = []string{
		"dependency('threads', method: 'pkg-config', required: false)", "dependency('threads', version: '>=1', required: false)",
		"dependency('zlib', method: 'config-tool', required: false)", "dependency('zlib', version: '>=1', required: false)",
		"dependency('dl', method: 'system', required: false)", "dependency('openmp', method: 'cmake', required: false)",
		"dependency('', version: '>=1')", "dependency('', version: '>=1', required: false)", "dependency('', modules: ['a'])", "dependency('')",
		"dependency('boost', method: 'config-tool', required: false)", "dependency('gtest', method: 'pkg-config', required: false)",
		"message('x')\ndependency('threads', method: 'pkg-config', required: false)", "message('x')\nerror('stop')",
		"message('x')\nmeson = 1", "message('x')\nproject('q')", "",
	}
)

// v6Build composes a case of a project() of v6Projects, a statement of
// v6Statements and the call a spec reads: the project's version, a
// dependency() before the statement, or an option.
func v6Build(r *rand.Rand) oracleCase {
	build := v6Projects[r.IntN(len(v6Projects))] + "\n"
	stmt := v6Statements[r.IntN(len(v6Statements))] + "\n"
	switch r.IntN(3) {
	case 0:
		return oracleCase{spec: `{"call": "project", "kwarg": "version"}`, build: build + stmt}
	case 1:
		return oracleCase{spec: `{"call": "dependency", "kwarg": "version", "name": "z"}`,
			build: build + "dependency('z', version: '>=1', required: false)\n" + stmt}
	}
	return oracleCase{spec: `{"call": "option", "kwarg": "value", "name": "o"}`, build: build + stmt,
		options: "option('o', type: 'string', value: 'x')\n"}
}

// The fourth verify pass's shapes and the fifth round's: assignments to
// the names Meson reserves for its own objects, escapes its lexer decodes
// or refuses, and integer options without a value, whose default Meson
// holds to their bounds.
var (
	v5Statements = []string{
		"meson = 'x'", "host_machine = 1", "build_machine = []", "target_machine = true", "foreach meson : [1]\nendforeach",
		"x = 'a'\nmeson += 'b'", `x = '\N{NOPE}'`, `x = '\U00110000'`, `x = '\x41'`, `x = 'A'`, `x = '\101'`,
		`x = '\N{DIGIT ONE}'`, `x = f'\N{NOPE}'`, `x = '\q'`, `x = '''\N{NOPE}'''`, `x = '\U00000041'`, "x = 'a'",
	}
	v5Integers = []string{
		"option('n', type: 'integer', min: 5)\n", "option('n', type: 'integer', max: 0)\n", "option('n', type: 'integer', min: 0, max: 5)\n",
		"option('n', type: 'integer', min: 1)\n", "option('n', type: 'integer', min: 10, max: 0)\n", "option('n', type: 'integer')\n",
		"option('n', type: 'integer', value: 3, min: 5)\n", "",
	}
)

// v5Build composes a case of a project(), one statement of v5Statements
// and the call a spec reads: the project's version, a dependency() before
// the statement, or an option beside an integer option of v5Integers.
func v5Build(r *rand.Rand) oracleCase {
	stmt := v5Statements[r.IntN(len(v5Statements))] + "\n"
	switch r.IntN(3) {
	case 0:
		return oracleCase{spec: `{"call": "project", "kwarg": "version"}`, build: "project('p', version: '1')\n" + stmt}
	case 1:
		return oracleCase{spec: `{"call": "dependency", "kwarg": "version", "name": "z"}`,
			build: "project('p')\ndependency('z', version: '>=1', required: false)\n" + stmt}
	}
	return oracleCase{spec: `{"call": "option", "kwarg": "value", "name": "o"}`, build: "project('p')\n" + stmt,
		options: "option('o', type: 'string', value: 'x')\n" + v5Integers[r.IntN(len(v5Integers))]}
}

// The third verify pass's shapes and the forms beside them: project()
// keywords, languages and names, top level statements after project()
// that the model takes, ends at or Meson refuses, and dependency()
// keywords and values.
var (
	v3Projects = []string{
		"project('p', version: '1')", "project('p', version: '1', meson_version: '>=99')",
		"project('p', version: '1', meson_version: '>=1.10')", "project('p', version: '1', meson_version: '>=1.0')",
		"project('p', version: '1', bogus: 1)", "project('p', 'nolang', version: '1')", "project('p', version: '1', license: 1)",
		"project('p', version: '1', subproject_dir: '../x')", "project('p', version: '1', license_files: 'NOPE')",
		"project(pname, version: '1')", "project('p', 'C', 'cpp', version: '1')", "project('p', 'objc', version: '1')",
		"project('p', version: '1', license: ['MIT', 'X'])", "project('p', version: '1', subproject_dir: 'a/.b')",
		"project('p', version: '1', subproject_dir: 'a/../b')", "project('p', version: '1', meson_version: '>=1.7.1')",
		"project('p', version: '1', meson_version: '<1.12.1')", "project('p', version: '1', meson_version: '>1.7')",
		"project('p', version: '1', meson_version: '==1.7')", "project('p', version: ['1'])", "project(['p'], version: '1')",
		"project('p', version: '1', license: 1, license: 'MIT')", "project('p', version: '1', meson_version: '>= 1.0')",
	}
	v3Statements = []string{
		"assert(false)", "foo()", "subdir('nope')", "x = 1 + 'a'", "project('q')", "x = 'a'", "x = ['a', 1]", "y += 'b'",
		"d = dependency('y', required: false)", "dependency('y', bogus: 1, required: false)",
		"dependency('y', static: 'x', required: false)", "dependency('y', version: [['>=1']], required: false)",
		"dependency('y', fallback: 'nope', required: false)", "dependency('y', method: 'cmake', required: false)",
		"dependency('y', include_type: 'system', required: false)", "dependency('y', modules: ['a'], required: false)",
		"dependency('y', allow_fallback: false, required: false)", "dependency('y', not_found_message: 'n', required: false)",
		"dependency('y', method: 'bogus', required: false)", "dependency('y', version: 1, required: false)",
		"message('hi')", "if true\n  error('x')\nendif", "dependency('y', 'w', native: true, static: false, required: false)",
		"dependency(['y', 'w'], required: false)",
	}
)

// v3Build composes a case of a project() of v3Projects, up to two
// statements of v3Statements, and the call a spec reads: the project's
// version, a dependency() after the statements, or an option.
func v3Build(r *rand.Rand) oracleCase {
	var b strings.Builder
	b.WriteString(v3Projects[r.IntN(len(v3Projects))] + "\n")
	for range r.IntN(3) {
		b.WriteString(v3Statements[r.IntN(len(v3Statements))] + "\n")
	}
	switch r.IntN(3) {
	case 0:
		return oracleCase{spec: `{"call": "project", "kwarg": "version"}`, build: b.String()}
	case 1:
		b.WriteString("dependency('z', version: '>=1', required: false)\n")
		return oracleCase{spec: `{"call": "dependency", "kwarg": "version", "name": "z"}`, build: b.String()}
	}
	return oracleCase{spec: `{"call": "option", "kwarg": "value", "name": "o"}`, build: b.String(),
		options: "option('o', type: 'string', value: 'x'" + []string{"", ", deprecated: true", ", deprecated: false", ", deprecated: 'n'"}[r.IntN(4)] + ")\n"}
}

// generateOption composes a case of one option() of a type and its
// keywords, with value, sometimes declared again, and a project() whose
// default_options may name it.
func generateOption(r *rand.Rand, value string) oracleCase {
	name := generatedNames[r.IntN(len(generatedNames))]
	typ := generatedTypes[r.IntN(len(generatedTypes))]
	c := oracleCase{spec: `{"call": "option", "kwarg": "value", "name": "` + name + `"}`}
	c.build = strings.ReplaceAll(generatedProjects[r.IntN(len(generatedProjects))], "%s", name)
	c.options = "option('" + name + "', type: '" + typ.name + "'" + typ.extra + ", value: " + value + ")\n"
	if r.IntN(6) == 0 {
		c.options += "option('" + name + "', type: 'string', value: 'y')\n"
	}
	return c
}

// v2Options composes a case of the second verify pass's options shapes:
// one to three option() calls and a project() whose default_options name
// one of them.
func v2Options(r *rand.Rand) oracleCase {
	var opts strings.Builder
	var names []string
	for range 1 + r.IntN(3) {
		nm := v2OptNames[r.IntN(len(v2OptNames))]
		names = append(names, nm)
		fmt.Fprintf(&opts, "option('%s', %s, value: %s)\n", nm, v2OptTypes[r.IntN(len(v2OptTypes))], v2OptValues[r.IntN(len(v2OptValues))])
	}
	target := names[r.IntN(len(names))]
	spec := `{"call": "option", "kwarg": "value", "name": "` + target + `"}`
	return oracleCase{spec: spec, options: opts.String(),
		build: strings.ReplaceAll(v2Projects[r.IntN(len(v2Projects))], "%[1]s", names[r.IntN(len(names))])}
}

// v2Dependency composes a case of the second verify pass's dependency()
// shapes: an empty string among the names, and a name given twice.
func v2Dependency(r *rand.Rand) oracleCase {
	first := []string{"''", "'z'", "['', 'z']", "'y'"}[r.IntN(4)]
	spec := `{"call": "dependency", "positional": 0}`
	if r.IntN(2) == 0 {
		spec = `{"call": "dependency", "kwarg": "version", "name": "z"}`
	}
	return oracleCase{spec: spec, build: "project('p')\ndependency(" + first + ", 'z', version: '>=1', required: false)\n"}
}

// The committed corpus is the generator's, and the kind reads no value of
// it as literal that both Mesons did not make of the argument. The counts
// go to the test's log, by seed. Planted break: escape decoding \x as
// literal, which the corpus's strings hold.
func TestGenerated(t *testing.T) {
	_, cases := readCorpus(t, generatedPath)
	want := generate()
	if len(cases) != len(want) {
		t.Fatalf("the corpus holds %d cases and the generator makes %d; run TestRegenerateOracle", len(cases), len(want))
	}
	counts := map[string]map[string]int{}
	literal := 0
	for i, c := range cases {
		if c.spec != want[i].spec || c.build != want[i].build || c.options != want[i].options {
			t.Fatalf("%s is not the generator's case; run TestRegenerateOracle", c.name)
		}
		files, text := c.read(t)
		reply := extractReply(t, c.spec, files...)
		got, texts := verdict(cells(reply), reply.Values)
		seed, _, _ := strings.Cut(c.name, "-")
		if counts[seed] == nil {
			counts[seed] = map[string]int{}
		}
		counts[seed][got]++
		if got == "literal" {
			literal++
			switch wrong := c.judge(texts); {
			case len(wrong) > 0 && c.designedFailure(texts):
				counts[seed]["designed"]++
			case len(wrong) > 0:
				counts[seed]["wrong"]++
				t.Errorf("%s: %s\n%s\n%s", c.name, strings.Join(wrong, "; "), text, c.build)
			}
		}
	}
	j, _ := json.Marshal(counts)
	t.Logf("%d generated cases: %s", len(cases), j)
	// Most cases leave the model on purpose, to show the kind reads none of
	// them as literal; a twentieth that stays in it is the floor below which
	// the corpus measures too little.
	if literal < len(cases)/20 {
		t.Errorf("only %d of %d cases read literal, too few to measure", literal, len(cases))
	}
}

// judge is how the literal reading texts of the case is wrong, one line
// for each Meson that failed or made other values of the argument, and
// one when the case lacks an answer of each.
func (c oracleCase) judge(texts []string) []string {
	var out []string
	for version, vals := range c.oracle {
		if failed, ok := c.failed[version]; ok {
			out = append(out, fmt.Sprintf("the kind reads %q, and Meson %s fails: %s", texts, version, failed))
		} else if !slices.Equal(texts, vals) {
			out = append(out, fmt.Sprintf("the kind reads %q, and Meson %s %q", texts, version, vals))
		}
	}
	if len(c.oracle) < 2 {
		out = append(out, fmt.Sprintf("%d answers, not one for each Meson", len(c.oracle)))
	}
	return out
}

// designedFailure reports whether the literal reading texts of the case,
// which a Meson fails, is the model's design: each Meson either made texts
// of the argument, or failed at or after the statement the reading ended
// at, any block under it included, and recorded texts of it before the
// failure (docs/reference.md). A failure before that statement, in a file
// other than meson.build, or after other values than texts, is never
// designed.
func (c oracleCase) designedFailure(texts []string) bool {
	from := readingEndLine(c.build)
	if from == 0 || len(c.failed) == 0 {
		return false
	}
	for version, vals := range c.oracle {
		_, failed := c.failed[version]
		switch {
		case !failed && slices.Equal(texts, vals):
		case !failed, c.failedAt[version] < from, !slices.Equal(texts, c.before[version]):
			return false
		}
	}
	return true
}

// readingEndLine is the line of build, a meson.build, of the statement
// the reading ends at (readingEnd), or 0 when the reading does not end.
func readingEndLine(build string) int {
	data := []byte(build)
	calls, err := parse(data)
	if err != nil {
		return 0
	}
	slices.SortStableFunc(calls, func(a, b call) int { return a.at - b.at })
	end, _ := readingEnd(data, calls)
	if end < 0 {
		return 0
	}
	return lineend.Line(data, end)
}

// regenerateGenerated writes the generated corpus with the answers of the
// meson executables in list.
func regenerateGenerated(t *testing.T, list string) {
	t.Helper()
	cases := generate()
	answers := make([]string, len(cases))
	t.Run("generated", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				var b strings.Builder
				for _, meson := range strings.Split(list, ",") {
					b.WriteString(mesonVersion(t, meson) + " " + ask(t, meson, c) + "\n")
				}
				answers[i] = b.String()
			})
		}
	})
	a := &txtar.Archive{Comment: []byte("Generated by generate() in generated_test.go from its seeds, with what Meson 1.7.0 and 1.12.1\nmade of each case's argument under meson setup; TestRegenerateOracle writes it.\n")}
	for i, c := range cases {
		a.Files = append(a.Files, txtar.File{Name: c.name + ".spec", Data: []byte(c.spec + "\n")},
			txtar.File{Name: c.name + ".build", Data: []byte(c.build)})
		if c.options != "" {
			a.Files = append(a.Files, txtar.File{Name: c.name + ".options", Data: []byte(c.options)})
		}
		a.Files = append(a.Files, txtar.File{Name: c.name + ".oracle", Data: []byte(answers[i])})
	}
	if err := os.WriteFile(generatedPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A literal reading a Meson fails is designed only when that Meson fails
// at or after the statement the reading ended at and recorded the values
// read before it, and every other Meson made them. Planted breaks, each
// failing its row: designedFailure not comparing what was recorded before
// the failure; readingEndLine a line late.
func TestDesignedFailure(t *testing.T) {
	head := "project('p', version: '1')\n"
	for name, c := range map[string]struct {
		build  string
		failed int
		before []string
		want   bool
	}{
		"refused at the end":          {head + "message('x')\n", 2, []string{"1"}, true},
		"refused in its block":        {head + "if true\n  error('x')\nendif\n", 3, []string{"1"}, true},
		"refused before the end":      {head + "message('x')\n", 1, []string{"1"}, false},
		"refused after the end":       {head + "if true\nendif\nmessage('x')\n", 4, []string{"1"}, true},
		"refused after other values":  {head + "if true\nendif\nmessage('x')\n", 4, []string{"2"}, false},
		"refused with nothing before": {head + "message('x')\n", 2, nil, false},
		"refused in another file":     {head + "message('x')\n", 0, []string{"1"}, false},
		"reading never ends":          {head, 1, []string{"1"}, false},
	} {
		oc := oracleCase{build: c.build,
			oracle:   map[string][]string{"1.7.0": {"1"}, "1.12.1": nil},
			failed:   map[string]string{"1.12.1": "error: x"},
			failedAt: map[string]int{"1.12.1": c.failed},
			before:   map[string][]string{"1.12.1": c.before}}
		if got := oc.designedFailure([]string{"1"}); got != c.want {
			t.Errorf("%s: designed %v, want %v", name, got, c.want)
		}
	}
}
