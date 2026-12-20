package pathstep

import (
	"errors"
	"reflect"
	"testing"
	"unicode/utf8"
)

// keys is a grammar as cfn's and prometheus's, whose names are Words.
var keys = Grammar{Noun: "key", Empty: `key is ""; name a key, such as a.b`, Example: "a.b", Name: Word}

// idents is a grammar whose names start with a letter, as hcl's do, so
// that Text is seen asking the grammar's Name, not Word.
var idents = Grammar{Noun: "path", Empty: `path is ""`, Example: "web", Name: func(text string, i int) (int, error) {
	if i == len(text) || text[i] < 'a' || text[i] > 'z' {
		return i, errors.New("a name starts with a letter")
	}
	return Word(text, i)
}}

// A path holds what core's paths hold: every character but one below
// U+0020, so U+007F and U+0080 to U+009F stand in it, which
// unicode.IsControl calls control characters and cfn, prometheus and hcl
// refused before they read their paths here; and no byte that is not
// UTF-8, while U+FFFD written in UTF-8 stands. Planted breaks: Unheld
// refusing unicode.IsControl; refusing r <= 0x20; taking a byte that is
// not UTF-8; refusing U+FFFD; returning the byte after the character.
func TestUnheldRefusesTheCharactersBelowU0020Alone(t *testing.T) {
	for r := rune(0); r < 0xA1; r++ {
		at, got := Unheld("é" + string(r))
		switch {
		case r < 0x20 && (at != 2 || got != r):
			t.Errorf("U+%04X: Unheld is %d, U+%04X, want it refused at byte 2", r, at, got)
		case r >= 0x20 && at != -1:
			t.Errorf("U+%04X: Unheld refuses it at byte %d, want it held", r, at)
		}
	}
	for text, want := range map[string]int{
		"a\xffb":          1,
		"\xe2\x82":        0,
		"ab\xc3":          2,
		"a\ufffdb\x01":    5,
		"a\ufffdb":        -1,
		"\u2028\u00a0x":   -1,
		"a\x1fb\x00":      1,
		"":                -1,
		"a\x80\x7f\u009f": 1,
	} {
		at, r := Unheld(text)
		if at != want {
			t.Errorf("%q: Unheld is at %d, want %d", text, at, want)
		}
		if at >= 0 && text[at] >= utf8.RuneSelf && r != utf8.RuneError {
			t.Errorf("%q: Unheld gives U+%04X for a byte that is not UTF-8, want U+FFFD", text, r)
		}
	}
}

