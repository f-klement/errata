package rule

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/ext"
	"cel.dev/cel-go/interpreter"

	"github.com/f-klement/errata/internal/check"
)

// The limits on one evaluation of an assert, so that an expression in a
// repository's config cannot stall CI. Exceeding either makes the rule
// unknown, with the limit named.
const (
	// CostLimit is the CEL runtime cost one evaluation may spend: the budget
	// Kubernetes gives one CRD validation rule (PerCallLimit in apiserver).
	CostLimit uint64 = 1_000_000
	// EvalTimeout bounds one evaluation's wall time, for work that the cost
	// does not count, such as a helper reading a long string.
	EvalTimeout = 5 * time.Second
)

// interruptEvery is how many comprehension steps CEL takes between two looks
// at the timeout: every step. CEL's own timestamp(), size() and matches() are
// not under MaxArgument, and one step over a 16 MB value takes up to 86 ms,
// so looking every 100 steps let an evaluation run on for 18 s after its
// timeout. Looking every step costs about 8% on a cheap all over 8000 values.
const interruptEvery = 1

// limits are the bounds one compiled assert evaluates under. Tests lower them.
type limits struct {
	cost    uint64
	timeout time.Duration
	// grace is how long Eval waits after the timeout for the evaluation to
	// see it and stop.
	grace time.Duration
	// trace is the tracer's budget at load; 0 is MaxTraceWork.
	trace int
}

// stopGrace is the default grace. CEL looks at the context after every
// comprehension step, so the grace has to outlast one step.
const stopGrace = 100 * time.Millisecond

// The limits on an assert's source, so that type checking, which runs at load
// outside the cost limit and the timeout, cannot stall the load either. The
// checker's time grows faster than the depth and the length; at these limits
// the slowest expression measured compiles in about 0.3 s.
const (
	// MaxDepth is how deeply the expression may nest.
	MaxDepth = 32
	// MaxLength is the expression's length in code points.
	MaxLength = 4096
	// MaxTraceWork is the most work the passes that follow a name to its
	// values do at load (tracer): the sources they add to a set or look at.
	// Past it the assert does not load (tooIntricate), so a shape that
	// makes the work grow faster than the square cannot stall the load. It
	// is more than ten times the most work of nine shapes measured at
	// MaxLength, 311335. A rule written to defeat the tracer's sharing, such
	// as many comprehensions over paths that alias one bound list, can still
	// reach it within MaxLength, and is then refused.
	MaxTraceWork = 4 << 20
)

// tooIntricate is the refusal of an expression whose names the tracer could
// not follow within budget steps.
func tooIntricate(budget int) error {
	return fmt.Errorf("assert: the expression is too intricate to check within errata's load bound: following its names to their values took more than %d steps, so errata cannot tell whether it reads a field the records do not have or compares a map's value with a value it never equals; write it with fewer comprehensions inside each other, or as two rules", budget)
}

// baseEnv is the CEL environment every assert extends with its extractors.
var baseEnv = sync.OnceValues(func() (*cel.Env, error) {
	opts := []cel.EnvOption{stdlib(), cel.ParserRecursionLimit(MaxDepth), cel.ParserExpressionSizeLimit(MaxLength)}
	opts = append(opts, helpers()...)
	strs, err := stringsExtension(stringFunctions)
	if err != nil {
		return nil, err
	}
	opts = append(opts, strs...)
	opts = append(opts, ext.Bindings(ext.BindingsVersion(bindingsVersion)))
	return cel.NewCustomEnv(append(opts, noting()...)...)
})

// bindingsVersion is the version of cel-go's bindings library assert
// declares: cel.bind(name, value, expr) names value in expr, so a rule can
// write an intermediate value once, such as the matching rules of a fold.
// Version 0 is the macro alone. A later one adds cel.@block, which only
// cel-go's optimizer writes, and is left out.
const bindingsVersion = 0

// by_file(x) is the values of the extractor x grouped by file: a map from
// each file that gave x a value to its values, in the order x found them.
// A macro rewrites it as a hidden variable of x's, byFilePrefix and x's
// name, which a name that starts with @ keeps out of reach of an
// expression; Eval fills it from the files of x's values.
const (
	byFile       = "by_file"
	byFilePrefix = "@errata_by_file_"
)

// by_host(x) is the values of the extractor x grouped by the host each was
// read on, as by_file groups them by file: a map from each host that gave
// x a value to its values. Only an extractor that reads each host of a
// list has it (check.Description.Hosts), so a host is never "".
const (
	byHost       = "by_host"
	byHostPrefix = "@errata_by_host_"
)

// The types an extractor's variable and its by_file have: a list of
// strings, or for an extractor with as: map a list of maps, each from a key
// to a string, a list or a map again, which CEL types dyn.
var (
	mapType       = cel.MapType(cel.StringType, cel.DynType)
	byFileType    = cel.MapType(cel.StringType, cel.ListType(cel.StringType))
	byFileMapType = cel.MapType(cel.StringType, cel.ListType(mapType))
)

// byFileMacro rewrites by_file(x), for x one of extractors, as x's hidden
// variable. Any other argument is a load error, at the argument.
func byFileMacro(extractors []string) cel.EnvOption {
	return cel.Macros(cel.GlobalMacro(byFile, 1, func(eh cel.MacroExprFactory, _ celast.Expr, args []celast.Expr) (celast.Expr, *common.Error) {
		arg := args[0]
		if arg.Kind() == celast.IdentKind && slices.Contains(extractors, arg.AsIdent()) {
			return eh.NewIdent(byFilePrefix + arg.AsIdent()), nil
		}
		return nil, eh.NewError(arg.ID(), "by_file takes the name of one of the rule's extractors, such as by_file(apps)")
	}))
}

// byHostMacro rewrites by_host(x), for x one of hosts, the extractors that
// read each host of a list, as x's hidden variable. Any other argument is
// a load error, at the argument: one of extractors that reads no list of
// hosts says so.
func byHostMacro(extractors, hosts []string) cel.EnvOption {
	return cel.Macros(cel.GlobalMacro(byHost, 1, func(eh cel.MacroExprFactory, _ celast.Expr, args []celast.Expr) (celast.Expr, *common.Error) {
		arg := args[0]
		switch {
		case arg.Kind() != celast.IdentKind:
		case slices.Contains(hosts, arg.AsIdent()):
			return eh.NewIdent(byHostPrefix + arg.AsIdent()), nil
		case slices.Contains(extractors, arg.AsIdent()):
			return nil, eh.NewError(arg.ID(), fmt.Sprintf("by_host takes an extractor that reads each host of a list, a live entry with hosts, and %s reads on no list of hosts", arg.AsIdent()))
		}
		return nil, eh.NewError(arg.ID(), "by_host takes the name of one of the rule's extractors that reads each host of a list, such as by_host(bouncer)")
	}))
}

// Compile type checks expr over the extractors of a rule and returns it
// ready to evaluate. Each extractor is a list(string), or a
// list(map(string, dyn)) when its Description gives each value whole. These
// are load errors: a name that is not an extractor, a type error, a result
// that is not a bool and a parse error, each with the expression and a caret
// under the column; an extractor the expression never uses, unless another
// extractor that built reads its values (Description.Reads); and an
// extractor name that check.ExtractorName refuses.
func Compile(expr string, extractors []check.NamedExtractor) (check.Assertion, error) {
	a, err := compileWith(expr, extractors, limits{cost: CostLimit, timeout: EvalTimeout, grace: stopGrace})
	if err != nil {
		// A nil *assertion in the interface would not compare equal to nil.
		return nil, err
	}
	return a, nil
}

