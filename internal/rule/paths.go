package rule

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/functions"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"
)

// The path helpers read a slash separated path as Go's path package does,
// on every system, since a repository's paths are written with / whatever
// machine reads them:
//
//	path.join(a, b)       a and b joined by a slash and cleaned
//	path.clean(p)         p with . and .. resolved and repeated slashes merged
//	path.dir(p), path.base(p)  all of p but its last element, and that element
//	glob_match(p, g)      whether the glob g matches all of p, cleaned (globRegex)
//
// An empty argument is an error, never a path: Go reads "" as ".", the top
// of the tree, so a value an extractor left empty would join or match as
// the root. Each argument is held to MaxArgument bytes, as the other
// helpers' are; a path is far shorter. A path helper costs 1 and the bytes
// it reads, as image_ref does. glob_match costs what matching the regex g
// compiles to takes (globPrice), and the bytes of g as well when it
// compiles g in the call (globPlan).

// The overload ids, which the cost trackers name.
const (
	pathJoinOverload  = "errata_path_join_string_string"
	pathCleanOverload = "errata_path_clean_string"
	pathDirOverload   = "errata_path_dir_string"
	pathBaseOverload  = "errata_path_base_string"
	globMatchOverload = "errata_glob_match_string_string"
)

// pathHelpers declares the path helpers and glob_match.
func pathHelpers() []cel.EnvOption {
	unary := func(name, id string, f func(string) string) cel.EnvOption {
		return cel.Function(name, cel.Overload(id, []*cel.Type{cel.StringType}, cel.StringType,
			cel.UnaryBinding(stringFunc(name, func(p string) (ref.Val, error) {
				if p == "" {
					return nil, errEmptyPath
				}
				return types.String(f(p)), nil
			}))))
	}
	return []cel.EnvOption{
		cel.Function("path.join", cel.Overload(pathJoinOverload, []*cel.Type{cel.StringType, cel.StringType}, cel.StringType,
			cel.BinaryBinding(twoPaths("path.join", func(a, b string) (ref.Val, error) {
				if a == "" || b == "" {
					return nil, errEmptyPath
				}
				return types.String(path.Join(a, b)), nil
			})))),
		unary("path.clean", pathCleanOverload, path.Clean),
		unary("path.dir", pathDirOverload, path.Dir),
		unary("path.base", pathBaseOverload, path.Base),
		cel.Function("glob_match", cel.Overload(globMatchOverload, []*cel.Type{cel.StringType, cel.StringType}, cel.BoolType,
			cel.BinaryBinding(twoPaths("glob_match", globMatch)))),
	}
}

// errEmptyPath is the error of a path helper given an empty path.
var errEmptyPath = errors.New("the path is empty, and names no file; Go would read it as ., the top of the tree")

// twoPaths adapts f to a binding of two strings, each held to MaxArgument
// bytes, and names the helper in its error.
func twoPaths(name string, f func(a, b string) (ref.Val, error)) func(ref.Val, ref.Val) ref.Val {
	return func(a, b ref.Val) ref.Val {
		var args [2]string
		for i, v := range []ref.Val{a, b} {
			s, ok := v.(types.String)
			if !ok {
				return types.MaybeNoSuchOverloadErr(v)
			}
			if len(s) > MaxArgument {
				return types.NewErr("%s: argument %d is %d bytes; a helper reads at most %d", name, i+1, len(s), MaxArgument)
			}
			args[i] = string(s)
		}
		v, err := f(args[0], args[1])
		if err != nil {
			return types.NewErr("%s: %v", name, err)
		}
		return v
	}
}

// globMatch is whether the glob g matches all of the path p. It compiles
// g, which a glob written as a literal skips: the program runs such a call
// through the glob compiled at load (globPlan).
func globMatch(p, g string) (ref.Val, error) {
	re, err := compileGlobMatch(g)
	if err != nil {
		return nil, err
	}
	return matchGlob(re, p)
}

