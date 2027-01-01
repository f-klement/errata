package qmake

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A scope opened and closed on one line holds its statement as a scope's,
// and the lines after it are outside it again; the else of a scope that
// ends on its own line is a scope as well, and no statement errata does
// not follow. Planted breaks: a one-line scope left open; the else's
// condition read from past its end.
func TestScopesOnOneLineAndElse(t *testing.T) {
	oneLine := accepttest.File("a.pro", "unix { A = 1 }\nA += 2\nB = 3\n")
	branches := accepttest.File("a.pro", "D = 0\nwin32 {\n    X = a\n} else {\n    X = b\n}\nC = 1\n")
	for _, c := range []struct {
		name string
		f    wire.File
		want string
	}{
		{"A", oneLine, "a.pro:1=1 [A] not literal | a.pro:2=2 [A]"},
		{"B", oneLine, "a.pro:3=3 [B]"},
		{"D", branches, "a.pro:1=0 [D]"},
		{"X", branches, "a.pro:3=a [X] not literal | a.pro:5=b [X] not literal"},
		{"C", branches, "a.pro:7=1 [C]"},
	} {
		if got := cellsIn(t, c.name, c.f); got != c.want {
			t.Errorf("%s: got  %s\nwant %s", c.name, got, c.want)
		}
	}
}

// -= of a word errata does not know may take any element away; -= in a
// scope may take away the elements equal to its words and no other. A
// call keeps the blanks and commas inside its parentheses in one word, and
// a quoted word of either quote keeps its blanks and loses its quotes.
// Planted breaks: a
// scope's -= marking every element; the parentheses' depth never falling.
func TestSubtractionAndWords(t *testing.T) {
	for body, want := range map[string]string{
		"A = a b\nA -= $$X\n":          "a.pro:1=a [A] not literal | a.pro:1=b [A] not literal",
		"A = a b\nunix: A -= a\n":      "a.pro:1=a [A] not literal | a.pro:1=b [A]",
		"A = a b\nA -= a\n":            "a.pro:1=b [A]",
		"A = $$f(x, y) z\n":            "a.pro:1=$$f(x, y) [A] not literal | a.pro:1=z [A]",
		"A = \"p q\" 'r s' t\n":        `a.pro:1=p q [A] | a.pro:1=r s [A] | a.pro:1=t [A]`,
		"A = x \\\n":                   "a.pro:1=x [A]",
		"A = 1\r\nA += 2\r\nB = 3\r\n": "a.pro:1=1 [A] | a.pro:2=2 [A]",
	} {
		if got := cellsIn(t, "A", accepttest.File("a.pro", body)); got != want {
			t.Errorf("%q: got  %s\nwant %s", body, got, want)
		}
	}
}

// A refusal names the line it is at, counted as errata counts lines.
// Planted breaks: lex numbering a line from 0; checkBytes passing a CR
// that ends the file.
func TestRefusalsNameTheirLine(t *testing.T) {
	for body, want := range map[string]string{
		"A = 1\r":                      "error: a.pro:1: a CR that ends a line alone",
		"A = 1\r\nB = 2\rC\n":          "error: a.pro:2: a CR that ends a line alone",
		"A = 1\nB = 2\nA = 1 \\ # c\n": `error: a.pro:3: a \ before a comment`,
		"A = 1\n\nA = \x00\n":          "error: a.pro:3: a NUL byte",
	} {
		if got := cellsIn(t, "A", accepttest.File("a.pro", body)); !strings.HasPrefix(got, want) {
			t.Errorf("%q: got %s, want %s", body, got, want)
		}
	}
}

// Includes one after another nest no deeper than one: forty of them read
// the file forty times. Planted break: the depth not restored after an
// include.
func TestIncludesOneAfterAnother(t *testing.T) {
	var b strings.Builder
	for range 40 {
		b.WriteString("include(b.pri)\n")
	}
	got := cellsIn(t, "P", accepttest.File("a.pro", b.String()), accepttest.File("b.pri", "P += 1\n"))
	if n := strings.Count(got, "b.pri:1=1 [P]"); n != 40 || strings.Contains(got, "error") {
		t.Errorf("got %d elements: %s", n, got)
	}
}
