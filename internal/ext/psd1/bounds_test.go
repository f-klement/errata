package psd1

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The read takes time in proportion to the file, whatever its shape: many
// pairs, one a line; a long list; many comments; a long string of
// escapes; many here-strings; many hashtables, each of one key outside
// ASCII, which errata reads only alone; and many arrays errata cannot vouch for, each nested in
// another, whose text is not copied at each level.
// Each shape's CPU time is held to a ratio, so that it holds on a loaded
// node: a quarter of the input is read too, and the whole may take at
// most eight times as long and a pause (extracttest.WithinTime). A linear
// read takes about four times, and a quadratic one sixteen. Planted
// breaks: a value's line counted from the file's start; a block
// comment's end searched for in a copy of the rest of the file, which took
// 10.5 s for 50,000 comments.
func TestTheReadIsLinearInTheFile(t *testing.T) {
	for _, c := range []struct {
		name, path string
		input      func(int) string
		size       int
	}{
		{"pairs, one a line", "k", func(n int) string { return "@{\nk = 1\n" + pairs(n) + "}" }, 20000},
		{"a long list", "k[*]", func(n int) string { return "@{ k = " + strings.Repeat("'a',", n) + "'z' }" }, 50000},
		{"many comments", "k", func(n int) string { return strings.Repeat("<# c #>\n# d\n", n) + "@{ k = 1 }" }, 50000},
		{"a long string of escapes", "k", func(n int) string { return "@{ k = \"" + strings.Repeat("`t`u{41}\"\"''", n) + "\" }" }, 50000},
		{"many here-strings", "k[*]", func(n int) string { return "@{ k = @(" + strings.Repeat("@'\nx\n'@\n", n) + ") }" }, 20000},
		{"many keys outside ASCII", "k", func(n int) string { return "@{\nk = 1\n" + outsideASCII(n) + "}" }, 20000},
		{"many arrays around a variable", "k[*]", func(n int) string { return "@{ k = @(" + strings.Repeat("@(@($a)),", n) + "1) }" }, 20000},
	} {
		t.Run(c.name, func(t *testing.T) {
			extracttest.WithinTime(t, 0, reading(t, c.path, c.input(c.size)), reading(t, c.path, c.input(c.size/4)))
		})
	}
}

// pairs is n pairs of distinct keys, one a line.
func pairs(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("p" + strconv.Itoa(i) + " = 'v'\n")
	}
	return b.String()
}

// outsideASCII is n pairs of distinct keys, one a line, each a hashtable
// whose one key holds a letter outside ASCII; errata declines such a key
// beside another, so each stands alone.
func outsideASCII(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("p" + strconv.Itoa(i) + " = @{ 'été' = 'v' }\n")
	}
	return b.String()
}

// reading is a read of path in data, which must give a value.
func reading(t *testing.T, path, data string) func() {
	t.Helper()
	s, err := parseSpec([]byte(`{"path": "` + path + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		vals, err := s.read(wire.File{Path: "f.psd1", Data: []byte(data)}, wire.MaxValues, 64<<20)
		if err != nil || len(vals) == 0 {
			t.Fatalf("got %v, %v, want a value", vals, err)
		}
	}
}

// A file that could hold more values than one for each 8 bytes of
// max_bytes is refused, and so is a value nested past maxDepth, each
// naming the bound; a read past the most values an extract reply holds
// is refused naming the limit. Planted breaks: count not counting a
// string; enter never refusing.
func TestTheBoundsAreRefusedByName(t *testing.T) {
	small := ext.Within(64)
	got := cells(small.Extract(t, `{"path": "k[*]"}`, wire.File{Path: "c.psd1", Data: []byte("@{ k = 'a','b','c','d','e','f','g','h','i' }")}))
	if want := "error: c.psd1:1: the file holds more than 8 values, one for each 8 bytes of max_bytes"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	deep := "@{ k = " + strings.Repeat("@(", maxDepth) + "1" + strings.Repeat(")", maxDepth) + " }"
	got = cellsOf(t, `{"path": "k"}`, deep)
	if want := "error: c.psd1:1: values nest more than 512 levels deep"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := cellsOf(t, `{"path": "k[0]"}`, "@{ k = "+strings.Repeat("@(", maxDepth-1)+"1"+strings.Repeat(")", maxDepth-1)+" }"); !strings.HasSuffix(got[0], "=1 [k[0]]") {
		t.Fatalf("a value %d levels deep: got %q, want it read", maxDepth, got)
	}
	many := "@{ k = " + strings.Repeat("1,", wire.MaxValues) + "1 }"
	got = cellsOf(t, `{"path": "k[*]"}`, many)
	if want := "error: c.psd1:1: the files hold more than 100000 values, the limit"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
