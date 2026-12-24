package pythontool

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// lookupCase is one search: the entry, the request's files and what the
// reply shows.
type lookupCase struct {
	name  string
	spec  string
	files []wire.File
	want  []string
}

// runCases runs each case, matching a want that ends in ... by its start.
func runCases(t *testing.T, cases []lookupCase) {
	t.Helper()
	for _, c := range cases {
		got := shown(ext.Extract(t, c.spec, c.files...))
		if !sameShown(got, c.want) {
			t.Errorf("%s: got\n  %s\nwant\n  %s", c.name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
		}
	}
}

func sameShown(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if w, ok := strings.CutSuffix(want[i], "..."); ok && strings.HasPrefix(got[i], w) || got[i] == want[i] {
			continue
		}
		return false
	}
	return true
}

// Ruff takes .ruff.toml, then ruff.toml, then a pyproject.toml with a
// [tool.ruff] table, in the closest directory that holds one, and nothing
// from a file it passes over. Planted breaks: the sources of ruff in
// another order; pyproject.toml counted without [tool.ruff]; walk off for
// ruff.
func TestRuffTakesTheClosestFileInItsOrder(t *testing.T) {
	runCases(t, []lookupCase{
		{"ruff.toml before pyproject.toml", `{"tool": "ruff", "key": "line-length"}`,
			files("pyproject.toml", "[tool.ruff]\nline-length = 100\n", "ruff.toml", "# ruff\nline-length = 90\n"),
			[]string{"ruff.toml:2=90"}},
		{".ruff.toml before ruff.toml", `{"tool": "ruff", "key": "line-length"}`,
			files(".ruff.toml", "line-length = 80\n", "ruff.toml", "line-length = 90\n"),
			[]string{".ruff.toml:1=80"}},
		{"a pyproject.toml without [tool.ruff] is passed over", `{"tool": "ruff", "key": "line-length", "dir": "app"}`,
			files("app/pyproject.toml", "[project]\nname = \"a\"\n", "ruff.toml", "line-length = 90\n"),
			[]string{"ruff.toml:1=90"}},
		{"the closest directory wins, with nothing merged", `{"tool": "ruff", "key": "lint.select", "dir": "app/sub"}`,
			files("app/ruff.toml", "[lint]\nselect = [\n  \"E\",\n  \"F\",\n]\n", "ruff.toml", "[lint]\nselect = [\"I\"]\n"),
			[]string{"app/ruff.toml:3=E", "app/ruff.toml:4=F"}},
		{"a file that sets no key", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "indent-width = 4\n"),
			[]string{"no value: ruff reads ruff.toml, and it does not set line-length; ruff then uses its default"}},
		{"target-version from requires-python", `{"tool": "ruff", "key": "target-version"}`,
			files("ruff.toml", ""),
			[]string{"no value: ruff reads ruff.toml, and it does not set target-version; ruff then takes target-version from requires-python in [project] of a pyproject.toml"}},
		{"no file", `{"tool": "ruff", "key": "line-length", "dir": "app"}`,
			files("app/setup.cfg", "[flake8]\n"),
			[]string{"no value: ruff takes none of the entry's files for its configuration: it looks in app and each directory above it up to the root for .ruff.toml, ruff.toml, pyproject.toml, and the entry's files hold none it takes; ruff then reads the user's ruff.toml..."}},
		{"a directory that is no ancestor is not searched", `{"tool": "ruff", "key": "line-length", "dir": "app"}`,
			files("lib/ruff.toml", "line-length = 1\n"),
			[]string{"no value: ruff takes none of the entry's files..."}},
	})
}

