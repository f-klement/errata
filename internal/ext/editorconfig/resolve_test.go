package editorconfig

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// rooted is a root .editorconfig that says root = true, then text.
func rooted(text string) wire.File { return accepttest.File(".editorconfig", "root = true\n"+text) }

// The value is the last pair of the key in a matching section, the later
// section and the nearer file winning; its text, file and line are the
// pair's. Planted breaks: read walking the chain nearest file first;
// section keeping the first pair of a key.
func TestTheLaterSectionAndTheNearerFileWin(t *testing.T) {
	root := rooted("[*]\nk = root\n[*.go]\nk = go\nother = 1\n")
	sameCells(t, ext.Extract(t, specOf("main.go", "k"), root), ".editorconfig:5=go [k]")
	sameCells(t, ext.Extract(t, specOf("src/main.go", "k"), root, accepttest.File("src/.editorconfig", "[*]\nk = near\n[*.c]\nk = c\n")),
		"src/.editorconfig:2=near [k]")
	sameCells(t, ext.Extract(t, specOf("src/main.go", "k"), root, accepttest.File("src/.editorconfig", "[*.c]\nk = c\n")),
		".editorconfig:5=go [k]")
	sameCells(t, ext.Extract(t, specOf("main.go", "k"), rooted("[*]\nk = 1\nk = 2\n")), ".editorconfig:4=2 [k]")
}

// root = true in a file's preamble ends the chain there, in any case of
// key and value, and the files above it are not read; root in a section is
// a pair like any other. Planted breaks: chain going on past a root file;
// preamble comparing "true" with ==; chain ending at a file whose root
// is false.
func TestRootTrueEndsTheChain(t *testing.T) {
	near := accepttest.File("src/.editorconfig", "ROOT = True\n[*]\nk = near\n")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "k"), near), "src/.editorconfig:3=near [k]")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "j"), near, rooted("[*]\nk = far\nj = far\n")),
		"no value: no section of src/.editorconfig that matches src/a.go sets j")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "j"), accepttest.File("src/.editorconfig", "root = false\n"), rooted("[*]\nj = far\n")), ".editorconfig:3=far [j]")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "j"), accepttest.File("src/.editorconfig", "[*]\nroot = true\nk = near\n"), rooted("[*]\nj = far\n")),
		".editorconfig:3=far [j]")
}

// Protocol 3's search sends every .editorconfig there is from the path's
// directory up to the root, so one the request lacks is not there, and a
// file of another name, .EditorConfig among them, is passed over, as the
// cores pass over it on a file system that keeps case. Planted breaks:
// chain stopping at the first directory with no file; chain reading a
// path in any case; notSet naming no file when there is none.
func TestASearchedFileThatIsNotThereIsAbsent(t *testing.T) {
	sameCells(t, ext.Extract(t, specOf("src/pkg/a.go", "k"), rooted("[*]\nk = v\n")), ".editorconfig:3=v [k]")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "k"), accepttest.File("src/.editorconfig", "[*]\nk = v\n")), "src/.editorconfig:2=v [k]")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "k"), rooted("[*]\nk = root\n"), accepttest.File("src/.EditorConfig", "root = true\n[*]\nk = other\n"), accepttest.File("src/x.ini", "[")),
		".editorconfig:3=root [k]")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "k")),
		"no value: there is no .editorconfig from the directory of src/a.go up to the root to set k; no .editorconfig from its directory up to the root says root = true, so one above the root, which errata does not read, may set it")
}

// errata sends an entry's file: under the path the config writes, which
// may not be clean. chain finds such a file under its clean name, so the
// nearer file still wins, and the value names the path as sent. The three
// cores give tab for each. Planted break: chain keying the files by the
// path as sent.
func TestAFileSentUnderAPathNotWrittenCleanIsInTheChain(t *testing.T) {
	root := rooted("[*]\nindent_style = space\n")
	for _, p := range []string{"./src/.editorconfig", "src/./.editorconfig", "src//.editorconfig", "src/../src/.editorconfig"} {
		sameCells(t, ext.Extract(t, specOf("src/a.go", "indent_style"), root, accepttest.File(p, "[*]\nindent_style = tab\n")),
			p+":2=tab [indent_style]")
	}
}

