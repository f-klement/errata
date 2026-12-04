package pythontool

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The values a tool reads as other text than the file writes, beyond what
// expands names, each cited to the tool's source in tools.go. Each such
// value is not literal: errata returns the text the file writes, and a rule
// does not compare it as the tool's.

// coverageFiles are the options coverage reads as file paths, which
// process_file_value runs through expanduser: the "file" options of
// CONFIG_FILE_OPTIONS (config.py:420-475), and each list of [paths]
// (post_process).
var coverageFiles = []string{"run.data_file", "run.debug_file", "html.directory", "xml.output", "json.output", "lcov.output"}

// coverageExpands is what coverage expands in the value of key: $ in every
// value (substitute_variables), and ~ in a file option.
func coverageExpands(key string) string {
	for _, f := range coverageFiles {
		if key == f {
			return "$~"
		}
	}
	if strings.HasPrefix(key, "paths.") {
		return "$~"
	}
	return "$"
}

// pylintUnquoted are the options pylint takes the quotes off: those of
// type string and non_empty_string, through _unquote, and init-hook,
// which config_initialization.py unquotes before it runs it.
var pylintUnquoted = []string{
	"evaluation", "msg-template", "indent-string", "notes-rgx", "generated-members",
	"spelling-ignore-words", "spelling-ignore-comment-directives", "init-hook",
}

// pylintComputes reports whether pylint reads text otherwise: an item of a
// TOML list that holds a comma, since pylint joins the list with commas and
// splits it again, and a value of an option it unquotes that starts or ends
// with a quote, or is an item of a list, which pylint joins before it
// unquotes the whole.
func pylintComputes(key, text string, item bool) bool {
	if item && strings.Contains(text, ",") {
		return true
	}
	for _, k := range pylintUnquoted {
		if k == key {
			return item || quoted(text)
		}
	}
	return false
}

// isortComputes reports whether isort reads text otherwise: an item of a
// list with white space at its ends, which _as_list strips; an entry of a
// known_ setting that ends in / and does not start with one, which
// _abspaths joins to the file's directory; comment_prefix and indent with a
// quote at an end, which isort strips; and an indent of digits or tab,
// which isort turns into spaces or a tab.
func isortComputes(key, text string, item bool) bool {
	switch {
	case item && text != strings.TrimSpace(text):
		return true
	case strings.HasPrefix(key, "known_"):
		return isortJoined(text)
	case key == "comment_prefix":
		return quoted(text)
	case key == "indent":
		return quoted(text) || isortDigits(text) || strings.EqualFold(text, "tab")
	}
	return false
}

// isortDigits reports whether isort may read an indent as a count of
// spaces: settings.py takes str() of it, and when isdigit() is true, int()
// of it. isdigit() is true of digits beyond ASCII, such as ٤, so any text
// of numbers alone, Unicode's category N, counts, which holds every digit
// isdigit() takes.
func isortDigits(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsNumber(r) }) < 0
}

// isortBools are isort's settings of type bool, the fields of _Config
// (settings.py) annotated bool. _get_config_data passes a TOML boolean
// there as it is, and converts a value of any other setting to the
// setting's type, str() for text and for a setting isort does not know.
var isortBools = []string{
	"skip_gitignore", "no_sections", "length_sort", "length_sort_straight", "append_only",
	"reverse_relative", "force_single_line", "balanced_wrapping", "use_parentheses",
	"order_by_type", "atomic", "combine_as_imports", "combine_star", "include_trailing_comma",
	"from_first", "verbose", "quiet", "force_adds", "force_alphabetical_sort_within_sections",
	"force_alphabetical_sort", "force_sort_within_sections", "lexicographical",
	"group_by_package", "ignore_whitespace", "no_inline_sort", "ignore_comments",
	"case_sensitive", "ensure_newline_before_comments", "honor_noqa", "remove_redundant_aliases",
	"float_to_top", "filter_files", "color_output", "treat_all_comments_as_code",
	"dedup_headings", "only_sections", "only_modified", "combine_straight_imports",
	"auto_identify_namespace_packages", "follow_links", "indented_import_headings",
	"honor_case_in_force_sorted_sections", "sort_relative_in_force_sorted_sections",
	"overwrite_in_place", "reverse_sort", "star_first", "sort_reexports",
	"split_on_trailing_comma",
}

// isortStringifies reports whether isort reads a TOML boolean, date or time
// at key otherwise than as itself: every one but a boolean of a bool
// setting (isortBools), and every item of a list, which _as_list strips.
// isortCheck refuses a date or time at a bool setting, which _as_bool
// raises at.
func isortStringifies(key, _ string, item bool) bool {
	return item || !slices.Contains(isortBools, key)
}

// pylintStringifies is true: _parse_rich_type_value reads every TOML
// value, and every item of a list, through str().
func pylintStringifies(string, string, bool) bool { return true }

// pytestStringifies reports whether pytest reads a TOML boolean, date or
// time through str(): a scalar of [tool.pytest.ini_options], which
// make_scalar converts; [tool.pytest], pytest.toml and an item of a list
// keep their types.
func pytestStringifies(_, table string, item bool) bool {
	return table == "tool.pytest.ini_options" && !item
}

// isortJoined reports whether an entry of text, split as _as_list splits
// it at commas and line ends, is a relative path ending in /, which
// _abspaths joins to the directory of the file.
func isortJoined(text string) bool {
	for _, e := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		if e = strings.TrimSpace(e); strings.HasSuffix(e, "/") && !strings.HasPrefix(e, "/") {
			return true
		}
	}
	return false
}

// quoted reports whether text starts or ends with ' or ".
func quoted(text string) bool {
	return text != "" && (strings.ContainsAny(text[:1], `'"`) || strings.ContainsAny(text[len(text)-1:], `'"`))
}

// isortUnset is where isort takes a key from when the file it reads sets a
// profile and not the key: the profile's setting, merged under the file's
// (Config.__init__), or its default when the profile has none.
func isortUnset(s spec, chain []*doc) string {
	if s.key == "profile" {
		return ""
	}
	found, _ := chain[0].hits([]string{"profile"}, false)
	if len(found) == 0 || found[0].n.shape != scalar {
		return ""
	}
	return "; isort then takes it from the profile " + strconv.Quote(found[0].n.text) + ", or uses its default when that profile does not set it"
}
