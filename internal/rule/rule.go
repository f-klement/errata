// Package rule evaluates a rule: it runs the rule's extractors and tests the
// relation the rule states between their values, agree or assert. It fails
// closed, so a rule that could not compare anything is unknown and never true.
package rule

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/semver"
)

// Run evaluates the rule c against the repository at root. It has the
// signature of engine.Runner, so the engine dispatches to it as it does to the
// check protocol.
func Run(ctx context.Context, root string, c check.Check) (res check.Result) {
	start := time.Now()
	res.Check = c
	// res is a named result so this assignment reaches the caller.
	defer func() { res.Duration = time.Since(start) }()

	r := c.Rule()
	var h halt
	if strings.TrimSpace(r.Assert) != "" {
		res.Verdict, res.Message, res.Blamed, res.Extracted = assert(ctx, root, *r, &h)
	} else {
		res.Verdict, res.Message, res.Note, res.Blamed, res.Extracted = agree(ctx, root, *r, &h)
	}
	switch {
	case h.gap != "":
		// An extractor could not reach its live system, and no read of
		// another provider had a problem: the check is skipped (unreached).
		return check.Result{Check: c, Gap: h.gap}
	case h.refused != "":
		// The live system refuses what the repository would have it do:
		// the rule is false, whatever the others returned (check.Refused).
		return check.Result{Check: c, Verdict: check.VerdictFalse, Message: h.refused, Extracted: res.Extracted}
	}
	h.settle(ctx, *r, &res)
	if h.awaitsAlone(res.Verdict) {
		res.Awaits = check.AwaitsOf(ctx)
	}
	switch counted := check.LeftOutCount(res.Extracted); {
	case counted == "":
	case res.Message == "":
		res.Message = counted
	default:
		res.Message += "\n" + counted
	}
	return res
}

// firstValue blames the first value of the first extractor that returned
// one, or none: an assert that is not a top level all has no majority, so
// no value is more to blame than another (blameOf).
func firstValue(extracted []check.Extracted) *check.Blame {
	for i, x := range extracted {
		if len(x.Values) > 0 {
			return &check.Blame{Extractor: i}
		}
	}
	return nil
}

// count is n and noun, with an s for any n but one.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// extractAll runs the extractors names lists, in the order r.Order gives
// them: each after the extractors whose values it reads, and otherwise in
// the order of names. It returns what
// each one that did not fail returned, and a problem for each that failed,
// returned a not literal value while skip_not_literal does not list it, or
// found no value while allow_empty does not list it. An extractor that
// skip_not_literal lists has its not literal values left out, and one whose
// every value was left out found no value. cancelled is set when the context
// ended before an extractor ran or while one ran and failed, and when an
// extractor's system refused, which sets h to why (halt) and stops the run
// there. An extractor that could not reach its live system stops only the
// reads that need it (unreached), and cancelled is then set too: to the
// gaps, with h's gap, or to the problems and the gaps when a read of
// another provider had a problem.
func extractAll(ctx context.Context, root string, r check.Rule, names []string, h *halt) (extracted []check.Extracted, problems []string, cancelled string) {
	byName := make(map[string]check.NamedExtractor, len(r.Extractors))
	for _, e := range r.Extractors {
		byName[e.Name] = e
	}
	// The literal values each extractor that ran returned, for the
	// extractors that read them; one that failed has no entry.
	read := map[string][]check.Value{}
	var u unreached
	for _, name := range r.Order(names) {
		if ctx.Err() != nil {
			return extracted, problems, cancelMessage(ctx, fmt.Sprintf("extractor %q ran", name))
		}
		e := byName[name]
		if u.leaves(e) {
			continue
		}
		values, why, err := runExtractor(ctx, root, e, read)
		values, err = h.unsettled(e, values, err)
		if why := stopAfter(ctx, name, err, h); why != "" {
			return extracted, problems, why
		}
		if u.gapped(e, err) {
			continue
		}
		if err != nil {
			more, kept := failure(ctx, r, name, err, h)
			problems = append(problems, more...)
			u.failed(e, more)
			if !kept {
				continue
			}
		}
		x, more := keep(r, name, values, why)
		problems = append(problems, more...)
		u.failed(e, more)
		extracted = append(extracted, x)
		read[name] = literal(x.Values)
	}
	return extracted, problems, u.end(h, problems)
}

// failure is the problems of err, the error the extractor name of r
// returned, and whether r keeps what it read: it keeps the values of a
// check.Incomplete, which shows what it read while the part it could not
// read makes the rule unknown. Any other error is counted in h's
// awaiting when it awaits a reconciler (halt.await).
func failure(ctx context.Context, r check.Rule, name string, err error, h *halt) ([]string, bool) {
	if in := (*check.Incomplete)(nil); errors.As(err, &in) {
		return incompleteProblems(r, name, in), true
	}
	h.await(ctx, err)
	return []string{fmt.Sprintf("extractor %q: %v", name, err)}, false
}

// keep is what the extractor name of r returned, values, as the result
// shows it (notLiteralOf), and its problems: a not literal value
// skip_not_literal does not list, and no value found while allow_empty
// does not list it, with why, the reason the extractor gave.
func keep(r check.Rule, name string, values []check.Value, why string) (check.Extracted, []string) {
	var problems []string
	x, problem := notLiteralOf(r, name, values)
	if problem != "" {
		problems = append(problems, problem)
	}
	if problem := emptyProblem(r, x, why); problem != "" {
		problems = append(problems, problem)
	}
	return x, problems
}

// unreached is what a rule's reads met of live systems they could not
// reach (check.Unreached). A gap stops the reads of its provider and of
// the repository, and every read that needs the values of one not read,
// but the other providers' entries still read: a rule of several
// providers (ADR 0038) whose other side fails or finds no value is
// unknown, as a host list with a gap and a failed host is, and only a rule
// whose other providers' reads had no problem is skipped. A problem of the
// repository's read, or of a provider that gapped, makes no gap unknown,
// as when the first gap stopped the rule.
type unreached struct {
	// lines are the gaps as a message gives them, and whys as the skip
	// line does, in the order the reads met them.
	lines, whys []string
	// providers holds each provider that gapped, and unread each
	// extractor that gapped or was not read for it.
	providers, unread map[string]bool
	// failures are the providers of the reads that failed or found no
	// value (failed).
	failures []string
}

// leaves reports whether e is not read for a gap u met: its provider
// gapped, it reads the repository, or it reads the values of an extractor
// that was not read.
func (u *unreached) leaves(e check.NamedExtractor) bool {
	if len(u.lines) == 0 {
		return false
	}
	p := e.Description.Provider
	left := p == "" || u.providers[p] || slices.ContainsFunc(e.Description.Reads, func(n string) bool { return u.unread[n] })
	if left {
		u.unread[e.Name] = true
	}
	return left
}