// compile is Compile over flat extractors of the names given, with the
// limits given, and with extra declarations, which only tests pass.
func compile(expr string, names []string, lim limits, extra ...cel.EnvOption) (*assertion, error) {
	extractors := make([]check.NamedExtractor, len(names))
	for i, name := range names {
		extractors[i] = check.NamedExtractor{Name: name}
	}
	return compileWith(expr, extractors, lim, extra...)
}

// compileWith is Compile with the limits given, and with extra
// declarations.
func compileWith(expr string, extractors []check.NamedExtractor, lim limits, extra ...cel.EnvOption) (*assertion, error) {
	set := readExtractors(extractors)
	env, err := assertEnv(set, lim, extra)
	if err != nil {
		return nil, err
	}
	ast, err := checkedBool(env, expr)
	if err != nil {
		return nil, err
	}
	if err := traceChecks(expr, ast, lim, set.fields); err != nil {
		return nil, err
	}
	grouped, byHosts, err := usedExtractors(set, free(ast.NativeRep()))
	if err != nil {
		return nil, err
	}
	patterns, err := capturePatternsOf(expr, ast)
	if err != nil {
		return nil, err
	}
	globs, err := globPlanOf(expr, ast)
	if err != nil {
		return nil, err
	}
	program, err := assertProgram(env, ast, set.names, lim, patterns, globs)
	if err != nil {
		return nil, err
	}
	return &assertion{program: program, limits: lim, grouped: grouped, byHost: byHosts, maps: set.whole, top: topPopulation(ast.NativeRep().Expr(), set.names)}, nil
}

// extractorSet is what compileWith reads of a rule's extractors: their
// names, those read as lists of maps, those another extractor reads, and
// each record extractor's declared fields.
type extractorSet struct {
	// hosts are the extractors that read each host of a list
	// (check.Description.Hosts), which by_host takes.
	names, whole, read, hosts []string
	fields                    map[string][]string
	// readsAny is whether an extractor may read any of the others
	// (check.Description.ReadsAny).
	readsAny bool
}

// readExtractors is the extractorSet of extractors.
func readExtractors(extractors []check.NamedExtractor) extractorSet {
	set := extractorSet{names: make([]string, len(extractors)), fields: map[string][]string{}}
	for i, x := range extractors {
		set.names[i] = x.Name
		if x.Description.Shape == check.ShapeRecord && x.Description.Fields != nil {
			set.fields[x.Name] = x.Description.Fields
		}
		if x.Description.Whole() {
			set.whole = append(set.whole, x.Name)
		}
		if x.Description.Hosts {
			set.hosts = append(set.hosts, x.Name)
		}
		if x.Extractor != nil {
			// One that did not build reads nothing: its own error says why.
			set.read = append(set.read, x.Description.Reads...)
			set.readsAny = set.readsAny || x.Description.ReadsAny
		}
	}
	return set
}

// assertEnv is the CEL environment an assert of set compiles in: the base
// environment with a variable and a by_file variable for each extractor,
// the by_file macro, the string functions under lim's cost and extra.
func assertEnv(set extractorSet, lim limits, extra []cel.EnvOption) (*cel.Env, error) {
	base, err := baseEnv()
	if err != nil {
		return nil, fmt.Errorf("assert: the CEL environment: %w", err)
	}
	vars, err := extractorVariables(set)
	if err != nil {
		return nil, err
	}
	vars = append(vars, byFileMacro(set.names), byHostMacro(set.names, set.hosts))
	// The string functions' guards take their bounds from this rule's cost
	// limit, which a test may lower, and not from CostLimit.
	strs, err := stringsUnder(lim.cost, stringFunctions)
	if err != nil {
		return nil, fmt.Errorf("assert: the CEL environment: %w", err)
	}
	vars = append(vars, strs...)
	env, err := base.Extend(append(vars, extra...)...)
	if err != nil {
		return nil, fmt.Errorf("assert: the CEL environment: %w", err)
	}
	return env, nil
}

