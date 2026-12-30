package po

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// shapes are files of n units each, the shapes that cost the reader most
// for their size: messages as short as a message is, comments it keeps,
// strings joined one after another, escapes, and a string's lines joined
// by a backslash before each LF, each pair a join to keep.
var shapes = map[string]func(n int) string{
	"messages": func(n int) string {
		return extracttest.RepeatLines(n, func(i int) string { return "msgid\"" + strconv.Itoa(i) + "\"msgstr\"\"" })
	},
	"comments": func(n int) string { return strings.Repeat("#.\n", n) + "msgid \"a\"\nmsgstr \"b\"\n" },
	"strings":  func(n int) string { return "msgid \"a\"\nmsgstr" + strings.Repeat(" \"x\"", n) + "\n" },
	"escapes":  func(n int) string { return "msgid \"a\"\nmsgstr \"" + strings.Repeat("\\x41\\n\\101", n) + "\"\n" },
	"joins":    func(n int) string { return "msgid \"a\"\nmsgstr \"" + strings.Repeat("x\\\n", n) + "\"\n" },
	"flags":    func(n int) string { return "#," + strings.Repeat("a,", n) + "\nmsgid \"a\"\nmsgstr \"b\"\n" },
}

// The read takes time linear in the file: a file of each shape takes at
// most a few times what a quarter of it takes, by CPU time. Planted break:
// strings joining its strings by + on a string, which took the quarter's
// time squared.
func TestTheReadIsLinear(t *testing.T) {
	slowOnly(t)
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			read := func(n int) func() {
				data := []byte(shape(n))
				return func() {
					if _, err := parse("de.po", data, 1<<40); err != nil {
						t.Fatal(err)
					}
				}
			}
			extracttest.WithinTime(t, 0, read(200000), read(50000))
		})
	}
}

// memoryBound is how many times max_bytes a read may allocate, at most, for
// a file at the most entries and comments max_bytes allows. Measured on
// 2026-12-23 with Go 1.27.2 on amd64, as bytes allocated in all, which is
// more than the read holds at once: messages 16.4 times max_bytes, comments
// 22.6, strings 4.3, escapes 2.9, joins 16.8 and flags 1.0.
const memoryBound = 32

// A read allocates at most memoryBound times max_bytes, for a file of each
// shape that holds the most units max_bytes allows (unitBytes), so a file
// can make the plugin hold no more than that. Planted break: hasFlag
// splitting its line into words, which took 54 times max_bytes for a line
// of flags.
func TestTheReadCostsBoundedMemory(t *testing.T) {
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			data := []byte(shape(100000))
			maxBytes := max(int64(len(data)), int64(units(data))*unitBytes)
			var err error
			got := extracttest.Allocated(func() { _, err = parse("de.po", data, maxBytes) })
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: %d bytes allocated, %.1f times max_bytes %d", name, got, float64(got)/float64(maxBytes), maxBytes)
			if got > memoryBound*uint64(maxBytes) {
				t.Errorf("%d bytes allocated, more than %d times max_bytes %d", got, memoryBound, maxBytes)
			}
		})
	}
}

// units are the entries and comments of data as vouch counts them.
func units(data []byte) int {
	return strings.Count(string(data), "msgid") + strings.Count(string(data), "#")
}
