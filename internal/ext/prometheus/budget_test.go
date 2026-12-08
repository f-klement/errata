package prometheus

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The values of a request are held to wire.MaxValues and to max_bytes of
// text, keys and conditions in all, and its walks to one node for each
// byte of max_bytes, which many small files of a request can reach.
// Planted breaks: add checking no count; add spending no key; visit
// spending nothing.
func TestTheValuesAndTheWalkAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("a:\n")
	for i := 0; i <= wire.MaxValues; i++ {
		b.WriteString("  - 1\n")
	}
	failsWith(t, extractSpec(t, prom, `{"key": "a[*]"}`, file("p.yml", b.String())), "p.yml:100002: the files hold more than 100000 values, the limit")
	long := "a: [" + strings.Repeat("x", 200) + "]\n"
	if r := extractBounded(t, prom, `{"key": "a[0]"}`, 201, file("p.yml", long)); r.Error != nil {
		t.Fatalf("200 bytes and the key a in 201: %s", *r.Error)
	}
	failsWith(t, extractBounded(t, prom, `{"key": "a[0]"}`, 200, file("p.yml", long)), "p.yml:1: the values pass max_bytes in all")
	failsWith(t, extractBounded(t, prom, `{"key": "a[*]"}`, 209, file("p.yml", "a: ["+strings.Repeat("x", 100)+", "+strings.Repeat("y", 100)+"]\n")), "p.yml:1: the values pass max_bytes in all")
	var files []wire.File
	for range 50 {
		files = append(files, file("p.yml", "a: [{b: 1}, {b: 2}, {b: 3}]\n"))
	}
	same(t, extractBounded(t, prom, `{"key": "a[*].c"}`, 250, files...), "no value: nothing in the 50 files matches key a[*].c")
	failsWith(t, extractBounded(t, prom, `{"key": "a[*].c"}`, 249, files...), "p.yml:1: the walk visits more nodes than max_bytes allows")
}

// deepFan is a file whose a is a list nested depth deep that holds n
// mappings, and a key that steps through every level with [*] and names a
// key none of them sets, so the walk visits every node and finds no value.
func deepFan(depth, n int) (spec string, f wire.File) {
	data := "a: " + strings.Repeat("[", depth) + strings.Repeat("{b: 1},", n-1) + "{b: 1}" + strings.Repeat("]", depth) + "\n"
	return `{"key": "a` + strings.Repeat("[*]", depth) + `.x"}`, file("p.yml", data)
}

// A walk keeps its path as linked steps and writes it out only for a
// value, so a fan of 40000 items under 990 levels costs about what it
// costs under 10: within eight times the CPU time and a pause
// (extracttest.WithinTime, with the fan under 10 levels as its quarter).
// Planted break: all writing the trail out at every item.
func TestADeepFanCostsItsNodesNotItsDepth(t *testing.T) {
	read := func(depth int) func() {
		spec, f := deepFan(depth, 40000)
		return func() {
			if r := extractSpec(t, prom, spec, f); r.NoValue == nil {
				t.Fatalf("depth %d: got %.200s, want no value", depth, shown(r))
			}
		}
	}
	extracttest.WithinTime(t, 0, read(990), read(10))
}
