package autotools

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every word of every top level AC_CONFIG_FILES call, each holding no
// name, which may be a macro, is a value at the line it stands on, whatever comments, dnl lines, shell code and other
// calls stand around the calls and however the words are spread over the
// lines; a call inside another call's argument gives one value, not
// literal, at its argument's line.
func TestPropertyEveryValueLiesOnItsWordsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		line := 1
		for range rapid.IntRange(0, 10).Draw(t, "parts") {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"# AC_CONFIG_FILES([no])", "dnl AC_CONFIG_FILES([no])", "if test x = y; then", "AC_PROG_CC", "AC_SUBST([FOO], [bar])", ""}).Draw(t, "other") + "\n")
				line++
			case 1:
				arg := drawWords(t, &b, line, "AS_IF([test x], [AC_CONFIG_FILES(", ")])", false)
				want = append(want, "c:"+strconv.Itoa(line)+"="+arg+" [files] (inside AS_IF) not literal")
				line += strings.Count(arg, "\n") + 1
			default:
				cells := strings.Split(drawWords(t, &b, line, "AC_CONFIG_FILES(", ")", true), "|")
				want = append(want, cells[1:]...)
				line, _ = strconv.Atoi(cells[0])
			}
		}
		if len(want) == 0 {
			want = []string{"no value: no call of AC_CONFIG_FILES in c gives a value of its files argument"}
		}
		got := cells(ext.Extract(t, configFiles, accepttest.File("c", b.String())))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawWords writes a call from line on: open, a quoted list of words with
// blanks and line ends between them, and close, then a line end. For a top
// level call it returns the line after it and each word's cell, joined by
// |; else the argument as written.
func drawWords(t *rapid.T, b *strings.Builder, line int, open, close string, top bool) string {
	var arg strings.Builder
	arg.WriteString("[")
	var out strings.Builder
	for i, n := 0, rapid.IntRange(1, 4).Draw(t, "words"); i < n; i++ {
		if i > 0 {
			sep := rapid.SampledFrom([]string{" ", "\t", "\n  ", " \n"}).Draw(t, "sep")
			arg.WriteString(sep)
			line += strings.Count(sep, "\n")
		}
		w := rapid.StringMatching(`[0-9][0-9.]{0,5}(/[0-9]{1,4})?(:[0-9.]{1,4})?`).Draw(t, "word")
		arg.WriteString(w)
		out.WriteString("|c:" + strconv.Itoa(line) + "=" + w + " [files]")
	}
	arg.WriteString("]")
	b.WriteString(open + arg.String() + close + "\n")
	if !top {
		return arg.String()
	}
	return strconv.Itoa(line+1) + out.String()
}
