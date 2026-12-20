package dotenv

import (
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// The cases below are ported from each loader's own test suite, at the
// release the dialect pins, under the loader's licence, which
// testdata/suites holds beside the fixtures copied from it. Where a case
// reads the process environment, errata reads the value as not literal,
// and the case says so with ~, the value as the file writes it.

// readKeys is what the dialect of spec reads from data, by key: the value,
// or ~ and the value as written when it is not literal; or the error under
// the key "error".
func readKeys(t *testing.T, spec, data string) map[string]string {
	t.Helper()
	r := ext.Extract(t, spec, accepttest.File("f", data))
	out := map[string]string{}
	if r.Error != nil {
		out["error"] = *r.Error
		return out
	}
	for _, v := range r.Values {
		if v.NotLiteral {
			out[*v.Key] = "~" + *v.Text
		} else {
			out[*v.Key] = *v.Text
		}
	}
	return out
}

// sameKeys fails the test unless got holds each key of want with its
// value, and, when all is true, no other key.
func sameKeys(t *testing.T, name string, got, want map[string]string, all bool) {
	t.Helper()
	for k, w := range want {
		if g, ok := got[k]; !ok || g != w {
			t.Errorf("%s: %s is %q (set: %v), want %q", name, k, g, ok, w)
		}
	}
	if all && len(got) != len(want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func fixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/suites/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// dotenv 16.6.1's tests/test-parse.js and tests/test-parse-multiline.js,
// over tests/.env and tests/.env-multiline, copied to testdata/suites/dotenv.
// Vite reads them the same, but for $MONGOLAB_PORT, which it expands.
// Planted breaks: nodeValueOf reading \n in single quotes; tail ending a
// comment after a quote; nodeSeparator taking no white space before =;
// nodeValueOf reading \r in double quotes as a LF.
func TestNodeReadsDotenvsOwnFixtures(t *testing.T) {
	parse := map[string]string{
		"BASIC": "basic", "AFTER_LINE": "after_line", "EMPTY": "", "EMPTY_SINGLE_QUOTES": "", "EMPTY_DOUBLE_QUOTES": "",
		"EMPTY_BACKTICKS": "", "SINGLE_QUOTES": "single_quotes", "SINGLE_QUOTES_SPACED": "    single quotes    ",
		"DOUBLE_QUOTES": "double_quotes", "DOUBLE_QUOTES_SPACED": "    double quotes    ",
		"DOUBLE_QUOTES_INSIDE_SINGLE":         `double "quotes" work inside single quotes`,
		"DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET": "{ port: $MONGOLAB_PORT}",
		"SINGLE_QUOTES_INSIDE_DOUBLE":         "single 'quotes' work inside double quotes",
		"BACKTICKS_INSIDE_SINGLE":             "`backticks` work inside single quotes",
		"BACKTICKS_INSIDE_DOUBLE":             "`backticks` work inside double quotes",
		"BACKTICKS":                           "backticks", "BACKTICKS_SPACED": "    backticks    ",
		"DOUBLE_QUOTES_INSIDE_BACKTICKS":            `double "quotes" work inside backticks`,
		"SINGLE_QUOTES_INSIDE_BACKTICKS":            "single 'quotes' work inside backticks",
		"DOUBLE_AND_SINGLE_QUOTES_INSIDE_BACKTICKS": `double "quotes" and single 'quotes' work inside backticks`,
		"EXPAND_NEWLINES":                           "expand\nnew\nlines", "DONT_EXPAND_UNQUOTED": `dontexpand\nnewlines`,
		"DONT_EXPAND_SQUOTED": `dontexpand\nnewlines`, "INLINE_COMMENTS": "inline comments",
		"INLINE_COMMENTS_SINGLE_QUOTES": "inline comments outside of #singlequotes",
		"INLINE_COMMENTS_DOUBLE_QUOTES": "inline comments outside of #doublequotes",
		"INLINE_COMMENTS_BACKTICKS":     "inline comments outside of #backticks",
		"INLINE_COMMENTS_SPACE":         "inline comments start with a", "EQUAL_SIGNS": "equals==",
		"RETAIN_INNER_QUOTES": `{"foo": "bar"}`, "RETAIN_INNER_QUOTES_AS_STRING": `{"foo": "bar"}`,
		"RETAIN_INNER_QUOTES_AS_BACKTICKS": `{"foo": "bar's"}`, "TRIM_SPACE_FROM_UNQUOTED": "some spaced out string",
		"USERNAME": "therealnerdybeast@example.tld", "SPACED_KEY": "parsed",
	}
	sameKeys(t, "parse.env", readKeys(t, `{"dialect": "node"}`, fixture(t, "dotenv/parse.env")), parse, true)
	viteParse := map[string]string{}
	for k, v := range parse {
		viteParse[k] = v
	}
	viteParse["DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET"] = "~{ port: $MONGOLAB_PORT}"
	sameKeys(t, "parse.env, vite", readKeys(t, `{"dialect": "vite"}`, fixture(t, "dotenv/parse.env")), viteParse, true)
	sameKeys(t, "multiline.env", readKeys(t, `{"dialect": "node"}`, fixture(t, "dotenv/multiline.env")), map[string]string{
		"BASIC": "basic", "SPACED_KEY": "parsed", "MULTI_DOUBLE_QUOTED": "THIS\nIS\nA\nMULTILINE\nSTRING",
		"MULTI_SINGLE_QUOTED": "THIS\nIS\nA\nMULTILINE\nSTRING", "MULTI_BACKTICKED": "THIS\nIS\nA\n\"MULTILINE'S\"\nSTRING",
		"MULTI_PEM_DOUBLE_QUOTED": "-----BEGIN PUBLIC KEY-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAnNl1tL3QjKp3DZWM0T3u\n" +
			"LgGJQwu9WqyzHKZ6WIA5T+7zPjO1L8l3S8k8YzBrfH4mqWOD1GBI8Yjq2L1ac3Y/\nbTdfHN8CmQr2iDJC0C6zY8YV93oZB3x0zC/LPbRYpF8f6OqX1lZj5vo2zJZy4fI/\n" +
			"kKcI5jHYc8VJq+KCuRZrvn+3V+KuL9tF9v8ZgjF2PZbU+LsCy5Yqg1M8f5Jp5f6V\nu4QuUoobAgMBAAE=\n-----END PUBLIC KEY-----",
	}, false)
	// Not the suite's, read with dotenv 16.6.1 itself: \r in " is a CR.
	sameKeys(t, "a CR", readKeys(t, `{"dialect": "node"}`, `A="x\ry"`), map[string]string{"A": "x\ry"}, true)
	// test-parse.js: each line end.
	for _, data := range []string{"SERVER=localhost\rPASSWORD=password\rDB=tests\r", "SERVER=localhost\nPASSWORD=password\nDB=tests\n", "SERVER=localhost\r\nPASSWORD=password\r\nDB=tests\r\n"} {
		sameKeys(t, data, readKeys(t, `{"dialect": "node"}`, data), map[string]string{"SERVER": "localhost", "PASSWORD": "password", "DB": "tests"}, true)
	}
}

// dotenv-expand 11.0.7's tests/main.js, over tests/.env.test, copied to
// testdata/suites/dotenv-expand. A reference to UNDEFINED reads the
// environment, so its value is not literal, where the suite reads it with
// an empty one. The suite expands with config({processEnv: {}}), or with no
// config, so process.env does not hold the file's keys; errata reads the
// file as config() leaves it, with process.env holding them, which
// dotenv-expand reads first: a key that names itself, EXPAND_SELF, keeps
// its value as written, where the suite reads "" or its default. Planted breaks: replace not interpolating a default that
// starts with $; interpolate leaving \$ escaped; expandNode reading the
// running value where process.env's is the parse's.
func TestExpandReadsDotenvExpandsFixture(t *testing.T) {
	got := readKeys(t, `{"dialect": "node", "expand": true}`, fixture(t, "dotenv-expand/test.env"))
	sameKeys(t, "test.env", got, map[string]string{
		"BASIC_EXPAND": "basic", "MACHINE_EXPAND": "machine_env", "ESCAPED_EXPAND": "$ESCAPED",
		"EXPAND_DEFAULT": "machine_env", "EXPAND_DEFAULT_NESTED": "machine_env", "EXPAND_DEFAULT_NESTED2": "machine_env",
		"EXPAND_DEFAULT_NESTED_TWICE":       "~${UNDEFINED:-${MACHINE}${UNDEFINED:-default}}",
		"EXPAND_DEFAULT_SPECIAL_CHARACTERS": "machine_env", "EXPAND_DEFAULT_SPECIAL_CHARACTERS2": "machine_env",
		"UNDEFINED_EXPAND": "~$UNDEFINED", "UNDEFINED_EXPAND_DEFAULT": "~${UNDEFINED:-default}",
		"MONGOLAB_URI":                    "mongodb://username:password@abcd1234.mongolab.com:12345/heroku_db",
		"MONGOLAB_URI_RECURSIVELY":        "mongodb://username:password@abcd1234.mongolab.com:12345/heroku_db",
		"NO_CURLY_BRACES_URI":             "mongodb://username:password@abcd1234.mongolab.com:12345/heroku_db",
		"NO_CURLY_BRACES_URI_RECURSIVELY": "mongodb://username:password@abcd1234.mongolab.com:12345/heroku_db",
		"POSTGRESQL.MAIN.USER":            "postgres", "DOLLAR": "$", "ONETWO": "onetwo", "ONETWO_SIMPLE": "onetwo",
		"ONETWO_SIMPLE2": "onetwo", "ONETWO_SUPER_SIMPLE": "onetwo", "TWO_DOLLAR_SIGNS": "~abcd$$1234",
		"DONT_CHOKE1": ".kZh`>4[,[DDU-*Jt+[;8-,@K=,9%;F9KsoXqOE)gpG^X!{)Q+/9Fc(QF}i[NEi!",
		"DONT_CHOKE2": "=;+=CNy3)-D=zI6gRP2w$B@0K;Y]e^EFnCmx$Dx?;.9wf-rgk1BcTR0]JtY<S:b_",
		"DOMAIN":      "https://something", "EXPAND_SELF": "$EXPAND_SELF",
		"PASSWORD_EXPAND": "password", "PASSWORD_EXPAND_SIMPLE": "password", "PASSWORD_EXPAND_NESTED": "password",
		"PASSWORD_EXPAND_NESTED_NESTED": "password",
	}, false)
	// main.js, one parsed object each.
	for data, want := range map[string]map[string]string{
		"INLINE_ESCAPED_EXPAND=pa\\$\\$word\n": {"INLINE_ESCAPED_EXPAND": "pa$$word"},
		"INLINE_ESCAPED_EXPAND_BCRYPT=\\$2b\\$10\\$OMZ69gxxsmRgwAt945WHSujpr/u8ZMx.xwtxWOCMkeMW7p3XqKYca\n": {
			"INLINE_ESCAPED_EXPAND_BCRYPT": "$2b$10$OMZ69gxxsmRgwAt945WHSujpr/u8ZMx.xwtxWOCMkeMW7p3XqKYca"},
		"PARAM1=42\nMIXED_VALUES=\\$this$PARAM1\\$is${PARAM1}\n":           {"MIXED_VALUES": "$this42$is42"},
		"BASIC=basic\nBASIC_EXPAND=${BASIC}\nBASIC_EXPAND_SIMPLE=$BASIC\n": {"BASIC_EXPAND": "basic", "BASIC_EXPAND_SIMPLE": "basic"},
		// Not the suite's, read with dotenv-expand 11.0.7 itself: a default
		// that starts with $, after a key the file sets empty; and
		// process.env holding A's value as dotenv parsed it, which D then
		// reads again, where A's running value is $C.
		"A=\nC=c\nB=${A:-${C}}\n":               {"B": "c"},
		"A=$B\nB=$C\nC=c\nD=$A\n":               {"A": "$C", "D": "c"},
		"EXPAND_SELF=${EXPAND_SELF:-default}\n": {"EXPAND_SELF": "${EXPAND_SELF:-default}"},
	} {
		sameKeys(t, data, readKeys(t, `{"dialect": "node", "expand": true}`, data), want, false)
	}
}

// ruby's dotenv 3.2.0's spec/dotenv/parser_spec.rb, each case's string, and
// spec/fixtures, copied to testdata/suites/ruby-dotenv. A case that sets
// ENV reads as not literal; one that runs a $(command) is not ported but
// for its escaped form, since the plugin runs nothing and marks the value
// not literal (TestRubyNeverRunsACommand). Planted breaks: rubyNewlines
// reading \n as a line end whatever the mode; rubyUnescape dropping the \
// before $; rubyVariables reading a name the file does not set as "",
// literal.
func TestRubyReadsItsSpecs(t *testing.T) {
	for data, want := range map[string]map[string]string{
		"FOO=bar":                              {"FOO": "bar"},
		"FOO= bar":                             {"FOO": "bar"},
		"FOO=bar\\ bar":                        {"FOO": "bar bar"},
		"FOO =bar":                             {"FOO": "bar"},
		"  FOO=bar":                            {"FOO": "bar"},
		"FOO=bar  ":                            {"FOO": "bar"},
		`FOO="bar"`:                            {"FOO": "bar"},
		`FOO="bar"  `:                          {"FOO": "bar"},
		"FOO='bar'":                            {"FOO": "bar"},
		"FOO='bar'  ":                          {"FOO": "bar"},
		`FOO="escaped\"bar"`:                   {"FOO": `escaped"bar`},
		"FOO=":                                 {"FOO": ""},
		"FOO=test\nBAR=$FOO":                   {"FOO": "test", "BAR": "test"},
		"FOO=test\nBAR=${FOO}bar":              {"FOO": "test", "BAR": "testbar"},
		"BAR=$FOO":                             {"BAR": "~$FOO"},
		"FOO=test\nBAR=\"quote $FOO\"":         {"FOO": "test", "BAR": "quote test"},
		"BAR='quote $FOO'":                     {"BAR": "quote $FOO"},
		`FOO="foo\$BAR"`:                       {"FOO": "foo$BAR"},
		`FOO="foo\${BAR}"`:                     {"FOO": "foo${BAR}"},
		"FOO=test\nBAR=\"foo\\${FOO} ${FOO}\"": {"FOO": "test", "BAR": "foo${FOO} test"},
		"OPTION_A: 1":                          {"OPTION_A": "1"},
		"export OPTION_A=2":                    {"OPTION_A": "2"},
		"OPTION_A=2\nexport OPTION_A":          {"OPTION_A": "2"},
		`FOO="bar\nbaz"`:                       {"FOO": `~bar\nbaz`},
		"DOTENV_LINEBREAK_MODE=legacy\nFOO=\"bar\\nbaz\\rfizz\"": {"DOTENV_LINEBREAK_MODE": "legacy", "FOO": "bar\nbaz\rfizz"},
		"DOTENV_LINEBREAK_MODE=strict\nFOO=\"bar\\nbaz\"":        {"DOTENV_LINEBREAK_MODE": "strict", "FOO": `bar\nbaz`},
		"FOO.BAR=foobar":                   {"FOO.BAR": "foobar"},
		"foo=bar ":                         {"foo": "bar"},
		"\n \t  \nfoo=bar\n \nfizz=buzz":   {"foo": "bar", "fizz": "buzz"},
		"FOO=\"a\n\nb\n\nc\"":              {"FOO": "a\n\nb\n\nc"},
		"foo=bar # this is foo":            {"foo": "bar"},
		`foo="bar#baz" # comment`:          {"foo": "bar#baz"},
		`foo= "bar#baz" # comment`:         {"foo": "bar#baz"},
		"\n\n\n # HERE GOES FOO \nfoo=bar": {"foo": "bar"},
		"# HELLO=world\n":                  {},
		"# Uncomment to activate:\n":       {},
		"DATABASE_PASSWORD=\nDATABASE_USERNAME=root\nDATABASE_HOST=/tmp/mysql.sock": {"DATABASE_PASSWORD": "", "DATABASE_USERNAME": "root", "DATABASE_HOST": "/tmp/mysql.sock"},
		`foo="ba#r"`:   {"foo": "ba#r"},
		"foo='ba#r'":   {"foo": "ba#r"},
		`foo="ba#r"  `: {"foo": "ba#r"},
		"OPTION_A=first line\nexport OPTION_B='line 1\nline 2\nline 3'\nOPTION_C=\"last line\"\nOPTION_ESCAPED='line one\nthis is \\'quoted\\'\none more line'": {
			"OPTION_A": "first line", "OPTION_B": "line 1\nline 2\nline 3", "OPTION_C": "last line", "OPTION_ESCAPED": "line one\nthis is \\'quoted\\'\none more line"},
		"OPTION_A=first line\nexport OPTION_B=\"line 1\nline 2\nline 3\"\nOPTION_C=\"last line\"\nOPTION_ESCAPED=\"line one\nthis is \\\"quoted\\\"\none more line\"": {
			"OPTION_A": "first line", "OPTION_B": "line 1\nline 2\nline 3", "OPTION_C": "last line", "OPTION_ESCAPED": "line one\nthis is \"quoted\"\none more line"},
		`echo=escaped-\$(echo hello)`: {"echo": "escaped-$(echo hello)"},
		"FOO=bar\rbaz=fbb":            {"FOO": "bar", "baz": "fbb"},
		"FOO=bar\r\nbaz=fbb":          {"FOO": "bar", "baz": "fbb"},
		`FOO="bar\rbaz"`:              {"FOO": `~bar\rbaz`},
		"FOO=\"bar\\$ \\$\\$\"":       {"FOO": "bar$ $$"},
		"FOO=\"bar $ \"":              {"FOO": "bar $ "},
	} {
		sameKeys(t, data, readKeys(t, `{"dialect": "ruby"}`, data), want, true)
	}
	for name, want := range map[string]map[string]string{
		"plain.env":    {"PLAIN": "true", "OPTION_A": "1", "OPTION_B": "2", "OPTION_C": "3", "OPTION_D": "4", "OPTION_E": "5"},
		"quoted.env":   {"QUOTED": "true", "OPTION_A": "1", "OPTION_B": "2", "OPTION_C": "", "OPTION_D": `\n`, "OPTION_E": "1", "OPTION_F": "2", "OPTION_G": "", "OPTION_H": `~\n`},
		"exported.env": {"OPTION_A": "2", "OPTION_B": `\n`},
		"bom.env":      {"BOM": "UTF-8"},
		"yaml.env":     {"OPTION_A": "1", "OPTION_B": "2", "OPTION_C": "", "OPTION_D": `\n`},
	} {
		sameKeys(t, name, readKeys(t, `{"dialect": "ruby"}`, fixture(t, "ruby-dotenv/"+name)), want, true)
	}
	// "ignores lines that are not variable assignments": ruby's dotenv
	// skips the line, and the plugin refuses the file.
	if got := readKeys(t, `{"dialect": "ruby"}`, "lol$wut"); !strings.Contains(got["error"], "skips this line") {
		t.Errorf("lol$wut: got %q", got)
	}
}

// Ruby's dotenv runs each $(command) it finds in a value, after it reads
// the references in the command. The plugin runs none: the value is not
// literal, written as the file writes it. Planted break: rubyCommands
// passing a command.
func TestRubyNeverRunsACommand(t *testing.T) {
	sameKeys(t, "commands", readKeys(t, `{"dialect": "ruby"}`, "A=$(x)\nB=\"a $(b (c)) d\"\nC=\\$(x)\nD=$(\nE=$()\nF='$(x)'\n"), map[string]string{
		"A": "~$(x)", "B": "~a $(b (c)) d", "C": "$(x)", "D": "$(", "E": "$()", "F": "$(x)",
	}, true)
}

// python-dotenv 1.0.1's tests/test_parser.py, each case of
// test_parse_stream, and tests/test_main.py's interpolation cases; the
// licence is in testdata/suites/python-dotenv. A key with no value has
// none, which load_dotenv does not set: the plugin reads it as "", not
// literal. Planted breaks: pyCommentAt cutting at a # with no white space
// before it; pyDecode reading the escapes of a double quoted value in a
// single quoted one; key reading no quoted key.
func TestPythonReadsItsParserCases(t *testing.T) {
	for data, want := range map[string]map[string]string{
		"":                                      {},
		"a=b":                                   {"a": "b"},
		"'a'=b":                                 {"a": "b"},
		"[=b":                                   {"[": "b"},
		" a = b ":                               {"a": "b"},
		"export a=b":                            {"a": "b"},
		" export 'a'=b":                         {"a": "b"},
		"# a=b":                                 {},
		"a=b#c":                                 {"a": "b#c"},
		"a=b #c":                                {"a": "b"},
		"a=b\t#c":                               {"a": "b"},
		"a=b c":                                 {"a": "b c"},
		"a=b\tc":                                {"a": "b\tc"},
		"a=b  c":                                {"a": "b  c"},
		"a=b\u00a0 c":                           {"a": "b\u00a0 c"},
		"a=b c ":                                {"a": "b c"},
		"a='b c '":                              {"a": "b c "},
		`a="b c "`:                              {"a": "b c "},
		"export export_a=1":                     {"export_a": "1"},
		"export port=8000":                      {"port": "8000"},
		"a=\"b\nc\"":                            {"a": "b\nc"},
		"a='b\nc'":                              {"a": "b\nc"},
		`a="b\nc"`:                              {"a": "b\nc"},
		`a='b\nc'`:                              {"a": `b\nc`},
		`a="b\"c"`:                              {"a": `b"c`},
		`a='b\'c'`:                              {"a": "b'c"},
		"a=à":                                   {"a": "à"},
		`a="à"`:                                 {"a": "à"},
		"no_value_var":                          {"no_value_var": "~"},
		"a=b\nc=d":                              {"a": "b", "c": "d"},
		"a=b\rc=d":                              {"a": "b", "c": "d"},
		"a=b\r\nc=d":                            {"a": "b", "c": "d"},
		"a=\nb=c":                               {"a": "", "b": "c"},
		"\n\n":                                  {},
		"a=b\n\n":                               {"a": "b"},
		"a=b\n\nc=d":                            {"a": "b", "c": "d"},
		"# comment\na=\"b\nc\"\nd=e\n":          {"a": "b\nc", "d": "e"},
		"a=b\n# comment 1":                      {"a": "b"},
		"# comment 1\n# comment 2":              {},
		"uglyKey[%$=\"S3cr3t_P4ssw#rD\" #\na=b": {"uglyKey[%$": "S3cr3t_P4ssw#rD", "a": "b"},
		// test_main.py, test_dotenv_values_string_io. A case that sets the
		// environment, and one that reads it, is not literal here.
		"a=$b":                     {"a": "$b"},
		"a=${b}":                   {"a": "~${b}"},
		"a=${b:-d}":                {"a": "~${b:-d}"},
		"b=c\na=${b}":              {"a": "c", "b": "c"},
		`a="${b}"`:                 {"a": "~${b}"},
		"a='${b}'":                 {"a": "~${b}"},
		"a=x${b}y":                 {"a": "~x${b}y"},
		"a=${a}":                   {"a": "~${a}"},
		"a=${a:-c}":                {"a": "~${a:-c}"},
		"a=${b}${b}":               {"a": "~${b}${b}"},
		"a=b\na=c\nd=${a}":         {"a": "c", "d": "c"},
		"a=b\nc=${a}\nd=e\nc=${d}": {"a": "b", "c": "e", "d": "e"},
	} {
		sameKeys(t, data, readKeys(t, `{"dialect": "python"}`, data), want, true)
	}
	for data, want := range map[string]map[string]string{
		"a: b":      {"error": "f:1: python-dotenv skips this line"},
		"a=\"\nb=c": {"error": "f:1: python-dotenv skips this line"},
	} {
		got := readKeys(t, `{"dialect": "python"}`, data)
		if !strings.HasPrefix(got["error"], want["error"]) {
			t.Errorf("%q: got %q, want %q", data, got, want)
		}
	}
	// test_main.py: interpolate=False reads each value as written.
	sameKeys(t, "raw", readKeys(t, `{"dialect": "python", "expand": false}`, "b=c\na=${b}\n"), map[string]string{"a": "${b}", "b": "c"}, true)
}

// Rows no suite holds, each read with the pinned loader itself: dotenv
// 16.6.1 for node, Vite 7.3.8 for vite, python-dotenv 1.0.1 for python
// and ruby dotenv 3.2.0 for ruby. A byte order mark is white space to
// JavaScript's \s, so node and Vite read the key after it, and python
// keeps it in the key. Ruby's [A-Z0-9_] under /i matches the KELVIN SIGN
// and the LONG S too, so a name with one reads the environment, and no
// other rune past ASCII: the gem reads $A then é as 1é. Planted breaks:
// closingQuote reading the byte after a quote for its backslash;
// splitExpression taking :+ for +; node's export taking only a space
// after it; python's skipExport crossing a line end; rubyReference
// reading only [A-Za-z0-9_]; rubyNameRune taking any rune past ASCII;
// rubyNewlines reading a mode the environment sets. lastClosing taking the opening quote for the closing one is
// caught by A= before a line of a lone quote, in
// TestAFileTheLoaderSkipsALineOfIsRefused.
func TestRowsReadWithTheLoadersThemselves(t *testing.T) {
	node := map[string]map[string]string{
		// The first quote has a comment after it, but the regular
		// expression is greedy and \" lets it run on to the last.
		`A="a\" # c"` + "\n": {"A": `a\" # c`},
		// A lone quote is no quoted value: the unquoted branch takes it.
		"A=\"\n":        {"A": `"`},
		"A=\"x\n":       {"A": `"x`},
		"A='a' b'":      {"A": "a' b"},
		"export\tA=1\n": {"A": "1"},
		"\ufeffA=1\n":   {"A": "1"},
	}
	for in, want := range node {
		sameKeys(t, in, readKeys(t, `{"dialect": "node"}`, in), want, true)
	}
	sameKeys(t, "a BOM, vite", readKeys(t, `{"dialect": "vite"}`, "\ufeffA=1\n"), map[string]string{"A": "1"}, true)
	python := map[string]map[string]string{
		"export\nA=1\n": {"export": "~", "A": "1"},
		"\ufeffA=1\n":   {"\ufeffA": "1"},
	}
	for in, want := range python {
		sameKeys(t, in, readKeys(t, `{"dialect": "python"}`, in), want, true)
	}
	ruby := map[string]map[string]string{
		"K=1\nA=$\u212a\n":                        {"K": "1", "A": "~$\u212a"},
		"A=1\nB=$A\u212a\n":                       {"A": "1", "B": "~$A\u212a"},
		"s=1\nA=${\u017f}\n":                      {"s": "1", "A": "~${\u017f}"},
		"A=1\nB=$A\u00e9\n":                       {"A": "1", "B": "1\u00e9"},
		"DOTENV_LINEBREAK_MODE=$X\nA=\"a\\nb\"\n": {"DOTENV_LINEBREAK_MODE": "~$X", "A": "~a\\nb"},
	}
	for in, want := range ruby {
		sameKeys(t, in, readKeys(t, `{"dialect": "ruby"}`, in), want, true)
	}
	vite := map[string]map[string]string{
		"A=x\nC=${A:+p}\nD=${A:-q}\nE=${A+r}\n": {"A": "x", "C": "p", "D": "x", "E": "r"},
		"A=\nB=${A:-d}\nC=${A:+p}\n":            {"A": "", "B": "d", "C": ""},
	}
	for in, want := range vite {
		sameKeys(t, in, readKeys(t, `{"dialect": "vite"}`, in), want, false)
	}
}

// The white space sets end where their tables do: U+2000 to U+200A are
// in, the runes either side are out. Planted break: isJSSpace taking
// U+200B.
func TestTheSpaceRangesEndAtTheirLastRune(t *testing.T) {
	for r, want := range map[rune]bool{0x1fff: false, 0x2000: true, 0x2005: true, 0x200a: true, 0x200b: false} {
		if isJSSpace(r) != want || isPySpace(r) != want {
			t.Errorf("U+%04X: JavaScript %v, Python %v, want %v", r, isJSSpace(r), isPySpace(r), want)
		}
	}
}