// extractorVariables declares each extractor of set and its by_file
// variable: a list of maps for one read whole, else a list of strings. A
// name CEL cannot read is refused.
func extractorVariables(set extractorSet) ([]cel.EnvOption, error) {
	var errs []error
	vars := make([]cel.EnvOption, 0, len(set.names))
	for _, name := range set.names {
		if err := check.ExtractorName(name); err != nil {
			// Validate refuses it too; a name CEL cannot read is no variable.
			errs = append(errs, err)
			continue
		}
		list, grouped := cel.ListType(cel.StringType), byFileType
		if slices.Contains(set.whole, name) {
			list, grouped = cel.ListType(mapType), byFileMapType
		}
		vars = append(vars, cel.Variable(name, list), cel.Variable(byFilePrefix+name, grouped))
		if slices.Contains(set.hosts, name) {
			vars = append(vars, cel.Variable(byHostPrefix+name, grouped))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return vars, nil
}

// checkedBool compiles expr in env, and refuses it unless it type checks
// as a bool.
func checkedBool(env *cel.Env, expr string) (*cel.Ast, error) {
	ast, issues := env.Compile(expr)
	if issues.Err() != nil {
		var errs []error
		for _, e := range issues.Errors() {
			errs = append(errs, located(expr, e.Location, parserMessage(e.Message)))
		}
		return nil, errors.Join(errs...)
	}
	if t := ast.OutputType(); !t.IsExactType(cel.BoolType) {
		root := ast.NativeRep()
		return nil, located(expr, root.SourceInfo().GetStartLocation(root.Expr().ID()),
			fmt.Sprintf("the expression has type %s; assert needs a bool", cel.FormatCELType(t)))
	}
	return ast, nil
}

// traceChecks runs the checks that need the tracer: mapLiterals and
// undeclaredFields, within lim's trace budget.
func traceChecks(expr string, ast *cel.Ast, lim limits, fields map[string][]string) error {
	tr := newTracer(ast.NativeRep())
	if lim.trace > 0 {
		tr.budget = lim.trace
	}
	errs := mapLiterals(expr, tr)
	if !tr.exceeded() {
		errs = append(errs, undeclaredFields(expr, tr, fields)...)
	}
	if tr.exceeded() {
		return tooIntricate(tr.budget)
	}
	return errors.Join(errs...)
}

// usedExtractors is the extractors the expression reads through by_file,
// and those it reads through by_host. It refuses an extractor of set that
// the expression, whose free variables are used, does not use, and that no
// other extractor reads or may read.
func usedExtractors(set extractorSet, used map[string]bool) (grouped, byHosts []string, err error) {
	var errs []error
	for _, name := range set.names {
		if used[byFilePrefix+name] {
			grouped = append(grouped, name)
		}
		if used[byHostPrefix+name] {
			byHosts = append(byHosts, name)
		}
		if !reads(used, name) && !set.readsAny && !slices.Contains(set.read, name) {
			// It would still run, but the relation would hold or fail without
			// testing the place the author added it for.
			errs = append(errs, fmt.Errorf("extractor %q is declared but assert does not use it", name))
		}
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return grouped, byHosts, nil
}

// reads reports whether an expression whose free variables are used reads
// the extractor name: itself, its by_file or its by_host.
func reads(used map[string]bool, name string) bool {
	return used[name] || used[byFilePrefix+name] || used[byHostPrefix+name]
}

// assertProgram is the program of the checked ast: its operands noted for
// the log, its Renovate and string functions logged, its captures run
// through patterns and its literal globs through globs, under lim's cost.
func assertProgram(env *cel.Env, ast *cel.Ast, names []string, lim limits, patterns capturePatterns, globs globPlan) (cel.Program, error) {
	noted, err := noteOperands(env, ast, names)
	if err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	if noted, err = renovateThroughLog(env, noted); err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	if err := renovateAllThroughLog(noted); err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	if noted, err = stringsThroughLog(env, noted); err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	if err := stringsAllThroughLog(noted); err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	program, err := env.Program(noted,
		cel.CostLimit(lim.cost),
		cel.CostTrackerOptions(costTrackers(patterns, globs)...),
		cel.OptimizeRegex(append(captureOptimizations(patterns), globOptimization(globs))...),
		cel.InterruptCheckFrequency(interruptEvery),
		// A variable is unknown only in falseWithout's evaluation, so
		// every other evaluates as it would without the option.
		cel.EvalOptions(cel.OptPartialEval),
	)
	if err != nil {
		return nil, fmt.Errorf("assert: %w", err)
	}
	return program, nil
}

// costTrackers prices every helper's call, captures by patterns and
// glob_match by globs.
func costTrackers(patterns capturePatterns, globs globPlan) []cost.TrackerOption {
	opts := slices.Concat(setCosts(), semverCosts(), imageCosts(), renovateCost(), stringCosts(),
		digestCosts(), captureCosts(patterns), pathCosts(globs), listCosts())
	return append(opts, calendarCost(), noteCost, memberCost)
}

// mapLiterals refuses each ==, != and in that compares a value CEL types
// dyn, which a value of a map is, or a list or map that holds such values,
// with an operand of a type such a value never equals: bool, int, uint,
// double, null, bytes, duration or timestamp, or a list or map whose
// members, keys or values are of such a type. A map's scalar is always a
// string, and CEL's equality makes such a comparison false, or != true, on
// every input; the checker cannot see it, since dyn takes any type, so
// r.automerge != true would hold on the rule it exists to refuse. The pass
// goes by the operand's checked type, so int('5'), size(m), !false, a
// ternary and v.map(x, int(x)) are refused as a literal is. A list or map
// literal is refused at each element, key or value of such a type, so an
// empty one loads. So is the literal a cel.bind name binds, the members of
// the list literal a comprehension variable runs over, a bound one too, and
// the member a field or a literal index such as want.replicas or ws[0]
// selects from such a literal, since a literal that mixes types, such as
// {'name': 'x', 'automerge': true}, is typed map(string, dyn) (tracer). Any
// other operand is checked by its type alone. A value the expression writes as
// dyn() itself is left alone, which is also the way out for a dyn that is
// not a map's, such as [1, 'a'][0]. Each refusal is at the operand, or the
// member, of that type.
func mapLiterals(expr string, tr *tracer) []error {
	errs, _ := refusals(expr, tr)
	return errs
}

// undeclaredFields refuses each read of a field that the records of an
// extractor with as: record do not have: x.f, has(x.f), 'f' in x and
// x['f'], where x is a member of that extractor as the tracer finds it,
// such as a comprehension variable over the extractor, a cel.bind name
// bound to the extractor or to one of its members, or e[0]. CEL types a
// record map(string, dyn), so x.ulr type checks, and !has(x.ulr) || ...
// would hold on every record (ADR 0013). fields maps each record
// extractor to its fields. A read is refused only when every value x may
// stand for is a member of such an extractor and none of their records
// has the field, so a read of a map extractor's value, of a literal, or
// through by_file, is left alone. Each field is refused once for each
// extractor, where CEL places its first read: at the dot, at has( or at
// the quoted name, and the refusal says how many more times the
// expression reads it, so fixing the first read does not leave the next
// for the next load. The message lists the declared fields up to
// check.ShownBytes.
func undeclaredFields(expr string, tr *tracer, fields map[string][]string) []error {
	if len(fields) == 0 {
		return nil
	}
	fr := newFieldReads(tr, fields)
	for _, e := range celast.MatchDescendants(celast.NavigateAST(tr.checked), func(celast.NavigableExpr) bool { return true }) {
		fr.visit(e)
	}
	return fr.errors(expr)
}

// fieldPair is a field of an extractor's records.
type fieldPair struct{ extractor, field string }

// fieldRefusal is a read at an expression of fields the records lack.
type fieldRefusal struct {
	at    celast.Expr
	pairs []fieldPair
}

// fieldReads is undeclaredFields's walk: the declared fields of each record
// extractor, as a set, so a test costs one step however many fields the
// config declares, and as a message writes them; the refusals found, and
// the reads of each refused pair after its first, which a refusal names
// once the walk is done.
type fieldReads struct {
	tr       *tracer
	declared map[string]map[string]bool
	shown    map[string]string
	refusals []fieldRefusal
	more     map[fieldPair]int
}

// newFieldReads starts the walk for the record extractors' fields.
func newFieldReads(tr *tracer, fields map[string][]string) *fieldReads {
	fr := &fieldReads{
		tr:       tr,
		declared: make(map[string]map[string]bool, len(fields)),
		shown:    make(map[string]string, len(fields)),
		more:     map[fieldPair]int{},
	}
	for name, fs := range fields {
		fr.declared[name] = make(map[string]bool, len(fs))
		for _, f := range fs {
			fr.declared[name][f] = true
		}
		fr.shown[name] = shownFields(fs)
	}
	return fr
}

// visit looks at e for a read of a field: a select, or an in or an index
// whose field is a literal string.
func (fr *fieldReads) visit(e celast.NavigableExpr) {
	switch e.Kind() {
	case celast.SelectKind:
		fr.read(e.AsSelect().Operand(), e, e.AsSelect().FieldName())
	case celast.CallKind:
		fr.call(e)
	default:
		// Only a select or a call reads a field.
	}
}

// call looks at the call e for a read of a field: 'f' in x or x['f'].
func (fr *fieldReads) call(e celast.Expr) {
	args := e.AsCall().Args()
	if len(args) != 2 {
		return
	}
	switch e.AsCall().FunctionName() {
	case operators.In:
		if f, ok := literalString(args[0]); ok {
			fr.read(args[1], args[0], f)
		}
	case operators.Index:
		if f, ok := literalString(args[1]); ok {
			fr.read(args[0], args[1], f)
		}
	}
}

// literalString is the string e is, when it is a string literal.
func literalString(e celast.Expr) (string, bool) {
	if e.Kind() != celast.LiteralKind {
		return "", false
	}
	v, ok := e.AsLiteral().(types.String)
	return string(v), ok
}

// read notes a read at the expression at of field from x, refused when
// every value x stands for is a member of a record extractor that lacks
// the field. A pair refused before is counted, not refused again.
func (fr *fieldReads) read(x, at celast.Expr, field string) {
	var pairs []fieldPair
	for _, name := range fr.lacking(x, field) {
		p := fieldPair{name, field}
		if n, ok := fr.more[p]; ok {
			fr.more[p] = n + 1
			continue
		}
		fr.more[p] = 0
		pairs = append(pairs, p)
	}
	if len(pairs) > 0 {
		fr.refusals = append(fr.refusals, fieldRefusal{at, pairs})
	}
}

// lacking is the record extractors whose records lack field, when every
// value x stands for is a member of one; else, or past the tracer's
// budget, it is none.
func (fr *fieldReads) lacking(x celast.Expr, field string) []string {
	var lacking []string
	for _, s := range fr.tr.sources(x) {
		fr.tr.work++
		if fr.tr.exceeded() || s.kind != memberSource {
			return nil
		}
		set, ok := fr.declared[s.e.AsIdent()]
		if !ok || set[field] {
			return nil
		}
		if !slices.Contains(lacking, s.e.AsIdent()) {
			lacking = append(lacking, s.e.AsIdent())
		}
	}
	return lacking
}

// errors is the walk's refusals, each at its first read, with how many
// more times the expression reads the field.
func (fr *fieldReads) errors(expr string) []error {
	errs := make([]error, 0, len(fr.refusals))
	for _, r := range fr.refusals {
		clauses := make([]string, 0, len(r.pairs))
		for _, p := range r.pairs {
			clause := fmt.Sprintf("the records of extractor %q have no field %q; their fields are %s", p.extractor, p.field, fr.shown[p.extractor])
			switch n := fr.more[p]; {
			case n == 1:
				clause += " (read 1 more time)"
			case n > 1:
				clause += fmt.Sprintf(" (read %d more times)", n)
			}
			clauses = append(clauses, clause)
		}
		errs = append(errs, located(expr, fr.tr.checked.SourceInfo().GetStartLocation(r.at.ID()), strings.Join(clauses, "; ")))
	}
	return errs
}

// shownFields is fields as a refusal lists them, joined with commas and
// cut at check.ShownBytes, with how many more there are, so a config that
// declares thousands of fields does not make each message as long.
func shownFields(fields []string) string {
	var b strings.Builder
	for i, f := range fields {
		if i > 0 && b.Len()+len(f)+2 > check.ShownBytes {
			return fmt.Sprintf("%s and %d more", b.String(), len(fields)-i)
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(f)
	}
	return b.String()
}

// refusals is mapLiterals, and the number of nodes it and tr visited. Each
// node is visited at most once as a compared operand, once as the right
// side of in and once by the tracer, so the visits are linear in the
// expression however often a followed name is read. Without that, a chain
// of binds that each name the last one k times took k to the power of its
// depth, 56 s for 400 bytes. Past MaxTraceWork the tracer stops and the
// assert does not load. The tracer traces each access path, a name and the
// fields and literal indexes read from it, once, and each comprehension's
// range once for each path, so on the shapes measured the work grows as the
// square of the expression. ADR 0009 has the measurements.
func refusals(expr string, tr *tracer) ([]error, int) {
	r := &refuser{
		expr: expr, checked: tr.checked, follow: tr.targets,
		refused: map[int64]bool{}, compared: map[int64]bool{}, searched: map[int64]bool{},
	}
	for _, e := range celast.MatchDescendants(celast.NavigateAST(r.checked), celast.KindMatcher(celast.CallKind)) {
		r.call(e.AsCall())
	}
	return r.errs, r.visits + tr.visits
}

// refuser is the walk of refusals: the refusals so far, each node refused,
// compared or searched once, and the count of nodes visited.
type refuser struct {
	expr                        string
	checked                     *celast.AST
	follow                      func(celast.Expr) ([]celast.Expr, bool)
	errs                        []error
	refused, compared, searched map[int64]bool
	visits                      int
}

// call looks at a call for ==, != and in with an operand CEL types dyn,
// and refuses the other side where it never equals one.
func (r *refuser) call(call celast.CallExpr) {
	args := call.Args()
	fn := call.FunctionName()
	if (fn == operators.Equals || fn == operators.NotEquals) && len(args) == 2 {
		r.equality(args)
	}
	if fn == operators.In && len(args) == 2 {
		r.in(args)
	}
}

// equality refuses either side of an == or a != whose other side is dyn.
func (r *refuser) equality(args []celast.Expr) {
	if r.dyn(args[0]) {
		r.refuse(args[1])
	}
	if r.dyn(args[1]) {
		r.refuse(args[0])
	}
}

// in refuses the value searched for in a dyn or a list of dyn values, and
// the members of what a dyn value is searched for in.
func (r *refuser) in(args []celast.Expr) {
	if t := r.checked.GetType(args[1].ID()); r.dyn(args[1]) || (t.Kind() == types.ListKind && holdsDyn(t.Parameters()[0])) {
		r.refuse(args[0])
	}
	if r.dyn(args[0]) {
		r.member(args[1])
	}
}

// dyn reports whether e may be or hold a value of a map, unless the
// expression writes it as dyn() itself.
func (r *refuser) dyn(e celast.Expr) bool {
	if e.Kind() == celast.CallKind && e.AsCall().FunctionName() == "dyn" {
		return false
	}
	return holdsDyn(r.checked.GetType(e.ID()))
}

// at refuses e with msg, once.
func (r *refuser) at(e celast.Expr, msg string) {
	if !r.refused[e.ID()] {
		r.refused[e.ID()] = true
		r.errs = append(r.errs, located(r.expr, r.checked.SourceInfo().GetStartLocation(e.ID()), msg))
	}
}

// refuse refuses e, compared with a dyn value, when its type never equals
// one, or else the members of a literal or what a name e follows stands
// for.
func (r *refuser) refuse(e celast.Expr) {
	if r.compared[e.ID()] {
		return
	}
	r.compared[e.ID()] = true
	r.visits++
	t := r.checked.GetType(e.ID())
	if neverEqual(t) {
		r.at(e, dynMessage(e, t))
		return
	}
	if r.refuseInside(e) {
		return
	}
	if holdsNever(t) {
		r.at(e, dynMessage(e, t))
	}
}

// refuseInside refuses the members of a list literal e, the keys and
// values of a map literal, or what e stands for when the tracer follows
// it, and reports whether e is one of those.
func (r *refuser) refuseInside(e celast.Expr) bool {
	if e.Kind() == celast.ListKind {
		for _, el := range e.AsList().Elements() {
			r.refuse(el)
		}
		return true
	}
	if e.Kind() == celast.MapKind {
		for _, entry := range e.AsMap().Entries() {
			r.refuse(entry.AsMapEntry().Key())
			r.refuse(entry.AsMapEntry().Value())
		}
		return true
	}
	to, ok := r.follow(e)
	if !ok {
		return false
	}
	for _, f := range to {
		r.refuse(f)
	}
	return true
}

// member refuses the members of e, the right side of in: those of a
// literal one by one, and any other by e's member type.
func (r *refuser) member(e celast.Expr) {
	if r.searched[e.ID()] {
		return
	}
	r.searched[e.ID()] = true
	r.visits++
	if to, ok := r.follow(e); ok {
		for _, f := range to {
			r.member(f)
		}
		return
	}
	r.members(e)
}

// members refuses the members of e, which the tracer does not follow: of
// a list literal, of a map literal's keys, or of any other e by its type.
func (r *refuser) members(e celast.Expr) {
	t := r.checked.GetType(e.ID())
	switch {
	case e.Kind() == celast.ListKind:
		for _, el := range e.AsList().Elements() {
			r.refuse(el)
		}
	case e.Kind() == celast.MapKind:
		for _, entry := range e.AsMap().Entries() {
			r.refuse(entry.AsMapEntry().Key())
		}
	case searchedNever(t):
		r.at(e, fmt.Sprintf("an expression of type %s is searched for %sit never holds one; build it of strings, such as with string()%s", cel.FormatCELType(t), dynValue, escapeValue))
	}
}

// searchedNever reports whether t is a list or a map whose members, or
// keys, are of a type a value of a map never equals.
func searchedNever(t *types.Type) bool {
	return (t.Kind() == types.ListKind || t.Kind() == types.MapKind) && holdsNever(t.Parameters()[0])
}

// holdsNever reports whether t is a type a value of a map never equals, or
// a list or map with members, keys or values of such a type.
func holdsNever(t *types.Type) bool {
	switch t.Kind() {
	case types.ListKind:
		return holdsNever(t.Parameters()[0])
	case types.MapKind:
		return holdsNever(t.Parameters()[0]) || holdsNever(t.Parameters()[1])
	default:
		return neverEqual(t)
	}
}

// holdsDyn reports whether a value of type t may be or hold a value of a
// map: t is dyn, or a list or map whose members are of such a type, as a
// map(string, dyn) and a list(map(string, dyn)) are.
func holdsDyn(t *types.Type) bool {
	switch t.Kind() {
	case types.DynKind:
		return true
	case types.ListKind:
		return holdsDyn(t.Parameters()[0])
	case types.MapKind:
		return holdsDyn(t.Parameters()[1])
	default:
		return false
	}
}

// neverEqual reports whether a value of type t never equals a map's value,
// which is always a string, a list or a map.
func neverEqual(t *types.Type) bool {
	switch t.Kind() {
	case types.BoolKind, types.IntKind, types.UintKind, types.DoubleKind, types.NullTypeKind,
		types.BytesKind, types.DurationKind, types.TimestampKind:
		return true
	default:
		return false
	}
}

// dynValue names the side a refusal compares with, and says why the two
// never meet; escape and escapeValue are the way out, for == and for in.
const (
	dynValue    = "a value CEL types dyn, such as one from a map; a map's scalars are always strings, so "
	escape      = "; if the other side does not come from a map, wrap it in dyn()"
	escapeValue = "; if the value does not come from a map, wrap it in dyn()"
)

// dynMessage is the refusal of e, of type t, compared with a value CEL
// types dyn. A bool, number or null literal is named by its value, any
// other expression by its type; a list or map by what its members are.
func dynMessage(e celast.Expr, t *types.Type) string {
	subject := "an expression of type " + cel.FormatCELType(t)
	never, hint := typeHint(t)
	if e.Kind() == celast.LiteralKind {
		subject, hint = literalSubject(e.AsLiteral(), subject, hint)
	}
	return subject + " is compared with " + dynValue + never + "; " + hint + escape
}

// typeHint is why a value of type t and a map's value never meet, and the
// hint that says what to compare with instead.
func typeHint(t *types.Type) (string, string) {
	never := "the two are never equal"
	switch t.Kind() {
	case types.BoolKind:
		return never, "compare with the string 'true' or 'false'"
	case types.NullTypeKind:
		return never, "a mapping holds null as the string 'null', so compare with 'null'"
	case types.IntKind, types.UintKind, types.DoubleKind:
		return never, "compare with a string, or convert the value with int(), uint() or double()"
	case types.ListKind, types.MapKind:
		return "its members never equal a map's, and the two are equal only when both are empty", "build it of strings, such as with string()"
	default:
		return never, fmt.Sprintf("convert the value with %s()", cel.FormatCELType(t))
	}
}

// literalSubject names a bool, null or number literal v by its value, with
// the hint for it; for any other v it keeps subject and hint.
func literalSubject(v ref.Val, subject, hint string) (string, string) {
	switch v := v.(type) {
	case types.Bool:
		return fmt.Sprintf("the bool %t", bool(v)), fmt.Sprintf("compare with the string '%t'", bool(v))
	case types.Null:
		return "null", hint
	case types.Int, types.Uint, types.Double:
		text := numberText(v)
		return "the number " + text, fmt.Sprintf("compare with the string '%s', or convert the value with int(), uint() or double()", text)
	}
	return subject, hint
}

// numberText is the number literal v as the expression's author reads it.
func numberText(v ref.Val) string {
	switch n := v.(type) {
	case types.Int:
		return strconv.FormatInt(int64(n), 10)
	case types.Uint:
		return strconv.FormatUint(uint64(n), 10)
	case types.Double:
		return strconv.FormatFloat(float64(n), 'g', -1, 64)
	}
	return ""
}

// The names of the hidden function and variable noteOperands adds. A name
// that starts with @ cannot be written in an expression.
const (
	noteFunction   = "@errata_note"
	noteOverload   = "errata_note"
	memberFunction = "@errata_member"
	memberOverload = "errata_member"
	logVariable    = "@errata_log"
)

// noteCost charges a note nothing, so the cost limit counts the
// expression's own work. Reading the log variable still costs 1 per note.
var noteCost = cost.OverloadTracker(noteOverload, func([]ref.Val, ref.Val) *uint64 {
	var zero uint64
	return &zero
})

// memberCost charges a member's note nothing, as noteCost does: it takes
// the place of the note its operand would have had, so an expression costs
// the same with it as without.
var memberCost = cost.OverloadTracker(memberOverload, func([]ref.Val, ref.Val) *uint64 {
	var zero uint64
	return &zero
})

// logType is the CEL type of the per-evaluation errorLog.
var logType = types.NewOpaqueType("errata.log")

// noting declares the function and the variable noteOperands uses.
func noting() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Variable(logVariable, logType),
		cel.Function(noteFunction,
			// The operand is dyn so that a non-bool, which an operand typed dyn
			// can be at runtime, reaches the note instead of failing its
			// overload, and is logged.
			cel.Overload(noteOverload, []*cel.Type{cel.DynType, logType}, cel.BoolType,
				cel.OverloadIsNonStrict(),
				cel.BinaryBinding(func(value, log ref.Val) ref.Val {
					if l, ok := log.(*errorLog); ok {
						l.note(value)
					}
					return value
				}))),
		// The note of the predicate of an assert's top level all, which
		// also counts the members and keeps where it was false.
		cel.Function(memberFunction,
			cel.Overload(memberOverload, []*cel.Type{cel.DynType, logType}, cel.BoolType,
				cel.OverloadIsNonStrict(),
				cel.BinaryBinding(func(value, log ref.Val) ref.Val {
					if l, ok := log.(*errorLog); ok {
						l.member(value)
					}
					return value
				}))),
	}
}

// noteOperands rewrites every operand x of && and || as @errata_note(x, log),
// which returns x unchanged and records it in the evaluation's log when it is
// an error. CEL's && and || absorb an error when the other operand decides
// the result, and exists and all are built from them; the log keeps that
// error, so the rule is unknown however the operators decided. Short circuit
// evaluation is unchanged: an operand that does not run is not an error, so
// size(v) > 0 && int(v[0]) > 0 is false, not unknown, when v is empty.
// When the expression's value is an all over one of extractors (topAll),
// its predicate gets @errata_member in place of the note, which notes it
// the same way and also keeps the members it was false for.
func noteOperands(env *cel.Env, checked *cel.Ast, extractors []string) (*cel.Ast, error) {
	n := operandNoter{}
	if top, _, ok := topAll(checked.NativeRep().Expr(), extractors); ok {
		n.step, n.marked = top.LoopStep().ID(), true
	}
	optimizer, err := cel.NewStaticOptimizer(n)
	if err != nil {
		return nil, err
	}
	noted, issues := optimizer.Optimize(env, checked)
	return noted, issues.Err()
}

// operandNoter is the optimizer noteOperands runs. When marked, step is
// the ID of the step of the top level all, whose second operand is the
// predicate. The optimizer copies the AST and keeps its IDs.
type operandNoter struct {
	step   int64
	marked bool
}

func (n operandNoter) Optimize(ctx *cel.OptimizerContext, a *celast.AST) *celast.AST {
	// Post order, so an operand that is itself && or || is rewritten before
	// it moves under its note.
	celast.PostOrderVisit(a.Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if e.Kind() == celast.ComprehensionKind {
			everyMember(ctx, e.AsComprehension())
			return
		}
		if e.Kind() != celast.CallKind {
			return
		}
		if fn := e.AsCall().FunctionName(); fn != operators.LogicalAnd && fn != operators.LogicalOr {
			return
		}
		for i, operand := range e.AsCall().Args() {
			moved := ctx.NewIdent(logVariable) // a node with a new id, given the operand's content
			moved.SetKindCase(operand)
			operand.SetKindCase(ctx.NewCall(n.noteOf(e.ID(), i), moved, ctx.NewIdent(logVariable)))
		}
	}))
	return a
}

