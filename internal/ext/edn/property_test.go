package edn

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, at the line its form starts on,
// whatever comes before it: LF, CRLF and lone CR line ends, comments,
// commas, discarded forms that span lines, strings that hold line ends,
// and vectors that open on one line and close on another. The oracle
// counts the line of the offset each scalar was written at with lineend,
// as every built in reader counts lines, and each value's text is the
// text written there. Planted break: comment ending only at a LF.
func TestPropertyEveryValueLiesOnItsFormsLine(t *testing.T) {
	scalars := []string{"1", "-2N", "1.5M", ":k", "sym", "nil", "true", `\a`, `"s"`, "\"two\nlines\"", "\"cr\r\nlf\"", `#env X`}
	texts := map[string]string{`"s"`: "s", "\"two\nlines\"": "two\nlines", "\"cr\r\nlf\"": "cr\r\nlf"}
	gaps := []string{" ", "\n", "\r\n", "\r", ", ", " ; note\n", " ; note\r", " #_ \"x\ny\" ", "\n#_[1\n2]\n", "\t"}
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		b.WriteString(rapid.SampledFrom(gaps).Draw(t, "lead"))
		b.WriteString("[")
		for range rapid.IntRange(0, 4).Draw(t, "rows") {
			b.WriteString(rapid.SampledFrom(gaps).Draw(t, "gap"))
			b.WriteString("[")
			for range rapid.IntRange(1, 4).Draw(t, "items") {
				b.WriteString(rapid.SampledFrom(gaps).Draw(t, "gap"))
				s := rapid.SampledFrom(scalars).Draw(t, "scalar")
				line := lineend.Line([]byte(b.String()), b.Len())
				b.WriteString(s)
				text, ok := texts[s]
				if !ok {
					text = s
				}
				want = append(want, "t.edn:"+strconv.Itoa(line)+"="+text)
			}
			b.WriteString(rapid.SampledFrom(gaps).Draw(t, "gap") + "]")
		}
		b.WriteString("]" + rapid.SampledFrom(gaps).Draw(t, "tail"))
		data := b.String()
		got := shownValues(ext.Extract(t, `{"path": "[*][*]"}`, accepttest.File("t.edn", data)))
		for i, g := range got {
			got[i] = strings.TrimSuffix(g, " ! {#env}")
		}
		if len(want) == 0 {
			want = []string{`no value: nothing in t.edn matches the path "[*][*]"`}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got  %q\nwant %q\nfrom %q", got, want, data)
		}
	})
}