// matchGlob is whether re, a compiled glob, matches all of the path p,
// cleaned as path.clean cleans it. exists reads ./a.yaml, a.yaml/ and
// x/../a.yaml as the file a.yaml, and a files: glob matches only clean
// paths, so a raw match would read each of them as no match, and a rule
// such as !glob_match(v, 'secrets/*') would pass ./secrets/x. A path that
// cleans to one leaving the repository is an error, never a miss: files:
// refuses such an entry, and exists cannot decide it. One that cleans to
// . is matched as . is.
func matchGlob(re *regexp.Regexp, p string) (ref.Val, error) {
	if p == "" {
		return nil, errEmptyPath
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") {
		return nil, fmt.Errorf("the path %q leaves the repository, as %q, and errata looks at nothing outside it", p, c)
	}
	return types.Bool(re.MatchString(c)), nil
}

// compileGlobMatch is the regex of the glob g, compiled.
func compileGlobMatch(g string) (*regexp.Regexp, error) {
	if len(g) > MaxArgument {
		return nil, fmt.Errorf("the glob is %d bytes; a helper reads at most %d", len(g), MaxArgument)
	}
	expr, err := globRegex(g)
	if err != nil {
		return nil, fmt.Errorf("the glob %q: %w", g, err)
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		// globRegex writes only what RE2 compiles; this is errata's error.
		return nil, fmt.Errorf("the glob %q made the regex %q, which RE2 refuses: %w", g, expr, err)
	}
	return re, nil
}

// globPlan is a rule's globs written as literals, each compiled at load,
// by its text, and whether a call of the rule takes its glob from a value.
// Compiling a glob takes about 1.2 µs a byte, and the price of matching a
// short path does not pay for that: 16384 one-byte paths against a glob
// of ** segments a kilobyte long ran 6 s of compiles before the cost
// limit. So a call compiles no literal, and a call that compiles its glob
// is charged its bytes too. The tracker sees only the call's arguments,
// not whether the glob was a literal, so once any call compiles its glob,
// every call is charged so: a value equal to a literal glob still
// compiles.
type globPlan struct {
	compiled map[string]*regexp.Regexp
	dynamic  bool
}

// globPlanOf compiles the glob of each glob_match call in the checked ast
// of expr that is a string literal, and refuses one errata cannot read,
// with its place.
func globPlanOf(expr string, ast *cel.Ast) (globPlan, error) {
	a := ast.NativeRep()
	plan := globPlan{compiled: map[string]*regexp.Regexp{}}
	var errs []error
	for _, e := range celast.MatchDescendants(celast.NavigateAST(a), globCall(a)) {
		glob := e.AsCall().Args()[1]
		text, ok := literalString(glob)
		if !ok {
			plan.dynamic = true
			continue
		}
		if _, done := plan.compiled[text]; done {
			continue
		}
		re, err := compileGlobMatch(text)
		if err != nil {
			errs = append(errs, located(expr, a.SourceInfo().GetStartLocation(glob.ID()), "glob_match: "+err.Error()))
			continue
		}
		plan.compiled[text] = re
	}
	return plan, errors.Join(errs...)
}

// globCall matches a call the checker resolved to glob_match.
func globCall(a *celast.AST) celast.ExprMatcher {
	return func(e celast.NavigableExpr) bool {
		return e.Kind() == celast.CallKind && slices.Contains(a.GetOverloadIDs(e.ID()), globMatchOverload)
	}
}

// compiles is whether a glob_match call with the glob g compiles it.
func (plan globPlan) compiles(g string) bool {
	return plan.dynamic || plan.compiled[g] == nil
}

// globOptimization runs each glob_match call whose glob is a literal
// through the glob compiled at load. A call whose literal the plan lacks,
// which only folding constants could make, keeps the binding, which
// compiles its glob and is charged for it.
func globOptimization(plan globPlan) *interpreter.RegexOptimization {
	return &interpreter.RegexOptimization{Function: "glob_match", OverloadID: globMatchOverload, RegexIndex: 1,
		Factory: func(call interpreter.InterpretableCall, g string) (interpreter.InterpretableCall, error) {
			re, ok := plan.compiled[g]
			if !ok {
				return call, nil
			}
			match := twoPaths("glob_match", func(p, _ string) (ref.Val, error) { return matchGlob(re, p) })
			var op functions.FunctionOp = func(args ...ref.Val) ref.Val { return match(args[0], args[1]) }
			return interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), call.Args(), op), nil
		}}
}