// No pair of the key in a matching section is no value, naming the files
// read, and saying a file above the root may set it when none says root =
// true; unset is no value naming its pair. Planted breaks: notSet dropping
// the unrooted note; reply returning unset as a value.
func TestNoValueSaysWhy(t *testing.T) {
	sameCells(t, ext.Extract(t, specOf("a.go", "k"), rooted("[*.c]\nk = c\n")),
		"no value: no section of .editorconfig that matches a.go sets k")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "k"), accepttest.File(".editorconfig", ""), accepttest.File("src/.editorconfig", "[*.c]\nk = c\n")),
		"no value: no section of .editorconfig, src/.editorconfig that matches src/a.go sets k; no .editorconfig from its directory up to the root says root = true, so one above the root, which errata does not read, may set it")
	sameCells(t, ext.Extract(t, specOf("src/a.go", "charset"), rooted("[*]\ncharset = utf-8\n"), accepttest.File("src/.editorconfig", "[*.go]\ncharset = UNSET\n")),
		"no value: src/.editorconfig:2 unsets charset for src/a.go")
	sameCells(t, ext.Extract(t, specOf("a.go", "k"), rooted("[*]\nk = unset\n")), "no value: .editorconfig:3 unsets k for a.go")
}

// Keys are read in any case. The values of the keys the specification
// defines are lowered, but tab_width's and any other key's keep their case.
// Planted breaks: pair keeping the key's case; tab_width added to lowered.
func TestKeysAndKnownValuesAreLowered(t *testing.T) {
	text := rooted("[*]\nIndent_Style = Space\nEnd_Of_Line = CRLF\nTab_Width = Ab\nMy_Key = Mixed Case\n")
	for key, want := range map[string]string{
		"indent_style": ".editorconfig:3=space [indent_style]",
		"END_OF_LINE":  ".editorconfig:4=crlf [end_of_line]",
		"tab_width":    ".editorconfig:5=Ab [tab_width]",
		"my_key":       ".editorconfig:6=Mixed Case [my_key]",
	} {
		sameCells(t, ext.Extract(t, specOf("a.go", key), text), want)
	}
	got := ext.Extract(t, specOf("a.go", "charset"), rooted("[*]\ncharset = UTF-8 É\n"))
	if got.Error == nil || !strings.Contains(*got.Error, "a value of charset that is not ASCII") {
		t.Errorf("got %s", cells(got))
	}
}

// The cores derive indent_size from indent_style tab, tab_width from
// indent_size, and an indent_size of tab from tab_width; a derived value
// is the text of the pair it comes from, at that pair. Planted breaks, one
// each: styleSetsSize, sizeSetsWidth and widthSetsSize doing nothing.
func TestTheCoresDeriveTheKeysOfIndentation(t *testing.T) {
	for _, tc := range []struct{ text, key, want string }{
		{"indent_style = tab\n", "indent_size", ".editorconfig:3=tab [indent_size]"},
		{"indent_style = tab\nindent_size = 2\n", "indent_size", ".editorconfig:4=2 [indent_size]"},
		{"indent_size = 4\n", "tab_width", ".editorconfig:3=4 [tab_width]"},
		{"indent_size = 4\ntab_width = 8\n", "tab_width", ".editorconfig:4=8 [tab_width]"},
		{"indent_size = tab\n", "tab_width", "no value: no section of .editorconfig that matches a.go sets tab_width"},
		{"indent_size = tab\ntab_width = 8\n", "indent_size", ".editorconfig:4=8 [indent_size]"},
		{"indent_style = tab\ntab_width = 3\n", "indent_size", ".editorconfig:4=3 [indent_size]"},
		{"indent_style = space\n", "indent_size", "no value: no section of .editorconfig that matches a.go sets indent_size"},
	} {
		sameCells(t, ext.Extract(t, specOf("a.go", tc.key), rooted("[*]\n"+tc.text)), tc.want)
	}
}