// noteOf is the function that notes operand i of the && or || call id:
// @errata_member for the predicate of the top level all, the note
// otherwise.
func (n operandNoter) noteOf(id int64, i int) string {
	if n.marked && id == n.step && i == 1 {
		return memberFunction
	}
	return noteFunction
}

// topPopulation is what the all whose value e is runs over (topAll), or
// nil when e is no such all.
func topPopulation(e celast.Expr, extractors []string) *population {
	if _, p, ok := topAll(e, extractors); ok {
		return &p
	}
	return nil
}

// topAll is the all whose value e is, through any cel.bind around it, and
// the population it runs over, when that is a rule's extractor, as x or
// by_file(x), that no such cel.bind names again. ok is false for any other
// expression. The macro writes x.all(v, p) as a comprehension that starts
// at true, goes on while the result is not false, and steps as
// result && p, so the step's second operand is p.
func topAll(e celast.Expr, extractors []string) (c celast.ComprehensionExpr, p population, ok bool) {
	rebound := map[string]bool{}
	for e.Kind() == celast.ComprehensionKind && isBind(e.AsComprehension()) {
		rebound[e.AsComprehension().AccuVar()] = true
		e = e.AsComprehension().Result()
	}
	if e.Kind() != celast.ComprehensionKind || !isAll(e.AsComprehension()) {
		return nil, population{}, false
	}
	c = e.AsComprehension()
	over := c.IterRange()
	if over.Kind() != celast.IdentKind || rebound[over.AsIdent()] {
		return nil, population{}, false
	}
	name, grouped := strings.CutPrefix(over.AsIdent(), byFilePrefix)
	name, hosts := strings.CutPrefix(name, byHostPrefix)
	if !slices.Contains(extractors, name) {
		return nil, population{}, false
	}
	return c, population{extractor: name, byFile: grouped, byHost: hosts}, true
}

