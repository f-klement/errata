package cmake

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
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

// In a chain of configure presets, each inheriting the one before it,
// whatever the blanks and line ends between members, the last preset's
// generator is the one the nearest preset that sets one gives, at its
// line, and with none set there is no value. Planted break: resolve
// taking a parent's field over the preset's own.
func TestPropertyPresetFieldComesFromTheNearestPreset(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sep := rapid.SampledFrom([]string{" ", "\n", "\r\n", "\n\t\t"}).Draw(t, "sep")
		var b strings.Builder
		b.WriteString(`{"version": 6, "configurePresets": [`)
		want := ""
		n := rapid.IntRange(1, 6).Draw(t, "presets")
		for i := range n {
			if i > 0 {
				b.WriteString("," + sep)
			}
			b.WriteString(`{"name": "p` + strconv.Itoa(i) + `"`)
			if i > 0 {
				b.WriteString(`,` + sep + `"inherits": "p` + strconv.Itoa(i-1) + `"`)
			}
			if rapid.Bool().Draw(t, "sets") {
				g := rapid.StringMatching(`[A-Z][a-z]{1,8}`).Draw(t, "generator")
				b.WriteString("," + sep)
				want = "CMakePresets.json:" + strconv.Itoa(strings.Count(b.String(), "\n")+1) + "=" + g + " [generator]"
				b.WriteString(`"generator": "` + g + `"`)
			}
			b.WriteString("}")
		}
		b.WriteString("]}" + sep)
		if want == "" {
			want = `no value: the configure preset "p` + strconv.Itoa(n-1) + `" sets no generator, itself or through its inherits`
		}
		got := strings.Join(cells(ext.Extract(t, `{"preset": "p`+strconv.Itoa(n-1)+`", "field": "generator"}`, accepttest.File("CMakePresets.json", b.String()))), " | ")
		if got != want {
			t.Fatalf("got %s, want %s\n%q", got, want, b.String())
		}
	})
}
