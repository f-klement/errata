package helmfile

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// drawnFiller are lines a state reads as nothing between two releases:
// blank lines and comments.
var drawnFiller = []string{"", "# version: 9", "  # - name: web", "  "}

// Every value lies inside its file, on the line of the release's key it
// reads, whatever releases, comments and blank lines stand around it, in a
// plain state and in a .gotmpl one whose other releases a template writes.
// Planted breaks: part counting a part's first line without the ---;
// readTemplate dropping the lines before the part.
func TestPropertyAValueLiesOnItsKeysLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		gotmpl := rapid.Bool().Draw(t, "gotmpl")
		var b strings.Builder
		line := 0
		write := func(s string) {
			b.WriteString(s + "\n")
			line++
		}
		if rapid.Bool().Draw(t, "parts") {
			write("environments:")
			write("  default: {}")
			write("---")
		}
		write("releases:")
		want := ""
		n := rapid.IntRange(1, 5).Draw(t, "releases")
		target := rapid.IntRange(0, n-1).Draw(t, "target")
		for r := range n {
			for range rapid.IntRange(0, 2).Draw(t, "filler") {
				write(rapid.SampledFrom(drawnFiller).Draw(t, "line"))
			}
			name := "r" + strconv.Itoa(r)
			if r == target {
				name = "web"
			}
			write("- name: " + name)
			write("  chart: repo/" + name)
			if gotmpl && r != target {
				write("  namespace: {{ .Environment.Name | quote }}")
			}
			if r == target {
				write("  version: 1." + strconv.Itoa(r) + ".0")
				want = "helmfile.yaml:" + strconv.Itoa(line) + "=1." + strconv.Itoa(r) + ".0"
			}
		}
		root := "helmfile.yaml"
		if gotmpl {
			root += ".gotmpl"
			want = strings.Replace(want, "helmfile.yaml:", root+":", 1)
		}
		if got := read(t, `{"release":"web","field":"version"}`, file(root, b.String())); got != want {
			t.Fatalf("got %q, want %q, from\n%s", got, want, b.String())
		}
	})
}
