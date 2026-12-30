package toolconfig

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// flat writes a tree as one line per scalar, path=text@line, ! after a
// computed one, sorted, so a test reads what a parse made.
func flat(n *node, prefix string, out *[]string) {
	switch n.shape {
	case scalar:
		mark := ""
		if n.computed {
			mark = "!"
		}
		*out = append(*out, fmt.Sprintf("%s=%s%s@%d", prefix, n.text, mark, n.line))
	case list:
		for i, item := range n.items {
			flat(item, fmt.Sprintf("%s[%d]", prefix, i), out)
		}
	default:
		for _, k := range n.keys {
			flat(n.field[k], prefix+"."+k, out)
		}
	}
}

func flatText(n *node) string {
	var out []string
	flat(n, "", &out)
	sort.Strings(out)
	return strings.Join(out, " ")
}

// The NEON reader reads the forms PHPStan's configurations use as Nette
// does: block mappings and lists by indentation, an item that opens a
// mapping, brackets over one line or several, quoted and plain strings and
// comments, and marks what Nette reads as another value. The rows after
// the first block are the review's, each as nette/neon 3.4.10 decoded it;
// TestNEONAgreesWithNette holds the reader to Nette over generated files.
func TestNEONReadsWhatNetteReads(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a: 1\nb: x # c\n# d\nc: 'it''s'\n", ".a=1@1 .b=x@2 .c=it's@4"},
		{"a:\n\t- x\n\t- 'y'\n", ".a[0]=x@2 .a[1]=y@3"},
		{"a:\n- x\n", ".a[0]=x@2"},
		{"a:\n  b:\n    c: 1\n  d: 2\n", ".a.b.c=1@3 .a.d=2@4"},
		{"l:\n  - message: '#foo#'\n    path: x.php\n  - y\n", ".l[0].message=#foo#@2 .l[0].path=x.php@3 .l[1]=y@4"},
		{"a: [x, 'y, z', [1]]\n", ".a[0]=x@1 .a[1]=y, z@1 .a[2][0]=1@1"},
		{"a: {b: 1, c: [2]}\nd: []\ne: {}\n", ".a.b=1@1 .a.c[0]=2@1"},
		{"a: [b: 1]\n", ".a.b=1@1"},
		{"a: yes\nb: true\nc: 1.5\nd: 0x1F\ne: 2024-01-01\nf: null\ng: -1\nh: \"a\\tb\"\ni: Foo(1, [2])\nj: ./src\n",
			".a=yes!@1 .b=true@2 .c=1.5!@3 .d=0x1F!@4 .e=2024-01-01!@5 .f=null!@6 .g=-1@7 .h=a\tb@8 .i=Foo(1, [2])!@9 .j=./src@10"},
		{"a:\nb: 1\n", ".a=!@1 .b=1@2"},
		{"\r\na: 1\r\nb: 2\r\n", ".a=1@2 .b=2@3"},
		{"k: \"x\\\" # y\" # z\n", `.k=x" # y@1`},
		{"", ""},
		{"a: it's # c\n", ".a=it's@1"},
		{"a: x\"y # c\n", `.a=x"y@1`},
		{"a:\n  - - x\n", ".a[0][0]=x@2"},
		{"a:\n  -\n  - x\n", ".a[0]=!@2 .a[1]=x@3"},
		{"a: [x=1]\n", ".a.x=1@1"},
		{"a: (x)\n", ".a[0]=x@1"},
		{"a: 1.\n", ".a=1.!@1"},
		{"a:\n\tb: 1\nc:\n  d: 1\n", ".a.b=1@2 .c.d=1@4"},
		{"a: {x}\n", ".a[0]=x@1"},
		{"-\ta: 1\n\tb: 2\n", "[0].a=1@1 [0].b=2@2"},
		{"a = 1\n", ".a=1@1"},
		{"a: [1,\n 2]\n", ".a[0]=1@1 .a[1]=2@2"},
		{"a: on\nb: 1_000\nc: 0X1F\nd: 2024-13-45x\n", ".a=on@1 .b=1_000@2 .c=0X1F@3 .d=2024-13-45x@4"},
		{"\ufeffa: \"\\u00e9\\ud83d\\ude00\\_\"\n", ".a=\u00e9\U0001F600\u00a0@1"},
		{"a: Foo (1) bar\n", ".a=Foo (1) bar!@1"},
	} {
		n, err := parseNEON([]byte(c.in), 1000)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := flatText(n); got != c.want {
			t.Errorf("%q:\ngot  %s\nwant %s", c.in, got, c.want)
		}
	}
}

