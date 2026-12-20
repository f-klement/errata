package prometheus

import "github.com/f-klement/errata/internal/extract/core/pathstep"

// stepKind is what a step of a path selects.
type stepKind = pathstep.Kind

const (
	stepName  = pathstep.Name  // a key of a mapping, by name
	stepIndex = pathstep.Index // an item of a list, by its index from 0
	stepAll   = pathstep.All   // [*]: every key of a mapping or every item of a list
)

// step is one step of a path.
type step struct {
	kind  stepKind
	name  string
	index int
}

// nameStep is the step that names name.
func nameStep(name string) step { return step{kind: stepName, name: name} }

// keys is the grammar of a key, whose names are written as Prometheus and
// Alertmanager write their keys and most label names.
var keys = pathstep.Grammar{
	Noun:    "key",
	Empty:   `key is ""; name a key, such as scrape_interval`,
	Example: "app.kubernetes.io/name",
	Name:    pathstep.Word,
}

// parsePath reads a key: steps after one another, each a name after a dot
// (the first without one), a quoted name, an index or [*] in brackets:
// labels.severity, static_configs[0].targets[0], annotations[*],
// labels["app.kubernetes.io/name"]. A path that does not parse is refused,
// naming the column where it stops.
func parsePath(text string) ([]step, error) {
	steps, err := keys.Parse(text)
	return fromSteps(steps), err
}

// pathText writes steps as a key, one way for each: a name of name runes
// after a dot, any other name in double quotes.
func pathText(steps []step) string { return keys.Text(toSteps(steps)) }

// fromSteps is the leaf's steps as this package's.
func fromSteps(in []pathstep.Step) []step {
	var out []step
	for _, st := range in {
		out = append(out, step{kind: st.Kind, name: st.Name, index: st.Index})
	}
	return out
}

// toSteps is steps as the leaf's.
func toSteps(steps []step) []pathstep.Step {
	var out []pathstep.Step
	for _, st := range steps {
		out = append(out, pathstep.Step{Kind: st.kind, Name: st.name, Index: st.index})
	}
	return out
}
