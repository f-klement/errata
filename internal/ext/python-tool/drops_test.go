package pythontool

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// isort drops a file one of whose values its conversion raises at, and
// reads the next one (_find_config), and fails on a setting it does not
// know or a value Config refuses; such a file is refused, whichever key is
// asked for. Each case beside it shows the value isort takes. Probed with
// isort 9.0.2 --show-config. Planted breaks: isortCheck never refusing;
// the DEFAULT section left out; isortKindOf knowing every key; the %
// check passing every value; isortTakes passing a float at an int
// setting; isortIntText taking 6_0; isortBoolText passing any text;
// isortWrapText taking GRID; it taking 12; a list item not a string
// passed; a dict setting's text passed; formatting_function taken;
// isortSettings passing an unknown profile; it passing any py_version;
// isortWrapLength never refusing; it ignoring the profile's line_length;
// isortChoices taking any sort_order, and a formatter; isortWrapText
// taking -1; isortLineLength taking the larger of two line_lengths.
func TestIsortRefusesAFileItDropsOrFailsOn(t *testing.T) {
	ask := `{"tool": "isort", "key": "line_length"}`
	drops := func(file string, line, key string) string {
		return "error: " + file + ":" + line + ": isort drops the file, and reads the next one it looks for, for the value of " + key + ", which it does not convert to the setting's type"
	}
	toml := func(body string) []string {
		return []string{"pyproject.toml", "[tool.isort]\nline_length = 50\n" + body}
	}
	ini := func(body string) []string { return []string{".isort.cfg", "[settings]\nline_length = 50\n" + body} }
	taken := []string{"pyproject.toml:2=50"}
	takenINI := []string{".isort.cfg:2=50"}
	runCases(t, []lookupCase{
		{"a date at a bool setting", ask, files(toml("force_single_line = 1979-05-27\n")...), []string{drops("pyproject.toml", "3", "force_single_line")}},
		{"a list at a bool setting", ask, files(toml("force_single_line = [true]\n")...), []string{drops("pyproject.toml", "3", "force_single_line")}},
		{"text at a bool setting", ask, files(ini("force_single_line = maybe\n")...), []string{drops(".isort.cfg", "3", "force_single_line")}},
		{"a bool setting's 1 and Yes", ask, files(toml("force_single_line = 1\natomic = \"Yes\"\n")...), taken},
		{"a float at an int setting", ask, files(toml("wrap_length = 40.5\n")...), []string{drops("pyproject.toml", "3", "wrap_length")}},
		{"text at an int setting", ask, files(ini("lines_after_imports = 6_0\n")...), []string{drops(".isort.cfg", "3", "lines_after_imports")}},
		{"an int setting's -1", ask, files(ini("lines_after_imports = -1\n")...), takenINI},
		{"GRID by its name", ask, files(ini("multi_line_output = GRID\n")...), []string{drops(".isort.cfg", "3", "multi_line_output")}},
		{"a wrap mode past the last", ask, files(toml("multi_line_output = 12\n")...), []string{drops("pyproject.toml", "3", "multi_line_output")}},
		{"wrap modes isort takes", ask, files(toml("multi_line_output = 11\n")...), taken},
		{"a wrap mode's name", ask, files(ini("multi_line_output = VERTICAL\n")...), takenINI},
		{"a list item not a string", ask, files(toml("skip = [\"a\", 1]\n")...), []string{drops("pyproject.toml", "3", "skip")}},
		{"a known_ item not a string", ask, files(toml("known_x = [true]\n")...), []string{drops("pyproject.toml", "3", "known_x")}},
		{"lists of strings", ask, files(toml("skip = [\"a\"]\nknown_x = \"b\"\nimport_heading_x = 1\n")...), taken},
		{"text at a dict setting", ask, files(ini("import_headings = x\n")...), []string{drops(".isort.cfg", "3", "import_headings")}},
		{"a table at a dict setting", ask, files(toml("import_headings = {stdlib = \"S\"}\n")...), taken},
		{"formatting_function", ask, files(toml("formatting_function = \"x\"\n")...), []string{drops("pyproject.toml", "3", "formatting_function")}},
		{"a setting isort does not know", ask, files(toml("bogus = 1\n")...),
			[]string{"error: pyproject.toml:3: isort fails on a setting it does not know, here bogus"}},
		{"a % configparser refuses", ask, files("setup.cfg", "[isort]\nline_length = 50\nindent = 4%\n"),
			[]string{"error: setup.cfg:3: isort drops the file, and reads the next one it looks for, for the % in indent, which configparser's interpolation refuses unless written %%"}},
		{"%% written", ask, files(ini("indent = 4%%\n")...), takenINI},
		{"a bad value in DEFAULT", ask, files("tox.ini", "[DEFAULT]\natomic = maybe\n[isort]\nline_length = 50\n"),
			[]string{drops("tox.ini", "2", "atomic")}},
		{"a profile isort does not have", ask, files(toml("profile = \"nope\"\n")...),
			[]string{`error: pyproject.toml:3: isort fails on profile "nope", which it does not have without a plugin the plugin cannot see`}},
		{"a py_version isort does not have", ask, files(toml("py_version = 29\n")...),
			[]string{`error: pyproject.toml:3: isort fails on py_version "29", which it does not have without a plugin the plugin cannot see`}},
		{"a sort_order isort does not have", ask, files(toml("sort_order = \"bogus\"\n")...),
			[]string{`error: pyproject.toml:3: isort fails on sort_order "bogus", which it does not have without a plugin the plugin cannot see`}},
		{"any formatter", ask, files(toml("formatter = \"x\"\n")...),
			[]string{`error: pyproject.toml:3: isort fails on formatter "x", which it does not have without a plugin the plugin cannot see`}},
		{"a wrap mode below the first", ask, files(ini("multi_line_output = -1\n")...), []string{drops(".isort.cfg", "3", "multi_line_output")}},
		{"choices isort has", ask, files(toml("py_version = 311\nsort_order = \"native\"\nprofile = \"google\"\n")...), taken},
		{"a wrap_length above the default", `{"tool": "isort", "key": "wrap_length"}`, files("pyproject.toml", "[tool.isort]\nwrap_length = 85\n"),
			[]string{"error: pyproject.toml:2: isort fails on a wrap_length above line_length, 79 here"}},
		{"a wrap_length above the file's", ask, files(ini("wrap_length = 51\n")...),
			[]string{"error: .isort.cfg:3: isort fails on a wrap_length above line_length, 50 here"}},
		{"a wrap_length under the profile's", `{"tool": "isort", "key": "wrap_length"}`, files("pyproject.toml", "[tool.isort]\nprofile = \"black\"\nwrap_length = 85\n"),
			[]string{"pyproject.toml:3=85"}},
		{"a wrap_length above the smaller of two line_lengths", ask, files(".isort.cfg", "[settings]\nline_length = 40\n[isort]\nline_length = 60\nwrap_length = 50\n"),
			[]string{"error: .isort.cfg:5: isort fails on a wrap_length above line_length, 40 here"}},
		{"a dropped file is refused, not passed over", ask, files(".isort.cfg", "[isort]\natomic = maybe\n", "pyproject.toml", "[tool.isort]\nline_length = 50\n"),
			[]string{drops(".isort.cfg", "2", "atomic")}},
	})
}

