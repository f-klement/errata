package core

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

func mustEach(t *testing.T, file string, maxBytes int64, before, after string, values ...string) Each {
	t.Helper()
	e := NewEach("regex", before, after, maxBytes)
	add(t, &e, values...)
	src, err := CheckSource("regex", file, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return e.In(src)
}

func add(t *testing.T, e *Each, values ...string) {
	t.Helper()
	for _, v := range values {
		if err := e.Add(func() (string, error) { return v, nil }); err != nil {
			t.Fatal(err)
		}
	}
}

// The values of every pattern come in the order their matches start, two at
// one place in the order of the values, each at its line, with CRLF read
// as LF, and a match in which group 1 took no part gives none. Each value
// stands in a group of its own, so the repeat after it repeats it whole.
// Planted breaks: the values of each pattern in turn, unsorted; a sort
// that is not stable; group 1 not checked for taking part; no group
// around the value.
func TestEachOrdersByWhereMatchesStart(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f": "b2\r\na1\nb3 ab\nc\nxyxy\n"})
	vs, err := mustEach(t, "f", 0, "(", ")", `a\d`, `b\d`, `a(?:b)?`, `a.`, `(?:x)?c`).Extract(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := extracttest.Texts(vs); got != "b2@1 a1@2 a@2 a1@2 b3@3 ab@3 ab@3 c@4" {
		t.Errorf("got %q", got)
	}
	vs, err = mustEach(t, "f", 0, "^(", "+)$", `xy`, `(x)?c`).Extract(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := extracttest.Texts(vs); got != "c@4 xyxy@5" {
		t.Errorf("got %q", got)
	}
	vs, err = mustEach(t, "f", 0, "", "", `(x)?c`).Extract(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 0 {
		t.Errorf("group 1 took no part, got %q", extracttest.Texts(vs))
	}
	if vs, _ = mustEach(t, "f", 0, "(", ")", `a`).Extract(t.Context(), root); vs[0].At.File != "f" {
		t.Errorf("value at %v, want f", vs[0].At)
	}
}

// A file that is not there, or past its limit, is refused as a search's.
func TestEachReadsAsASearch(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f": "aaaa"})
	_, err := mustEach(t, "missing", 0, "(", ")", `a`).Extract(t.Context(), root)
	extracttest.WantError(t, err, "missing")
	_, err = mustEach(t, "f", 2, "(", ")", `a`).Extract(t.Context(), root)
	extracttest.WantError(t, err, "over the limit")
}

// Two patterns can match the same text, so the values of all of them are
// held to the file's limit in bytes. Planted break: no sum of the bytes.
func TestEachHoldsValuesToMaxBytes(t *testing.T) {
	e := mustEach(t, "f", 10, "(", ")", `.+`, `.+`)
	if _, err := e.FromData([]byte("12345")); err != nil {
		t.Fatalf("two values of 5 bytes under a limit of 10: %v", err)
	}
	_, err := e.FromData([]byte("123456"))
	extracttest.WantError(t, err, "f: the values of every pattern hold more than 10 bytes in all, the extractor's max_bytes")
}

// The matches of every pattern together are held to MaxValues. Planted
// break: the count of each pattern's matches alone, which Search holds.
// The two searches find 200002 matches between them, and on loaded runner
// pods they ran out of the extractor's 10 s, which is not what this test is
// about. So the Each runs in a synctest bubble, under its own limit: the
// bubble's clock moves only while every goroutine in it waits, and a search
// never waits, so no load brings the deadline nearer.
func TestEachHoldsMatchesToMaxValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		half := MaxValues/2 + 1
		e := mustEach(t, "f", 0, "(", ")", `a`, `a`)
		_, err := e.FromData([]byte(strings.Repeat("a", half)))
		extracttest.WantError(t, err, "selects more than 100000 values")
		if vs, err := e.FromData([]byte(strings.Repeat("a", half-1))); err != nil || len(vs) != MaxValues {
			t.Fatalf("%d values, %v; want %d", len(vs), err, MaxValues)
		}
	})
}

// Every search shares one time limit, from when the Each was made: the
// first search past it is refused, though the limit would give a search of
// its own an hour. Planted break: each search with a limit of its own from
// when it starts.
func TestEachSharesOneTimeLimit(t *testing.T) {
	e := newEach("regex", "(", ")", time.Hour)
	add(t, &e, `a`, `b`)
	e = e.In(sourceOf("f"))
	if _, err := e.FromData([]byte("ab")); err != nil {
		t.Fatalf("within the limit: %v", err)
	}
	e.deadline = time.Now().Add(-time.Second)
	_, err := e.FromData([]byte("ab"))
	extracttest.WantError(t, err, "f: matching took more than 1h0m0s, "+eachLimit+", and stopped after 0 matches")
}

// A pattern that does not compile is refused with its value's place in the
// list, when its search is due.
func TestEachNamesThePattern(t *testing.T) {
	_, err := mustEach(t, "f", 0, "(", ")", `a`, `b(`).FromData([]byte("a"))
	var bad *PatternError
	if !errors.As(err, &bad) || bad.Index != 1 {
		t.Fatalf("err %v, want a *PatternError at 1", err)
	}
	extracttest.WantError(t, err, "regex: pattern \"((?:b())\": error parsing regexp: missing closing )")
	if !errors.Is(err, bad.Err) {
		t.Errorf("the refusal does not unwrap to %v", bad.Err)
	}
}

// FromShared is FromData: an Each spends no budget of a set.
func TestEachFromShared(t *testing.T) {
	spent := Spent{}
	vs, err := mustEach(t, "f", 0, "(", ")", `a`).FromShared([]byte("a"), &spent)
	if err != nil || extracttest.Texts(vs) != "a@1" || spent != (Spent{}) {
		t.Fatalf("got %v, %v, spent %+v", vs, err, spent)
	}
}

// Preparing the values counts against the time limit: Add refuses a value
// once the limit has passed, without preparing it, and returns a value's
// own refusal as it is. Every value is held to the one deadline the Each was
// made with, so a value prepared within an hour of its own start is still
// refused once that deadline is gone. Planted breaks: no look at the clock in
// Add; Add timing each value against a limit of its own from now, which let
// 20000 values take 23 s against a limit of 10 s.
func TestEachAddSharesTheTimeLimit(t *testing.T) {
	e := newEach("regex", "(", ")", -time.Second)
	called := false
	err := e.Add(func() (string, error) { called = true; return "a", nil })
	extracttest.WantError(t, err, "regex: preparing a pattern for each value took more than -1s, "+eachLimit+", and stopped after 0 values")
	if called {
		t.Error("Add prepared a value past the limit")
	}
	e = newEach("regex", "(", ")", time.Hour)
	if err := e.Add(func() (string, error) { return "a", nil }); err != nil {
		t.Fatalf("within the limit: %v", err)
	}
	e.deadline = time.Now().Add(-time.Second)
	err = e.Add(func() (string, error) { return "b", nil })
	extracttest.WantError(t, err, "regex: preparing a pattern for each value took more than 1h0m0s, "+eachLimit+", and stopped after 1 values")
	e = newEach("regex", "(", ")", time.Hour)
	refused := errors.New("the value is no RE2 pattern")
	if err := e.Add(func() (string, error) { return "", refused }); !errors.Is(err, refused) || len(e.values) != 0 {
		t.Fatalf("Add: %v, values %q; want the value's refusal and no value", err, e.values)
	}
}

// An each extractor keeps only the matches that have its context, the
// lines counted once CRLF is read as LF. Planted break: the context not
// asked.
func TestEachKeepsTheMatchesWithItsContext(t *testing.T) {
	a, err := CompileContext("regex", Context{Before: 1, With: `^a$`})
	if err != nil {
		t.Fatal(err)
	}
	vs, err := mustEach(t, "f", 0, "(", ")", `x\d`).Around(a).FromData([]byte("a\r\nx1\nb\nx2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := extracttest.Texts(vs); got != "x1@2" {
		t.Errorf("got %q", got)
	}
}

// The search of an each extractor's context shares the limit of its
// values' searches, and a context that runs past it is refused with the
// each extractor's words. The value's pattern has a literal prefix, so its
// own search is a byte scan; the line of 'a's ends in the c the context
// needs, so the context's search reads the whole line at about 60
// microseconds a rune, a minute unstopped. Planted break: the context's
// refusal dropped, which returned k1.
func TestEachRefusesAContextPastItsLimit(t *testing.T) {
	a, err := CompileContext("regex", Context{After: 1, With: `[ab]{0,1000}c`})
	if err != nil {
		t.Fatal(err)
	}
	e := newEach("regex", "(", ")", 100*time.Millisecond)
	add(t, &e, "k1")
	data := "k1\n" + strings.Repeat("a", 1<<20) + "c\n"
	_, err = e.In(Source{File: "f", Limit: DefaultMaxBytes}).Around(a).FromData([]byte(data))
	extracttest.WantError(t, err, "f: matching took more than 100ms, "+eachLimit+", and stopped in the search of the context's with pattern")
}

// compiles reports whether a call of the patterns of e for value compiled
// one: what it allocated is at least a tenth of what a compile of the
// pattern allocates, the least of three, since the runtime can allocate
// beside the test on a loaded node.
func compiles(e Each, value string) (bool, error) {
	var err error
	fresh := ^uint64(0)
	for range 3 {
		fresh = min(fresh, extracttest.Allocated(func() { _, _ = compileOnce(e.kind, EachPattern(e.before, value, e.after)) }))
	}
	n := extracttest.Allocated(func() { _, err = e.compiled.of(e.kind, value, EachPattern(e.before, value, e.after)) })
	return n >= fresh/10, err
}

// compilesAgain is compiles for a value e has searched for: a call that
// keeps nothing compiles in each of three tries, so it reports a compile
// only when all three did, which a loaded node's noise does not fake.
func compilesAgain(e Each, value string) (bool, error) {
	again, err := compiles(e, value)
	for i := 0; again && i < 2; i++ {
		again, err = compiles(e, value)
	}
	return again, err
}

// An Each compiles a value's pattern at its first search and keeps it for
// the files of a set that In gives it, a refusal too, which is the same
// refusal each time. Planted break: of not keeping what it compiled.
func TestEachCompilesAPatternOnce(t *testing.T) {
	e := newEach("regex", `^\s*image:\s*(`, `)\b`, time.Hour)
	for _, v := range []string{`app\.one`, `b(`} {
		first, err := compiles(e.In(sourceOf("f")), v)
		if !first {
			t.Errorf("%s: the first search compiled no pattern", v)
		}
		again, errAgain := compilesAgain(e.In(sourceOf("g")), v)
		if again {
			t.Errorf("%s: the search of the second file compiled the pattern again", v)
		}
		if (err == nil) != (errAgain == nil) || err != nil && err.Error() != errAgain.Error() {
			t.Errorf("%s: refused with %v, then with %v", v, err, errAgain)
		}
	}
	_, err := compiles(e, `b(`)
	extracttest.WantError(t, err, "regex: pattern \"^\\\\s*image:\\\\s*((?:b())\\\\b\": error parsing regexp")
}

// The patterns an Each keeps belong to it: another Each, as the next call
// of the extractor makes, compiles its own. Planted break: one memo shared
// by every Each.
func TestEachKeepsItsOwnPatterns(t *testing.T) {
	a, b := newEach("regex", "(", ")", time.Hour), newEach("regex", "(", ")", time.Hour)
	if first, _ := compiles(a, "x"); !first {
		t.Fatal("the first search compiled no pattern")
	}
	if first, _ := compiles(b, "x"); !first {
		t.Error("an Each of its own found the pattern another compiled")
	}
}

// An Each keeps patterns of memoWeight in all, so 100000 values of a set
// never hold their patterns compiled at once: past the bound a pattern is
// compiled for each search and dropped, and so is every pattern after it,
// though it would fit. Planted breaks: no bound; a pattern past the bound
// leaving the memo open.
func TestEachKeepsPatternsWithinABound(t *testing.T) {
	e := newEach("regex", "(", ")", time.Hour)
	// The pattern has a literal prefix and looks back at nothing, so its
	// search keeps two programs: it fits at half the bound in weight.
	fits := strings.Repeat("a", memoWeight/2-weight(EachPattern("(", "a", ")"))+1)
	for range 2 {
		if _, err := compiles(e, fits); err != nil {
			t.Fatal(err)
		}
	}
	if e.compiled.held != memoWeight {
		t.Fatalf("held a weight of %d, want the %d of the one that fits", e.compiled.held, memoWeight)
	}
	for i := range 2 {
		if again, _ := compiles(e, "b"); !again {
			t.Errorf("search %d of a pattern past the bound found it kept", i+1)
		}
	}
	if e.compiled.held != memoWeight || len(e.compiled.byValue) != 1 {
		t.Errorf("past the bound held a weight of %d, %d patterns", e.compiled.held, len(e.compiled.byValue))
	}
	e = newEach("regex", "(", ")", time.Hour)
	if _, err := compiles(e, fits+"a"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if again, _ := compiles(e, "b"); !again {
			t.Errorf("search %d of a pattern after one past the bound found it kept", i+1)
		}
	}
}

// A pattern weighs what it compiles to, not its text: .{1000} is 7 bytes
// and 1000 instructions, and 64 KiB of such patterns kept held 888 MB. The
// memo keeps at most memoWeight/1000 of them. Planted break: weighing a
// pattern by the bytes of its text.
func TestEachWeighsAPatternByItsProgram(t *testing.T) {
	e := newEach("regex", "(", ")", time.Hour)
	for i := range 100 {
		v := ".{1000}b" + strconv.Itoa(i)
		if _, err := e.compiled.of(e.kind, v, EachPattern(e.before, v, e.after)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(e.compiled.byValue); n == 0 || n > memoWeight/1000 {
		t.Errorf("kept %d patterns of 1000 instructions each, want 1 to %d", n, memoWeight/1000)
	}
}

// A pattern weighs its program once for each program its search keeps
// once every search has built them: \b after a literal prefix keeps four,
// ^ two, a literal prefix two and neither one. The memo of small values
// with \b held 42 MB when each was counted once. Planted break: every
// search counted as one program.
func TestEachWeighsAPatternByThePrograms(t *testing.T) {
	for _, c := range []struct {
		value string
		n     int
	}{{`b0\b`, 4}, {`^b0`, 2}, {`b0`, 2}, {`.b0`, 1}, {`b(`, 1}} {
		e := newEach("regex", "(", ")", time.Hour)
		p := EachPattern(e.before, c.value, e.after)
		_, _ = e.compiled.of(e.kind, c.value, p) // b( is refused; only the weight counts
		if want := c.n * weight(p); e.compiled.held != want {
			t.Errorf("%s: held %d, want %d programs of %d", c.value, e.compiled.held, c.n, weight(p))
		}
	}
}

// A unit counts for each range of a class, which an instruction holds as
// it is: \pL is one instruction holding some 650 ranges. Planted break:
// a class counted as its one instruction.
func TestEachWeighsAClassByItsRanges(t *testing.T) {
	if w := weight(EachPattern("(", `\pL`, ")")); w <= 600 {
		t.Errorf(`\pL weighs %d, want above 600`, w)
	}
}
