package po

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line its message starts and its
// forms are written on, whatever the catalog holds: LF and CRLF line ends,
// comments, obsolete messages, contexts, strings split over
// lines and escapes. The oracle counts the line of the offset each keyword
// and string was written at with lineend, as every built in reader counts
// lines, and each form's text is the one the generator escaped.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	// A hex escape reads every hex digit after it, so the string ends
	// after one and the text goes on in the next.
	escapes := map[string]string{"\n": `\n`, "\t": `\t`, `"`: `\"`, `\`: `\\`, "A": `\101`, "B": `\x42" "`}
	rapid.Check(t, func(t *rapid.T) {
		end := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end")
		var b strings.Builder
		line := func() int { return lineend.Line([]byte(b.String()), b.Len()) }
		str := func(text string) {
			b.WriteString(`"`)
			for _, r := range text {
				if e, ok := escapes[string(r)]; ok && rapid.Bool().Draw(t, "escape") {
					b.WriteString(e)
				} else if r == '\n' || r == '"' || r == '\\' {
					b.WriteString(escapes[string(r)])
				} else {
					b.WriteRune(r)
				}
				if rapid.IntRange(0, 6).Draw(t, "split") == 0 {
					b.WriteString(`"` + rapid.SampledFrom([]string{" ", end, end + "  "}).Draw(t, "between") + `"`)
				}
			}
			b.WriteString(`"`)
		}
		b.WriteString(`msgid ""` + end + `msgstr "Content-Type: text/plain; charset=UTF-8\n"` + end)
		want := []string{`de.po:1={msgctxt: [], msgid: "", msgid_plural: [], msgstr: ["Content-Type: text/plain; charset=UTF-8\n"], flags: [], comments: [], references: []}@2`}
		for i := range rapid.IntRange(0, 6).Draw(t, "messages") {
			b.WriteString(end)
			flags, comments := "[]", "[]"
			if rapid.Bool().Draw(t, "comment") {
				b.WriteString("#. c" + end + "#, c-format" + end)
				flags, comments = `["c-format"]`, `["c"]`
			}
			if rapid.IntRange(0, 4).Draw(t, "obsolete") == 0 {
				b.WriteString(`#~ msgid "gone` + strconv.Itoa(i) + `"` + end + `#~ msgstr "x"` + end)
				continue
			}
			ctx := "[]"
			at := line()
			if rapid.Bool().Draw(t, "context") {
				b.WriteString("msgctxt ")
				str("c")
				b.WriteString(end)
				ctx = `["c"]`
			}
			b.WriteString("msgid ")
			str("m" + strconv.Itoa(i))
			b.WriteString(end + "msgstr ")
			formLine := line()
			text := rapid.StringMatching(`([a-zé\t"\\AB ]([a-zé\t\n"\\AB ]{0,6}[a-zé\t"\\AB ])?)?`).Draw(t, "text")
			str(text)
			b.WriteString(end)
			want = append(want, "de.po:"+strconv.Itoa(at)+"={msgctxt: "+ctx+", msgid: "+strconv.Quote("m"+strconv.Itoa(i))+
				", msgid_plural: [], msgstr: ["+strconv.Quote(text)+"], flags: "+flags+", comments: "+comments+", references: []}@"+strconv.Itoa(formLine))
		}
		data := b.String()
		got := ext.Extract(t, `{}`, accepttest.File("de.po", data))
		if got.Error != nil {
			t.Fatalf("%s\n%q", *got.Error, data)
		}
		var lines []string
		for _, v := range got.Values {
			msgstr := v.Data.Map[3].Value
			lines = append(lines, v.File+":"+strconv.Itoa(v.Line)+"="+render(*v.Data, false)+"@"+strconv.Itoa(msgstr.List[0].Line))
		}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(lines, "\n"), strings.Join(want, "\n"), data)
		}
	})
}
