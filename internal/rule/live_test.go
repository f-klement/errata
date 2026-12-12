package rule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// An extractor that cannot reach its live system skips the rule with the
// gap it gave, under agree and assert alike, whatever the other extractors
// returned, and the extractors after it do not run. Planted breaks:
// extractAll treating Unreached as any other error; Run returning a verdict
// beside the gap; the run going on past the unreached extractor.
func TestAnUnreachedExtractorSkipsTheRule(t *testing.T) {
	unreached := fake{err: fmt.Errorf("live: %w", &check.Unreached{Gap: "no cluster here"})}
	ran := []string{}
	after := check.NamedExtractor{Name: "b", Extractor: ranFake{name: "b", ran: &ran, fake: fake{values: []check.Value{at("x", "f", 1)}}}}
	for name, c := range map[string]check.Check{
		"agree":  agreeRule(named("a", unreached), after),
		"assert": assertRule(t, "a == b", named("a", unreached), after),
	} {
		res := Run(t.Context(), "", c)
		if res.Gap != "no cluster here" || res.Verdict != "" || res.Message != "" || !res.Skipped() {
			t.Errorf("%s: gap %q, verdict %q, message %q; want skipped with the gap alone", name, res.Gap, res.Verdict, res.Message)
		}
	}
	if len(ran) != 0 {
		t.Errorf("ran %v after the unreached extractor", ran)
	}
}

// An extractor whose live system refuses what the repository would have it
// do makes the rule false, an erratum whose message is the refusal, under
// agree and assert alike, whatever the other extractors returned, and the
// extractors after it do not run. One that ran before it and failed does
// not make the rule unknown, and the values of one that ran before it stay
// in the result. Planted breaks: extractAll treating Refused as any other
// error; Run returning the verdict the extractors gave; the run going on
// past the refusing extractor; the result's Extracted dropped.
func TestARefusingExtractorMakesTheRuleFalse(t *testing.T) {
	refused := fake{err: fmt.Errorf("applied: %w", &check.Refused{Why: `m/a.yaml: object 1, Job migrate: Job.batch "migrate" is invalid: spec.template: field is immutable`})}
	failed := named("f", fake{err: errors.New("unreadable")})
	before := named("e", fake{values: []check.Value{at("y", "e", 2)}})
	ran := []string{}
	after := check.NamedExtractor{Name: "b", Extractor: ranFake{name: "b", ran: &ran, fake: fake{values: []check.Value{at("x", "f", 1)}}}}
	const want = `extractor "a": m/a.yaml: object 1, Job migrate: Job.batch "migrate" is invalid: spec.template: field is immutable`
	for name, c := range map[string]check.Check{
		"agree":  agreeRule(failed, before, named("a", refused), after),
		"assert": assertRule(t, "f == a && a == b && e == b", failed, before, named("a", refused), after),
	} {
		res := Run(t.Context(), "", c)
		if res.Verdict != check.VerdictFalse || res.Message != want || res.Skipped() {
			t.Errorf("%s: verdict %q, message %q, gap %q; want false with the refusal", name, res.Verdict, res.Message, res.Gap)
		}
		if i := slices.IndexFunc(res.Extracted, func(x check.Extracted) bool { return x.Extractor == "e" }); i < 0 || len(res.Extracted[i].Values) != 1 || res.Extracted[i].Values[0].Text != "y" {
			t.Errorf("%s: extracted %+v, want e's value y", name, res.Extracted)
		}
	}
	if len(ran) != 0 {
		t.Errorf("ran %v after the refusing extractor", ran)
	}
}

// live is c as a live rule, the only scope a rule can be pending in.
func live(c check.Check) check.Check {
	c.Scope, c.Providers = check.ScopeLive, []string{"fake"}
	return c
}

