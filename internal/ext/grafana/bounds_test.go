package grafana

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The values of a request are held to wire.MaxValues and to max_bytes of
// text, keys and conditions in all, and its walks to one node for each
// byte of max_bytes, which many small files of a request can reach; a file
// is held to one node for every 7 bytes of YAML and 8 of JSON before it is
// parsed, and to 1000 levels of nesting. Planted breaks: add checking no
// count; add spending no key; visit spending nothing; parseJSON skipping
// the node count.
func TestTheValuesAndTheWalkAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("apiVersion: 1\na:\n")
	for i := 0; i <= wire.MaxValues; i++ {
		b.WriteString("  - 1\n")
	}
	failsWith(t, read(t, `{"key": "a[*]"}`, "p.yml", b.String()), "p.yml:100003: the files hold more than 100000 values, the limit")
	long := "apiVersion: 1\na: [" + strings.Repeat("x", 200) + "]\n"
	if r := ext.Within(201).Extract(t, `{"key": "a[0]"}`, accepttest.File("p.yml", long)); r.Error != nil {
		t.Fatalf("200 bytes and the key a in 201: %s", *r.Error)
	}
	failsWith(t, ext.Within(200).Extract(t, `{"key": "a[0]"}`, accepttest.File("p.yml", long)), "p.yml:2: the values pass max_bytes in all")
	var files []wire.File
	for range 50 {
		files = append(files, accepttest.File("p.yml", "apiVersion: 1\na: [{b: 1}, {b: 2}, {b: 3}]\n"))
	}
	same(t, ext.Within(250).Extract(t, `{"key": "a[*].c"}`, files...), "no value: nothing in the 50 files matches key a[*].c")
	failsWith(t, ext.Within(249).Extract(t, `{"key": "a[*].c"}`, files...), "p.yml:2: the walk visits more nodes than max_bytes allows")
	failsWith(t, ext.Within(64).Extract(t, `{"dashboard": "*", "key": "uid"}`, accepttest.File("d.json", `{"title": "t", "a": [1,2,3,4,5]}`)), "d.json: may hold 22 nodes, past the limit of 8")
	failsWith(t, ext.Within(64).Extract(t, `{"key": "a"}`, accepttest.File("p.yml", "apiVersion: 1\na: [1,2,3,4,5]\n")), "p.yml: may hold 22 nodes, past the limit of 9")
	failsWith(t, read(t, `{"dashboard": "*", "key": "uid"}`, "d.json", `{"title": "t", "a": `+strings.Repeat("[", 1002)+strings.Repeat("]", 1002)+"}"), "d.json:1: nested more than 1000 levels deep")
	failsWith(t, read(t, `{"key": "a"}`, "p.yml", "apiVersion: 1\na: "+strings.Repeat("[", 1002)+strings.Repeat("]", 1002)+"\n"), "p.yml:2: nested more than 1000 levels deep")
}

// deepFan is a file whose a is a list nested depth deep that holds n
// mappings, and a key that steps through every level with [*] and names a
// key none of them sets, so the walk visits every node and finds no value.
func deepFan(depth, n int) (spec string, f wire.File) {
	data := "apiVersion: 1\na: " + strings.Repeat("[", depth) + strings.Repeat("{b: 1},", n-1) + "{b: 1}" + strings.Repeat("]", depth) + "\n"
	return `{"key": "a` + strings.Repeat("[*]", depth) + `.x"}`, accepttest.File("p.yml", data)
}

// A walk keeps its path as linked steps and its place in a fixed array,
// and writes the path out only for a value, so a fan of 40000 items under
// 990 levels costs about what it costs under 10: within eight times the
// CPU time and a pause (extracttest.WithinTime, with the fan under 10
// levels as its quarter). Planted break: all writing the trail out at
// every item.
func TestADeepFanCostsItsNodesNotItsDepth(t *testing.T) {
	run := func(depth int) func() {
		spec, f := deepFan(depth, 40000)
		return func() {
			if r := ext.Extract(t, spec, f); r.NoValue == nil {
				t.Fatalf("depth %d: got %.200s, want no value", depth, shown(r))
			}
		}
	}
	extracttest.WithinTime(t, 0, run(990), run(10))
}
