package dockerbuild

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// written writes a file line by line, each ended with \n or \r\n, and counts
// the lines as errata counts them.
type written struct {
	b strings.Builder
	n int
}

// add writes s as the next line, ended as t draws, and returns its line.
func (l *written) add(t *rapid.T, s string) int {
	l.n++
	l.b.WriteString(s + rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "end"))
	return l.n
}

// noise writes what t draws of blank lines and comments.
func (l *written) noise(t *rapid.T, comments ...string) {
	for range rapid.IntRange(0, 2).Draw(t, "noise") {
		l.add(t, rapid.SampledFrom(append([]string{"", "  "}, comments...)).Draw(t, "filler"))
	}
}

// Every value of a bake file lies inside it, on the line errata counts for
// where it was written, whatever the file holds: variables with defaults
// and targets that set args to literals and to ${var} of them, a later
// block of a target overriding an earlier one's arg, with LF and CRLF
// line ends, blank lines and comments between. The oracle is the line each
// winning element was written on, the text the default interpolates, and
// the condition that names the variable it interpolates.
func TestPropertyEveryBakeValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var l written
		vars := map[string]string{}
		for i := range rapid.IntRange(0, 3).Draw(t, "vars") {
			name := "V" + strconv.Itoa(i)
			vars[name] = rapid.StringMatching(`[a-z0-9.]{0,6}`).Draw(t, "default")
			l.noise(t, "# c", "// c")
			l.add(t, fmt.Sprintf("variable %q {", name))
			l.add(t, fmt.Sprintf("  default = %q", vars[name]))
			l.add(t, "}")
		}
		want := map[string]string{}
		for range rapid.IntRange(1, 4).Draw(t, "blocks") {
			target := rapid.SampledFrom([]string{"a", "b"}).Draw(t, "target")
			l.noise(t, "# c")
			l.add(t, fmt.Sprintf("target %q {", target))
			l.add(t, "  args = {")
			for range rapid.IntRange(0, 3).Draw(t, "args") {
				key := rapid.SampledFrom([]string{"K0", "K1", "K2"}).Draw(t, "key")
				text := rapid.StringMatching(`[a-z]{0,4}`).Draw(t, "text")
				written, cond := text, ""
				if len(vars) > 0 && rapid.Bool().Draw(t, "interpolate") {
					name := "V" + strconv.Itoa(rapid.IntRange(0, len(vars)-1).Draw(t, "var"))
					written, text, cond = text+"${"+name+"}", text+vars[name], " when "+bakeEnv+name+" or "+name+"_JSON"
				}
				line := l.add(t, fmt.Sprintf("    %s = %q", key, written))
				want[target+"."+key] = fmt.Sprintf("docker-bake.hcl:%d=%s key %s%s", line, text, key, cond)
			}
			l.add(t, "  }")
			l.add(t, "}")
		}
		f := file("docker-bake.hcl", l.b.String())
		for _, target := range []string{"a", "b"} {
			for _, key := range []string{"K0", "K1", "K2"} {
				got := ext.Extract(t, fmt.Sprintf(`{"target": %q, "key": "args.%s"}`, target, key), f)
				g := shown(got)
				w, ok := want[target+"."+key]
				switch {
				case ok && (len(g) != 1 || g[0] != w):
					t.Fatalf("%s.%s: got %q, want %q\n%q", target, key, g, w, f.Data)
				case !ok && got.NoValue == nil:
					t.Fatalf("%s.%s: got %q, want no value\n%q", target, key, g, f.Data)
				}
				insideItsFile(t, got, f)
			}
		}
	})
}

// Every pattern of a .dockerignore lies on the line it was written on,
// past comments, blank lines and blanks around it, with LF and CRLF line
// ends. The oracle is the line of each pattern the generator writes.
func TestPropertyEveryPatternLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var l written
		var want []string
		for range rapid.IntRange(0, 6).Draw(t, "patterns") {
			l.noise(t, "# c", "#")
			p := rapid.StringMatching(`!?[a-z]{1,3}(/[a-z*]{1,3}){0,2}`).Draw(t, "pattern")
			line := l.add(t, rapid.SampledFrom([]string{"", " ", "\t"}).Draw(t, "pad")+p+rapid.SampledFrom([]string{"", " "}).Draw(t, "pad"))
			want = append(want, fmt.Sprintf(".dockerignore:%d=%s", line, p))
		}
		f := file(".dockerignore", l.b.String())
		got := ext.Extract(t, `{"ignored": "patterns"}`, f)
		if len(want) == 0 {
			if got.NoValue == nil {
				t.Fatalf("got %q, want no value\n%q", shown(got), f.Data)
			}
			return
		}
		if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got %q, want %q\n%q", g, want, f.Data)
		}
		insideItsFile(t, got, f)
	})
}

// insideItsFile fails t unless every value of got lies on a line from 1
// to the last of its file, counting a last line with no end.
func insideItsFile(t interface{ Fatalf(string, ...any) }, got wire.ExtractReply, files ...wire.File) {
	for _, v := range got.Values {
		n := -1
		for _, f := range files {
			if f.Path == v.File {
				n = strings.Count(strings.ReplaceAll(string(f.Data), "\r\n", "\n"), "\n") + strings.Count(strings.ReplaceAll(string(f.Data), "\r\n", ""), "\r") + 1
			}
		}
		if v.Line < 1 || v.Line > n {
			t.Fatalf("the value %q lies at %s:%d, outside its %d lines", *v.Text, v.File, v.Line, n)
		}
	}
}