// Ruff's extend is followed inside the repository, relative to the file
// that names it, and the extending file's key wins. A base outside the
// repository, one the request does not hold, one whose name ruff expands
// and a cycle are refused. Planted breaks: follow stopping after the first
// file; base joining the name to the root rather than to the file's
// directory; the outside check removed.
func TestRuffFollowsExtendInsideTheRepository(t *testing.T) {
	base := "line-length = 80\nindent-width = 2\n"
	runCases(t, []lookupCase{
		{"a key the base sets", `{"tool": "ruff", "key": "indent-width", "dir": "app"}`,
			files("app/ruff.toml", "extend = \"../shared/base.toml\"\nline-length = 100\n", "shared/base.toml", base),
			[]string{"shared/base.toml:2=2"}},
		{"the extending file's key wins", `{"tool": "ruff", "key": "line-length", "dir": "app"}`,
			files("app/ruff.toml", "extend = \"../shared/base.toml\"\nline-length = 100\n", "shared/base.toml", base),
			[]string{"app/ruff.toml:2=100"}},
		{"a pyproject.toml base is read by [tool.ruff]", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"base/pyproject.toml\"\n", "base/pyproject.toml", "line-length = 5\n[tool.ruff]\nline-length = 70\n"),
			[]string{"base/pyproject.toml:3=70"}},
		{"two levels", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "extend = \"b/c.toml\"\n", "b/c.toml", "line-length = 60\n"),
			[]string{"b/c.toml:1=60"}},
		{"unset along the chain", `{"tool": "ruff", "key": "src"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", ""),
			[]string{"no value: ruff reads ruff.toml, which extends a.toml, and none of them sets src; ruff then uses its default"}},
		{"outside", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"../base.toml\"\n"),
			[]string{`error: ruff.toml:1: extend: the path "../base.toml" names a file outside the repository, which errata never reads`}},
		{"absolute", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"/etc/ruff.toml\"\n"),
			[]string{`error: ruff.toml:1: extend: the path "/etc/ruff.toml" names a file outside the repository, which errata never reads`}},
		{"the home directory", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "\nextend = \"~/ruff.toml\"\n"),
			[]string{`error: ruff.toml:2: extend is "~/ruff.toml", which ruff expands from the environment or the home directory, which errata does not see`}},
		{"not sent", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"base.toml\"\n"),
			[]string{"error: ruff.toml:1: extend names base.toml, which the entry does not send; add it to files"}},
		{"a cycle", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "extend = \"./ruff.toml\"\n"),
			[]string{"error: a.toml:1: extend names ruff.toml, which the chain of files extends already: a cycle, which ruff refuses"}},
		{"a base that does not parse", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "x = \n"),
			[]string{"error: a.toml:1: ..."}},
		{"extend not a string", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = [\"a.toml\"]\n"),
			[]string{"error: ruff.toml:1: extend names no single file"}},
	})
}

// Ruff gathers rule selections and extend- lists along the chain, so the
// plugin refuses them when the chain holds more than one file; and it
// takes a setting under [lint] before the deprecated one at the top, so a
// setting written both ways, in one file or along the chain, is refused.
// Planted breaks: ruffRefuse checking the chain's length against 2; the
// other place computed as the key itself; the lint. prefix of the asked key
// never taken off (ruff.go's two conditions of it negated).
func TestRuffRefusesWhatItGathersOrDeprecates(t *testing.T) {
	runCases(t, []lookupCase{
		{"one file holds select", `{"tool": "ruff", "key": "lint.extend-select"}`,
			files("ruff.toml", "[lint]\nextend-select = [\"B\"]\n"),
			[]string{"ruff.toml:2=B"}},
		{"a chain gathers it", `{"tool": "ruff", "key": "lint.extend-select"}`,
			files("ruff.toml", "extend = \"a.toml\"\n[lint]\nextend-select = [\"B\"]\n", "a.toml", ""),
			[]string{"error: ruff.toml: ruff gathers lint.extend-select along the files that extend one another rather than taking it from one, which the plugin does not do"}},
		{"ignore in a chain", `{"tool": "ruff", "key": "lint.ignore"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "[lint]\nignore = [\"E501\"]\n"),
			[]string{"error: ruff.toml: ruff gathers lint.ignore along..."}},
		{"a chain takes line-length from one file", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "line-length = 1\n"),
			[]string{"a.toml:1=1"}},
		{"the top asked, [lint] set", `{"tool": "ruff", "key": "select"}`,
			files("ruff.toml", "select = [\"E\"]\n[lint]\nselect = [\"F\"]\n"),
			[]string{"error: ruff.toml: ruff.toml:3 sets lint.select too, which ruff reads as the same setting: it takes the one under [lint] before the one at the top of a file, and a file's before the file it extends, which the plugin does not weigh"}},
		{"[lint] asked, the top set", `{"tool": "ruff", "key": "lint.select"}`,
			files("ruff.toml", "extend = \"a.toml\"\n", "a.toml", "select = [\"E\"]\n"),
			[]string{"error: ruff.toml: ..."}},
		{"[lint] asked, the top set nearer", `{"tool": "ruff", "key": "lint.dummy-variable-rgx"}`,
			files("ruff.toml", "extend = \"base.toml\"\ndummy-variable-rgx = \"^a$\"\n", "base.toml", "[lint]\ndummy-variable-rgx = \"^b$\"\n"),
			[]string{"error: ruff.toml: ruff.toml:2 sets dummy-variable-rgx too, which ruff reads as the same setting..."}},
		{"[lint] asked, the top set in the base", `{"tool": "ruff", "key": "lint.mccabe.max-complexity"}`,
			files("ruff.toml", "[lint.mccabe]\nmax-complexity = 5\n", "pyproject.toml", "[tool.ruff.mccabe]\nmax-complexity = 9\n"),
			[]string{"ruff.toml:2=5"}},
	})
}

// Black reads only [tool.black] of a pyproject.toml, from the closest one
// that has it, and reads - and _ in a key as one. Planted breaks: twins
// off for black; counted dropped from black's pyproject.toml.
func TestBlackReadsTheClosestToolBlack(t *testing.T) {
	runCases(t, []lookupCase{
		{"line-length", `{"tool": "black", "key": "line-length", "dir": "app"}`,
			files("app/pyproject.toml", "[project]\n", "pyproject.toml", "[tool.black]\nline_length = 88\n"),
			[]string{"pyproject.toml:2=88"}},
		{"written both ways", `{"tool": "black", "key": "line-length"}`,
			files("pyproject.toml", "[tool.black]\nline-length = 88\nline_length = 99\n"),
			[]string{"error: pyproject.toml: pyproject.toml sets line-length twice, at lines 2 (in [tool.black]) and 3 (in [tool.black]), and the plugin does not say which black takes"}},
		{"a list", `{"tool": "black", "key": "target-version"}`,
			files("pyproject.toml", "[tool.black]\ntarget-version = [\"py311\", \"py312\"]\n"),
			[]string{"pyproject.toml:2=py311", "pyproject.toml:2=py312"}},
		{"inferred", `{"tool": "black", "key": "target-version"}`,
			files("pyproject.toml", "[tool.black]\n"),
			[]string{"no value: black reads pyproject.toml, and it does not set target-version; black then infers target-version from requires-python in [project]"}},
	})
}

