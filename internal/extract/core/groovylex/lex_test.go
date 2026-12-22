package groovylex

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// tokens is the lexer's reading of src in the dialect d, one token a word:
// n for a name, 1 for a number, s<form> and its text for a string, the
// operator itself, ; for a line end, @ for an annotation; or the error.
func tokens(src string, d Dialect) string {
	l := New([]byte(src), d, nil)
	var out []string
	for {
		t, err := l.Next()
		if err != nil {
			return strings.Join(out, " ") + " error: " + err.Error()
		}
		switch t.Kind {
		case EOF:
			return strings.Join(out, " ")
		case Newline:
			out = append(out, ";")
		case Name:
			out = append(out, "n")
		case Number:
			out = append(out, "1")
		case String:
			out = append(out, fmt.Sprintf("s%d%s", t.Quote, t.Text([]byte(src))))
		case At:
			out = append(out, "@")
		default:
			out = append(out, t.Op)
		}
	}
}

// Both dialects know Groovy's comments and string forms: what a comment or
// a string holds is no token, a / divides after a value and starts a
// slashy string elsewhere, and a string's ${ } may hold code with strings
// of its own, at any depth. want4 is Groovy 4's reading where it differs
// from Groovy 2.4's, "" where it does not. The cases are the jenkins
// reader's, which reads Groovy 2.4.
func TestTokensOfBothDialects(t *testing.T) {
	for _, c := range []struct{ src, want, want4 string }{
		{"a = 'b' // c = 'd'\n", "n = s1'b' ;", ""},
		{"a\r\nb\rc\r", "n ; n ; n ;", ""}, // a CRLF is one line end, a lone CR another (groovy.g, ONE_NL)
		{"a \\\r\nb \\\rc \\", "n n n \\", ""},
		{"a // c\rb", "n ; n", ""},
		{"a /* = 'x' \n */ b", "n n", ""},
		{"#!/usr/bin/env groovy\na", "; n", ""},
		{"x #!", "n # !", ""},
		{`a = "x ${ "y ${ 'z' } }" } w" + 1`, `n = s2"x ${ "y ${ 'z' } }" } w" + 1`, ""},
		{`a = "${ m.collect { "{" } }"`, `n = s2"${ m.collect { "{" } }"`, ""},
		{`a = "$b.c.d end"`, `n = s2"$b.c.d end"`, ""},
		{`a = '${' + "}"`, `n = s1'${' + s2"}"`, ""},
		{"a = '''x\n'y''\n'''", "n = s3'''x\n'y''\n'''", ""},
		{`a = """x"y"" \""" """`, `n = s4"""x"y"" \""" """`, ""},
		{`a = 'it\'s'`, `n = s1'it\'s'`, ""},
		{`a / b / c`, `n / n / n`, ""},
		{`a = /b/ + c`, `n = s5/b/ + n`, ""},
		{`f(/x\/y/)`, `n ( s5/x\/y/ )`, ""},
		{`x = 4 / 2`, `n = 1 / 1`, ""},
		{`(a) / 2`, `( n ) / 1`, ""},
		{`return /re/`, `n / n /`, `n s5/re/`},
		{`final /re/`, `n s5/re/`, ""},
		{`a = $/x\/$ ; b = $/y/$`, `n = s6$/x\/$ ; n = s6$/y/$`, ""},
		{"(a\n/ 2)\n", "( n ; / 1 ) ;", ""},
		{"[a\n/ 2]", "[ n ; / 1 ]", ""},
		{"f(a?[b\n/ 2])", "n ( n ?[ n ; / 1 ] )", ""},
		{"( { a\n/re/ } )", "( { n ; s5/re/ } )", ""},
		{"( { } a\n/ 2)", "( { } n ; / 1 )", ""},
		{"(\"${ a\n/re/ }\"\n/ 2)", "( s2\"${ a\n/re/ }\" ; / 1 )", ""},
		{"a \\\r\n b", "n n", ""},
		{"a = 'p\\\r\nq'", "n = s1'p\\\r\nq'", ""},
		{"a = '''${'''", "n = s3'''${'''", ""},
		{"a = $/ $a$/$", "n = s6$/ $a$/$", "n = error: line 1: a string is not closed: errata looked for its closing /$ to the end of the file"}, // $/$ is an escape in Groovy 4
		{`a = "${ f { 1 } + "x" }"`, `n = s2"${ f { 1 } + "x" }"`, ""},
		{"a\n/re/", "n ; s5/re/", ""},
		{`a = $/x/y$/$$/$`, `n = s6$/x/y$/$$/$`, ""},
		{`a = $/x $b ${c} /$`, `n = s6$/x $b ${c} /$`, ""},
		{`$x / 2`, `n / 1`, ""},
		{"a \\\n b", "n n", ""},
		{`a == b`, `n == n`, ""},
		{`a ==~ b`, `n ==~ n`, ""},
		{`a =~ /x/`, `n =~ s5/x/`, ""},
		{`a?.b`, `n ?. n`, ""},
		{`@Library('x') _`, `@ n ( s1'x' ) n`, ""},
		{`1.5e+3 1..2 0x1F 10L`, `1 1 .. 1 1 1`, ""},
		{"é = 'v'", "n = s1'v'", ""},
		{"a = 'b\nc'", "n = error: line 1: a string in ' ends at the line's end; Groovy reads a string over several lines only in ''' or \"\"\"", ""},
		{"a = \"b", "n = error: line 1: a string is not closed: errata looked for its closing \" to the end of the file", ""},
		{"a = /* x", "n = error: line 1: a /* comment is not closed", ""},
		{"\n\na = \"${ b ", "; ; n = error: line 3: a ${ in a string is not closed: errata looked for its } to the end of the file", ""},
		{"a = '''\n\n", "n = error: line 1: a string is not closed: errata looked for its closing ''' to the end of the file", ""},
		// Round 2: the correctness review's lexer breaks that no test
		// caught, a comment with nothing in it, a $ at the end of the file,
		// and $$ before ${, which is a $ and then the ${.
		{"f({ a = \"${b}\"\n/'/ })", "n ( { n = s2\"${b}\" ; s5/'/ } )", ""},
		{"y = (a)\n/'/", "n = ( n ) ; s5/'/", ""},
		{"y = c ?[1] : [2]\n/'/", "n = n ?[ 1 ] : [ 1 ] ; s5/'/", ""},
		{`case /re/`, `n / n /`, `n s5/re/`},
		{`in /re/`, `n / n /`, `n s5/re/`},
		{`do /re/`, `n s5/re/`, ""},
		{"a /**/ b", "n n", ""},
		{"a = \"$", "n = error: line 1: a string is not closed: errata looked for its closing \" to the end of the file", ""},
		{`a = "$${'"'}"`, `n = s2"$${'"'}"`, `n = ` + dollarError(`"`)},
		{"a )", "n error: line 1: a ) closes no ( or [", ""},
		{"(a)\n]", "( n ) ; error: line 2: a ] closes no ( or [", ""},
		// Round 3: a } at the top keeps the top's count of brackets, which a
		// line end then reads; the delta review's R2-N3, a survivor.
		{"}\nx", "} ; n", ""},
	} {
		if got := tokens(c.src, Groovy24); got != c.want {
			t.Errorf("Groovy 2.4, %q:\n got %s\nwant %s", c.src, got, c.want)
		}
		want := c.want4
		if want == "" {
			want = c.want
		}
		if got := tokens(c.src, Groovy4); got != want {
			t.Errorf("Groovy 4, %q:\n got %s\nwant %s", c.src, got, want)
		}
	}
}