// globRegex is the RE2 regex, anchored at both ends, that matches what the
// glob g matches. It reads g as a files: glob is read (matchGlob in
// internal/extract/core), and refuses each form that reader reads
// otherwise or refuses. A glob is read a segment between slashes at a
// time, and case matters:
//
//   - ** as a whole segment matches any number of segments, none included,
//     so a/**/b matches a/b and a/x/y/b, **/x matches x, and a/** matches a
//     and all below it. ** in a segment beside other text is an error: a
//     files: glob reads a** as a*.
//   - * matches any text within a segment, a leading dot included, and ?
//     one character of it.
//   - [abc], [a-z] and [^a-z] match one character of a segment that is, or
//     is not, in the class, as Go's path.Match reads them; \ makes the next
//     character literal, in a class too.
//   - Every other character matches itself, but for { and }: Argo CD and
//     shells read {a,b} as either of a and b, and a files: glob as the
//     text, so a brace is an error, and [{] is the character.
//   - A glob with no *, ? or [ is the path it names, as a files: entry
//     is, so a \ in it is a character (literalGlob).
//
// An empty glob, a glob that is not UTF-8 and one that path.Clean
// changes, such as a/ or ./a, are errors. In a glob with *, ? or [, so are
// an unclosed class, a backward range, a trailing \ and the forms
// path.Match refuses or a files: glob reads otherwise: [!a] (the class of
// ! and a there), a bare - or ] as a class's character and an escaped
// slash. Every piece of the regex is a
// character class, a quoted literal or a repetition of them, so it
// compiles whatever g holds, to a program a few instructions a byte.
func globRegex(g string) (string, error) {
	if err := globText(g); err != nil {
		return "", err
	}
	if !strings.ContainsAny(g, "*?[") {
		return literalGlob(g)
	}
	segments, err := globSegments(g)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("^")
	slash := false // whether the next segment follows a slash
	for i, seg := range segments {
		if seg == "**" {
			b.WriteString(anySegments(slash, i == len(segments)-1))
			continue
		}
		if slash {
			b.WriteString("/")
		}
		if err := globSegment(&b, seg); err != nil {
			return "", err
		}
		slash = true
	}
	b.WriteString("$")
	return b.String(), nil
}

// globText refuses a glob that is empty, is not UTF-8 or is not clean,
// whether or not it holds *, ? or [.
func globText(g string) error {
	if g == "" {
		return errors.New("it is empty, and matches no path")
	}
	if !utf8.ValidString(g) {
		return errors.New("it is not UTF-8")
	}
	if c := path.Clean(g); c != g {
		return fmt.Errorf("it is not clean; a files: glob reads it as %q, which path.clean gives, so write that", c)
	}
	return nil
}

// literalGlob is the regex of a glob with no *, ? or [, which a files:
// entry reads as the path it names (core.HasGlob), so a \ in it is a
// character and escapes nothing: a\b matches the path a\b. Read as a glob,
// a\b would match ab, and the two keys would name different files. A
// brace is an error, as in any glob, unless a \ comes before it: Argo CD
// reads {a,b} as alternatives, and \{a,b\} as the text {a,b}, which this
// glob does not match.
func literalGlob(g string) (string, error) {
	for _, seg := range strings.Split(g, "/") {
		for i := 0; i < len(seg); i++ {
			switch seg[i] {
			case '\\':
				i++
			case '{', '}':
				return "", braceError(seg)
			}
		}
	}
	return "^" + regexp.QuoteMeta(g) + "$", nil
}

// braceError is the error of a brace in the segment seg. [{] names the
// character in every glob: \{ does only in a glob that holds *, ? or [,
// since one without them is read as a path (literalGlob).
func braceError(seg string) error {
	return fmt.Errorf("the segment %q holds a brace; braces are not supported, where Argo CD reads {a,b} as a or b and a files: glob as the text. Write one glob_match for each alternative joined with ||, or [{] and [}] for the characters", seg)
}

