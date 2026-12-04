package litparse

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// parsing is a parse of src as the row named lang, with its classes'
// members when members is set.
func parsing(t *testing.T, lang, src string, members bool) func() {
	t.Helper()
	l, _ := core.LanguageNamed(lang)
	data := []byte(src)
	return func() {
		if _, err := parse("f", l, data, members); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
	}
}

// A read is linear in the file on the shapes that made it quadratic before
// the root kept each key's place (ADR 0003): m names, then the last one
// assigned m times; m names, then a method called on the last m times; a
// dotted name's member assigned m times; a mapping that writes one key m
// times; and, reading members, m classes and a member changed m times.
// Four times the input takes at most eight times the CPU time, and a tenth
// of a second (extracttest.WithinTime). Review 1, finding 2: 428,890 bytes of the first shape took 4.4 s
// and 1,748,890 bytes 96 s. Planted break: set calling core.Node.Set for a
// key it has, which searches the keys. At m = 5000 the reassigned shape
// passed on that break; at m = 10000 it took 10.06 s of CPU against a bound
// of 6.10 s. It took 104 s under make test's race and coverage, past go
// test's 2m with the rest, so make slow runs it.
func TestReadsAreLinear(t *testing.T) {
	slowOnly(t)
	names := func(m int) string {
		var b strings.Builder
		for i := range m {
			fmt.Fprintf(&b, "N%d = %d\n", i, i)
		}
		return b.String()
	}
	for _, c := range []struct {
		name, lang string
		shape      func(m int) string
		members    bool
	}{
		{"reassigned", "python", func(m int) string { return names(m) + strings.Repeat(fmt.Sprintf("N%d = 1\n", m-1), m) }, false},
		{"a method called", "python", func(m int) string { return names(m) + strings.Repeat(fmt.Sprintf("N%d.append(1)\n", m-1), m) }, false},
		{"a member assigned", "ruby", func(m int) string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "s.k%d = %d\n", i, i)
			}
			return b.String() + strings.Repeat(fmt.Sprintf("s.k%d = 1\n", m-1), m)
		}, false},
		{"a key written again", "python", func(m int) string { return "D = {" + strings.Repeat("'a': 1, ", m) + "}\n" }, false},
		// The code reader's: m classes of one member each, and one class
		// whose last member is assigned again m times in a block.
		{"classes", "python", func(m int) string {
			var b strings.Builder
			for i := range m {
				fmt.Fprintf(&b, "class C%d:\n    X = %d\n", i, i)
			}
			return b.String()
		}, true},
		{"a member changed", "java", func(m int) string {
			var b strings.Builder
			b.WriteString("class A {\n")
			for i := range m {
				fmt.Fprintf(&b, "  static final int N%d = %d;\n", i, i)
			}
			return b.String() + "  static {\n" + strings.Repeat(fmt.Sprintf("    N%d = 1;\n", m-1), m) + "  }\n}\n"
		}, true},
	} {
		const m = 10000
		t.Run(c.name, func(t *testing.T) {
			extracttest.WithinTime(t, 0, parsing(t, c.lang, c.shape(4*m), c.members), parsing(t, c.lang, c.shape(m), c.members))
		})
	}
}
