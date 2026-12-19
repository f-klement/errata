package meson

import (
	"strings"
	"testing"
)

// The parser takes every form of Meson's grammar the kind meets, and
// records each call with what it stands under, and each top level line
// that is not one plain call as a looseStatement. Planted breaks, each
// failing its row: ifblock skipping else; foreachblock taking one name
// alone; keyValues taking no second pair; indexCall taking no ]; line
// taking a call inside an expression for a plain call.
func TestParserTakesMesonsGrammar(t *testing.T) {
	for text, want := range map[string]string{
		"if a\n f()\nelif b\n g()\nelse\n h()\nendif\n":         "(statement): f:inside if g:inside if h:inside if",
		"foreach k, v : {'a': 1, 'b': x()}\n f()\nendforeach\n": "(statement): x: f:inside foreach",
		"x = a[f()][0]\n":                               "f: (statement):",
		"x = (f() + 1) * -2 % 3\n":                      "f: (statement):",
		"x = a.b(f()).c()\n":                            "f: (statement):",
		"x = not a in b or f() != 2 and g() not in c\n": "f:after or g:after or (statement):",
		"x += 0b101 + 0o17 + 0x1F + 0\n":                "(statement):",
		"x = f(\\\n 1) # c\n":                           "f: (statement):",
		"x = f( \\ # c\n 1)\n":                          "f: (statement):",
		"x = {}\n":                                      "(statement):",
		"f(1)\ng(f())\n":                                "f: f: g:",
		"f().g()\n":                                     "f: (statement):",
		"continue\nbreak\n":                             "(statement): (statement):",
	} {
		calls, err := parse([]byte(text))
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		var got []string
		for _, c := range calls {
			got = append(got, c.name+":"+c.under)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %q, want %q", text, strings.Join(got, " "), want)
		}
	}
}

// A file Meson's parser refuses is an error naming what the parser
// expected and what it found, at its offset. Planted breaks, each failing
// its row: unexpected naming no token it found; keyValues passing a key
// with no value; continued passing a \ before other text; maybeCall
// passing a call of a string; enter passing any depth.
func TestParserRefusesWhatMesonRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"if a\n f()\n":                       "expects endif here and finds the end of the file",
		"x = f(1\n":                          "expects ) here and finds the end of the file",
		"x = [1, 2 3]\n":                     `expects ] here and finds "3"`,
		"x = f(1) y\n":                       `expects the end of the file here and finds "y"`,
		"x = f(1 " + strings.Repeat("a", 50): `finds "` + strings.Repeat("a", 40) + `..."`,
		"x = {'a'}\n":                        "a dictionary entry that is no key: value pair",
		"x = 1 \\ y\n":                       `a \ that continues no line`,
		"x = 'a'(1)\n":                       "a call of something other than a plain name",
		"x = a.'b'()\n":                      "a method name that is no plain name",
		"x = f('a': 1)\n":                    "a keyword argument whose name is no plain name",
		"x = [a: 1]\n":                       "an array that holds a keyword argument",
		"foreach 1 : a\nendforeach\n":        "expects a name here",
		"x = a[1\n":                          "expects ] here",
		"x = $\n":                            `'$', which Meson's lexer does not read outside a string`,
		"x = (1\n":                           "expects ) here",
		"x = {'a': 1\n":                      "expects } here",
		"x = '''a\n":                         "a ''' that no ''' closes",
		"x = 'a":                             "a string that no ' closes",
		"if a b\n":                           `expects a line end here and finds "b"`,
		"if a\nelif b c\nendif\n":            `expects a line end here and finds "c"`,
		"if a\nelif $\nendif\n":              `'$', which Meson's lexer does not read`,
		"if a\nelse b\nendif\n":              `expects a line end here and finds "b"`,
		"if (\n":                             "expects ) here",
		"foreach k, 1 : a\nendforeach\n":     `expects a name here and finds "1"`,
		"foreach k a\nendforeach\n":          `expects : here and finds "a"`,
		"foreach k : a\n f()\n":              "expects endforeach here and finds the end of the file",
		"foreach k : (\n":                    "expects ) here",
		"x = a.b\n":                          "expects ( here",
		"x = a.b(1\n":                        "expects ) here",
		"x = a.b(f(\n":                       "expects ) here",
		"x = " + strings.Repeat("(", 300) + "1\n": "nested deeper than 200",
		"x = 'a\\": `a \ before the end of its line in a string`,
	} {
		_, err := parse([]byte(text))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error with %q", text, err, want)
		}
	}
}

// A number is its value in decimal in its own base, a 0 before another
// digit is a number of its own, and one past int64 is not literal.
// Planted breaks: prefixBase reading 0o as 16; isDigitOf taking any digit for
// base 2.
func TestNumbersReadAsMesonsLexerReadsThem(t *testing.T) {
	for text, want := range map[string]string{
		"0b101":                "5 true",
		"0o17":                 "15 true",
		"0x1f":                 "31 true",
		"0X1F":                 "31 true",
		"0b2":                  "0 true",
		"0o8":                  "0 true",
		"0xg":                  "0 true",
		"0":                    "0 true",
		"0x":                   "0 true",
		"42":                   "42 true",
		"99999999999999999999": "99999999999999999999 false",
	} {
		tok := number([]byte(text), 0)
		if got := tok.text + " " + map[bool]string{true: "true", false: "false"}[tok.literal]; got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}
