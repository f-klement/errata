package kotlinlex

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// tokens is the lexer's reading of src, one token a word: n and its text
// for a name, 1 for a number, s<form> and its text for a string, c and its
// text for a character, the operator itself, ; for a line end, @ for an
// at; or the error.
func tokens(src string) string {
	l := New([]byte(src), nil)
	var out []string
	for {
		t, err := l.Next()
		if err != nil {
			return strings.Join(out, " ") + " error: " + err.Error()
		}
		text := string(t.Text([]byte(src)))
		switch t.Kind {
		case EOF:
			return strings.Join(out, " ")
		case Newline:
			out = append(out, ";")
		case Name:
			out = append(out, "n"+text)
		case Number:
			out = append(out, "1")
		case String:
			out = append(out, fmt.Sprintf("s%d%s", t.Quote, text))
		case Char:
			out = append(out, "c"+text)
		case At:
			out = append(out, "@")
		default:
			out = append(out, t.Op)
		}
	}
}

// The lexer knows Kotlin's comments, which nest, its strings and raw
// strings with their templates, a multi-dollar prefix, character literals
// and names in backticks; a line end inside ( or [ is no token.
func TestTokens(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"val a = \"b\" // c = \"d\"\n", `nval na = s1"b" ;`},
		{"a\r\nb\rc\n", "na ; nb ; nc ;"},
		{"#!/usr/bin/env kotlin\na", "; na"},
		{"x #!", "nx # !"},
		{"a /* b /* c */ d */ e", "na ne"},
		{"a /* \n */ b", "na nb"},
		{"a /**/ b", "na nb"},
		{`a = "x ${ "y ${ 'z' } }" } w" + 1`, `na = s1"x ${ "y ${ 'z' } }" } w" + 1`},
		{`a = "${ m.map { "{" } }"`, `na = s1"${ m.map { "{" } }"`},
		{`a = "$b.c end"`, `na = s1"$b.c end"`},
		{`a = "a\"b\\c\$d\u00e9\t"`, `na = s1"a\"b\\c\$d\u00e9\t"`},
		{"a = \"\"\"x\n\"y\"\" \\\"\"\"", "na = s2\"\"\"x\n\"y\"\" \\\"\"\""},
		{`a = """x"""" + 1`, `na = s2"""x"""" + 1`},
		{`a = """x""""""`, `na = s2"""x""""""`},
		{`a = """$b ${c} \n"""`, `na = s2"""$b ${c} \n"""`},
		{`a = $$"$b $${c} $$d"`, `na = s1$$"$b $${c} $$d"`},
		{`a = $$"""${"}"} $$$${d}"""`, `na = s2$$"""${"}"} $$$${d}"""`},
		{`a = $"b"`, `na = $ s1"b"`},
		{`a = 'b' + '\n' + '\u00e9' + 'é'`, `na = c'b' + c'\n' + c'\u00e9' + c'é'`},
		{"val `my name` = 1", "nval n`my name` = 1"},
		{`a = "$` + "`b`" + `"`, "na = s1\"$`b`\""},
		{"f(a\n.b)\n[c\n]", "nf ( na . nb ) ; [ nc ]"},
		{"f({ a\nb })", "nf ( { na ; nb } )"},
		{"(\"${ a\nb }\"\n)", "( s1\"${ a\nb }\" )"},
		{"a?.b ?: c!!.d", "na ?. nb ?: nc !! . nd"},
		{"a $$$ b", "na $$$ nb"},
		{"a === b !== c ..< d :: e -> f", "na === nb !== nc ..< nd :: ne -> nf"},
		{"@file:Suppress(\"x\")", "@ nfile : nSuppress ( s1\"x\" )"},
		{"return@forEach", "nreturn @ nforEach"},
		{"1.5e+3 1..2 0x1F 10L 1_000 2.0f", "1 1 .. 1 1 1 1 1"},
		{"é = 1", "né = 1"},
		{"}\nx", "} ; nx"},
		{"a = \"b\nc\"", "na = error: line 1: a string in \" ends at the line's end; Kotlin reads a string over several lines only in \"\"\""},
		{"a = \"b", "na = error: line 1: a string is not closed: errata looked for its closing \" to the end of the file"},
		{"a = \"\"\"b\n", "na = error: line 1: a string is not closed: errata looked for its closing \"\"\" to the end of the file"},
		{"a = /* x", "na = error: line 1: a /* comment is not closed; Kotlin's /* */ nest, so each /* inside one needs its own */"},
		{"a = /* x /* y */", "na = error: line 1: a /* comment is not closed; Kotlin's /* */ nest, so each /* inside one needs its own */"},
		{"\n\na = \"${ b ", "; ; na = error: line 3: a ${ in a string is not closed: errata looked for its } to the end of the file"},
		{`a = "\q"`, `na = error: line 1: the escape "\\q", which Kotlin refuses; it reads \t, \b, \r, \n, \', \", \\, \$ and \u with four hex digits`},
		{`a = "\u00g9"`, `na = error: line 1: the escape "\\u", which Kotlin refuses; it reads \t, \b, \r, \n, \', \", \\, \$ and \u with four hex digits`},
		{`a = "\`, `na = error: line 1: the escape "\\", which Kotlin refuses; it reads \t, \b, \r, \n, \', \", \\, \$ and \u with four hex digits`},
		{`a = 'ab'`, `na = error: line 1: a character literal holds one character and closes with '; Kotlin writes a string in "`},
		{`a = ''`, `na = error: line 1: a character literal holds no character`},
		{"a = '", `na = error: line 1: a character literal holds no character`},
		{`a = '\x'`, `na = error: line 1: the escape "\\x", which Kotlin refuses; it reads \t, \b, \r, \n, \', \", \\, \$ and \u with four hex digits`},
		{"a = `b", "na = error: line 1: a name in backticks is empty or not closed on its line"},
		{"a = ``", "na = error: line 1: a name in backticks is empty or not closed on its line"},
		{"a = `b\nc`", "na = error: line 1: a name in backticks is empty or not closed on its line"},
		{"a )", "na error: line 1: a ) closes no ( or ["},
		{"(a)\n]", "( na ) ; error: line 2: a ] closes no ( or ["},
	} {
		if got := tokens(c.src); got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.src, got, c.want)
		}
	}
}

