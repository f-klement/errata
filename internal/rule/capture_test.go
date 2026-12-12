package rule

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// regex.extract gives what the first match's group 1 captures, or the whole
// match when the pattern has no group, and regex.extractAll every match's,
// each empty capture left out: a Traefik match's hosts, a key of a YAML
// flow mapping, a field of Markdown front matter. Planted breaks: group 0
// taken where the pattern has a group; the empty captures kept.
func TestCaptureValues(t *testing.T) {
	const route = "Host(`larder.example.com`) || Host(`www.larder.example.com`)"
	for _, c := range []struct {
		expr  string
		value string
	}{
		{"regex.extract(v[0], r'Host\\(`([^`]+)`\\)') == 'larder.example.com'", route},
		{"regex.extractAll(v[0], r'Host\\(`([^`]+)`\\)') == ['larder.example.com', 'www.larder.example.com']", route},
		{"regex.extract(v[0], r'www\\.[a-z.]+') == 'www.larder.example.com'", route},
		{"regex.extractAll(v[0], r'[a-z]+\\.example') == ['larder.example', 'larder.example']", route},
		{"regex.extract(v[0], r'image: *([^,}]+)') == 'nginx:1.27'", "{name: web, image: nginx:1.27, port: 80}"},
		{"regex.extract(v[0], r'(?m)^title: (.+)$') == 'Larder'", "---\nlayout: post\ntitle: Larder\n---\n"},
		// A capture that is empty at one match is left out of the list.
		{"regex.extractAll(v[0], r'=(\\w*)') == ['a', 'c']", "x=a y= z=c"},
		{"regex.extractAll(v[0], 'b*') == ['b', 'bb']", "abcbb"},
	} {
		if ok, err := eval(t, c.expr, c.value); err != nil || !ok {
			t.Errorf("%s over %q: %v, %v", c.expr, c.value, ok, err)
		}
	}
}

// A capture that finds nothing makes the rule unknown, naming the pattern
// and the string: no match, a group that took no part in the match, an
// empty capture, and an extractAll whose every capture is empty. So does
// one that || would absorb. None reads as ” or [], which != 'x' and all()
// would pass. Planted breaks: extract returning ” for no match; extractAll
// returning [] for none.
func TestCaptureFindingNothingIsUnknown(t *testing.T) {
	for _, c := range []struct {
		expr, value string
	}{
		{"regex.extract(v[0], 'host=(\\\\w+)') != 'x'", "port=80"},
		{"regex.extract(v[0], '(a)?b') != 'x'", "b"},
		{"regex.extract(v[0], 'x(a*)') != 'a'", "xy"},
		{"regex.extract(v[0], 'a*') != 'a'", "bbb"},
		{"regex.extractAll(v[0], 'host=(\\\\w+)').all(h, h == 'x')", "port=80"},
		{"regex.extractAll(v[0], '=(\\\\w*)').all(h, h == 'x')", "a= b="},
		{"regex.extract(v[0], 'host=(\\\\w+)') == 'x' || true", "port=80"},
	} {
		_, err := eval(t, c.expr, c.value)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("in %q: the pattern captures no text there", c.value)) {
			t.Errorf("%s over %q: %v, want the capture of nothing", c.expr, c.value, err)
		}
	}
}

// A capture's pattern is a string literal, compiled at load: a pattern
// read from a value or bound by cel.bind, one RE2 does not compile, one of
// two groups and one past RE2's bounds do not load, each with the place of
// the pattern in the expression. Planted break: the literal check removed,
// which loaded the first two.
func TestCaptureRefusesAPatternAtLoad(t *testing.T) {
	for _, c := range []struct {
		expr, want string
	}{
		{"regex.extract(v[0], v[1]) != ''", "assert: regex.extract takes its pattern as a string literal, which errata compiles once, at load; write the pattern in the expression, at line 1 column 22"},
		{"cel.bind(p, 'a(b)', regex.extractAll(v[0], p)) != []", "assert: regex.extractAll takes its pattern as a string literal, which errata compiles once, at load; write the pattern in the expression, at line 1 column 44"},
		{"regex.extract(v[0], 'a' + 'b') != ''", "assert: regex.extract takes its pattern as a string literal"},
		{"regex.extract(v[0], '(a') != ''", "assert: regex.extract: the pattern \"(a\": RE2 does not compile it: error parsing regexp: missing closing ): `(a`, at line 1 column 21"},
		{"regex.extractAll(v[0], '(a)=(b)') != []", "assert: regex.extractAll: the pattern \"(a)=(b)\": it holds 2 capture groups; a capture gives group 1"},
		{"regex.extract(v[0], 'a{1000}b{1000}c{1000}d{1000}e{1000}') != ''", "its RE2 program would have about 5000 instructions; errata matches at most 4096"},
	} {
		_, err := compileNamed(c.expr, []string{"v"}, nil)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.expr, err, c.want)
		}
	}
}

