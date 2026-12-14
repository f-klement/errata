package core

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// A key's segment escapes a byte that is not UTF-8, which JSON would carry
// replaced and so under another path than the one sent, and a C1 control
// such as NEL; any other character stays as written. Planted breaks:
// escaped without its UTF-8 test; without HoldsControl.
func TestAKeySegmentEscapesWhatAPathCannotHold(t *testing.T) {
	for key, want := range map[string]string{
		"a\xffb":   "a%FFb",
		"a\u0085b": "a%C2%85b",
		"é-ü_x.y":  "é-ü_x.y",
		"[*] ?'":   "[*] ?'",
	} {
		if got := keySegment(key); got != want {
			t.Errorf("%q: got %q, want %q", key, got, want)
		}
	}
}

// A key past maxKeyBytes keeps its end, where a file name's extension is,
// after a segment ...: its last segments whole, so the cut makes no empty
// segment, no . and no .., or when its last segment alone is longer, that
// segment's end, cut at a character, never inside one. A key of exactly
// maxKeyBytes stays whole, and the root itself, which has no key, is $.
// Planted breaks: path keeping the key whole; path cutting a key of
// maxKeyBytes; the cut skipping RuneStart; keyEnd cutting at the byte
// alone, which made the segments ” and .. of the two keys below; keyEnd
// passing over a segment that starts at the cut; keyEnd reading the byte
// after the cut, which made the segment . of x./.
func TestAStringsPathIsBounded(t *testing.T) {
	s := stringSet{outer: "v.yaml", used: map[string]bool{}}
	y := func(n int) string { return strings.Repeat("y", n) }
	for name, want := range map[string]string{
		strings.Repeat("é", maxKeyBytes) + "/config.hcl": "v.yaml/.../config.hcl",
		"a/" + y(maxKeyBytes-1):                          "v.yaml/.../" + y(maxKeyBytes-1),
		"a../" + y(maxKeyBytes-3):                        "v.yaml/.../" + y(maxKeyBytes-3),
		"x./" + y(maxKeyBytes-2):                         "v.yaml/.../" + y(maxKeyBytes-2),
		"ab/" + y(maxKeyBytes):                           "v.yaml/.../" + y(maxKeyBytes),
		"ab/c/" + y(maxKeyBytes-2):                       "v.yaml/.../c/" + y(maxKeyBytes-2),
		y(maxKeyBytes):                                   "v.yaml/" + y(maxKeyBytes),
		"x" + y(maxKeyBytes):                             "v.yaml/.../" + y(maxKeyBytes),
	} {
		s := stringSet{outer: "v.yaml", used: map[string]bool{}}
		if got := s.path(name); got != want {
			t.Errorf("%.20q...: got %q, want %q", name, got, want)
		}
	}
	got := s.path(strings.Repeat("é", maxKeyBytes) + "x.hcl")
	if !strings.HasPrefix(got, "v.yaml/.../é") || !strings.HasSuffix(got, "éx.hcl") || len(got) > len("v.yaml/.../")+maxKeyBytes {
		t.Fatalf("one long segment: %q (%d bytes)", got, len(got))
	}
	if got := s.path(""); got != "v.yaml/$" {
		t.Fatalf("the root: %q", got)
	}
}

