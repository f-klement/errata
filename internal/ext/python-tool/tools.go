package pythontool

import (
	"errors"
	"slices"
	"strings"
)

// syntax is how the plugin parses a file.
type syntax uint8

const (
	synTOML      syntax = iota // TOML 1.0, as tomllib reads it
	synINI                     // configparser, in the tool's dialect
	synIniconfig               // iniconfig, as pytest reads its INI files
	synJSONC                   // JSON with comments, as pyright reads pyrightconfig.json
)

// source is one file a tool looks for in a directory: its name, how it
// parses, where in it the tool's settings are, and when the tool takes it
// for its configuration.
type source struct {
	name   string
	syntax syntax
	// tables are the tables or sections that hold the settings, in the
	// order the tool reads them: a TOML table's dotted path, "" for the
	// top of the file, or an INI section's name. A %s in a name stands for
	// the first part of the key, as coverage's [run] holds run.branch.
	tables []string
	// prefixes are tables matched by the start of their name: for INI, a
	// section whose name starts so, "" for every section; for TOML, a
	// dotted path ending in a dot names every table directly below it.
	prefixes []string
	// counted is whether the file, parsed, is the tool's configuration, so
	// that the search stops at it; nil when the file counts once it is
	// there, empty or not.
	counted func(d *doc) bool
	// check refuses a file the tool itself refuses, such as pytest's
	// setup.cfg with a [pytest] section; nil when there is none.
	check func(d *doc) error
	// probe stands in for parsing a file the plugin does not read, and
	// refuses it when the tool would take it for its configuration.
	probe func(data []byte) error
	// foreign marks a file that counts only once it sets an option, as
	// coverage takes setup.cfg: coverage then reads its settings from it
	// and from no other file.
	foreign bool
	// firstTable is a file whose settings are in the first of tables that
	// it holds, whether or not that one sets the key, as coverage reads
	// [coverage:run] and then passes over [run].
	firstTable bool
}

// tool is a row of the table: a tool, where it looks for its
// configuration, and how it reads it. Adding a tool is one row of tools.
type tool struct {
	name string
	// docs is the documentation of the tool's lookup, and from the
	// release and the place in its source the row was read from, cited
	// beside the row.
	docs string
	// parts is the number of dotted parts a key has, 0 for any.
	parts   int
	keyHelp string
	// walk is a search that goes on in the parent directory, up to the
	// root, when a directory holds no file the tool takes.
	walk bool
	// readsRest is a tool that, having found its file, reads the later of
	// its files in that directory too, so that one it refuses fails it.
	readsRest bool
	// later is where the tool looks once no directory of the search holds a
	// file it takes: the file it takes there, nil when there is none, or an
	// error when it looks where errata cannot see. Nil for a tool that
	// looks nowhere else in the repository.
	later   func(l *lookup) (*doc, error)
	sources []source
	dialect dialect
	// twins is a tool that reads - and _ in a key's name as one, so that
	// line-length and line_length are one setting.
	twins bool
	// expands is what the tool expands in a value, which makes a value that
	// holds one of its characters not literal: for each key, or for the keys
	// it names. Nil when the tool expands nothing.
	expands func(key string) string
	// computes reports whether the tool reads text, the value of key or,
	// when item, an item of a list it holds, as other text than the file
	// writes, as pylint takes the quotes off a string option; nil when it
	// computes nothing beyond expands.
	computes func(key, text string, item bool) bool
	// stringifies reports whether the tool reads a TOML boolean, date or
	// time (node.native) at key in table, or an item of a list there when
	// item, through str(), as True rather than true; nil when it reads
	// each as its value.
	stringifies func(key, table string, item bool) bool
	// extend is the key that names a file the configuration extends, ""
	// for a tool with none; base is how the tool reads that file.
	extend string
	base   func(name string) source
	// refuse refuses a setting whose value depends on what the plugin
	// does not model or errata does not see; nil when there is none.
	refuse func(s spec, l lookup) error
	// none is what the tool reads when no file the plugin sees is its
	// configuration, for the no value message.
	none string
	// unset is what the tool uses for a key that chain, the file it reads
	// and each file that one extends, does not set, when something other
	// than its default supplies it: a message that starts with "; ", or ""
	// for the default. Nil when only the default does.
	unset func(s spec, chain []*doc) string
}