// lexAll reads every token of src, and returns them with the error that
// ended the read.
func lexAll(src string) ([]Token, error) {
	l := New([]byte(src), nil)
	var out []Token
	for {
		t, err := l.Next()
		if err != nil {
			return out, err
		}
		if t.Kind == EOF {
			return out, nil
		}
		out = append(out, t)
	}
}

// Brackets, comments and strings nest at most MaxDepth levels, refused with
// a DepthError at the line that crosses the limit. The planted break: no
// depth test, which read 100000 levels.
func TestRefusesDeepNesting(t *testing.T) {
	want := fmt.Sprintf("line 1: nested more than %d levels deep, the limit", MaxDepth)
	deep := func(n int) string { return "a = " + strings.Repeat(`"${`, n) + strings.Repeat(`}"`, n) + "\n" }
	comment := func(n int) string { return strings.Repeat("/*", n) + strings.Repeat("*/", n) }
	for _, src := range []string{strings.Repeat("{", MaxDepth), deep(MaxDepth / 2), comment(MaxDepth)} {
		if _, err := lexAll(src); err != nil {
			t.Errorf("at the limit, %.20q: %v", src, err)
		}
	}
	for _, src := range []string{strings.Repeat("{", MaxDepth+1), "(" + strings.Repeat("{", 100000), deep(MaxDepth/2 + 1), deep(100000), comment(MaxDepth + 1)} {
		_, err := lexAll(src)
		var deepErr *DepthError
		if !errors.As(err, &deepErr) || err.Error() != want {
			t.Errorf("%.40q: %v", src, err)
		}
	}
}

// A refusal is an *Error that names its line.
func TestErrorNamesItsLine(t *testing.T) {
	_, err := lexAll("a\n\nb = \"c")
	var e *Error
	if !errors.As(err, &e) || e.Line != 3 || e.Error() != `line 3: a string is not closed: errata looked for its closing " to the end of the file` {
		t.Errorf("got %v", err)
	}
}

// budget is a Budget of n units.
type budget struct{ left int }

var errSpent = errors.New("spent")

func (b *budget) Charge(n int) error {
	if b.left -= n; b.left < 0 {
		return errSpent
	}
	return nil
}

// The lexer charges its budget a unit for each token it reads, each byte
// of a string and each byte of a block comment, and stops with the
// budget's error once it is spent. The planted break: no charge for a
// string's bytes or a comment's.
func TestChargesItsBudget(t *testing.T) {
	for _, c := range []struct {
		src  string
		need int
	}{
		{"a b c", 6},
		{`"abcdefgh"`, 1 + 8 + 2},
		{"/*abc*/", 1 + 5 + 1}, // the read, /* and a, b, c and */, the end
	} {
		l := New([]byte(c.src), &budget{left: c.need - 1})
		var err error
		for err == nil {
			var tok Token
			if tok, err = l.Next(); err == nil && tok.Kind == EOF {
				break
			}
		}
		if !errors.Is(err, errSpent) {
			t.Errorf("%q with %d units: %v", c.src, c.need-1, err)
		}
		l = New([]byte(c.src), &budget{left: c.need})
		for {
			tok, err := l.Next()
			if err != nil {
				t.Errorf("%q with %d units: %v", c.src, c.need, err)
				break
			}
			if tok.Kind == EOF {
				break
			}
		}
	}
}

// watched is a Watcher that writes down what it is told.
type watched struct {
	data []byte
	log  []string
}