// An extractor whose reconciler has not settled what it read makes a
// live rule that its values make false pending, under agree and assert
// alike, with the reconciler's state first in the message and the rule's
// account of the values after it. A rule its values make true, or unknown,
// keeps that verdict, and so does a rule of another scope. Planted breaks:
// extractAll dropping the unsettled extractor's values; settle making a
// true or an unknown pending; settle ignoring the scope; the state left out
// of the message.
func TestAnUnsettledExtractorMakesALiveRulePending(t *testing.T) {
	unsettled := func(text string) fake {
		return fake{err: fmt.Errorf("live: %w", &check.Unsettled{Values: []check.Value{at(text, "live/a.json", 0)}, State: "Application web applied 1a2b, not HEAD 3c4d"})}
	}
	repo := named("repo", fake{values: []check.Value{at("3", "deploy.yaml", 7)}})
	const state = `extractor "a" read drift the reconciler has not settled: Application web applied 1a2b, not HEAD 3c4d`
	for name, tc := range map[string]struct {
		c       check.Check
		want    check.Verdict
		message string
	}{
		"agree differs": {live(agreeRule(repo, named("a", unsettled("2")))), check.VerdictPending, state + "\nagree: the values differ"},
		"assert false":  {live(assertRule(t, "repo == a", repo, named("a", unsettled("2")))), check.VerdictPending, state + "\nassert: the expression is false"},
		"agree holds":   {live(agreeRule(repo, named("a", unsettled("3")))), check.VerdictTrue, ""},
		"unknown":       {live(agreeRule(named("f", fake{err: errors.New("unreadable")}), named("a", unsettled("2")))), check.VerdictUnknown, `extractor "f": unreadable`},
		"repo scope":    {agreeRule(repo, named("a", unsettled("2"))), check.VerdictFalse, "agree: the values differ"},
	} {
		res := Run(t.Context(), "", tc.c)
		if res.Verdict != tc.want || !strings.HasPrefix(res.Message, tc.message) {
			t.Errorf("%s: verdict %q, message %q; want %q starting %q", name, res.Verdict, res.Message, tc.want, tc.message)
		}
		if i := slices.IndexFunc(res.Extracted, func(x check.Extracted) bool { return x.Extractor == "a" }); i < 0 || len(res.Extracted[i].Values) != 1 {
			t.Errorf("%s: extracted %+v, want a's value", name, res.Extracted)
		}
	}
}

// The values of an extractor whose reconciler has not settled meet the
// bounds every extractor's values meet, so a pending rule is unknown when
// they are past them. Planted break: extractOne returning the unsettled
// values before bounded.
func TestAnUnsettledExtractorsValuesAreBounded(t *testing.T) {
	outside := fake{err: &check.Unsettled{Values: []check.Value{at("2", "../outside.json", 0)}, State: "syncing"}}
	res := Run(t.Context(), "", live(agreeRule(named("repo", fake{values: []check.Value{at("3", "deploy.yaml", 7)}}), named("a", outside))))
	if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "no path inside the repository") {
		t.Errorf("verdict %q, message %q; want unknown for the value outside the repository", res.Verdict, res.Message)
	}
}