// Mypy takes mypy.ini, .mypy.ini, a pyproject.toml with [tool.mypy], then
// a setup.cfg with [mypy]; mypy.ini counts with no [mypy], and a path
// setting holding $ or ~ is not literal. Planted breaks: mypy.ini after
// pyproject.toml; setup.cfg counted without [mypy]; mypy's expands
// dropped; ascii off for mypy.
func TestMypyTakesItsFileFirst(t *testing.T) {
	runCases(t, []lookupCase{
		{"mypy.ini first", `{"tool": "mypy", "key": "strict"}`,
			files("pyproject.toml", "[tool.mypy]\nstrict = false\n", "mypy.ini", "[mypy]\nstrict = True\n"),
			[]string{"mypy.ini:2=True"}},
		{"mypy.ini without [mypy] still counts", `{"tool": "mypy", "key": "strict"}`,
			files("pyproject.toml", "[tool.mypy]\nstrict = false\n", "mypy.ini", "[mypy-foo.*]\nignore_errors = True\n"),
			[]string{"no value: mypy reads mypy.ini, and it does not set strict; mypy then uses its default"}},
		{"pyproject.toml before setup.cfg", `{"tool": "mypy", "key": "strict"}`,
			files("setup.cfg", "[mypy]\nstrict = True\n", "pyproject.toml", "[tool.mypy]\nstrict = false\n"),
			[]string{"pyproject.toml:2=false"}},
		{"setup.cfg without [mypy] is passed over", `{"tool": "mypy", "key": "strict", "dir": "a"}`,
			files("a/setup.cfg", "[flake8]\n", "setup.cfg", "[mypy]\nstrict = True\n"),
			[]string{"setup.cfg:2=True"}},
		{"a DEFAULT option", `{"tool": "mypy", "key": "strict"}`,
			files("mypy.ini", "[DEFAULT]\nstrict = True\n[mypy]\n"),
			[]string{"mypy.ini:2=True"}},
		{"a path from the environment", `{"tool": "mypy", "key": "cache_dir"}`,
			files("mypy.ini", "[mypy]\ncache_dir = $HOME/.cache\n"),
			[]string{"mypy.ini:2=$HOME/.cache (not literal)"}},
		{"a $ elsewhere is text", `{"tool": "mypy", "key": "always_true"}`,
			files("mypy.ini", "[mypy]\nalways_true = $X\n"),
			[]string{"mypy.ini:2=$X"}},
		{"the key in another spelling", `{"tool": "mypy", "key": "warn_unused_ignores"}`,
			files("mypy.ini", "[mypy]\nwarn-unused-ignores = True\n"),
			[]string{"error: mypy.ini:2: sets warn-unused-ignores, not warn_unused_ignores, and mypy does not read the one as the other; write the key as the file does"}},
		{"the locale's encoding", `{"tool": "mypy", "key": "strict"}`,
			files("mypy.ini", "[mypy]\n# é\nstrict = True\n"),
			[]string{"error: mypy.ini: the file is not ASCII, and the tool reads it in the encoding of the machine's locale, which the plugin does not see"}},
	})
}

// Pyright takes pyrightconfig.json before [tool.pyright] of a
// pyproject.toml, reads it as JSON with comments and trailing commas, and
// follows extends; a search whose file differs between its command line
// and its language server is refused. Planted breaks: pyrightconfig.json
// after pyproject.toml; pyrightRefuse passing a file above dir; extend
// off for pyright.
func TestPyrightTakesPyrightconfigFirst(t *testing.T) {
	runCases(t, []lookupCase{
		{"pyrightconfig.json first", `{"tool": "pyright", "key": "typeCheckingMode"}`,
			files("pyproject.toml", "[tool.pyright]\ntypeCheckingMode = \"basic\"\n", "pyrightconfig.json", "{\n  // strict\n  \"typeCheckingMode\": \"strict\",\n}\n"),
			[]string{"pyrightconfig.json:3=strict"}},
		{"pyproject.toml alone", `{"tool": "pyright", "key": "include"}`,
			files("pyproject.toml", "[tool.pyright]\ninclude = [\n  \"src\",\n]\n"),
			[]string{"pyproject.toml:3=src"}},
		{"extends", `{"tool": "pyright", "key": "pythonVersion"}`,
			files("pyrightconfig.json", "{\"extends\": \"base/config.json\", \"typeCheckingMode\": \"strict\"}", "base/config.json", "{\n/* base */ \"pythonVersion\": \"3.12\"}"),
			[]string{"base/config.json:2=3.12"}},
		{"extends a pyproject.toml", `{"tool": "pyright", "key": "pythonVersion"}`,
			files("pyrightconfig.json", "{\"extends\": \"pyproject.toml\"}", "pyproject.toml", "[tool.pyright]\npythonVersion = \"3.11\"\n"),
			[]string{"pyproject.toml:2=3.11"}},
		{"a pyrightconfig.json above dir", `{"tool": "pyright", "key": "typeCheckingMode", "dir": "app"}`,
			files("pyrightconfig.json", "{\"typeCheckingMode\": \"strict\"}"),
			[]string{"error: pyrightconfig.json: pyright's command line takes this file, above app, and its language server looks in the project's root alone; set dir to ., or add a pyrightconfig.json to app"}},
		{"a pyproject.toml below a pyrightconfig.json", `{"tool": "pyright", "key": "typeCheckingMode", "dir": "app"}`,
			files("app/pyproject.toml", "[tool.pyright]\ntypeCheckingMode = \"basic\"\n", "pyrightconfig.json", "{}"),
			[]string{"error: app/pyproject.toml: pyright's command line takes pyrightconfig.json, which it looks for up the tree before any pyproject.toml, and its language server takes this file; the plugin does not say which"}},
		{"a pyproject.toml above dir", `{"tool": "pyright", "key": "typeCheckingMode", "dir": "app"}`,
			files("pyproject.toml", "[tool.pyright]\ntypeCheckingMode = \"basic\"\n"),
			[]string{"pyproject.toml:2=basic"}},
		{"a key written twice", `{"tool": "pyright", "key": "include"}`,
			files("pyrightconfig.json", "{\"include\": [], \"include\": [\"a\"]}"),
			[]string{`error: pyrightconfig.json:1: the key "include" is written twice in one object`}},
		{"an object", `{"tool": "pyright", "key": "executionEnvironments"}`,
			files("pyrightconfig.json", "{\"executionEnvironments\": [{\"root\": \"a\"}]}"),
			[]string{"error: pyrightconfig.json:1: executionEnvironments is a table or holds one, which has no value to compare; name a key inside it"}},
	})
}

