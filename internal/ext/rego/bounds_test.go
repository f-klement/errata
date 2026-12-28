package rego

import (
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The read takes time in proportion to the file on a rule of many
// definitions, each a value placed on its line. Its CPU time is held to a
// ratio, so that it holds on a loaded node: a quarter of the input is read
// too, and the whole may take at most eight times as long and a pause
// (extracttest.WithinTime). The read is of 65536 definitions, 1.1 MB, so
// the quadratic break below is most of the whole and fails it by a wide
// margin; at 16384 it passed the bound by 9 % on a CI node. Planted break:
// each value's line counted from the file's start, which took 6.6 s for a
// MiB of such lines on a CI node, against 0.45 s for a quarter of it.
func TestTheReadIsLinearInTheFile(t *testing.T) {
	extracttest.WithinTime(t, 0, readingRules(t, 65536), readingRules(t, 16384))
}

// readingRules is a read of x from a module that defines it n times, with
// max_bytes far past the module, so only the read's own cost counts.
func readingRules(t *testing.T, n int) func() {
	t.Helper()
	var b strings.Builder
	b.WriteString("package p\n")
	for i := range n {
		b.WriteString("x contains " + strconv.Itoa(i) + "\n")
	}
	data := []byte(b.String())
	return func() {
		r, err := spec{rule: []string{"x"}}.read([]wire.File{{Path: "p.rego", Data: data}}, 1<<40)
		if err != nil || len(r.values) != n {
			t.Fatalf("read %d values, %v; want %d", len(r.values), err, n)
		}
	}
}

// The Rego of a request, every .rego file and every string of a template
// together, may be one byte for every 128 of max_bytes, before it is
// parsed. The file that passes the limit is named, at its first line, and
// for a template the string. Planted break: parse never charging the
// budget, which parsed the second file.
func TestARequestPastItsRegoBudgetIsRefused(t *testing.T) {
	half := "package p\n" + strings.Repeat("#", 49) + "\n" // 60 bytes
	small := ext.Within(100 * bytesPerRegoByte)
	same(t, small.Extract(t, `{"rule": "x"}`, accepttest.File("a.rego", half)), "no value: no rule x in a.rego")
	same(t, small.Extract(t, `{"rule": "x"}`, accepttest.File("a.rego", half), accepttest.File("b.rego", half)),
		"error: b.rego:1: the Rego of the files passes 100 bytes, the limit, one for every 128 bytes of max_bytes; raise max_bytes to read more")
	tpl := "apiVersion: templates.gatekeeper.sh/v1\nkind: ConstraintTemplate\nmetadata: {name: t}\nspec:\n  targets:\n  - rego: |\n" +
		"      package t\n      " + strings.Repeat("#", 99) + "\n" // 110 bytes of Rego
	same(t, small.Extract(t, `{"rule": "x"}`, accepttest.File("t.yaml", tpl)),
		"error: t.yaml:7: spec.targets[0].rego: the Rego of the files passes 100 bytes, the limit, one for every 128 bytes of max_bytes; raise max_bytes to read more")
}

// heapPerRegoByte is the most heap the read of a byte of Rego may take:
// 1353 bytes, the most of 27 shapes measured at 256 KiB and 1 MiB on a CI
// node on 2026-12-24 (bytesPerRegoByte), with a margin.
const heapPerRegoByte = 1600

// The worst shapes measured, read at the Rego budget of 8 MiB of
// max_bytes, 64 KiB, take at most heapPerRegoByte of heap for each byte,
// sampled every millisecond: a chain of additions near the parse's depth
// limit, an array of numbers, an array of one rule's name, and METADATA
// blocks whose YAML aliases repeat a list, which the read refuses before
// it expands them. The race detector multiplies what a test holds, so a
// race run skips the heap check. Planted break: aliasedMetadata finding
// no alias, which expanded the blocks to about 2700 bytes a byte.
func TestTheHeapHoldsAtTheBudget(t *testing.T) {
	if extracttest.RaceEnabled {
		t.Skip("the race detector multiplies the heap a read holds")
	}
	const maxBytes = 8 << 20
	budget := maxBytes / bytesPerRegoByte
	for name, s := range map[string]struct{ head, unit, tail string }{
		"additions": {"package p\np := 1\n", "q := 1" + strings.Repeat("+1", 9900) + "\n", ""},
		"numbers":   {"package p\np := [", "1,", "1]\n"},
		"names":     {"package p\nq := 1\np := [", "q,", "q]\n"},
		"aliases":   {"package p\np := 1\n", aliasBlock, ""},
	} {
		text := upTo(budget, s.head, s.unit, s.tail)
		peak, err := peakHeap(func() error {
			_, err := spec{rule: []string{"p"}}.read([]wire.File{{Path: "p.rego", Data: []byte(text)}}, maxBytes)
			return err
		})
		if limit := uint64(heapPerRegoByte * len(text)); peak > limit {
			t.Errorf("%s: %d bytes of Rego took %d MiB of heap, past %d MiB (%v)", name, len(text), peak>>20, limit>>20, err)
		}
	}
}

// aliasBlock is a METADATA block of 8.7 KB whose aliases repeat a list of
// ten elements 28000 times, and a rule it annotates.
var aliasBlock = "# METADATA\n# custom:\n#  z: [" + strings.Repeat("x,", 4199) + "x]\n" +
	"#  a: &a [x,x,x,x,x,x,x,x,x,x]\n#  b: &b [" + strings.Repeat("*a,", 9) + "*a]\n#  c: &c [" + strings.Repeat("*b,", 9) + "*b]\n" +
	"#  d: &d [" + strings.Repeat("*c,", 9) + "*c]\n#  e: [" + strings.Repeat("*d,", 27) + "*d]\np := 1\n"

// upTo is head, then unit as many times as keeps the text within n bytes,
// then tail.
func upTo(n int, head, unit, tail string) string {
	return head + strings.Repeat(unit, (n-len(head)-len(tail))/len(unit)) + tail
}

// peakHeap is the most heap read holds above what was in use before it,
// sampled every millisecond, and read's error.
func peakHeap(read func() error) (uint64, error) {
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	done := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak.Store(max(peak.Load(), m.HeapInuse))
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	err := read()
	close(done)
	<-sampled
	return max(peak.Load(), base.HeapInuse) - base.HeapInuse, err
}
