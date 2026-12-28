package dockerbuild

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// bakeEnv starts the condition of a bake value the environment docker
// buildx bake runs in may replace, before the variables' names.
const bakeEnv = "unless the environment docker buildx bake runs in sets "

// file is a file of an extract request.
func file(path, data string) wire.File { return accepttest.File(path, data) }

// shown is each value of an extract reply as file:line=text, with
// " (not literal)" when it is marked so, the key as " key k" and the
// condition as " when c"; or the reply's error or no_value as error: and
// no value:.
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
		if v.Key != nil {
			s += " key " + *v.Key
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
	if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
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