// Pytest takes pytest.toml, .pytest.toml, pytest.ini, .pytest.ini, a
// pyproject.toml with its tables, tox.ini with [pytest], then setup.cfg
// with [tool:pytest], and fails on what pytest fails on, in the later
// files of the directory too. Planted breaks: pytest.ini left
// out; readsRest off for pytest; pytestSetupCheck passing
// [pytest]; pytestPyprojectCheck passing both tables.
func TestPytestTakesItsFilesInOrder(t *testing.T) {
	runCases(t, []lookupCase{
		{"pytest.ini before pyproject.toml", `{"tool": "pytest", "key": "addopts"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\naddopts = \"-q\"\n", "pytest.ini", "[pytest]\naddopts = -ra\n  --strict-markers\n"),
			[]string{"pytest.ini:2=-ra\n--strict-markers"}},
		{"pytest.ini counts with no [pytest]", `{"tool": "pytest", "key": "addopts"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\naddopts = \"-q\"\n", "pytest.ini", "# empty\n"),
			[]string{"no value: pytest reads pytest.ini, and it does not set addopts; pytest then uses its default"}},
		{"pytest.toml", `{"tool": "pytest", "key": "minversion"}`,
			files("pytest.toml", "[pytest]\nminversion = \"9.0\"\n", "pytest.ini", "[pytest]\nminversion = 8\n"),
			[]string{"pytest.toml:2=9.0"}},
		{"pytest.toml with a setting at the top", `{"tool": "pytest", "key": "minversion"}`,
			files("pytest.toml", "minversion = \"9.0\"\n"),
			[]string{"error: pytest.toml: pytest refuses a setting outside its [pytest] table, here minversion"}},
		{"[tool.pytest] in pyproject.toml", `{"tool": "pytest", "key": "testpaths"}`,
			files("pyproject.toml", "[tool.pytest]\ntestpaths = [\"tests\"]\n"),
			[]string{"pyproject.toml:2=tests"}},
		{"both tables", `{"tool": "pytest", "key": "testpaths"}`,
			files("pyproject.toml", "[tool.pytest]\ntestpaths = [\"tests\"]\n[tool.pytest.ini_options]\n"),
			[]string{"error: pyproject.toml: pytest refuses [tool.pytest] and [tool.pytest.ini_options] in one file"}},
		{"an empty [tool.pytest] is passed over", `{"tool": "pytest", "key": "testpaths"}`,
			files("pyproject.toml", "[tool.pytest]\n", "tox.ini", "[pytest]\ntestpaths = t\n"),
			[]string{"tox.ini:2=t"}},
		{"tox.ini before setup.cfg", `{"tool": "pytest", "key": "testpaths"}`,
			files("setup.cfg", "[tool:pytest]\ntestpaths = s\n", "tox.ini", "[pytest]\ntestpaths = t\n"),
			[]string{"tox.ini:2=t"}},
		{"setup.cfg", `{"tool": "pytest", "key": "testpaths", "dir": "a"}`,
			files("setup.cfg", "[tool:pytest]\ntestpaths = s ; kept\n"),
			[]string{"setup.cfg:2=s ; kept"}},
		{"setup.cfg with [pytest]", `{"tool": "pytest", "key": "testpaths"}`,
			files("setup.cfg", "[pytest]\ntestpaths = s\n"),
			[]string{"error: setup.cfg: pytest fails on a [pytest] section in setup.cfg, which it reads as [tool:pytest]"}},
		{"a later file pytest fails on", `{"tool": "pytest", "key": "testpaths"}`,
			files("pytest.ini", "[pytest]\ntestpaths = t\n", "setup.cfg", "[pytest]\n"),
			[]string{"error: setup.cfg: pytest fails on a [pytest]..."}},
		{"a later file that does not parse", `{"tool": "pytest", "key": "testpaths"}`,
			files("pytest.ini", "[pytest]\ntestpaths = t\n", "tox.ini", "x\n"),
			[]string{`error: tox.ini:1: "x" is neither a section header nor name = value, which iniconfig refuses`}},
	})
}

