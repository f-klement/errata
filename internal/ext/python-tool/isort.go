package pythontool

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// isort drops a whole file when one of its values does not convert:
// _find_config (settings.py:754-765) catches any error of
// _get_config_data, warns, and reads the next file it looks for. It fails
// outright on a setting it does not know and on a few values Config's
// __init__ refuses. isortCheck refuses such a file, since every value the
// plugin would answer from it is one isort does not use.

// isortKind is how isort 9.0.2 converts a setting's value in
// _get_config_data (settings.py:879-901): by the type of the setting's
// default in _Config.
type isortKind uint8

const (
	isortText isortKind = iota // str(), which takes any value
	isortBool                  // a TOML boolean as it is, any other value through _as_bool
	isortInt                   // int()
	isortWrap                  // wrap_mode_from_string (wrap_modes.py:12-14)
	isortList                  // _as_list, which strips each item of a list
	isortDict                  // dict()
	isortNone                  // the type of None, which takes no value
)

// isortKinds are the settings of _Config by how isort converts them, but
// for the bool settings, isortBools, and for those named by a prefix
// (isortKindOf). source, sources and runtime_src_paths are taken and
// dropped by Config's __init__.
var isortKinds = []struct {
	kind isortKind
	keys []string
}{
	{isortInt, []string{"line_length", "wrap_length", "lines_before_imports", "lines_after_imports", "lines_between_sections", "lines_between_types", "force_grid_wrap"}},
	{isortList, []string{
		"force_to_top", "skip", "extend_skip", "skip_glob", "extend_skip_glob", "sections",
		"extra_standard_library", "forced_separate", "length_sort_sections", "add_imports",
		"remove_imports", "single_line_exclusions", "separate_packages", "no_lines_before",
		"sources", "src_paths", "treat_comments_as_code", "supported_extensions",
		"blocked_extensions", "constants", "classes", "variables", "namespace_packages",
	}},
	{isortDict, []string{"import_headings", "import_footers", "git_ls_files"}},
	{isortText, []string{
		"py_version", "line_ending", "indent", "comment_prefix", "default_section", "virtual_env",
		"conda_env", "directory", "profile", "formatter", "format_error", "format_success",
		"sort_order", "source", "runtime_src_paths",
	}},
}

// isortKindOf is how isort converts key, and false for a key isort does
// not know, which Config's __init__ fails on (UnsupportedSettings). A
// known_ setting goes through _as_list; an import_heading_ or
// import_footer_ one through str().
func isortKindOf(key string) (isortKind, bool) {
	switch {
	case strings.HasPrefix(key, "known_"):
		return isortList, true
	case strings.HasPrefix(key, "import_heading_"), strings.HasPrefix(key, "import_footer_"):
		return isortText, true
	case key == "multi_line_output":
		return isortWrap, true
	case key == "formatting_function":
		return isortNone, true
	case slices.Contains(isortBools, key):
		return isortBool, true
	}
	for _, g := range isortKinds {
		if slices.Contains(g.keys, key) {
			return g.kind, true
		}
	}
	return 0, false
}

// isortCheck refuses a file isort drops or fails on for one of its
// settings: in every table of the file isort reads, and in an INI file's
// DEFAULT, whose options configparser's items gives with each section.
func isortCheck(d *doc) error {
	tables := isortTables(d)
	for _, t := range tables {
		for _, k := range t.keys {
			if err := isortValue(d, k, t.field[k]); err != nil {
				return err
			}
		}
	}
	return isortSettings(tables)
}

// isortTables are the tables of d isort reads, and DEFAULT with them in
// an INI file.
func isortTables(d *doc) []*node {
	var out []*node
	for _, name := range d.src.tables {
		if t := d.table(name); t != nil {
			out = append(out, t)
		}
	}
	if def := d.root.field[iniDefault]; len(out) > 0 && d.src.syntax == synINI && def != nil {
		out = append(out, def)
	}
	return out
}