func (w *watched) EnterCode(off int) { w.log = append(w.log, fmt.Sprintf("enter@%d", off)) }
func (w *watched) CodeToken(t Token) { w.log = append(w.log, string(t.Text(w.data))) }
func (w *watched) LeaveCode(off int) { w.log = append(w.log, fmt.Sprintf("leave@%d", off)) }

// The watcher is told where each template's $ opens its code and its }
// closes, and of every token of the code between, a string in it whole.
func TestWatcherSeesTheCode(t *testing.T) {
	src := `x = "a${ b.c("d${e}") }f" + $$"${g}$${h}"`
	w := &watched{data: []byte(src)}
	l := New(w.data, nil)
	l.Watch(w)
	var got []string
	for {
		tok, err := l.Next()
		if err != nil {
			t.Fatal(err)
		}
		if tok.Kind == EOF {
			break
		}
		got = append(got, string(tok.Text(w.data)))
	}
	if want := `x|=|"a${ b.c("d${e}") }f"|+|$$"${g}$${h}"`; strings.Join(got, "|") != want {
		t.Errorf("tokens %s, want %s", strings.Join(got, "|"), want)
	}
	if want := `enter@6|b|.|c|(|enter@15|e|leave@18|"d${e}"|)|leave@22|enter@35|h|leave@39`; strings.Join(w.log, "|") != want {
		t.Errorf("watched %s, want %s", strings.Join(w.log, "|"), want)
	}
}

// A token's accessors: a string's body is the text between its
// delimiters, after its $ prefix, and each form says how it opens and
// closes.
func TestTokenAccessors(t *testing.T) {
	src := `a = """b""" + $$"c" + "d"`
	toks, err := lexAll(src)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, tok := range toks {
		if tok.Kind == String {
			bodies = append(bodies, fmt.Sprintf("%s/%d", tok.Body([]byte(src)), tok.Dollars))
		}
	}
	if got := strings.Join(bodies, " "); got != "b/1 c/2 d/1" {
		t.Errorf("bodies %s", got)
	}
	if !toks[1].Is("=") || toks[1].Is("+") || toks[0].Is("a") {
		t.Errorf("Is: %+v %+v", toks[1], toks[0])
	}
	if Line.Open() != `"` || Line.Close() != `"` || Raw.Open() != `"""` || Raw.Close() != `"""` {
		t.Errorf("delimiters %s %s %s %s", Line.Open(), Line.Close(), Raw.Open(), Raw.Close())
	}
}

// Escape decodes each escape Kotlin reads.
func TestEscape(t *testing.T) {
	for src, want := range map[string]string{
		`\t`: "\t", `\b`: "\b", `\r`: "\r", `\n`: "\n", `\'`: "'", `\"`: `"`, `\\`: `\`, `\$`: "$",
		`\u00e9`: "é", `\u00E9`: "é", `\u0041`: "A", `\uFFFF`: "\uffff", `\u09aF`: "\u09af",
	} {
		r, n := Escape([]byte(src), 0)
		if string(r) != want || n != len(src) {
			t.Errorf("Escape(%q) is %q, %d", src, r, n)
		}
	}
}

// RefEnd is the end of a $name, one name and no dots, or of a name in
// backticks, and the offset itself when no name follows.
func TestRefEnd(t *testing.T) {
	for _, c := range []struct {
		src  string
		want int
	}{
		{"a.b c", 1}, {"ab1_ ", 4}, {"", 0}, {"1", 0}, {"{a}", 0}, {"`a b`c", 5}, {"`a", 0}, {"``", 0}, {"é", 2}, {"`a\"`", 0},
	} {
		if got := RefEnd([]byte(c.src), 0); got != c.want {
			t.Errorf("RefEnd(%q) is %d, want %d", c.src, got, c.want)
		}
	}
}

// LineOf counts a CRLF and a lone CR each as one line end, forward and
// back.
func TestLineOf(t *testing.T) {
	l := New([]byte("a\r\nb\rc\nd"), nil)
	for _, c := range [][2]int{{8, 4}, {0, 1}, {4, 2}, {3, 2}, {6, 3}, {2, 1}} {
		if got := l.LineOf(c[0]); got != c[1] {
			t.Errorf("LineOf(%d) is %d, want %d", c[0], got, c[1])
		}
	}
}

// A run of nested comment openers and of dollars lexes in time in
// proportion to the file (extracttest.WithinTime, ADR 0003). The planted
// break: a comment's end searched for again from each opener.
func TestIsLinear(t *testing.T) {
	for _, unit := range []string{"/* ", "$", "\"$$\" ", "\n"} {
		lexing := func(size int) func() {
			src := "f(" + strings.Repeat(unit, size/len(unit))
			return func() { _, _ = lexAll(src) }
		}
		extracttest.WithinTime(t, 0, lexing(256<<10), lexing(64<<10))
	}
}