// Flake8 takes setup.cfg, then tox.ini, then .flake8, each only with a
// [flake8] or [flake8:local-plugins] section, and reads - and _ in an
// option's name as one. Planted breaks: .flake8 before setup.cfg; counted
// dropped from flake8's setup.cfg; twins off for flake8.
func TestFlake8TakesSetupCfgFirst(t *testing.T) {
	runCases(t, []lookupCase{
		{"setup.cfg first", `{"tool": "flake8", "key": "max-line-length"}`,
			files(".flake8", "[flake8]\nmax-line-length = 79\n", "setup.cfg", "[flake8]\nmax_line_length = 120\n"),
			[]string{"setup.cfg:2=120"}},
		{"a setup.cfg without [flake8] is passed over", `{"tool": "flake8", "key": "max-line-length"}`,
			files(".flake8", "[flake8]\nmax-line-length = 79\n", "setup.cfg", "[mypy]\n"),
			[]string{".flake8:2=79"}},
		{"local plugins count", `{"tool": "flake8", "key": "max-line-length"}`,
			files(".flake8", "[flake8]\nmax-line-length = 79\n", "tox.ini", "[flake8:local-plugins]\nextension = X = x:X\n"),
			[]string{"no value: flake8 reads tox.ini, and it does not set max-line-length; flake8 then uses its default"}},
		{"a value over lines", `{"tool": "flake8", "key": "extend-ignore"}`,
			files("tox.ini", "[flake8]\nextend-ignore =\n    E203,\n\n    W503 # kept\n"),
			[]string{"tox.ini:2=\nE203,\n\nW503 # kept"}},
		{"a section written twice", `{"tool": "flake8", "key": "extend-ignore"}`,
			files("tox.ini", "[flake8]\n[flake8]\n"),
			[]string{`error: tox.ini:2: the section "flake8" is written twice, which configparser refuses`}},
		{"no file", `{"tool": "flake8", "key": "extend-ignore"}`,
			files("pyproject.toml", "[tool.flake8]\nextend-ignore = [\"E\"]\n"),
			[]string{"no value: flake8 takes none of the entry's files for its configuration: it looks in the root for setup.cfg, tox.ini, .flake8, and the entry's files hold none it takes; flake8 then goes on up to the user's home directory, above the root, or uses its defaults"}},
	})
}

// Isort takes the first of .isort.cfg, pyproject.toml, setup.cfg and
// tox.ini that holds a setting in one of its sections, refuses an
// .editorconfig it would read, and expands % in an INI file. Planted
// breaks: counted by the table alone for isort's pyproject.toml; the
// .editorconfig probe passing [*.py]; interpolation off for isort.
func TestIsortTakesTheFirstFileWithSettings(t *testing.T) {
	runCases(t, []lookupCase{
		{".isort.cfg", `{"tool": "isort", "key": "profile"}`,
			files("pyproject.toml", "[tool.isort]\nprofile = \"google\"\n", ".isort.cfg", "[settings]\nprofile = black\n"),
			[]string{".isort.cfg:2=black"}},
		{"an empty [tool.isort] is passed over", `{"tool": "isort", "key": "profile"}`,
			files("pyproject.toml", "[tool.isort]\n", "setup.cfg", "[isort]\nprofile = black\n"),
			[]string{"setup.cfg:2=black"}},
		{"two sections of one file", `{"tool": "isort", "key": "profile"}`,
			files("setup.cfg", "[isort]\nprofile = black\n[tool:isort]\nprofile = google\n"),
			[]string{"error: setup.cfg: setup.cfg sets profile twice, at lines 2 (in [isort]) and 4 (in [tool:isort]), and the plugin does not say which isort takes"}},
		{"a section written twice is one", `{"tool": "isort", "key": "profile"}`,
			files("tox.ini", "[isort]\nprofile = black\n[isort]\nline_length = 9\nprofile = google\n"),
			[]string{"tox.ini:5=google"}},
		{"interpolation", `{"tool": "isort", "key": "known_first_party"}`,
			files(".isort.cfg", "[settings]\nknown_first_party = a%%b\n"),
			[]string{".isort.cfg:2=a%%b (not literal)"}},
		{"an .editorconfig it reads", `{"tool": "isort", "key": "line_length"}`,
			files(".editorconfig", "root = true\n[*.py]\nmax_line_length = 99\n"),
			[]string{"error: .editorconfig: isort reads its settings from the section [*.py] here..."}},
		{"an .editorconfig for other files", `{"tool": "isort", "key": "line_length"}`,
			files(".editorconfig", "[*.{js,ts}]\nindent_size = 2\n[*.{md, py}]\n"),
			[]string{"error: .editorconfig: isort reads its settings from the section [*.{md, py}] here..."}},
		{"an .editorconfig isort passes over", `{"tool": "isort", "key": "line_length"}`,
			files(".editorconfig", "[*.{js,ts}]\nindent_size = 2\n[Makefile]\n"),
			[]string{"no value: isort takes none of the entry's files..."}},
	})
}

