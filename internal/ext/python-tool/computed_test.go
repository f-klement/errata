package pythontool

import (
	"fmt"
	"strings"
	"testing"
)

// pylint takes the quotes off a string option, joins a TOML list with
// commas before it splits it again, and globs source-roots, so such a
// value is not literal. Planted breaks: pylintComputes passing an item
// with a comma; quoted never true; source-roots expanding $~ alone.
func TestPylintReadsItsValuesAsPylintDoes(t *testing.T) {
	runCases(t, []lookupCase{
		{"a quoted string option", `{"tool": "pylint", "key": "indent-string"}`,
			files("pylintrc", "[FORMAT]\nindent-string='    '\n"),
			[]string{"pylintrc:2='    ' (not literal)"}},
		{"a quote at the end alone", `{"tool": "pylint", "key": "msg-template"}`,
			files("pylintrc", "[REPORTS]\nmsg-template={path}\"\n"),
			[]string{"pylintrc:2={path}\" (not literal)"}},
		{"an unquoted string option", `{"tool": "pylint", "key": "indent-string"}`,
			files("pylintrc", "[FORMAT]\nindent-string=\\t\n"),
			[]string{"pylintrc:2=\\t"}},
		{"quotes on another option", `{"tool": "pylint", "key": "good-names"}`,
			files("pylintrc", "[BASIC]\ngood-names='i'\n"),
			[]string{"pylintrc:2='i'"}},
		{"a list item with a comma", `{"tool": "pylint", "key": "disable"}`,
			files("pyproject.toml", "[tool.pylint.messages_control]\ndisable = [\"C0114,C0115\", \"W0611\"]\n"),
			[]string{"pyproject.toml:2=C0114,C0115 (not literal)", "pyproject.toml:2=W0611"}},
		{"a list of a string option", `{"tool": "pylint", "key": "generated-members"}`,
			files("pyproject.toml", "[tool.pylint.typecheck]\ngenerated-members = [\"a\"]\n"),
			[]string{"pyproject.toml:2=a (not literal)"}},
		{"a glob in source-roots", `{"tool": "pylint", "key": "source-roots"}`,
			files("pyproject.toml", "[tool.pylint.main]\nsource-roots = [\"src/*\", \"lib\"]\n"),
			[]string{"pyproject.toml:2=src/* (not literal)", "pyproject.toml:2=lib"}},
		{"a float through str()", `{"tool": "pylint", "key": "py-version"}`,
			files("pyproject.toml", "[tool.pylint.main]\npy-version = 3.10\n"),
			[]string{"pyproject.toml:2=3.10 (not literal)"}},
		{"a version as a string", `{"tool": "pylint", "key": "py-version"}`,
			files("pyproject.toml", "[tool.pylint.main]\npy-version = \"3.10\"\n"),
			[]string{"pyproject.toml:2=3.10"}},
	})
}