// keyNames cuts a name to the end path reads of it (keyTail), and the
// path is the one the whole name makes: a key above the string longer
// than maxKeyBytes, a step's key as the prefix, a deep chain, a chain whose
// name is exactly maxKeyBytes partway up, and a key of exactly maxKeyBytes
// under a prefix. Planted breaks: keyTail keeping maxKeyBytes bytes, which
// loses the byte before the cut that tells path whether a segment starts
// there; name's two bounds stopping at maxKeyBytes rather than past it.
func TestAKeyNameIsCutToWhatItsPathReads(t *testing.T) {
	long := strings.Repeat("k", 3*maxKeyBytes)
	leaf := &Node{Shape: Scalar, Text: "s"}
	chain := leaf
	whole := ""
	for i := range 200 {
		chain = &Node{Shape: Mapping, Keys: []string{"c" + strconv.Itoa(i%10)}, Vals: []*Node{chain}}
		whole = joinKey("c"+strconv.Itoa(i%10), whole)
	}
	for _, c := range []struct {
		root   *Node
		prefix string
		whole  string
	}{
		{&Node{Shape: Mapping, Keys: []string{long, "b"}, Vals: []*Node{{Shape: Mapping, Keys: []string{"x"}, Vals: []*Node{leaf}}, {}}}, "", long + "/x"},
		{&Node{Shape: Mapping, Keys: []string{"x"}, Vals: []*Node{leaf}}, keyTail("p/" + long), "p/" + long + "/x"},
		{&Node{Shape: Mapping, Keys: []string{"ab"}, Vals: []*Node{leaf}}, keyTail("q/" + strings.Repeat("y", maxKeyBytes-2)), "q/" + strings.Repeat("y", maxKeyBytes-2) + "/ab"},
		{chain, "", whole},
		{&Node{Shape: Mapping, Keys: []string{"top"}, Vals: []*Node{{Shape: Mapping, Keys: []string{"a"}, Vals: []*Node{{Shape: Mapping, Keys: []string{strings.Repeat("y", maxKeyBytes-2)}, Vals: []*Node{leaf}}}}}}, "", "top/a/" + strings.Repeat("y", maxKeyBytes-2)},
		{&Node{Shape: Mapping, Keys: []string{strings.Repeat("y", maxKeyBytes)}, Vals: []*Node{leaf}}, "p", "p/" + strings.Repeat("y", maxKeyBytes)},
	} {
		got := keyNames([]*Node{c.root}, []*Node{leaf}, c.prefix)[0]
		a, b := stringSet{outer: "v", used: map[string]bool{}}, stringSet{outer: "v", used: map[string]bool{}}
		if len(got) > maxKeyBytes+1 || a.path(got) != b.path(c.whole) {
			t.Errorf("%.20q: got %q, path %q, want %q", c.whole, got, a.path(got), b.path(c.whole))
		}
	}
}

// keyNames costs time and memory linear in the documents: a key of 2n
// bytes above 2n strings, every one selected, allocates no more than three
// times what a key of n bytes above n strings does, where a name built
// whole for each string costs the square. It stops at the last string it
// looks for, so the first of many costs a fraction of the last, and the
// CPU time of 4n strings stays within its quarter's (extracttest.WithinTime).
// Planted breaks: name joining whole segments, with no keyTail; segments
// not kept, which escaped the long key once for each string; walk not
// stopping once every node is found; add scanning every visit before seen,
// which allocates nothing and costs the square in time.
func TestKeyNamesIsLinear(t *testing.T) {
	doc := func(n int) (*Node, []*Node) {
		inner := &Node{Shape: Mapping}
		for i := range n {
			inner.Keys = append(inner.Keys, "m"+strconv.Itoa(i))
			inner.Vals = append(inner.Vals, &Node{Shape: Scalar, Text: "v"})
		}
		return &Node{Shape: Mapping, Keys: []string{strings.Repeat("k", 10*n)}, Vals: []*Node{inner}}, inner.Vals
	}
	cost := func(n int) uint64 {
		root, sel := doc(n)
		return extracttest.Allocated(func() {
			if got := keyNames([]*Node{root}, sel, ""); got[n-1] != keyTail(strings.Repeat("k", 10*n)+"/m"+strconv.Itoa(n-1)) {
				t.Fatalf("%d strings: the last named %q", n, got[n-1])
			}
		})
	}
	if a1, a2 := cost(2000), cost(4000); a2 > 3*a1 {
		t.Errorf("twice the strings and the key allocated %d bytes, over three times %d", a2, a1)
	}
	root, sel := doc(20000)
	first := extracttest.Allocated(func() { keyNames([]*Node{root}, sel[:1], "") })
	last := extracttest.Allocated(func() { keyNames([]*Node{root}, sel[len(sel)-1:], "") })
	if first*4 > last {
		t.Errorf("the first string allocated %d bytes, over a quarter of the last's %d", first, last)
	}
	whole, wholeSel := doc(64000)
	quarter, quarterSel := doc(16000)
	extracttest.WithinTime(t, 0,
		func() { keyNames([]*Node{whole}, wholeSel, "") },
		func() { keyNames([]*Node{quarter}, quarterSel, "") })
}