// Groovy 4 reads what Gradle 9 compiles otherwise than Groovy 2.4 in these
// places (GroovyLexer.g4 of the 4.0 branch): a / after any keyword but
// this, null, true and false starts a slashy string; a run of four or five
// quotes ends a triple string with its last three; a backslash escape
// outside its list, a $ that no name or { follows in a string in " or
// """, and a form feed outside a string are refused, while in a slashy
// or dollar slashy string that $ is text; #! lines after the first are
// comments too; and $/$ is an escape of a dollar slashy string.
func TestGroovy4Differences(t *testing.T) {
	for _, c := range []struct{ src, want24, want4 string }{
		{`def /re/`, `n / n /`, `n s5/re/`},
		{`int /re/`, `n / n /`, `n s5/re/`},
		{`this /re/`, `n / n /`, ``},
		{`null /re/`, `n / n /`, ``},
		{`true /re/`, `n / n /`, ``},
		{`foo /re/`, `n / n /`, ``},
		{`define /re/`, `n / n /`, ``},
		{`a = """x""""`, `n = s4"""x""" error: line 1: a string is not closed: errata looked for its closing " to the end of the file`, `n = s4"""x""""`},
		{`a = """x""""" + 1`, `n = s4"""x""" s2"" + 1`, `n = s4"""x""""" + 1`},
		{`a = '''x'''''`, `n = s3'''x''' s1''`, `n = s3'''x'''''`},
		{`a = """x"""""" + 1"""`, `n = s4"""x""" s4""" + 1"""`, ``},
		{`a = "a\qb"`, `n = s2"a\qb"`, `n = error: line 1: the escape "\\q", which Groovy 4 refuses; it reads \b, \t, \n, \f, \r, \s, \", \', \\, \$, an octal escape, \u and four hex digits, and a backslash before a line end`},
		{`a = 'a\sb\$c\0\37\377\400'`, `n = s1'a\sb\$c\0\37\377\400'`, `n = s1'a\sb\$c\0\37\377\400'`},
		{`a = '\u00e9' + "\u00E9"`, `n = s1'\u00e9' + s2"\u00E9"`, `n = s1'\u00e9' + s2"\u00E9"`},
		{`a = '\u00g9'`, `n = s1'\u00g9'`, `n = error: line 1: the escape "\\u", which Groovy 4 refuses; it reads \b, \t, \n, \f, \r, \s, \", \', \\, \$, an octal escape, \u and four hex digits, and a backslash before a line end`},
		{`a = '\u00'`, `n = s1'\u00'`, `n = error: line 1: the escape "\\u", which Groovy 4 refuses; it reads \b, \t, \n, \f, \r, \s, \", \', \\, \$, an octal escape, \u and four hex digits, and a backslash before a line end`},
		{`a = /x\qy/`, `n = s5/x\qy/`, ``},
		{`a = "$1"`, `n = s2"$1"`, `n = ` + dollarError(`"`)},
		{`a = '$1' + """$a$9"""`, `n = s1'$1' + s4"""$a$9"""`, `n = s1'$1' + ` + dollarError(`"""`)},
		{`a = "$$1 $ $"`, `n = s2"$$1 $ $"`, `n = ` + dollarError(`"`)},
		{`a = "a$ b"`, `n = s2"a$ b"`, `n = ` + dollarError(`"`)},
		{`a = "US$"`, `n = s2"US$"`, `n = ` + dollarError(`"`)},
		{`a = """US$"""`, `n = s4"""US$"""`, `n = ` + dollarError(`"""`)},
		{`a = /a$1 $ $$b$/`, `n = s5/a$1 $ $$b$/`, ``},
		{`a = $/a$1 $ $$b/$`, `n = s6$/a$1 $ $$b/$`, ``},
		{"a = 'x'\f", "n = s1'x'", "n = s1'x' error: line 1: a form feed outside a string or a comment, which Groovy 4 refuses (it reads a space or a tab as a blank)"},
		{"a = 'x\fy'", "n = s1'x\fy'", ""},
		{`a = "$a$b $c.d$e"`, `n = s2"$a$b $c.d$e"`, ``},
		{"#!a\n#!b\nx", "; # ! n ; n", "; n"},
		{"#!a\r\n#!b", "; # ! n", "-"},
		{"#!a\n\n#!b", "; ; # ! n", ""},
		{"#!a", "", "-"},
		{`a = $/x$/$/$`, `n = error: line 1: a string is not closed: errata looked for its closing /$ to the end of the file`, `n = s6$/x$/$/$`},
		{`a = $/x$$/$/$`, `n = s6$/x$$/$ / n`, ``},
		{`a = $/$/$/$`, `n = error: line 1: a string is not closed: errata looked for its closing /$ to the end of the file`, `n = s6$/$/$/$`},
		{`a = $/x$/y/$`, `n = s6$/x$/y/$`, ``},
	} {
		want4 := c.want4
		switch want4 {
		case "":
			want4 = c.want24
		case "-": // no token at all
			want4 = ""
		}
		if got := tokens(c.src, Groovy24); got != c.want24 {
			t.Errorf("Groovy 2.4, %q:\n got %s\nwant %s", c.src, got, c.want24)
		}
		if got := tokens(c.src, Groovy4); got != want4 {
			t.Errorf("Groovy 4, %q:\n got %s\nwant %s", c.src, got, want4)
		}
	}
}