// isBind reports whether c is cel.bind(name, value, result) as the
// bindings macro writes it: over an empty list, never looping, with the
// value as its initial result.
func isBind(c celast.ComprehensionExpr) bool {
	r, cond := c.IterRange(), c.LoopCondition()
	return r.Kind() == celast.ListKind && len(r.AsList().Elements()) == 0 &&
		cond.Kind() == celast.LiteralKind && cond.AsLiteral() == types.False
}

// isAll reports whether c is x.all(v, p) as the macro writes it, a
// comprehension of one variable whose result starts at true, steps as
// result && p while it is not false, and is the value.
func isAll(c celast.ComprehensionExpr) bool {
	init, cond, step := c.AccuInit(), c.LoopCondition(), c.LoopStep()
	return c.IterVar2() == "" &&
		init.Kind() == celast.LiteralKind && init.AsLiteral() == types.True &&
		isCall(cond, operators.NotStrictlyFalse, 1) && isIdent(cond.AsCall().Args()[0], c.AccuVar()) &&
		isCall(step, operators.LogicalAnd, 2) && isIdent(step.AsCall().Args()[0], c.AccuVar()) &&
		isIdent(c.Result(), c.AccuVar())
}

// isCall reports whether e calls fn with n arguments.
func isCall(e celast.Expr, fn string, n int) bool {
	return e.Kind() == celast.CallKind && e.AsCall().FunctionName() == fn && len(e.AsCall().Args()) == n
}

