package proto

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A file may make max_bytes/16 tokens and comments, and is refused past
// that before emicklei/proto parses it, naming the line of the first token
// past the limit (owner, 2026-11-20). `package a; // x` counts 4.
// Planted breaks: count taken with >=; comment not counted; the limit
// max_bytes itself.
func TestAFileTooDenseForMaxBytesIsAnError(t *testing.T) {
	f := accepttest.File("f.proto", "package a; // x\n")
	same(t, extractBounded(t, "package", 4*bytesPerToken, f), "f.proto:1=a key package")
	same(t, extractBounded(t, "package", 4*bytesPerToken-1, f),
		"error: f.proto:1: the file makes more than 3 tokens and comments, the limit, one for every 16 bytes of max_bytes; raise max_bytes to read a file this dense")
}

// A file may nest 1000 brackets, and is refused past that, naming the
// line of the bracket past the limit, since emicklei/proto calls itself
// once for each. Planted breaks: pair taken with >=; pair never checking.
func TestAFileNestedPastTheLimitIsAnError(t *testing.T) {
	deep := func(n int) string {
		return "package a;\noption (x) = " + strings.Repeat("{a", n-1) + "{" + strings.Repeat("}", n) + ";\n"
	}
	same(t, extractPath(t, "package", accepttest.File("f.proto", deep(maxDepth))), "f.proto:1=a key package")
	same(t, extractPath(t, "package", accepttest.File("f.proto", deep(maxDepth+1))), "error: f.proto:2: nested more than 1000 brackets deep, the limit")
}

// What emicklei/proto spends joining the file's names and strings may be
// max_bytes << 4, and the file is refused past that before it is parsed,
// naming the line where the cost passes the limit: a run of strings or of
// a dotted name costs its parts times its bytes, a string in single
// quotes its bytes squared, and each key of an aggregate its depth times
// the bytes of the keys above it, and a file that costs the limit itself
// reads. Planted breaks: bounded comparing with
// >= ; run counting the parts alone; run not counting single quotes;
// brace never opening a key.
func TestWhatJoiningCostsIsBounded(t *testing.T) {
	const maxBytes = 1024
	limit := int64(maxBytes) << joinShift
	refused := "error: f.proto:2: the names, strings and option values up to here cost more than " + strconv.FormatInt(limit, 10) +
		" to join, 16 for every byte of max_bytes, counting each run's parts times its bytes; raise max_bytes to read it"
	cost := func(src string) int64 {
		s := newSrc("f.proto", []byte(src))
		toks, err := lex(s, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		c := &coster{src: s, toks: toks}
		for i := 0; i < len(toks); {
			i, _ = c.add(i)
		}
		return c.cost
	}
	for name, src := range map[string]string{
		"strings":   "package a;\noption b = " + strings.Repeat(`"aaaaaaa"`, 43) + ";\n",
		"name":      "package a;\noption (" + strings.Repeat(strings.Repeat("a", 20)+".", 20) + "a) = 1;\n",
		"single":    "package a;\noption b = '" + strings.Repeat("a", 126) + "';\n",
		"aggregate": "package a;\noption (b) = " + strings.Repeat("{"+strings.Repeat("a", 20), 13) + "{" + strings.Repeat("}", 14) + ";\n",
	} {
		c := cost(src)
		if c <= limit {
			t.Errorf("%s: costs %d, not past the limit %d", name, c, limit)
			continue
		}
		same(t, extractBounded(t, "package", maxBytes, accepttest.File("f.proto", src)), refused)
		same(t, extractBounded(t, "package", maxBytes*2, accepttest.File("f.proto", src)), "f.proto:1=a key package")
	}
	// A file that costs the limit itself reads, and one byte of max_bytes
	// less refuses it: the last string's length moves the cost by 43, so
	// one of 16 lengths costs a multiple of 16.
	for k := range 16 {
		src := "package a;\noption b = " + strings.Repeat(`"aaaaaaa"`, 42) + `"` + strings.Repeat("a", k) + "\";\n"
		if c := cost(src); c%16 == 0 {
			same(t, extractBounded(t, "package", c>>joinShift, accepttest.File("f.proto", src)), "f.proto:1=a key package")
			got := shown(extractBounded(t, "package", c>>joinShift-1, accepttest.File("f.proto", src)))
			if len(got) != 1 || !strings.HasPrefix(got[0], "error: f.proto:2: the names, strings and option values up to here cost more than") {
				t.Errorf("a file that costs one past the limit: got %q", got)
			}
			break
		}
		if k == 15 {
			t.Fatal("no length of the last string costs a multiple of 16")
		}
	}
	if got := cost(`option b = "ab" "c";`); got != 6+1+2*8 {
		t.Errorf("a run of two strings: costs %d", got)
	}
	if got := cost(`option b = 'abc';`); got != 6+1+5*5+5 {
		t.Errorf("a string in single quotes: costs %d", got)
	}
	if got := cost(`option (b) = { ab: { c: 1 } };`); got != 4*10+1*(0+2+sortWeight)+2+2*(2+1+sortWeight)+1 {
		t.Errorf("an aggregate: costs %d", got)
	}
}
