package meson

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Every version of every top level dependency() call is a value at the
// line its text stands on, whatever comments, blank lines and other
// statements stand around the calls and however the arguments are spread
// over the lines; a call inside if gives one value, not literal, at its
// version's line.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		line := 1
		for range rapid.IntRange(0, 10).Draw(t, "parts") {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"# dependency('z', version: '9')", "x = 'version: 9'", "", "  ", "message('a')"}).Draw(t, "other") + "\n")
				line++
			case 1:
				v := drawVersion(t)
				b.WriteString("if x\n  dependency('z', version: '" + v + "')\nendif\n")
				want = append(want, "c:"+strconv.Itoa(line+1)+"='"+v+"' [version] (inside if) not literal")
				line += 3
			default:
				seps := []string{" ", "\n  ", " # c\n  ", "\t"}
				s1 := rapid.SampledFrom(seps).Draw(t, "sep1")
				b.WriteString("d = dependency('z'," + s1 + "version: [")
				at := line + strings.Count(s1, "\n")
				for i, n := 0, rapid.IntRange(1, 3).Draw(t, "versions"); i < n; i++ {
					v := drawVersion(t)
					if i > 0 {
						s := rapid.SampledFrom(seps).Draw(t, "sep")
						b.WriteString("," + s)
						at += strings.Count(s, "\n")
					}
					b.WriteString("'" + v + "'")
					want = append(want, "c:"+strconv.Itoa(at)+"="+v+" [version]")
				}
				b.WriteString("])\n")
				line = at + 1
			}
		}
		if len(want) == 0 {
			want = []string{`no value: no call of dependency named "z" in c gives a value of its keyword argument version`}
		}
		got := cellsOf(t, `{"call": "dependency", "kwarg": "version", "name": "z"}`, b.String())
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawVersion is a version requirement as Meson's dependency takes one.
func drawVersion(t *rapid.T) string {
	return rapid.StringMatching(`(>=|<|==|!=)?[0-9]{1,3}(\.[0-9]{1,3}){0,2}`).Draw(t, "version")
}