// What Nette refuses the reader refuses, at the line, and so it does what
// it does not read as Nette does. The rows from "a: x=y" on are the
// review's, each refused by nette/neon 3.4.10.
func TestNEONRefusals(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a: '''\n x\n '''\n", "line 1: a multi-line string"},
		{"a: 1\na: 2\n", `line 2: the key "a" twice`},
		{"a: [x: 1, x: 2]\n", `line 1: the key "x" twice`},
		{"a:\n  b:\n\t\tc: 1\n", "line 3: indentation that mixes tabs and spaces"},
		{"a:\n\tb: 1\n  c: 1\n", "line 3: indentation that mixes tabs and spaces"},
		{"a:\n    b: 1\n  c: 2\n", "line 3: a line indented deeper"},
		{"a: 'x\n", `line 1: unexpected "'x"`},
		{"a: \"\\q\"\n", `line 1: the escape \q`},
		{"a: \"\\ud800\"\n", `line 1: the escape \u`},
		{"a: \"\\U0041\"\n", `line 1: the escape \U`},
		{"a: 1 2]\n", "line 1: unexpected"},
		{"a: Foo(1\n", "line 2: unexpected end"},
		{"a: [x: 1, y]\n", "line 1: a bracket that mixes items"},
		{"a: 1\n- x\n", "line 2: a block that mixes - items with keys"},
		{"[a]: 1\n", "line 1: a key that is not text"},
		{"1: x\n", "line 1: a key that is not text"},
		{"'1': x\n", "line 1: a key that is not text"},
		{"a: [0x1: x]\n", "line 1: a key that is not text"},
		{"Foo(1): x\n", "line 1: a key that is not text"},
		{"'a' b: 1\n", `line 1: unexpected "b"`},
		{"\xff: 1\n", "the file is not UTF-8"},
		{"a: 1\rb: 2\n", "line 1: a CR that ends no line"},
		{"a: `x`\n", "line 1: unexpected \"`x`\""},
		{"a: x=y\n", `line 1: unexpected "="`},
		{"a: foo:\n", `line 1: unexpected ":"`},
		{"a: x)\n", `line 1: unexpected ")"`},
		{"a: - x\n", `line 1: unexpected "-"`},
		// nette/neon 3.4.10 without bcmath refused the first three; 15
		// digits it reads.
		{"a: 0x8000000000000000\n", "line 1: the number 0x8000000000000000 has 16 digits or more"},
		{"a:\n  - 0o1777777777777777777777\n", "line 2: the number 0o1777777777777777777777 has 16"},
		{"a: [0b" + strings.Repeat("1", 64) + "]\n", "line 1: the number 0b111"},
	} {
		_, err := parseNEON([]byte(c.in), 10000)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %s", c.in, err, c.want)
		}
	}
	if n, err := parseNEON([]byte("a: 0x7FFFFFFFFFFFFFF\n"), 100); err != nil || flatText(n) != ".a=0x7FFFFFFFFFFFFFF!@1" {
		t.Errorf("15 hex digits: got %v, %v", n, err)
	}
	if _, err := parseNEON([]byte("a: [1, 2, 3, 4]\n"), 3); !errors.Is(err, errNEONBudget) {
		t.Errorf("budget: got %v", err)
	}
	if _, err := parseNEON([]byte("a: "+strings.Repeat("[", 500)+strings.Repeat("]", 500)+"\n"), 10000); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Errorf("500 brackets under a block, 501 levels: got %v", err)
	}
	if _, err := parseNEON([]byte(strings.Repeat("[", 500)+strings.Repeat("]", 500)+"\n"), 10000); err != nil {
		t.Errorf("500 levels: got %v", err)
	}
}