// tools is the table of tools, one row each, each cited to the
// documentation of its lookup and to the source it was read from. A
// directory's files are tried in the order of sources, and the first the
// tool takes is its configuration; every other file is passed over, which
// the tool does in the same way, so a setting in a file the tool does not
// read is no setting of the tool's.
var tools = []*tool{
	// https://docs.astral.sh/ruff/configuration/#config-file-discovery and
	// /settings/#extend; ruff 0.17.6, crates/ruff_workspace:
	// pyproject.rs settings_toml (.ruff.toml, ruff.toml, then pyproject.toml
	// with a [tool.ruff] table, ruff_enabled) and find_settings_toml (from
	// the linted file's directory up); resolver.rs resolve_configuration
	// (extend, relative to the file that names it, a cycle an error);
	// configuration.rs Configuration::combine (the extending file's key
	// wins, key by key, lists of rule selections and extend-* chained) and
	// from_options ([lint] wins over a deprecated top level lint setting);
	// shellexpand::full on extend, cache-dir and src; pyproject.rs:182
	// load_options (a pyproject.toml's requires-python sets target-version
	// before the files are combined).
	{
		name: "ruff", parts: 0, keyHelp: "a dotted path such as line-length or lint.select",
		docs: "https://docs.astral.sh/ruff/configuration/#config-file-discovery",
		walk: true,
		sources: []source{
			{name: ".ruff.toml", syntax: synTOML, tables: []string{""}},
			{name: "ruff.toml", syntax: synTOML, tables: []string{""}},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.ruff"}, counted: hasTable("tool.ruff")},
		},
		expands: keysExpand(map[string]string{"extend": "$~", "cache-dir": "$~", "src": "$~"}),
		extend:  "extend",
		base:    ruffBase,
		refuse:  ruffRefuse,
		none:    "ruff then reads the user's ruff.toml in the user's configuration directory, or uses its defaults",
		unset:   unsetKey("target-version", "; ruff then takes target-version from requires-python in [project] of a pyproject.toml"),
	},
	// https://black.readthedocs.io/en/stable/usage_and_configuration/the_basics.html#configuration-via-a-file;
	// black 26.10.1, black/files.py find_project_root (up from the
	// sources' common parent to a .git, a .hg or a pyproject.toml whose
	// tool table holds black) and find_pyproject_toml; black/__init__.py
	// read_pyproject_toml (keys with - read as _, target-version from
	// requires-python when unset).
	{
		name: "black", parts: 1, keyHelp: "a setting of [tool.black], such as line-length",
		docs: "https://black.readthedocs.io/en/stable/usage_and_configuration/the_basics.html#configuration-via-a-file",
		walk: true, twins: true,
		sources: []source{
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.black"}, counted: hasTable("tool.black")},
		},
		none:  "black then stops at the repository's top, and uses its defaults, or the user's configuration when the top holds no pyproject.toml",
		unset: unsetKey("target-version", "; black then infers target-version from requires-python in [project]"),
	},
	// https://mypy.readthedocs.io/en/stable/config_file.html; mypy 2.4.1,
	// mypy/defaults.py:20-21 (mypy.ini, .mypy.ini, then pyproject.toml and
	// setup.cfg); mypy/config_parser.py:256-305 (pyproject.toml counts with
	// [tool.mypy], setup.cfg with [mypy], mypy.ini always; up from the
	// working directory to a .git or .hg), :271 (RawConfigParser(), its
	// file opened in the locale's encoding), :116-145 and :200-219
	// (expandvars and expanduser on the path settings, and glob on files),
	// :447-462 (destructure_overrides, whose error drops the file), :498-600
	// (parse_section: the spellings of one option, and strict; a value whose
	// converter raises a TypeError fails mypy, mypy.go).
	{
		name: "mypy", parts: 1, keyHelp: "a setting of [mypy], such as strict",
		docs: "https://mypy.readthedocs.io/en/stable/config_file.html",
		walk: true, dialect: dialect{ascii: true},
		sources: []source{
			{name: "mypy.ini", syntax: synINI, tables: []string{"mypy"}},
			{name: ".mypy.ini", syntax: synINI, tables: []string{"mypy"}},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.mypy"}, counted: hasTable("tool.mypy"), check: mypyCheck},
			{name: "setup.cfg", syntax: synINI, tables: []string{"mypy"}, counted: hasTable("mypy")},
		},
		expands: keysExpand(map[string]string{
			"custom_typeshed_dir": "$~", "mypy_path": "$~", "quickstart_file": "$~", "junit_xml": "$~",
			"cache_dir": "$~", "python_executable": "$~", "files": "$~*?[",
		}),
		refuse: mypyRefuse,
		none:   "mypy then reads the user's configuration ($XDG_CONFIG_HOME/mypy/config, ~/.config/mypy/config or ~/.mypy.ini), or uses its defaults",
	},
	// https://github.com/microsoft/pyright/blob/main/docs/configuration.md;
	// pyright 1.1.414, packages/pyright-internal/src/analyzer/
	// service.ts: pyrightconfig.json always wins over pyproject.toml's
	// [tool.pyright], the command line looks for pyrightconfig.json up the
	// tree and the language server does not (findConfigFileHereOrUp,
	// gated on !fromLanguageServer), pyproject.toml is looked for here or
	// up (findPyprojectTomlFileHereOrUp); _parseJsonConfigFile parses with
	// JSONC and allowTrailingComma; extends, resolved from the file that
	// names it, its top level keys overwritten by the extending file's;
	// common/configOptions.ts:1255-1300 (initializeFromJson: a file's
	// typeCheckingMode replaces every diagnostic rule before the file's own
	// rules apply).
	{
		name: "pyright", parts: 1, keyHelp: "a top level setting, such as typeCheckingMode",
		docs: "https://github.com/microsoft/pyright/blob/main/docs/configuration.md",
		walk: true,
		sources: []source{
			{name: "pyrightconfig.json", syntax: synJSONC, tables: []string{""}},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.pyright"}, counted: hasTable("tool.pyright")},
		},
		extend: "extends",
		base:   pyrightBase,
		refuse: pyrightRefuse,
		none:   "pyright then uses its defaults",
		unset:  pyrightUnset,
	},
	// https://docs.pytest.org/en/stable/reference/customize.html; pytest
	// 9.2.0, _pytest/config/findpaths.py:245-253 (CONFIG_LOADERS_BY_NAME,
	// in precedence order), :77-124 and :129-226 (what each file counts
	// with and what pytest refuses), :304-323 (locate_config, up from the
	// invocation directory with no arguments), :185 (make_scalar: str() of
	// a scalar of [tool.pytest.ini_options]); iniconfig 2.3.1 for the INI
	// files (iniconfig.go).
	{
		name: "pytest", parts: 1, keyHelp: "a setting of [pytest], such as addopts",
		docs: "https://docs.pytest.org/en/stable/reference/customize.html",
		walk: true, readsRest: true,
		sources: []source{
			{name: "pytest.toml", syntax: synTOML, tables: []string{"pytest"}, check: pytestTOMLCheck},
			{name: ".pytest.toml", syntax: synTOML, tables: []string{"pytest"}, check: pytestTOMLCheck},
			{name: "pytest.ini", syntax: synIniconfig, tables: []string{"pytest"}},
			{name: ".pytest.ini", syntax: synIniconfig, tables: []string{"pytest"}},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.pytest.ini_options", "tool.pytest"}, counted: pytestPyprojectCounted, check: pytestPyprojectCheck},
			{name: "tox.ini", syntax: synIniconfig, tables: []string{"pytest"}, counted: hasTable("pytest")},
			{name: "setup.cfg", syntax: synIniconfig, tables: []string{"tool:pytest"}, counted: hasTable("tool:pytest"), check: pytestSetupCheck},
		},
		stringifies: pytestStringifies,
		none:        "pytest then uses its defaults",
	},
	// https://flake8.pycqa.org/en/latest/user/configuration.html; flake8
	// 7.5.0, flake8/options/config.py:32-47 (setup.cfg, tox.ini, .flake8,
	// each counted with a [flake8] or [flake8:local-plugins] section, up
	// from the working directory), :33 and :77 (RawConfigParser(), UTF-8),
	// :104-122 (options read from [flake8]); flake8/options/manager.py:
	// 288-289 (each option registered under its name with _ and with -).
	{
		name: "flake8", parts: 1, keyHelp: "an option of [flake8], such as max-line-length",
		docs: "https://flake8.pycqa.org/en/latest/user/configuration.html",
		walk: true, twins: true,
		sources: []source{
			{name: "setup.cfg", syntax: synINI, tables: []string{"flake8"}, counted: hasTable("flake8", "flake8:local-plugins")},
			{name: "tox.ini", syntax: synINI, tables: []string{"flake8"}, counted: hasTable("flake8", "flake8:local-plugins")},
			{name: ".flake8", syntax: synINI, tables: []string{"flake8"}, counted: hasTable("flake8", "flake8:local-plugins")},
		},
		none: "flake8 then goes on up to the user's home directory, above the root, or uses its defaults",
	},
	// https://pycqa.github.io/isort/docs/configuration/config_files.html;
	// isort 9.0.2, isort/settings.py:52-63 and :88-94 (.isort.cfg,
	// pyproject.toml, setup.cfg, tox.ini, .editorconfig, and the sections
	// of each), :749-773 (_find_config: the first file with settings, up
	// from the first file's directory to a .git or .hg), :816-850
	// (ConfigParser(strict=False), each matching section merged in turn,
	// DEFAULT's options with it), :729-743 and :887-899 (_as_list strips
	// each item, _abspaths joins a known_ entry ending in /, quotes taken
	// off comment_prefix), :339-367 (the profile under the file's settings,
	// and indent's quotes or digits), :880-901 and :419 (a TOML value of a
	// setting that is not a bool converted to the setting's type, str() for
	// text), :754-765 (a file whose values do not convert is dropped, and
	// the next one read), :339-347 and :481-491 (a profile or a setting
	// isort does not have fails it; isort.go).
	{
		name: "isort", parts: 1, keyHelp: "a setting such as line_length",
		docs: "https://pycqa.github.io/isort/docs/configuration/config_files.html",
		walk: true, dialect: dialect{interpolation: true, lenient: true},
		sources: []source{
			{name: ".isort.cfg", syntax: synINI, tables: []string{"settings", "isort"}, counted: anyOption("settings", "isort"), check: isortCheck},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.isort"}, counted: anyOption("tool.isort"), check: isortCheck},
			{name: "setup.cfg", syntax: synINI, tables: []string{"isort", "tool:isort"}, counted: anyOption("isort", "tool:isort"), check: isortCheck},
			{name: "tox.ini", syntax: synINI, tables: []string{"isort", "tool:isort"}, counted: anyOption("isort", "tool:isort"), check: isortCheck},
			{name: ".editorconfig", probe: isortEditorconfig},
		},
		computes:    isortComputes,
		stringifies: isortStringifies,
		refuse:      isortRefuse,
		none:        "isort then uses its defaults",
		unset:       isortUnset,
	},
	// https://coverage.readthedocs.io/en/latest/config.html; coverage
	// 7.17.5, coverage/config.py:645-675 (.coveragerc, .coveragerc.toml,
	// setup.cfg, tox.ini, pyproject.toml, from the working directory only),
	// :376-380 (its own files count once read, the others once they set an
	// option), :48 (ConfigParser(interpolation=None)), :111 and
	// misc.py:214-260 ($VAR and ${VAR} substituted in every value), :62-69
	// (real_section: [coverage:<s>], then [<s>] in its own file, the first
	// that exists), :618-620 (expanduser on the file options and [paths]);
	// coverage/tomlconfig.py:49-72 ([tool.coverage.<s>], then [<s>]).
	{
		name: "coverage", parts: 2, keyHelp: "a section and an option, such as run.branch",
		docs: "https://coverage.readthedocs.io/en/latest/config.html",
		sources: []source{
			{name: ".coveragerc", syntax: synINI, tables: []string{"coverage:%s", "%s"}, firstTable: true},
			{name: ".coveragerc.toml", syntax: synTOML, tables: []string{"tool.coverage.%s", "%s"}, firstTable: true},
			{name: "setup.cfg", syntax: synINI, tables: []string{"coverage:%s"}, counted: anyOptionBelow("coverage:"), foreign: true},
			{name: "tox.ini", syntax: synINI, tables: []string{"coverage:%s"}, counted: anyOptionBelow("coverage:"), foreign: true},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.coverage.%s"}, counted: anyOptionBelow("tool.coverage."), foreign: true},
		},
		expands: coverageExpands,
		none:    "coverage looks in its working directory only, and then uses its defaults",
	},
	// https://pylint.readthedocs.io/en/stable/user_guide/usage/run.html#command-line-options;
	// pylint 4.1.4, pylint/config/find_default_config_files.py:18-25 and
	// :48-81 (pylintrc, pylintrc.toml, .pylintrc, .pylintrc.toml,
	// pyproject.toml, setup.cfg, tox.ini in the working directory, a .toml
	// counted with [tool.pylint], a .cfg or .ini with [pylint] or
	// [pylint.*]); pylint/config/config_file_parser.py:37-87
	// (ConfigParser(inline_comment_prefixes=("#", ";")), every section of
	// an rc file, the pylint sections of setup.cfg and tox.ini, and
	// parse_toml_file: [tool.pylint] and each table directly below it);
	// pylint/config/argument.py:73-91 (expandvars and expanduser on the
	// path options, glob on source-roots, quotes taken off a string option
	// by utils.py:219 _unquote); config/utils.py:134-142
	// (_parse_rich_type_value: a TOML list joined with commas, a scalar
	// through str()); config_file_parser.py:118-125 (a file that does not
	// parse, interpolation included, is dropped; pylint.go).
	{
		name: "pylint", parts: 1, keyHelp: "an option such as max-line-length",
		docs:    "https://pylint.readthedocs.io/en/stable/user_guide/usage/run.html#command-line-options",
		dialect: dialect{interpolation: true, inline: true},
		sources: []source{
			{name: "pylintrc", syntax: synINI, prefixes: []string{""}, check: pylintCheck},
			{name: "pylintrc.toml", syntax: synTOML, tables: []string{"tool.pylint"}, prefixes: []string{"tool.pylint."}, counted: hasTable("tool.pylint")},
			{name: ".pylintrc", syntax: synINI, prefixes: []string{""}, check: pylintCheck},
			{name: ".pylintrc.toml", syntax: synTOML, tables: []string{"tool.pylint"}, prefixes: []string{"tool.pylint."}, counted: hasTable("tool.pylint")},
			{name: "pyproject.toml", syntax: synTOML, tables: []string{"tool.pylint"}, prefixes: []string{"tool.pylint."}, counted: hasTable("tool.pylint")},
			{name: "setup.cfg", syntax: synINI, prefixes: []string{"pylint"}, counted: pylintSections, check: pylintCheck},
			{name: "tox.ini", syntax: synINI, prefixes: []string{"pylint"}, counted: pylintSections, check: pylintCheck},
		},
		expands: keysExpand(map[string]string{
			"spelling-private-dict-file": "$~", "import-graph": "$~", "ext-import-graph": "$~", "int-import-graph": "$~",
			"source-roots": "$~*?[",
		}),
		later:       pylintLater,
		computes:    pylintComputes,
		stringifies: pylintStringifies,
		none:        "past dir, pylint looks for an rc file in each package dir is in and for the closest pyproject.toml above dir, and the entry's files hold none it takes there either; pylint then reads $PYLINTRC, the user's ~/.pylintrc or ~/.config/pylintrc, or /etc/pylintrc, or uses its defaults",
	},
}