// mypy reads allow_redefinition_new as allow_redefinition and no_X,
// allow_X and show_X as the inverse of X, disallow_X and hide_X, taking the
// later key of a section, and strict turns on flags the plugin does not
// list; such a key is refused. files is globbed and expanded. Planted
// breaks: mypyRefuse passing two spellings; the other spelling's check
// comparing nothing; strict not checked; files expanding $~ alone; the
// no_ rule, the allow_ to disallow_ rule and allow_redefinition_new's rule
// dropped from mypyRespell; the asked key left unlowered for an INI file.
func TestMypyReadsSpellingsOfOneOptionAsOne(t *testing.T) {
	runCases(t, []lookupCase{
		{"two spellings", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("mypy.ini", "[mypy]\ndisallow_untyped_defs = True\nallow_untyped_defs = True\n"),
			[]string{"error: mypy.ini: sets disallow_untyped_defs at line 2 and allow_untyped_defs at line 3, which mypy reads as one option, taking the later of them; the plugin does not say which"}},
		{"the inverse alone", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\nallow_untyped_defs = true\n"),
			[]string{"error: pyproject.toml: sets allow_untyped_defs at line 2, which mypy reads as the option of disallow_untyped_defs, inverted or not; ask for allow_untyped_defs"}},
		{"no_", `{"tool": "mypy", "key": "implicit_reexport"}`,
			files("mypy.ini", "[mypy]\nno_implicit_reexport = True\n"),
			[]string{"error: mypy.ini: sets no_implicit_reexport at line 2, which mypy reads as the option of implicit_reexport, inverted or not; ask for no_implicit_reexport"}},
		{"show_", `{"tool": "mypy", "key": "hide_error_codes"}`,
			files("mypy.ini", "[mypy]\nshow_error_codes = True\n"),
			[]string{"error: mypy.ini: sets show_error_codes at line 2, which mypy reads as the option of hide_error_codes, inverted or not; ask for show_error_codes"}},
		{"allow_redefinition_new", `{"tool": "mypy", "key": "allow_redefinition"}`,
			files("mypy.ini", "[mypy]\nallow_redefinition_new = True\n"),
			[]string{"error: mypy.ini: sets allow_redefinition_new at line 2, which mypy reads as the option of allow_redefinition, inverted or not; ask for allow_redefinition_new"}},
		{"strict", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("mypy.ini", "[mypy]\nstrict = True\n"),
			[]string{"error: mypy.ini: sets strict at line 2 and not disallow_untyped_defs, and strict turns on flags of mypy's own list, which the plugin does not hold"}},
		{"strict and the key", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("mypy.ini", "[mypy]\nstrict = True\ndisallow_untyped_defs = False\n"),
			[]string{"mypy.ini:3=False"}},
		{"strict itself", `{"tool": "mypy", "key": "strict"}`,
			files("mypy.ini", "[mypy]\nstrict = True\n"),
			[]string{"mypy.ini:2=True"}},
		{"allow_ beside disallow_", `{"tool": "mypy", "key": "allow_untyped_defs"}`,
			files("mypy.ini", "[mypy]\nallow_untyped_defs = True\ndisallow_untyped_defs = False\n"),
			[]string{"error: mypy.ini: sets allow_untyped_defs at line 2 and disallow_untyped_defs at line 3, which mypy reads as one option, taking the later of them; the plugin does not say which"}},
		{"allow_redefinition_new beside allow_redefinition", `{"tool": "mypy", "key": "allow_redefinition_new"}`,
			files("mypy.ini", "[mypy]\nallow_redefinition_new = True\nallow_redefinition = False\n"),
			[]string{"error: mypy.ini: sets allow_redefinition_new at line 2 and allow_redefinition at line 3, which mypy reads as one option, taking the later of them; the plugin does not say which"}},
		{"a key asked in capitals", `{"tool": "mypy", "key": "Allow_Untyped_Defs"}`,
			files("setup.cfg", "[mypy]\ndisallow_untyped_defs = True\n"),
			[]string{"error: setup.cfg: sets disallow_untyped_defs at line 2, which mypy reads as the option of Allow_Untyped_Defs, inverted or not; ask for disallow_untyped_defs"}},
		{"one spelling", `{"tool": "mypy", "key": "warn_unused_ignores"}`,
			files("mypy.ini", "[mypy]\nwarn_unused_ignores = True\n"),
			[]string{"mypy.ini:2=True"}},
		{"a glob in files", `{"tool": "mypy", "key": "files"}`,
			files("mypy.ini", "[mypy]\nfiles = src/*.py\n"),
			[]string{"mypy.ini:2=src/*.py (not literal)"}},
		{"files from the environment", `{"tool": "mypy", "key": "files"}`,
			files("pyproject.toml", "[tool.mypy]\nfiles = [\"$SRC/app\", \"~/x\", \"lib\"]\n"),
			[]string{"pyproject.toml:2=$SRC/app (not literal)", "pyproject.toml:2=~/x (not literal)", "pyproject.toml:2=lib"}},
		{"a glob elsewhere is text", `{"tool": "mypy", "key": "cache_dir"}`,
			files("mypy.ini", "[mypy]\ncache_dir = a*\n"),
			[]string{"mypy.ini:2=a*"}},
	})
}