// isIdent reports whether e is the name given.
func isIdent(e celast.Expr, name string) bool {
	return e.Kind() == celast.IdentKind && e.AsIdent() == name
}

// everyMember makes exists and all evaluate every member, so whether an
// error in one member makes the rule unknown does not depend on the order
// of the values. The macros stop at the first member that decides: their
// loop condition is @not_strictly_false(...) of the result so far, and their
// step is result || pred or result && pred, which skips pred once the result
// is decided. The condition becomes true and the step pred || result, so
// pred runs for every member and gives the same verdict. exists_one, map and
// filter already run every member.
func everyMember(ctx *cel.OptimizerContext, c celast.ComprehensionExpr) {
	cond, step := c.LoopCondition(), c.LoopStep()
	if cond.Kind() != celast.CallKind || cond.AsCall().FunctionName() != operators.NotStrictlyFalse || step.Kind() != celast.CallKind {
		return
	}
	args := step.AsCall().Args()
	if fn := step.AsCall().FunctionName(); (fn != operators.LogicalAnd && fn != operators.LogicalOr) || len(args) != 2 {
		return
	}
	cond.SetKindCase(ctx.NewLiteral(types.True))
	held := ctx.NewIdent(logVariable) // a node with a new id, to hold one operand while they swap
	held.SetKindCase(args[0])
	args[0].SetKindCase(args[1])
	args[1].SetKindCase(held)
}

// errorLog keeps the first error an evaluation's notes saw. It is the value
// of the hidden log variable, one per evaluation, and carries the
// evaluation's context to the helpers that look at it.
type errorLog struct {
	first *types.Err
	// members counts the members the predicate of a top level all ran on,
	// and offenders holds the position of each it was false for, in that
	// order (@errata_member).
	members   int
	offenders []int
	ctx       context.Context
	// patterns are the entries renovate_match compiled in the evaluation.
	patterns patternCache
	// cost is what the last renovate_match call costs, which its binding
	// priced from the work it did, for the cost tracker.
	cost uint64
}

// context is the evaluation's context, or the background where Eval set
// none.
func (l *errorLog) context() context.Context {
	if l.ctx == nil {
		return context.Background()
	}
	return l.ctx
}

// note logs v when it is an error, or not a bool, which && and || would
// treat as an error and absorb. An unknown, which only falseWithout's
// evaluation gives, is no error: && and || keep it unless the other
// operand decides.
func (l *errorLog) note(v ref.Val) {
	if l.first != nil {
		return
	}
	switch v := v.(type) {
	case types.Bool, *types.Unknown:
	case *types.Err:
		l.first = v
	default:
		l.first = types.NewErr("&& and || need a bool and got a %s", v.Type().TypeName()).(*types.Err)
	}
}

// member notes v, the predicate of a top level all for its next member,
// and keeps that member's position when v is false.
func (l *errorLog) member(v ref.Val) {
	l.note(v)
	if v == types.False {
		l.offenders = append(l.offenders, l.members)
	}
	l.members++
}

func (l *errorLog) ConvertToNative(reflect.Type) (any, error) {
	return nil, errors.New("the evaluation log has no native form")
}
func (l *errorLog) ConvertToType(ref.Type) ref.Val {
	return types.NewErr("the evaluation log converts to no type")
}
func (l *errorLog) Equal(other ref.Val) ref.Val { return types.Bool(other == ref.Val(l)) }
func (l *errorLog) Type() ref.Type              { return logType }
func (l *errorLog) Value() any                  { return l }

// free returns the names the expression reads that no comprehension binds.
// An extractor named like a macro's variable, as in [1].all(w, w > 0), is
// not used where that variable is.
func free(checked *celast.AST) map[string]bool {
	names := map[string]bool{}
	for _, id := range celast.MatchDescendants(celast.NavigateAST(checked), celast.KindMatcher(celast.IdentKind)) {
		if !bound(id, id.AsIdent()) {
			names[id.AsIdent()] = true
		}
	}
	return names
}

