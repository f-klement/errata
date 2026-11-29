package cfn

import (
	"strconv"
	"strings"
	"testing"
	"time"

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
	failsWith(t, extractSpec(t, `{"key": "a[*]"}`, file("t.yaml", b.String())), "t.yaml:100002: the files hold more than 100000 values, the limit")
	long := "a: [" + strings.Repeat("x", 200) + "]\n"
	if r := extractBounded(t, `{"key": "a[0]"}`, 201, file("t.yaml", long)); r.Error != nil {
		t.Fatalf("200 bytes and the key a in 201: %s", *r.Error)
	}
	failsWith(t, extractBounded(t, `{"key": "a[0]"}`, 200, file("t.yaml", long)), "t.yaml:1: the values pass max_bytes in all")
	failsWith(t, extractBounded(t, `{"key": "a[*]"}`, 209, file("t.yaml", "a: ["+strings.Repeat("x", 100)+", "+strings.Repeat("y", 100)+"]\n")), "t.yaml:1: the values pass max_bytes in all")
	var tags []string
	for i := range 200 {
		tags = append(tags, "k"+strconv.Itoa(i)+": v")
	}
	var globals strings.Builder
	globals.WriteString("Transform: AWS::Serverless-2016-10-31\nGlobals:\n  Function:\n    Tags: {" + strings.Join(tags, ", ") + "}\nResources:\n")
	for i := range 200 {
		globals.WriteString("  F" + strconv.Itoa(i) + ":\n    Type: AWS::Serverless::Function\n")
	}
	f := file("t.yaml", globals.String())
	same(t, extractSpec(t, `{"resource": "*", "key": "Properties.Tags[*].x"}`, f), `no value: nothing in t.yaml matches resource "*", key Properties.Tags[*].x`)
	failsWith(t, extractBounded(t, `{"resource": "*", "key": "Properties.Tags[*].x"}`, yamlNodes.count(f.Data)*7, f), "the walk visits more nodes than max_bytes allows")
}

// deepFan is a JSON file whose a is a list nested depth deep that holds
// n items, and a key that steps through every level with [*] and past its
// items, so the walk visits every node and finds no value.
func deepFan(depth, n int) (spec string, f wire.File) {
	data := `{"a": ` + strings.Repeat("[", depth) + strings.Repeat("1,", n-1) + "1" + strings.Repeat("]", depth) + "}"
	return `{"key": "a` + strings.Repeat("[*]", depth) + `.x"}`, file("t.json", data)
}

// fastest is the shortest of three runs of f.
func fastest(f func()) time.Duration {
	best := time.Duration(1<<63 - 1)
	for range 3 {
		start := time.Now()
		f()
		best = min(best, time.Since(start))
	}
	return best
}

// A walk keeps its path as linked steps and writes it out only for a
// value, so a fan of 40000 items under 990 levels costs about what it
// costs under 10: the fastest of three reads of each, within four times
// and 50 ms. A walk that copied its path at each node took 0.85 s for the
// deep one, and a file of 2 MB reached the 20 s deadline. Planted break:
// sequence writing the steps out at every item.
func TestADeepFanCostsItsNodesNotItsDepth(t *testing.T) {
	read := func(depth int) time.Duration {
		spec, f := deepFan(depth, 40000)
		return fastest(func() {
			if r := extractSpec(t, spec, f); r.NoValue == nil {
				t.Fatalf("depth %d: got %.200s, want no value", depth, shown(r))
			}
		})
	}
	shallow, deep := read(10), read(990)
	if deep > 4*shallow+50*time.Millisecond {
		t.Fatalf("40000 items under 990 levels took %s, past four times the %s under 10 and 50 ms", deep, shallow)
	}
}

// BenchmarkADeepFan reads a fan of a million items, a file of 2 MB, under
// 990 levels: a walk that copied its path at each node took the 20 s
// deadline on such a file.
func BenchmarkADeepFan(b *testing.B) {
	spec, f := deepFan(990, 1000000)
	b.SetBytes(int64(len(f.Data)))
	for b.Loop() {
		if r := extractSpec(b, spec, f); r.NoValue == nil {
			b.Fatalf("got %.200s, want no value", shown(r))
		}
	}
}