// Coverage looks in its directory only, takes .coveragerc and
// .coveragerc.toml whenever they are there and setup.cfg, tox.ini and
// pyproject.toml once they set an option, and expands $ in every value.
// A foreign file it may pass over, when a later file sets the key, is
// refused. Planted breaks: walk on for coverage; foreign off for
// setup.cfg; coverage's expands dropped.
func TestCoverageLooksInItsDirectoryOnly(t *testing.T) {
	runCases(t, []lookupCase{
		{".coveragerc", `{"tool": "coverage", "key": "run.branch"}`,
			files("pyproject.toml", "[tool.coverage.run]\nbranch = false\n", ".coveragerc", "[run]\nbranch = True\n"),
			[]string{".coveragerc:2=True"}},
		{".coveragerc with [coverage:run]", `{"tool": "coverage", "key": "run.branch"}`,
			files(".coveragerc", "[coverage:run]\nbranch = True\n"),
			[]string{".coveragerc:2=True"}},
		{".coveragerc.toml", `{"tool": "coverage", "key": "report.fail_under"}`,
			files(".coveragerc.toml", "[tool.coverage.report]\nfail_under = 90\n"),
			[]string{".coveragerc.toml:2=90"}},
		{"setup.cfg", `{"tool": "coverage", "key": "report.fail_under"}`,
			files("setup.cfg", "[flake8]\n[coverage:report]\nfail_under = 90\n", "pyproject.toml", "[tool.coverage.report]\nfail_under = 80\n"),
			[]string{"setup.cfg:3=90"}},
		{"a setup.cfg it may pass over", `{"tool": "coverage", "key": "report.fail_under"}`,
			files("setup.cfg", "[coverage:run]\nbranch = 1\n", "pyproject.toml", "[tool.coverage.report]\nfail_under = 80\n"),
			[]string{"error: setup.cfg: coverage takes its settings from it only when it sets an option coverage knows, and pyproject.toml, which sets report.fail_under, comes after it; the plugin cannot tell which coverage reads"}},
		{"an empty section counts no file", `{"tool": "coverage", "key": "report.fail_under"}`,
			files("tox.ini", "[coverage:report]\n", "pyproject.toml", "[tool.coverage.report]\nfail_under = 80\n"),
			[]string{"pyproject.toml:2=80"}},
		{"not above", `{"tool": "coverage", "key": "run.branch", "dir": "a"}`,
			files(".coveragerc", "[run]\nbranch = True\n"),
			[]string{"no value: coverage takes none of the entry's files for its configuration: it looks in a for .coveragerc, .coveragerc.toml, setup.cfg, tox.ini, pyproject.toml, and the entry's files hold none it takes; coverage looks in its working directory only, and then uses its defaults"}},
		{"an environment variable", `{"tool": "coverage", "key": "run.data_file"}`,
			files(".coveragerc", "[run]\ndata_file = ${DATA}/.coverage\n"),
			[]string{".coveragerc:2=${DATA}/.coverage (not literal)"}},
		{"in TOML too", `{"tool": "coverage", "key": "run.omit"}`,
			files("pyproject.toml", "[tool.coverage.run]\nomit = [\"a\", \"$B\"]\n"),
			[]string{"pyproject.toml:2=a", "pyproject.toml:2=$B (not literal)"}},
		{"no interpolation", `{"tool": "coverage", "key": "report.format"}`,
			files(".coveragerc", "[report]\nformat = 100%\n"),
			[]string{".coveragerc:2=100%"}},
	})
}

// Pylint takes pylintrc, pylintrc.toml, .pylintrc, .pylintrc.toml,
// pyproject.toml, setup.cfg, then tox.ini, in its directory, and reads an
// option from any of its sections; one set in two sections is refused.
// Planted breaks: pylintrc left out; the prefixes of pylint's
// setup.cfg every section; inline off for pylint.
func TestPylintReadsAnyOfItsSections(t *testing.T) {
	runCases(t, []lookupCase{
		{"pylintrc", `{"tool": "pylint", "key": "max-line-length"}`,
			files(".pylintrc", "[FORMAT]\nmax-line-length = 80\n", "pylintrc", "[FORMAT]\nmax-line-length = 100 ; wide\n"),
			[]string{"pylintrc:2=100"}},
		{"an empty pylintrc counts", `{"tool": "pylint", "key": "max-line-length"}`,
			files("pyproject.toml", "[tool.pylint.format]\nmax-line-length = 80\n", "pylintrc", ""),
			[]string{"no value: pylint reads pylintrc, and it does not set max-line-length; pylint then uses its default"}},
		{"pyproject.toml", `{"tool": "pylint", "key": "max-line-length"}`,
			files("pyproject.toml", "[tool.pylint.format]\nmax-line-length = 80\n", "setup.cfg", "[pylint.format]\nmax-line-length = 90\n"),
			[]string{"pyproject.toml:2=80"}},
		{"setup.cfg reads its pylint sections", `{"tool": "pylint", "key": "max-line-length"}`,
			files("setup.cfg", "[flake8]\nmax-line-length = 70\n[pylint.format]\nmax-line-length = 90\n"),
			[]string{"setup.cfg:4=90"}},
		{"two sections", `{"tool": "pylint", "key": "disable"}`,
			files("pylintrc", "[MAIN]\ndisable = C0114\n[MESSAGES CONTROL]\ndisable = C0115\n"),
			[]string{"error: pylintrc: pylintrc sets disable twice, at lines 2 (in [MAIN]) and 4 (in [MESSAGES CONTROL]), and the plugin does not say which pylint takes"}},
		{"interpolation", `{"tool": "pylint", "key": "init-hook"}`,
			files("pylintrc", "[MAIN]\ninit-hook = print('100%%')\n"),
			[]string{"pylintrc:2=print('100%%') (not literal)"}},
		{"a path option", `{"tool": "pylint", "key": "source-roots"}`,
			files("pyproject.toml", "[tool.pylint.main]\nsource-roots = [\"~/src\"]\n"),
			[]string{"pyproject.toml:2=~/src (not literal)"}},
		{"not above", `{"tool": "pylint", "key": "disable", "dir": "pkg"}`,
			files("pylintrc", "[MAIN]\ndisable = C\n"),
			[]string{"no value: pylint takes none of the entry's files..."}},
	})
}