// bound reports whether a comprehension around e binds name where e is: in
// its condition, step or result, and not in the range or the initial value.
func bound(e celast.NavigableExpr, name string) bool {
	_, ok := binder(e, name)
	return ok
}

// binder is the innermost comprehension around e that binds name where e
// is, as bound tests it.
func binder(e celast.NavigableExpr, name string) (celast.ComprehensionExpr, bool) {
	child := e
	for parent, ok := e.Parent(); ok; parent, ok = parent.Parent() {
		if parent.Kind() == celast.ComprehensionKind {
			c := parent.AsComprehension()
			binds := name == c.IterVar() || name == c.IterVar2() || name == c.AccuVar()
			if binds && child.ID() != c.IterRange().ID() && child.ID() != c.AccuInit().ID() {
				return c, true
			}
		}
		child = parent
	}
	return nil, false
}

// depthMessage replaces both of the parser's depth errors. One names the
// limit and the other does not, and neither says what counts as a level.
var depthMessage = fmt.Sprintf("the expression nests deeper than %d levels (each term of a + chain, each ?: and each .call is a level)", MaxDepth)

// parserMessage is CEL's message for a load error, with the depth errors
// replaced and the container CEL names, which assert never sets, left out.
func parserMessage(msg string) string {
	if msg == "max recursion depth exceeded" || strings.HasPrefix(msg, "expression recursion limit exceeded") {
		return depthMessage
	}
	return strings.TrimSuffix(msg, " (in container '')")
}

// located is a load error for expr at loc: the message, then the line of the
// expression with a caret under the column. An error with no place in the
// source, such as a parser limit, is the message alone.
func located(expr string, loc common.Location, msg string) error {
	line, col := loc.Line(), loc.Column()
	if line < 1 {
		return fmt.Errorf("assert: %s", msg)
	}
	lines := strings.Split(expr, "\n")
	text := ""
	if line >= 1 && line <= len(lines) {
		text = strings.ReplaceAll(strings.TrimRight(lines[line-1], "\r"), "\t", " ")
	}
	col = max(0, min(col, utf8.RuneCountInString(text)))
	return fmt.Errorf("assert: %s, at line %d column %d of the expression:\n    %s\n    %s^", msg, line, col+1, text, strings.Repeat(" ", col))
}

// assertion is a compiled assert. It implements check.Assertion.
type assertion struct {
	program cel.Program
	limits  limits
	// grouped are the extractors the expression reads by_file of, and
	// byHost those it reads by_host of.
	grouped, byHost []string
	// maps are the extractors it reads as lists of maps.
	maps []string
	// top is what the all the expression's value is runs over, nil when
	// the value is no such all (topAll).
	top *population
}

// population is what an assert's top level all runs over: the values of
// extractor, or with byFile the files of its values, as by_file groups
// them, or with byHost their hosts, as by_host does.
type population struct {
	extractor      string
	byFile, byHost bool
}

// offending is a false top level all's account of its members: what it
// ran over, how many members its predicate ran on, and the position of
// each it was false for, in the order the all ran them.
type offending struct {
	population
	members   int
	offenders []int
}

// evalOffending is Eval, with the account of a top level all when the
// expression is one and is false; nil otherwise. The all runs every
// member (everyMember) and an error in any makes the rule unknown, so on a
// false result the predicate gave a bool for every member, and the
// members it gave false for are those that made the all false.
func (a *assertion) evalOffending(parent context.Context, extracted []check.Extracted) (bool, *offending, error) {
	log := &errorLog{}
	holds, err := a.evaluate(parent, extracted, log)
	if err != nil || holds || a.top == nil {
		return holds, nil, err
	}
	return false, &offending{population: *a.top, members: log.members, offenders: log.offenders}, nil
}

type outcome struct {
	value ref.Val
	err   error
}

// Eval evaluates the compiled expression under the cost limit and the
// timeout. CEL looks at the context every interruptEvery comprehension steps,
// and Eval waits a grace after the timeout for that look, so a step must be
// short. Every helper reads an argument of at most MaxArgument bytes. The
// strings extension's functions are linear in what they read, and a search
// compares at most 10 pairs of code points for each unit of the cost limit.
// charAt, substring, indexOf and lastIndexOf copy what they read into code
// points, 4 bytes each, so at most 40 MB under CostLimit, and every result
// is at most MaxBuilt bytes. A refused call costs what its arguments would,
// so the cost limit bounds refusals as it bounds calls.
//
// renovate_match is the longest call, so a step of many of them is not
// short. CEL checks the cost limit after each call, and the cost charges a
// glob's compile and match and a regex's match, whose program is bounded
// (renovateWork.cost, maxRegexInsts), so the limit stops such a step after
// at most about 5 s of work (ADR 0014 has the measurements;
// renovateStepDivisor). Each call also looks at ctx through the log
// (renovateThroughLog), so a step that runs past the timeout ends within one
// regex match, at most about 120 ms.
//
// An evaluation that does not look within the grace, such as one in a call
// that does not return, keeps its goroutine until it ends; Eval returns
// without it and the run goes on. An error that && or || absorbed is still
// the result.
func (a *assertion) Eval(parent context.Context, extracted []check.Extracted) (bool, error) {
	return a.evaluate(parent, extracted, &errorLog{})
}

// evaluate is Eval with the evaluation's log given, for a caller that
// reads what the log kept.
func (a *assertion) evaluate(parent context.Context, extracted []check.Extracted, log *errorLog) (bool, error) {
	vars, err := a.bindings(extracted)
	if err != nil {
		return false, err
	}
	v, err := a.value(parent, vars, log)
	if err != nil {
		return false, err
	}
	result, ok := v.Value().(bool)
	if !ok {
		return false, fmt.Errorf("the expression gave %v, not a bool", v)
	}
	return result, nil
}

// falseWithout reports whether the expression is false over extracted with
// the values of the extractors aside names set aside: CEL evaluates it with
// each of them, and its by_file, unknown. && and || decide on one operand
// whatever the other is, so a false it gives is one the other extractors'
// values decide alone. A value the unknown ones decide is unknown, and an
// evaluation that fails is not false either.
func (a *assertion) falseWithout(parent context.Context, extracted []check.Extracted, aside []string) bool {
	vars, err := a.bindings(extracted)
	if err != nil {
		return false
	}
	unknown := make([]*cel.AttributePatternType, 0, 3*len(aside))
	for _, name := range aside {
		unknown = append(unknown, cel.AttributePattern(name), cel.AttributePattern(byFilePrefix+name), cel.AttributePattern(byHostPrefix+name))
	}
	v, err := a.value(parent, vars, &errorLog{}, unknown...)
	return err == nil && v == types.False
}

// value is the expression's value over vars, with the variables unknown
// matches unknown, under the cost limit and the timeout, with log as the
// evaluation's log; or why it decided nothing.
func (a *assertion) value(parent context.Context, vars map[string]any, log *errorLog, unknown ...*cel.AttributePatternType) (ref.Val, error) {
	vars[logVariable] = log
	in, err := cel.PartialVars(vars, unknown...)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, a.limits.timeout)
	defer cancel()
	log.ctx = ctx
	o, finished := a.run(ctx, in)
	if !finished {
		return nil, a.stopped(parent, nil)
	}
	if err := a.failure(parent, ctx, o, log); err != nil {
		return nil, err
	}
	return o.value, nil
}

