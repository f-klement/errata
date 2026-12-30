package nix

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Every attribute of the file's set is a value at the line its value
// starts on, whatever comments and blank lines stand between them and
// however the bindings are spread over the lines; an indented string
// stands at the line it opens on, and a list gives each element at its
// own line. Planted break: add placing a value at the line it ends on.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		var want []string
		line := 1
		b.WriteString("{ pkgs ? null }:\n{\n")
		line += 2
		for i := range rapid.IntRange(0, 8).Draw(t, "bindings") {
			name := "a" + strconv.Itoa(i)
			gap := rapid.SampledFrom([]string{"", "\n", "# c\n", "/* c\n */ ", "  \n\n"}).Draw(t, "gap")
			b.WriteString(gap)
			line += strings.Count(gap, "\n")
			eq := rapid.SampledFrom([]string{" = ", "\n  =\n  ", " =\n"}).Draw(t, "eq")
			b.WriteString("  " + name + eq)
			line += strings.Count(eq, "\n")
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				v := rapid.StringMatching(`[a-z0-9.:/ -]{0,12}`).Draw(t, "string")
				b.WriteString(`"` + v + `";` + "\n")
				want = append(want, "default.nix:"+strconv.Itoa(line)+"="+v+" ["+name+"] ("+name+")")
				line++
			case 1:
				v := rapid.IntRange(0, 1<<40).Draw(t, "int")
				b.WriteString(strconv.Itoa(v) + ";\n")
				want = append(want, "default.nix:"+strconv.Itoa(line)+"="+strconv.Itoa(v)+" ["+name+"] ("+name+")")
				line++
			case 2:
				v := rapid.StringMatching(`[a-z][a-z0-9 ]{0,8}`).Draw(t, "ind")
				b.WriteString("''\n    " + v + "\n  '';\n")
				want = append(want, "default.nix:"+strconv.Itoa(line)+"="+v+"\n ["+name+"] ("+name+")")
				line += 3
			default:
				b.WriteString("[")
				for range rapid.IntRange(0, 3).Draw(t, "elements") {
					sep := rapid.SampledFrom([]string{" ", "\n    "}).Draw(t, "sep")
					b.WriteString(sep)
					line += strings.Count(sep, "\n")
					v := rapid.SampledFrom([]string{"true", "false", "null", "0", "42"}).Draw(t, "element")
					b.WriteString(v)
					want = append(want, "default.nix:"+strconv.Itoa(line)+"="+v+" ["+name+"] ("+name+")")
				}
				b.WriteString(" ];\n")
				line++
			}
		}
		b.WriteString("}\n")
		if len(want) == 0 {
			want = []string{"no value: no attribute * in the value of default.nix"}
		}
		got := cellsOf(t, `{"path": "*"}`, b.String())
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}