// dollarError is Groovy 4's refusal of a $ that no name or { follows in a
// string that open opens, at line 1.
func dollarError(open string) string {
	return "error: line 1: a $ that neither a name nor { follows, in a string in " + open + ": Groovy 4 reads every $ there as the start of a template; write \\$ for a dollar"
}

// Brackets and strings nest at most MaxDepth levels, refused with a
// DepthError at the line that crosses the limit. The planted break: no
// depth test, which read 100000 levels.
func TestRefusesDeepNesting(t *testing.T) {
	want := fmt.Sprintf("line 1: nested more than %d levels deep, the limit", MaxDepth)
	for _, d := range []Dialect{Groovy24, Groovy4} {
		if got := tokens(strings.Repeat("{", MaxDepth), d); strings.Contains(got, "error") {
			t.Errorf("at the limit: %.200s", got)
		}
		deep := func(n int) string { return "a = " + strings.Repeat(`"${`, n) + strings.Repeat(`}"`, n) + "\n" }
		if got := tokens(deep(MaxDepth/2), d); !strings.HasPrefix(got, "n = s2") {
			t.Errorf("strings at the limit: %.200s", got)
		}
		for _, src := range []string{strings.Repeat("{", MaxDepth+1), strings.Repeat("(", 1) + strings.Repeat("{", 100000), deep(MaxDepth/2 + 1), deep(100000)} {
			_, err := lexAll(src, d)
			var deepErr *DepthError
			if !errors.As(err, &deepErr) || err.Error() != want {
				t.Errorf("%.40q: %v", src, err)
			}
		}
	}
}

