package rule

import (
	"errors"
	"fmt"
	"slices"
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