// A live rule an unsettled read makes false is pending only when it is not
// false with that read's values set aside; a false the other extractors'
// values give alone stays false, an erratum the reconciler will not
// repair. An agree sets aside the unsettled extractor's entries and
// compares the rest, so a rest of one value, or none once an extractor
// that allow_empty lists came back empty, is not false. An assert is
// evaluated with the unsettled extractor, and its by_file, unknown: a false
// that && or || decides on the settled operand stays false. An extractor
// that read the unsettled one's values is set aside with it. Planted
// breaks: settle making every such false pending, as before the set aside
// (the "stays false" cases fail); falseWithout leaving by_file known; note
// logging an unknown as an error; unsettled not setting aside a reader of
// an unsettled extractor.
func TestALiveRuleIsPendingOnlyWhenTheUnsettledValuesMakeItFalse(t *testing.T) {
	unsettled := func(texts ...string) fake {
		var vs []check.Value
		for i, text := range texts {
			vs = append(vs, at(text, "live/a.json", i+1))
		}
		return fake{err: &check.Unsettled{Values: vs, State: "syncing"}}
	}
	settled := func(name, text string) check.NamedExtractor {
		return named(name, fake{values: []check.Value{at(text, name+".yaml", 1)}})
	}
	empty := func(c check.Check) check.Check {
		c.Rule().AllowEmpty = []string{"repo"}
		return c
	}
	var got map[string][]check.Value
	var ran []string
	copied := reading("copy", reader{needs: []string{"a"}, values: []check.Value{at("2", "copy.yaml", 1)}, got: &got, ran: &ran, name: "copy"})
	for name, tc := range map[string]struct {
		c    check.Check
		want check.Verdict
	}{
		"agree, the settled rest differs, stays false": {agreeRule(settled("repo", "3"), named("a", unsettled("3")), settled("b", "2")), check.VerdictFalse},
		"agree, the settled rest agrees, is pending":   {agreeRule(settled("repo", "3"), named("a", unsettled("2")), settled("b", "3")), check.VerdictPending},
		"agree, no settled value, is pending":          {empty(agreeRule(named("repo", fake{}), named("a", unsettled("2", "3")))), check.VerdictPending},
		"agree, a reader of a set aside, is pending":   {agreeRule(settled("repo", "3"), named("a", unsettled("2")), copied), check.VerdictPending},
		"assert, the settled operand is false, stays":  {assertRule(t, `a == repo && repo == ["3"]`, settled("repo", "4"), named("a", unsettled("4"))), check.VerdictFalse},
		"assert, the unsettled operand decides, pends": {assertRule(t, `repo == ["4"] && a == repo`, settled("repo", "4"), named("a", unsettled("2"))), check.VerdictPending},
		"assert, by_file of the unsettled, pends":      {assertRule(t, `size(by_file(a)) == 0 && repo == ["3"]`, settled("repo", "3"), named("a", unsettled("2"))), check.VerdictPending},
		"assert, empty settled side decides, stays":    {empty(assertRule(t, `size(repo) > 0 && a == repo`, named("repo", fake{}), named("a", unsettled("2")))), check.VerdictFalse},
		"assert, empty settled side undecided, pends":  {empty(assertRule(t, `a.all(v, v in repo)`, named("repo", fake{}), named("a", unsettled("2")))), check.VerdictPending},
	} {
		if res := Run(t.Context(), "", live(tc.c)); res.Verdict != tc.want {
			t.Errorf("%s: verdict %q, message %q; want %q", name, res.Verdict, res.Message, tc.want)
		}
	}
}

// A reconciler whose state cannot judge the drift makes the false its
// unsettled values give a skip, with each extractor's line as the gap, or
// an unknown, in place of pending. Of two extractors, the one furthest
// from false decides: an unknown before a skip before pending. A false the
// other extractors give alone stays false, and a true stays true. Planted
// breaks: settle making every such false pending; becomes kept from the
// last extractor rather than the furthest; the skip keeping a verdict.
func TestADriftTheReconcilerCannotJudgeIsSkippedOrUnknown(t *testing.T) {
	read := func(text string, becomes check.Drift) fake {
		return fake{err: &check.Unsettled{Values: []check.Value{at(text, "live/a.json", 0)}, State: "Application web", Becomes: becomes}}
	}
	repo := named("repo", fake{values: []check.Value{at("3", "deploy.yaml", 7)}})
	for name, tc := range map[string]struct {
		c       check.Check
		verdict check.Verdict
		gap     string
		message string
	}{
		"skipped": {live(agreeRule(repo, named("a", read("2", check.DriftSkipped)))), "", `extractor "a" read drift this run cannot judge: Application web`, ""},
		"unknown": {live(agreeRule(repo, named("a", read("2", check.DriftUnknown)))), check.VerdictUnknown, "", `extractor "a" read drift errata cannot judge: Application web` + "\nagree: the values differ"},
		"unknown before skipped": {live(agreeRule(repo, named("a", read("2", check.DriftUnknown)), named("b", read("2", check.DriftSkipped)))), check.VerdictUnknown, "",
			`extractor "a" read drift errata cannot judge: Application web` + "\n" + `extractor "b" read drift this run cannot judge: Application web`},
		"skipped before pending": {live(agreeRule(repo, named("a", read("2", check.DriftPending)), named("b", read("2", check.DriftSkipped)))), "",
			`extractor "a" read drift the reconciler has not settled: Application web; extractor "b" read drift this run cannot judge: Application web`, ""},
		"skipped, agrees":          {live(agreeRule(repo, named("a", read("3", check.DriftSkipped)))), check.VerdictTrue, "", ""},
		"skipped, false set aside": {live(agreeRule(repo, named("f", fake{values: []check.Value{at("4", "other.yaml", 1)}}), named("a", read("3", check.DriftSkipped)))), check.VerdictFalse, "", "agree: the values differ"},
	} {
		res := Run(t.Context(), "", tc.c)
		if res.Verdict != tc.verdict || res.Gap != tc.gap || !strings.HasPrefix(res.Message, tc.message) {
			t.Errorf("%s: verdict %q, gap %q, message %q; want %q, %q, starting %q", name, res.Verdict, res.Gap, res.Message, tc.verdict, tc.gap, tc.message)
		}
	}
}

