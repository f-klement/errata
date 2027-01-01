package xcconfig

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever blanks, comments, blank lines, line ends and trailing ;
// surround them, each setting a drawn file assigns reads as its last
// assignment's text at that assignment's line, as errata counts lines (LF,
// CRLF or a lone CR each end one). The file's other settings and the
// includes drawn between them, of files that set other names, change
// nothing. Planted breaks: a CRLF counted as two lines, a trailing ;
// kept.
func TestPropertyEveryValueIsReadAtItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ends := rapid.SampledFrom([]string{"\n", "\r\n", "\r"})
		names := rapid.SampledFrom([]string{"A", "B_2", "_c", "MARKETING_VERSION"})
		text := rapid.StringMatching(`[a-zA-Z0-9.\-+ "'=;/]{0,10}`)
		var b strings.Builder
		line := 1
		last := map[string]string{}
		lines := map[string]int{}
		end := func() {
			b.WriteString(ends.Draw(t, "end"))
			line++
		}
		for range rapid.IntRange(0, 12).Draw(t, "statements") {
			switch rapid.IntRange(0, 4).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{" ", "  ", "\t// a comment", "// x = 1"}).Draw(t, "blank"))
			case 1:
				b.WriteString(`#include "Other.xcconfig" // other`)
			default:
				n, v := names.Draw(t, "name"), strings.TrimSpace(text.Draw(t, "text"))
				v = strings.TrimRight(strings.Split(v, "//")[0], " ;")
				lead := rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "lead")
				b.WriteString(lead + n + " = " + v + rapid.SampledFrom([]string{"", " ;", ";", " // c"}).Draw(t, "tail"))
				last[n], lines[n] = v, line
			}
			end()
		}
		data := b.String()
		fs := []wire.File{{Path: "a.xcconfig", Data: []byte(data)}, {Path: "Other.xcconfig", Data: []byte("OTHER = 1\n")}}
		for n, v := range last {
			raw, _ := json.Marshal(map[string]any{"setting": n, "includes": []string{"*.xcconfig"}, "srcroot": "."})
			r := ext.Extract(t, string(raw), fs...)
			if len(r.Values) != 1 || r.Values[0].NotLiteral || *r.Values[0].Text != v || r.Values[0].Line != lines[n] {
				t.Fatalf("%s: got %s, want %q at line %d in\n%q", n, shown(r), v, lines[n], data)
			}
		}
	})
}

// A value continued over lines reads at the line its name is on, the
// pieces joined by one space. Planted break: the line of the last piece.
func TestPropertyAContinuedValueIsReadAtItsFirstLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pre := rapid.IntRange(0, 4).Draw(t, "pre")
		pieces := rapid.SliceOfN(rapid.StringMatching(`[a-z0-9]{1,4}`), 1, 5).Draw(t, "pieces")
		data := strings.Repeat("// c\n", pre) + "A = " + strings.Join(pieces, " \\\n   ") + "\nB = 1\n"
		got := read(t, setting("A"), files("a.xcconfig", data))
		if want := "a.xcconfig:" + strconv.Itoa(pre+1) + "=" + strings.Join(pieces, " "); got != want {
			t.Fatalf("got %s, want %s in\n%q", got, want, data)
		}
	})
}
