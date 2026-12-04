package maven

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// tb is what the helpers need of a test, so a property test's *rapid.T
// can call them too.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// respond sends req, marshalled, and returns the reply, failing the test
// on an error.
func respond(t tb, req any) []byte {
	t.Helper()
	in, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Respond(in)
	if err != nil {
		t.Fatalf("%s: %v", in, err)
	}
	return out
}

// buildOne sends spec, a JSON object, in a build request of one entry and
// returns its result, read as errata reads it.
func buildOne(t tb, spec string) wire.Built {
	t.Helper()
	out := respond(t, wire.BuildRequest{Protocol: 1, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	return reply.Built[0]
}

// file is a file of an extract request.
func file(path, data string) wire.File { return wire.File{Path: path, Data: []byte(data)} }

// extractSpec builds spec, a JSON object, and sends it with files in an
// extract request of max_bytes maxBytes, and returns the reply, read as
// errata reads it.
func extractSpec(t tb, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("%s is refused: %s", spec, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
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
	r := extractSpec(t, spec, 1<<20, files...)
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