// A derivation errata cannot finish is refused: with no root = true a
// file above the root may set the key it found unset, and a tab_width
// with a capital letter that an indent_size of tab takes is lowered by
// editorconfig-core-c alone. Planted breaks: derive passing a derived
// value with no root; widthSetsSize taking a capital letter.
func TestADerivationErrataCannotFinishIsRefused(t *testing.T) {
	for _, tc := range []struct {
		f    wire.File
		key  string
		want string
	}{
		{accepttest.File(".editorconfig", "[*]\nindent_size = 4\n"), "tab_width", "one above the root, which errata does not read, may set that key"},
		{accepttest.File(".editorconfig", "[*]\nindent_size = tab\n"), "indent_size", "one above the root, which errata does not read, may set that key"},
		{rooted("[*]\nindent_size = tab\ntab_width = X\n"), "indent_size", `takes tab_width's "X", which editorconfig-core-c lowers`},
	} {
		got := ext.Extract(t, specOf("a.go", tc.key), tc.f)
		if got.Error == nil || !strings.Contains(*got.Error, tc.want) {
			t.Errorf("%s: got %s, want an error with %q", tc.f.Data, cells(got), tc.want)
		}
	}
	sameCells(t, ext.Extract(t, specOf("a.go", "indent_size"), accepttest.File(".editorconfig", "[*]\nindent_size = 4\n")),
		".editorconfig:2=4 [indent_size]")
}

// Each glob form matches as the three cores match it, a glob with no /
// in the file's directory and below, one with a / from the file's
// directory. Planted breaks, each its rows': star writing .*; the
// implied (?:|.*/) dropped; ? matching a /; classSet ignoring !; choice
// joining with no |; numberRange's bounds swapped; the leading / kept.
func TestGlobsMatchAsTheCoresMatch(t *testing.T) {
	for _, tc := range []struct {
		glob, dir, path string
		want            bool
	}{
		{"*.go", ".", "a.go", true}, {"*.go", ".", "src/a.go", true}, {"*.go", "src", "a.go", false},
		{"*", ".", "src/a.go", true}, {"src/*.go", ".", "src/a.go", true}, {"src/*.go", ".", "src/x/a.go", false},
		{"src/**.go", ".", "src/x/a.go", true}, {"src/**/a.go", ".", "src/a.go", true}, {"/a.go", ".", "a.go", true},
		{"/a.go", ".", "x/a.go", false}, {"a.go", "x", "x/a.go", true}, {"x/a.go", "x", "x/a.go", false},
		{"?.go", ".", "a.go", true}, {"?.go", ".", "ab.go", false}, {"a?b", ".", "a/b", false},
		{"[ab].go", ".", "b.go", true}, {"[!ab].go", ".", "b.go", false}, {"[!ab].go", ".", "c.go", true},
		{"[a-c].go", ".", "b.go", true}, {"[a-c].go", ".", "d.go", false},
		{"{a,b}.go", ".", "b.go", true}, {"{a,b}.go", ".", "c.go", false}, {"{a,{b,c}}.go", ".", "c.go", true},
		{"a{,.min}.js", ".", "a.min.js", true}, {"a{,.min}.js", ".", "a.js", true}, {"{a}.go", ".", "{a}.go", true},
		{"{a}.go", ".", "a.go", false}, {"{}.go", ".", "{}.go", true},
		{"f{1..12}", ".", "f7", true}, {"f{1..12}", ".", "f13", false}, {"f{-3..3}", ".", "f-2", true},
		{"{0..10}.go", ".", "10.go", true}, {"{0..3}.go", ".", "1.go", true},
	} {
		g, err := compileGlob(tc.glob, tc.dir)
		if err != nil {
			t.Errorf("[%s] in %s: %v", tc.glob, tc.dir, err)
			continue
		}
		if got, err := g.match(tc.path); got != tc.want || err != nil {
			t.Errorf("[%s] in %s against %s: got %v, %v; want %v", tc.glob, tc.dir, tc.path, got, err, tc.want)
		}
	}
}