// isortValue refuses n, the value of key in d, when isort does not know the
// key, when configparser's interpolation raises at it, or when the key's
// conversion raises at it.
func isortValue(d *doc, key string, n *node) error {
	kind, ok := isortKindOf(key)
	switch {
	case !ok:
		return fmt.Errorf("line %d: isort fails on a setting it does not know, here %s", n.line, key)
	case d.src.syntax == synINI && badPercent(n.text):
		return fmt.Errorf("line %d: isort drops the file, and reads the next one it looks for, for the %% in %s, which configparser's interpolation refuses unless written %%%%", n.line, key)
	case !isortTakes(kind, n, d.src.syntax == synINI):
		return fmt.Errorf("line %d: isort drops the file, and reads the next one it looks for, for the value of %s, which it does not convert to the setting's type", n.line, key)
	}
	return nil
}

// isortTakes reports whether isort converts n, of a setting of kind, with
// no error: ini is a value of an INI file, text that has no type.
func isortTakes(kind isortKind, n *node, ini bool) bool {
	return isortTakers[kind](n, n.shape == scalar && (ini || n.kind == tomlString))
}

// isortTakers are, by isortKind, whether its conversion takes n, where
// text is whether n is text: a TOML string or an INI value.
var isortTakers = [...]func(n *node, text bool) bool{
	isortText: func(*node, bool) bool { return true },
	isortBool: func(n *node, text bool) bool {
		return n.kind == tomlBool || (text || n.kind == tomlInt) && isortBoolText(n.text)
	},
	isortInt:  func(n *node, text bool) bool { return n.kind == tomlInt || text && isortIntText.MatchString(n.text) },
	isortWrap: func(n *node, text bool) bool { return (text || n.kind == tomlInt) && isortWrapText(n.text) },
	isortList: func(n *node, _ bool) bool { return n.shape != list || allStrings(n.items) },
	isortDict: func(n *node, _ bool) bool { return n.shape == table },
	isortNone: func(*node, bool) bool { return false },
}

// allStrings reports whether every one of items is a TOML string.
func allStrings(items []*node) bool {
	return !slices.ContainsFunc(items, func(i *node) bool { return i.kind != tomlString })
}

// isortBoolText reports whether _as_bool reads text, str() of a value, as a
// boolean: its lowered form is one of _STR_BOOLEAN_MAPPING's twelve. Only
// ASCII text is taken, as Python lowers some other letters into ASCII.
func isortBoolText(text string) bool {
	return isASCII(text) && slices.Contains([]string{"y", "yes", "t", "on", "1", "true", "n", "no", "f", "off", "0", "false"}, strings.ToLower(text))
}

// isortIntText is the text the plugin takes for int(): ASCII digits with a
// minus sign or none. int() takes more, such as 1_0, white space and other
// digits, which the plugin refuses.
var isortIntText = regexp.MustCompile(`^-?[0-9]+$`)

// isortWrapModes are WrapModes' members (wrap_modes.py:389-401) in order.
// wrap_mode_from_string takes a member by its name, and else by int() of
// the value; GRID, member 0, is false, so its name falls through to int()
// and raises.
var isortWrapModes = []string{
	"GRID", "VERTICAL", "HANGING_INDENT", "VERTICAL_HANGING_INDENT", "VERTICAL_GRID",
	"VERTICAL_GRID_GROUPED", "VERTICAL_GRID_GROUPED_NO_COMMA", "NOQA",
	"VERTICAL_HANGING_INDENT_BRACKET", "VERTICAL_PREFIX_FROM_MODULE_IMPORT",
	"HANGING_INDENT_WITH_PARENTHESES", "BACKSLASH_GRID",
}

func isortWrapText(text string) bool {
	if i := slices.Index(isortWrapModes, text); i > 0 {
		return true
	}
	v, err := strconv.Atoi(text)
	return err == nil && isortIntText.MatchString(text) && v >= 0 && v < len(isortWrapModes)
}