// gapped reports whether err, what e returned, is a gap, which u keeps.
func (u *unreached) gapped(e check.NamedExtractor, err error) bool {
	gap := (*check.Unreached)(nil)
	if !errors.As(err, &gap) {
		return false
	}
	if u.providers == nil {
		u.providers, u.unread = map[string]bool{}, map[string]bool{}
	}
	u.lines = append(u.lines, fmt.Sprintf("extractor %q could not reach its system: %s", e.Name, gap.Gap))
	u.whys = append(u.whys, gap.Gap)
	u.providers[e.Description.Provider] = true
	u.unread[e.Name] = true
	return true
}

// failed keeps the provider of e when its read has problems: it failed,
// found no value allow_empty does not list, or returned a not literal value
// skip_not_literal does not list. Each makes the rule unknown without a
// gap, so each counts against one.
func (u *unreached) failed(e check.NamedExtractor, problems []string) {
	if len(problems) > 0 {
		u.failures = append(u.failures, e.Description.Provider)
	}
}

// end is why the rule stops on the gaps u met, "" when it met none. With
// no problem in a read of another provider the rule is skipped: h's gap names
// each gap. With one, it is unknown on problems and the gaps.
func (u *unreached) end(h *halt, problems []string) string {
	if len(u.lines) == 0 {
		return ""
	}
	elsewhere := slices.ContainsFunc(u.failures, func(p string) bool { return p != "" && !u.providers[p] })
	if elsewhere {
		return strings.Join(append(slices.Clone(problems), u.lines...), "\n")
	}
	h.gap = strings.Join(u.whys, "; and ")
	return strings.Join(u.lines, "\n")
}

// halt is why a rule's extractors stopped before the rule could compare
// them, when that decides the result alone: gap, why an extractor could
// not reach its live system (check.Unreached), or refused, the live
// system's refusal of what the repository would have it do
// (check.Refused).
type halt struct {
	gap, refused string
	// pending is the state of each extractor whose reconciler has not
	// settled what it read (check.Unsettled), in the order they ran. It
	// stops no run: the rule compares the values, and settle reads it.
	pending []unsettledState
	// aside is what settle may set aside of each such extractor, and of
	// each extractor that read the values of one, by its name.
	aside map[string]unsettledRead
	// problems is how many problems made the rule unknown before it
	// compared, and awaiting how many of them an extractor's
	// check.Awaiting gave; unknownAwaits is set when settle made the rule
	// unknown on drifts that each await their reconciler (awaitsAlone).
	problems, awaiting int
	unknownAwaits      bool
}

// await counts err, the error of an extractor, in h's awaiting when it is
// a check.Awaiting that names a reconciler and a commit, and tells the
// check of ctx what it awaits (check.Await). One that names neither waits
// on no one, and is a problem like any other.
func (h *halt) await(ctx context.Context, err error) {
	a := (*check.Awaiting)(nil)
	if errors.As(err, &a) && a.Awaited.Names() {
		check.Await(ctx, a.Awaited)
		h.awaiting++
	}
}

// awaitsAlone reports whether a rule of verdict, which h stopped or
// settled, is unknown only until reconcilers compare the checked commit:
// every problem that made it unknown is an extractor's check.Awaiting, or
// settle made it unknown on drifts that each await theirs. A rule unknown
// for any other reason, a cancelled run or a failed read among them, is
// final.
func (h *halt) awaitsAlone(verdict check.Verdict) bool {
	if verdict != check.VerdictUnknown {
		return false
	}
	return h.problems > 0 && h.awaiting == h.problems || h.unknownAwaits
}

// unsettledRead is what settle may set aside of one extractor's values:
// becomes, the furthest from false of their drifts (check.Drift); objects,
// the drift of each object the reconciler has not settled, by the file of
// its values, or nil to set every value aside at becomes; and kept, that
// the read holds an object whose drift is an erratum (check.Unsettled).
type unsettledRead struct {
	becomes check.Drift
	objects map[string]check.Drift
	kept    bool
}

// unsettled is the values the extractor e returned and its error, err,
// with a check.Unsettled taken out: its values become the extractor's, its
// state is put in h's pending and what settle may set aside of it in h's
// aside. An extractor that read the values of one in h's aside whose
// every object is unsettled goes in it too, whole, since its values came
// from an unsettled read; one whose every unsettled read it reads holds a
// settled object stays, as an erratum may have given its values.
func (h *halt) unsettled(e check.NamedExtractor, values []check.Value, err error) ([]check.Value, error) {
	if h.aside == nil {
		h.aside = map[string]unsettledRead{}
	}
	read, derived := h.reads(e)
	u := (*check.Unsettled)(nil)
	if !errors.As(err, &u) {
		if derived {
			h.aside[e.Name] = read
		}
		return values, err
	}
	h.pending = append(h.pending, unsettledState{e.Name, u.State, u.Becomes, u.Awaits})
	if derived {
		h.aside[e.Name] = unsettledRead{becomes: max(read.becomes, u.Becomes)}
	} else {
		h.aside[e.Name] = unsettledRead{becomes: u.Becomes, objects: u.Objects, kept: u.Settled}
	}
	return u.Values, nil
}

// reads is the whole read e is set aside as when it reads the values of an
// extractor in h's aside whose every object is unsettled, at the furthest
// drift of those it reads, and whether it reads one.
func (h *halt) reads(e check.NamedExtractor) (unsettledRead, bool) {
	var out unsettledRead
	derived := false
	for _, n := range e.Description.Reads {
		if a, ok := h.aside[n]; ok && !a.kept {
			out.becomes = max(out.becomes, a.becomes)
			derived = true
		}
	}
	return out, derived
}

// unsettledState is the state of one extractor's unsettled read, and
// becomes, the furthest from false of its objects' drifts.
type unsettledState struct {
	extractor, state string
	becomes          check.Drift
	awaits           bool
}

// lines are the lines of h's pending for a false that becomes becomes,
// each joined by sep. Each says why its extractor's drift is no erratum:
// its own drift, or becomes when that is nearer false, since an object
// whose drift is further from false than the verdict did not decide it.
func (h *halt) lines(becomes check.Drift, sep string) string {
	out := make([]string, len(h.pending))
	for i, p := range h.pending {
		out[i] = fmt.Sprintf("extractor %q read drift %s: %s", p.extractor, drifts[min(p.becomes, becomes)], p.state)
	}
	return strings.Join(out, sep)
}

// drifts say, in the line of each extractor that read unsettled values,
// why its drift is no erratum.
var drifts = map[check.Drift]string{
	check.DriftPending: "the reconciler has not settled",
	check.DriftSkipped: "this run cannot judge",
	check.DriftUnknown: "errata cannot judge",
}

