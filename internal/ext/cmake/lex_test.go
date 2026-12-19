package cmake

import (
	"strings"
	"testing"
)

// The lexer takes the argument forms CMake's lexer takes, legacy ones
// included, as the arguments CMake hands the command, and a comment
// that ends the file, a bracket comment at its start or an empty one.
// Planted breaks: checkBracketStart refusing a [ before other bytes;
// legacyQuote stopping at an escaped quote; add refusing an unquoted
// argument after a quoted one, or checking a bracket argument for a
// $NAME{} reference; badReference refusing an escaped $NAME{};
// argument searching for the closer before the opener; comment,
// bracketOpen and bracketEnd reading past the end of the file, before
// its start, or refusing an empty bracket comment.
func TestLexerTakesCMakesArgumentForms(t *testing.T) {
	for text, want := range map[string]string{
		"set(X [a)\n":             "set [a",
		"set(X [==x)\n":           "set [==x",
		"set(X a\"b c\"d)\n":      `set a"b c"d`,
		"set(X a\"b\\\"c\"d)\n":   `set a"b\"c"d`,
		"set(X a$(v)b)\n":         "set a$(v)b",
		"\xEF\xBB\xBFset(X 1)\n":  "set 1",
		"set(X 1)\r\n":            "set 1",
		"set(X (a) b)\n":          "set ( a ) b",
		"set(X \"a\"b)\n":         `set "a" b`,
		"set(X [[$FOO{x}]])\n":    "set [[$FOO{x}]]",
		"set(X \"a\\$FOO{b}\")\n": `set "a\$FOO{b}"`,
		"set([===[x]===] y)\n":    "set y",
		"#[[]]\nset(X 1)\n":       "set 1",
		"set(X 1)\n# c":           "set 1",
		"set(X 1)\n#":             "set 1",
		"set(X 1)\n#[":            "set 1",
		"set(X 1)\n#[==":          "set 1",
	} {
		invs, err := lex([]byte(text))
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		got := []string{invs[0].name}
		for _, a := range invs[0].args[1:] {
			got = append(got, text[a.tlo:a.thi])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %q, want %q", text, strings.Join(got, " "), want)
		}
	}
}

// The lexer refuses what CMake's lexer reads otherwise than errata, or
// refuses itself, with the reason. Planted breaks, each failing its row:
// checkBracketStart passing [= alone; legacyQuote passing a \ before a
// line end; legacyQuote passing a (; legacyQuote passing a quote no "
// closes; unquotedEscape passing a \ before a line end. A file that ends
// inside a name, an argument, a bracket, an escape or a $( is refused
// there, not read past its end. Planted breaks, each failing its row:
// invocation, unquoted, makeVar, argument, checkBracketStart,
// unquotedEscape and legacyQuote reading past the end; paren swapping
// the separations after ( and ); add passing a $NAME{} in a quoted
// argument; badReference reading only the first reference, or passing
// one after another byte; unquotedEscape and legacyQuote reading the
// byte before a CR; checkBracketStart passing [= before a blank;
// legacyQuote passing a LF.
func TestLexerRefusesWhatCMakeReadsOtherwise(t *testing.T) {
	for text, want := range map[string]string{
		"set(X [=)\n":                 "an argument of [ and = alone",
		"set(X a\"b\\\nc\")\n":        "a quote inside an unquoted argument that CMake's lexer reads otherwise",
		"set(X a\"b(c\"d)\n":          "a quote inside an unquoted argument that CMake's lexer reads otherwise",
		"set(X a\"bc":                 "a quote inside an unquoted argument that no \" closes",
		"set(X a\\\n)\n":              `a \ before a line end in an unquoted argument`,
		"set(X 1) # c\r":              "a CR that no LF follows",
		"1set(X)\n":                   "'1' where CMake's parser expects a command name",
		"set (X\n":                    "the command set without the )",
		"set\n(X)\n":                  "the command set without a ( after its name",
		"set":                         "the command set without a ( after its name",
		"set ":                        "the command set without a ( after its name",
		"set(X a":                     "the command set without the )",
		"set(X a$":                    "the command set without the )",
		"set(X $(abc":                 "the command set without the )",
		"set(X $(":                    "the command set without the )",
		"set(X [[":                    "a bracket that no ]] closes",
		"set(X (a)[[b]])\n":           "an argument that no blank parts from the one before it",
		"set(X \"$FOO{x}\")\n":        "a $NAME{} reference",
		"set(X \"a$FOO{b}\")\n":       "a $NAME{} reference",
		"set(X \"$ENV{a}$FOO{b}\")\n": "a $NAME{} reference",
		"set(X a\\":                   `a \ before a line end in an unquoted argument`,
		"set(X a\\\r\n)\n":            `a \ before a line end in an unquoted argument`,
		"set(X [==":                   "an argument of [ and = alone",
		"set(X [= a)\n":               "an argument of [ and = alone",
		"set(X a\"b\\":                "a quote inside an unquoted argument that CMake's lexer reads otherwise",
		"set(X a\"b\\\r":              "a quote inside an unquoted argument that CMake's lexer reads otherwise",
		"set(X a\"b\nc\")\n":          "a quote inside an unquoted argument that CMake's lexer reads otherwise",
	} {
		_, err := lex([]byte(text))
		if want == "" {
			if err != nil {
				t.Errorf("%q: %v, want no error", text, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error with %q", text, err, want)
		}
	}
}
