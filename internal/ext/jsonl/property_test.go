package jsonl

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line of the document it came
// from, whatever the lines hold: LF and CRLF line ends, a last line with or
// without one, blanks around a document, strings that hold escapes of line
// ends, and documents a where leaves out. The oracle counts the line of the
// offset each document was written at with lineend, as every built in
// reader counts lines, and each value's text is the string written there.
func TestPropertyEveryValueLiesOnItsDocumentsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		lines := rapid.IntRange(0, 8).Draw(t, "lines")
		var b strings.Builder
		var want []string
		for i := range lines {
			if i > 0 {
				b.WriteString(rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end"))
			}
			text := rapid.StringMatching(`[a-z é"\\\n\r\t\x{2028}]{0,8}`).Draw(t, "text")
			keep := rapid.Bool().Draw(t, "keep")
			kind := "skip"
			if keep {
				kind = "keep"
			}
			b.WriteString(rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "before"))
			line := lineend.Line([]byte(b.String()), b.Len())
			b.WriteString(`{"kind": "` + kind + `", "v": ` + strconv.QuoteToASCII(text) + `}`)
			if keep {
				want = append(want, "t.jsonl:"+strconv.Itoa(line)+"="+text+" {kind=keep}")
			}
		}
		if lines > 0 {
			b.WriteString(rapid.SampledFrom([]string{"", "\n", "\r\n"}).Draw(t, "last"))
		}
		data := b.String()
		got := extractReply(t, `{"path": "v", "where": [{"key": "kind", "value": "keep"}]}`, file("t.jsonl", data))
		last := len(lineend.Starts([]byte(data)))
		for _, v := range got.Values {
			if v.File != "t.jsonl" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
		}
		if len(want) == 0 {
			want = []string{"no value: no line of t.jsonl holds a document with kind=keep"}
		}
		if g := shown(got); strings.Join(g, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", g, want, data)
		}
	})
}
