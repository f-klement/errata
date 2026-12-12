package rule

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"slices"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/functions"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"
)

// regex.extract(s, re) and regex.extractAll(s, re) pull text out of s with
// the RE2 regex re: with a capture group, what group 1 captured, and
// without one, the whole match. extract gives the first and extractAll
// every match, as a list. The names are cel-go's regex extension's, which
// gives extract as an optional. errata loads no optional type, so a capture
// that finds nothing is an error, and the rule unknown, never an empty
// string or an empty list that a comparison or an all() would pass: no
// match, a group that took no part in the match, and an empty capture,
// which cel-go also reads as none. extractAll leaves out each empty
// capture, as cel-go's does, and is an error when none is left.
//
// re must be a string literal. errata compiles it once, at load
// (capturePatternsOf), each step bounded as a Renovate regex's is
// (boundedRE2), and refuses a pattern that is not a literal, does not
// compile, or holds more than one capture group, with the place in the
// expression.
//
// A capture's work is the characters RE2 reads times the instructions of
// the program it runs, which bounds the steps of its matcher. extract
// reads s once, at most, so it costs 1 and its bytes and one more times
// the instructions, over captureDivisor, and a call that would cost more
// than CostLimit is refused before it matches. extractAll searches s again
// after each match, and one search can read to the end of s before it
// settles on a short match: `a*c|a` over a string of a's reads all of the
// rest for each a, so 20000 of them took 10 s in regexp's FindAll. Its
// work is counted as it reads (captureEvery), it stops once that is more
// than CostLimit pays for, and it costs 1, its work over captureDivisor,
// and one for each string it returns.

// The capture functions and their overload ids.
const (
	captureFirst         = "regex.extract"
	captureEveryName     = "regex.extractAll"
	captureFirstOverload = "errata_regex_extract_string_string"
	captureEveryOverload = "errata_regex_extractAll_string_string"
)

// captureDivisor scales a capture's work into its cost, as
// renovateRegexDivisor does a match's. A capture tracks its group, and
// extractAll reads through an io.RuneReader, which only RE2's slowest
// matcher takes, so it is a tenth of that divisor:
// TestCapturesAtTheCostLimitEndInTime holds the slowest pattern at the
// limit to EvalTimeout.
const captureDivisor = 16

// captureBudget is the most work a capture may do: what CostLimit pays for.
const captureBudget = CostLimit * captureDivisor

// capturePattern is a capture's pattern compiled at load. after is the
// pattern that searches s from a place past its start (search), and insts
// the instructions of the larger of the two programs, for the cost.
type capturePattern struct {
	re, after *regexp.Regexp
	insts     uint64
}

// capturePatterns are a rule's capture patterns, by their text.
type capturePatterns map[string]*capturePattern

// captureHelpers declares the capture functions. Their bindings run only
// for a call whose pattern was not compiled at load, which
// capturePatternsOf refuses: the program runs each call through the
// pattern compiled for it (captureOptimizations).
func captureHelpers() []cel.EnvOption {
	unplanned := func(name string) func(ref.Val, ref.Val) ref.Val {
		return func(ref.Val, ref.Val) ref.Val {
			return types.NewErr("%s: the pattern was not compiled at load; this is errata's error", name)
		}
	}
	return []cel.EnvOption{
		cel.Function(captureFirst, cel.Overload(captureFirstOverload, []*cel.Type{cel.StringType, cel.StringType}, cel.StringType,
			cel.BinaryBinding(unplanned(captureFirst)))),
		cel.Function(captureEveryName, cel.Overload(captureEveryOverload, []*cel.Type{cel.StringType, cel.StringType}, cel.ListType(cel.StringType),
			cel.BinaryBinding(unplanned(captureEveryName)))),
	}
}

