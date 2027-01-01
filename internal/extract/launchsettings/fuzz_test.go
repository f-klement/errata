package launchsettings

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Any file reads without a crash into values each at a line of the file,
// naming a profile, for any variable and profile the spec loads with. The
// seeds hold each member the reader reads. Planted break: value giving
// each line 1000 on.
func FuzzLaunchSettings(f *testing.F) {
	f.Add(launch, "API_PORT", "")
	f.Add(launch, "ASPNETCORE_URLS", "https")
	f.Add(`{"profiles": {"p": {"commandName": "Project", "commandLineArgs": "-a", "launchBrowser": "x", "environmentVariables": {"A": "%B%", "C": null}}, "P": 1}}`, "A", "")
	f.Add("\ufeff{\"profiles\": {\"p\": {\"environmentVariables\": [], \"applicationUrl\": \"u\"}}}", "ASPNETCORE_URLS", "p")
	f.Fuzz(func(t *testing.T, data, variable, profile string) {
		x, err := build(Spec{OneFile: core.OneFile{File: lf, MaxBytes: 1 << 16}, Variable: variable, Profile: profile})
		if err != nil || len(data) > 1<<16 {
			return
		}
		vs, err := x.(extractor).fromData([]byte(data))
		if err != nil {
			return
		}
		last := core.LastLine([]byte(data))
		for _, v := range vs {
			if v.At.File != lf || v.At.Line < 1 || v.At.Line > last || !strings.HasPrefix(v.Origin, "profile ") || v.NotLiteral != (v.NotLiteralWhy != "") {
				t.Fatalf("%q at %s:%d of %d lines, from %q, not literal %t %q", v.Text, v.At.File, v.At.Line, last, v.Origin, v.NotLiteral, v.NotLiteralWhy)
			}
		}
	})
}

// A generated file of profiles, each with a commandName or none, variables
// of a few names on a line each, and an applicationUrl: every value's
// line lies inside the file and holds its text, each profile that sets A
// gives its value, literal when the profile is a Project one, and
// ASPNETCORE_URLS comes from applicationUrl where the variables do not set
// it. Planted break: value marking no value not literal.
func TestPropertyEachValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		name := rapid.SampledFrom([]string{"A", urlsVariable}).Draw(t, "name")
		var w extracttest.LineWriter
		var want []string
		w.Add(`{"profiles": {`)
		n := rapid.IntRange(0, 4).Draw(t, "profiles")
		for p := range n {
			project := rapid.Bool().Draw(t, "project")
			w.Add(`"p%d": {`, p)
			if project {
				w.Add(`"commandName": "Project",`)
			}
			url := ""
			urlLine := 0
			if rapid.Bool().Draw(t, "url") {
				url = rapid.StringMatching(`[a-z:/0-9]{0,6}`).Draw(t, "applicationUrl")
				urlLine = w.Add(`"applicationUrl": %q,`, url)
			}
			value, line := "", 0
			w.Add(`"environmentVariables": {`)
			vars := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"A", "B", urlsVariable, "a"}), 0, 4, rapid.ID[string]).Draw(t, "vars")
			for i, v := range vars {
				text := rapid.StringMatching(`[a-z0-9 :/]{0,8}`).Draw(t, "value")
				comma := ","
				if i == len(vars)-1 {
					comma = ""
				}
				l := w.Add(`%q: %q%s`, v, text, comma)
				if v == name {
					value, line = text, l
				}
			}
			w.Add(`}`)
			if line == 0 && name == urlsVariable && url != "" {
				value, line = url, urlLine
			}
			if p == n-1 {
				w.Add(`}`)
			} else {
				w.Add(`},`)
			}
			if line > 0 {
				mark := ""
				if !project {
					mark = "!"
				}
				want = append(want, fmt.Sprintf("%s%s@%d", mark, value, line))
			}
		}
		w.Add(`}}`)
		data := []byte(w.Text.String())
		x, err := build(spec(name, ""))
		if err != nil {
			t.Fatal(err)
		}
		vs, err := x.(extractor).fromData(data)
		if len(want) == 0 {
			if err == nil {
				t.Fatalf("no value set, and %d values read\n%s", len(vs), data)
			}
			return
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		lines := strings.Split(string(data), "\n")
		var got []string
		for _, v := range vs {
			extracttest.CheckLine(t, v, lines, data)
			if !strings.Contains(lines[v.At.Line-1], v.Text) {
				t.Fatalf("%q at line %d, %q", v.Text, v.At.Line, lines[v.At.Line-1])
			}
			mark := ""
			if v.NotLiteral {
				mark = "!"
			}
			got = append(got, fmt.Sprintf("%s%s@%d", mark, v.Text, v.At.Line))
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("got  %v\nwant %v\n%s", got, want, data)
		}
	})
}
