package bazel

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bazel-contrib/buildtools/v10/build"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A comment line between an if's one line suite and its elif or else,
// which buildtools refuses and Bazel 9.3.3 reads, is read: in a def of a
// .bzl file as the values of the calls in each branch, not literal; a #
// inside a string beside it stays in the string. At the top of a file,
// where Bazel refuses any if statement, the error is Bazel's reason, not
// buildtools' syntax error. A file that does not parse without its
// comments either is buildtools' error on the file as written. Planted
// breaks: parse returning the first error without trying the copy;
// uncommented blanking inside a string; parse returning the copy's error;
// parse reading the nil copy of a file with no comment, which buildtools
// reads as an empty file.
func TestACommentLineBeforeAnElifIsRead(t *testing.T) {
	bzl := accepttest.File("defs.bzl", "x = f(v = \"\"\"a\n# b\"\"\")\n"+
		"def m(c):\n"+
		"    if c: f(v = \"#1\")\n"+
		"    # one\n"+
		"# two\n"+
		"    elif d: f(v = '#2')\n"+
		"\n"+
		"        # three\n"+
		"    else: f(v = 3)\n")
	same(t, read(t, "f", "v", "", bzl),
		"defs.bzl:1=a\n# b key v",
		"defs.bzl:4=#1 (not literal) key v",
		"defs.bzl:7=#2 (not literal) key v",
		"defs.bzl:10=3 (not literal) key v")
	same(t, read(t, "f", "v", "", accepttest.File("BUILD", "if a: f(v = 1)\n# c\nelif b: f(v = 2)\n")),
		"error: BUILD:1: Bazel refuses the file: for and if statements are not allowed in BUILD files, nor at the top of a .bzl file")
	same(t, read(t, "f", "v", "", accepttest.File("defs.bzl", "if a: f(v = 1)\n# c\nelif b: f(v = 2)\nf(v = \n")),
		"error: defs.bzl:3: syntax error near elif")
	same(t, read(t, "f", "v", "", accepttest.File("defs.bzl", "f(v = 1)\nf(v = \n")),
		"error: defs.bzl:3: syntax error")
}

// Every file buildtools parses as written still parses once uncommented
// blanks its comments, and each string in it keeps its value and its
// start: the ground truth is buildtools' own lexer, over files drawn from
// the atoms that end or escape a string or a comment. uncommented makes a
// copy only when it blanks something. Planted breaks: uncommented
// blanking inside a string; uncommented copying a file with no comment.
func TestPropertyUncommentedKeepsBuildtoolsStrings(t *testing.T) {
	atoms := []string{`"`, `'`, `"""`, `'''`, "#", `\`, "\r", "\n", "\r\n", "\\\n", "\\\r\n",
		"r", "b", "(", ")", "[", "]", "x = ", "a", " ", "+", ","}
	rapid.Check(t, func(t *rapid.T) {
		parsed := 0
		for range 200 {
			data := []byte("x = " + strings.Join(rapid.SliceOfN(rapid.SampledFrom(atoms), 0, 16).Draw(t, "atoms"), ""))
			ok, why := uncommentedKeepsStrings(data)
			if why != "" {
				t.Fatalf("%s\nin %q", why, data)
			}
			if ok {
				parsed++
			}
		}
		if parsed == 0 {
			t.Skip("buildtools refuses every file drawn")
		}
	})
}

// uncommentedKeepsStrings reports whether buildtools parses data as
// written and, when it does, why the copy uncommented makes of it is not
// the same program, or "" when it is.
func uncommentedKeepsStrings(data []byte) (bool, string) {
	file, err := build.Parse("x.bzl", slices.Clip(data))
	if err != nil {
		return false, ""
	}
	copied := uncommented(data)
	switch {
	case copied == nil:
		copied = data
	case bytes.Equal(copied, data):
		return true, "uncommented copied a file it blanks nothing of"
	}
	again, err := build.Parse("x.bzl", slices.Clip(copied))
	if err != nil {
		return true, "buildtools refuses the uncommented copy: " + err.Error()
	}
	if want, got := stringsOf(file), stringsOf(again); !slices.Equal(want, got) {
		return true, fmt.Sprintf("strings %q, in the copy %q", want, got)
	}
	return true, ""
}

// stringsOf is each string of f, at its start, with its value.
func stringsOf(f *build.File) []string {
	var out []string
	build.Walk(f, func(e build.Expr, _ []build.Expr) {
		if s, ok := e.(*build.StringExpr); ok {
			out = append(out, fmt.Sprintf("%d:%d %q", s.Start.Line, s.Start.Byte, s.Value))
		}
	})
	return out
}

// Whatever comment lines, blank lines and strings holding a # a def's
// chain of one line if, elif and else suites has between its branches,
// every call in it gives its value at its line, not literal, and a call
// at the top of the file its string as written. The oracle is the
// generator's own record of what it wrote and where.
func TestPropertyCommentsBetweenOneLineSuitesAreRead(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		value := func(n int, certain bool) {
			q := rapid.SampledFrom([]struct{ open, body, close string }{
				{`"`, "s", `"`}, {`"`, "#", `"`}, {`'`, "a # b", `'`}, {`"""`, "x\n# y", `"""`}, {`'''`, "x\n  # y", `'''`},
			}).Draw(t, "string")
			b.WriteString("f(v = ")
			line := lineend.Line([]byte(b.String()), b.Len())
			b.WriteString(q.open + q.body + strconv.Itoa(n) + q.close + ")")
			v := "defs.bzl:" + strconv.Itoa(line) + "=" + q.body + strconv.Itoa(n)
			if !certain {
				v += " (not literal)"
			}
			want = append(want, v+" key v")
		}
		value(0, true)
		b.WriteString("\ndef m(c):\n    if c == 0: ")
		value(1, false)
		branches := rapid.IntRange(0, 3).Draw(t, "elifs")
		for i := range branches + 1 {
			b.WriteString("\n")
			for range rapid.IntRange(0, 3).Draw(t, "lines") {
				b.WriteString(rapid.SampledFrom([]string{"    # c\n", "# c\n", "        # c\n", "    # a\rb\n", "\n", "    # 'q\n"}).Draw(t, "line"))
			}
			switch {
			case i < branches:
				b.WriteString("    elif c == " + strconv.Itoa(i+1) + ": ")
			case rapid.Bool().Draw(t, "else"):
				b.WriteString("    else: ")
			default:
				continue
			}
			value(i+2, false)
		}
		b.WriteString("\n")
		got := shown(read(t, "f", "v", "", accepttest.File("defs.bzl", b.String())))
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), b.String())
		}
	})
}