// A read judged by object (check.Unsettled's Objects) has only the values
// of its unsettled objects set aside, each at its object's drift: a false
// that rests on a settled object's value stays false, and one that rests
// on an unsettled object's value takes that object's drift, however far
// from false another object's drift is. A value at a file Objects does not
// name is never set aside. An assert, which cannot set aside part of a
// list, keeps a read that holds a settled object whole, and sets aside one
// whose every object is unsettled at its furthest drift. Of two
// extractors, the false rests on the one nearest false that gives it (F8
// of #23's review), and the line of each says the verdict's drift when its
// own is further. A reader of a read whose every object is unsettled is
// set aside at that read's drift, and a reader of a read with a settled
// object stays. Planted
// breaks: keptAt setting aside every value of a read judged by object;
// keptAt setting aside a value whose file Objects does not name; restsOn
// returning the furthest drift; wholeAt ignoring kept; lines printing the
// extractor's own drift; reads taking a read with a settled object; reads
// setting a reader aside at pending whatever it reads (R6 of the review).
func TestEachUnsettledObjectIsSetAsideAtItsOwnDrift(t *testing.T) {
	read := func(objects map[string]check.Drift, settled bool, values ...check.Value) fake {
		becomes := check.DriftPending
		for _, d := range objects {
			becomes = max(becomes, d)
		}
		return fake{err: &check.Unsettled{Values: values, State: "Application web", Becomes: becomes, Objects: objects, Settled: settled}}
	}
	repo := named("repo", fake{values: []check.Value{at("3", "deploy.yaml", 7)}})
	pend := map[string]check.Drift{"live/a.json": check.DriftPending}
	mixed := map[string]check.Drift{"live/a.json": check.DriftPending, "live/b.json": check.DriftUnknown}
	var got map[string][]check.Value
	var ran []string
	copied := reading("copy", reader{needs: []string{"a"}, values: []check.Value{at("2", "copy.yaml", 1)}, got: &got, ran: &ran, name: "copy"})
	for name, tc := range map[string]struct {
		c       check.Check
		verdict check.Verdict
		message string
	}{
		"pending differs, settled agrees": {agreeRule(repo, named("a", read(pend, true, at("2", "live/a.json", 0), at("3", "live/c.json", 0)))), check.VerdictPending,
			`extractor "a" read drift the reconciler has not settled: Application web`},
		"pending agrees, settled differs": {agreeRule(repo, named("a", read(pend, true, at("3", "live/a.json", 0), at("2", "live/c.json", 0)))), check.VerdictFalse, "agree: the values differ"},
		"pending differs, unknown agrees": {agreeRule(repo, named("a", read(mixed, false, at("2", "live/a.json", 0), at("3", "live/b.json", 0)))), check.VerdictPending,
			`extractor "a" read drift the reconciler has not settled: Application web`},
		"pending differs, unknown differs": {agreeRule(repo, named("a", read(mixed, false, at("2", "live/a.json", 0), at("2", "live/b.json", 0)))), check.VerdictUnknown,
			`extractor "a" read drift errata cannot judge: Application web`},
		"two extractors, unknown agrees": {agreeRule(repo, named("a", read(pend, false, at("2", "live/a.json", 0))), named("b", read(map[string]check.Drift{"live/b.json": check.DriftUnknown}, false, at("3", "live/b.json", 0)))), check.VerdictPending,
			`extractor "a" read drift the reconciler has not settled: Application web` + "\n" + `extractor "b" read drift the reconciler has not settled: Application web`},
		"assert, a settled object keeps the read": {assertRule(t, "a == repo", repo, named("a", read(pend, true, at("2", "live/a.json", 0)))), check.VerdictFalse, "assert: the expression is false"},
		"assert, no settled object, furthest":     {assertRule(t, "a == repo", repo, named("a", read(mixed, false, at("2", "live/a.json", 0), at("3", "live/b.json", 0)))), check.VerdictUnknown, `extractor "a" read drift errata cannot judge`},
		"a reader of an unknown read takes its drift": {agreeRule(repo, named("a", read(map[string]check.Drift{"live/a.json": check.DriftUnknown}, false, at("3", "live/a.json", 0))), copied), check.VerdictUnknown,
			`extractor "a" read drift errata cannot judge`},
		"a reader of a read with a settled object stays": {agreeRule(repo, named("a", read(pend, true, at("3", "live/c.json", 0))), copied), check.VerdictFalse, "agree: the values differ"},
	} {
		res := Run(t.Context(), "", live(tc.c))
		if res.Verdict != tc.verdict || !strings.HasPrefix(res.Message, tc.message) {
			t.Errorf("%s: verdict %q, message %q; want %q starting %q", name, res.Verdict, res.Message, tc.verdict, tc.message)
		}
	}
}