// Parse refuses what Unheld finds, naming the column in characters, and
// reads U+007F to U+009F in a quoted name as part of it. Planted breaks:
// Parse taking a control character, or one at the first byte; taking a
// byte that is not UTF-8; the column counted in bytes.
func TestParseRefusesWhatUnheldFinds(t *testing.T) {
	for text, want := range map[string]string{
		"\tb":     `key "\tb": column 1: a key holds no control character`,
		"é\tb":    `key "é\tb": column 2: a key holds no control character`,
		"['a\n']": `key "['a\n']": column 4: a key holds no control character`,
		"é\xff":   `key "é\xff": column 2: the key is not valid UTF-8`,
	} {
		if _, err := keys.Parse(text); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
	got, err := keys.Parse("[\"a\u007f\u0080\u0085\u009f\ufffdb\"]")
	if want := []Step{{Kind: Name, Name: "a\u007f\u0080\u0085\u009f\ufffdb"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("a quoted name of U+007F to U+009F: got %v, %v, want %v", got, err, want)
	}
}

// Parse reads each kind of step, a name after a dot or first, an index, *
// and a name in either quote, in which a backslash escapes the quote and
// itself. Planted breaks, each its row's: a name first taken only after a
// dot; [*] read as a name; the index read from the wrong byte; an index
// that starts with 9 not taken; an escaped quote ending the name; \\ kept
// as two bytes.
func TestParseReadsEachStep(t *testing.T) {
	for text, want := range map[string][]Step{
		"a":                  {{Kind: Name, Name: "a"}},
		"2fa-b_C[123456789]": {{Kind: Name, Name: "2fa-b_C"}, {Kind: Index, Index: 123456789}},
		"a.b[0][*].c":        {{Kind: Name, Name: "a"}, {Kind: Name, Name: "b"}, {Kind: Index}, {Kind: All}, {Kind: Name, Name: "c"}},
		"[*]":                {{Kind: All}},
		"[7]":                {{Kind: Index, Index: 7}},
		"[9]":                {{Kind: Index, Index: 9}},
		`["Fn::Sub"]`:        {{Kind: Name, Name: "Fn::Sub"}},
		`['it\'s'].x`:        {{Kind: Name, Name: "it's"}, {Kind: Name, Name: "x"}},
		`["b \"c\" \\"]`:     {{Kind: Name, Name: `b "c" \`}},
		`['a"b']["a'b"]`:     {{Kind: Name, Name: `a"b`}, {Kind: Name, Name: "a'b"}},
		`[""]`:               {{Kind: Name, Name: ""}},
	} {
		got, err := keys.Parse(text)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, %v, want %v", text, got, err, want)
		}
	}
}

// A text that does not parse is refused with why, at the column where it
// stops, counted from 1 in characters, the text quoted after the grammar's
// noun. Planted breaks, each its row's: an empty text not refused; a
// second name taken without a dot; a dot first taken; the open bracket
// not refused at the end; a bracket's other content taken; ] not
// required; an index of ten digits taken; a leading zero taken; a quoted
// name taken unclosed; a backslash before another byte taken; the example
// not the grammar's.
func TestParseRefusesWithTheColumn(t *testing.T) {
	for text, want := range map[string]string{
		"":              `key is ""; name a key, such as a.b`,
		"a b":           `key "a b": column 2: a step starts with . or [`,
		"a..b":          `key "a..b": column 3: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
		".a":            `key ".a": column 1: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
		"a.":            `key "a.": column 3: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
		"é":             `key "é": column 1: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
		"[0].a[":        `key "[0].a[": column 7: [ is not closed; write [*], an index such as [0], or a quoted name such as ["a.b"]`,
		"a[x]":          `key "a[x]": column 3: write [*], an index such as [0], or a quoted name such as ["a.b"] in brackets`,
		"a[-1]":         `key "a[-1]": column 3: write [*], an index such as [0], or a quoted name such as ["a.b"] in brackets`,
		"a[*":           `key "a[*": column 4: ] is missing`,
		"a[*}":          `key "a[*}": column 4: ] is missing`,
		"a[1":           `key "a[1": column 4: ] is missing`,
		"a[0]b":         `key "a[0]b": column 5: a step starts with . or [`,
		"a[01]":         `key "a[01]": column 3: an index is 0, or up to nine digits that do not start with 0`,
		"a[00]":         `key "a[00]": column 3: an index is 0, or up to nine digits that do not start with 0`,
		"a[1234567890]": `key "a[1234567890]": column 3: an index is 0, or up to nine digits that do not start with 0`,
		`a["b`:          `key "a[\"b": column 5: the quoted name is not closed`,
		`a['b"]`:        `key "a['b\"]": column 7: the quoted name is not closed`,
		`a["b"`:         `key "a[\"b\"": column 6: ] is missing`,
		`a["b\n"]`:      `key "a[\"b\\n\"]": column 5: in a quoted name a backslash is written \\ and the quote \"`,
		`a['b\"']`:      `key "a['b\\\"']": column 5: in a quoted name a backslash is written \\ and the quote \'`,
		`a["b\`:         `key "a[\"b\\": column 5: in a quoted name a backslash is written \\ and the quote \"`,
		`a["b"].["c"]`:  `key "a[\"b\"].[\"c\"]": column 8: a name is letters, digits, _ and -; write ["..."] for a key that holds another character`,
	} {
		if _, err := keys.Parse(text); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
	if _, err := idents.Parse("a[x]"); err == nil || err.Error() != `path "a[x]": column 3: write [*], an index such as [0], or a quoted name such as ["web"] in brackets` {
		t.Errorf("the noun and the example are the grammar's: got %v", err)
	}
	if _, err := idents.Parse("a.2"); err == nil || err.Error() != `path "a.2": column 3: a name starts with a letter` {
		t.Errorf("a name is the grammar's: got %v", err)
	}
}

// Text writes each step one way: a name its grammar reads whole after a
// dot, or first with none, any other name in double quotes with the quote
// and the backslash escaped. Planted breaks, each its row's: a first name
// written after a dot; a later one without; Word's names written for a
// grammar whose Name refuses them; the quote or the backslash not escaped;
// an index or [*] written as a name.
func TestTextWritesEachStepOneWay(t *testing.T) {
	steps := []Step{{Kind: Name, Name: "a"}, {Kind: Name, Name: "2b"}, {Kind: Index, Index: 12}, {Kind: All},
		{Kind: Name, Name: `x.y "z" \`}, {Kind: Name, Name: ""}, {Kind: Name, Name: "c-d"}}
	for g, want := range map[*Grammar]string{
		&keys:   `a.2b[12][*]["x.y \"z\" \\"][""].c-d`,
		&idents: `a["2b"][12][*]["x.y \"z\" \\"][""].c-d`,
	} {
		if got := g.Text(steps); got != want {
			t.Errorf("%s: Text is %s, want %s", g.Noun, got, want)
		}
	}
	if got := keys.Text([]Step{{Kind: Name, Name: "a.b"}, {Kind: Index}}); got != `["a.b"][0]` {
		t.Errorf("a first name that is not a Word: Text is %s", got)
	}
}

// What Text writes Parse reads back to the same steps, and Text of that is
// the same text: the one way is a fixed point. The oracle is Parse itself,
// which the tests above pin by hand.
func FuzzTextReadsBack(f *testing.F) {
	for _, s := range []string{"a.b[0][*]", `["x \"y\" \\"].z`, "['a\x7f']", "2fa[123456789]", `[""]`, "a..b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, g := range []Grammar{keys, idents} {
			steps, err := g.Parse(text)
			if err != nil {
				continue
			}
			written := g.Text(steps)
			again, err := g.Parse(written)
			if err != nil || !reflect.DeepEqual(again, steps) {
				t.Fatalf("%q: Text wrote %q, which reads %v, %v, want %v", text, written, again, err, steps)
			}
			if g.Text(again) != written {
				t.Fatalf("%q: Text of %v is not %q", text, again, written)
			}
		}
	})
}
