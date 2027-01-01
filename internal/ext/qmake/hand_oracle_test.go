package qmake

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// handCase is a project written by hand for the oracle: the .pro file, the
// variables it reads, and a .pri file b.pri, or "".
type handCase struct {
	pro  string
	vars []string
	pri  string
}

// handCases are the projects the review of #83 wrote by hand, each a form
// the generator of TestQmakeOracle does not draw: real variables under the
// default mkspec, qmake's own variables assigned, quotes of each kind, a
// # inside quotes, continued lines and scopes of each shape.
var handCases = map[string]handCase{
	"real_set":          {"TEMPLATE = app\nQT = core network\nCONFIG = c++17 warn_on\nDEFINES = A\nTARGET = t\nVERSION = 1.2.3\nSOURCES = m.cpp\n", []string{"QT", "CONFIG", "DEFINES", "TARGET", "VERSION", "SOURCES"}, ""},
	"real_add":          {"QT += network\nCONFIG += c++17\nDEFINES += A\n", []string{"QT", "CONFIG", "DEFINES"}, ""},
	"config_debug_rel":  {"CONFIG = debug release\n", []string{"CONFIG"}, ""},
	"config_add_dr":     {"CONFIG += debug release\n", []string{"CONFIG"}, ""},
	"config_dandr":      {"CONFIG += debug_and_release\n", []string{"CONFIG"}, ""},
	"qt_minus":          {"QT = core gui widgets\nQT -= gui\n", []string{"QT"}, ""},
	"lib_target":        {"TEMPLATE = lib\nCONFIG += plugin\nTARGET = foo\nVERSION = 2.0\n", []string{"TARGET", "VERSION", "CONFIG"}, ""},
	"lib_staticlib":     {"TEMPLATE = lib\nCONFIG = staticlib\nTARGET = foo\n", []string{"TARGET", "CONFIG"}, ""},
	"pwd_assigned":      {"PWD = foo\nX = $$PWD\n", []string{"X", "PWD"}, ""},
	"line_assigned":     {"_LINE_ = 5\nX = $$_LINE_\n", []string{"X"}, ""},
	"profile_assigned":  {"_PRO_FILE_ = z\nX = $$_PRO_FILE_\n", []string{"X"}, ""},
	"out_pwd_assigned":  {"OUT_PWD = z\nX = $$OUT_PWD\n", []string{"X"}, ""},
	"qmake_host":        {"QMAKE_HOST.os = z\nX = $$QMAKE_HOST.os\n", []string{"X"}, ""},
	"literal_hash":      {"LITERAL_HASH = z\nX = $$LITERAL_HASH\n", []string{"X"}, ""},
	"cont_nospace":      {"X = a\\\nb\n", []string{"X"}, ""},
	"cont_trailing_sp":  {"X = a \\ \nb\n", []string{"X"}, ""},
	"cont_comment_line": {"X = a \\\n# c\n  b\n", []string{"X"}, ""},
	"cont_blank_line":   {"X = a \\\n\nb = c\n", []string{"X", "b"}, ""},
	"double_eq":         {"X == a\n", []string{"X"}, ""},
	"eq_in_value":       {"X = a=b c\n", []string{"X"}, ""},
	"one_line_else":     {"unix { X = a } else { X = b }\n", []string{"X"}, ""},
	"single_quotes":     {"X = 'a b' c\n", []string{"X"}, ""},
	"mid_quotes":        {"X = a\"b c\"d\n", []string{"X"}, ""},
	"tab_sep":           {"X = a\tb\n", []string{"X"}, ""},
	"missing_include":   {"X = a\ninclude(missing.pri)\nX += b\n", []string{"X"}, ""},
	"exists_include":    {"X = a\nexists(b.pri): include(b.pri)\nX += c\n", []string{"X"}, "X = z\n"},
	"include_sets":      {"X = a\ninclude(b.pri)\nX += c\n", []string{"X"}, "X -= a\nX += z\n"},
	"self_ref":          {"X = a\nX += $$X\n", []string{"X"}, ""},
	"ref_then_change":   {"X = a\nY = $$X\nX = b\n", []string{"X", "Y"}, ""},
	"ref_braced_suffix": {"X = a\nY = $${X}b\n", []string{"Y"}, ""},
	"ref_dot":           {"X.y = a\nY = $$X.y\n", []string{"Y"}, ""},
	"ref_dot_after":     {"X = a\nY = $$X.\n", []string{"Y"}, ""},
	"star_eq_open":      {"CONFIG *= qt\n", []string{"CONFIG"}, ""},
	"minus_eq_open":     {"CONFIG -= qt\n", []string{"CONFIG"}, ""},
	"colon_value":       {"unix: X = a:b\n", []string{"X"}, ""},
	"colon_top_value":   {"X = a:b c\n", []string{"X"}, ""},
	"brace_after_eq":    {"X = a\nY {\n}\n", []string{"X"}, ""},
	"plus_no_space":     {"X=a\nX+=b\nX-=a\n", []string{"X"}, ""},
	"dollar_single":     {"X = a$b\n", []string{"X"}, ""},
	"var_with_minus":    {"X = a\nX-Y = b\n", []string{"X"}, ""},
	"scope_negation":    {"X = a\n!unix: X = b\n", []string{"X"}, ""},
	"scope_or":          {"X = a\nunix|win32: X += b\n", []string{"X"}, ""},
	"else_line":         {"X = a\nunix {\n  X = b\n}\nelse {\n  X = c\n}\n", []string{"X"}, ""},
	"else_colon":        {"X = a\nunix: X = b\nelse: X = c\n", []string{"X"}, ""},
	"error_scope":       {"X = a\nwin32: error(no)\nX += b\n", []string{"X"}, ""},
	"comment_in_quotes": {"X = \"a # b\" c\n", []string{"X"}, ""},
	"trailing_blank":    {"X = a   \n", []string{"X"}, ""},
	"no_trailing_nl":    {"X = a", []string{"X"}, ""},
	"utf8_bom":          {"\xef\xbb\xbfX = a\n", []string{"X"}, ""},
	"lower_true":        {"X = a\ntrue: X = b\n", []string{"X"}, ""},
	"assign_in_call":    {"X = a\nmessage($$X) {\n  X = b\n}\n", []string{"X"}, ""},
	"brace_open_line":   {"unix\n{\n  X = a\n}\n", []string{"X"}, ""},
	"op_spacing":        {"X += a\nX + = b\n", []string{"X"}, ""},
}

