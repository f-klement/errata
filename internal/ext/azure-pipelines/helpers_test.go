package azurepipelines

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// shown is each value of an extract reply as file:line=text, with
// " (not literal)" when it is marked so and the condition as " when c";
// or the reply's error or no_value as error: and no value:.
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
		if v.Condition != nil {
			s += " when " + *v.Condition
		}
		out = append(out, s)
	}
	return out
}

// same fails the test unless got shows as want.
func same(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	g := shown(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// failsWith fails the test unless got is an error reply that holds want.
func failsWith(t *testing.T, got wire.ExtractReply, want string) {
	t.Helper()
	if got.Error == nil || !strings.Contains(*got.Error, want) {
		t.Fatalf("got %q, want an error with %q", shown(got), want)
	}
}

// pipe is the file azure-pipelines.yml holding data, the request's first.
func pipe(data string) wire.File { return accepttest.File("azure-pipelines.yml", data) }

// read extracts spec from the pipeline data and the other files.
func read(t *testing.T, spec, data string, more ...wire.File) wire.ExtractReply {
	t.Helper()
	return ext.Extract(t, spec, append([]wire.File{pipe(data)}, more...)...)
}
