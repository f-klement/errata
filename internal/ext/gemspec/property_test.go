package gemspec

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// fillers are lines that move the block's statements down without
// assigning name: blank lines, comments, a comment block, a heredoc, a
// string across lines, a call across lines and a statement after ;.
var fillers = []string{
	"", "  # a comment", "=begin\nname = 1\n=end", "  s.description = <<~EOS\n    s.name = \"no\"\n  EOS",
	"  s.summary = \"two\n  lines\"", "  s.add_dependency \"rails\",\n    \">= 7\"", "  s.homepage = \"h\"; s.bindir = \"b\"",
}

// Every value lies inside its file, on the line errata counts for the
// quote that opens its string, whatever comes between: line ends LF or
// CRLF, fillers that span lines, and assignments the reader passes over.
// The oracle counts the line of the offset the string was written at with
// lineend, as every reader counts lines. The value is the last
// assignment's.
func TestPropertyEveryValueLiesOnItsStringsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		end := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end")
		var b strings.Builder
		b.WriteString("Gem::Specification.new do |s|" + end)
		want := ""
		for range rapid.IntRange(1, 6).Draw(t, "statements") {
			for range rapid.IntRange(0, 2).Draw(t, "fillers") {
				b.WriteString(strings.ReplaceAll(rapid.SampledFrom(fillers).Draw(t, "filler"), "\n", end) + end)
			}
			text := rapid.StringMatching(`[a-z é#{}]{0,6}`).Draw(t, "name")
			text = strings.ReplaceAll(text, "#", "")
			b.WriteString("  s.name = ")
			line := lineend.Line([]byte(b.String()), b.Len())
			b.WriteString(`"` + text + `"` + end)
			want = strconv.Itoa(line) + "=" + text
		}
		b.WriteString("end" + end)
		data := b.String()
		got := extractReply(t, `{"attribute": "name"}`, file("t.gemspec", data))
		last := len(lineend.Starts([]byte(data)))
		for _, v := range got.Values {
			if v.File != "t.gemspec" || v.Line < 1 || v.Line > last {
				t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
			}
		}
		if g := cells(got); len(g) != 1 || g[0] != "t.gemspec:"+want {
			t.Fatalf("got %q\nwant %q\nfrom %q", g, want, data)
		}
	})
}