// A pyright file that sets typeCheckingMode replaces every diagnostic
// rule of the files it extends, so a rule only a base sets is refused, and
// a rule no file sets comes from the mode. Planted breaks:
// pyrightModeRefuse never refusing; diagnosticRule false for report*;
// pyrightModeRefuse looking past the first file that sets the rule;
// pyrightUnset naming the mode for a setting that is no rule.
func TestPyrightTypeCheckingModeReplacesTheBasesRules(t *testing.T) {
	base := "{\"reportMissingImports\": \"none\", \"strictListInference\": true, \"pythonVersion\": \"3.12\"}"
	runCases(t, []lookupCase{
		{"a rule of the base", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\",\n\"typeCheckingMode\": \"strict\"}", "base.json", base),
			[]string{"error: pyrightconfig.json: pyrightconfig.json:2 sets typeCheckingMode, which replaces every diagnostic rule of the files it extends, so pyright does not read reportMissingImports from base.json:1; it takes the rule from the mode, whose rules the plugin does not hold"}},
		{"a boolean rule of the base", `{"tool": "pyright", "key": "strictListInference"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"basic\"}", "base.json", base),
			[]string{"error: pyrightconfig.json: pyrightconfig.json:1 sets typeCheckingMode, which replaces every diagnostic rule..."}},
		{"the mode in the base", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"a.json\"}", "a.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"strict\"}", "base.json", base),
			[]string{"error: pyrightconfig.json: a.json:1 sets typeCheckingMode..."}},
		{"the rule beside the mode", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"strict\",\n\"reportMissingImports\": \"warning\"}", "base.json", base),
			[]string{"pyrightconfig.json:2=warning"}},
		{"the rule above the mode", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"a.json\",\n\"reportMissingImports\": \"warning\"}", "a.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"strict\"}", "base.json", base),
			[]string{"pyrightconfig.json:2=warning"}},
		{"the mode over a base without the rule", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"strict\"}", "base.json", "{\"pythonVersion\": \"3.12\"}"),
			[]string{"no value: pyright reads pyrightconfig.json, which extends base.json, and none of them sets reportMissingImports; pyright then takes it from the rules of typeCheckingMode, standard when no file sets it"}},
		{"no mode", `{"tool": "pyright", "key": "reportMissingImports"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\"}", "base.json", base),
			[]string{"base.json:1=none"}},
		{"not a rule", `{"tool": "pyright", "key": "pythonVersion"}`,
			files("pyrightconfig.json", "{\"extends\": \"base.json\", \"typeCheckingMode\": \"strict\"}", "base.json", base),
			[]string{"base.json:1=3.12"}},
		{"a setting no file sets", `{"tool": "pyright", "key": "pythonVersion"}`,
			files("pyrightconfig.json", "{\"typeCheckingMode\": \"strict\"}"),
			[]string{"no value: pyright reads pyrightconfig.json, and it does not set pythonVersion; pyright then uses its default"}},
		{"a rule no file sets", `{"tool": "pyright", "key": "reportPrivateUsage"}`,
			files("pyrightconfig.json", "{\"typeCheckingMode\": \"strict\"}"),
			[]string{"no value: pyright reads pyrightconfig.json, and it does not set reportPrivateUsage; pyright then takes it from the rules of typeCheckingMode, standard when no file sets it"}},
	})
}