// toolNamed is the row of name, nil when there is none.
func toolNamed(name string) *tool {
	if i := slices.IndexFunc(tools, func(t *tool) bool { return t.name == name }); i >= 0 {
		return tools[i]
	}
	return nil
}

func toolNames() []string {
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.name
	}
	return names
}

// hasTable counts a file that holds one of the tables named.
func hasTable(names ...string) func(*doc) bool {
	return func(d *doc) bool {
		return slices.ContainsFunc(names, func(n string) bool { return d.table(n) != nil })
	}
}

// anyOption counts a file one of whose tables named holds a setting, its
// own or, in an INI file, one of DEFAULT's, which configparser's items
// gives with every section.
func anyOption(names ...string) func(*doc) bool {
	return func(d *doc) bool {
		return slices.ContainsFunc(names, func(n string) bool { t := d.table(n); return t != nil && d.holdsOption(t) })
	}
}

// anyOptionBelow counts a file one of whose tables below prefix holds a
// setting, as coverage counts setup.cfg by any [coverage:*] section.
func anyOptionBelow(prefix string) func(*doc) bool {
	return func(d *doc) bool {
		return slices.ContainsFunc(d.below(prefix), func(t named) bool { return d.holdsOption(t.node) })
	}
}

// holdsOption reports whether table t of d holds a setting: one of its own,
// or in an INI file one of DEFAULT's, which configparser's has_option and
// items find in every section.
func (d *doc) holdsOption(t *node) bool {
	if len(t.keys) > 0 {
		return true
	}
	def := d.root.field[iniDefault]
	return d.src.syntax == synINI && def != nil && len(def.keys) > 0
}