// Each capture runs through the pattern compiled at load, never its
// binding, which compiles nothing. Planted break: captureOptimizations
// left out of the program, which ran the binding and its error.
func TestCaptureRunsThePatternCompiledAtLoad(t *testing.T) {
	if ok, err := eval(t, "v.all(x, regex.extract(x, '(\\\\d+)') == x)", "1", "22", "333"); err != nil || !ok {
		t.Errorf("three values through one pattern: %v, %v", ok, err)
	}
}

// regexp's FindAll gives each match of a pattern, and a search's matches
// run through captureEvery are the same, as texts: from the start, after a
// match, after an empty match, with ^, $, \b and (?m) at the place a search
// resumes. The fixed cases are those a stand in for the character before
// the place decides, which a random pattern seldom reaches. Planted breaks:
// the stand in always a space, which found \b between x and b; a newline
// read as a space, which lost (?m)^ after it; an empty match stepped over
// by a byte, which searched ^|. from inside é and captured its second byte.
func TestPropertyCaptureEveryIsFindAll(t *testing.T) {
	for pattern, s := range map[string]string{`x|\bb`: "xb", `x|\Bb`: "x b", `(\n|(?m)^b)`: "\nb", `(?m)(x|^b)`: "xb", `x|$`: "x", `^|.`: "é"} {
		p, err := compileCapture(pattern)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, m := range p.re.FindAllStringSubmatchIndex(s, -1) {
			if text, ok := captured(p, s, m); ok {
				want = append(want, text)
			}
		}
		if got, _ := captureEvery(p, s); !slices.Equal(got, want) {
			t.Errorf("captureEvery(%q, %q) = %q, FindAll gives %q", pattern, s, got, want)
		}
	}
	pieces := []string{"a", "b", "a*", "b?", "\\b", "^", "$", "(?m)^", "(?m)$", ".", "x|", "(?:ab)+", "\\n", "[ab]+"}
	rapid.Check(t, func(t *rapid.T) {
		parts := rapid.SliceOfN(rapid.SampledFrom(pieces), 1, 4).Draw(t, "parts")
		pattern := strings.Join(parts, "")
		if rapid.Bool().Draw(t, "group") {
			pattern = "(" + pattern + ")"
		}
		s := rapid.StringOf(rapid.SampledFrom([]rune("ab \nxé"))).Draw(t, "s")
		p, err := compileCapture(pattern)
		if err != nil {
			t.Skip(err)
		}
		var want []string
		for _, m := range p.re.FindAllStringSubmatchIndex(s, -1) {
			if text, ok := captured(p, s, m); ok {
				want = append(want, text)
			}
		}
		got, work := captureEvery(p, s)
		if work > captureBudget || !slices.Equal(got, want) {
			t.Fatalf("captureEvery(%q, %q) = %q after %d work, FindAll gives %q", pattern, s, got, work, want)
		}
	})
}

// extract and extractAll count toward the cost limit: a comprehension of
// captures over long values stops at the limit, and over short ones holds.
// extractAll costs what it read, so a pattern that reads the rest of the
// string for each of its matches costs far more than its bytes. Planted
// breaks: captureCosts left out of the cost options; extractAll priced by
// its bytes, which read 2000 a's for under 300.
func TestCapturesCountTowardTheCostLimit(t *testing.T) {
	long := slices.Repeat([]string{strings.Repeat("a", 2000)}, 10)
	for _, c := range []struct {
		expr  string
		limit uint64
	}{
		{"v.all(x, regex.extract(x, '(a+)') != '')", 3000},
		{"v.all(x, size(regex.extractAll(x, 'a')) > 0)", 25000},
		{"size(regex.extractAll(v[0], 'a*c|a')) > 0", 100_000},
	} {
		a, err := compile(c.expr, []string{"v"}, limits{cost: c.limit, timeout: time.Minute, grace: stopGrace})
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("the evaluation exceeded the cost limit of %d", c.limit)
		if _, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": long}, nil, nil)); err == nil || err.Error() != want {
			t.Errorf("%s over ten values of 2000 bytes: %v, want %q", c.expr, err, want)
		}
		if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": {"a", "aa"}}, nil, nil)); err != nil || !ok {
			t.Errorf("%s over two short values: %v, %v", c.expr, ok, err)
		}
	}
}

