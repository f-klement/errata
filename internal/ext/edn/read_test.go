package edn

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// readsOrRefuses is what parse makes of data: "ok" and the form's text
// for a scalar, or the refusal.
func readsOrRefuses(data string) string {
	f, err := parse([]byte(data), 1<<30)
	if err != nil {
		return "refused: " + err.Error()
	}
	return "ok " + f.text
}

// Forms nest to maxDepth levels and no deeper, counted alike by a
// collection, a tag and a discard, and each level is left as it closes,
// so a thousand siblings at one level read. Planted breaks: enter's > as
// >=; enter counting down; collection, discard and taggedForm each
// leaving no level.
func TestNestingHoldsToMaxDepth(t *testing.T) {
	refusal := "refused: line 1: nested more than 1000 levels deep, the limit"
	many := func(item string) string { return "[" + strings.Repeat(item+" ", 1100) + "]" }
	for name, c := range map[string]struct{ data, want string }{
		"1000 vectors":          {strings.Repeat("[", 1000) + strings.Repeat("]", 1000), "ok "},
		"1001 vectors":          {strings.Repeat("[", 1001) + strings.Repeat("]", 1001), refusal},
		"999 tags in a vector":  {"[" + strings.Repeat("#a ", 999) + "1]", "ok "},
		"1000 tags in a vector": {"[" + strings.Repeat("#a ", 1000) + "1]", refusal},
		"1000 discards":         {strings.Repeat("#_ ", 1000) + strings.Repeat("1 ", 1000) + "2", "ok 2"},
		"1001 discards":         {strings.Repeat("#_ ", 1001) + strings.Repeat("1 ", 1001) + "2", refusal},
		"siblings":              {many("[]"), "ok "},
		"discarded siblings":    {many("#_ 1"), "ok "},
		"tagged siblings":       {many("#a 1"), "ok "},
	} {
		if got := readsOrRefuses(c.data); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A tagged element's text is a slice of the file, never a copy: a
// thousand tags around one long string allocate about what the file
// holds (709 KB for this file of 103 KB, held to 16 times its size), where
// a copy at each level allocated the file a thousand times over, 107 MB. Planted break: tagged copying
// its text, string(p.data[start:p.pos]).
func TestNestedTagsCopyNoText(t *testing.T) {
	data := []byte(strings.Repeat("#a ", 999) + `"` + strings.Repeat("x", 100_000) + `"`)
	var err error
	got := extracttest.Allocated(func() { _, err = parse(data, 32<<20) })
	if err != nil {
		t.Fatal(err)
	}
	if bound := uint64(16 * len(data)); got > bound {
		t.Errorf("parse allocated %d bytes for a file of %d, past %d", got, len(data), bound)
	}
}

// The file's first byte that is not UTF-8 is named at its line, past
// valid characters of more than one byte, and before lines after it.
// Planted breaks: invalidAt's loop and test negated; its loop never
// running; its test taking a valid character as the bad byte.
func TestTheLineOfABadByte(t *testing.T) {
	for data, want := range map[string]string{
		"[\"é\"\n\"\xff\"]": "refused: line 2: a byte that is not UTF-8",
		"[\"é\xff\"\n1\n2]": "refused: line 1: a byte that is not UTF-8",
	} {
		if got := readsOrRefuses(data); !strings.HasPrefix(got, want) {
			t.Errorf("%q: got %q, want %q", data, got, want)
		}
	}
	if got := (readError{3, "why"}).Error(); got != "line 3: why" {
		t.Errorf("a readError reads %q", got)
	}
}

// An #inst reads to its millisecond across its parts' whole ranges, and
// is refused one past each edge. Planted breaks, each its row's: check's
// year, month, day, hour, minute and second bounds moved by one; fields
// reading no fraction; fraction's loop past the text; zone's sign and
// offset bounds.
func TestInstRangeEdges(t *testing.T) {
	ms := func(s string) string {
		v, err := instMillis(s)
		if err != nil {
			return err.Error()
		}
		return strconv.FormatInt(v, 10)
	}
	for in, want := range map[string]string{
		"1583-01-01":                  "-12212553600000",
		"1582-12-31":                  "a year before 1583, which Java's calendar counts in the Julian calendar",
		"2026-01-01":                  "1767225600000",
		"2026-12-31":                  "1798675200000",
		"2026-00-01":                  "no such day",
		"2026-13-01":                  "no such day",
		"2026-01-00":                  "no such day",
		"2026-01-32":                  "no such day",
		"2026-02-29":                  "no such day",
		"2028-02-29":                  "1835395200000",
		"2026-12-31T23:59:59Z":        "1798761599000",
		"2026-12-31T24:00:00Z":        "no such time of day; errata reads no leap second",
		"2026-12-31T23:60:00Z":        "no such time of day; errata reads no leap second",
		"2026-12-31T23:59:60Z":        "no such time of day; errata reads no leap second",
		"2026-12-31T23:59:59.5":       "1798761599500",
		"2026-12-31T23:59:59.123456Z": "1798761599123",
		"2026-12-31T23:59:59.Z":       "not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00",
		"2026-12-31T23:59.5":          "not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00",
		"2026-12-31T23:00:00+01:00":   "1798754400000",
		"2026-12-31T23:00:00-23:59":   "1798844340000",
		"2026-12-31T23:00:00+24:00":   "not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00",
		"2026-12-31T23:00:00+00:60":   "not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00",
		"2026-12-31T23:00:00*01:00":   "not a date clojure.instant reads, such as 2026-12-22 or 2026-12-22T10:00:00.5+01:00",
	} {
		if got := ms(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// A string's \u escapes read as characters, a surrogate pair as one, up
// to the edges of each half's range; half a pair alone is refused. A
// character \uXXXX reads, and one character after \ up to U+FFFF. Planted
// breaks: escape reading no \u; the pair's bounds moved by one;
// isSurrogate's upper bound; hex4 refusing four digits at the end; charValue
// passing a surrogate; oneChar's bound.
func TestEscapesAndCharactersAtTheirEdges(t *testing.T) {
	for in, want := range map[string]string{
		`"\u00e9\uD83D\uDE00"`:       "ok é\U0001F600",
		`"\uD800\uDC00\uDBFF\uDFFF"`: "ok \U00010000\U0010FFFF",
		`"\uDC00\uDC00"`:             `refused: line 1: \uDC00 is half of a surrogate pair, without its other half`,
		`"\uDFFF"`:                   `refused: line 1: \uDFFF is half of a surrogate pair, without its other half`,
		`"\uD800\uE000"`:             `refused: line 1: \uD800 is half of a surrogate pair, without its other half`,
		`"\uD7FF\uE000"`:             "ok \uD7FF\uE000",
		`"\u12"`:                     `refused: line 1: \u takes four hexadecimal digits`,
		`"\q"`:                       `refused: line 1: \q is no escape EDN writes in a string`,
		`\u0041`:                     `ok \u0041`,
		`\uDFFF`:                     `refused: line 1: "\\uDFFF" is no character EDN writes`,
		"\\\uffff":                   "ok \\\uffff",
		"\\\U00010000":               "refused: line 1: \"\\\\\U00010000\": write white space by its name",
		`[a"b"]`:                     "ok ",
	} {
		if got := readsOrRefuses(in); !strings.HasPrefix(got, want) {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
	if f, err := parse([]byte(`[a"b"]`), 1<<20); err != nil || len(f.items) != 2 || f.items[1].text != "b" {
		t.Errorf(`[a"b"] is a symbol and a string: got %+v, %v`, f, err)
	}
}

// A float a double cannot hold is refused, zero itself not; a decimal's
// exponent holds nine digits. Planted breaks: checkDouble's tests negated;
// number's nine as ten.
func TestNumbersAtTheirEdges(t *testing.T) {
	for in, want := range map[string]string{
		"0.0":           "ok 0.0",
		"0e5":           "ok 0e5",
		"1e400":         "refused: line 1: the float \"1e400\" is past what a double holds",
		"1e-400":        "refused: line 1: the float \"1e-400\" is past what a double holds",
		"1e999999999M":  "ok 1e999999999M",
		"1e1000000000M": "refused: line 1: the decimal \"1e1000000000M\" has an exponent of more than nine digits",
	} {
		if got := readsOrRefuses(in); !strings.HasPrefix(got, want) {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

// A key that is no keyword, string or symbol is printed with one space
// between its items, a tagged element as its tag and its form, an #inst
// and a #uuid as their tag and string, and a string quoted with its
// escapes. Planted breaks: printed giving a tagged element as written;
// quoted escaping no quote; printed dropping #inst.
func TestACompositeKeyIsPrinted(t *testing.T) {
	data := "{[#foo  1 ; note\n #inst \"2026-01-01\" #uuid \"f81d4fae-7dec-11d0-a765-00a0c91e6bf6\" \"a\\\"b\\n\" \\a 1N (x)] 2}"
	f, err := parse([]byte(data), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := `[#foo 1 #inst "2026-01-01" #uuid "f81d4fae-7dec-11d0-a765-00a0c91e6bf6" "a\"b\n" \a 1N (x)]`
	if got := segment(f.items[0]); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := extracted(t, `{"path": "['[#foo 1]']"}`, "{[#foo\n  1] 2}"); got != "deps.edn:2=2 ! {#foo}" {
		t.Errorf("a path names a tagged element in a key printed: got %q", got)
	}
}

// A map key nested a thousand levels deep, in vectors, in maps or under
// tags, is printed once: parse and the tree allocate a small multiple of
// the file, where a text built at each level allocated the depth times the
// key (806 times a key of 10 KB in 800 vectors). Planted breaks: printTo
// building each collection's items as a string of their own; printTo
// building a tagged element's text apart.
func TestANestedKeyIsPrintedOnce(t *testing.T) {
	x := `"` + strings.Repeat("x", 100_000) + `"`
	for name, data := range map[string]string{
		"vectors": "{" + strings.Repeat("[", 999) + x + strings.Repeat("]", 999) + " 1}",
		"maps":    strings.Repeat("{", 1000) + x + " 1" + strings.Repeat("} 1", 999) + "}",
		"tags":    "{" + strings.Repeat("#a ", 999) + x + " 1}",
	} {
		var err error
		got := extracttest.Allocated(func() {
			var f *form
			if f, err = parse([]byte(data), 32<<20); err == nil {
				_, err = newBuilder().node(f, nil)
			}
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if bound := uint64(16 * len(data)); got > bound {
			t.Errorf("%s: allocated %d bytes for a file of %d, past %d", name, got, len(data), bound)
		}
	}
}

// computedKeys is a map whose one key holds n tagged elements of n tags,
// over a vector of 4n integers, each followed by sep.
func computedKeys(n int, sep string) string {
	return computedKeysOver(n, "1"+sep)
}

// computedKeysOver is computedKeys with 4n items written as item.
func computedKeysOver(n int, item string) string {
	var sb strings.Builder
	sb.WriteString("{[")
	for i := range n {
		sb.WriteString("#a" + strconv.Itoa(i) + " 0 ")
	}
	sb.WriteString("] [")
	sb.WriteString(strings.Repeat(item, 4*n))
	sb.WriteString("]}")
	return sb.String()
}

// replied is the plugin's own reply to spec over data, at deps.edn,
// without the host's reading of it, whose cost a cost test of the plugin
// does not hold.
func replied(t *testing.T, spec, data string) string {
	t.Helper()
	s, err := parseSpec([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	r := extract(s, wire.ExtractRequest{Files: []wire.File{{Path: "deps.edn", Data: []byte(data)}}, MaxBytes: 32 << 20})
	return strings.Join(shownValues(r), " | ")
}

// conditionOf is the condition of the last value the plugin replies to
// $ as map over data, at deps.edn, or its error: a cost test of the reader
// does not hold the cost of printing a reply, whose JSON costs the square
// of the depth.
func conditionOf(t *testing.T, data string) string {
	t.Helper()
	s, err := parseSpec([]byte(`{"path": "$", "as": "map"}`))
	if err != nil {
		t.Fatal(err)
	}
	r := extract(s, wire.ExtractRequest{Files: []wire.File{{Path: "deps.edn", Data: []byte(data)}}, MaxBytes: 32 << 20})
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case len(r.Values) == 0 || r.Values[len(r.Values)-1].Condition == nil:
		return "no condition"
	}
	return *r.Values[len(r.Values)-1].Condition
}

// The tags of a map's computed keys are kept once and shared by every
// value under the map. A key of 400 tags over 1600 values allocates what
// the reply of 1600 nodes takes (about 450 times the file, on their own
// lines), where a copy of the tags for each value allocated 4900 times the
// file in the tree alone. A key of 2000 tags over 8000 values reads in
// 45 ms, where reading the chain again for each value's spot took 460 ms;
// before the chains, each value searched its spot's tags for each of its
// own, 0.8 s for the key of 400 tags. A map read whole names each tag
// once, the outermost first. Planted breaks: scalar marking a copy of
// each chain's tags; condition reading a chain again for each spot.
func TestComputedKeyTagsAreShared(t *testing.T) {
	for _, sep := range []string{"\n", " "} {
		data := computedKeys(400, sep)
		var got string
		alloc := extracttest.Allocated(func() { got = replied(t, `{"path": "$", "as": "map"}`, data) })
		if !strings.Contains(got, "! {#a0, #a1, #a2, ") || !strings.HasSuffix(got, ", #a399}") {
			t.Fatalf("%q: got %q", sep, got[max(0, len(got)-200):])
		}
		if bound := uint64(1000 * len(data)); alloc > bound {
			t.Errorf("%q: allocated %d bytes for a file of %d, past %d", sep, alloc, len(data), bound)
		}
		data = computedKeys(2000, sep)
		extracttest.WithinTime(t, 200*time.Millisecond, func() { replied(t, `{"path": "$", "as": "map"}`, data) }, nil)
	}
	nested := "{#a 0 {#b 0 [1 #c 2]}}"
	if got := replied(t, `{"path": "$", "as": "map"}`, nested); !strings.HasSuffix(got, " ! {#a, #b, #c}") {
		t.Errorf("nested: got %q", got)
	}
}

// Maps on one line under the same computed keys share one chain, so a
// value of each map reads one chain at its spot, not one for every map
// on the line. Planted breaks: chain making a new chain for every map;
// mark keeping a chain at a spot each time it is marked.
func TestManyMapsOnALineShareTheirChain(t *testing.T) {
	data := "[" + strings.Repeat("{#b 0 1} ", 10_000) + "]"
	read := func() {
		got := replied(t, `{"path": "[*]", "as": "map"}`, data)
		if strings.Count(got, " ! {#b}") != 10_000 {
			t.Errorf("got %q", got[:200])
		}
	}
	extracttest.WithinTime(t, 600*time.Millisecond, read, nil)
}

// A spot holds a chain for each map on its line whose computed keys
// differ, here 6000 maps on one line whose keys hold three of 30 tags,
// each map in an order of its own, and each value reads the spot's tags
// worked out once, not every chain at the spot: 4000 maps read in 90 ms
// of CPU on a runner node, where each value reading every chain took
// 2.3 s. And the tags of a spot that holds two chains are those below the
// chain both stand under, so 4000 lines that each hold a 1 under a key of
// 1000 tags and a 1 in a map of a computed key of its own allocate 500
// times the file, most of it the reply, where copying the 1000 tags at
// each line allocated 11,600 times. Planted breaks: condition reading
// every chain of a spot for each value; spotTags writing out every tag of
// the chains, the shared one's too; chain giving every chain a depth of 1.
func TestManyKeyOrdersOnALine(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("[")
	maps := 0
	for a := 0; a < 30 && maps < 6000; a++ {
		for b := 0; b < 30 && maps < 6000; b++ {
			for c := 0; c < 30 && maps < 6000; c++ {
				if a != b && b != c && a != c {
					fmt.Fprintf(&sb, "{[#t%d 0 #t%d 0 #t%d 0] 0 :x 1} ", a, b, c)
					maps++
				}
			}
		}
	}
	sb.WriteString("]")
	data := sb.String()
	tags := make([]string, 30)
	for i := range tags {
		tags[i] = "#t" + strconv.Itoa(i)
	}
	want := "=1 ! {" + strings.Join(tags, ", ") + "}"
	extracttest.WithinTime(t, 500*time.Millisecond, func() {
		if got := replied(t, `{"path": "[*].:x"}`, data); strings.Count(got, want) != 6000 {
			t.Errorf("got %q", got[:min(len(got), 300)])
		}
	}, nil)
	data = computedKeysOver(1000, "{#x 0 1} 1\n")
	var got string
	alloc := extracttest.Allocated(func() { got = replied(t, `{"path": "$", "as": "map"}`, data) })
	if !strings.HasSuffix(got, ", #a999, #x}") {
		t.Fatalf("two chains: got %q", got[max(0, len(got)-200):])
	}
	t.Logf("two chains: allocated %d bytes for a file of %d", alloc, len(data))
	if bound := uint64(1000 * len(data)); alloc > bound {
		t.Errorf("two chains: allocated %d bytes for a file of %d, past %d", alloc, len(data), bound)
	}
}

// insideAndOut is one line on which n texts stand both inside inner, a
// map written with %s where its values go, and outside it, in a map of
// the computed key #o: each text's spot holds inner's chain and #o's.
func insideAndOut(n int, inner string) string {
	var vals strings.Builder
	for i := range n {
		vals.WriteString("a" + strconv.Itoa(i) + " ")
	}
	return "{[#o 0] [" + fmt.Sprintf(inner, "["+vals.String()+"]") + " " + vals.String() + "]}"
}

// bigKey is a map whose computed key holds k tags, its value written
// with %s.
func bigKey(k int) string {
	var sb strings.Builder
	sb.WriteString("{[")
	for i := range k {
		sb.WriteString("#t" + strconv.Itoa(i) + " 0 ")
	}
	sb.WriteString("] %s}")
	return sb.String()
}

// deepKeys is d maps nested, each of one computed key of its own, the
// innermost's value written with %s.
func deepKeys(d int) string {
	var sb strings.Builder
	for i := range d {
		sb.WriteString("{#d" + strconv.Itoa(i) + " 0 ")
	}
	sb.WriteString("%s" + strings.Repeat("}", d))
	return sb.String()
}

// The spots that hold the same chains in the same order share their
// tags, worked out once, and a value merges them once: n texts on one
// line, each inside a map of k computed tags and outside it, allocate
// under 400 times the file, where working out each spot's tags anew
// copied the k tags n times (2.7 GB for 80 KB at n = k = 4000), and n
// texts inside d nested maps of one computed key each and outside them
// read within 100 ms of CPU, where each spot walked the d maps (753 ms
// for n = 2000, d = 800). Each is the reader's cost alone: printing the
// reply of 800 nested maps costs the square of the depth. Planted
// breaks: spotTags keeping a set for each spot; condition merging a set
// again at each spot that holds it.
func TestSpotsOfOneSetShareTheirTags(t *testing.T) {
	data := insideAndOut(4000, bigKey(4000))
	var got string
	alloc := extracttest.Allocated(func() { got = conditionOf(t, data) })
	if !strings.HasPrefix(got, "#o, #t0, #t1, ") || !strings.HasSuffix(got, ", #t3999") {
		t.Fatalf("a big key: got %q", got[max(0, len(got)-300):])
	}
	t.Logf("a big key: allocated %d bytes for a file of %d", alloc, len(data))
	if bound := uint64(400 * len(data)); alloc > bound {
		t.Errorf("a big key: allocated %d bytes for a file of %d, past %d", alloc, len(data), bound)
	}
	data = insideAndOut(2000, deepKeys(800))
	extracttest.WithinTime(t, 100*time.Millisecond, func() {
		if got := conditionOf(t, data); !strings.HasSuffix(got, ", #d798, #d799") {
			t.Errorf("deep keys: got %q", got[max(0, len(got)-300):])
		}
	}, nil)
}

// siblingsUnderDeepKeys is one line on which each of n texts stands in a
// map of a computed key of its own, all n maps inside d nested maps of
// one computed key each, and outside them: each spot holds its own set of
// chains, whose tags below the chain they share are the d maps' and its
// own.
func siblingsUnderDeepKeys(n, d int) string {
	var inner strings.Builder
	inner.WriteString("[")
	for i := range n {
		fmt.Fprintf(&inner, "{#x%d 0 a%d} ", i, i)
	}
	inner.WriteString("]")
	return insideAndOut(n, fmt.Sprintf(deepKeys(d), inner.String()))
}

// Working out the conditions is charged to the reading's spent, each tag
// walked or merged again, and a reading past core.MaxExpanded is
// refused with the limit's message, so a shape whose spots do not share
// their tags is refused rather than run out of memory: 2000 texts whose
// sets of chains differ, under 800 nested maps, would walk the 800 maps
// for each text. Within the limit it reads, the d maps' tags first.
// Planted breaks: spotTags charging nothing; tag charging nothing; over's
// > as >=, past which the limit's own reading is refused.
func TestTheConditionsHoldToTheLimit(t *testing.T) {
	got := conditionOf(t, siblingsUnderDeepKeys(2000, 800))
	if want := "error: deps.edn:1: working out which tags the values hold takes more than 1000000 steps, the limit; narrow the path"; got != want {
		t.Errorf("past the limit: got %q\nwant %q", got[:min(len(got), 300)], want)
	}
	got = conditionOf(t, siblingsUnderDeepKeys(200, 100))
	if !strings.HasPrefix(got, "#o, #d0, #d1, ") || !strings.HasSuffix(got, ", #x198, #x199") {
		t.Errorf("within the limit: got %q", got[max(0, len(got)-300):])
	}
	b := newBuilder()
	top := b.chain(nil, []string{"o"})
	deep := b.chain(b.chain(b.chain(top, []string{"p"}), []string{"q"}), []string{"r"})
	for _, c := range []struct {
		cs     []*tagChain
		shared *tagChain
		steps  int
	}{{[]*tagChain{deep, top}, top, 7}, {[]*tagChain{deep, b.chain(nil, []string{"x"})}, nil, 9}} {
		if shared, steps := sharedChain(c.cs); shared != c.shared || steps != c.steps {
			t.Errorf("sharedChain: got %v in %d steps, want %v in %d", shared, steps, c.shared, c.steps)
		}
	}
	if st := b.tagsBelow([]*tagChain{deep, top}); b.spent.Expanded != 7+6 || !slices.Equal(st.below, []string{"p", "q", "r"}) {
		t.Errorf("tagsBelow: %v, charged %d", st.below, b.spent.Expanded)
	}
	b.spent.Expanded = core.MaxExpanded
	if b.over() {
		t.Error("over at the limit itself")
	}
	m := &merge{b: b, seen: map[string]bool{"a": true}}
	if m.tag("a"); !b.over() {
		t.Error("a tag merged again charged nothing")
	}
}

// The values of all files hold to wire.MaxValues, and reach it. Planted
// break: add's > as >=.
func TestValuesHoldToMaxValues(t *testing.T) {
	r, b := newReading(spec{}, 1<<20), newBuilder()
	r.values = wire.MaxValues - 1
	v := check.Value{Text: "1", At: check.Location{File: "c.edn", Line: 2}}
	if err := r.add(v, b); err != nil || len(r.out) != 1 {
		t.Fatalf("at the bound: %v", err)
	}
	if err := r.add(v, b); err == nil || err.Error() != "c.edn:2: the files hold more than 100000 values, the limit; narrow the path" {
		t.Errorf("past the bound: %v", err)
	}
}

// Building the tree spends the forms, so a dense file never holds both
// whole: what stays live once the tree of a file of zeros is built, its
// root form still held, is the tree's 18 bytes or so for each byte of the
// file, where forms and tree together held 29. Planted break: node
// keeping each item it built.
func TestTheTreeSpendsTheForms(t *testing.T) {
	data := []byte("[" + strings.Repeat("0       ", (512<<10)/8-2) + "]")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f, err := parse(data, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	n, err := newBuilder().node(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	live := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	runtime.KeepAlive(f)
	runtime.KeepAlive(n)
	if bound := int64(24 * len(data)); live > bound {
		t.Errorf("%d bytes live for a file of %d, past %d", live, len(data), bound)
	}
}

// leading reads the first form of a step as clojure.edn's read-string
// does: past Java's white space and metadata, and nothing after the form.
// It gives nil where errata's reader refuses that form or there is none.
// Planted breaks: its bound of forms one fewer than the bytes plus one
// (a step of one byte then reads past a limit of 0 forms); atMeta reading
// no #^; javaSpace keeping U+2028 and U+000B; leading reading a form
// after a ^ with none, which reads past the end.
func TestLeadingReadsTheFirstForm(t *testing.T) {
	for _, c := range []struct {
		text string
		kind kind
	}{
		{"1", kindInt}, {"[1] x", kindVector}, {"^:m foo", kindSymbol}, {"#^:m foo x", kindSymbol},
		{"^{:x 1} ^:n foo", kindSymbol}, {"\u2028foo bar", kindSymbol}, {"\u000bnil", kindNil}, {"#_x true", kindBool},
	} {
		if f := leading(c.text); f == nil || f.kind != c.kind {
			t.Errorf("leading(%q) = %+v, want a form of kind %d", c.text, f, c.kind)
		}
	}
	for _, text := range []string{"", " ", ";c", "#_x", "^", "^ ", "^:m", "^:m ", "#_0x1 foo", "^0x1 foo", "0x1", "\u00a0foo"} {
		if f := leading(text); f != nil {
			t.Errorf("leading(%q) = %+v, want nil", text, f)
		}
	}
}