// coverage reads, in a file of its own, the first of [coverage:<s>] and
// [<s>] that exists, whether or not it sets the option; it expands ~ in a
// file option and in [paths]; and it counts DEFAULT's options in a section
// of setup.cfg. Planted breaks: firstTable never breaking; coverage's
// tables in the old order; coverageExpands without ~; holdsOption ignoring
// DEFAULT; notLiteral reading the asked key unlowered.
func TestCoverageTakesTheFirstSectionThatExists(t *testing.T) {
	runCases(t, []lookupCase{
		{"[coverage:run] hides [run]", `{"tool": "coverage", "key": "run.branch"}`,
			files(".coveragerc", "[coverage:run]\nparallel = True\n[run]\nbranch = True\n"),
			[]string{"no value: coverage reads .coveragerc, and it does not set run.branch; coverage then uses its default"}},
		{"[run] after [coverage:run]", `{"tool": "coverage", "key": "run.branch"}`,
			files(".coveragerc", "[run]\nbranch = False\n[coverage:run]\nbranch = True\n"),
			[]string{".coveragerc:4=True"}},
		{"[run] alone", `{"tool": "coverage", "key": "run.branch"}`,
			files(".coveragerc", "[report]\nx = 1\n[run]\nbranch = True\n"),
			[]string{".coveragerc:4=True"}},
		{"TOML", `{"tool": "coverage", "key": "run.branch"}`,
			files(".coveragerc.toml", "[tool.coverage.run]\nparallel = true\n[run]\nbranch = true\n"),
			[]string{"no value: coverage reads .coveragerc.toml, and it does not set run.branch; coverage then uses its default"}},
		{"a file option from the home directory", `{"tool": "coverage", "key": "run.data_file"}`,
			files(".coveragerc", "[run]\ndata_file = ~/cov/.coverage\n"),
			[]string{".coveragerc:2=~/cov/.coverage (not literal)"}},
		{"a file option asked in capitals", `{"tool": "coverage", "key": "run.DATA_FILE"}`,
			files(".coveragerc", "[run]\ndata_file = ~/x\n"),
			[]string{".coveragerc:2=~/x (not literal)"}},
		{"html.directory", `{"tool": "coverage", "key": "html.directory"}`,
			files("pyproject.toml", "[tool.coverage.html]\ndirectory = \"~/h\"\n"),
			[]string{"pyproject.toml:2=~/h (not literal)"}},
		{"paths", `{"tool": "coverage", "key": "paths.source"}`,
			files(".coveragerc", "[paths]\nsource =\n    src/\n    ~/x/src/\n"),
			[]string{".coveragerc:2=\nsrc/\n~/x/src/ (not literal)"}},
		{"a ~ in another option", `{"tool": "coverage", "key": "html.title"}`,
			files(".coveragerc", "[html]\ntitle = ~/x\n"),
			[]string{".coveragerc:2=~/x"}},
		{"DEFAULT counts a section", `{"tool": "coverage", "key": "run.branch"}`,
			files("setup.cfg", "[DEFAULT]\nbranch = True\n[coverage:run]\n"),
			[]string{"setup.cfg:2=True"}},
		{"DEFAULT counts no file without a section", `{"tool": "coverage", "key": "run.branch"}`,
			files("setup.cfg", "[DEFAULT]\nbranch = True\n", "pyproject.toml", "[tool.coverage.run]\nbranch = false\n"),
			[]string{"pyproject.toml:2=false"}},
	})
}