// mypy fails on a value of [tool.mypy] or of an overrides table at which
// parse_section's conversion raises a TypeError (mypy 2.4.1, probed: a
// list at python_version, an integer at cache_dir, a float at
// num_workers, an integer item of exclude, a list or a date at an int
// option), so the file is refused; a value mypy only ignores with an error
// stays, as do the converters' own types. Planted breaks: mypyCheck never
// calling mypyValuesCheck; the overrides' tables left out; mypyTakes
// passing a date; it passing a list at any key; it passing any item; it
// passing any value of a path option; it passing a float at num_workers;
// mypyListKeys without deprecated_calls_exclude; mypyTakesScalar passing a
// scalar there, or at cache_map; it refusing text at num_workers.
func TestMypyRefusesAValueItFailsOn(t *testing.T) {
	ask := `{"tool": "mypy", "key": "strict"}`
	fails := func(line, key string) string {
		return "error: pyproject.toml:" + line + ": mypy fails on the value of " + key + ", or the plugin refuses it as one mypy may fail on: a date, a table, a list where the option takes none, a list item that is not a string, or a value other than a string at a path option"
	}
	toml := func(body string) []wire.File { return files("pyproject.toml", "[tool.mypy]\nstrict = true\n"+body) }
	runCases(t, []lookupCase{
		{"a date at an int option", ask, toml("many_errors_threshold = 1979-05-27\n"), []string{fails("3", "many_errors_threshold")}},
		{"a list at python_version", ask, toml("python_version = [\"3.12\"]\n"), []string{fails("3", "python_version")}},
		{"an integer at a path option", ask, toml("cache_dir = 5\n"), []string{fails("3", "cache_dir")}},
		{"a float at num_workers", ask, toml("num_workers = 1.5\n"), []string{fails("3", "num_workers")}},
		{"an integer at exclude", ask, toml("exclude = 5\n"), []string{fails("3", "exclude")}},
		{"an integer item of exclude", ask, toml("exclude = [\"a\", 1]\n"), []string{fails("3", "exclude")}},
		{"a list in an overrides table", ask, toml("[[tool.mypy.overrides]]\nmodule = \"a\"\nmany_errors_threshold = [1]\n"), []string{fails("5", "many_errors_threshold")}},
		{"a table", ask, toml("x = {a = 1}\n"), []string{fails("3", "x")}},
		{"an integer at deprecated_calls_exclude", ask, toml("deprecated_calls_exclude = 5\n"), []string{fails("3", "deprecated_calls_exclude")}},
		{"text at deprecated_calls_exclude", ask, toml("deprecated_calls_exclude = \"a.b\"\n"), []string{fails("3", "deprecated_calls_exclude")}},
		{"cache_map", ask, toml("cache_map = 5\n"), []string{fails("3", "cache_map")}},
		{"report_dirs", ask, toml("report_dirs = true\n"), []string{fails("3", "report_dirs")}},
		{"per_module_options", ask, toml("per_module_options = 1\n"), []string{fails("3", "per_module_options")}},
		{"deprecated_calls_exclude's list, num_workers' auto", ask, toml("deprecated_calls_exclude = [\"a.b\"]\nnum_workers = \"auto\"\n"), []string{"pyproject.toml:2=true"}},
		{"the converters' own types", ask, toml("python_version = 3.12\nnum_workers = 2\ncache_dir = \"c\"\nexclude = [\"a\"]\nplugins = [\"p\"]\nwarn_unused_ignores = \"maybe\"\n[[tool.mypy.overrides]]\nmodule = [\"a\"]\n"), []string{"pyproject.toml:2=true"}},
	})
}

