package makefile

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A Makefile of plain assignments, rules, comments, blank lines and
// continued lines gives each variable the word of the last line that sets
// it with =, at that line, literal; and every value lies inside the file,
// on a line that names the variable. Planted break: setValue keeping the
// line of the first assignment.
func TestPropertyTheLastAssignmentWins(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		line := 1
		want := map[string]string{}
		for range rapid.IntRange(1, 12).Draw(t, "lines") {
			name := rapid.SampledFrom([]string{"A", "B", "C"}).Draw(t, "name")
			word := rapid.SampledFrom([]string{"1", "v1.2.3", "x-y", "a/b"}).Draw(t, "word")
			switch rapid.IntRange(0, 4).Draw(t, "kind") {
			case 0:
				b.WriteString("# " + name + " = no\n\n")
				line += 2
			case 1:
				b.WriteString("t: " + name + "\n\techo " + word + "\n")
				line += 2
			case 2:
				b.WriteString(name + " = \\\n  " + word + "\n")
				want[name] = fmt.Sprintf("%s@%d", word, line)
				line += 2
			default:
				b.WriteString(name + " = " + word + " # c\n")
				want[name] = fmt.Sprintf("%s @%d", word, line)
				line++
			}
		}
		text := b.String()
		for _, name := range []string{"A", "B", "C"} {
			got := strings.Join(read(t, text, name), "|")
			if w, ok := want[name]; ok && got != w || !ok && !strings.HasPrefix(got, "error: no file read sets") {
				t.Fatalf("%s: got %q, want %q, in\n%s", name, got, w, text)
			}
		}
	})
}

// checkInside fails the test unless every value of reply lies inside a
// file of files, on a line from 1 to its last as errata counts lines.
func checkInside(t *testing.T, reply wire.ExtractReply, files []wire.File) {
	t.Helper()
	for _, v := range reply.Values {
		var data []byte
		found := false
		for _, f := range files {
			if f.Path == v.File {
				data, found = f.Data, true
			}
		}
		if !found || v.Line < 1 || v.Line > len(lineend.Starts(data)) || v.Text == nil {
			t.Fatalf("the value %+v lies outside the files", v)
		}
	}
}
