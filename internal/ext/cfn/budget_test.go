package cfn

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The values of a request are held to wire.MaxValues and to max_bytes of
// text, keys and conditions in all, and its walks to one node for each
// byte of max_bytes, which bounds SAM's merge of one global into every
// resource. Planted breaks: add checking no count; add spending no key;
// visit spending nothing.
func TestTheValuesAndTheWalkAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("a:\n")
	for i := 0; i <= wire.MaxValues; i++ {
		b.WriteString("  - 1\n")
	}
	failsWith(t, ext.Extract(t, `{"key": "a[*]"}`, accepttest.File("t.yaml", b.String())), "t.yaml:100002: the files hold more than 100000 values, the limit")
	long := "a: [" + strings.Repeat("x", 200) + "]\n"
	if r := ext.Within(201).Extract(t, `{"key": "a[0]"}`, accepttest.File("t.yaml", long)); r.Error != nil {
		t.Fatalf("200 bytes and the key a in 201: %s", *r.Error)
	}
	failsWith(t, ext.Within(200).Extract(t, `{"key": "a[0]"}`, accepttest.File("t.yaml", long)), "t.yaml:1: the values pass max_bytes in all")
	failsWith(t, ext.Within(209).Extract(t, `{"key": "a[*]"}`, accepttest.File("t.yaml", "a: ["+strings.Repeat("x", 100)+", "+strings.Repeat("y", 100)+"]\n")), "t.yaml:1: the values pass max_bytes in all")
	var tags []string
	for i := range 200 {
		tags = append(tags, "k"+strconv.Itoa(i)+": v")
	}
	var globals strings.Builder
	globals.WriteString("Transform: AWS::Serverless-2016-10-31\nGlobals:\n  Function:\n    Tags: {" + strings.Join(tags, ", ") + "}\nResources:\n")
	for i := range 200 {
		globals.WriteString("  F" + strconv.Itoa(i) + ":\n    Type: AWS::Serverless::Function\n")
	}
	f := accepttest.File("t.yaml", globals.String())
	same(t, ext.Extract(t, `{"resource": "*", "key": "Properties.Tags[*].x"}`, f), `no value: nothing in t.yaml matches resource "*", key Properties.Tags[*].x`)
	failsWith(t, ext.Within(yamlNodes.count(f.Data)*7).Extract(t, `{"resource": "*", "key": "Properties.Tags[*].x"}`, f), "the walk visits more nodes than max_bytes allows")
}

// deepFan is a JSON file whose a is a list nested depth deep that holds
// n items, and a key that steps through every level with [*] and past its
// items, so the walk visits every node and finds no value.
func deepFan(depth, n int) (spec string, f wire.File) {
	data := `{"a": ` + strings.Repeat("[", depth) + strings.Repeat("1,", n-1) + "1" + strings.Repeat("]", depth) + "}"
	return `{"key": "a` + strings.Repeat("[*]", depth) + `.x"}`, accepttest.File("t.json", data)
}

// A walk keeps its path as linked steps and writes it out only for a
// value, so a fan of 40000 items under 990 levels costs about what it
// costs under 10: within eight times the CPU time and a pause
// (extracttest.WithinTime, with the fan under 10 levels as its quarter).
// A walk that copied its path at each node took 0.85 s for the deep one,
// and a file of 2 MB reached the 20 s deadline. Planted break: sequence
// writing the steps out at every item.
func TestADeepFanCostsItsNodesNotItsDepth(t *testing.T) {
	read := func(depth int) func() {
		spec, f := deepFan(depth, 40000)
		return func() {
			if r := ext.Extract(t, spec, f); r.NoValue == nil {
				t.Fatalf("depth %d: got %.200s, want no value", depth, shown(r))
			}
		}
	}
	extracttest.WithinTime(t, 0, read(990), read(10))
}

// BenchmarkADeepFan reads a fan of a million items, a file of 2 MB, under
// 990 levels: a walk that copied its path at each node took the 20 s
// deadline on such a file.
func BenchmarkADeepFan(b *testing.B) {
	spec, f := deepFan(990, 1000000)
	b.SetBytes(int64(len(f.Data)))
	for b.Loop() {
		if r := ext.Extract(b, spec, f); r.NoValue == nil {
			b.Fatalf("got %.200s, want no value", shown(r))
		}
	}
}