// isort strips a list's items, joins a known_ entry ending in / to the
// file's directory, takes the quotes off comment_prefix and indent, turns
// an indent of digits, ASCII or not, into spaces (or raises at int() of
// ², which isdigit() takes), counts DEFAULT's options in a section,
// and takes an unset key from the profile. Planted breaks: isortComputes
// passing a stripped item; isortJoined true for no entry; comment_prefix
// not unquoted; isortDigits reading ASCII digits alone; it reading
// category Nd alone; holdsOption ignoring DEFAULT; isortUnset never naming
// the profile.
func TestIsortReadsItsValuesAsIsortDoes(t *testing.T) {
	runCases(t, []lookupCase{
		{"a known_ entry ending in /", `{"tool": "isort", "key": "known_first_party"}`,
			files(".isort.cfg", "[settings]\nknown_first_party = app, src/\n"),
			[]string{".isort.cfg:2=app, src/ (not literal)"}},
		{"an absolute known_ entry", `{"tool": "isort", "key": "known_first_party"}`,
			files(".isort.cfg", "[settings]\nknown_first_party = app,/src/\n"),
			[]string{".isort.cfg:2=app,/src/"}},
		{"known_ in TOML", `{"tool": "isort", "key": "known_local"}`,
			files("pyproject.toml", "[tool.isort]\nknown_local = [\"a\", \"lib/\", \" b\"]\n"),
			[]string{"pyproject.toml:2=a", "pyproject.toml:2=lib/ (not literal)", "pyproject.toml:2= b (not literal)"}},
		{"comment_prefix", `{"tool": "isort", "key": "comment_prefix"}`,
			files(".isort.cfg", "[settings]\ncomment_prefix = '  #'\n"),
			[]string{".isort.cfg:2='  #' (not literal)"}},
		{"indent in digits", `{"tool": "isort", "key": "indent"}`,
			files("pyproject.toml", "[tool.isort]\nindent = 4\n"),
			[]string{"pyproject.toml:2=4 (not literal)"}},
		{"indent in other digits", `{"tool": "isort", "key": "indent"}`,
			files(".isort.cfg", "[settings]\nindent = \u0664\n"),
			[]string{".isort.cfg:2=\u0664 (not literal)"}},
		{"indent in a superscript", `{"tool": "isort", "key": "indent"}`,
			files(".isort.cfg", "[settings]\nindent = \u00b2\n"),
			[]string{".isort.cfg:2=\u00b2 (not literal)"}},
		{"indent in hexadecimal", `{"tool": "isort", "key": "indent"}`,
			files("pyproject.toml", "[tool.isort]\nindent = 0x4\n"),
			[]string{"pyproject.toml:2=0x4 (not literal)"}},
		{"indent of a digit and text", `{"tool": "isort", "key": "indent"}`,
			files(".isort.cfg", "[settings]\nindent = 4x\n"),
			[]string{".isort.cfg:2=4x"}},
		{"indent as tab", `{"tool": "isort", "key": "indent"}`,
			files(".isort.cfg", "[settings]\nindent = Tab\n"),
			[]string{".isort.cfg:2=Tab (not literal)"}},
		{"indent as written", `{"tool": "isort", "key": "indent"}`,
			files("pyproject.toml", "[tool.isort]\nindent = \"  \"\n"),
			[]string{"pyproject.toml:2=  "}},
		{"DEFAULT counts a section", `{"tool": "isort", "key": "line_length"}`,
			files("setup.cfg", "[DEFAULT]\nline_length = 99\n[isort]\n", "tox.ini", "[isort]\nline_length = 1\n"),
			[]string{"setup.cfg:2=99"}},
		{"an empty DEFAULT counts no section", `{"tool": "isort", "key": "line_length"}`,
			files("setup.cfg", "[DEFAULT]\n[isort]\n", "tox.ini", "[isort]\nline_length = 1\n"),
			[]string{"tox.ini:2=1"}},
		{"the profile supplies it", `{"tool": "isort", "key": "line_length"}`,
			files(".isort.cfg", "[settings]\nprofile = black\n"),
			[]string{"no value: isort reads .isort.cfg, and it does not set line_length; isort then takes it from the profile \"black\", or uses its default when that profile does not set it"}},
		{"no profile", `{"tool": "isort", "key": "line_length"}`,
			files(".isort.cfg", "[settings]\nforce_single_line = True\n"),
			[]string{"no value: isort reads .isort.cfg, and it does not set line_length; isort then uses its default"}},
	})
}

// ruff gives a pyproject.toml's options the target-version its
// requires-python implies before it reads a file it extends, so a
// target-version a later file sets is refused. Planted breaks:
// ruffTargetRefuse never refusing; requiresPython reading
// requires-python alone.
func TestRuffTakesTargetVersionFromRequiresPython(t *testing.T) {
	runCases(t, []lookupCase{
		{"a base's target-version", `{"tool": "ruff", "key": "target-version"}`,
			files("pyproject.toml", "[project]\nrequires-python = \">=3.12\"\n[tool.ruff]\nextend = \"base.toml\"\n", "base.toml", "target-version = \"py38\"\n"),
			[]string{"error: pyproject.toml: pyproject.toml:2 sets requires-python in [project], from which ruff takes target-version for a file that sets none, before it reads any file that one extends, by a minimum the plugin does not compute"}},
		{"through a base", `{"tool": "ruff", "key": "target-version"}`,
			files("ruff.toml", "extend = \"a/pyproject.toml\"\n", "a/pyproject.toml", "[project]\nrequires_python = \">=3.11\"\n[tool.ruff]\nextend = \"../base.toml\"\n", "base.toml", "target-version = \"py38\"\n"),
			[]string{"error: ruff.toml: a/pyproject.toml:2 sets requires-python..."}},
		{"the file's own", `{"tool": "ruff", "key": "target-version"}`,
			files("pyproject.toml", "[project]\nrequires-python = \">=3.12\"\n[tool.ruff]\ntarget-version = \"py39\"\n"),
			[]string{"pyproject.toml:4=py39"}},
		{"set before it", `{"tool": "ruff", "key": "target-version"}`,
			files("ruff.toml", "extend = \"pyproject.toml\"\ntarget-version = \"py310\"\n", "pyproject.toml", "[project]\nrequires-python = \">=3.12\"\n[tool.ruff]\n"),
			[]string{"ruff.toml:2=py310"}},
		{"no requires-python", `{"tool": "ruff", "key": "target-version"}`,
			files("pyproject.toml", "[project]\nname = \"a\"\n[tool.ruff]\nextend = \"base.toml\"\n", "base.toml", "target-version = \"py38\"\n"),
			[]string{"base.toml:1=py38"}},
		{"another key", `{"tool": "ruff", "key": "line-length"}`,
			files("pyproject.toml", "[project]\nrequires-python = \">=3.12\"\n[tool.ruff]\nextend = \"base.toml\"\n", "base.toml", "line-length = 80\n"),
			[]string{"base.toml:1=80"}},
	})
}

