package toolconfig

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// lineEnds are the line ends errata counts a line by: LF, CRLF and a lone
// CR.
var lineEnds = []string{"\n", "\r\n", "\r"}

// Every value of a RuboCop, PHPStan or Cargo file lies on the line the
// generator wrote it on, with the text it wrote, whatever blank and comment
// lines, line ends and nesting come between: the oracle counts the lines
// as it writes them.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		format := rapid.SampledFrom([]string{"yaml", "neon", "toml"}).Draw(t, "format")
		ends := lineEnds
		if format != "yaml" {
			ends = lineEnds[:2] // TOML ends a line with LF or CRLF alone; Nette drops a CR alone
		}
		end := rapid.SampledFrom(ends).Draw(t, "end")
		var b strings.Builder
		line := 1
		write := func(s string) {
			b.WriteString(s + end)
			line++
		}
		filler := func() {
			for range rapid.IntRange(0, 2).Draw(t, "filler") {
				write(rapid.SampledFrom([]string{"", "# c", "  "}).Draw(t, "blank"))
			}
		}
		want := map[string]string{}
		var keys []string
		switch format {
		case "yaml", "neon":
			indent := ""
			if format == "neon" {
				write("parameters:")
				indent = "  "
			}
			for c := range rapid.IntRange(1, 3).Draw(t, "cops") {
				cop := "A/C" + strconv.Itoa(c)
				filler()
				write(indent + cop + ":")
				for p := range rapid.IntRange(1, 3).Draw(t, "params") {
					filler()
					v := strconv.Itoa(rapid.IntRange(0, 999).Draw(t, "v"))
					key := cop + ".p" + strconv.Itoa(p)
					keys = append(keys, key)
					want[key] = strconv.Itoa(line) + "=" + v
					write(indent + "  p" + strconv.Itoa(p) + ": " + v)
				}
			}
		default:
			for c := range rapid.IntRange(1, 3).Draw(t, "tables") {
				filler()
				write("[t" + strconv.Itoa(c) + "]")
				for p := range rapid.IntRange(1, 3).Draw(t, "keys") {
					filler()
					v := strconv.Itoa(rapid.IntRange(0, 999).Draw(t, "v"))
					key := "t" + strconv.Itoa(c) + ".p" + strconv.Itoa(p)
					keys = append(keys, key)
					want[key] = strconv.Itoa(line) + "=" + v
					write("p" + strconv.Itoa(p) + " = " + v)
				}
			}
		}
		data := b.String()
		tool := map[string]string{"yaml": "rubocop", "neon": "phpstan", "toml": "cargo"}[format]
		name := map[string]string{"yaml": ".rubocop.yml", "neon": "phpstan.neon", "toml": ".cargo/config.toml"}[format]
		for _, key := range keys {
			r := ext.Extract(t, specOf(tool, key, ""), accepttest.File(name, data))
			if got, w := cells(r), name+":"+want[key]; got != w {
				t.Fatalf("%s: got %q, want %q\nfrom %q", key, got, w, data)
			}
		}
	})
}