// pylintSections counts a setup.cfg or tox.ini with a [pylint] or a
// [pylint.*] section.
func pylintSections(d *doc) bool {
	return slices.ContainsFunc(d.root.keys, func(k string) bool { return k == "pylint" || strings.HasPrefix(k, "pylint.") })
}

// keysExpand expands, in the value of each key chars names, its
// characters, and nothing in any other value.
func keysExpand(chars map[string]string) func(string) string {
	return func(key string) string { return chars[key] }
}

// unsetKey is the unset message note for key alone.
func unsetKey(key, note string) func(spec, []*doc) string {
	return func(s spec, _ []*doc) string {
		if s.key == key {
			return note
		}
		return ""
	}
}

// pytestTOMLCheck refuses a pytest.toml with settings outside [pytest],
// which pytest refuses (_config_from_pytest_table).
func pytestTOMLCheck(d *doc) error {
	root := d.root
	if root.field["pytest"] != nil {
		return nil
	}
	for _, k := range root.keys {
		if root.field[k].shape != table {
			return errors.New("pytest refuses a setting outside its [pytest] table, here " + k)
		}
	}
	return nil
}

// pytestPyprojectCounted counts a pyproject.toml with
// [tool.pytest.ini_options], empty or not, or with a setting of its own in
// [tool.pytest] (_config_from_tool_pytest).
func pytestPyprojectCounted(d *doc) bool {
	t := d.root.at("tool", "pytest")
	return t != nil && t.shape == table && (t.field["ini_options"] != nil || len(t.keys) > 0)
}