// tells is f, which tells the check of its run that it awaits w
// (check.Await) before it returns, as the live reader does of a read
// whose unknown drift awaits its reconciler.
type tells struct {
	f fake
	w check.Awaited
}

func (t tells) Extract(ctx context.Context, root string) ([]check.Value, error) {
	check.Await(ctx, t.w)
	return t.f.Extract(ctx, root)
}

func (t tells) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return t.Extract(ctx, root)
}

// A rule that is unknown only until a reconciler compares the checked
// commit names what it awaits (Result.Awaits), so the wait reads it
// again: one an extractor's check.Awaiting makes unknown, under agree and
// assert alike, and one a drift that awaits makes unknown. A rule unknown
// for any other reason as well awaits no one: beside an extractor that
// failed, beside a drift that is unknown for good, and an Awaiting that
// names no reconciler. A rule the awaited values leave true awaits no one
// either. Planted breaks: awaitsAlone ignoring the problems that are no
// Awaiting; await counting an Awaiting that names no reconciler; await not
// telling the check; unknownsAwait ignoring a drift that does not await;
// Run leaving Awaits unset; awaitsAlone taking an unknown that no problem
// made; assert or agree counting its problems before the fields no record
// holds.
func TestAnUnknownThatAwaitsAReconcilerNamesIt(t *testing.T) {
	w := check.Awaited{Reconciler: "Application argocd/shop", Commit: "3c4d (HEAD)"}
	awaiting := fake{err: fmt.Errorf("live: %w", &check.Awaiting{Err: errors.New("compared 1a2b, an ancestor of the checked commit"), Awaited: w})}
	nameless := fake{err: &check.Awaiting{Err: errors.New("compared 1a2b"), Awaited: check.Awaited{Commit: "3c4d (HEAD)"}}}
	drift := func(text string, awaits bool) fake {
		return fake{err: &check.Unsettled{Values: []check.Value{at(text, "live/a.json", 0)}, State: "Application argocd/web", Becomes: check.DriftUnknown, Awaits: awaits}}
	}
	repo := named("repo", fake{values: []check.Value{at("3", "deploy.yaml", 7)}})
	awaits := func(name string, f fake) check.NamedExtractor {
		return check.NamedExtractor{Name: name, Extractor: tells{f: f, w: w}}
	}
	nameOnly := recordsOf(obj(3, "name", str("a", 3)))
	onField := live(agreeRule(nameOnly, named("a", awaiting)))
	onField.Rule().Agree = []string{"gatus.group", "a"}
	for name, tc := range map[string]struct {
		c       check.Check
		verdict check.Verdict
		want    []check.Awaited
	}{
		"agree, an Awaiting":                            {live(agreeRule(repo, named("a", awaiting))), check.VerdictUnknown, []check.Awaited{w}},
		"assert, an Awaiting":                           {live(assertRule(t, "repo == a", repo, named("a", awaiting))), check.VerdictUnknown, []check.Awaited{w}},
		"an Awaiting beside a fault":                    {live(agreeRule(repo, named("a", awaiting), named("f", fake{err: errors.New("unreadable")}))), check.VerdictUnknown, nil},
		"an Awaiting of no one":                         {live(agreeRule(repo, named("a", nameless))), check.VerdictUnknown, nil},
		"a drift that awaits":                           {live(agreeRule(repo, awaits("a", drift("2", true)))), check.VerdictUnknown, []check.Awaited{w}},
		"beside one that does not":                      {live(agreeRule(repo, awaits("a", drift("2", true)), named("b", drift("2", false)))), check.VerdictUnknown, nil},
		"a drift that agrees":                           {live(agreeRule(repo, awaits("a", drift("3", true)))), check.VerdictTrue, nil},
		"one value, beside a read that awaits":          {live(agreeRule(awaits("a", fake{values: []check.Value{at("2", "live/a.json", 0)}}))), check.VerdictUnknown, nil},
		"agree, an Awaiting beside a field none holds":  {onField, check.VerdictUnknown, nil},
		"assert, an Awaiting beside a field none holds": {live(assertRule(t, "gatus.all(r, !has(r.group) || r.group == 'x') && size(a) > 0", nameOnly, named("a", awaiting))), check.VerdictUnknown, nil},
	} {
		ctx, _ := check.WithAwaits(t.Context())
		res := Run(ctx, "", tc.c)
		if res.Verdict != tc.verdict || !slices.Equal(res.Awaits, tc.want) {
			t.Errorf("%s: %q awaiting %v, want %q awaiting %v: %s", name, res.Verdict, res.Awaits, tc.verdict, tc.want, res.Message)
		}
	}
	if res := Run(t.Context(), "", live(agreeRule(repo, named("a", awaiting)))); !strings.Contains(res.Message, `extractor "a": live: compared 1a2b, an ancestor of the checked commit`) {
		t.Errorf("an Awaiting's message is %q, want its error's", res.Message)
	}
}

