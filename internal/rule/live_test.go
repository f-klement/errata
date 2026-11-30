package rule

import (
	"fmt"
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
