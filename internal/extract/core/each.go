package core

import (
	"cmp"
	"context"
	"fmt"
	"regexp/syntax"
	"slices"
	"time"

	"github.com/f-klement/errata/internal/check"
)

// Each is one search for each of several values over one file, as the regex
// extractor makes for a pattern that references another extractor's values:
// the pattern for a value is EachPattern of it. It returns group 1 of every
// match of every pattern, in the order the matches start in the file, and
// two that start at one place in the order of the values. Every search
// shares one time limit, the one a search of the file has, so the cost of
// the values times the file stays under it however many values there are.
//
// A value's pattern is compiled at its first search and kept for the
// searches of the other files of a set, up to memoWeight of compiled
// patterns; a pattern past that is compiled for each search and dropped
// after it, since 100000 patterns compiled at once held 351 MB.
type Each struct {
	Source
	kind, before, after string
	// values are the values, each already in RE2 syntax.
	values []string
	// deadline is when the time of every search runs out: the limit from
	// when NewEach was called.
	deadline time.Time
	// TimeLimit is the limit the deadline was set from, for a message.
	TimeLimit time.Duration
	// around is the context a match must have to be kept, nil for none.
	around *Around
	// compiled is the patterns compiled so far, which In's copies share.
	// An Each belongs to one extractor call, and its files are read one
	// after another, so no lock guards it.
	compiled *patterns
}

// Around is e keeping only the matches with the context a gives, nil for
// every match. The lines that have it are found once for each file, not
// once for each value.
func (e Each) Around(a *Around) Each {
	e.around = a
	return e
}

// eachLimit is what a refusal on time calls the limit of an Each.
const eachLimit = "the limit of the extractor's searches for every value, together"

// EachPattern is the pattern of one value: value, already in RE2 syntax,
// between before and after, in a group of its own, so a repeat after it
// repeats the whole value and an alternation in it stays inside.
func EachPattern(before, value, after string) string {
	return before + "(?:" + value + ")" + after
}

// PatternError is the refusal of the pattern of one value: Index is the
// value's place in the list, so the caller can name where it was found.
type PatternError struct {
	Index int
	Err   error
}

func (e *PatternError) Error() string { return e.Err.Error() }
func (e *PatternError) Unwrap() error { return e.Err }

// NewEach is the search of an extractor of kind, which reads at most
// maxBytes, between before and after, with no value yet, which Add puts
// in, and no file, which In gives it. Its time limit, the regex time of
// maxBytes, runs from now, so preparing the values counts against it as
// their searches do. A pattern that does not compile is refused when its
// search is due, with a *PatternError.
func NewEach(kind, before, after string, maxBytes int64) Each {
	return newEach(kind, before, after, regexTime(MaxBytes(maxBytes)))
}

// newEach is NewEach with the time limit given, which a test shortens.
func newEach(kind, before, after string, limit time.Duration) Each {
	return Each{kind: kind, before: before, after: after,
		deadline: time.Now().Add(limit), TimeLimit: limit,
		compiled: &patterns{byValue: map[string]compiledPattern{}}}
}

// memoWeight is the most an Each keeps compiled, in the units weight
// counts, each program a kept search holds counted (programs). The text of
// a pattern does not bound what its compile holds: counted repetition
// grows the program with the count, and .{1000} is 7 bytes and 1000
// instructions, so 64 KiB of such patterns held 888 MB. At this weight,
// with every search's programs built over a file that holds its value, the
// patterns kept held 0.8 to 11.5 MB, small values the most at about 3 KB a
// pattern and 176 B a unit, against the 55 MB one compile of a value can
// hold. Counting one program a search, small values with \b held 42 MB.
const memoWeight = 1 << 16

// patterns is the patterns of an Each compiled so far, by value, and the
// weight of those patterns. Once a pattern does not fit, full is set and
// no pattern after it is weighed or kept.
type patterns struct {
	byValue map[string]compiledPattern
	held    int
	full    bool
}

// compiledPattern is the search compileOnce made of a pattern, or its
// refusal.
type compiledPattern struct {
	search Search
	err    error
}

// of is the search of pattern, the pattern of value: compiled by compileOnce
// at the first call, and kept while the patterns kept weigh memoWeight at
// most, a pattern weighing its program once for each program its search
// holds. A refusal is kept as a search is, and is the same refusal at each
// call.
func (p *patterns) of(kind, value, pattern string) (Search, error) {
	if c, ok := p.byValue[value]; ok {
		return c.search, c.err
	}
	s, err := compileOnce(kind, pattern)
	if p.full {
		return s, err
	}
	if w := p.held + weight(pattern)*programs(s); w <= memoWeight {
		p.held = w
		p.byValue[value] = compiledPattern{s, err}
	} else {
		p.full = true
	}
	return s, err
}