// globSegments are the segments of g between its slashes, an escaped
// character left escaped in its segment. An escaped slash is an error:
// path.Match reads \/ as a slash, but a files: glob is cut at every slash
// first, and refuses the segment that ends in the \.
func globSegments(g string) ([]string, error) {
	var segments []string
	var seg strings.Builder
	for i := 0; i < len(g); i++ {
		switch {
		case g[i] == '\\' && i+1 < len(g):
			i++
			if g[i] == '/' {
				return nil, errors.New("it escapes a slash, which a files: glob refuses; write / for a slash")
			}
			seg.WriteByte('\\')
			seg.WriteByte(g[i])
		case g[i] == '/':
			segments = append(segments, seg.String())
			seg.Reset()
		default:
			seg.WriteByte(g[i])
		}
	}
	return append(segments, seg.String()), nil
}

// anySegments is the regex of ** as a whole segment: any number of
// segments, each with the slash that joins it to what comes before it when
// slash is set, and to what follows it otherwise. A ** that is last and
// follows nothing matches any text.
func anySegments(slash, last bool) string {
	switch {
	case slash:
		return "(?:/[^/]*)*"
	case last:
		return ".*"
	}
	return "(?:[^/]*/)*"
}

// globSegment writes the regex of one segment of a glob, not **, to b.
func globSegment(b *strings.Builder, seg string) error {
	if strings.Contains(seg, "**") {
		return fmt.Errorf("the segment %q holds ** beside other text; ** stands for whole segments, and * for text within one", seg)
	}
	for i := 0; i < len(seg); {
		end, err := globToken(b, seg, i)
		if err != nil {
			return err
		}
		i = end
	}
	return nil
}