// When dir holds no file pylint takes, pylint goes on: while a directory
// holds __init__.py, to the rc files of the directory above it, each
// taken whatever it holds, and then to the closest pyproject.toml from dir
// up, taken when it has [tool.pylint] and otherwise the end of the search.
// A package walk past the root is refused. An __init__.py the entry does
// not send counts as absent, so an entry that lists pylint's files alone
// reads the pyproject.toml where pylint, with a/b/__init__.py in the
// repository, takes 90 from a/.pylintrc (docs/reference.md tells the
// entry to list it). Planted breaks: pylint's later
// left out; the package walk taking a parent's rc file without
// __init__.py; the pyproject.toml search going on past one without
// [tool.pylint]; the root's __init__.py read as the end of the walk.
func TestPylintLooksInParentPackagesAndTheClosestPyproject(t *testing.T) {
	const tomlPylint = "[tool.pylint.format]\nmax-line-length = 80\n"
	runCases(t, []lookupCase{
		{"a pyproject.toml above", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("pyproject.toml", tomlPylint, "a/setup.cfg", "[flake8]\nx = 1\n"),
			[]string{"pyproject.toml:2=80"}},
		{"the closest pyproject.toml ends the search", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("pyproject.toml", tomlPylint, "a/pyproject.toml", "[project]\nname = \"a\"\n"),
			[]string{"no value: pylint takes none of the entry's files..."}},
		{"an rc file in the parent package", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("a/b/__init__.py", "", "a/.pylintrc", "[FORMAT]\nmax-line-length = 90\n", "pyproject.toml", tomlPylint),
			[]string{"a/.pylintrc:2=90"}},
		{"an __init__.py the entry leaves out", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("a/.pylintrc", "[FORMAT]\nmax-line-length = 90\n", "pyproject.toml", tomlPylint),
			[]string{"pyproject.toml:2=80"}},
		{"up through every package", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("a/b/__init__.py", "", "a/__init__.py", "", "pylintrc", "[FORMAT]\nmax-line-length = 90\n", "pyproject.toml", tomlPylint),
			[]string{"pylintrc:2=90"}},
		{"no further than the packages", `{"tool": "pylint", "key": "max-line-length", "dir": "a/b"}`,
			files("a/b/__init__.py", "", "pylintrc", "[FORMAT]\nmax-line-length = 90\n", "pyproject.toml", tomlPylint),
			[]string{"pyproject.toml:2=80"}},
		{"an rc file counts whatever it holds", `{"tool": "pylint", "key": "max-line-length", "dir": "a"}`,
			files("a/__init__.py", "", "pylintrc.toml", "[tool.black]\nline-length = 90\n", "pyproject.toml", tomlPylint),
			[]string{"no value: pylint reads pylintrc.toml, and it does not set max-line-length; pylint then uses its default"}},
		{"past the root", `{"tool": "pylint", "key": "max-line-length", "dir": "a"}`,
			files("a/__init__.py", "", "__init__.py", "", "pyproject.toml", tomlPylint),
			[]string{"error: __init__.py: the root holds __init__.py, so pylint looks for an rc file in the directory above the root, which errata does not see"}},
	})
}

// A file the tool reads that does not parse is an error naming it and
// the line, and a file the tool passes over is not read. A file that
// starts with a byte order mark is refused: mypy and flake8 keep it in the
// first line, so [mypy] is no section to them, while coverage and pylint
// drop it. Planted breaks: read passing over a parse error; the byte order
// mark check in checkPythonText off.
func TestAFileThatDoesNotParseIsAnError(t *testing.T) {
	runCases(t, []lookupCase{
		{"TOML", `{"tool": "ruff", "key": "line-length"}`,
			files("ruff.toml", "a = 1\nb = \n"),
			[]string{"error: ruff.toml:2: ..."}},
		{"INI", `{"tool": "flake8", "key": "x"}`,
			files("setup.cfg", "x = 1\n"),
			[]string{"error: setup.cfg:1: no section header comes before it"}},
		{"JSON", `{"tool": "pyright", "key": "x"}`,
			files("pyrightconfig.json", "{\n\"x\": 1\n/* open\n}"),
			[]string{"error: pyrightconfig.json:3: a /* comment is never closed"}},
		{"a file passed over", `{"tool": "flake8", "key": "x"}`,
			files("pyproject.toml", "a = \n", ".flake8", "[flake8]\nx = 1\n"),
			[]string{".flake8:2=1"}},
		{"INI with a byte order mark", `{"tool": "flake8", "key": "x"}`,
			files("setup.cfg", "\xef\xbb\xbf[flake8]\nx = 1\n"),
			[]string{"error: setup.cfg: the file starts with a byte order mark; save it without one"}},
		{"TOML with a byte order mark", `{"tool": "ruff", "key": "x"}`,
			files("ruff.toml", "\xef\xbb\xbfx = 1\n"),
			[]string{"error: ruff.toml: the file starts with a byte order mark; save it without one"}},
		{"JSON with a byte order mark", `{"tool": "pyright", "key": "x"}`,
			files("pyrightconfig.json", "\xef\xbb\xbf{\"x\": 1}"),
			[]string{"error: pyrightconfig.json: the file starts with a byte order mark; save it without one"}},
	})
}