// settle makes res, the result of r, pending when it is a live rule's
// false that rests on values whose drift the reconciler has not settled
// (ADR 0032), and a skip, with the lines as its gap, or an unknown when the
// drift it rests on is one the reconciler's state cannot judge (ADR 0034):
// what restsOn says. A false that the settled values give alone stays
// false, an erratum the reconciler will not repair. The reconciler's state
// goes first in a pending or unknown rule's message, then the rule's
// account of the values. A true or an unknown stays as it is, and so does
// a false of any other scope, since only a live rule reads a reconciler's
// state.
func (h *halt) settle(ctx context.Context, r check.Rule, res *check.Result) {
	if len(h.pending) == 0 || res.Verdict != check.VerdictFalse || res.Check.Scope != check.ScopeLive {
		return
	}
	becomes, unsettled := h.restsOn(ctx, r, res.Extracted)
	if !unsettled {
		return
	}
	switch becomes {
	case check.DriftSkipped:
		*res = check.Result{Check: res.Check, Gap: h.lines(becomes, "; ")}
		return
	case check.DriftUnknown:
		res.Verdict = check.VerdictUnknown
		h.unknownAwaits = h.unknownsAwait()
	default:
		res.Verdict = check.VerdictPending
	}
	res.Message = h.lines(becomes, "\n") + "\n" + res.Message
}

// unknownsAwait reports whether every unsettled read of h whose drift is
// unknown awaits its reconciler (check.Unsettled), and there is one.
func (h *halt) unknownsAwait() bool {
	n := 0
	for _, p := range h.pending {
		if p.becomes != check.DriftUnknown {
			continue
		}
		if !p.awaits {
			return false
		}
		n++
	}
	return n > 0
}

// restsOn is what r's false over extracted becomes, and whether it is
// anything but false. Each unsettled value has its object's drift, and the
// rule is judged as each object would be alone, then combined: a false the
// settled values give with every unsettled one set aside is false; else
// one they give with the unknown values kept is unknown; else one they
// give with the skipped values kept too is a skip; else it is pending. So
// a false rests on the drifts nearest false that give it, and an object
// that agrees, whatever its drift, decides nothing.
func (h *halt) restsOn(ctx context.Context, r check.Rule, extracted []check.Extracted) (check.Drift, bool) {
	switch {
	case falseAside(ctx, r, extracted, h.aside, check.DriftUnknown):
		return 0, false
	case falseAside(ctx, r, extracted, h.aside, check.DriftSkipped):
		return check.DriftUnknown, true
	case falseAside(ctx, r, extracted, h.aside, check.DriftPending):
		return check.DriftSkipped, true
	}
	return check.DriftPending, true
}

// falseAside reports whether r is false over extracted, what its
// extractors returned, with the unsettled values aside holds whose drift
// is at most upTo set aside. An agree sets aside each such value alone
// (keptAt) and compares the rest, so one left with no value or with one
// is not false. An assert is evaluated with each extractor whose values
// are all set aside unknown (falseWithout): CEL cannot set aside some of
// a list, so an extractor whose read holds a settled object stays whole.
// An assert this package did not compile cannot set values aside, and is
// not false so.
func falseAside(ctx context.Context, r check.Rule, extracted []check.Extracted, aside map[string]unsettledRead, upTo check.Drift) bool {
	if strings.TrimSpace(r.Assert) != "" {
		a, ok := r.Compiled.(*assertion)
		return ok && a.falseWithout(ctx, normalized(r, extracted), wholeAt(aside, upTo))
	}
	verdict, _, _, _ := compared(r, keptAt(r, extracted, aside, upTo), nil)
	return verdict == check.VerdictFalse
}

