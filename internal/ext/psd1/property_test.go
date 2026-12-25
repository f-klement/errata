package psd1

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Every key of a hashtable is read at the line its value starts on, with
// the text its quoting stands for, whatever comments, blank lines,
// semicolons and line continuations stand between the pairs and around
// the =, and in whatever case the path names the key. Planted break: a
// key matched in its own case alone.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		b.WriteString(rapid.SampledFrom([]string{"", "# head\n", "<# a\nb #>\n", "\n"}).Draw(t, "head"))
		b.WriteString("@{" + rapid.SampledFrom([]string{"", "\n", " "}).Draw(t, "open"))
		line := 1 + strings.Count(b.String(), "\n")
		n := rapid.IntRange(1, 8).Draw(t, "pairs")
		want := make([]string, n)
		for i := range n {
			if i > 0 {
				sep := rapid.SampledFrom([]string{"\n", ";", "; ", "\r\n", " # c\n", "\n\n", ";\n", "\n;\n", " <# c #>\n"}).Draw(t, "sep")
				b.WriteString(sep)
				line += strings.Count(strings.ReplaceAll(sep, "\r\n", "\n"), "\n")
			}
			eq := rapid.SampledFrom([]string{" = ", "=", " =\n  ", " = # c\n  ", " =`\n ", " <#c#>= "}).Draw(t, "eq")
			b.WriteString("k" + strconv.Itoa(i) + eq)
			line += strings.Count(eq, "\n")
			text := rapid.StringMatching(`[a-z0-9 .'"$-]{0,12}`).Draw(t, "text")
			q := quote(t, text)
			b.WriteString(q)
			want[i] = "c.psd1:" + strconv.Itoa(line) + "=" + text + " [k" + strconv.Itoa(i) + "]"
			line += strings.Count(q, "\n")
		}
		b.WriteString(rapid.SampledFrom([]string{"}", "\n}", ";}", "\n}\n# tail"}).Draw(t, "close"))
		for i := range n {
			name := rapid.SampledFrom([]string{"k", "K"}).Draw(t, "case") + strconv.Itoa(i)
			got := strings.Join(cellsOf(t, `{"path": "`+name+`"}`, b.String()), "|")
			if got != want[i] {
				t.Fatalf("%s: got %q, want %q\nfrom %q", name, got, want[i], b.String())
			}
		}
	})
}

// quote writes text as one of the string forms that stand for it, drawn
// from those that can: a double quoted string escapes its " and $, a
// single quoted one doubles its ', and a here-string holds a text with no
// line end as written.
func quote(t *rapid.T, text string) string {
	switch rapid.IntRange(0, 3).Draw(t, "form") {
	case 0:
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	case 1:
		return `"` + strings.NewReplacer(`"`, `""`, "$", "`$").Replace(text) + `"`
	case 2:
		return "@'\n" + text + "\n'@"
	}
	return "@\"\n" + strings.ReplaceAll(text, "$", "`$") + "\n\"@"
}
