package extract

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// WithStep sets the step of the kind it names, in a copy, and leaves a
// spec as it was for a step it does not have or a kind it does not set,
// where it once could index past the steps. Planted breaks: the setter
// without its bounds check; setting the step in the spec's own slice.
func TestWithStepSetsOneStepOfOneKind(t *testing.T) {
	steps := []core.Embedded{{Format: "yaml", Path: "a"}}
	s := Of(yaml.Kind, yaml.Spec{File: "f", Path: "p", Embedded: steps})
	got, _ := SpecOf(s.WithStep("yaml", 0, core.Embedded{Format: "fake", Path: "b"}), yaml.Kind)
	if len(got.Embedded) != 1 || got.Embedded[0].Format != "fake" || steps[0].Format != "yaml" {
		t.Fatalf("got %+v, the spec's own steps %+v", got.Embedded, steps)
	}
	for _, c := range []struct {
		key string
		i   int
	}{{"yaml", 1}, {"yaml", -1}, {"json", 0}} {
		got, _ := SpecOf(s.WithStep(c.key, c.i, core.Embedded{Format: "fake"}), yaml.Kind)
		if len(got.Embedded) != 1 || got.Embedded[0].Format != "yaml" {
			t.Errorf("%s %d: got %+v", c.key, c.i, got.Embedded)
		}
	}
}