// bindings is the variables the expression reads over extracted: each
// extractor's list, an empty one for a list of maps none came for, and the
// by_file grouping of each extractor the expression groups.
func (a *assertion) bindings(extracted []check.Extracted) (map[string]any, error) {
	vars := map[string]any{}
	members := make(map[string][]filed, len(extracted))
	for _, name := range a.maps {
		// A list of maps none came for is empty.
		vars[name] = types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{})
	}
	for _, x := range extracted {
		whole := slices.Contains(a.maps, x.Extractor)
		if n := countData(x.Values); whole && n != len(x.Values) {
			return nil, fmt.Errorf("extractor %q: %d maps came with %d files, so the values are not whole", x.Extractor, n, len(x.Values))
		}
		vars[x.Extractor], members[x.Extractor] = listOf(x.Values, whole)
	}
	for _, name := range a.grouped {
		vars[byFilePrefix+name] = groupBy(members[name], func(f filed) string { return f.file })
	}
	for _, name := range a.byHost {
		vars[byHostPrefix+name] = groupBy(members[name], func(f filed) string { return f.host })
	}
	return vars, nil
}

// listOf is values as the expression reads them, their texts or, when
// whole, a CEL list of each value whole, with each member and its file.
func listOf(values []check.Value, whole bool) (any, []filed) {
	texts := make([]string, len(values))
	list := make([]ref.Val, len(values))
	each := make([]filed, len(values))
	for i, v := range values {
		texts[i], list[i] = v.Text, types.String(v.Text)
		if whole {
			list[i] = toCEL(v.Data)
		}
		each[i] = filed{file: v.At.File, host: v.Host, member: list[i]}
	}
	if whole {
		return types.NewRefValList(types.DefaultTypeAdapter, list), each
	}
	return texts, each
}

// run evaluates the program over vars, and waits a grace past ctx's end
// for it to return. finished is false when it did not return within it.
func (a *assertion) run(ctx context.Context, vars cel.Activation) (o outcome, finished bool) {
	done := make(chan outcome, 1)
	go func() {
		v, _, err := a.program.ContextEval(ctx, vars)
		done <- outcome{value: v, err: err}
	}()
	select {
	case o = <-done:
	case <-ctx.Done():
		select {
		case o = <-done:
		case <-time.After(a.limits.grace):
			return outcome{}, false
		}
	}
	return o, true
}

// failure is why an evaluation that returned o under ctx decided nothing,
// or nil when it gave a result.
func (a *assertion) failure(parent, ctx context.Context, o outcome, log *errorLog) error {
	var cancelled interpreter.EvalCancelledError
	switch {
	case errors.As(o.err, &cancelled) && cancelled.Cause == interpreter.CostLimitExceeded:
		return a.overCost(log)
	case errors.Is(o.err, interpreter.InterruptError{}):
		return a.stopped(parent, o.err)
	case ctx.Err() != nil:
		// It finished in the grace without looking at the context.
		return a.stopped(parent, nil)
	case o.err != nil:
		// An error result names its own cause, a panic's internal error
		// included; the log matters when the result was decided.
		return o.err
	case log.first != nil:
		return log.first
	}
	return nil
}

// overCost is the error of an evaluation the cost limit stopped, with the
// error that && or || absorbed before it when there was one, such as calls
// of entries renovate_match refuses, each charged for its parse. Both are
// what the author needs.
func (a *assertion) overCost(log *errorLog) error {
	if log.first != nil {
		return fmt.Errorf("the evaluation exceeded the cost limit of %d; before it, %w", a.limits.cost, *log.first)
	}
	return fmt.Errorf("the evaluation exceeded the cost limit of %d", a.limits.cost)
}

// filed is a member of an extractor's list in assert, with the file of
// the value it came from and the host it was read on.
type filed struct {
	file, host string
	member     ref.Val
}

// countData is how many of values come whole, with their Data.
func countData(values []check.Value) int {
	n := 0
	for _, v := range values {
		if v.Data != nil {
			n++
		}
	}
	return n
}

// groupBy is members grouped by the key of each, its file for by_file or
// its host for by_host, as a CEL map whose keys come in the order of each
// key's first member, so a comprehension over it, and the first error one
// meets, is the same on every run. Each member carries its own file and
// host, so none is grouped under a key that did not give it.
func groupBy(members []filed, key func(filed) string) ref.Val {
	groups := map[string][]ref.Val{}
	var order []string
	for _, f := range members {
		k := key(f)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], f.member)
	}
	m := map[ref.Val]ref.Val{}
	for k, group := range groups {
		m[types.String(k)] = types.NewRefValList(types.DefaultTypeAdapter, group)
	}
	return orderedMap{Mapper: types.NewRefValMap(types.DefaultTypeAdapter, m), keys: order}
}

// toCEL is d as CEL reads it: a scalar as a string, a sequence as a list,
// and a mapping as a map whose keys come in file order, so a comprehension
// over it, and the error it reports, is the same on every run.
func toCEL(d *check.Data) ref.Val {
	if d.Kind == check.DataScalar {
		return types.String(d.Text)
	}
	items := make([]ref.Val, len(d.Items))
	for i, it := range d.Items {
		items[i] = toCEL(it)
	}
	if d.Kind == check.DataList {
		return types.NewRefValList(types.DefaultTypeAdapter, items)
	}
	m := map[ref.Val]ref.Val{}
	for i, k := range d.Keys {
		m[types.String(k)] = items[i]
	}
	return orderedMap{Mapper: types.NewRefValMap(types.DefaultTypeAdapter, m), keys: d.Keys}
}

// orderedMap is a CEL map that iterates its keys in the order keys gives,
// where a Go map's order changes from run to run.
type orderedMap struct {
	traits.Mapper
	keys []string
}

func (m orderedMap) Iterator() traits.Iterator { return &keyIterator{keys: m.keys} }

// keyIterator yields an orderedMap's keys in order: keys holds those not
// yet yielded.
type keyIterator struct {
	keys []string
}

func (it *keyIterator) HasNext() ref.Val { return types.Bool(len(it.keys) != 0) }

func (it *keyIterator) Next() ref.Val {
	if len(it.keys) == 0 {
		return types.NewErr("the iterator has no key left")
	}
	key := it.keys[0]
	it.keys = it.keys[1:]
	return types.String(key)
}

func (it *keyIterator) ConvertToNative(reflect.Type) (any, error) {
	return nil, errors.New("an iterator has no native form")
}
func (it *keyIterator) ConvertToType(ref.Type) ref.Val {
	return types.NewErr("an iterator converts to no type")
}
func (it *keyIterator) Equal(ref.Val) ref.Val { return types.False }
func (it *keyIterator) Type() ref.Type        { return types.IteratorType }
func (it *keyIterator) Value() any            { return it }

// stopped says why an evaluation stopped before it finished. cause is CEL's
// interruption when CEL saw the context end, and nil when Eval stopped
// waiting.
func (a *assertion) stopped(parent context.Context, cause error) error {
	if parent.Err() != nil {
		return &stopError{msg: fmt.Sprintf("cancelled: %v", context.Cause(parent)), cause: cause}
	}
	return &stopError{msg: fmt.Sprintf("the evaluation did not finish within the timeout of %s", a.limits.timeout), cause: cause}
}

// stopError is an evaluation that stopped early. Its message is the reason;
// it unwraps to CEL's interruption when there was one.
type stopError struct {
	msg   string
	cause error
}

func (e *stopError) Error() string { return e.msg }
func (e *stopError) Unwrap() error { return e.cause }
