package cmake

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Every VERSION of every top level project() call is a value at the line
// its text stands on, whatever comments, blank lines and other commands
// stand around the calls and however the arguments are spread over the
// lines; a call inside if() gives one value, not literal, at its
// version's line. A literal version is written out (writtenOut).
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		b.WriteString("cmake_minimum_required(VERSION 3.20)\n")
		var want []string
		line := 2
		for range rapid.IntRange(0, 10).Draw(t, "parts") {
			switch rapid.IntRange(0, 3).Draw(t, "kind") {
			case 0:
				b.WriteString(rapid.SampledFrom([]string{"# project(x VERSION 9)", "#[[ project(x VERSION 9) ]]", "message(STATUS \"VERSION 9\")", "", "  "}).Draw(t, "other") + "\n")
				line++
			case 1:
				v := drawVersion(t)
				b.WriteString("if(X)\n  project(p VERSION " + v + ")\nendif()\n")
				want = append(want, "c:"+strconv.Itoa(line+1)+"="+v+" [VERSION] (inside if()) not literal")
				line += 3
			default:
				v := drawVersion(t)
				seps := []string{" ", "\n  ", " # c\n  ", "\t"}
				s1 := rapid.SampledFrom(seps).Draw(t, "sep1")
				s2 := rapid.SampledFrom(seps).Draw(t, "sep2")
				quoted := rapid.SampledFrom([]string{v, `"` + v + `"`, "[[" + v + "]]", "[=[" + v + "]=]"}).Draw(t, "form")
				b.WriteString("project(p" + s1 + "VERSION" + s2 + quoted + " LANGUAGES NONE)\n")
				at := line + strings.Count(s1, "\n") + strings.Count(s2, "\n")
				want = append(want, "c:"+strconv.Itoa(at)+"="+writtenOut(v)+" [VERSION]")
				line = at + 1
			}
		}
		if len(want) == 0 {
			want = []string{"no value: no call of project in c gives a value of its VERSION argument"}
		}
		got := cellsOf(t, `{"command": "project", "arg": "VERSION"}`, b.String())
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %q\nwant %q\nfrom %q", got, want, b.String())
		}
	})
}

// drawVersion is a version CMake reads as written.
func drawVersion(t *rapid.T) string {
	return rapid.StringMatching(`(0|[1-9][0-9]{0,3})(\.(0|[1-9][0-9]{0,3})){0,3}`).Draw(t, "version")
}