// wholeAt names each extractor of aside with no settled object whose
// furthest drift is at most upTo, sorted.
func wholeAt(aside map[string]unsettledRead, upTo check.Drift) []string {
	var out []string
	for name, a := range aside {
		if !a.kept && a.becomes <= upTo {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// keptAt is extracted with the values aside sets aside at upTo taken out:
// every value of an extractor aside holds whole at a drift of at most
// upTo, and each value of one judged by object whose object's drift is at
// most upTo. A value whose file aside does not name came from a settled
// object and stays.
func keptAt(r check.Rule, extracted []check.Extracted, aside map[string]unsettledRead, upTo check.Drift) []check.Extracted {
	out := make([]check.Extracted, 0, len(extracted))
	for _, x := range extracted {
		on, _, _ := r.AgreeOn(x.Extractor)
		a, ok := aside[on.Name]
		switch {
		case !ok:
			out = append(out, x)
		case a.objects == nil && a.becomes > upTo:
			out = append(out, x)
		case a.objects != nil:
			x.Values = slices.DeleteFunc(slices.Clone(x.Values), func(v check.Value) bool {
				d, unsettled := a.objects[v.At.File]
				return unsettled && d <= upTo
			})
			out = append(out, x)
		}
	}
	return out
}

// stopAfter is why the rule's extractors stop after name returned err, or
// "": errata's run ended while it ran, or its live system refused, which
// sets h's refused to the refusal. A gap stops only some (unreached).
func stopAfter(ctx context.Context, name string, err error, h *halt) string {
	if err != nil && ctx.Err() != nil {
		return cancelMessage(ctx, fmt.Sprintf("extractor %q finished", name))
	}
	if r := (*check.Refused)(nil); errors.As(err, &r) {
		h.refused = fmt.Sprintf("extractor %q: %s", name, r.Why)
		return h.refused
	}
	return ""
}

// cancelMessage is the message of a rule that errata's run stopped, as an
// interrupt does, before what happened, in the form a program check's
// message takes, with the context's cause.
func cancelMessage(ctx context.Context, what string) string {
	return fmt.Sprintf("cancelled: errata's run stopped before %s (%v)", what, context.Cause(ctx))
}

// runExtractor runs e (extractOne). An extractor that found no value
// returns none, with ": " and the reason it gave.
func runExtractor(ctx context.Context, root string, e check.NamedExtractor, read map[string][]check.Value) ([]check.Value, string, error) {
	values, err := extractOne(ctx, root, e, read)
	if none := (*check.NoValue)(nil); errors.As(err, &none) {
		return nil, ": " + none.Reason, nil
	}
	return values, "", err
}

// notLiteralOf is what the extractor name returned, as the result shows
// it. Its not literal values are left out when skip_not_literal lists it,
// and else are a problem, which it returns.
func notLiteralOf(r check.Rule, name string, values []check.Value) (check.Extracted, string) {
	x := check.Extracted{Extractor: name, Values: shown(r, values)}
	computed := slices.ContainsFunc(values, func(v check.Value) bool { return v.NotLiteral })
	switch {
	case computed && slices.Contains(r.SkipNotLiteral, name):
		x.Values, x.LeftOut = leaveOut(x.Values)
	case computed:
		return x, notLiteral(name, values)
	}
	return x, ""
}

// leaveOut splits values into the literal ones and those left out, each
// with its shown form, so a whole value kept beside one left out keeps it.
func leaveOut(values []check.Value) (kept, left []check.Value) {
	for _, v := range values {
		if v.NotLiteral {
			left = append(left, v)
		} else {
			kept = append(kept, v)
		}
	}
	return kept, left
}

// incompleteProblems are the problems of in, what the extractor name read
// of some parts and not the rest: each part it could not read, and each
// part it read that gave no value while the other parts gave some and
// allow_empty does not list it, as emptyProblem holds an extractor that
// found no value at all. When no part gave a value, emptyProblem says so
// alone.
func incompleteProblems(r check.Rule, name string, in *check.Incomplete) []string {
	var out []string
	if in.Why != "" {
		out = append(out, fmt.Sprintf("extractor %q: %s", name, in.Why))
	}
	if in.Empty != "" && len(in.Values) > 0 && !slices.Contains(r.AllowEmpty, name) {
		out = append(out, fmt.Sprintf("extractor %q found no value on %s", name, in.Empty))
	}
	return out
}

// emptyProblem is the problem of an extractor x that kept no value while
// allow_empty does not list it, or "". why is the reason it gave for
// finding none.
func emptyProblem(r check.Rule, x check.Extracted, why string) string {
	if len(x.Values) != 0 || slices.Contains(r.AllowEmpty, x.Extractor) {
		return ""
	}
	if len(x.LeftOut) > 0 {
		// The count line at the end of the message says how many.
		return fmt.Sprintf("extractor %q found no literal value", x.Extractor)
	}
	return fmt.Sprintf("extractor %q found no value%s", x.Extractor, why)
}

// shown is values with each one handed over whole given its Shown form, a
// copy when any is, so the extractor's own slice is left as it returned it.
func shown(r check.Rule, values []check.Value) []check.Value {
	if !slices.ContainsFunc(values, func(v check.Value) bool { return v.Data != nil }) {
		return values
	}
	out := slices.Clone(values)
	for i, v := range out {
		if v.Data != nil {
			out[i].Shown = normalizedData(r, v.Data).Show(check.ShownBytes)
		}
	}
	return out
}

// extractOne runs e with the values in read of each extractor its
// Description reads, and holds what it returns to the bounds (bounded).
// One it reads that has no entry in read failed, so e cannot run, and
// fails for it.
func extractOne(ctx context.Context, root string, e check.NamedExtractor, read map[string][]check.Value) ([]check.Value, error) {
	values, err := extractWith(ctx, root, e, read)
	u := (*check.Unsettled)(nil)
	in := (*check.Incomplete)(nil)
	switch {
	case errors.As(err, &u):
		// The values of an extractor whose reconciler has not settled
		// meet the bounds as any other's do.
		values, err = u.Values, nil
	case errors.As(err, &in):
		// So do those of a read that is missing a part.
		values, err = in.Values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := bounded(e.Description, values); err != nil {
		return nil, err
	}
	switch {
	case u != nil:
		return nil, u
	case in != nil:
		return values, in
	}
	return values, nil
}

// bounded refuses values past ADR 0003's bounds on what one extractor
// returns: more than check.MaxValues nodes, more bytes in all than d's
// max_bytes, or a value boundedValue refuses. Each reader checks the first
// two as it reads and stops early; this is the check every extractor's
// values meet, a plugin's too, whatever its reader did.
//
// git allows a newline in a file's path, and the text report prints a
// location as it is, so a file named in a pull request could print a line
// that reads as an erratum or a verdict of its own. Such a path is refused,
// not quoted in every report, in three places: core.CheckSource refuses it
// in a config's file: at load, core's Files.List refuses a tracked path
// that a glob matches before any reader opens it or names it in an error,
// and this check refuses it in a value's location, whatever reader or
// plugin returned the value.
func bounded(d check.Description, values []check.Value) error {
	limit := d.Bytes()
	nodes, bytes := 0, int64(0)
	for _, v := range values {
		n, b := v.Size()
		if nodes += n; nodes > check.MaxValues {
			return fmt.Errorf("it returned more than %d values, the limit on an extractor's values, each node of a mapping one", check.MaxValues)
		}
		if bytes += b; bytes > limit {
			return fmt.Errorf("its values hold more than %d bytes in all, the extractor's max_bytes; set max_bytes: higher", limit)
		}
		if err := boundedValue(v); err != nil {
			return err
		}
	}
	return nil
}

// boundedValue refuses a value at a location that names no path inside the
// repository (check.Location.Inside), a value at a path that holds a control
// character, a direction control or a line or paragraph separator
// (check.HoldsControl), a value handed over whole whose Text, which a message
// quotes, holds more than check.MaxShown bytes, and a value whose Shown the
// extractor set, since only the rule sets Shown and a report writes it as it
// is.
func boundedValue(v check.Value) error {
	if v.At.OutsideOnWindows() {
		return fmt.Errorf("it returned a value at %s, which is absolute, names a drive or climbs out where a backslash separates names, as on Windows, so it is refused on every OS", newQuoter(nil).quote(v.At.File))
	}
	if !v.At.Inside() {
		return fmt.Errorf("it returned a value at %s, which is no path inside the repository", newQuoter(nil).quote(v.At.File))
	}
	if check.HoldsControl(v.At.File) {
		return fmt.Errorf("it returned a value at %s, a path that holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on", newQuoter(nil).quote(v.At.File))
	}
	if v.Data != nil && len(v.Text) > check.MaxShown {
		return fmt.Errorf("it returned a value handed over whole at %s whose text holds %d bytes, over the %d a whole value shows", newQuoter(nil).quote(v.At.String()), len(v.Text), check.MaxShown)
	}
	if v.Shown != "" {
		return fmt.Errorf("it returned a value at %s with its shown form set, which only the rule sets", newQuoter(nil).quote(v.At.String()))
	}
	return nil
}

// extractWith is what e returns given the values in read of each extractor its
// Description reads.
func extractWith(ctx context.Context, root string, e check.NamedExtractor, read map[string][]check.Value) ([]check.Value, error) {
	values := make(map[string][]check.Value, len(e.Description.Reads))
	for _, n := range e.Description.Reads {
		got, ran := read[n]
		if !ran {
			return nil, fmt.Errorf("it reads the values of extractor %q, which could not be read", n)
		}
		values[n] = got
	}
	// A live entry finds its recorded reply on a witness by its name
	// (check.ReplyDir), and a record files the reply under it.
	return e.Extractor.ExtractWith(check.WithEntry(ctx, e.Name), root, values)
}

// literal is values without the not literal ones, which a rule never
// compares, so an extractor that reads values is not given them either.
func literal(values []check.Value) []check.Value {
	out := make([]check.Value, 0, len(values))
	for _, v := range values {
		if !v.NotLiteral {
			out = append(out, v)
		}
	}
	return out
}

// notLiteral is the problem of an extractor that returned not literal values
// while skip_not_literal does not list it: each such value, with the place
// it was found. The file only computes such a value, so comparing its text
// would test what the file wrote rather than what it means. A value whose
// reader names another cause (Value.NotLiteralWhy) has it after its
// place, and the message then names the cause of each value there.
func notLiteral(name string, values []check.Value) string {
	var computed []check.Value
	var texts []string
	why := false
	for _, v := range values {
		if v.NotLiteral {
			computed = append(computed, v)
			texts = append(texts, v.Text)
			why = why || v.NotLiteralWhy != ""
		}
	}
	since := ", since the file only computes such a value"
	if why {
		since = ""
	}
	q := newQuoter(texts)
	var b strings.Builder
	fmt.Fprintf(&b, "extractor %q returned %s, which a rule does not compare as text%s; list %q in skip_not_literal to leave such values out",
		name, count(len(computed), "not literal value"), since, name)
	for _, v := range computed {
		fmt.Fprintf(&b, "\n  %s at %s%s%s", q.quote(v.Text), v.At, v.Notes(), whyNote(v, why))
	}
	return b.String()
}

// whyNote is what the not literal message writes after v's place when
// some value names its cause (why): v's own cause, or that the file
// computes it.
func whyNote(v check.Value, why bool) string {
	switch {
	case v.NotLiteralWhy != "":
		return ": " + v.NotLiteralWhy
	case why:
		return ": the file only computes it"
	}
	return ""
}

// assert runs every extractor, in name order but each after the extractors
// it reads (check.Rule.Order), and evaluates the compiled
// expression over their normalised values. An extractor that fails, returns
// a not literal value while skip_not_literal does not list it, or finds no
// value or a field no record holds while allow_empty does not list it,
// makes the rule unknown before CEL runs; so does an evaluation that cannot
// decide. A false assert blames a value (blameOf).
func assert(ctx context.Context, root string, r check.Rule, h *halt) (check.Verdict, string, *check.Blame, []check.Extracted) {
	if r.Compiled == nil {
		return check.VerdictUnknown, "assert: the expression was not compiled at load, so it cannot run", nil, nil
	}
	names := make([]string, len(r.Extractors))
	for i, e := range r.Extractors {
		names[i] = e.Name
	}
	extracted, problems, cancelled := extractAll(ctx, root, r, names, h)
	problems = append(problems, fieldsNoneHolds(r, extracted)...)
	switch {
	case cancelled != "":
		return check.VerdictUnknown, cancelled, nil, extracted
	case len(problems) > 0:
		h.problems = len(problems)
		return check.VerdictUnknown, strings.Join(problems, "\n"), nil, extracted
	}
	verdict, message, blamed := evaluate(ctx, r, extracted)
	return verdict, message, blamed, extracted
}

// evaluate is the verdict of r's compiled expression over what its
// extractors returned, its message and the value a false assert blames.
// An evaluation that fails because errata's run was cancelled says so.
func evaluate(ctx context.Context, r check.Rule, extracted []check.Extracted) (check.Verdict, string, *check.Blame) {
	holds, off, err := evalAssert(ctx, r, normalized(r, extracted))
	switch {
	case err != nil && ctx.Err() != nil:
		return check.VerdictUnknown, cancelMessage(ctx, "the assert finished"), nil
	case err != nil:
		return check.VerdictUnknown, "assert: " + err.Error() + "\n" + saw(r, extracted), nil
	case holds:
		return check.VerdictTrue, "", nil
	default:
		return check.VerdictFalse, "assert: the expression is false\n" + sawFalse(r, extracted, off, check.AllValues(ctx)), blameOf(extracted, off)
	}
}

// blameOf is the value a false assert blames: for a top level all the
// first value its message shows, the first in the order of the extractors
// and their values that belongs to a member the all found false; for any
// other assert, or an account that does not match extracted, the first
// value (firstValue).
func blameOf(extracted []check.Extracted, off *offending) *check.Blame {
	if shown, _, ok := offenders(extracted, off); ok {
		for i, x := range extracted {
			for j := range x.Values {
				if shown(i, j) {
					return &check.Blame{Extractor: i, Value: j}
				}
			}
		}
	}
	return firstValue(extracted)
}

// evalAssert evaluates r's compiled assert over extracted, with the account
// of its top level all when the assert is one this package compiled.
func evalAssert(ctx context.Context, r check.Rule, extracted []check.Extracted) (bool, *offending, error) {
	if a, ok := r.Compiled.(*assertion); ok {
		return a.evalOffending(ctx, extracted)
	}
	holds, err := r.Compiled.Eval(ctx, extracted)
	return holds, nil, err
}

// normalized is extracted with r's normalize applied to each value's text
// and to every scalar of a value handed over whole, as assert evaluates
// them. extracted is not changed.
func normalized(r check.Rule, extracted []check.Extracted) []check.Extracted {
	out := make([]check.Extracted, len(extracted))
	for i, x := range extracted {
		values := make([]check.Value, len(x.Values))
		for j, v := range x.Values {
			v.Text = r.Normalized(v.Text)
			if v.Data != nil {
				v.Data = normalizedData(r, v.Data)
			}
			values[j] = v
		}
		out[i] = check.Extracted{Extractor: x.Extractor, Values: values, LeftOut: x.LeftOut}
	}
	return out
}

// fieldsNoneHolds is a problem for each field of a record extractor that
// none of its records holds, unless allow_empty lists the extractor. The
// config names the fields, so a field no record holds is a path that
// misses, a key the file renamed or a group that never takes part, and
// !has(e.f) || ... would hold on every record. An extractor that found no
// record is extractAll's to decide.
func fieldsNoneHolds(r check.Rule, extracted []check.Extracted) []string {
	var problems []string
	for _, e := range r.Extractors {
		i := slices.IndexFunc(extracted, func(x check.Extracted) bool { return x.Extractor == e.Name })
		if e.Description.Fields == nil || i < 0 || len(extracted[i].Values) == 0 || slices.Contains(r.AllowEmpty, e.Name) {
			continue
		}
		for _, field := range e.Description.Fields {
			if !slices.ContainsFunc(extracted[i].Values, func(v check.Value) bool { return v.Data != nil && v.Data.Field(field) != nil }) {
				problems = append(problems, fmt.Sprintf("extractor %q found no record with field %q", e.Name, field))
			}
		}
	}
	return problems
}

// normalizedData is d with r's normalize applied to every scalar, or d
// itself for a rule that normalizes nothing.
func normalizedData(r check.Rule, d *check.Data) *check.Data {
	if len(r.Normalize) == 0 {
		return d
	}
	return d.Normalized(r.Normalized)
}

// maxQuoted is the most bytes of a value a message quotes. A longer value
// is quoted maxQuoted bytes at a time, from where it differs from the values
// it is compared with (see quoter), with the offset and its length. It holds
// an image reference with a sha256 digest, about 150 bytes, and most URLs.
// The limit counts the value's own bytes, and quoting can write up to three
// bytes for one that does not print, so a rule over 100000 long values of
// non printing bytes writes a message of about 80 MB, measured; ordinary
// text stays near a third of that. The values themselves are not cut: the
// comparison reads them whole, and the result's extracted values carry them.
const maxQuoted = 256

// quoteContext is how many bytes before the first one that differs a
// clipped value's window starts, so the difference is seen in place.
const quoteContext = 32

// quoter quotes the values of one message. A value of at most maxQuoted
// bytes is quoted whole. A longer one is quoted from quoteContext bytes
// before the first byte where it differs from every other value of the
// message, the longest prefix it shares with any of them, so two values
// that agree in their first maxQuoted bytes still print differently:
//
//	..."/a/a/a/a/a/a/a/a/a/a/ax?tag=1.2.3" (from byte 266 of 299)
//
// For two values the windows always differ. Among four or more long values
// that share prefixes pairwise, two windows can still match; those two also
// print an FNV-64 fingerprint of the whole value. Finding the prefixes sorts
// the values once, so it is linear in their bytes times the logarithm of
// their number.
type quoter struct {
	start map[string]int  // where a long value's window starts
	print map[string]bool // a long value whose window another one shares
}

func newQuoter(values []string) quoter {
	q := quoter{start: map[string]int{}, print: map[string]bool{}}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for i, v := range sorted {
		if len(v) <= maxQuoted {
			continue
		}
		shared := 0
		if i > 0 {
			shared = commonPrefix(v, sorted[i-1])
		}
		if i+1 < len(sorted) {
			shared = max(shared, commonPrefix(v, sorted[i+1]))
		}
		start := max(0, shared-quoteContext)
		for start > 0 && !utf8.RuneStart(v[start]) {
			start--
		}
		q.start[v] = start
	}
	seen := map[string]string{}
	for v := range q.start {
		w := q.window(v)
		if other, ok := seen[w]; ok {
			q.print[v], q.print[other] = true, true
		}
		seen[w] = v
	}
	return q
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// window is a long value's quoted window with its marks.
func (q quoter) window(v string) string {
	start := q.start[v]
	end := min(len(v), start+maxQuoted)
	for end < len(v) && !utf8.RuneStart(v[end]) {
		end--
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("...")
	}
	b.WriteString(strconv.Quote(v[start:end]))
	if end < len(v) {
		b.WriteString("...")
	}
	if start > 0 {
		fmt.Fprintf(&b, " (from byte %d of %d)", start, len(v))
	} else {
		fmt.Fprintf(&b, " (%d bytes)", len(v))
	}
	return b.String()
}

// quote is v for the message, as %q writes it, clipped as quoter says.
func (q quoter) quote(v string) string {
	if _, long := q.start[v]; !long {
		if len(v) > maxQuoted { // a value newQuoter was not given
			return newQuoter([]string{v}).quote(v)
		}
		return strconv.Quote(v)
	}
	w := q.window(v)
	if q.print[v] {
		h := fnv.New64a()
		_, _ = h.Write([]byte(v)) // a hash.Hash never returns an error
		w = strings.TrimSuffix(w, ")") + fmt.Sprintf(", fingerprint %016x)", h.Sum64())
	}
	return w
}

// saw is the part of an assert's message that shows what it evaluated: the
// expression, then each value by the index the expression reads it at, in the
// form it saw, with the place it was found.
func saw(r check.Rule, extracted []check.Extracted) string {
	var b strings.Builder
	sawExpression(&b, r)
	sawValues(&b, r, extracted, newQuoter(texts(r, extracted)), nil)
	return strings.TrimSuffix(b.String(), "\n")
}

// sawExpression writes the lines of saw that show r's expression.
func sawExpression(b *strings.Builder, r check.Rule) {
	for i, line := range strings.Split(strings.TrimSpace(r.Assert), "\n") {
		label := "            "
		if i == 0 {
			label = "expression: "
		}
		fmt.Fprintf(b, "  %s%s\n", label, strings.TrimRight(line, " \t\r"))
	}
}

// texts is the normalized text of every value of extracted, which a
// message's quoter is built from.
func texts(r check.Rule, extracted []check.Extracted) []string {
	var all []string
	for _, x := range extracted {
		for _, v := range x.Values {
			all = append(all, r.Normalized(v.Text))
		}
	}
	return all
}

// sawValues writes a line for each value of extracted that shown keeps,
// shown(i, j) for value j of extractor i, or for every value when shown is
// nil, and one for each extractor that found none. It returns how many
// values it wrote.
func sawValues(b *strings.Builder, r check.Rule, extracted []check.Extracted, q quoter, shown func(i, j int) bool) int {
	n := 0
	for i, x := range extracted {
		if len(x.Values) == 0 {
			fmt.Fprintf(b, "  %s = [] (allow_empty)\n", x.Extractor)
		}
		for j, v := range x.Values {
			if shown != nil && !shown(i, j) {
				continue
			}
			text := q.quote(r.Normalized(v.Text))
			if v.Shown != "" {
				// A mapping is shown as it is rendered, not quoted again,
				// and in the form assert saw.
				text = v.Shown
			}
			fmt.Fprintf(b, "  %s[%d] = %s at %s%s\n", x.Extractor, j, text, v.At, v.Notes())
			n++
		}
	}
	return n
}

// sawFalse is the rest of the message of a false assert. For one whose
// value is an all over an extractor (off), it shows the expression, then
// the values of the members the all was false for: each such value, or
// for by_file(x) every value of every extractor in each such file. It
// counts the values it leaves out, and shows them as well when every is
// set (check.AllValues). Any other assert shows every value (saw).
func sawFalse(r check.Rule, extracted []check.Extracted, off *offending, every bool) string {
	shown, header, ok := offenders(extracted, off)
	if !ok {
		return saw(r, extracted)
	}
	var b strings.Builder
	sawExpression(&b, r)
	b.WriteString("  " + header + "\n")
	q := newQuoter(texts(r, extracted))
	n := sawValues(&b, r, extracted, q, shown)
	total := 0
	for _, x := range extracted {
		total += len(x.Values)
	}
	switch {
	case every:
		b.WriteString("  every value:\n")
		sawValues(&b, r, extracted, q, nil)
	case total > n:
		fmt.Fprintf(&b, "  %s not shown: errata check --all-values prints every value\n", count(total-n, "more value"))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// offenders is which values of extracted belong to the members off found
// false, as sawValues takes it, and the line that says how many members
// were false. ok is false when off is nil or does not match extracted,
// which a message then shows whole.
func offenders(extracted []check.Extracted, off *offending) (shown func(i, j int) bool, header string, ok bool) {
	if off == nil {
		return nil, "", false
	}
	at := slices.IndexFunc(extracted, func(x check.Extracted) bool { return x.Extractor == off.extractor })
	if at < 0 || len(off.offenders) == 0 {
		return nil, "", false
	}
	switch {
	case off.byFile:
		return groupOffenders(extracted, off, "file", fileOf)
	case off.byHost:
		return groupOffenders(extracted, off, "host", hostOf)
	}
	if !off.fits(len(extracted[at].Values)) {
		return nil, "", false
	}
	falseAt := map[int]bool{}
	for _, m := range off.offenders {
		falseAt[m] = true
	}
	return func(i, j int) bool { return i == at && falseAt[j] },
		fmt.Sprintf("the all is false for %s of %s:", ofAll(len(off.offenders), off.members, "value"), off.extractor), true
}

// groupOffenders is offenders for an all over by_file(x) or by_host(x),
// whose members are x's keys, each value's key as key gives it: its file,
// or its host. A key the all was false for shows the values every
// extractor found under it.
func groupOffenders(extracted []check.Extracted, off *offending, noun string, key func(check.Value) string) (shown func(i, j int) bool, header string, ok bool) {
	at := slices.IndexFunc(extracted, func(x check.Extracted) bool { return x.Extractor == off.extractor })
	keys := keysOf(extracted[at].Values, key)
	if !off.fits(len(keys)) {
		return nil, "", false
	}
	falseIn := map[string]bool{}
	for _, m := range off.offenders {
		falseIn[keys[m]] = true
	}
	return func(i, j int) bool { return falseIn[key(extracted[i].Values[j])] },
		fmt.Sprintf("the all is false for %s of by_%s(%s); their values:", ofAll(len(off.offenders), off.members, noun), noun, off.extractor), true
}

// fileOf is v's file, which by_file groups by, and hostOf its host, which
// by_host groups by.
func fileOf(v check.Value) string { return v.At.File }
func hostOf(v check.Value) string { return v.Host }

// ofAll is "n of the total nouns", or "the only noun" when total is 1.
func ofAll(n, total int, noun string) string {
	if total == 1 {
		return "the only " + noun
	}
	return fmt.Sprintf("%d of the %s", n, count(total, noun))
}

// fits reports whether off is an account of an all over members members:
// it ran on each, and each it found false is one of them.
func (off *offending) fits(members int) bool {
	if off.members != members {
		return false
	}
	for _, m := range off.offenders {
		if m < 0 || m >= members {
			return false
		}
	}
	return true
}

// keysOf is the key of each of values, as key gives it, each once, in
// the order of its first value: the order by_file and by_host run over
// them (groupBy).
func keysOf(values []check.Value, key func(check.Value) string) []string {
	var keys []string
	seen := map[string]bool{}
	for _, v := range values {
		if k := key(v); !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}

// found is one value with the extractor that returned it, and where it is
// in the result's Extracted.
type found struct {
	value     check.Value
	extractor string
	of        check.Blame
}

// agree runs every extractor that r.Agree names, in that order but each
// after the extractors it reads (check.Rule.Order), and compares
// the normalised string form of every value they return, as text or, with
// compare: semver, as versions and ranges, or with compare: image as
// container image references. It also returns
// what each extractor that did not fail returned, for the result, a
// note for a rule that held, which the text output prints, and the value a
// false rule blames.
func agree(ctx context.Context, root string, r check.Rule, h *halt) (check.Verdict, string, string, *check.Blame, []check.Extracted) {
	extracted, problems, cancelled := extractAll(ctx, root, r, agreed(r), h)
	if cancelled != "" {
		return check.VerdictUnknown, cancelled, "", nil, extracted
	}
	extracted, problems = onFields(r, extracted, problems)
	// compared makes any problem unknown before it compares.
	h.problems = len(problems)
	verdict, message, note, blamed := compared(r, extracted, problems)
	return verdict, message, note, blamed, extracted
}

// compared is agree's verdict over extracted, one entry for each of
// r.Agree (onFields), its message, its note and the value it blames. A
// problem, or too few values to compare, makes it unknown.
func compared(r check.Rule, extracted []check.Extracted, problems []string) (check.Verdict, string, string, *check.Blame) {
	all, listedNone := agreeValues(r, extracted)
	if message := nothingToCompare(problems, all, listedNone); message != "" {
		return check.VerdictUnknown, message, "", nil
	}
	groups := group(all, r)
	if r.Comparison() == check.CompareImage {
		verdict, message, blamed := agreeImage(groups)
		return verdict, message, "", groups.blame(blamed)
	}
	if r.Comparison() == check.CompareSemver {
		verdict, message, note, blamed := agreeSemver(groups, semver.Syntax(r.Syntax))
		return verdict, message, note, groups.blame(blamed)
	}
	if len(groups) == 1 {
		return check.VerdictTrue, "", "", nil
	}
	return check.VerdictFalse, differ(groups), "", groups.blame(groups.outsideMajority())
}

// agreeValues is every value agree compares, each with where it came
// from, and whether an extractor that allow_empty lists came back empty.
func agreeValues(r check.Rule, extracted []check.Extracted) (all []found, listedNone bool) {
	for i, x := range extracted {
		// An entry name.field is allowed empty by its extractor's name.
		if on, _, _ := r.AgreeOn(x.Extractor); len(x.Values) == 0 && slices.Contains(r.AllowEmpty, on.Name) {
			listedNone = true
		}
		for j, v := range x.Values {
			all = append(all, found{value: v, extractor: x.Extractor, of: check.Blame{Extractor: i, Value: j}})
		}
	}
	return all, listedNone
}

// nothingToCompare is why agree is unknown before it compares, or "": a
// problem, no value at all, or one value when no extractor that
// allow_empty lists came back empty.
func nothingToCompare(problems []string, all []found, listedNone bool) string {
	switch {
	case len(problems) > 0:
		return strings.Join(problems, "\n")
	case len(all) == 0:
		return "no extractor found a value, so agree has nothing to compare"
	case len(all) == 1 && !listedNone:
		// One value agrees with itself. Only an extractor that allow_empty
		// lists coming back empty makes one value a comparison the author
		// asked for.
		f := all[0]
		return fmt.Sprintf("agree found one value, so it has nothing to compare: %s at %s%s (%s)",
			newQuoter(nil).quote(f.value.Text), f.value.At, f.value.Notes(), f.extractor)
	}
	return ""
}

// agreed is the extractors r.Agree reads, each once, in the order of the
// first entry that names it or a field of its records.
func agreed(r check.Rule) []string {
	var names []string
	for _, entry := range r.Agree {
		if x, _, _ := r.AgreeOn(entry); !slices.Contains(names, x.Name) {
			names = append(names, x.Name)
		}
	}
	return names
}

// onFields is what agree compares, one entry for each of r.Agree: what an
// extractor returned, or for name.field the field of each of its records
// (addField). An entry that finds no field is one that found no value,
// which allow_empty decides by the extractor's name. An extractor that
// failed has no entry, as before.
func onFields(r check.Rule, extracted []check.Extracted, problems []string) ([]check.Extracted, []string) {
	var out []check.Extracted
	for _, entry := range r.Agree {
		x, field, _ := r.AgreeOn(entry)
		i := slices.IndexFunc(extracted, func(e check.Extracted) bool { return e.Extractor == x.Name })
		if i < 0 {
			continue
		}
		if field == "" {
			out = append(out, extracted[i])
			continue
		}
		var on check.Extracted
		on, problems = fieldEntry(r, entry, field, extracted[i], problems)
		out = append(out, on)
	}
	return out, problems
}

// fieldEntry is the entry name.field of onFields: the field of each record
// of x, what the extractor returned, with the problems it adds to problems.
func fieldEntry(r check.Rule, entry, field string, x check.Extracted, problems []string) (check.Extracted, []string) {
	on := check.Extracted{Extractor: entry}
	for j, v := range x.Values {
		var problem string
		if on.Values, problem = addField(on.Values, x.Extractor, j, v, field); problem != "" {
			problems = append(problems, problem)
		}
	}
	if len(on.Values) == 0 && len(x.Values) > 0 && !slices.Contains(r.AllowEmpty, x.Extractor) {
		problems = append(problems, fmt.Sprintf("extractor %q found no record with field %q", x.Extractor, field))
	}
	return on, problems
}

// addField adds to values the field of v, record j of the extractor name,
// as a flat value at its own place. A record without it adds nothing, and
// a field that holds a mapping or a sequence is a problem, which it
// returns.
func addField(values []check.Value, name string, j int, v check.Value, field string) ([]check.Value, string) {
	if v.Data == nil {
		return values, ""
	}
	d := v.Data.Field(field)
	switch {
	case d == nil:
	case d.Kind != check.DataScalar:
		return values, fmt.Sprintf("extractor %q: %s[%d] holds %s in field %q at %s, and agree compares flat values; write an assert", name, name, j, d.Show(check.ShownBytes), field, d.At)
	default:
		values = append(values, check.Value{Text: d.Text, At: d.At})
	}
	return values, ""
}

// distinct is one normalised value and every place it was found.
type distinct struct {
	text  string
	where []found
}

// grouping is the distinct values of one comparison, in the order group
// gives them.
type grouping []distinct

// blame is the first place of group i, the value a false rule blames, or
// none for an i below 0.
func (gs grouping) blame(i int) *check.Blame {
	if i < 0 {
		return nil
	}
	b := gs[i].where[0].of
	return &b
}

// outsideMajority is the earliest group that is not the majority: the
// group with the most values, the earliest on a tie. Groups keep the order
// of their first value, so its first value is the first value outside the
// majority.
func (gs grouping) outsideMajority() int {
	majority := 0
	for i, g := range gs {
		if len(g.where) > len(gs[majority].where) {
			majority = i
		}
	}
	if majority == 0 {
		return 1
	}
	return 0
}

// group collects the values by their normalised text. Groups keep the order
// of the first value in each, and values keep the order they were found in,
// so the message is stable for a given set of extractor results.
func group(all []found, r check.Rule) grouping {
	var groups grouping
	index := map[string]int{}
	for _, f := range all {
		text := r.Normalized(f.value.Text)
		i, ok := index[text]
		if !ok {
			i = len(groups)
			index[text] = i
			groups = append(groups, distinct{text: text})
		}
		groups[i].where = append(groups[i].where, f)
	}
	return groups
}

// differ is the message of an agree rule whose values differ: each distinct
// value on its own line, with every location it was found at.
func differ(groups []distinct) string {
	texts := make([]string, len(groups))
	for i, g := range groups {
		texts[i] = g.text
	}
	q := newQuoter(texts)
	var b strings.Builder
	b.WriteString("agree: the values differ")
	for _, g := range groups {
		fmt.Fprintf(&b, "\n  %s at %s", q.quote(g.text), places(g))
	}
	return b.String()
}

// semverReader reads the values of one comparison and refuses, with a
// *semver.BoundError, the one that takes their ranges past the bound.
type semverReader interface {
	Parse(s string) (semver.Value, error)
}

// newSemverReader gives agreeSemver its reader, which reads in the rule's
// syntax. A test replaces it with one that refuses within a few values,
// since semver's own bound is a million intervals, too slow to reach once
// per mutant.
var newSemverReader = func(syn semver.Syntax) semverReader { return &semver.Reader{Syntax: syn} }

// agreeSemver is agree with compare: semver over the distinct values, read
// in the syntax syn (check.Rule.Syntax). Each must read as a version or a
// range, or the rule is unknown, naming each one that does not; a value is
// never compared as text. The reader refuses the value that takes their
// ranges past semver.MaxIntervals before reading any more. The values agree
// as semver.Agree decides. A rule that held on ranges alone says so in its
// note. blamed is the group a false rule blames: of the two semver.Agree
// found not to agree, the later, which disagrees with a value before it; for
// ranges alone, the first range at which the ranges before it stop
// overlapping; -1 for any other verdict.
func agreeSemver(groups []distinct, syn semver.Syntax) (verdict check.Verdict, message, note string, blamed int) {
	texts := make([]string, len(groups))
	for i, g := range groups {
		texts[i] = g.text
	}
	q := newQuoter(texts)
	values, unknown := parseGroups(groups, syn, q)
	if unknown != "" {
		return check.VerdictUnknown, unknown, "", -1
	}
	out := semver.Agree(values)
	switch {
	case out.Holds && out.OnlyRanges:
		return check.VerdictTrue, "", "agree: only ranges were compared, since no value is a version, and they overlap", -1
	case out.Holds:
		return check.VerdictTrue, "", "", -1
	}
	var b strings.Builder
	b.WriteString(semverLead(out, values, texts, q))
	for i, g := range groups {
		fmt.Fprintf(&b, "\n  %s (%s) at %s", q.quote(g.text), clip(values[i].String()), places(g))
	}
	return check.VerdictFalse, b.String(), "", out.Second
}

// parseGroups reads each group's text as a version or a range, with the
// message of an unknown verdict when one it cannot read, or a bound it
// meets, stops the comparison.
func parseGroups(groups []distinct, syn semver.Syntax, q quoter) ([]semver.Value, string) {
	values := make([]semver.Value, len(groups))
	var (
		unread []string
		reader = newSemverReader(syn)
		bound  *semver.BoundError
	)
	for i, g := range groups {
		v, err := reader.Parse(g.text)
		switch {
		case errors.As(err, &bound):
			return nil, "agree: compare semver stopped at " + q.quote(g.text) + " at " + places(g) + ": " + err.Error()
		case err != nil:
			unread = append(unread, fmt.Sprintf("%s at %s: %v", q.quote(g.text), places(g), err))
		}
		values[i] = v
	}
	if len(unread) > 0 {
		return nil, "agree: compare semver reads every value as a version or a range, and cannot read " +
			count(len(unread), "value") + "\n  " + strings.Join(unread, "\n  ")
	}
	return values, ""
}

// semverLead is the first line of the message of values that do not
// agree: ranges that no release satisfies, a version outside a range, or
// two versions that differ.
func semverLead(out semver.Outcome, values []semver.Value, texts []string, q quoter) string {
	switch {
	case out.OnlyRanges:
		return "agree: only ranges were compared, since no value is a version, and no release satisfies them all"
	case values[out.First].IsRange() || values[out.Second].IsRange():
		version, rng := out.First, out.Second
		if values[version].IsRange() {
			version, rng = rng, version
		}
		return fmt.Sprintf("agree: the version %s does not satisfy the range %s", q.quote(texts[version]), q.quote(texts[rng]))
	default:
		return fmt.Sprintf("agree: the versions %s and %s differ at the precision both state", q.quote(texts[out.First]), q.quote(texts[out.Second]))
	}
}

// clip is what a value was read as, cut to maxQuoted bytes with its length
// named: a range's intervals can take several times the bytes of its text.
func clip(s string) string {
	if len(s) <= maxQuoted {
		return s
	}
	return fmt.Sprintf("%s... (%d bytes)", s[:maxQuoted], len(s))
}

// places is every place a distinct value was found, with its extractor.
func places(g distinct) string {
	out := make([]string, len(g.where))
	for i, f := range g.where {
		out[i] = fmt.Sprintf("%s%s (%s)", f.value.At, f.value.Notes(), f.extractor)
	}
	return strings.Join(out, ", ")
}
