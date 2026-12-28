package rego

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// tb is what the helpers need of a test, so a property test's *rapid.T
// can call them too.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// extractSpec sends spec, a map of the entry's keys, with files in an
// extract request, and returns the reply, read as errata reads it.
func extractSpec(t tb, spec map[string]any, files ...wire.File) wire.ExtractReply {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return ext.Extract(t, string(raw), files...)
}

// shown is each value of an extract reply as file:line=text, with
// " (not literal)" when it is marked so and the key as " key k"; or the
// reply's error or no_value as error: and no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s += " (not literal)"
		}
		out = append(out, s+" key "+*v.Key)
	}
	return out
}

// same fails the test unless got shows as want.
func same(t tb, got wire.ExtractReply, want ...string) {
	t.Helper()
	if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// ruleSpec is the spec of a rule's value.
func ruleSpec(name string) map[string]any { return map[string]any{"rule": name} }

// rego is a .rego file of the policy p.rego.
func rego(text string) wire.File { return accepttest.File("p.rego", text) }
