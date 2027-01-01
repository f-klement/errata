package qmake

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// qmake's parser drops the quotes of an element, as qmake -E shows on qmake
// 5 and 6: 'a b' c is a b and c, and a"b c"d is ab cd. An element errata
// is not sure of is not literal: a quote of the other kind inside quotes,
// an empty one, an escaped quote, which does not open a quote. A # inside
// quotes and a quote never closed are refused: qmake 5 and 6 exit with an
// error on X = "a # b" c. Planted breaks: unquote keeping the quotes; the
// scanner ignoring an escape, which refuses the escaped quote's file;
// lineCode cutting a # inside quotes without a word.
func TestQuotes(t *testing.T) {
	for body, want := range map[string]string{
		"A = 'a b' c\n":                 `a.pro:1=a b [A] | a.pro:1=c [A]`,
		"A = a\"b c\"d\n":               `a.pro:1=ab cd [A]`,
		"A = \"it's\" x\n":              `a.pro:1="it's" [A] not literal | a.pro:1=x [A]`,
		"A = \"\" x\n":                  `a.pro:1="" [A] not literal | a.pro:1=x [A]`,
		"A = V=\\\\\\\"1.0\\\\\\\"\n":   `a.pro:1=V=\\\"1.0\\\" [A] not literal`,
		"A = a \\\n  \"b c\" d\n":       `a.pro:1=a [A] | a.pro:2=b c [A] | a.pro:2=d [A]`,
		"A = \"g \\\n h\" x\n":          `a.pro:1="g   h" [A] not literal | a.pro:2=x [A]`,
		"A = \"a # b\" c\n":             "error: a.pro:1: a # inside quotes",
		"A = \"a b\nB = 1\n":            "error: a.pro:1: a quote that is never closed",
		"unix: message(it's) \nA = 1\n": "error: a.pro:1: a quote that is never closed",
		"A = a\\\"b\n":                  `a.pro:1=a\"b [A] not literal`,
	} {
		if got := cellsIn(t, "A", accepttest.File("a.pro", body)); !strings.HasPrefix(got, want) {
			t.Errorf("%q: got  %s\nwant %s", body, got, want)
		}
	}
}

// No element of CONFIG is literal, set with = or added: qmake's features
// remove debug from CONFIG = debug release, on qmake 5 and 6. Other
// variables keep what the project sets. Planted break: values leaving
// CONFIG's elements literal.
func TestConfigIsNeverLiteral(t *testing.T) {
	f := accepttest.File("app.pro", "CONFIG = debug release\nCONFIG += c++17\nDEFINES = A\nTARGET = t\n")
	if got := cellsIn(t, "CONFIG", f); got != "app.pro:1=debug [CONFIG] not literal | app.pro:1=release [CONFIG] not literal | app.pro:2=c++17 [CONFIG] not literal" {
		t.Errorf("got %s", got)
	}
	if got := cellsIn(t, "DEFINES", f) + " | " + cellsIn(t, "TARGET", f); got != "app.pro:3=A [DEFINES] | app.pro:4=t [TARGET]" {
		t.Errorf("got %s", got)
	}
}

// A reference to one of qmake's own variables is not literal, even when
// the project assigns it: qmake gives _LINE_ the line and LITERAL_HASH a #
// whatever the project wrote, and qmake -E prints PWD = foo's PWD empty.
// Planted breaks: words expanding a builtin as the project's list; values
// leaving a builtin's own elements literal.
func TestBuiltinsAreQmakes(t *testing.T) {
	for body, want := range map[string]string{
		"_LINE_ = 5\nA = $$_LINE_\n":               "a.pro:2=$$_LINE_ [A] not literal",
		"LITERAL_HASH = z\nA = $${LITERAL_HASH}\n": "a.pro:2=$${LITERAL_HASH} [A] not literal",
		"PWD = p\nA = $$PWD\n":                     "a.pro:2=$$PWD [A] not literal",
		"B = b\nA = $$B\n":                         "a.pro:1=b [A]",
	} {
		if got := cellsIn(t, "A", accepttest.File("a.pro", body)); got != want {
			t.Errorf("%q: got  %s\nwant %s", body, got, want)
		}
	}
	if got := cellsIn(t, "PWD", accepttest.File("a.pro", "PWD = foo\n")); got != "a.pro:1=foo [PWD] not literal" {
		t.Errorf("PWD: got %s", got)
	}
}

// A list that refers to itself doubles on each line: X = a, then X += $$X
// nineteen times is 2^19 elements, and thirty lines would be 2^30. The walk
// refuses a list past wire.MaxValues, and a project that makes more than
// maxElements elements over all its lists. Planted breaks: assign never
// checking the list's length; words never counting what it makes.
func TestGrowthIsBounded(t *testing.T) {
	double := "X = a\n" + strings.Repeat("X += $$X\n", 30)
	if got := cellsIn(t, "X", accepttest.File("a.pro", double)); !strings.Contains(got, "the list of X holds more than 100000 elements, the limit") {
		t.Errorf("got %.200s", got)
	}
	wide := "X = a\n" + strings.Repeat("X += $$X\n", 16) + strings.Repeat("Y = $$X\n", 20)
	if got := cellsIn(t, "Y", accepttest.File("a.pro", wide)); !strings.Contains(got, "the project makes more than 1048576 elements, the limit") {
		t.Errorf("got %.200s", got)
	}
}

// The walk takes time in proportion to the project. Its shapes: many
// lists, then many statements errata does not follow, which a taint of
// every list at each would make quadratic; a -= of a long list from a
// long list, which a comparison of each word with each element would. The
// whole may take at most eight times its quarter and a pause
// (extracttest.WithinTime). Planted breaks: taint visiting every list;
// remove comparing each word with each element.
func TestTheWalkIsLinear(t *testing.T) {
	taints := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString("V" + strconv.Itoa(i) + " = a\n")
		}
		return b.String() + strings.Repeat("load(f)\n", n)
	}
	subtract := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(" x" + strconv.Itoa(i))
		}
		return "X =" + b.String() + "\nY =" + b.String() + "\nX -= $$Y\nX += z\n"
	}
	for name, c := range map[string]struct {
		input    func(int) string
		variable string
		size     int
	}{
		"many lists, then many taints": {taints, "V0", 20000},
		"a -= of a long list":          {subtract, "X", 40000},
	} {
		t.Run(name, func(t *testing.T) {
			read := func(n int) func() {
				f := accepttest.File("a.pro", c.input(n))
				return func() {
					if got := cellsIn(t, c.variable, f); strings.HasPrefix(got, "error:") {
						t.Fatal(got)
					}
				}
			}
			extracttest.WithinTime(t, 0, read(c.size), read(c.size/4))
		})
	}
}
