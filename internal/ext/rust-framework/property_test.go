package rustframework

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, at the line that sets it, whatever
// blanks, comments, CRLF line ends and other profiles stand around it: a
// key global sets is global's, else the selected profile's, else
// default's, as figment merges them. The model counts the lines it
// writes. Planted breaks: merged taking a over b; fromCore giving each
// node of a mapping its mapping's line.
func TestPropertyEveryValueLiesAtTheLineThatSetsIt(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		eol := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "eol")
		var b strings.Builder
		line := 1
		write := func(s string) {
			b.WriteString(s + eol)
			line++
		}
		set := map[string]map[string]int{} // profile, key: line
		order := rapid.Permutation([]string{"default", "release", "global", "debug"}).Draw(t, "order")
		for _, p := range order {
			write(rapid.SampledFrom([]string{"", "# c", " "}).Draw(t, "before"))
			write("[" + p + "]")
			set[p] = map[string]int{}
			for _, k := range []string{"a", "b", "c"} {
				if rapid.Bool().Draw(t, "sets") {
					set[p][k] = line
					write(k + " = " + strconv.Itoa(line))
				}
			}
		}
		f := accepttest.File("Rocket.toml", b.String())
		for _, k := range []string{"a", "b", "c"} {
			want := "no value"
			for _, p := range []string{"default", "release", "global"} {
				if l, ok := set[p][k]; ok {
					want = "Rocket.toml:" + strconv.Itoa(l) + "=" + strconv.Itoa(l)
				}
			}
			got := shown(ext.Extract(t, `{"framework": "rocket", "profile": "release", "key": "`+k+`"}`, f))
			if !strings.HasPrefix(got, want) || want != "no value" && got != want {
				t.Fatalf("%s: got %s, want %s\n%q", k, got, want, b.String())
			}
		}
	})
}