// A plain YAML scalar is literal when Psych and yaml.v3 both read it as its
// text, and computed otherwise.
func TestYAMLPlainScalars(t *testing.T) {
	for _, c := range []struct {
		in      string
		literal bool
	}{
		{"120", true}, {"-1", true}, {"0", true}, {"3.1", true}, {"true", true}, {"pending", true}, {"../base.yml", true}, {"-foo", true}, {"vendor/**/*", true},
		{"5m", true}, {"1h30m", true}, {"0x10", false}, {"1:20", false}, {"010", false}, {"1_000", false}, {"3.10", false}, {"1e3", false}, {"yes", false}, {"Off", false}, {"True", false},
		{"~", false}, {"", false}, {":sym", false}, {".5", false}, {"-.inf", false}, {".NaN", false}, {"+1", false}, {"2024-01-01", false}, {"=", false},
		// Psych 5.2.2 read these as Infinity, -Infinity and NaN, a signed
		// NaN as a string, and the long fractions as the floats
		// 1000000000.0 and 123456789012345.12; 0.000001 is the float it
		// writes.
		{".iNf", false}, {"-.iNF", false}, {".nAn", false}, {"+.InF", false}, {"+.NaN", true}, {"-.nan", true},
		{"1000000000.00000001", false}, {"123456789012345.12345678901234", false}, {"0.000001", true}, {"99.99", true},
	} {
		if got := plainLiteral(c.in); got != c.literal {
			t.Errorf("%q: literal %v, want %v", c.in, got, c.literal)
		}
	}
	n, err := parseYAML([]byte("a: &x\n  - 1\nb: *x\nc: |\n  0x10\nd: '0x10'\n"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := flatText(n); got != ".a[0]=1@2 .b[0]=1@2 .c=0x10\n@4 .d=0x10@6" {
		t.Errorf("got %s", got)
	}
	if _, err := parseYAML([]byte("a: &a [1, 1, 1, 1]\nb: [*a, *a, *a, *a]\n"), 10); !errors.Is(err, errYAMLBudget) {
		t.Errorf("budget: got %v", err)
	}
	if _, err := parseYAML([]byte("a: 1\u2028b: 2\n"), 10); err == nil || !strings.Contains(err.Error(), "NEL, LS or PS") {
		t.Errorf("LS: got %v", err)
	}
	if _, err := parseYAML([]byte("yes: 1\n"), 10); err == nil || !strings.Contains(err.Error(), "reads as another value than a string") {
		t.Errorf("key yes: got %v", err)
	}
	// Psych 5.2.2 raised ArgumentError on each of these, a value or a
	// key, and RuboCop 1.93.0 loaded no file; yaml.v3 reads a string.
	for _, in := range []string{"a: .e+5\n", "a: [x, .E-3]\n", "a:\n  b: -.e+1\n", "a: +.e+1\n", "a:\n  .e+5: 1\n", "a: &x .e+5\nb: *x\n"} {
		if _, err := parseYAML([]byte(in), 100); err == nil || !strings.Contains(err.Error(), "which Psych takes for a float and fails to read") {
			t.Errorf("%q: got %v", in, err)
		}
	}
	for _, in := range []string{"a: '.e+5'\n", "a: .e5\n", "a: 1.e+5\n"} {
		if _, err := parseYAML([]byte(in), 100); err != nil {
			t.Errorf("%q: got %v", in, err)
		}
	}
}

// RuboCop 1.93.0 (Psych 5.2.2, Ruby 3.4.13, in a pod) failed to load each
// file whose row is true, with "Tried to load unspecified class: Date" or
// Time, and loaded the rest: a date even Date would refuse, as 2024-02-30,
// still fails, while a month or day the date pattern does not take is a
// string unless TIME takes it. A quoted or block scalar is a string.
// A plain scalar with a line break in it, from a blank line, is a String
// too. Planted breaks: psychRaises without psychTimestamp, psychTime
// without its leading -?, psychRaises refusing a quoted scalar, and
// psychRaises refusing a scalar with a line break.
func TestYAMLDatesRuboCopFailsToLoad(t *testing.T) {
	for _, c := range []struct {
		in    string
		fails bool
	}{
		{"a: 2024-01-01\n", true}, {"a: 2024-02-30\n", true}, {"a: 2024-1-1\n", true}, {"a: 2024-00-00\n", true},
		{"a: 2024-13-01\n", false}, {"a: 2024-01-32\n", false}, {"a: -2024-01-01\n", false}, {"a: 12024-01-01\n", false},
		{"a: '2024-01-01'\n", false}, {"a: \"2024-01-01\"\n", false}, {"a: |\n  2024-01-01\n", false},
		{"2024-01-01: 1\n", true}, {"a: [x, 2024-01-01]\n", true},
		{"a: 2001-12-14T21:59:43.10-05:00\n", true}, {"a: 2001-12-14T21:59:43Z\n", true}, {"a: 2001-12-14t21:59:43\n", true},
		{"a: 2001-12-14 21:59:43.10 -5\n", true}, {"a: 2001-12-14  21:59:43\n", true}, {"a: 2001-12-14 21:59:43 +05:30\n", true},
		{"a: 2001-12-14T21:59:43+0530\n", true}, {"a: 2001-12-14 21:59:43 Z\n", true}, {"a: 2001-12-14T21:59:43.123456789\n", true},
		{"a: 2001-12-14T21:59:43.\n", true}, {"a: -2001-12-14T21:59:43\n", true}, {"a: 2001-13-45T25:61:61\n", true},
		{"a: 2001-1-2T3:04:05\n", true}, {"a: 2001-12-14T21:59\n", false}, {"a: 2001-12-14T21:59:43+05:3\n", false},
		{"a: 2001-12-14T21:59:43Zx\n", false}, {"2001-12-14 21:59:43: 1\n", true}, {"a: '2001-12-14T21:59:43Z'\n", false},
		{"a: [2001-12-14 21:59:43.10 -5]\n", true},
		{"a: 2024-01-01\n\n  12:00:00\n", false}, {"a: 2024-01-01T12:00:00\n\n  Z\n", false}, {"a: 2024-01-01\n  12:00:00\n", true},
	} {
		_, err := parseYAML([]byte(c.in), 100)
		if fails := err != nil && strings.Contains(err.Error(), "which Psych reads as a Date or a Time, a class RuboCop does not load"); fails != c.fails || !c.fails && err != nil {
			t.Errorf("%q: got %v, want RuboCop failing %v", c.in, err, c.fails)
		}
	}
}

// A plain YAML scalar that starts with a digit is literal when Psych and
// yaml.v3 both read it as a string, such as golangci-lint's timeout: 5m,
// and computed otherwise; a canonical integer or float stays literal. Each
// row is what Psych 5.2.2 (Ruby 3.4.13) read the form as, a String or not,
// beside a: in a pod; yaml.v3 is asked here. Planted break: digitString
// without its Psych patterns, which takes 1:20 as literal.
func TestYAMLDigitScalarsAgreeWithPsych(t *testing.T) {
	for _, c := range []struct {
		s     string
		psych bool
	}{
		{"5m", true}, {"1h30m", true}, {"2s", true}, {"3rd", true}, {"1:20", false}, {"1:20.5", false},
		{"1.2.3", true}, {"1e3", true}, {"1_000", false}, {"1,000", false}, {"0b101", false}, {"0x1F", false},
		{"0o17", true}, {"017", false}, {"08", true}, {"09", true}, {"2024-01-01", false}, {"2024-1-1", false},
		{"2024-01-01T10:00:00Z", false}, {"1.5", false}, {"1.", false}, {"1.0", false}, {"12:30:45", false}, {"1_0m", true},
		{"0.5s", true}, {"10.0.0.1", true}, {"1-2", true}, {"1/2", true}, {"1e", true}, {"3d6", true},
		{"007", false}, {"1__0", true}, {"1,0", false}, {"1.5e+3", false}, {"1.5e3", true}, {"1.2.3.4", true},
		{"1:2:3:4", true}, {"1:60", true}, {"8080:80", true}, {"1_", true}, {"0x", true}, {"0b", true},
		{"1_000_", true}, {"2024-13-45", true}, {"9999-99-99", true}, {"1:2", false}, {"1.5.6e3", true}, {"3.10", false},
		{"120", false}, {"0", false}, {"-1", false}, {"1.5e-3", false}, {"2e+5", true}, {"1x", true},
		{"0_7", false}, {"0,7", false}, {"1:20:30.5", false}, {"v1", true}, {"1+1", true}, {"1:20:-1", true},
		// Psych 5.2.2 read these as strings: INTEGER wants a digit.
		{"0b_", true}, {"0x_", true}, {"0b,", true}, {"0x,_", true}, {"0,", true}, {"0b__", true}, {"0b_1", false}, {"0x__1", false},
	} {
		both := c.psych && (&yaml.Node{Kind: yaml.ScalarNode, Value: c.s}).ShortTag() == "!!str"
		canonical := canonicalInt.MatchString(c.s) || literalFloat(c.s)
		if got := plainLiteral(c.s); got != (both || canonical) {
			t.Errorf("%q: literal %v; Psych reads a string %v, both %v", c.s, got, c.psych, both)
		}
	}
}

// TestNEONUnicodeEscape holds the \u reader to each case it decides: digits
// in either case, a surrogate pair, a high surrogate with no low one after
// it or a wrong one, a low surrogate alone or before another, too few
// digits and a digit that is not hex. Each row is s after the backslash.
func TestNEONUnicodeEscape(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want rune
		n    int
	}{
		{`u0041`, 'A', 5},
		{`u00e9x`, 0xe9, 5},
		{`u00C9`, 0xc9, 5},
		{`uABCD`, 0xabcd, 5},
		{`ud83d\ude00`, 0x1f600, 11},
		{`uD83D\uDE00`, 0x1f600, 11},
		{`ud83d`, 0, 0},
		{`ud83dx\ude00`, 0, 0},
		{`ud83dxude00`, 0, 0},
		{`ud83d\u0041`, 0, 0},
		{`ud83d\ue000`, 0, 0},
		{`ude00`, 0, 0},
		{`ude00\ude00`, 0, 0},
		{`u00e`, 0, 0},
		{`u00g9`, 0, 0},
		{`u00G9`, 0, 0},
		{`u00/9`, 0, 0},
	} {
		r, n := utf16Escape(tc.s)
		if r != tc.want || n != tc.n {
			t.Errorf("utf16Escape(%q) = %U, %d; want %U, %d", tc.s, r, n, tc.want, tc.n)
		}
	}
}