// pylint drops an INI file whose interpolation configparser refuses, in a
// section it reads or in DEFAULT beside one, and uses none of its
// settings (config-parse-error), so such a file is refused. Probed with
// pylint 4.1.4: C0301 at max-line-length 20 is not reported with a bad %
// in the file. Planted breaks: pylintCheck never refusing; DEFAULT left
// out; badPercent passing a lone %.
func TestPylintRefusesAFileItDropsForAPercent(t *testing.T) {
	ask := `{"tool": "pylint", "key": "max-line-length"}`
	drops := func(file, line, key string) string {
		return "error: " + file + ":" + line + ": pylint drops the file, and uses none of its settings, for the % in " + key + ", which configparser's interpolation refuses unless written %%"
	}
	runCases(t, []lookupCase{
		{"an rc file", ask, files("pylintrc", "[FORMAT]\nmax-line-length = 20\n[MAIN]\ninit-hook = print(1)%\n"), []string{drops("pylintrc", "4", "init-hook")}},
		{"a reference", ask, files(".pylintrc", "[FORMAT]\nmax-line-length = 20\nx = %(nope)s\n"), []string{drops(".pylintrc", "3", "x")}},
		{"setup.cfg's DEFAULT", ask, files("setup.cfg", "[DEFAULT]\nx = 5%\n[pylint.format]\nmax-line-length = 20\n"), []string{drops("setup.cfg", "2", "x")}},
		{"a section pylint does not read", ask, files("tox.ini", "[tox]\nx = 5%\n[pylint.format]\nmax-line-length = 20\n"), []string{"tox.ini:4=20"}},
		{"%% written", ask, files("pylintrc", "[FORMAT]\nmax-line-length = 20\nx = 5%%\n"), []string{"pylintrc:2=20"}},
	})
}

