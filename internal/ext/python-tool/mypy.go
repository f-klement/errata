package pythontool

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// mypySpellings are the keys mypy may read as the option key, or as its
// inverse, as parse_section (config_parser.py:498-600) derives an option
// from a key: allow_redefinition_new for allow_redefinition, no_X for X,
// allow_X for disallow_X and disallow_X for allow_X, and show_X for hide_X.
// parse_section takes a derived spelling only when mypy has the option it
// derives, which the plugin does not hold; so the set holds every spelling
// the rules could give, and may hold one mypy reads as no option.
func mypySpellings(key string) []string {
	seen := map[string]bool{key: true}
	out := []string{key}
	for i := 0; i < len(out); i++ {
		for _, k := range mypyRespell(out[i]) {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// mypyRespell is each spelling one rule of parse_section ties to k.
func mypyRespell(k string) []string {
	var out []string
	if rest, ok := strings.CutPrefix(k, "no_"); ok {
		out = append(out, rest)
	} else {
		out = append(out, "no_"+k)
	}
	if rest, ok := strings.CutPrefix(k, "disallow"); ok {
		out = append(out, "allow"+rest)
	} else if strings.HasPrefix(k, "allow") {
		out = append(out, "dis"+k)
	}
	if rest, ok := strings.CutPrefix(k, "show_"); ok {
		out = append(out, "hide_"+rest)
	} else if rest, ok := strings.CutPrefix(k, "hide_"); ok {
		out = append(out, "show_"+rest)
	}
	switch k {
	case "allow_redefinition":
		out = append(out, "allow_redefinition_new")
	case "allow_redefinition_new":
		out = append(out, "allow_redefinition")
	}
	return out
}

// mypyRefuse refuses a key whose value mypy takes from a key other than
// the one asked for: a section that sets two spellings of one option, where
// the later wins; one that sets only another spelling, which mypy may
// invert; for a key the section leaves out, a strict that is set, which
// turns on a list of flags the plugin does not hold; and, for every key but
// strict, a strict in a per-module section (mypyModuleStrict). The key is
// lowered for an INI file, as configparser lowers an option's name.
func mypyRefuse(s spec, l lookup) error {
	d := l.chain[0]
	key := s.key
	if d.src.syntax == synINI {
		key = strings.ToLower(key)
	}
	if err := mypyModuleStrict(d, key); err != nil {
		return err
	}
	set := mypySet(d, key)
	if err := mypySpellingRefuse(s, d, key, set); err != nil {
		return err
	}
	return mypyValueRefuse(d, key, set)
}

// mypySpellingRefuse refuses key, as d's syntax spells it, when set, the
// first setting of each of its spellings in d, does not answer it: two
// spellings, another spelling, or none while strict is set.
func mypySpellingRefuse(s spec, d *doc, key string, set []hit) error {
	switch {
	case len(set) > 1:
		return fmt.Errorf("sets %s at line %d and %s at line %d, which mypy reads as one option, taking the later of them; the plugin does not say which", set[0].key[0], set[0].n.line, set[1].key[0], set[1].n.line)
	case len(set) == 1 && set[0].key[0] != key:
		return fmt.Errorf("sets %s at line %d, which mypy reads as the option of %s, inverted or not; ask for %s", set[0].key[0], set[0].n.line, s.key, set[0].key[0])
	case len(set) == 0:
		if found, _ := d.hits([]string{"strict"}, false); len(found) > 0 {
			return fmt.Errorf("sets strict at line %d and not %s, and strict turns on flags of mypy's own list, which the plugin does not hold", found[0].n.line, s.key)
		}
	}
	return nil
}

// mypyValueRefuse refuses the value of key when set, its one setting, is
// a value mypy does not take there (mypyTakers): parse_section prints the
// error of the key's conversion and goes on with the option's default,
// or with 3.10 for a python_version below it.
func mypyValueRefuse(d *doc, key string, set []hit) error {
	if len(set) != 1 {
		return nil
	}
	n := set[0].n
	text := n.shape == scalar && (d.src.syntax == synINI || n.kind == tomlString)
	if !mypyTakers[mypyKindOf(key)](n, text) {
		return fmt.Errorf("line %d: mypy does not take this value of %s, which its conversion of the option rejects: it prints an error and runs with the option's default, or with 3.10 for a python_version below it", n.line, key)
	}
	return nil
}

// mypySet is the first setting of each spelling of key that d sets.
func mypySet(d *doc, key string) []hit {
	var set []hit
	for _, k := range mypySpellings(key) {
		if found, _ := d.hits([]string{k}, false); len(found) > 0 {
			set = append(set, found[0])
		}
	}
	return set
}

// mypyModuleStrict refuses every key but strict when a per-module section
// of d, a [mypy-*] section or a table of [[tool.mypy.overrides]], sets
// strict. parse_config_file reads each such section after [mypy]'s updates
// are applied, and its strict sets mypy's global flags
// (config_parser.py:358-362), over what [mypy] sets.
func mypyModuleStrict(d *doc, key string) error {
	if key == "strict" {
		return nil
	}
	if n := mypyModuleStrictAt(d); n != nil {
		return fmt.Errorf("sets strict at line %d in a per-module section, which mypy applies to its global flags after [mypy], over what [mypy] sets; the plugin does not hold strict's list of flags", n.line)
	}
	return nil
}

// mypyCheck refuses a pyproject.toml whose tool.mypy mypy drops
// (mypyOverridesCheck) or fails on (mypyValuesCheck).
func mypyCheck(d *doc) error {
	if err := mypyOverridesCheck(d); err != nil {
		return err
	}
	top := d.root.at("tool", "mypy")
	if top == nil || top.shape != table {
		return nil
	}
	return mypyValuesCheck(top, d.root.at("tool", "mypy", "overrides"))
}

// mypyOverridesCheck refuses a pyproject.toml whose tool.mypy.overrides
// destructure_overrides (config_parser.py:447-492) raises at: one that is
// not an array of tables, such as a single [tool.mypy.overrides]; a table
// that names no module, or names it by other than a string or a list of
// strings; and two tables that name one module and set one key. mypy
// raises on the last only when the values differ under Python's !=, which
// the plugin does not hold, so it refuses equal values too. mypy prints
// the error, drops the file and reads the next one it looks for, so a
// value of this file would be a wrong one.
func mypyOverridesCheck(d *doc) error {
	o := d.root.at("tool", "mypy", "overrides")
	if o == nil {
		return nil
	}
	if o.shape != list {
		return fmt.Errorf("line %d: mypy drops a file whose tool.mypy.overrides is not an array, written [[tool.mypy.overrides]], and reads the next file it looks for", o.line)
	}
	set := map[string]int{} // module and key: the table that sets it, from 1
	for i, t := range o.items {
		modules, err := mypyOverrideModules(t)
		if err != nil {
			return err
		}
		if err := mypyOverrideConflict(set, o.items, i, modules); err != nil {
			return err
		}
	}
	return nil
}

// mypyOverrideModules are the modules a table of tool.mypy.overrides names
// in its module, a string or a list of strings. mypy refuses any other
// value, and would make mypy-1 of an item 1, as of "1".
func mypyOverrideModules(t *node) ([]string, error) {
	m := t.at("module")
	switch {
	case m == nil:
		return nil, fmt.Errorf("line %d: mypy drops a file with a [[tool.mypy.overrides]] table that names no module, and reads the next file it looks for", t.line)
	case m.shape == scalar && m.kind == tomlString:
		return []string{m.text}, nil
	case m.shape != list:
		return nil, fmt.Errorf("line %d: mypy drops a file with a [[tool.mypy.overrides]] module that is not a string or a list of strings, and reads the next file it looks for", m.line)
	}
	modules := make([]string, len(m.items))
	for i, item := range m.items {
		if item.shape != scalar || item.kind != tomlString {
			return nil, fmt.Errorf("line %d: the plugin refuses a [[tool.mypy.overrides]] module list with an item that is not a string, which mypy reads as the string str() writes", item.line)
		}
		modules[i] = item.text
	}
	return modules, nil
}

// mypyOverrideConflict refuses table i of tables when it sets a key, other
// than module, that an earlier table naming one of modules set too. set
// holds the table that set each module and key so far, counted from 1, and
// the keys of table i are added. The message counts the tables, as two
// tables of one inline array share a line.
func mypyOverrideConflict(set map[string]int, tables []*node, i int, modules []string) error {
	t := tables[i]
	for _, key := range t.keys {
		if key == "module" {
			continue
		}
		for _, m := range modules {
			at := m + "\x00" + key
			if first := set[at]; first != 0 && first != i+1 {
				return fmt.Errorf("line %d: tables %d and %d of tool.mypy.overrides name module %q and set %s, at lines %d and %d; mypy drops the file when the values differ, and the plugin does not compare them", t.field[key].line, first, i+1, m, key, tables[first-1].field[key].line, t.field[key].line)
			}
			set[at] = i + 1
		}
	}
	return nil
}

// mypyModuleStrictAt is the first strict of a per-module section of d,
// nil when there is none. An INI section takes it from DEFAULT too.
func mypyModuleStrictAt(d *doc) *node {
	var modules []*node
	if d.tree() {
		if o := d.root.at("tool", "mypy", "overrides"); o != nil && o.shape == list {
			modules = o.items
		}
	} else {
		for _, t := range d.below("mypy-") {
			modules = append(modules, t.node)
		}
	}
	for _, t := range modules {
		if n := d.get(t, []string{"strict"}); n != nil {
			return n
		}
	}
	return nil
}

// mypyPathKeys are the options parse_section passes to expand_path, which
// fails on a value that is not a string; mypyListKeys are those whose
// converter takes a list (config_parser.py:228-247).
var (
	mypyPathKeys = []string{"custom_typeshed_dir", "quickstart_file", "junit_xml", "cache_dir", "python_executable"}
	mypyListKeys = []string{
		"plugins", "always_true", "always_false", "untyped_calls_exclude", "enable_incomplete_feature",
		"disable_error_code", "enable_error_code", "package_root", "packages", "modules", "mypy_path",
		"files", "exclude", "module", "deprecated_calls_exclude",
	}
)

// mypyValuesCheck refuses a pyproject.toml with a value of [tool.mypy], or
// of a table of overrides, at which parse_section's conversion raises a
// TypeError, which it does not catch, so mypy fails (mypy 2.4.1, probed):
// a list or table at an option of type int, a date at one, a value other
// than a string at a path option, at num_workers one other than a string
// or an integer, at exclude a list item other than a string. The plugin
// does not hold which options are int, so it refuses wider: every date,
// every table, a list at an option whose converter takes none, and a list
// item other than a string anywhere. top is [tool.mypy], o its overrides.
func mypyValuesCheck(top, o *node) error {
	tables := []*node{top}
	if o != nil && o.shape == list {
		tables = append(tables, o.items...)
	}
	for _, t := range tables {
		for _, k := range t.keys {
			if n := t.field[k]; t != top || k != "overrides" {
				if !mypyTakes(k, n) {
					return fmt.Errorf("line %d: mypy fails on the value of %s, or the plugin refuses it as one mypy may fail on: a date, a table, a list where the option takes none, a list item that is not a string, or a value other than a string at a path option", n.line, k)
				}
			}
		}
	}
	return nil
}

// mypyTakes reports whether mypy converts n, the value of key, with no
// TypeError, as far as the plugin tells.
func mypyTakes(key string, n *node) bool {
	switch {
	case n.shape == table || n.kind == tomlDate:
		return false
	case n.shape == list:
		return slices.Contains(mypyListKeys, key) && allStrings(n.items)
	default:
		return mypyTakesScalar(key, n)
	}
}

// mypyTakesScalar reports whether mypy converts n, a scalar that is not a
// date, at key: num_workers takes a string or an integer, exclude and the
// path options a string, deprecated_calls_exclude and the options no
// configuration sets (mypyNone) none, any other option any scalar.
// deprecated_calls_exclude takes a list (list() of its default's type) and
// fails on a scalar that is not text, and reads text as its characters.
func mypyTakesScalar(key string, n *node) bool {
	switch kind := mypyKindOf(key); {
	case kind == mypyNone || kind == mypyListOnly:
		return false
	case key == "num_workers":
		return n.kind == tomlString || n.kind == tomlInt
	case key == "exclude" || slices.Contains(mypyPathKeys, key):
		return n.kind == tomlString
	default:
		return true
	}
}

// mypyKind is how parse_section (config_parser.py:498-600) converts an
// option's value: by the converter config_types names, or else by the type
// of the option's default in Options (mypy 2.4.1, options.py).
type mypyKind uint8

const (
	mypyAny       mypyKind = iota // str(), a path, or a key mypy does not know: any value
	mypyBool                      // convert_to_boolean, or getboolean in an INI file
	mypyInt                       // int()
	mypyText                      // str(), which writes a TOML boolean True
	mypyVersion                   // parse_version
	mypyFollow                    // check_follow_imports
	mypyJunit                     // check_junit_format
	mypyWorkers                   // parse_num_workers
	mypySplit                     // try_split in a TOML file, a comma split in an INI one
	mypyAllowList                 // untyped_calls_exclude: try_split, then validate_package_allow_list
	mypyListOnly                  // list(), which takes a list and reads text as its characters
	mypyNone                      // an option no configuration sets: dict() or set(), or one parse_section turns away
)

// mypyKinds are mypy's options by mypyKind, but for those of mypyAny.
var mypyKinds = func() map[string]mypyKind {
	groups := []struct {
		kind mypyKind
		keys []string
	}{
		{mypyBool, []string{
			"strict", "allow_redefinition_new",
			"allow_empty_bodies", "allow_redefinition", "allow_redefinition_old", "allow_untyped_globals", "bazel", "cache_fine_grained",
			"check_unreachable", "check_untyped_defs", "color_output", "debug_cache", "debug_serialize", "disable_bytearray_promotion",
			"disable_expression_cache", "disable_memoryview_promotion", "disallow_any_decorated", "disallow_any_explicit", "disallow_any_expr", "disallow_any_generics",
			"disallow_any_unimported", "disallow_incomplete_defs", "disallow_subclassing_any", "disallow_untyped_calls", "disallow_untyped_decorators", "disallow_untyped_defs",
			"dump_build_stats", "dump_deps", "dump_graph", "dump_inference_stats", "dump_type_stats", "error_summary",
			"exclude_gitignore", "explicit_package_bases", "export_ref_info", "export_types", "extra_checks", "fast_exit",
			"fast_module_lookup", "fine_grained_incremental", "fixed_format_cache", "follow_imports_for_stubs", "follow_untyped_imports", "hide_error_codes",
			"ignore_errors", "ignore_missing_imports", "ignore_missing_imports_per_module", "implicit_optional", "implicit_reexport", "include_docstrings",
			"incremental", "inspections", "install_types", "local_partial_types", "logical_deps", "mypyc",
			"mypyc_skip_c_generation", "namespace_packages", "native_parser", "non_interactive", "no_silence_site_packages", "no_site_packages",
			"old_type_inference", "pdb", "pos_only_special_methods", "preserve_asts", "pretty", "raise_exceptions",
			"report_deprecated_as_note", "reveal_verbose_types", "scripts_are_modules", "semantic_analysis_only", "show_absolute_path", "show_column_numbers",
			"show_error_code_links", "show_error_context", "show_error_end", "show_traceback", "skip_cache_mtime_checks", "skip_version_check",
			"sqlite_cache", "strict_bytes", "strict_concatenate", "strict_equality", "strict_equality_for_none", "strict_optional",
			"test_env", "use_builtins_fixtures", "use_fine_grained_cache", "warn_incomplete_stub", "warn_no_return", "warn_redundant_casts",
			"warn_return_any", "warn_unreachable", "warn_unused_configs", "warn_unused_ignores",
		}},
		{mypyInt, []string{"build_type", "many_errors_threshold", "sqlite_num_shards", "verbosity"}},
		{mypyText, []string{"custom_typing_module", "platform"}},
		{mypyVersion, []string{"python_version"}},
		{mypyFollow, []string{"follow_imports"}},
		{mypyJunit, []string{"junit_format"}},
		{mypyWorkers, []string{"num_workers"}},
		{mypySplit, []string{
			"plugins", "always_true", "always_false", "enable_incomplete_feature", "disable_error_code",
			"enable_error_code", "package_root", "packages", "modules", "mypy_path", "files", "exclude",
		}},
		{mypyAllowList, []string{"untyped_calls_exclude"}},
		{mypyListOnly, []string{"deprecated_calls_exclude"}},
		{mypyNone, []string{
			"cache_map", "report_dirs", "per_module_options", "_glob_options", "_unused_configs",
			"enabled_error_codes", "disabled_error_codes",
		}},
	}
	out := map[string]mypyKind{}
	for _, g := range groups {
		for _, k := range g.keys {
			out[k] = g.kind
		}
	}
	return out
}()

// mypyKindOf is how mypy converts key. A key that is no option, spelled
// as the inverse of one (mypyInverse), is a boolean when that option is,
// and else mypyNone, since mypy cannot invert it; any other key is
// mypyAny, a key mypy does not know, which it ignores and the plugin
// answers as written.
func mypyKindOf(key string) mypyKind {
	if kind, ok := mypyKinds[key]; ok {
		return kind
	}
	if kind, ok := mypyKinds[mypyInverse(key)]; ok {
		if kind == mypyBool {
			return mypyBool
		}
		return mypyNone
	}
	return mypyAny
}

// mypyInverse is the option parse_section inverts for key, a key that is
// no option: X for no_X, disallow_X for allow_X, allow_X for disallow_X,
// hide_X for show_X; "" for a key of none of these.
func mypyInverse(key string) string {
	switch {
	case strings.HasPrefix(key, "no_"):
		return key[3:]
	case strings.HasPrefix(key, "allow"):
		return "dis" + key
	case strings.HasPrefix(key, "disallow"):
		return key[3:]
	case strings.HasPrefix(key, "show_"):
		return "hide_" + key[5:]
	}
	return ""
}

// mypyTakers are, by mypyKind, whether its conversion takes n with no
// error and as written, where text is whether n is text: a TOML string or
// an INI value. A TOML float at python_version is refused, since str()
// writes 3.10 as 3.1, which mypy checks as 3.10.
var mypyTakers = [...]func(n *node, text bool) bool{
	mypyAny: func(*node, bool) bool { return true },
	mypyBool: func(n *node, text bool) bool {
		return n.kind == tomlBool || (text || n.kind == tomlInt) && mypyBoolText(n.text)
	},
	mypyInt:  func(n *node, text bool) bool { return n.kind == tomlInt || text && mypyIntText.MatchString(n.text) },
	mypyText: func(n *node, _ bool) bool { return n.kind != tomlBool },
	mypyVersion: func(n *node, text bool) bool {
		return text && mypyVersionText.MatchString(n.text)
	},
	mypyFollow: func(n *node, _ bool) bool {
		return n.shape == scalar && slices.Contains([]string{"normal", "silent", "skip", "error"}, n.text)
	},
	mypyJunit: func(n *node, _ bool) bool {
		return n.shape == scalar && slices.Contains([]string{"global", "per_file"}, n.text)
	},
	mypyWorkers: func(n *node, text bool) bool {
		return n.kind == tomlInt || text && (n.text == "auto" || mypyIntText.MatchString(n.text))
	},
	mypySplit:     func(n *node, text bool) bool { return n.shape == list || text },
	mypyAllowList: mypyAllowListTakes,
	mypyListOnly:  func(n *node, _ bool) bool { return n.shape == list },
	mypyNone:      func(*node, bool) bool { return false },
}

// mypyBoolText reports whether text, str() of a value or an INI value, is
// one of RawConfigParser.BOOLEAN_STATES once lowered. Only ASCII text is
// taken, as Python lowers some other letters into ASCII.
func mypyBoolText(text string) bool {
	return isASCII(text) && slices.Contains([]string{"1", "yes", "true", "on", "0", "no", "false", "off"}, strings.ToLower(text))
}

// mypyVersionText is a python_version parse_version takes as written: 3.x,
// x 10 or more (PYTHON3_VERSION_MIN), with no leading zero, which int()
// drops. mypy falls back to 3.10 below it, and 2.7 fails later.
var mypyVersionText = regexp.MustCompile(`^3\.[1-9][0-9]+$`)

// mypyIntText is the text the plugin takes for mypy's int(): ASCII digits
// with a minus sign or none, and no leading zero and no -0, which int()
// drops, so that 007 is not answered while mypy runs with 7. int() takes
// more, such as 1_0, white space and other digits, which the plugin
// refuses.
var mypyIntText = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)

// mypyAllowListTakes reports whether untyped_calls_exclude takes n: a list
// or text, none of whose entries holds a *, a / or a \, which
// validate_package_allow_list refuses.
func mypyAllowListTakes(n *node, text bool) bool {
	entries := n.items
	if !text && n.shape != list {
		return false
	}
	if text {
		entries = []*node{n}
	}
	return !slices.ContainsFunc(entries, func(e *node) bool { return strings.ContainsAny(e.text, `*/\`) })
}
