package core

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// lineEnds are the line ends a search reads as LF, written apart from
// lineend so the oracle does not move with the code under test.
var lineEnds = regexp.MustCompile("\r\n|\r")

// The regex extractor finds exactly the matches FindAllSubmatchIndex finds,
// though it runs each search itself through a clocked reader, but for the
// empty match at the end of a text that ends with a newline, which is on no
// line. Every value it returns is text of the file, with CRLF read as LF, at
// a line inside it, a final newline ending the last line.
func FuzzRegex(f *testing.F) {
	f.Add(`^FROM (\S+)`, dockerfile)
	f.Add(`(x*)$`, "a\n\nb\n")
	f.Add(`^v=(.*)$`, "v=1\r\nv=2\r\n")
	f.Add(`\b(\w)`, "ab cd\xffé e")
	f.Add(`(?-m)^(a)|(b)`, "aab\nab")
	f.Add(`(\Aa|b)`, "abab")
	f.Add(`()`, "é\xff\n")
	f.Add(`(a)\Q)(`, "a)(a)(")
	// Patterns with a literal prefix, which find looks for before it
	// searches: occurrences that overlap, one at the very end, a group that
	// matches empty, flags and anchors that leave no prefix or one anchored
	// at the start of the file, a \b after the prefix, and occurrences far
	// enough apart that find tries the anchored pattern at each.
	f.Add(`aa([ab])`, "aaaab\naab aa")
	f.Add(`v=(\d*)`, "v=\nv=1v=")
	f.Add(`(?i)ab(c)`, "ABC abc aBc")
	f.Add(`a(?i)b(c)`, "aBC Abc abC")
	f.Add(`(?-m)^ab(c)`, "abc\nabc")
	f.Add(`(?-m)\Aab(c)`, "xabc abc")
	f.Add(`^ab(c)`, "xabc\nabc")
	f.Add(`ab\b(c)?`, "abc ab abab")
	f.Add(`ab\B(\w)`, "abc ab é abé")
	f.Add(`é(.)`, "\xc3\xc3\xa9x é\xff")
	f.Add(`x(\d)`, "x "+strings.Repeat(" ", 70)+"x5"+strings.Repeat(" ", 70)+"x")
	f.Add(`(?-m)\Ax(\d)`, "x "+strings.Repeat(" ", 70)+"x5")
	f.Add(`foo\b(\w*)`, "foobar"+strings.Repeat(" ", 70)+"foo bar"+strings.Repeat("\n", 70)+"foo")
	// A try that reads to where find cut it off, at maxTry bytes, would
	// match before the cut: $ matches at the end of the text it reads.
	f.Add(`x(a*)$`, "x"+strings.Repeat("a", 5000)+"b")
	// The deepest nesting errata takes without and with \b, which find
	// anchors without nesting it deeper, and a group at the top that
	// anchoring would nest too deeply, so find skips to the prefix but
	// makes no tries.
	f.Add("x"+strings.Repeat("(?:a", 499)+strings.Repeat(")*", 499)+"(y)", "xaay xy x")
	f.Add("x"+strings.Repeat("(?:a", 498)+strings.Repeat(")*", 498)+`\b(y)`, "xaay xy x")
	f.Add(tooDeepToAnchor, "q xaaa y xy x")
	// Before the first match, a pattern that looks back searches on from
	// the start of the line of a place too near the last try, or from the
	// start of the text when it holds \A.
	f.Add(`x\b(\d)`, "x x\nx x5 x1\nx")
	f.Add(`ab\B(\w*)`, "ab ab\nabab abc\nab")
	f.Add(`x(?:\A|y)(\d)`, "xy x xy1\nxy2")
	f.Add(`(?-m)\Ax(\d)`, "x x x\nx1")
	f.Add(`^(.*)$`, "a\rb\r\nc\r") // a lone CR ends a line as a CRLF and a LF do
	f.Fuzz(func(t *testing.T, pattern, data string) {
		r, err := CompileSearchAt("regex", sourceOf("f"), pattern)
		if err != nil {
			return
		}
		lf := lineEnds.ReplaceAllString(data, "\n")
		got, err := r.Matches([]byte(lf))
		want := r.re.FindAllSubmatchIndex([]byte(lf), MaxValues+1)
		if n := len(want); n > 0 && want[n-1][0] == len(lf) && strings.HasSuffix(lf, "\n") {
			want = want[:n-1]
		}
		if err != nil {
			if len(want) <= MaxValues || !strings.Contains(err.Error(), "values, the limit") {
				t.Fatalf("error %v with %d matches", err, len(want))
			}
			return
		}
		if len(got) != len(want) {
			t.Fatalf("matches %v, FindAll %v", got, want)
		}
		for i, m := range want {
			if got[i] != Match(m[:4]) {
				t.Fatalf("match %d is %v, FindAll's %v", i, got[i], m[:4])
			}
		}
		values, err := r.FromData([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		// The lines of the file, counted here rather than by fileLines, so
		// the oracle does not move with the code under test: one for each
		// newline, and one for the text after the last unless it ends one.
		count := strings.Count(lf, "\n")
		if lf == "" || !strings.HasSuffix(lf, "\n") {
			count++
		}
		for _, v := range values {
			if v.At.Line < 1 || v.At.Line > count || !strings.Contains(lf, v.Text) {
				t.Fatalf("value %q at line %d of %d", v.Text, v.At.Line, count)
			}
		}
	})
}

// sourceOf is file as CheckSource gives it with no max_bytes. It panics on
// a refusal, since its callers pass a file of their own.
func sourceOf(file string) Source {
	src, err := CheckSource("regex", file, 0)
	if err != nil {
		panic(err)
	}
	return src
}

// tooDeepToAnchor nests as deeply as RE2 allows inside a group, which
// anchoring would nest one level deeper. It does not look back, so no
// after refuses it first.
var tooDeepToAnchor = "(x" + strings.Repeat("(?:a", 499) + strings.Repeat(")*", 499) + ")"

// A pattern too deep to anchor is searched with its prefix and no tries,
// and finds what FindAll finds. The planted break, anchors without their
// programs, panics.
func TestRegexTooDeepToAnchorSearchesWithoutTries(t *testing.T) {
	e, err := CompileSearchAt("regex", sourceOf("f"), tooDeepToAnchor)
	if err != nil || e.prefix == nil || e.anchored() != nil {
		t.Fatalf("prefix %q, anchors %v, error %v; want the prefix x, no anchors, no error", e.prefix, e.anchored(), err)
	}
	data := []byte("q xaaa y xy x")
	got, err := e.Matches(data)
	want := e.re.FindAllSubmatchIndex(data, -1)
	if err != nil || len(got) != len(want) || len(got) == 0 || got[0] != Match(want[0][:4]) {
		t.Errorf("matches %v, %v; FindAll %v", got, err, want)
	}
}

// The tries read no part of the file that a search of every place would
// not, but for the maxTry bytes a search after them may read again, or a
// few bytes where none is cut off. Counted in bytes read, so a mutant of
// the gap or the cut that reads more fails without a clock: a try at every
// a reads 44 times the file, one never cut off twice, and a try that reads
// to the end taken as cut off reads the a twice. The fourth is a search
// whose tries are cut off on every line, each read twice when the spare
// bytes are a find's and not a Matches', and a longer cut each time when a
// cut adds to them. The fifth looks back, so before its first match the
// search after the tries reads them again from the start, all of them if
// find did not count them. Tries that fail where they start read only the
// bytes they look at, 3 of each 128 for an x every 128 bytes: after the
// first match, or for a pattern that does not look back, counting them
// against the spare bytes would read all, and before it so would counting
// them from the start of the text rather than of the line, or adding to
// them. The next searches on unanchored once, where the x are dense, and
// tries again after: charging that search for more than it reads again
// would read the rest. The last reads its tries again before its first
// match and cuts a try after it: the two take from one maxTry, and not
// charging the first would read 7 KiB again. The tests take Matches' own
// clock, so its spare bytes are the ones tested. It took 6.3 s under -race
// with coverage on the build node, so it runs in make slow.
func TestRegexTriesReadTheFileAboutOnce(t *testing.T) {
	slowOnly(t)
	n := 1 << 16
	sparse := func(n int) string { return strings.Repeat("x"+strings.Repeat(" ", 127), n) }
	for _, c := range []struct {
		pattern, data string
		extra         int
	}{
		{`a(a{0,40}b)`, strings.Repeat("a", n) + "ab", 64},
		{`a(a*c)`, strings.Repeat("a", n) + "bac", maxTry},
		{`x(a*)b`, strings.Repeat(" ", 100) + "x" + strings.Repeat("a", 3000) + "b", 8},
		{`x(b)(?:[ab]*[ab]{0,8}z)?`, strings.Repeat("x"+strings.Repeat("b", 20000)+"\n", 20), maxTry + 64},
		{`x\B(a*b)`, strings.Repeat("x"+strings.Repeat("a", 1000)+strings.Repeat(" ", 70), 20) + "x x", maxTry + 64},
		{`x(\d)`, sparse(8192), 4<<13 - 1<<20},
		{`x\b(\d)`, strings.Repeat(sparse(2)+"\n", 4096), 4<<13 - 1<<20 - 4096},
		{`x(\d)`, sparse(512) + "x x5" + sparse(8192), 1<<16 - 8704<<7 - 4},
		{`x\B(a*b)`, strings.Repeat("x"+strings.Repeat("a", 1000)+strings.Repeat(" ", 70), 3) + "x xab\nx" + strings.Repeat("a", 20000) + "\n", maxTry + 64},
	} {
		e, err := CompileSearchAt("regex", sourceOf("f"), c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		clock := newClock(time.Minute)
		got, err := e.matches([]byte(c.data), clock)
		want := e.re.FindAllSubmatchIndex([]byte(c.data), -1)
		if err != nil || len(got) != len(want) {
			t.Errorf("%s: %d matches, %v; FindAll %d", c.pattern, len(got), err, len(want))
		}
		if clock.read > len(c.data)+c.extra || c.extra >= 0 && clock.read < len(c.data)-128 {
			t.Errorf("%s: read %d bytes of %d, want at most %d more and, unless fewer, all but 128", c.pattern, clock.read, len(c.data), c.extra)
		}
	}
}

// Before its first match a pattern that looks back is searched with re, as
// a search of every place does, not with after, which costs about twice as
// much: from the start of the text, or of the line of the place too near
// the last try. The last search of each reads from there to the end.
func TestRegexFirstSearchAfterTriesStartsAtTheLine(t *testing.T) {
	gap := strings.Repeat(" ", 64)
	for _, c := range []struct {
		pattern, data string
		from          int
	}{
		{`x\b(\d)`, strings.Repeat("x"+gap+" ", 100), 0},
		{`x\b(\d)`, strings.Repeat("x"+gap+"\n", 100), 66},
		{`x\b(\d)`, strings.Repeat("x\n"+gap[1:], 100), 2},
		{`(?-m)\Ax(\d)`, strings.Repeat("x"+gap+"\n", 100), 0},
	} {
		e, err := CompileSearchAt("regex", sourceOf("f"), c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		clock := newClock(time.Minute)
		if got, err := e.matches([]byte(c.data), clock); len(got) != 0 || err != nil {
			t.Fatalf("%s: %v, %v", c.pattern, got, err)
		}
		if from := len(c.data) - len(clock.data); from != c.from {
			t.Errorf("%s: the last search read from %d, want %d", c.pattern, from, c.from)
		}
	}
}

// A pattern every match of which starts at the start of the text matches at
// most once, so its search stops after the first: \A() over 1 MiB reads a
// few runes, where the search after its match read the rest of the text to
// find nothing. A pattern with \A in one branch only keeps searching and
// finds its matches past 0. The planted break is the stop removed from each.
func TestRegexAnchoredStopsAfterItsFirstSearch(t *testing.T) {
	data := []byte(strings.Repeat("a", 1<<20))
	for _, pattern := range []string{`\A()`, `(?-m)(\A)`, `\A([\s\S])`, `\Ab()`, `\b\A()`, `(?:\Ab|\b\Aa)()`, `(?:\A){1,2}()`, `(?:\A)+()`} {
		e, err := CompileSearchAt("regex", sourceOf("f"), pattern)
		if err != nil {
			t.Fatal(err)
		}
		clock := newClock(time.Minute)
		got, err := e.matches(data, clock)
		if err != nil || len(got) > 1 || clock.read > 16 {
			t.Errorf("%s: %v, %v; read %d bytes of %d, want at most 16", pattern, got, err, clock.read, len(data))
		}
	}
	e, err := CompileSearchAt("regex", sourceOf("f"), `(?:\A|^---)()`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Matches([]byte("a\n---\nb\n---\n"))
	if want := []Match{{0, 0, 0, 0}, {2, 5, 5, 5}, {8, 11, 11, 11}}; err != nil || len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("(?:\\A|^---)(): %v, %v, want %v", got, err, want)
	}
}

// The stop changes no match: each anchored pattern gives the matches
// FindAll gives, on texts with a match and without one, and the patterns
// that can match past 0, an unanchored branch or ^ with the m flag, keep
// every match. MatchesIn searches each text from its own start, so each
// text gives its own match. The planted breaks: the stop taken for every
// pattern that holds \A, and an alternation taken as anchored by one
// anchored branch.
func TestRegexAnchoredGivesTodaysMatches(t *testing.T) {
	texts := []string{"", "\n", "x", "x\nx\n", "xx\nxx\nx", "a runner\nRunner\n", "---\nname: x\n---\nbody\n", "ab\ncd"}
	for _, c := range []struct {
		pattern string
		matches int // the matches over all of texts
	}{
		{`\A()`, 8}, {`\A([\s\S])`, 7}, {`(?-m)(\A)`, 8}, {`(?s)\A(.*)\z`, 8}, {`(?is)\A.*?(runner)`, 1},
		{`(?-m)\A---\n((?:[^\n]*\n)*?)---(?:\n|\z)`, 1}, {`(?:\A|^x)(x)`, 4}, {`^(x)`, 6}, {`v?(?:\A|w)(x)`, 3}, {`(?:\Aa|\b\Ab|(?-m)^x)()`, 5}, {`(?:\A){0,2}(x)`, 9}, {`(?:\A)?(x)`, 9},
	} {
		e, err := CompileSearchAt("regex", sourceOf("f"), c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, text := range texts {
			got, err := e.Matches([]byte(text))
			want := e.re.FindAllSubmatchIndex([]byte(text), -1)
			if err != nil || len(got) != len(want) {
				t.Errorf("%s over %q: %v, %v; FindAll %v", c.pattern, text, got, err, want)
				continue
			}
			for i, m := range got {
				if m != Match(want[i][:4]) {
					t.Errorf("%s over %q: match %d is %v, FindAll %v", c.pattern, text, i, m, want[i][:4])
				}
			}
			n += len(got)
		}
		if n != c.matches {
			t.Errorf("%s: %d matches, want %d", c.pattern, n, c.matches)
		}
	}
	e, err := CompileSearchAt("regex", sourceOf("f"), `\A([\s\S])`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.MatchesIn([][]byte{[]byte("ab"), nil, []byte("c")})
	if err != nil || len(got) != 3 || len(got[0]) != 1 || got[1] != nil || len(got[2]) != 1 || got[2][0] != (Match{0, 1, 0, 1}) {
		t.Errorf("MatchesIn: %v, %v", got, err)
	}
}

// A pattern compiles its anchored form on its first try, so one whose
// prefix never occurs costs no third program: CompileSearchAt compiles the
// pattern twice, once as written to check it and once with the m flag, and
// the planted break, the anchors compiled with them, three times.
func TestRegexAnchorsCompileOnTheFirstTry(t *testing.T) {
	pattern := "x(" + strings.Repeat("a{100}", 300) + ")"
	alone := extracttest.Allocated(func() { regexp.MustCompile("(?m)" + pattern) })
	var e Search
	var err error
	n := extracttest.Allocated(func() { e, err = CompileSearchAt("regex", sourceOf("f"), pattern) })
	if err != nil || n > alone*5/2 {
		t.Errorf("CompileSearchAt allocated %d bytes, %d for the pattern alone; error %v", n, alone, err)
	}
	if got, err := e.Matches([]byte(strings.Repeat("a", 1000))); len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	if n := extracttest.Allocated(func() { _, _ = e.Matches([]byte("x" + strings.Repeat("a", 30000))) }); n < alone/2 {
		t.Errorf("the first try allocated %d bytes, under half the %d of the pattern", n, alone)
	}
}

const dockerfile = `FROM golang:1.27 AS build
RUN make
FROM alpine:3.22
# FROM scratch
LABEL version="0.2.0"
`

// The regex search counts lines with a cursor that only moves forward, so a
// file of newlines costs no memory for each one: the planted break is the
// index of every newline, 8 bytes each. It allocates nothing of the file's
// size, since the file has no CRLF to copy away.
// TestJSONLinesCostNoMemoryForEachNewline is the same for JSON.
func TestRegexLinesCostNoMemoryForEachNewline(t *testing.T) {
	data := []byte("1" + strings.Repeat("\n", 1<<18) + "x")
	e, err := CompileSearchAt("regex", sourceOf("f"), "(x)")
	if err != nil {
		t.Fatal(err)
	}
	var got []check.Value
	n := extracttest.Allocated(func() { got, err = e.FromData(data) })
	if err != nil || extracttest.Texts(got) != "x@262145" {
		t.Errorf("regex: %s, %v", extracttest.Texts(got), err)
	}
	if bound := uint64(len(data)); n > bound {
		t.Errorf("%d bytes allocated for a file of %d, over %d", n, len(data), bound)
	}
}

// MatchesIn holds the texts of one file to one cap on values and one time
// limit, and finds in each what Matches finds in it alone. The planted
// breaks: the count of values started again for each text, which reads the
// 2 x 60000 values, and a clock for each text, under which 400 texts that
// each match well within the limit read in all for far longer than it; and
// exactly MaxValues matches read (CONDITIONALS_BOUNDARY on the cap).
func TestMatchesInSharesTheCapAndTheClock(t *testing.T) {
	e, err := CompileSearchAt("regex", Source{File: "f", Limit: DefaultMaxBytes}, `(a)`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.MatchesIn([][]byte{[]byte("xa\na"), nil, []byte("a")})
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]Match{{{1, 2, 1, 2}, {3, 4, 3, 4}}, nil, {{0, 1, 0, 1}}}; len(got) != 3 || len(got[0]) != 2 || got[0][1] != want[0][1] || got[1] != nil || got[2][0] != want[2][0] {
		t.Errorf("matches %v, want %v", got, want)
	}
	many := []byte(strings.Repeat("a", 60_000))
	_, err = e.MatchesIn([][]byte{many, many})
	extracttest.WantError(t, err, "f: the extractor selects more than 100000 values, the limit")
	// Exactly the cap across two texts is read (a mutation of the count's
	// bound one early lived, judged for #32).
	rest := []byte(strings.Repeat("a", MaxValues-60_000))
	if _, err := e.MatchesIn([][]byte{many, rest}); err != nil {
		t.Errorf("exactly %d values: %v", MaxValues, err)
	}
	// Exactly MaxValues over the pieces read, and one more is refused: the
	// mutant that reads > as >= refuses the first.
	half := []byte(strings.Repeat("a", MaxValues/2))
	if got, err := e.MatchesIn([][]byte{half, half}); err != nil || len(got[0])+len(got[1]) != MaxValues {
		t.Errorf("MaxValues matches: %d, %v", len(got), err)
	}
	_, err = e.MatchesIn([][]byte{half, half, []byte("a")})
	extracttest.WantError(t, err, "f: the extractor selects more than 100000 values, the limit")

	slow, err := CompileSearchAt("regex", Source{File: "f", Limit: DefaultMaxBytes}, `(a)(?:.*x)?`)
	if err != nil {
		t.Fatal(err)
	}
	slow.TimeLimit = 50 * time.Millisecond
	text := []byte(strings.Repeat("a ", 250))
	texts := make([][]byte, 400)
	for i := range texts {
		texts[i] = text
	}
	_, err = slow.MatchesIn(texts)
	extracttest.WantError(t, err, "f: matching took more than 50ms, the limit")
}

// anchorAtoms are what anchoredPattern builds patterns of: \A, three times
// over so that many patterns hold it, the other anchors and empty-width
// ops, letters, classes, . with and without (?s), and the empty pattern.
// anchorRepeats are its repeats, the ones that may match nothing among them.
var (
	anchorAtoms   = []string{`\A`, `\A`, `\A`, `^`, `(?-m)^`, `$`, `(?-m)$`, `\z`, `\b`, `\B`, `a`, `x`, `.`, `(?s:.)`, `\n`, `[ab]`, ``, `(?:)`}
	anchorRepeats = []string{"*", "+", "?", "{0,2}", "{1,2}", "+?", "??"}
)

// anchoredPattern is a random pattern of depth at most d over anchorAtoms.
func anchoredPattern(r *rand.Rand, d int) string {
	if d == 0 || r.IntN(3) == 0 {
		return anchorAtoms[r.IntN(len(anchorAtoms))]
	}
	switch r.IntN(6) {
	case 0:
		return "(?:" + anchoredPattern(r, d-1) + "|" + anchoredPattern(r, d-1) + ")"
	case 1:
		return "(?:" + anchoredPattern(r, d-1) + ")" + anchorRepeats[r.IntN(len(anchorRepeats))]
	case 2:
		return "(" + anchoredPattern(r, d-1) + ")"
	default:
		return anchoredPattern(r, d-1) + anchoredPattern(r, d-1)
	}
}

// The stop changes no match on any pattern: over 2000 random patterns
// built around \A, each with its group around it, before it or after it,
// Matches gives what FindAll gives on short texts, less the empty match at
// the end of a text that ends with a newline, and MatchesIn over the texts
// gives each text's own matches. A tenth at least of the patterns stop
// after their first search, so the property is not held on patterns that
// never stop. The planted breaks: a repeat of at most one (?) taken as
// anchored, the empty pattern taken as anchored, and once never set.
func TestRegexAnchoredMatchesFindAllOnRandomPatterns(t *testing.T) {
	r := rand.New(rand.NewPCG(325, 1))
	texts := [][]byte{nil, []byte("\n"), []byte("a"), []byte("x"), []byte("ab"), []byte("\na"), []byte("a\n"), []byte("x\nx\n"), []byte("ba\nab"), []byte("ax")}
	const patterns = 2000
	once := 0
	for range patterns {
		p := anchoredPattern(r, 4)
		p = [...]string{"(" + p + ")", p + "()", "()" + p}[r.IntN(3)]
		e, err := CompileSearchAt("regex", sourceOf("f"), p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if e.once {
			once++
		}
		var each [][]Match
		for _, text := range texts {
			got, err := e.Matches(text)
			want := findAll(e.re, text)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s over %q: %v, %v; FindAll %v", p, text, got, err, want)
			}
			each = append(each, got)
		}
		in, err := e.MatchesIn(texts)
		if err != nil || !slices.EqualFunc(in, each, slices.Equal) {
			t.Fatalf("%s: MatchesIn %v, %v; each text alone %v", p, in, err, each)
		}
	}
	if once < patterns/10 {
		t.Errorf("%d of %d patterns stop after their first search, want a tenth at least", once, patterns)
	}
}

// findAll is FindAll's matches of re in text, less the empty match at the
// end of a text that ends with a newline, which is on no line.
func findAll(re *regexp.Regexp, text []byte) []Match {
	var out []Match
	for _, m := range re.FindAllSubmatchIndex(text, -1) {
		if m[0] < len(text) || m[1] > m[0] || len(text) == 0 || text[len(text)-1] != '\n' {
			out = append(out, Match(m[:4]))
		}
	}
	return out
}