// mypy ignores, with an error, a value its conversion of the option
// rejects, and runs with the option's default, or with 3.10 for a
// python_version below it; so the asked key's value is refused, and the
// file's other keys stay (mypy 2.4.1, probed: python_version "3.9",
// strict "maybe", strict = 2 in mypy.ini, follow_imports = Skip). An int
// written with a leading zero or as -0 is refused too, since int() drops
// what the file writes. A key mypy does not know is answered as written.
// Planted breaks: mypyValueRefuse never refusing; each of mypyTakers
// passing what its conversion rejects; mypyKindOf taking an inverse of a
// non-boolean for a boolean; mypyInverse without no_; mypyIntText taking
// a leading zero, or -0.
func TestMypyRefusesAValueItIgnores(t *testing.T) {
	ask := func(key string) string { return `{"tool": "mypy", "key": "` + key + `"}` }
	toml := func(body string) []wire.File { return files("pyproject.toml", "[tool.mypy]\n"+body) }
	ini := func(body string) []wire.File { return files("mypy.ini", "[mypy]\n"+body) }
	ignores := func(file, key string) string {
		return "error: " + file + ": line 2: mypy does not take this value of " + key + ", which its conversion of the option rejects: it prints an error and runs with the option's default, or with 3.10 for a python_version below it"
	}
	cases := []lookupCase{
		{"a version below 3.10", ask("python_version"), toml("python_version = \"3.9\"\n"), []string{ignores("pyproject.toml", "python_version")}},
		{"3.10 as a float", ask("python_version"), toml("python_version = 3.10\n"), []string{ignores("pyproject.toml", "python_version")}},
		{"a leading zero", ask("python_version"), ini("python_version = 3.010\n"), []string{ignores("mypy.ini", "python_version")}},
		{"2.7", ask("python_version"), ini("python_version = 2.7\n"), []string{ignores("mypy.ini", "python_version")}},
		{"a version", ask("python_version"), toml("python_version = \"3.12\"\n"), []string{"pyproject.toml:2=3.12"}},
		{"any float", ask("python_version"), toml("python_version = 3.13\n"), []string{ignores("pyproject.toml", "python_version")}},
		{"text at a boolean", ask("strict"), toml("strict = \"maybe\"\n"), []string{ignores("pyproject.toml", "strict")}},
		{"2 at a boolean", ask("strict"), ini("strict = 2\n"), []string{ignores("mypy.ini", "strict")}},
		{"a TOML 2 at a boolean", ask("warn_unreachable"), toml("warn_unreachable = 2\n"), []string{ignores("pyproject.toml", "warn_unreachable")}},
		{"a boolean's forms", ask("strict"), toml("strict = \"Yes\"\nwarn_unreachable = 0\n"), []string{"pyproject.toml:2=Yes"}},
		{"a TOML 1 at a boolean", ask("warn_unreachable"), toml("warn_unreachable = 1\n"), []string{"pyproject.toml:2=1"}},
		{"an inverse's text", ask("no_implicit_optional"), ini("no_implicit_optional = maybe\n"), []string{ignores("mypy.ini", "no_implicit_optional")}},
		{"an inverse", ask("no_implicit_optional"), ini("no_implicit_optional = True\n"), []string{"mypy.ini:2=True"}},
		{"an inverse of an option that is no boolean", ask("no_files"), ini("no_files = true\n"), []string{ignores("mypy.ini", "no_files")}},
		{"a choice mypy does not have", ask("follow_imports"), ini("follow_imports = Skip\n"), []string{ignores("mypy.ini", "follow_imports")}},
		{"a choice", ask("follow_imports"), toml("follow_imports = \"skip\"\n"), []string{"pyproject.toml:2=skip"}},
		{"a junit_format mypy does not have", ask("junit_format"), toml("junit_format = \"per-file\"\n"), []string{ignores("pyproject.toml", "junit_format")}},
		{"a junit_format", ask("junit_format"), ini("junit_format = per_file\n"), []string{"mypy.ini:2=per_file"}},
		{"text at an int", ask("many_errors_threshold"), toml("many_errors_threshold = \"x\"\n"), []string{ignores("pyproject.toml", "many_errors_threshold")}},
		{"a float at an int", ask("verbosity"), toml("verbosity = 1.5\n"), []string{ignores("pyproject.toml", "verbosity")}},
		{"an int", ask("verbosity"), ini("verbosity = 2\n"), []string{"mypy.ini:2=2"}},
		{"a leading zero at an int", ask("verbosity"), ini("verbosity = 007\n"), []string{ignores("mypy.ini", "verbosity")}},
		{"-0 at an int", ask("many_errors_threshold"), ini("many_errors_threshold = -0\n"), []string{ignores("mypy.ini", "many_errors_threshold")}},
		{"a negative int", ask("many_errors_threshold"), ini("many_errors_threshold = -1\n"), []string{"mypy.ini:2=-1"}},
		{"a leading zero at num_workers", ask("num_workers"), ini("num_workers = 02\n"), []string{ignores("mypy.ini", "num_workers")}},
		{"text at num_workers", ask("num_workers"), ini("num_workers = x\n"), []string{ignores("mypy.ini", "num_workers")}},
		{"auto at num_workers", ask("num_workers"), ini("num_workers = auto\n"), []string{"mypy.ini:2=auto"}},
		{"an integer at a list", ask("plugins"), toml("plugins = 5\n"), []string{ignores("pyproject.toml", "plugins")}},
		{"text at a list", ask("plugins"), toml("plugins = \"p\"\n"), []string{"pyproject.toml:2=p"}},
		{"a path at untyped_calls_exclude", ask("untyped_calls_exclude"), toml("untyped_calls_exclude = [\"a/b\"]\n"), []string{ignores("pyproject.toml", "untyped_calls_exclude")}},
		{"a * at untyped_calls_exclude", ask("untyped_calls_exclude"), ini("untyped_calls_exclude = a.*\n"), []string{ignores("mypy.ini", "untyped_calls_exclude")}},
		{"an integer at untyped_calls_exclude", ask("untyped_calls_exclude"), toml("untyped_calls_exclude = 5\n"), []string{ignores("pyproject.toml", "untyped_calls_exclude")}},
		{"packages at untyped_calls_exclude", ask("untyped_calls_exclude"), toml("untyped_calls_exclude = [\"a.b\"]\n"), []string{"pyproject.toml:2=a.b"}},
		{"a boolean at a text option", ask("custom_typing_module"), toml("custom_typing_module = true\n"), []string{ignores("pyproject.toml", "custom_typing_module")}},
		{"text at deprecated_calls_exclude", ask("deprecated_calls_exclude"), ini("deprecated_calls_exclude = a.b\n"), []string{ignores("mypy.ini", "deprecated_calls_exclude")}},
		{"cache_map", ask("cache_map"), ini("cache_map = a\n"), []string{ignores("mypy.ini", "cache_map")}},
		{"a key mypy does not know", ask("bogus"), ini("bogus = 1\n"), []string{"mypy.ini:2=1"}},
	}
	runCases(t, cases)
}