// In a rule of two providers, a gap on one stops only the reads that need
// it: its provider's, and each that reads the values of one not read. The
// other provider's reads go on, and the rule is unknown when one of them
// has a problem, and skipped when none has. Planted breaks: failed keeping
// a read with no problem, or keeping one with problems; leaves marking a
// read it does not leave as not read, so a read of its values is left too,
// or not marking one it leaves, so a read of that one's values goes on.
func TestAGapStopsOnlyTheReadsThatNeedIt(t *testing.T) {
	gap := fake{err: &check.Unreached{Gap: "no ssh key"}}
	found := fake{values: []check.Value{at("x", "live/q.json", 1)}}
	entry := func(name, provider string, f fake, reads ...string) check.NamedExtractor {
		e := named(name, f)
		e.Description.Provider, e.Description.Reads = provider, reads
		return e
	}
	const (
		unknown = check.VerdictUnknown
		skipped = check.Verdict("")
	)
	for name, tc := range map[string]struct {
		extractors []check.NamedExtractor
		verdict    check.Verdict
		message    string
	}{
		"beside a read that is fine": {
			[]check.NamedExtractor{entry("a", "p", gap), entry("b", "q", found)}, skipped, ""},
		"beside a read that fails": {
			[]check.NamedExtractor{entry("a", "p", gap), entry("b", "q", fake{err: errors.New("503")})}, unknown, `extractor "b": 503`},
		"beside a read of a read that is fine": {
			[]check.NamedExtractor{entry("a", "p", gap), entry("b", "q", found), entry("c", "q", fake{}, "b")}, unknown, `extractor "c" found no value`},
		"beside a read of a read that was left": {
			[]check.NamedExtractor{entry("a", "p", gap), entry("b", "q", found, "a"), entry("c", "q", fake{err: errors.New("503")}, "b")}, skipped, ""},
	} {
		c := agreeRule(tc.extractors...)
		c.Scope, c.Providers = check.ScopeLive, []string{"p", "q"}
		res := Run(t.Context(), "", c)
		if res.Verdict != tc.verdict || res.Skipped() != (tc.verdict == skipped) || !strings.HasPrefix(res.Message, tc.message) {
			t.Errorf("%s: verdict %q, gap %q, message %q; want verdict %q, message starting %q", name, res.Verdict, res.Gap, res.Message, tc.verdict, tc.message)
		}
		if tc.verdict == skipped && res.Gap != "no ssh key" {
			t.Errorf("%s: gap %q, want the gap no ssh key", name, res.Gap)
		}
	}
}