// A glob form the cores read differently is refused, at compile or at the
// match whose answer they differ on. Planted breaks, one at a time:
// checkGlob passing a \, or a name past maxSectionLen; checkDoubleStar
// passing each of its three cases; checkRange passing a range across
// kinds; brace passing a {n1..n2} inside a choice; choice passing a / or a
// **; compileGlob passing two ranges with no wildcard; match comparing the
// strict and loose expressions no more; the narrow check dropped; the
// canonical check of a number dropped; match passing the number 0, which
// editorconfig-core-c and -py refuse and -js matches.
func TestGlobsTheCoresReadDifferentlyAreRefused(t *testing.T) {
	for _, tc := range []struct{ glob, dir, path, want string }{
		{`a\*`, ".", "a", `a \`},
		{"a***", ".", "a", "three * in a row"},
		{"a/../b", ".", "b", "a name ., .. or empty"},
		{"a//b", ".", "a/b", "a name ., .. or empty"},
		{"x", "{a}", "{a}/x", "the directory {a} holds one of"},
		{"a**b", ".", "ab", "a ** in a name with no /"},
		{"x/**/**/b", ".", "x/b", "two names ** in a row"},
		{"{,a}**/b", ".", "b", "a ** beside a brace's"},
		{"a}", ".", "a}", "a } that closes no {"},
		{"{a", ".", "{a", "a { that no } closes"},
		{"[a", ".", "[a", "a [ that no ] closes"},
		{"f{3..1}", ".", "f2", "runs backwards"},
		{"f{1..3}*", ".", "f2", "beside a wildcard"},
		{"a[!b]c", ".", "a/c", "a class [!...] at a /"},
		{"?.go", ".", "é.go", "a ? or a class, against a path that is not ASCII"},
		{"f{1..3}", ".", "f02", "the number 02 against {1..3}"},
		{strings.Repeat("a", 1025), ".", "a", "a section name of 1025 bytes"},
		{"[9-a]", ".", "a", "the range 9-a in a class"},
		{"{a,{1..3}}", ".", "a", "a {n1..n2} inside a choice"},
		{"{a/b,c}", ".", "c", "holds a / or a **"},
		{"{x**y,c}/z", ".", "c/z", "holds a / or a **"},
		{"f{1..3}{4..6}", ".", "f15", "beside a wildcard or another"},
		{"{0..3}.go", ".", "0.go", "the number 0 against {0..3}"},
		{"{0..10}.go", ".", "0.go", "the number 0 against {0..10}"},
		{"{-3..3}.go", ".", "0.go", "the number 0 against {-3..3}"},
		{"{0..3}/a.go", ".", "0/a.go", "the number 0 against {0..3}"},
		{"a{0..3}b.go", ".", "a0b.go", "the number 0 against {0..3}"},
	} {
		g, err := compileGlob(tc.glob, tc.dir)
		if err == nil {
			_, err = g.match(tc.path)
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("[%s] in %s against %s: got %v, want an error with %q", tc.glob, tc.dir, tc.path, err, tc.want)
		}
	}
}

// A section is compiled and matched only when it sets a key the answer
// rests on, so a glob the cores read differently fails only the keys of
// its section. Planted break: section compiling every section.
func TestOnlyTheSectionsOfTheKeyCount(t *testing.T) {
	text := rooted("[{a]\nother = 1\n[*]\nk = v\n")
	sameCells(t, ext.Extract(t, specOf("a.go", "k"), text), ".editorconfig:5=v [k]")
	got := ext.Extract(t, specOf("a.go", "other"), text)
	if got.Error == nil || !strings.Contains(*got.Error, ".editorconfig:2: the section [{a] sets other, and its glob holds a { that no } closes") {
		t.Errorf("got %s", cells(got))
	}
}

// A section whose glob editorconfig-core-py cannot compile makes it give
// no property at all, whatever the key. A class that class refuses is such
// a glob in most forms, so a section with one is refused at its line in
// every file of the chain, even when it sets no key the answer
// rests on; a glob core-py compiles, such as {a, still fails only the
// keys of its section (TestOnlyTheSectionsOfTheKeyCount). Planted breaks,
// one at a time: section not calling checkClasses; checkClasses passing an
// unclosed [, reading only the first class, or not calling classSet.
func TestASectionCorePyCannotCompileIsRefusedWhateverTheKey(t *testing.T) {
	for _, name := range []string{"a[b", "[]", "[!]", "[z-a]", "[9-0]", "[!9-0]", "[a-Z]", "[ö-ä]", "x[", "{a,[}", `[\]`, `[a-\]`, `a\[b`,
		"[a]b[", "[ab][a-Z]", "a[ba{0..3}[!a]", "[a,b]", "[{a}]"} {
		for i, f := range []wire.File{accepttest.File(".editorconfig", "["+name+"]\nj = 1\n"), rooted("[" + name + "]\nj = 1\n[*]\nk = v\n")} {
			got := ext.Extract(t, specOf("src/a.go", "k"), f, accepttest.File("src/.editorconfig", "[*]\nk = v\n"))
			want := ".editorconfig:" + strconv.Itoa(i+1) + ": the section [" + name + "]: "
			if got.Error == nil || !strings.HasPrefix(*got.Error, want) || !strings.Contains(*got.Error, "editorconfig-core-py fails its whole read") {
				t.Errorf("[%s] in %q: got %s, want an error starting %q", name, f.Data, cells(got), want)
			}
		}
	}
	for _, name := range []string{"{a", "***", "}", "{3..1}", "[a]b]", "[-a]", "[a-]", "a]"} {
		sameCells(t, ext.Extract(t, specOf("a.go", "k"), rooted("["+name+"]\nj = 1\n[*]\nk = v\n")), ".editorconfig:5=v [k]")
	}
}

// editorconfig-core-py opens a group for a { when no } closes it before a
// comma and the name holds as many { as } with no \ before them; a group
// no } closes then fails its compile, and its whole read. A section whose
// braces do that is refused whatever key it sets, in the root file and in
// a farther one. The names core-py compiles still give k. Planted breaks:
// the file reader not calling checkBraces; pyBraces passing an open
// group; brace not recursing into a {...} with no comma; the scan not
// honouring a \, or starting unescaped after a \{; unescapedCount
// counting an escaped brace; step taking a \ after a \ as escaping;
// pyGlob leaving out the directory, or keeping it before a //; bracket
// reading the text before a /.
func TestASectionWhoseBracesCorePyCannotCompileIsRefused(t *testing.T) {
	for _, name := range []string{"}{", "}a{", "a}b{c", `\{`, `a\{`, `x\{y\}`, "}3{a", "!}{a", "**}{z",
		`{x\{}`, `a{\{}`, `{\\{}`, `\{,}{`, `\\{\}`, "}{{,}"} {
		for i, f := range []wire.File{accepttest.File(".editorconfig", "["+name+"]\nj = 1\n"), rooted("[" + name + "]\nj = 1\n[*]\nk = v\n")} {
			got := ext.Extract(t, specOf("src/a.go", "k"), f, accepttest.File("src/.editorconfig", "[*]\nk = v\n"))
			want := ".editorconfig:" + strconv.Itoa(i+1) + ": the section [" + name + "]: a { that editorconfig-core-py reads as a choice"
			if got.Error == nil || !strings.HasPrefix(*got.Error, want) {
				t.Errorf("[%s] in %q: got %s, want an error starting %q", name, f.Data, cells(got), want)
			}
		}
	}
	for _, name := range []string{"{a", "}", "{", "}{}", `\}`, `\{a}`, `a\}`, "{a,b}", "{1..3}x{", "x{{a}}", `\#{`,
		"{}{a,b}x{", `{1..2\{}`, `{a\,}{`, `\{\}`, `\{\\}`} {
		sameCells(t, ext.Extract(t, specOf("a.go", "k"), rooted("["+name+"]\nj = 1\n[*]\nk = v\n")), ".editorconfig:5=v [k]")
	}
	directoryRows(t)
}

// core-py joins a name with a / to the file's directory, whose braces then
// count, and copies a [ before a / unread. Each row is a section of
// dir/.editorconfig, and whether core-py fails.
func directoryRows(t *testing.T) {
	t.Helper()
	for _, row := range []struct {
		dir, name string
		fails     bool
	}{{"p}", "x/{", true}, {"p}", "/x/{", true}, {"p}", "{", false}, {"p}", "//x/{", false}, {"}[{,", "x/a", false}, {"q", "x/}{", true}} {
		got := ext.Extract(t, specOf(row.dir+"/a.go", "k"), rooted("[*]\nk = v\n"), accepttest.File(row.dir+"/.editorconfig", "["+row.name+"]\nj = 1\n"))
		refused := got.Error != nil && strings.Contains(*got.Error, "a { that editorconfig-core-py reads as a choice")
		if refused != row.fails || !row.fails && strings.Join(cells(got), "") != ".editorconfig:3=v [k]" {
			t.Errorf("[%s] in %s: got %s, want refused %v", row.name, row.dir, cells(got), row.fails)
		}
	}
}

// A file the cores read differently is refused at the line that shows it,
// whatever the key. Planted breaks, one at a time: parseFile passing a
// file not UTF-8; line passing a comment after blanks; checkLine passing a
// long line or a CR; section passing a missing ] or a ; in the name; pair
// passing a : in the key; preamble passing root twice.
func TestAFileTheCoresReadDifferentlyIsRefused(t *testing.T) {
	for text, want := range map[string]string{
		"root = true\n\xff":                         " is not UTF-8, which the specification requires",
		"root = true\n  ; c\n":                      ":2: a comment after blanks",
		"root = true\n[*]\nk : v\n":                 ":3: a line that is no section, pair or comment",
		"root = true\n[*]\na:b = v\n":               ":3: a : before the first =",
		"root = true\n[*]\n= v\n":                   ":3: a pair with no key",
		"root = true\n[*]\né = v\n":                 ":3: a key that is not ASCII",
		"root = true\n[*\n":                         ":2: a line that starts with [ and does not end with ]",
		"root = true\n[]\n":                         ":2: a section with no name",
		"root = true\n[a;b]\n":                      ":2: a section whose name holds ; or #",
		"root = true\nroot = true\n":                ":2: root set twice in the preamble",
		"root = true\n[*]\nk = a\rb\n":              ":3: a CR that ends no line",
		"root = true\n[*]\nk = a\x00\n":             ":3: the character U+0000",
		"root = true\n[*]\nk = a \n":                ":3: the character U+00A0",
		"root = true\n" + strings.Repeat("a", 4951): ":2: a line of 4951 bytes",
	} {
		got := ext.Extract(t, specOf("a.go", "x"), accepttest.File(".editorconfig", text))
		if got.Error == nil || !strings.Contains(*got.Error, ".editorconfig"+want) {
			t.Errorf("%.40q: got %s, want an error with %q", text, cells(got), want)
		}
	}
	sameCells(t, ext.Extract(t, specOf("a.go", "k"), accepttest.File(".editorconfig", "\ufeffroot = true\r\n[*]\r\n  k\t=\tv w \r\n; c\r\n# c\r\n")),
		".editorconfig:3=v w [k]")
}

// A value the cores hand on differently is refused, at its pair. Planted
// breaks, each its row's: the checks of checkValue, one at a time; jsonish
// taking 16 digits, which editorconfig-core-js rounds past 2^53.
func TestAValueTheCoresHandOnDifferentlyIsRefused(t *testing.T) {
	for value, want := range map[string]string{
		"a ;b":                    "a ; or # after a blank",
		"a\t#b":                   "a ; or # after a blank",
		`"a"`:                     "reads as JSON",
		"4.50":                    "reads as JSON",
		"1e3":                     "reads as JSON",
		"[1, 2]":                  "reads as JSON",
		"Unset":                   "the specification's unset may or may not be",
		strings.Repeat("v", 4097): "a value of 4097 bytes",
		"1234567890123456":        "reads as JSON",
		"9999999999999999":        "reads as JSON",
	} {
		got := ext.Extract(t, specOf("a.go", "k"), rooted("[*]\nk = "+value+"\n"))
		if got.Error == nil || !strings.HasPrefix(*got.Error, ".editorconfig:3: ") || !strings.Contains(*got.Error, want) {
			t.Errorf("%.20q: got %s, want an error with %q", value, cells(got), want)
		}
	}
	for _, value := range []string{"true", "12", "-3", "a;b", "a#b", "null", "123456789012345", "-999999999999999"} {
		sameCells(t, ext.Extract(t, specOf("a.go", "k"), rooted("[*]\nk = "+value+"\n")), ".editorconfig:3="+value+" [k]")
	}
}

// The matching work is bounded by max_bytes: past it the read is refused.
// Planted break: section never charging the budget.
func TestMatchingIsBoundedByMaxBytes(t *testing.T) {
	files := []wire.File{rooted(strings.Repeat("[*.c]\nk = v\n", 50))}
	r := spec{path: "a.go", key: "k"}.resolve(files, 100)
	if r.Error == nil || !strings.Contains(*r.Error, "passes 8 times max_bytes of work; raise max_bytes") {
		t.Fatalf("got %s", cells(r))
	}
	sameCells(t, spec{path: "a.go", key: "k"}.resolve(files, 1<<20), "no value: no section of .editorconfig that matches a.go sets k")
}