// pytestPyprojectCheck refuses a pyproject.toml that sets both
// [tool.pytest] and [tool.pytest.ini_options], which pytest refuses.
func pytestPyprojectCheck(d *doc) error {
	t := d.root.at("tool", "pytest")
	if t != nil && t.shape == table && t.field["ini_options"] != nil && len(t.keys) > 1 {
		return errors.New("pytest refuses [tool.pytest] and [tool.pytest.ini_options] in one file")
	}
	return nil
}

// pytestSetupCheck refuses a setup.cfg whose pytest section is [pytest],
// which pytest fails on (_load_cfg_file).
func pytestSetupCheck(d *doc) error {
	if d.root.field["tool:pytest"] == nil && d.root.field["pytest"] != nil {
		return errors.New("pytest fails on a [pytest] section in setup.cfg, which it reads as [tool:pytest]")
	}
	return nil
}

// isortEditorconfig refuses an .editorconfig isort would read: one with a
// section for every file or for Python files, [*], [*.py], [**.py] or
// [*.{...}] listing py (isort/settings.py:88-94 and _get_config_data),
// whose settings isort translates into its own. The plugin does not
// translate them, so a directory whose search reaches such a file is
// refused; one with no such section isort passes over.
func isortEditorconfig(data []byte) error {
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r", "\n"), "\n") {
		if name, ok := sectionName(strings.TrimSpace(line)); ok && editorconfigForPython(name) {
			return errors.New("isort reads its settings from the section [" + name + "] here, translating EditorConfig's into its own, which the plugin does not do; set them in .isort.cfg or pyproject.toml")
		}
	}
	return nil
}

func editorconfigForPython(name string) bool {
	if name == "*" || name == "*.py" || name == "**.py" {
		return true
	}
	inner, ok := strings.CutPrefix(name, "*.{")
	if !ok || !strings.HasSuffix(inner, "}") {
		return false
	}
	return slices.ContainsFunc(strings.Split(strings.TrimSuffix(inner, "}"), ","), func(e string) bool { return strings.TrimSpace(e) == "py" })
}
