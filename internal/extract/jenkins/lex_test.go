package jenkins

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// tokens is the lexer's reading of src, one token a word: n for a name,
// 1 for a number, s<form> and its text for a string, the operator itself,
// ; for a line end, @ for an annotation; or the error.
func tokens(src string) string {
	l := newLexer([]byte(src), nil)
	var out []string
	for {
		t, err := l.next()
		if err != nil {
			return strings.Join(out, " ") + " error: " + err.Error()
		}
		switch t.kind {
		case tokEOF:
			return strings.Join(out, " ")
		case tokNewline:
			out = append(out, ";")
		case tokName:
			out = append(out, "n")
		case tokNumber:
			out = append(out, "1")
		case tokString:
			out = append(out, fmt.Sprintf("s%d%s", t.quote, t.text([]byte(src))))
		case tokAt:
			out = append(out, "@")
		default:
			out = append(out, t.op)
		}
	}
}

// The reader's view of groovylex's tokens: each kind, each string form
// with its body, an operator's text, the line a token starts on and a
// refusal, as the lexer hands them. Groovy 2.4's reading of each form is
// held by groovylex's own table (TestTokensOfBothDialects), which holds
// every case this test once held.
func TestLexerTokens(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"@Library('x') _\n1 ?. \"y\"", `@ n ( s1'x' ) n ; 1 ?. s2"y"`},
		{`a = '''x''' + """y""" + /z/ + $/w/$`, `n = s3'''x''' + s4"""y""" + s5/z/ + s6$/w/$`},
		{"a = 'b\nc'", "n = error: line 1: a string in ' ends at the line's end; Groovy reads a string over several lines only in ''' or \"\"\""},
	} {
		if got := tokens(c.src); got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.src, got, c.want)
		}
	}
	src := []byte("a\n\nb = 'c' + $/d/$\n")
	l := newLexer(src, nil)
	var bodies []string
	for {
		tok, err := l.next()
		if err != nil {
			t.Fatal(err)
		}
		if tok.kind == tokEOF {
			break
		}
		if tok.kind == tokString {
			bodies = append(bodies, fmt.Sprintf("%d:%s", tok.line, tok.body(src)))
		}
	}
	if got := strings.Join(bodies, " "); got != "3:c 3:d" {
		t.Errorf("string bodies %s, want 3:c 3:d", got)
	}
}

// Braces in code nest at most core.MaxDepth levels in the lexer too,
// which keeps a count of brackets for each. The planted break: no depth
// test, which read 100000 levels.
func TestLexerRefusesDeepBraces(t *testing.T) {
	if got := tokens(strings.Repeat("{", core.MaxDepth)); strings.Contains(got, "error") {
		t.Errorf("at the limit: %.200s", got)
	}
	want := fmt.Sprintf("error: line 1: nested more than %d levels deep, the limit; %s", core.MaxDepth, core.OtherWay)
	for _, n := range []int{core.MaxDepth + 1, 100000} {
		if got := tokens(strings.Repeat("{", n)); !strings.HasSuffix(got, want) {
			t.Errorf("%d levels: %s", n, got[max(0, len(got)-200):])
		}
	}
}

// A string's ${ } nests at most core.MaxDepth levels, counted as strings
// and the code inside them, and the lexer holds no more than that stack.
// The planted break: no depth test, which read 100000 levels.
func TestLexerRefusesDeepStrings(t *testing.T) {
	deep := func(n int) string {
		return "a = " + strings.Repeat(`"${`, n) + strings.Repeat(`}"`, n) + "\n"
	}
	if got := tokens(deep(core.MaxDepth / 2)); !strings.HasPrefix(got, "n = s2") {
		t.Errorf("at the limit: %.200s", got)
	}
	want := fmt.Sprintf("n = error: line 1: nested more than %d levels deep, the limit; %s", core.MaxDepth, core.OtherWay)
	if got := tokens(deep(core.MaxDepth/2 + 1)); got != want {
		t.Errorf("past the limit: %.300s", got)
	}
	if got := tokens(deep(100000)); got != want {
		t.Errorf("far past the limit: %.300s", got)
	}
}

// A run of backslashes, each asked whether a line end follows it, lexes in
// time in proportion to the file: four times the bytes take at most eight
// times the CPU time, and a tenth of a second (extracttest.WithinTime, ADR
// 0003); the quadratic form takes sixteen times as long. The planted
// break: lineEndAt scanning to the next line end, which took 6.1 s for
// 128 KiB (delta review of b9e4bc4).
func TestLexerIsLinearInBackslashes(t *testing.T) {
	lexing := func(size int) func() {
		data := []byte(strings.Repeat("\\ ", size/2))
		return func() {
			l := newLexer(data, nil)
			for {
				tok, err := l.next()
				if err != nil {
					t.Fatal(err)
				}
				if tok.kind == tokEOF {
					break
				}
			}
		}
	}
	extracttest.WithinTime(t, 0, lexing(256<<10), lexing(64<<10))
}