// capturePatternsOf compiles the pattern of each capture call in the
// checked ast of expr, and refuses one that is not a string literal, does
// not compile, or holds more than one capture group, with its place.
func capturePatternsOf(expr string, ast *cel.Ast) (capturePatterns, error) {
	a := ast.NativeRep()
	patterns := capturePatterns{}
	var errs []error
	for _, e := range celast.MatchDescendants(celast.NavigateAST(a), captureCall(a)) {
		call := e.AsCall()
		pattern := call.Args()[1]
		at := a.SourceInfo().GetStartLocation(pattern.ID())
		text, ok := literalString(pattern)
		if !ok {
			errs = append(errs, located(expr, at, call.FunctionName()+" takes its pattern as a string literal, which errata compiles once, at load; write the pattern in the expression"))
			continue
		}
		if _, done := patterns[text]; done {
			continue
		}
		p, err := compileCapture(text)
		if err != nil {
			errs = append(errs, located(expr, at, fmt.Sprintf("%s: the pattern %q: %v", call.FunctionName(), text, err)))
			continue
		}
		patterns[text] = p
	}
	return patterns, errors.Join(errs...)
}

// captureCall matches a call the checker resolved to a capture function.
func captureCall(a *celast.AST) celast.ExprMatcher {
	return func(e celast.NavigableExpr) bool {
		return e.Kind() == celast.CallKind && slices.ContainsFunc(a.GetOverloadIDs(e.ID()), func(id string) bool {
			return id == captureFirstOverload || id == captureEveryOverload
		})
	}
}

// compileCapture compiles a capture's pattern, each step bounded before
// it runs (boundedRE2), and the pattern that searches after a place.
func compileCapture(pattern string) (*capturePattern, error) {
	re, prog, _, err := boundedRE2(pattern, false, func(err error) error {
		return fmt.Errorf("RE2 does not compile it: %w", err)
	})
	if err != nil {
		return nil, err
	}
	if n := re.NumSubexp(); n > 1 {
		return nil, fmt.Errorf("it holds %d capture groups; a capture gives group 1, so the pattern holds one at most, and (?:...) groups without capturing", n)
	}
	after, afterInsts, err := afterPattern(pattern)
	if err != nil {
		return nil, err
	}
	return &capturePattern{re: re, after: after, insts: uint64(max(len(prog.Inst), afterInsts))}, nil
}

// afterPattern is ^(?s:.)(?s:.)*?(pattern), which search runs past the
// start of a string, and the instructions of its program. pattern
// compiled within boundedRE2's bounds, and this program is a few
// instructions longer.
func afterPattern(pattern string) (*regexp.Regexp, int, error) {
	expr := `^(?s:.)(?s:.)*?(` + pattern + `)`
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, 0, err
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return nil, 0, err
	}
	re, err := regexp.Compile(expr)
	return re, len(prog.Inst), err
}

// capturePrice is what extract over n bytes with p costs.
func capturePrice(n int, p *capturePattern) uint64 {
	return workPrice(uint64(n+1) * p.insts) //nolint:gosec // a length, never below 0
}

// workPrice is the cost of a capture's work: 1, and the work over
// captureDivisor, rounded up.
func workPrice(work uint64) uint64 {
	return 1 + work/captureDivisor + min(work%captureDivisor, 1)
}

// captureOptimizations run each capture call through the pattern
// patterns hold for it, compiled at load.
func captureOptimizations(patterns capturePatterns) []*interpreter.RegexOptimization {
	return []*interpreter.RegexOptimization{
		{Function: captureFirst, OverloadID: captureFirstOverload, RegexIndex: 1, Factory: captureFactory(patterns, captureFirstOf)},
		{Function: captureEveryName, OverloadID: captureEveryOverload, RegexIndex: 1, Factory: captureFactory(patterns, captureEveryOf)},
	}
}