// globToken writes the regex of the glob token at seg[i] to b, a
// character, a wildcard, an escape or a class, and is the index past it.
func globToken(b *strings.Builder, seg string, i int) (int, error) {
	r, n := utf8.DecodeRuneInString(seg[i:])
	switch r {
	case '*':
		b.WriteString("[^/]*")
	case '?':
		b.WriteString("[^/]")
	case '[':
		return globClass(b, seg, i)
	case '\\':
		if i+1 >= len(seg) {
			return 0, fmt.Errorf("the segment %q ends in \\, which escapes nothing", seg)
		}
		r, n = utf8.DecodeRuneInString(seg[i+1:])
		n++
		b.WriteString(regexp.QuoteMeta(string(r)))
	case '{', '}':
		return 0, braceError(seg)
	default:
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	return i + n, nil
}

// globClass writes the regex of the class that opens at seg[start] to b,
// and is the index past its ]. The regex never matches a slash, which a
// range such as [+-0] spans.
func globClass(b *strings.Builder, seg string, start int) (int, error) {
	i := start + 1
	if i < len(seg) && seg[i] == '!' {
		return 0, fmt.Errorf("the class at byte %d of the segment %q opens with !, which a files: glob reads as the character !; write [^...] for a class of what it does not hold, or \\! for the character", start, seg)
	}
	negated := i < len(seg) && seg[i] == '^'
	if negated {
		i++
	}
	var ranges [][2]rune
	for first := true; first || seg[i] != ']'; first = false {
		r, n, err := classRange(seg, i)
		if err != nil {
			return 0, err
		}
		ranges = append(ranges, r)
		i += n
		if i >= len(seg) {
			return 0, fmt.Errorf("the class at byte %d of the segment %q is not closed", start, seg)
		}
	}
	writeClass(b, ranges, negated)
	return i + 1, nil
}

// writeClass writes the regex class of ranges, or of all but them and /
// when negated, to b.
func writeClass(b *strings.Builder, ranges [][2]rune, negated bool) {
	b.WriteString("[")
	if negated {
		b.WriteString("^/")
	}
	for _, r := range ranges {
		writeRange(b, r[0], r[1], negated)
	}
	b.WriteString("]")
}

// classRange is the member of a class at seg[i], a character or a range
// of them, and the bytes it takes.
func classRange(seg string, i int) ([2]rune, int, error) {
	if i >= len(seg) {
		return [2]rune{}, 0, fmt.Errorf("the segment %q opens a class it does not close", seg)
	}
	lo, n, err := classChar(seg, i)
	if err != nil || i+n+1 >= len(seg) || seg[i+n] != '-' || seg[i+n+1] == ']' {
		return [2]rune{lo, lo}, n, err
	}
	hi, m, err := classChar(seg, i+n+1)
	if err != nil {
		return [2]rune{}, 0, err
	}
	if hi < lo {
		return [2]rune{}, 0, fmt.Errorf("the range %c-%c in the segment %q ends before it starts", lo, hi, seg)
	}
	return [2]rune{lo, hi}, n + 1 + m, nil
}

// classChar is the character of a class at seg[i], read through a \, and
// the bytes it takes. A bare - or ], which path.Match refuses there, is an
// error.
func classChar(seg string, i int) (rune, int, error) {
	if seg[i] == '-' || seg[i] == ']' {
		return 0, 0, fmt.Errorf("the class in the segment %q holds a bare %c, which a files: glob refuses; write \\%c for the character", seg, seg[i], seg[i])
	}
	if seg[i] != '\\' {
		r, n := utf8.DecodeRuneInString(seg[i:])
		return r, n, nil
	}
	if i+1 >= len(seg) {
		return 0, 0, fmt.Errorf("the segment %q ends in \\, which escapes nothing", seg)
	}
	r, n := utf8.DecodeRuneInString(seg[i+1:])
	return r, n + 1, nil
}

// writeRange writes the range lo-hi of a class to b, as \x{} escapes, which
// a regex class reads whatever the character. In a class that is not
// negated, a range that spans / is written as the two ranges either side
// of it, so the class matches no slash; a negated class excludes / itself.
// Neither end is / itself, since the glob is cut at each / before a class
// is read, so a range spans / when its ends lie on either side of it.
func writeRange(b *strings.Builder, lo, hi rune, negated bool) {
	if !negated && cmp.Compare(lo, '/') != cmp.Compare(hi, '/') {
		fmt.Fprintf(b, `\x{%x}-\x{%x}\x{%x}-\x{%x}`, lo, '/'-1, '/'+1, hi)
		return
	}
	fmt.Fprintf(b, `\x{%x}-\x{%x}`, lo, hi)
}

// globPrice is what matching a path of p bytes against a compiled glob of
// g bytes costs: 1 + (p+1)(g+1)/10. RE2 matches in time proportional to
// the text times the program, which holds a few instructions for each byte
// of g. A call that compiles its glob pays g more (globPlan).
func globPrice(p, g int) uint64 {
	return 1 + tenths(uint64(p+1)*uint64(g+1)) //nolint:gosec // lengths, never below 0
}

// pathCosts charges each path helper 1 and the bytes it reads, and
// glob_match its globPrice, and the bytes of its glob when plan says the
// call compiles it.
func pathCosts(plan globPlan) []cost.TrackerOption {
	bytes := func(args []ref.Val, _ ref.Val) *uint64 {
		n := uint64(1)
		for _, a := range args {
			if s, ok := a.(types.String); ok {
				n += uint64(len(s))
			}
		}
		return &n
	}
	glob := func(args []ref.Val, _ ref.Val) *uint64 {
		n := uint64(1)
		p, okP := args[0].(types.String)
		g, okG := args[1].(types.String)
		if okP && okG {
			n = globPrice(len(p), len(g))
			if plan.compiles(string(g)) {
				n += uint64(len(g))
			}
		}
		return &n
	}
	return []cost.TrackerOption{
		cost.OverloadTracker(pathJoinOverload, bytes),
		cost.OverloadTracker(pathCleanOverload, bytes),
		cost.OverloadTracker(pathDirOverload, bytes),
		cost.OverloadTracker(pathBaseOverload, bytes),
		cost.OverloadTracker(globMatchOverload, glob),
	}
}
