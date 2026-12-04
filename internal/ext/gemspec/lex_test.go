package gemspec

import (
	"strconv"
	"strings"
	"testing"
)

// The lexer reads the tokens of Ruby a gemspec may hold before the
// assignment the reader reads, so the value after them is read, at its
// line: character literals and their control and meta escapes, globals,
// instance variables, numbers, symbols, a backslash that joins lines, the
// / and % that start a literal or an operator, and a heredoc's escapes and
// interpolations. ?\ before a line end is the character of the line end,
// as Ruby reads it, so the assignment after it is inside the statement
// and not literal. A token it cannot read refuses the file, naming the
// line.
// Planted breaks: globalEnd giving no end for a special global;
// continuation refusing a backslash before a CRLF; isValue reading ) as
// no value, which reads the / after it as a regex that runs past the
// assignment; controlEnd stopping at \M- before an escape.
func TestTheLexerReadsRubysTokens(t *testing.T) {
	for code, want := range map[string]string{
		`x = ?a; y = ?\n; z = ?\C-a; w = ?\M-\C-x; v = ?\c?; u = ?\c\M-a; q = ?é`: "",
		`x = a ? b : c; y = ?a1 ? 1 : 2`:                                          "",
		`x = $stdout; y = $0; z = $12; w = $-w; v = $~; u = $"`:                   "",
		`@x = 1; x = @y; z = @a1`:                                                 "",
		"x = 1 +\\\n  2":                                                          "",
		"x = 1 \\\r\n  + 2":                                                       "",
		`x = 1.5e-3 + 0x1F + 1_000r + 2E+5 + 1-2 + 3.foo + 1e+x`:                  "",
		`x = :"a#{1}"; y = :'b'; z = :@a; w = :$b; v = :a?; u = :a!; t = A::B`:    "",
		`q = {:a=>1, :b= => 2}; r = :a == :b; p = :a=~ /x/; o = :a=`:              "",
		`x = (1) / 2; y = [1] % 2; z = {a: 1}[:a] / 2; w = A / 2`:                 "",
		"f(a: /x/)\n/y/ =~ \"y\"\nf { next %w(a) if false }":                      "",
		"x = <<~A\n  \\n #{1} \\u{41} \\t\nA\ny = <<~'B'\n  \\u{zz} #{\nB":        "",
		"x = (1) / 2": "",
		"x = (1) if a\ny = b unless c\nz = [1] while false": "",
		"x = ?\\M-\\n + ?\\C-\\M-a":                         "",
		`x = "#{"a"}"`:                                      "",
		`x = "#{{a: 1}}"`:                                   "",
		`x = "#{1}" if true`:                                "",
		"x = <<~A\n  #{1}\nA":                               "",
		"x = <<~A\n\n  a\nA":                                "",
		"x = <<~\"A\"\n  a\nA":                              "",
		"x = <<\"\"\na\n":                                   "",
		"x = <<~s\n  a\ns":                                  "",
		"x = <<~A + \"b\"\nA":                               "",
		`x = a.b <<1`:                                       "",
		"=begin\ndef\n=end":                                 "",
		`xyz = Zed`:                                         "",
		`x = s.name!="y"`:                                   "",
		`x = :@@a`:                                          "",
		`x = :xs=`:                                          "",
		`x = :a=`:                                           "",
		`A ||= 1`:                                           "error: 2: the file assigns the constant A",
		`Z += 1`:                                            "error: 2: the file assigns the constant Z",
		"x = <<~X, A,\n  #{1}\nX\nb = 1":                    "error: 2: the file assigns the constant A",
		`x = 1.send(:y)`:                                    "error: 2: send could change",
		`x = A %w(a)`:                                       "error: 2: Ruby reads % after A as an operator",
		`x = $`:                                             "error: 2: a $ that names no global variable",
		`x = $-1`:                                           "error: 2: a $ that names no global variable",
		`x = @`:                                             "error: 2: an @ that names no variable",
		`x = @@`:                                            "error: 2: an @ that names no variable",
		`x = 1 \ y`:                                         "error: 2: a backslash in code that does not end its line",
		"x = <<~A \\\n  b\nA":                               "error: 2: a backslash joins the line of a heredoc's opener",
		"x = <<~A\n  \\u{zz}\nA":                            "error: 3: an escape Ruby does not read",
		"x = <<~A\n  #{\"a}\nA":                             "error: 3: a string crosses the line end of a heredoc's opener",
		"x = <<~A + \"a\nb\"\nA":                            "error: 2: a string crosses the line end of a heredoc's opener",
		`x = :/`:                                            "error: 2: the reader cannot tell whether : and / start",
		`x = :%w(a)`:                                        "error: 2: the reader cannot tell whether : and % start",
		`x = "\u{zz}"`:                                      "error: 2: an escape Ruby does not read",
		"x = ?\\":                                           "~3=s.version",
	} {
		if want == "" {
			want = strconv.Itoa(strings.Count(code, "\n")+3) + "=1"
		}
		body := code + "\ns.version = \"1\""
		if g := got(t, versionSpec, block(body)); !strings.HasPrefix(g, want) {
			t.Errorf("%q: got %s, want %s", code, g, want)
		}
	}
}