// Pylint reads a setting directly in [tool.pylint] as well as in the
// tables below it, so one there is the value, and one set in both places
// is refused. Planted break: pylint's TOML sources without the table
// tool.pylint.
func TestPylintReadsToolPylintItself(t *testing.T) {
	runCases(t, []lookupCase{
		{"directly", `{"tool": "pylint", "key": "jobs"}`,
			files("pyproject.toml", "[tool.pylint]\njobs = 4\n"),
			[]string{"pyproject.toml:2=4"}},
		{"in both", `{"tool": "pylint", "key": "jobs"}`,
			files("pyproject.toml", "[tool.pylint]\njobs = 4\n[tool.pylint.main]\njobs = 2\n"),
			[]string{"error: pyproject.toml: pyproject.toml sets jobs twice, at lines 2 (in [tool.pylint]) and 4 (in [tool.pylint.main]), and the plugin does not say which pylint takes"}},
	})
}

// The files one entry reads may make one token, a line end, a comma, an
// opening bracket or brace, an = or a :, for every 16 bytes of max_bytes
// between them, and a file past that is refused before it is parsed.
// Planted breaks: count never refusing; 8 bytes a token.
func TestTheTokensOfTheFilesReadAreBounded(t *testing.T) {
	spec := `{"tool": "ruff", "key": "a"}`
	lines := "a = 1\nb = 2\nc = 3\nd = 4\ne = 5\n"
	for _, c := range []struct {
		name string
		data string
		want string
	}{
		{"at the limit", lines, "ruff.toml:1=1"},
		{"past it", lines + "\n", "error: ruff.toml: the files read for this entry may make more than 10 tokens, the limit, one for every 16 bytes of max_bytes; raise max_bytes to read files this dense"},
	} {
		got := shown(ext.Within(160).Extract(t, spec, accepttest.File("ruff.toml", c.data)))
		if !sameShown(got, []string{c.want}) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A TOML file reads as tomllib reads it: floats, infinities, dates and
// times, inline tables and arrays of tables give their values, and a
// number out of range, a date that does not exist and a key defined twice
// over are errors at their line.
func TestTOMLReadsAsTomllibDoes(t *testing.T) {
	ruff := func(key string) string { return `{"tool": "ruff", "key": "` + key + `"}` }
	runCases(t, []lookupCase{
		{"a float", ruff("x"), files("ruff.toml", "x = 1.5\n"), []string{"ruff.toml:1=1.5 (not literal)"}},
		{"an infinity", ruff("x"), files("ruff.toml", "x = -inf\n"), []string{"ruff.toml:1=-inf (not literal)"}},
		{"a float out of range", ruff("x"), files("ruff.toml", "x = 1e400\n"), []string{"error: ruff.toml:1: \"1e400\" is not a valid Float: it does not fit in 64 bits"}},
		{"an integer out of range", ruff("x"), files("ruff.toml", "x = 0x1_0000_0000_0000_0000\n"), []string{"error: ruff.toml:1: \"0x1_0000_0000_0000_0000\" is not a valid Integer: it does not fit in 64 bits"}},
		{"a datetime", ruff("x"), files("ruff.toml", "x = 1979-05-27 07:32:00Z\n"), []string{"ruff.toml:1=1979-05-27 07:32:00Z"}},
		{"a local datetime", ruff("x"), files("ruff.toml", "x = 1979-05-27t07:32:00\n"), []string{"ruff.toml:1=1979-05-27t07:32:00"}},
		{"a time", ruff("x"), files("ruff.toml", "x = 07:32:00.5\n"), []string{"ruff.toml:1=07:32:00.5"}},
		{"a date", ruff("x"), files("ruff.toml", "x = 2024-02-29\n"), []string{"ruff.toml:1=2024-02-29"}},
		{"no such date", ruff("x"), files("ruff.toml", "\nx = 2026-02-30\n"), []string{"error: ruff.toml:2: \"2026-02-30\" is not a valid LocalDate: no such date or time"}},
		{"no such time", ruff("x"), files("ruff.toml", "x = 25:00:00\n"), []string{"error: ruff.toml:1: \"25:00:00\" is not a valid LocalTime: no such date or time"}},
		{"an inline table", ruff("x.a"), files("ruff.toml", "x = {a = 1, b = [2]}\n"), []string{"ruff.toml:1=1"}},
		{"an array in an inline table", ruff("x.b"), files("ruff.toml", "x = {a = 1, b = [2]}\n"), []string{"ruff.toml:1=2"}},
		{"an array of tables", ruff("x"), files("ruff.toml", "[[x]]\na = 1\n[[x]]\na = 2\n"), []string{"error: ruff.toml:1: x is a table or holds one, which has no value to compare; name a key inside it"}},
		{"a key below one", ruff("y.z"), files("ruff.toml", "[[x]]\na = 1\n[[x]]\n[y]\nz = 3\n"), []string{"ruff.toml:5=3"}},
		{"over a value", ruff("x"), files("ruff.toml", "x = 1\n[[x]]\n"), []string{"error: ruff.toml:2: \"x\" is already defined, as a value"}},
		{"over a table", ruff("x"), files("ruff.toml", "[x]\n[[x]]\n"), []string{"error: ruff.toml:2: \"x\" is already defined, as a table"}},
		{"over a dotted key", ruff("x"), files("ruff.toml", "x.a = 1\n[[x]]\n"), []string{"error: ruff.toml:2: \"x\" is already defined, as a table by a dotted key"}},
		{"a table over it", ruff("x"), files("ruff.toml", "[[x]]\n[x]\n"), []string{"error: ruff.toml:2: \"x\" is already defined, as an array of tables"}},
	})
}
