package makefile

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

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

// checkOnALine fails the test unless every value of reply lies on a line
// of its file and not at line 0, the file as a whole. That the file is one
// of the request's and has the line, errata's acceptance holds (ext).
func checkOnALine(t *testing.T, reply wire.ExtractReply) {
	t.Helper()
	for _, v := range reply.Values {
		if v.Line < 1 {
			t.Fatalf("the value %+v lies at line 0", v)
		}
	}
}