// lexAll reads every token of src, and returns them with the error that
// ended the read.
func lexAll(src string, d Dialect) ([]Token, error) {
	l := New([]byte(src), d, nil)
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

// A refusal is an *Error that names its line.
func TestErrorNamesItsLine(t *testing.T) {
	_, err := lexAll("a\n\nb = 'c", Groovy4)
	var e *Error
	if !errors.As(err, &e) || e.Line != 3 || e.Error() != "line 3: a string is not closed: errata looked for its closing ' to the end of the file" {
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

// The lexer charges its budget a unit for each token it reads and each
// byte of a string, and stops with the budget's error once it is spent.
// The planted break: no charge for a string's bytes.
func TestChargesItsBudget(t *testing.T) {
	for _, c := range []struct {
		src  string
		need int
	}{
		{"a b c", 6},              // three tokens, two blanks and the end
		{`"abcdefgh"`, 1 + 8 + 2}, // the opening token, each byte, the close and the end
	} {
		for _, d := range []Dialect{Groovy24, Groovy4} {
			l := New([]byte(c.src), d, &budget{left: c.need - 1})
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
			if _, err := lexAll(c.src, d); err != nil {
				t.Errorf("%q without a budget: %v", c.src, err)
			}
			l = New([]byte(c.src), d, &budget{left: c.need})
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
}

// watched is a Watcher that writes down what it is told.
type watched struct {
	data []byte
	log  []string
}

func (w *watched) EnterCode(off int) { w.log = append(w.log, fmt.Sprintf("enter@%d", off)) }
func (w *watched) CodeToken(t Token) { w.log = append(w.log, string(t.Text(w.data))) }
func (w *watched) LeaveCode(off int) { w.log = append(w.log, fmt.Sprintf("leave@%d", off)) }

// The watcher is told where each ${ opens and its } closes, and of every
// token of the code between, a string in it whole; Next returns none of
// them.
func TestWatcherSeesTheCode(t *testing.T) {
	src := `x = "a${ b.c("d${e}") }f" + g`
	w := &watched{data: []byte(src)}
	l := New(w.data, Groovy4, nil)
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
	if want := `x|=|"a${ b.c("d${e}") }f"|+|g`; strings.Join(got, "|") != want {
		t.Errorf("tokens %s, want %s", strings.Join(got, "|"), want)
	}
	if want := `enter@6|b|.|c|(|enter@15|e|leave@18|"d${e}"|)|leave@22`; strings.Join(w.log, "|") != want {
		t.Errorf("watched %s, want %s", strings.Join(w.log, "|"), want)
	}
}

// A token's accessors: its body is the text between its delimiters, Is
// names an operator and nothing else, and each form says how it opens and
// closes and whether it interpolates.
func TestTokenAccessors(t *testing.T) {
	data := []byte(`a = '''b''' + "c"`)
	toks, err := lexAll(string(data), Groovy4)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(toks[2].Body(data)); got != "b" {
		t.Errorf("body %q", got)
	}
	if !toks[1].Is("=") || toks[1].Is("+") || toks[0].Is("a") {
		t.Errorf("Is: %+v %+v", toks[1], toks[0])
	}
	for q, want := range map[Quote]string{Single: "' ' false", Double: `" " true`, TripleSingle: "''' ''' false", TripleDouble: `""" """ true`, Slashy: "/ / true", DollarSlashy: "$/ /$ true"} {
		if got := fmt.Sprintf("%s %s %t", q.Open(), q.Close(), q.Interpolates()); got != want {
			t.Errorf("form %d: %s, want %s", q, got, want)
		}
	}
	for op, want := range map[string]bool{")": true, "]": true, "}": true, "++": true, "--": true, "(": false, "+": false} {
		if EndsValue(op) != want {
			t.Errorf("EndsValue(%q) is %t", op, !want)
		}
	}
}

// dotted24 is dottedEnd in Groovy 2.4.
func dotted24(d []byte, off int) int { return dottedEnd(d, off, Groovy24) }

// RefEnd is the end of a $name or $a.b.c in a string's body, and the $
// itself when no name follows it.
func TestRefEnd(t *testing.T) {
	for _, c := range []struct {
		src         string
		want, want4 int
	}{
		{"$a.b c", 4, 4}, {"$a", 2, 2}, {"$", 0, 0}, {"$$a", 0, 0}, {"$1", 0, 0}, {"${a}", 0, 0},
		{"$a.$b", 2, 2}, {"$é", 3, 3}, {"$a$b", 4, 2}, {"$a.b$c", 6, 4}, {"$a1_", 4, 4},
	} {
		if got := Groovy24.RefEnd([]byte(c.src), 0); got != c.want {
			t.Errorf("Groovy24.RefEnd(%q) is %d, want %d", c.src, got, c.want)
		}
		if got := Groovy4.RefEnd([]byte(c.src), 0); got != c.want4 {
			t.Errorf("Groovy4.RefEnd(%q) is %d, want %d", c.src, got, c.want4)
		}
	}
}

// LineOf counts a CRLF and a lone CR each as one line end, forward and
// back.
func TestLineOf(t *testing.T) {
	l := New([]byte("a\r\nb\rc\nd"), Groovy4, nil)
	for _, c := range [][2]int{{8, 4}, {0, 1}, {4, 2}, {3, 2}, {6, 3}, {2, 1}} {
		if got := l.LineOf(c[0]); got != c[1] {
			t.Errorf("LineOf(%d) is %d, want %d", c[0], got, c[1])
		}
	}
}

// A run of backslashes, each asked whether a line end follows it, lexes in
// time in proportion to the file (extracttest.WithinTime, ADR 0003). The
// planted break: lineEndAt scanning to the next line end.
func TestIsLinearInBackslashes(t *testing.T) {
	lexing := func(size int) func() {
		src := strings.Repeat("\\ ", size/2)
		return func() {
			if _, err := lexAll(src, Groovy4); err != nil {
				t.Fatal(err)
			}
		}
	}
	extracttest.WithinTime(t, 0, lexing(256<<10), lexing(64<<10))
}

// The lexer's helpers at the edges of what they accept: the first and
// last letter, digit and byte of each range, a name or number that ends
// the file, and an escape cut off by its end.
func TestHelpers(t *testing.T) {
	for c, want := range map[byte]bool{
		'a': true, 'z': true, 'A': true, 'Z': true, '_': true, '$': true, 0x80: true, 0xff: true,
		'`': false, '{': false, '@': false, '[': false, '0': false, '9': false, 0x7f: false, '.': false,
	} {
		if isNameStart(c) != want {
			t.Errorf("isNameStart(%q) is %t", c, !want)
		}
	}
	for _, c := range []struct {
		f    func([]byte, int) int
		name string
		src  string
		want int
	}{
		{nameEnd, "nameEnd", "a0 ", 2},
		{nameEnd, "nameEnd", "a9", 2},
		{nameEnd, "nameEnd", "ab.c", 2},
		{dotted24, "dottedEnd", "a.b c", 3},
		{dotted24, "dottedEnd", "a.", 1},
		{dotted24, "dottedEnd", "a.1", 1},
		{dotted24, "dottedEnd", "a.$b", 1},
		{dotted24, "dottedEnd", "a.b.c", 5},
		{numberEnd, "numberEnd", "19 ", 2},
		{numberEnd, "numberEnd", "1e+5", 4},
		{numberEnd, "numberEnd", "1E+5", 4},
		{numberEnd, "numberEnd", "1e-5", 4},
		{numberEnd, "numberEnd", "1e+0", 4},
		{numberEnd, "numberEnd", "1e+9", 4},
		{numberEnd, "numberEnd", "1e+", 2},
		{numberEnd, "numberEnd", "1e+a", 2},
		{numberEnd, "numberEnd", "1.", 1},
		{numberEnd, "numberEnd", "1.0", 3},
		{numberEnd, "numberEnd", "1.9", 3},
		{numberEnd, "numberEnd", "1.a", 1},
		{numberEnd, "numberEnd", "1$", 1},
		{lineEnd, "lineEnd", "\n", 0},
		{lineEnd, "lineEnd", "ab", 2},
	} {
		if got := c.f([]byte(c.src), 0); got != c.want {
			t.Errorf("%s(%q) is %d, want %d", c.name, c.src, got, c.want)
		}
	}
	for _, c := range []struct {
		src  string
		q    Quote
		want int
	}{
		{"\\\r", Double, 2},
		{"\\\r\n", Double, 3},
		{"\\\rx", Single, 2},
		{"\\", Double, 0},
		{"\\/", Slashy, 2},
		{"\\x", Slashy, 0},
		{"$$", DollarSlashy, 2},
		{"$/", DollarSlashy, 2},
		{"$x", DollarSlashy, 0},
	} {
		if got := escape([]byte(c.src), 0, c.q, Groovy24); got != c.want {
			t.Errorf("escape(%q, %d) is %d, want %d", c.src, c.q, got, c.want)
		}
	}
}