// Every tool that reads TOML through Python calls str() on a float it
// takes as text, which writes 3.10 as 3.1 and 1e3 as 1000.0, so every TOML
// float is not literal. Planted break: the float mark never set.
func TestATOMLFloatIsNotLiteral(t *testing.T) {
	runCases(t, []lookupCase{
		{"pytest's minversion", `{"tool": "pytest", "key": "minversion"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\nminversion = 6.10\n"),
			[]string{"pyproject.toml:2=6.10 (not literal)"}},
		{"an exponent", `{"tool": "pytest", "key": "timeout"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\ntimeout = 1e2\n"),
			[]string{"pyproject.toml:2=1e2 (not literal)"}},
		{"an integer", `{"tool": "isort", "key": "line_length"}`,
			files("pyproject.toml", "[tool.isort]\nline_length = 100\n"),
			[]string{"pyproject.toml:2=100"}},
		{"in a list", `{"tool": "pytest", "key": "x"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\nx = [1.0, 2]\n"),
			[]string{"pyproject.toml:2=1.0 (not literal)", "pyproject.toml:2=2"}},
	})
}

// mypy reads each per-module section after [mypy]'s updates are applied,
// and a strict there sets its global flags, so every key but strict is
// refused while a [mypy-*] section or a table of [[tool.mypy.overrides]]
// sets strict, whether or not [mypy] sets the key, also when the section
// takes strict from DEFAULT. Planted breaks: mypyModuleStrict never
// refusing; it refusing strict too; the INI sections not read; the TOML
// overrides not read; a module's strict read without DEFAULT.
func TestMypyRefusesWhileAModuleSetsStrict(t *testing.T) {
	refused := "sets strict at line %d in a per-module section, which mypy applies to its global flags after [mypy], over what [mypy] sets; the plugin does not hold strict's list of flags"
	runCases(t, []lookupCase{
		{"a [mypy-*] section", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("mypy.ini", "[mypy]\ndisallow_untyped_defs = False\n[mypy-foo]\nstrict = True\n"),
			[]string{"error: mypy.ini: " + fmt.Sprintf(refused, 4)}},
		{"[[tool.mypy.overrides]]", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = false\n[[tool.mypy.overrides]]\nmodule = \"a\"\n[[tool.mypy.overrides]]\nmodule = \"foo\"\nstrict = true\n"),
			[]string{"error: pyproject.toml: " + fmt.Sprintf(refused, 7)}},
		{"the key unset", `{"tool": "mypy", "key": "warn_return_any"}`,
			files("setup.cfg", "[mypy]\n[mypy-foo.*]\nstrict = True\n"),
			[]string{"error: setup.cfg: " + fmt.Sprintf(refused, 3)}},
		{"strict from DEFAULT", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("mypy.ini", "[DEFAULT]\nstrict = True\n[mypy]\ndisallow_untyped_defs = False\n[mypy-foo]\n"),
			[]string{"error: mypy.ini: " + fmt.Sprintf(refused, 2)}},
		{"strict itself", `{"tool": "mypy", "key": "strict"}`,
			files("mypy.ini", "[mypy]\nstrict = False\n[mypy-foo]\nstrict = True\n"),
			[]string{"mypy.ini:2=False"}},
		{"a module without strict", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = false\n[[tool.mypy.overrides]]\nmodule = \"foo\"\ndisallow_untyped_defs = true\n"),
			[]string{"pyproject.toml:2=false"}},
	})
}

// mypy drops a pyproject.toml whose tool.mypy.overrides is not an array,
// holds a table with no module or one whose module is not a string or a
// list of strings, or gives one module a key twice with values that differ
// (destructure_overrides), and reads the next file, so such a file is
// refused; two tables setting one key for one module are refused whatever
// the values. Planted breaks: mypyOverridesCheck passing a table; it
// passing a table with no module; mypyOverrideModules taking any scalar
// as a string; it taking any item as a string; mypyOverrideConflict never
// refusing; it refusing a module a table names twice; the message
// giving the later table's line for both.
func TestMypyRefusesOverridesItDrops(t *testing.T) {
	runCases(t, []lookupCase{
		{"a single [tool.mypy.overrides]", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[tool.mypy.overrides]\nmodule = \"foo\"\ndisallow_untyped_defs = false\n"),
			[]string{"error: pyproject.toml:3: mypy drops a file whose tool.mypy.overrides is not an array, written [[tool.mypy.overrides]], and reads the next file it looks for"}},
		{"a table with no module", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = \"a\"\n[[tool.mypy.overrides]]\ndisallow_untyped_defs = false\n"),
			[]string{"error: pyproject.toml:5: mypy drops a file with a [[tool.mypy.overrides]] table that names no module, and reads the next file it looks for"}},
		{"a module of a number", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = 1\n"),
			[]string{"error: pyproject.toml:4: mypy drops a file with a [[tool.mypy.overrides]] module that is not a string or a list of strings, and reads the next file it looks for"}},
		{"a module of a table", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = {a = 1}\n"),
			[]string{"error: pyproject.toml:4: mypy drops a file with a [[tool.mypy.overrides]] module that is not a string or a list of strings, and reads the next file it looks for"}},
		{"a module item of a number", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = [\"a\", 1]\n"),
			[]string{"error: pyproject.toml:4: the plugin refuses a [[tool.mypy.overrides]] module list with an item that is not a string, which mypy reads as the string str() writes"}},
		{"one module's key in two tables", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = \"foo\"\nignore_missing_imports = true\n[[tool.mypy.overrides]]\nmodule = [\"bar\", \"foo\"]\nignore_missing_imports = false\n"),
			[]string{`error: pyproject.toml:8: tables 1 and 2 of tool.mypy.overrides name module "foo" and set ignore_missing_imports, at lines 5 and 8; mypy drops the file when the values differ, and the plugin does not compare them`}},
		{"one module's key in two tables of one line", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\noverrides = [{module = \"foo\", strict_optional = true}, {module = \"foo\", strict_optional = false}]\n"),
			[]string{`error: pyproject.toml:3: tables 1 and 2 of tool.mypy.overrides name module "foo" and set strict_optional, at lines 3 and 3; mypy drops the file when the values differ, and the plugin does not compare them`}},
		{"one table naming a module twice", `{"tool": "mypy", "key": "disallow_untyped_defs"}`,
			files("pyproject.toml", "[tool.mypy]\ndisallow_untyped_defs = true\n[[tool.mypy.overrides]]\nmodule = [\"foo\", \"foo\"]\nignore_missing_imports = true\n[[tool.mypy.overrides]]\nmodule = \"bar\"\nignore_missing_imports = true\n"),
			[]string{"pyproject.toml:2=true"}},
	})
}

// A TOML boolean, date or time that a tool reads through str() is True or
// 1979-05-27 07:32:00+00:00 to it, so it is not literal: for pylint every
// one, for pytest one of [tool.pytest.ini_options] that is no list item,
// and for isort every one but a boolean of a bool setting. Planted breaks:
// tomlKindOf missing a date; restated ignoring stringifies;
// pytestStringifies true for [tool.pytest]; isortStringifies ignoring
// isortBools; it passing an item; tomlKindOf missing a local time.
func TestATOMLBooleanOrDateIsNotLiteralWhereAToolTakesStrOfIt(t *testing.T) {
	runCases(t, []lookupCase{
		{"pylint's boolean", `{"tool": "pylint", "key": "persistent"}`,
			files("pyproject.toml", "[tool.pylint.main]\npersistent = true\n"),
			[]string{"pyproject.toml:2=true (not literal)"}},
		{"pylint's local time", `{"tool": "pylint", "key": "x"}`,
			files("pyproject.toml", "[tool.pylint]\nx = 07:32:00\n"),
			[]string{"pyproject.toml:2=07:32:00 (not literal)"}},
		{"pylint's date", `{"tool": "pylint", "key": "x"}`,
			files("pyproject.toml", "[tool.pylint]\nx = [1979-05-27T07:32:00Z]\n"),
			[]string{"pyproject.toml:2=1979-05-27T07:32:00Z (not literal)"}},
		{"pytest's ini_options", `{"tool": "pytest", "key": "xfail_strict"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\nxfail_strict = true\n"),
			[]string{"pyproject.toml:2=true (not literal)"}},
		{"an item of ini_options", `{"tool": "pytest", "key": "x"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\nx = [true]\n"),
			[]string{"pyproject.toml:2=true"}},
		{"pytest's own table", `{"tool": "pytest", "key": "xfail_strict"}`,
			files("pyproject.toml", "[tool.pytest]\nxfail_strict = true\n"),
			[]string{"pyproject.toml:2=true"}},
		{"isort's bool setting", `{"tool": "isort", "key": "force_single_line"}`,
			files("pyproject.toml", "[tool.isort]\nforce_single_line = true\n"),
			[]string{"pyproject.toml:2=true"}},
		{"isort's other setting", `{"tool": "isort", "key": "default_section"}`,
			files("pyproject.toml", "[tool.isort]\ndefault_section = false\n"),
			[]string{"pyproject.toml:2=false (not literal)"}},
		{"an item of isort's", `{"tool": "isort", "key": "line_ending"}`,
			files("pyproject.toml", "[tool.isort]\nline_ending = [true]\n"),
			[]string{"pyproject.toml:2=true (not literal)"}},
		{"another tool", `{"tool": "ruff", "key": "preview"}`,
			files("ruff.toml", "preview = true\n"),
			[]string{"ruff.toml:1=true"}},
	})
}

// The objects and arrays of a pyrightconfig.json nest maxJSONDepth deep
// at most, each object member and array element one level below its
// container. Planted breaks: the depth check never refusing; it refusing
// at maxJSONDepth; an object's or an array's element at its own depth.
func TestJSONNestsAtMostMaxJSONDepth(t *testing.T) {
	// n containers, the outer one the object pyright requires, around 1
	nest := func(open, close string, n int) string {
		return `{"a":` + strings.Repeat(open, n-1) + "1" + strings.Repeat(close, n-1) + "}"
	}
	refused := fmt.Sprintf("nest more than %d deep", maxJSONDepth)
	for _, c := range []struct {
		name        string
		open, close string
	}{{"arrays", "[", "]"}, {"objects", `{"a":`, "}"}} {
		if _, err := parseJSONC([]byte(nest(c.open, c.close, maxJSONDepth))); err != nil {
			t.Errorf("%s %d deep: %v", c.name, maxJSONDepth, err)
		}
		_, err := parseJSONC([]byte(nest(c.open, c.close, maxJSONDepth+1)))
		if err == nil || !strings.Contains(err.Error(), refused) {
			t.Errorf("%s %d deep: got %v, want %q", c.name, maxJSONDepth+1, err, refused)
		}
	}
}

// A tool that reads TOML through Python and takes an integer as text gets
// str() of its value, so an integer written other than in plain decimal is
// not literal. Planted break: tomlRestated passing every integer.
func TestATOMLIntegerNotInDecimalIsNotLiteral(t *testing.T) {
	runCases(t, []lookupCase{
		{"underscores", `{"tool": "pylint", "key": "max-line-length"}`,
			files("pyproject.toml", "[tool.pylint.format]\nmax-line-length = 1_00\n"),
			[]string{"pyproject.toml:2=1_00 (not literal)"}},
		{"hexadecimal", `{"tool": "pytest", "key": "timeout"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\ntimeout = 0x64\n"),
			[]string{"pyproject.toml:2=0x64 (not literal)"}},
		{"a sign", `{"tool": "pytest", "key": "timeout"}`,
			files("pyproject.toml", "[tool.pytest.ini_options]\ntimeout = +100\n"),
			[]string{"pyproject.toml:2=+100 (not literal)"}},
		{"plain decimal", `{"tool": "pylint", "key": "max-line-length"}`,
			files("pyproject.toml", "[tool.pylint.format]\nmax-line-length = -100\n"),
			[]string{"pyproject.toml:2=-100"}},
	})
}
