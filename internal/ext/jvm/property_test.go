package jvm

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Every value lies inside its file, on the line its key starts on, with
// the text Properties.load gives it, whatever the file holds: blank and
// comment lines, values continued over several lines, and LF, CRLF or
// lone CR line ends, each of which ends a line for errata and for Java.
// The oracle counts the lines it writes.
func TestPropertyEverySpringValueLiesOnItsKeysLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		line := 1
		want := map[string]string{}
		// One line end for the file: a lone CR before an LF would make one
		// CRLF, as it does for Java too.
		end := rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(t, "end")
		for i := range rapid.IntRange(1, 6).Draw(t, "keys") {
			for range rapid.IntRange(0, 2).Draw(t, "filler") {
				b.WriteString(rapid.SampledFrom([]string{"", "# c", "! c", "   "}).Draw(t, "line") + end)
				line++
			}
			key := "k" + strconv.Itoa(i)
			parts := rapid.SliceOfN(rapid.StringMatching(`[a-z0-9]{1,4}`), 1, 3).Draw(t, "parts")
			want[key] = "application.properties:" + strconv.Itoa(line) + "=" + strings.Join(parts, "")
			b.WriteString(key + rapid.SampledFrom([]string{"=", " = ", ":", " "}).Draw(t, "sep") + parts[0])
			for _, p := range parts[1:] {
				b.WriteString("\\" + end + "  " + p)
				line++
			}
			b.WriteString(end)
			line++
		}
		data := b.String()
		for key, w := range want {
			if got := read(t, spring(key), map[string]string{"application.properties": data}); got != w {
				t.Fatalf("%s: got %s, want %s\nfrom %q", key, got, w, data)
			}
		}
	})
}