// isortProfiles are isort's own profiles (profiles.py:84-95) and the
// line_length isort takes with each, 79 where the profile sets none.
// Config's __init__ fails on any other profile that no installed plugin
// provides, which the plugin cannot see.
var isortProfiles = map[string]int64{
	"black": 88, "django": 79, "pycharm": 79, "google": 1000, "open_stack": 79,
	"plone": 88, "attrs": 79, "hug": 100, "wemake": 80, "appnexus": 88,
}

// isortChoices are the settings Config refuses any other value of:
// py_version in _Config's __post_init__ (VALID_PY_TARGETS, and auto), and
// sort_order in sorting_function, which every run calls, without a plugin.
// formatter names a plugin, which the plugin cannot see, so every value of
// it is refused.
var isortChoices = []struct {
	key     string
	choices []string
}{
	{"py_version", []string{"all", "auto", "2", "27", "3", "36", "37", "38", "39", "310", "311", "312", "313", "314", "315"}},
	{"sort_order", []string{"natural", "native"}},
	{"formatter", nil},
}

// isortSettings refuses the values isort fails on once the file is read
// (settings.py:339-347, :244-270, :684-702): a profile, a py_version, a
// sort_order or a formatter it does not have, and a wrap_length above the
// line_length isort takes. A setting written in two tables is checked in
// each.
func isortSettings(tables []*node) error {
	var profiles []int64
	for _, t := range tables {
		for _, c := range isortChoices {
			if n := t.field[c.key]; n != nil && !slices.Contains(c.choices, n.text) {
				return fmt.Errorf("line %d: isort fails on %s %s, which it does not have without a plugin the plugin cannot see", n.line, c.key, strconv.Quote(n.text))
			}
		}
		if n := t.field["profile"]; n != nil {
			l, ok := isortProfiles[n.text]
			if !ok {
				return fmt.Errorf("line %d: isort fails on profile %s, which it does not have without a plugin the plugin cannot see", n.line, strconv.Quote(n.text))
			}
			profiles = append(profiles, l)
		}
	}
	return isortWrapLength(tables, profiles)
}

// isortWrapLength refuses a wrap_length above the line_length isort takes
// (isortLineLength), which _Config's __post_init__ fails on.
func isortWrapLength(tables []*node, profiles []int64) error {
	limit := isortLineLength(tables, profiles)
	for _, t := range tables {
		if n := t.field["wrap_length"]; n != nil {
			if v, ok := isortIntOf(n); !ok || v > limit {
				return fmt.Errorf("line %d: isort fails on a wrap_length above line_length, %d here", n.line, limit)
			}
		}
	}
	return nil
}

// isortLineLength is the line_length isort takes: the file's, else the
// profile's, else 79. Of two values the plugin takes the smaller, which
// refuses more than isort does.
func isortLineLength(tables []*node, profiles []int64) int64 {
	lines := []int64{}
	for _, t := range tables {
		if n := t.field["line_length"]; n != nil {
			if v, ok := isortIntOf(n); ok {
				lines = append(lines, v)
			}
		}
	}
	if len(lines) == 0 {
		lines = profiles
	}
	if len(lines) == 0 {
		return 79
	}
	return slices.Min(lines)
}

// isortIntOf is the integer n writes, a TOML integer or text isortValue
// took; false when it does not fit in 64 bits.
func isortIntOf(n *node) (int64, bool) {
	if n.kind == tomlInt {
		v, err := tomlInteger(n.text)
		return v, err == nil
	}
	v, err := strconv.ParseInt(n.text, 10, 64)
	return v, err == nil
}

// isortRefuse refuses source, sources and runtime_src_paths. isort sets
// source to the file's own path after reading it (settings.py:854), and
// Config's __init__ pops all three (:467-469), so no value a file writes
// there is isort's.
func isortRefuse(s spec, _ lookup) error {
	if key := strings.ToLower(s.key); slices.Contains([]string{"source", "sources", "runtime_src_paths"}, key) {
		return fmt.Errorf("isort does not take %s from its file: it sets source to the file's path, and drops sources and runtime_src_paths", key)
	}
	return nil
}
