package maven

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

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

// got is what reading path from files gives, as one string: each value as
// text@file:line, with a ? before one not literal and " if <condition>"
// after one with a condition, joined by " | "; or "error: <message>", or
// "none: <reason>".
func got(t tb, path string, files ...wire.File) string {
	t.Helper()
	return gotSpec(t, `{"path": `+strconv.Quote(path)+`}`, files...)
}

// gotSpec is got for a whole spec.
func gotSpec(t tb, spec string, files ...wire.File) string {
	t.Helper()
	r := ext.Within(1<<20).Extract(t, spec, files...)
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "none: " + *r.NoValue
	}
	return shown(r.Values)
}

// shown writes values as got does.
func shown(values []wire.Value) string {
	var parts []string
	for _, v := range values {
		s := *v.Text + "@" + v.File + ":" + strconv.Itoa(v.Line)
		if v.NotLiteral {
			s = "?" + s
		}
		if v.Condition != nil {
			s += " if " + *v.Condition
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " | ")
}

// pomText is a POM file's text: a project element around body.
func pomText(body string) string {
	return "<project xmlns=\"http://maven.apache.org/POM/4.0.0\">\n" + body + "</project>\n"
}

// inContext is the spec of path with context, the files read only as
// the others' parents and BOMs.
func inContext(path string, context ...string) string {
	c, _ := json.Marshal(context)
	return `{"path": ` + strconv.Quote(path) + `, "context": ` + string(c) + `}`
}

// check fails t unless what reading path, or a spec when it is a JSON
// object, from files gives is want, or starts with it when want ends in
// "...".
func check(t *testing.T, name, path, want string, files ...wire.File) {
	t.Helper()
	spec := path
	if !strings.HasPrefix(path, "{") {
		spec = `{"path": ` + strconv.Quote(path) + `}`
	}
	g := gotSpec(t, spec, files...)
	prefix, isPrefix := strings.CutSuffix(want, "...")
	if g != want && (!isPrefix || !strings.HasPrefix(g, prefix)) {
		t.Errorf("%s: %s gives\n  %s\nwant\n  %s", name, path, g, want)
	}
}