// captureFactory plans each capture call to run plannedCapture with the
// call's pattern, compiled at load.
func captureFactory(patterns capturePatterns, capture func(p *capturePattern, s string) (ref.Val, error)) func(interpreter.InterpretableCall, string) (interpreter.InterpretableCall, error) {
	return func(call interpreter.InterpretableCall, pattern string) (interpreter.InterpretableCall, error) {
		p, ok := patterns[pattern]
		if !ok {
			return nil, fmt.Errorf("%s: the pattern %q was not compiled at load; this is errata's error", call.Function(), pattern)
		}
		return interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), call.Args(), plannedCapture(call.Function(), pattern, p, capture)), nil
	}
}

// plannedCapture is the capture function name over the pattern p, compiled
// from pattern: capture of the call's string, and its error, which names
// the pattern and the string.
func plannedCapture(name, pattern string, p *capturePattern, capture func(p *capturePattern, s string) (ref.Val, error)) functions.FunctionOp {
	return func(args ...ref.Val) ref.Val {
		s, ok := args[0].(types.String)
		if !ok {
			return types.MaybeNoSuchOverloadErr(args[0])
		}
		v, err := capture(p, string(s))
		var over errOverLimit
		switch {
		case errors.As(err, &over):
			return overLimit(name, over.price)
		case err != nil:
			return types.NewErr("%s: %q in %q: %v", name, pattern, clip(string(s)), err)
		}
		return v
	}
}

// errOverLimit is a capture whose price is more than CostLimit, which it
// refused before it matched or once its work went past it.
type errOverLimit struct{ price uint64 }

func (e errOverLimit) Error() string { return fmt.Sprintf("the call would cost %d", e.price) }

// errNoCapture is a capture that found nothing: no match, a group that
// took no part in one, or an empty capture.
var errNoCapture = errors.New("the pattern captures no text there")

// captured is the text the match m of p in s captures, and false for none.
func captured(p *capturePattern, s string, m []int) (string, bool) {
	g := 2 * min(p.re.NumSubexp(), 1)
	if m == nil || m[g] < 0 || m[g] == m[g+1] {
		return "", false
	}
	return s[m[g]:m[g+1]], true
}

// captureFirstOf is the text the first match of p in s captures, refused
// before it matches when its price is more than CostLimit.
func captureFirstOf(p *capturePattern, s string) (ref.Val, error) {
	if price := capturePrice(len(s), p); price > CostLimit {
		return nil, errOverLimit{price}
	}
	text, ok := captured(p, s, p.re.FindStringSubmatchIndex(s))
	if !ok {
		return nil, errNoCapture
	}
	return types.String(text), nil
}

// captureEveryOf is the text each match of p in s captures, each empty
// capture left out, refused once its work is more than captureBudget.
func captureEveryOf(p *capturePattern, s string) (ref.Val, error) {
	out, work := captureEvery(p, s)
	if work > captureBudget {
		return nil, errOverLimit{workPrice(work)}
	}
	if len(out) == 0 {
		return nil, errNoCapture
	}
	return types.NewStringList(types.DefaultTypeAdapter, out), nil
}

// captureEvery is the text each match of p in s captures, empty captures
// left out, and the work it took: the matches regexp's FindAll gives,
// found one search at a time through a reader that counts what each search
// reads. It stops once the work is more than captureBudget, and its texts
// are then incomplete. TestPropertyCaptureEveryIsFindAll holds its matches to
// FindAllStringSubmatchIndex's.
func captureEvery(p *capturePattern, s string) (out []string, work uint64) {
	const budget = captureBudget
	for pos := 0; pos <= len(s); {
		m, read := p.search(s, pos, (budget-work)/p.insts+1)
		work += read * p.insts
		if work > budget || m == nil {
			return out, work
		}
		if m[1] == pos {
			// An empty match, after which FindAll moves on by a character.
			// FindAll also drops an empty match where one ends, but an
			// empty match captures nothing, which out leaves out anyway.
			_, n := utf8.DecodeRuneInString(s[pos:])
			pos += max(n, 1)
		} else {
			pos = m[1]
		}
		if text, ok := captured(p, s, m); ok {
			out = append(out, text)
		}
	}
	return out, work
}

