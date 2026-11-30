package dotenv

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, at the line errata counts for its key,
// in every dialect, whatever the file holds of the shapes each loader reads
// alike: unquoted, single and double quoted values, quoted values across
// lines, comments after a value and on lines of their own, blank lines, and
// LF and CRLF line ends. The oracle counts the line of the offset each key
// was written at with lineend, as every built in reader counts lines, and
// each value's text is the one written between its quotes. Planted break:
// value placing each value a line below its key.
func TestPropertyEveryValueLiesOnItsKeysLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		dialect := rapid.SampledFrom([]string{dialectNode, dialectPython, dialectRuby, dialectVite}).Draw(t, "dialect")
		end := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end")
		var b strings.Builder
		want := map[string]string{}
		for i := range rapid.IntRange(0, 8).Draw(t, "lines") {
			switch rapid.IntRange(0, 4).Draw(t, "filler") {
			case 0:
				b.WriteString(end)
			case 1:
				b.WriteString("# a comment" + end)
			}
			key := "K" + strconv.Itoa(i)
			line := lineend.Line([]byte(b.String()), b.Len())
			text, written := drawValue(t)
			b.WriteString(key + "=" + written)
			// python-dotenv reads a comment after an empty unquoted value
			// as the value: `K= # c` is "# c".
			if written != "" && rapid.Bool().Draw(t, "comment") {
				b.WriteString(" # c")
			}
			b.WriteString(end)
			want[key] = strconv.Itoa(line) + ":" + text
		}
		data := b.String()
		got := extractReply(t, `{"dialect": "`+dialect+`"}`, file("t.env", data))
		if got.Error != nil {
			t.Fatalf("%s refuses %q: %s", dialect, data, *got.Error)
		}
		last := len(lineend.Starts([]byte(data)))
		seen := map[string]string{}
		for _, v := range got.Values {
			if v.File != "t.env" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
			if v.NotLiteral {
				t.Fatalf("%s: the value of %s is not literal\n%q", dialect, *v.Key, data)
			}
			seen[*v.Key] = strconv.Itoa(v.Line) + ":" + *v.Text
		}
		if len(seen) != len(want) {
			t.Fatalf("%s: got %q, want %q\nfrom %q", dialect, seen, want, data)
		}
		for k, w := range want {
			if seen[k] != w {
				t.Fatalf("%s: %s is %q, want %q\nfrom %q", dialect, k, seen[k], w, data)
			}
		}
	})
}

// drawValue is a value's text and the value as a file writes it: letters
// unquoted, or letters, spaces and LFs in ' or ", which every dialect reads
// as written.
func drawValue(t *rapid.T) (text, written string) {
	switch rapid.IntRange(0, 2).Draw(t, "quote") {
	case 0:
		text = rapid.StringMatching(`[a-z]{0,6}`).Draw(t, "bare")
		return text, text
	case 1:
		text = rapid.StringMatching(`[a-z \n]{0,6}`).Draw(t, "single")
		return text, "'" + text + "'"
	}
	text = rapid.StringMatching(`[a-z \n]{0,6}`).Draw(t, "double")
	return text, `"` + text + `"`
}