// TestQmakeOracleHandCases holds the plugin to each qmake ERRATA_QMAKE_ORACLE
// names over handCases, as TestQmakeOracle does: every literal value the
// plugin gives is in the list qmake -E prints, and a project qmake refuses
// is refused. Before the fixes of #83's review it failed on 'a b' and
// a"b c"d kept with their quotes, CONFIG = debug release giving debug, and
// $$_LINE_ and $$LITERAL_HASH taken from the project's assignment.
func TestQmakeOracleHandCases(t *testing.T) {
	tools := os.Getenv("ERRATA_QMAKE_ORACLE")
	if tools == "" {
		t.Skip("ERRATA_QMAKE_ORACLE names no qmake")
	}
	names := make([]string, 0, len(handCases))
	for n := range handCases {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, name := range names {
		c := handCases[name]
		for _, tool := range strings.Split(tools, ",") {
			got, err := runQmake(t, tool, c.pro, c.pri)
			for _, v := range c.vars {
				lits := literals(t, v, c.pro, c.pri)
				switch {
				case err != nil && len(lits) > 0:
					t.Errorf("%s, %s: %s refuses the project (%v) and errata gives %q", name, v, tool, err, lits)
				case err == nil && !within(lits, got[v]):
					t.Errorf("%s, %s, %s: errata's literal values %q, qmake %q", name, tool, v, lits, got[v])
				}
			}
		}
	}
}