// One search stops once it has read its limit, rather than reading the
// rest of the string before captureEvery checks its work, so a single long
// search cannot run far past the budget. Planted break: the reader's limit
// off.
func TestCaptureSearchStopsAtItsLimit(t *testing.T) {
	p, err := compileCapture("a*b")
	if err != nil {
		t.Fatal(err)
	}
	if m, read := p.search(strings.Repeat("a", 1000), 0, 10); m != nil || read != 11 {
		t.Errorf("a*b over 1000 a's with a limit of 10: %v after %d read, want no match after 11", m, read)
	}
}

// A capture whose work CostLimit does not pay for is refused, naming its
// price: extract before it matches, and extractAll once its count passes
// captureBudget, which a pattern that reads the rest of the string at each
// of its matches reaches far sooner than its length. Planted breaks: the
// price check removed from captureFirstOf, which matched and gave the
// capture; the budget check removed from captureEvery, which read on.
func TestCapturesStopAtTheBudget(t *testing.T) {
	p, err := compileCapture("(a+)")
	if err != nil {
		t.Fatal(err)
	}
	n := int(CostLimit*captureDivisor/p.insts) + 1
	if _, err := captureFirstOf(p, strings.Repeat("a", n)); err == nil || err.Error() != fmt.Sprintf("the call would cost %d", capturePrice(n, p)) {
		t.Errorf("extract over %d bytes with %d instructions: %v", n, p.insts, err)
	}
	if _, err := captureFirstOf(p, strings.Repeat("a", n-int(p.insts))); err != nil {
		t.Errorf("extract at the limit: %v", err)
	}
	slow, err := compileCapture("a*c|a")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Repeat("a", 20000)
	out, work := captureEvery(slow, s)
	if work <= captureBudget || len(out) == len(s) {
		t.Errorf("a*c|a over %d a's: %d matches for %d work, want it stopped past %d", len(s), len(out), work, captureBudget)
	}
	if _, err := captureEveryOf(slow, s); err == nil || !strings.HasPrefix(err.Error(), "the call would cost ") {
		t.Errorf("extractAll of a*c|a over %d a's: %v", len(s), err)
	}
}

// At CostLimit the slowest captures end within EvalTimeout, by the CPU
// time of the fastest of three tries of the whole evaluation, which stops
// on the cost limit: extract of a pattern of about maxRegexInsts
// instructions over the longest string its price admits, and extractAll,
// which its tracker runs a second time, of a pattern that rereads the
// string at each match.
func TestCapturesAtTheCostLimitEndInTime(t *testing.T) {
	slowOnly(t)
	heavy, err := compileCapture(`((?:\pL*){680}b)`)
	if err != nil {
		t.Fatal(err)
	}
	n := int(CostLimit*captureDivisor/heavy.insts) - 2
	for _, c := range []struct {
		expr, value string
	}{
		{"regex.extract(v[0], r'((?:\\pL*){680}b)') != ''", strings.Repeat("é", n/2)},
		{"size(regex.extractAll(v[0], 'a*c|a')) > 0", strings.Repeat("a", 100_000)},
	} {
		a, err := compile(c.expr, []string{"v"}, limits{cost: CostLimit, timeout: time.Minute, grace: stopGrace})
		if err != nil {
			t.Fatal(err)
		}
		extracttest.WithinTime(t, EvalTimeout, func() {
			_, err = a.Eval(context.Background(), asExtracted(map[string][]string{"v": {c.value}}, nil, nil))
		}, nil)
		if err == nil || !strings.Contains(err.Error(), "cost limit") && !strings.Contains(err.Error(), "captures no text") {
			t.Errorf("%s over %d bytes: %v", c.expr, len(c.value), err)
		}
	}
}