// weight is the size of pattern compiled: an instruction of its program for
// each unit, and a unit more for each rune of a class, which an instruction
// holds as it is ([\p{L}] holds 1300). The program is of the simplified
// parse, which writes x{n} out as n copies of x, as regexp does. A pattern
// that does not parse weighs 1, since its refusal holds only its message.
func weight(pattern string) int {
	re, err := syntax.Parse("(?m)"+pattern, syntax.Perl)
	if err != nil {
		return 1
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return 1
	}
	n := 0
	for _, in := range prog.Inst {
		n += 1 + len(in.Rune)/2
	}
	return n
}

// programs is the count of programs s holds once its searches have built
// them all, each about weight of its pattern: re; after, when the pattern
// looks back; and the anchored forms, which a pattern with a literal
// prefix builds at its first try, at and, when it looks back, after
// again. A refusal holds none and counts 1.
func programs(s Search) int {
	n := 1
	if s.after != nil {
		n = 2
	}
	if s.prefix != nil {
		n *= 2
	}
	return n
}

// Add puts in the value that value gives, in RE2 syntax, once it has
// checked that the time limit has not passed: a value can cost a compile
// to check, and a file can give 100000 of them. A refusal of value is
// returned as it is.
func (e *Each) Add(value func() (string, error)) error {
	if time.Now().After(e.deadline) {
		return fmt.Errorf("%s: preparing a pattern for each value took more than %s, %s, and stopped after %d values",
			e.kind, e.TimeLimit, eachLimit, len(e.values))
	}
	v, err := value()
	if err != nil {
		return err
	}
	e.values = append(e.values, v)
	return nil
}

// In is e reading the file src names, which core has checked, at most
// src.Limit bytes of it, with the deadline e has: a file set gives each of
// its files the same Each, so they share the limit.
func (e Each) In(src Source) Each {
	e.Source = src
	return e
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e Each) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract returns the values of every pattern in the file under root.
func (e Each) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return ExtractOne(ctx, root, e.Source, e)
}

// FromShared is FromData: the searches share their time through the
// deadline, and spend no other budget of a set.
func (e Each) FromShared(data []byte, _ *Spent) ([]check.Value, error) {
	return e.FromData(data)
}

// FromData searches data with the pattern of each value, each as
// Search.FromData does, with every line end read as LF. The matches of all of them
// are held to MaxValues, and the bytes of their values to the file's
// limit, since two values can match the same text; both count the matches
// before the context drops any.
func (e Each) FromData(data []byte) ([]check.Value, error) {
	data = LineFeeds(data)
	all, err := e.matchAll(data)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b Match) int { return cmp.Compare(a[0], b[0]) })
	if e.around != nil {
		if all, err = e.around.keep(data, all, e.deadline, e.File, e.TimeLimit, eachLimit); err != nil {
			return nil, err
		}
	}
	return e.valuesOf(data, all), nil
}

// matchAll is the matches of every value's pattern in data, in the order
// of the values, held to MaxValues and the file's limit.
func (e Each) matchAll(data []byte) ([]Match, error) {
	var all []Match
	var held int64
	for i, v := range e.values {
		matches, err := e.matchValue(data, i, v)
		if err != nil {
			return nil, err
		}
		if all, held, err = e.addMatches(all, held, matches); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// matchValue is the matches in data of the pattern of v, the value at i.
func (e Each) matchValue(data []byte, i int, v string) ([]Match, error) {
	s, err := e.compiled.of(e.kind, v, EachPattern(e.before, v, e.after))
	if err != nil {
		return nil, &PatternError{Index: i, Err: err}
	}
	s.Source, s.TimeLimit, s.shared, s.whose = e.Source, e.TimeLimit, e.deadline, eachLimit
	return s.Matches(data)
}

// addMatches adds to all, whose values hold held bytes, each of matches
// whose group took part, and refuses more than MaxValues matches or more
// bytes than the file's limit.
func (e Each) addMatches(all []Match, held int64, matches []Match) ([]Match, int64, error) {
	for _, m := range matches {
		if m[2] < 0 {
			continue
		}
		if all = append(all, m); len(all) > MaxValues {
			return nil, 0, TooManyValues(e.File)
		}
		if held += int64(m[3] - m[2]); held > e.Limit {
			return nil, 0, fmt.Errorf("%s: the values of every pattern hold more than %d bytes in all, the extractor's max_bytes; narrow the pattern or set max_bytes: higher",
				e.File, e.Limit)
		}
	}
	return all, held, nil
}

// valuesOf is the value of each match in data, its group's text at the line
// where the match starts.
func (e Each) valuesOf(data []byte, all []Match) []check.Value {
	l := NewLineCursor(data)
	out := make([]check.Value, 0, len(all))
	for _, m := range all {
		out = append(out, check.Value{
			Text: string(data[m[2]:m[3]]),
			At:   check.Location{File: e.File, Line: l.At(m[0])},
		})
	}
	return out
}