// search is the first match of p in s at or after pos, as regexp's FindAll
// finds it there, as byte offsets of s of its whole match and its group,
// and the characters it read, reading at most limit. A match it did not
// settle within limit is none, and it then has read more than limit. From
// pos 0 it reads s. Past it, it reads a stand in for the character before
// pos (contextOf) and the rest of s, with the pattern after, which steps
// over the stand in and searches on from pos.
func (p *capturePattern) search(s string, pos int, limit uint64) ([]int, uint64) {
	r := &countingReader{text: s[pos:], limit: limit}
	if pos == 0 {
		return firstGroups(p.re.FindReaderSubmatchIndex(r), 0, 0), r.read
	}
	r.first, r.hasFirst = contextOf(s[:pos]), true
	return firstGroups(p.after.FindReaderSubmatchIndex(r), 1, pos-1), r.read
}

// firstGroups is the group from of the match m and the group after it,
// as offsets moved by shift, -1 for a group that took no part, and nil
// for no match.
func firstGroups(m []int, from, shift int) []int {
	if m == nil {
		return nil
	}
	out := make([]int, 4)
	for i := range out {
		out[i] = -1
		if j := 2*from + i; j < len(m) && m[j] >= 0 {
			out[i] = m[j] + shift
		}
	}
	return out
}

// contextOf is a stand in for the last character of before, which RE2's
// empty width assertions read as they would read that character: a
// newline, a word character, or any other.
func contextOf(before string) rune {
	r, _ := utf8.DecodeLastRuneInString(before)
	switch {
	case r == '\n':
		return '\n'
	case syntax.IsWordChar(r):
		return 'a'
	}
	return ' '
}

// countingReader reads first, when hasFirst, and then text, a character at
// a time as regexp reads a string, and ends once it has read limit, with
// read then one past it.
type countingReader struct {
	text        string
	first       rune
	hasFirst    bool
	at          int
	read, limit uint64
}

func (r *countingReader) ReadRune() (rune, int, error) {
	if !r.hasFirst && r.at >= len(r.text) {
		return 0, 0, io.EOF
	}
	if r.read++; r.read > r.limit {
		return 0, 0, io.EOF
	}
	if r.hasFirst {
		r.hasFirst = false
		return r.first, 1, nil
	}
	c, n := utf8.DecodeRuneInString(r.text[r.at:])
	r.at += n
	return c, n, nil
}

// captureCosts charges extract its capturePrice and extractAll the price
// of the work it did, which the tracker counts again, and one more for each
// string it returns. A tracker sees the call's arguments and result, not
// its work, so extractAll searches twice and takes about twice the time its
// charge pays for; TestCapturesAtTheCostLimitEndInTime times both runs. A call whose pattern patterns lacks, which has no
// program to run, costs 1.
func captureCosts(patterns capturePatterns) []cost.TrackerOption {
	pattern := func(args []ref.Val) (*capturePattern, string, bool) {
		s, okS := args[0].(types.String)
		text, okP := args[1].(types.String)
		p, ok := patterns[string(text)]
		return p, string(s), ok && okS && okP
	}
	return []cost.TrackerOption{
		cost.OverloadTracker(captureFirstOverload, func(args []ref.Val, _ ref.Val) *uint64 {
			n := uint64(1)
			if p, s, ok := pattern(args); ok {
				n = capturePrice(len(s), p)
			}
			return &n
		}),
		cost.OverloadTracker(captureEveryOverload, func(args []ref.Val, _ ref.Val) *uint64 {
			n := uint64(1)
			if p, s, ok := pattern(args); ok {
				out, work := captureEvery(p, s)
				n = workPrice(work) + uint64(len(out))
			}
			return &n
		}),
	}
}