// pyright ignores, with a logged error, a value initializeFromJson does
// not take at its key (configOptions.ts), and keeps the default or a
// base's value; so the asked key's value is refused (pyright 1.1.414,
// probed: typeCheckingMode "Strict", pythonVersion 3.12 as a number). A
// key pyright does not know is answered as written. An absolute path is
// one pyright ignores in include, exclude and strict, and takes in ignore
// and extraPaths. Planted breaks: pyrightValueRefuse never refusing; it
// reading only the first file of the chain; each taker passing what
// pyright rejects; a JSON string or null read without its kind; ignore
// given pyrightRelativePaths.
func TestPyrightRefusesAValueItIgnores(t *testing.T) {
	ask := func(key string) string { return `{"tool": "pyright", "key": "` + key + `"}` }
	json := func(body string) []wire.File { return files("pyrightconfig.json", "{\n"+body+"\n}") }
	ignores := func(file, key string) string {
		return "error: pyrightconfig.json: " + file + ":2: pyright ignores this value of " + key + ", which is not of a type or a choice it takes there, and keeps its default or a base's value"
	}
	cases := []lookupCase{
		{"a mode pyright does not have", ask("typeCheckingMode"), json(`"typeCheckingMode": "Strict"`), []string{ignores("pyrightconfig.json", "typeCheckingMode")}},
		{"a mode", ask("typeCheckingMode"), json(`"typeCheckingMode": "strict"`), []string{"pyrightconfig.json:2=strict"}},
		{"a version as a number", ask("pythonVersion"), json(`"pythonVersion": 3.12`), []string{ignores("pyrightconfig.json", "pythonVersion")}},
		{"a version parseInt reads otherwise", ask("pythonVersion"), json(`"pythonVersion": "3.12x"`), []string{ignores("pyrightconfig.json", "pythonVersion")}},
		{"a version as a TOML float", ask("pythonVersion"), files("pyproject.toml", "[tool.pyright]\npythonVersion = 3.12\n"),
			[]string{"error: pyproject.toml: pyproject.toml:2: pyright ignores this value of pythonVersion, which is not of a type or a choice it takes there, and keeps its default or a base's value"}},
		{"a version", ask("pythonVersion"), json(`"pythonVersion": "3.12"`), []string{"pyrightconfig.json:2=3.12"}},
		{"a level pyright does not have", ask("reportMissingImports"), json(`"reportMissingImports": "warn"`), []string{ignores("pyrightconfig.json", "reportMissingImports")}},
		{"a number at a rule", ask("reportMissingImports"), json(`"reportMissingImports": 1`), []string{ignores("pyrightconfig.json", "reportMissingImports")}},
		{"a level", ask("reportMissingImports"), json(`"reportMissingImports": "warning"`), []string{"pyrightconfig.json:2=warning"}},
		{"a boolean at a rule", ask("reportMissingImports"), json(`"reportMissingImports": true`), []string{"pyrightconfig.json:2=true"}},
		{"text at a boolean rule", ask("strictListInference"), json(`"strictListInference": "true"`), []string{ignores("pyrightconfig.json", "strictListInference")}},
		{"a boolean rule", ask("strictListInference"), json(`"strictListInference": true`), []string{"pyrightconfig.json:2=true"}},
		{"text at a boolean", ask("useLibraryCodeForTypes"), json(`"useLibraryCodeForTypes": "yes"`), []string{ignores("pyrightconfig.json", "useLibraryCodeForTypes")}},
		{"a number at a string", ask("venvPath"), json(`"venvPath": 5`), []string{ignores("pyrightconfig.json", "venvPath")}},
		{"a string", ask("venvPath"), json(`"venvPath": "v"`), []string{"pyrightconfig.json:2=v"}},
		{"text at a number", ask("typeEvaluationTimeThreshold"), json(`"typeEvaluationTimeThreshold": "800"`), []string{ignores("pyrightconfig.json", "typeEvaluationTimeThreshold")}},
		{"null at a number", ask("typeEvaluationTimeThreshold"), json(`"typeEvaluationTimeThreshold": null`), []string{ignores("pyrightconfig.json", "typeEvaluationTimeThreshold")}},
		{"a number", ask("typeEvaluationTimeThreshold"), json(`"typeEvaluationTimeThreshold": 800`), []string{"pyrightconfig.json:2=800"}},
		{"an absolute path", ask("include"), json(`"include": ["src", "/abs"]`), []string{ignores("pyrightconfig.json", "include")}},
		{"a string at a list", ask("include"), json(`"include": "src"`), []string{ignores("pyrightconfig.json", "include")}},
		{"a list of paths", ask("include"), json(`"include": ["src"]`), []string{"pyrightconfig.json:2=src"}},
		{"an absolute path in ignore", ask("ignore"), json(`"ignore": ["/abs/x"]`), []string{"pyrightconfig.json:2=/abs/x"}},
		{"a number in ignore", ask("ignore"), json(`"ignore": ["a", 1]`), []string{ignores("pyrightconfig.json", "ignore")}},
		{"a number in extraPaths", ask("extraPaths"), json(`"extraPaths": ["a", 1]`), []string{ignores("pyrightconfig.json", "extraPaths")}},
		{"a signature display pyright does not have", ask("functionSignatureDisplay"), json(`"functionSignatureDisplay": "full"`), []string{ignores("pyrightconfig.json", "functionSignatureDisplay")}},
		{"a base's value", ask("pythonVersion"), files("pyrightconfig.json", "{\"extends\": \"base.json\"}", "base.json", "{\n\"pythonVersion\": 3.12}"),
			[]string{ignores("base.json", "pythonVersion")}},
		{"a key pyright does not know", ask("bogus"), json(`"bogus": 1`), []string{"pyrightconfig.json:2=1"}},
	}
	runCases(t, cases)
}

// isort sets source to its file's path and drops sources and
// runtime_src_paths, so none of them is answered from the file. Planted
// break: isortRefuse never refusing.
func TestIsortRefusesTheSettingsItDrops(t *testing.T) {
	for _, key := range []string{"source", "sources", "runtime_src_paths"} {
		runCases(t, []lookupCase{
			{key, `{"tool": "isort", "key": "` + key + `"}`, files("pyproject.toml", "[tool.isort]\n"+key+" = \"a\"\n"),
				[]string{"error: pyproject.toml: isort does not take " + key + " from its file: it sets source to the file's path, and drops sources and runtime_src_paths"}},
		})
	}
}
