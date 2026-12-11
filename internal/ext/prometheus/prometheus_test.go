package prometheus

import (
	"bytes"
	"encoding/json"
	"slices"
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

// prom and am are the two kinds at the version their mains give them.
var (
	prom = kind{name: prometheusKind.name, version: Version, fields: prometheusKind.fields, parse: prometheusKind.parse, speaks: prometheusKind.speaks}
	am   = kind{name: alertmanagerKind.name, version: "9.9.9", fields: alertmanagerKind.fields, parse: alertmanagerKind.parse, speaks: alertmanagerKind.speaks}
)

// respond sends req, marshalled, to k and returns the reply, failing the
// test on an error.
func respond(t tb, k kind, req any) []byte {
	t.Helper()
	in, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := k.respond(in)
	if err != nil {
		t.Fatalf("%s: %v", in, err)
	}
	return out
}

// buildOne sends spec, a JSON object, to k in a build request of one
// entry and returns its result, read as errata reads it.
func buildOne(t tb, k kind, spec string) wire.Built {
	t.Helper()
	out := respond(t, k, wire.BuildRequest{Protocol: 1, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	return reply.Built[0]
}

// refusal is the error k's build of spec replies with, or "" when it
// builds.
func refusal(t *testing.T, k kind, spec string) string {
	t.Helper()
	b := buildOne(t, k, spec)
	if b.Error == nil {
		return ""
	}
	return *b.Error
}

// file is a file of an extract request.
func file(path, data string) wire.File { return wire.File{Path: path, Data: []byte(data)} }

// extractSpec builds spec with k and sends it with files in an extract
// request, and returns the reply, read as errata reads it.
func extractSpec(t tb, k kind, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractBounded(t, k, spec, 32<<20, files...)
}

// extractBounded is extractSpec with a request of max_bytes maxBytes.
func extractBounded(t tb, k kind, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, k, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	out := respond(t, k, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: append([]wire.File{}, files...), Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
}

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

// Each plugin describes itself under its own name and release, with its
// own fields, when errata offers protocol 1, and offers the versions it
// speaks when errata does not: 1 and 5 for prometheus, 1 for alertmanager.
// Planted breaks: Alertmanager describing at Version; describe naming
// prometheus for both.
func TestEachPluginDescribesItself(t *testing.T) {
	for _, c := range []struct {
		k       kind
		version string
		fields  string
		speaks  []int
	}{{prom, Version, "job group alert record key names annotation", []int{1, 5}}, {am, "9.9.9", "receiver route key names", []int{1}}} {
		var d wire.DescribeReply
		if err := wire.Decode(respond(t, c.k, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}}), &d); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range d.Fields {
			names = append(names, f.Name)
		}
		if d.Protocol != 1 || d.Name != c.k.name || d.Version != c.version || d.Where != wire.WhereFiles || strings.Join(names, " ") != c.fields {
			t.Errorf("%s describes itself as %+v", c.k.name, d)
		}
		v, err := wire.ReadVersion(respond(t, c.k, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2}}))
		if err != nil || v.Chose() || !slices.Equal(v.Protocols, c.speaks) || v.Name != c.k.name {
			t.Errorf("%s offered 2 alone: %+v, %v", c.k.name, v, err)
		}
	}
}

// Offered protocols 1 to 5, prometheus chooses 5, names extract and says
// it reads rendered objects, and reads a PrometheusRule from a render's
// document in a request written in 5; alertmanager, whose configuration
// is no Kubernetes object, chooses 1 and says nothing of a render.
// Planted breaks: prometheusKind speaking 1 alone; describe leaving
// rendered unset; alertmanagerKind speaking 5; checkProtocol passing 1
// alone.
func TestPrometheusSpeaksProtocol5(t *testing.T) {
	offered := wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3, 4, 5}}
	var d wire.DescribeReply
	if err := wire.Decode(respond(t, prom, offered), &d); err != nil || d.Check() != nil || d.Protocol != 5 || !d.Rendered || !slices.Equal(d.Operations, []string{"extract"}) {
		t.Fatalf("prometheus describes itself as %+v, %v", d, err)
	}
	d = wire.DescribeReply{}
	if err := wire.Decode(respond(t, am, offered), &d); err != nil || d.Protocol != 1 || d.Rendered {
		t.Fatalf("alertmanager describes itself as %+v, %v", d, err)
	}
	var b wire.BuildReply
	if err := wire.Decode(respond(t, prom, wire.BuildRequest{Protocol: 5, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(`{"alert": "Down", "key": "for"}`)}}}), &b); err != nil || len(b.Built) != 1 || b.Built[0].Error != nil {
		t.Fatalf("build in protocol 5: %+v, %v", b, err)
	}
	doc := "---\n" + `{"apiVersion":"monitoring.coreos.com/v1","kind":"PrometheusRule","metadata":{"name":"r"},"spec":{"groups":[{"name":"g","rules":[{"alert":"Down","expr":"up == 0","for":"5m"}]}]}}` + "\n"
	got := respond(t, prom, wire.ExtractRequest{Protocol: 5, Op: wire.OpExtract, Spec: b.Built[0].Spec, Files: []wire.File{file("k/rules.yaml", doc)}, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
	if !strings.Contains(string(got), `"text":"5m"`) {
		t.Errorf("extract in protocol 5: %s", got)
	}
}

// A request the plugin cannot answer exits 2, writes nothing on stdout and
// names the plugin and the reason on stderr; a request it answers exits 0.
// Planted breaks: main returning 0 on an error; checkProtocol passing 2.
func TestARequestItCannotAnswerExits2(t *testing.T) {
	for req, want := range map[string]string{
		`not json`:         "no JSON object",
		`{"op": "render"}`: `op is "render"`,
		`{"protocol": 2, "op": "build", "entries": []}`:                                                       "written in protocol 2, and errata-ext-alertmanager speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:             "written in protocol 2",
		`{"protocol": 1, "op": "extract", "spec": {"names": "x"}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: names is "x"`,
		`{"op": "describe"}`:               "protocols",
		`{"protocol": 1, "op": "build"}`:   "entries",
		`{"protocol": 1, "op": "extract"}`: "spec",
	} {
		var stdout, stderr bytes.Buffer
		code := Alertmanager("1.0.0", strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-alertmanager: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want 2 naming %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"name":"prometheus"`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

// A build replies with one result for each entry, in order: a spec it
// reads, written one way, with a description of a flat value that may be
// not literal, or the reason it refuses one. Planted break: built
// describing the values as literal.
func TestABuildRepliesForEachEntry(t *testing.T) {
	out := respond(t, prom, wire.BuildRequest{Protocol: 1, Op: wire.OpBuild, Entries: []wire.Entry{
		{Rule: "a", Spec: json.RawMessage(`{"job": "node", "key": "labels['env']"}`)},
		{Rule: "b", Spec: json.RawMessage(`{"job": "node"}`)},
	}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatal(err)
	}
	if len(reply.Built) != 2 || string(reply.Built[0].Spec) != `{"job":"node","key":"labels.env"}` || reply.Built[1].Error == nil {
		t.Fatalf("got %s", out)
	}
	d := reply.Built[0].Description
	if d.Label != "prometheus" || !d.NotLiteral || d.Shape != wire.ShapeFlat || len(d.Fields) != 0 || len(d.Reads) != 0 {
		t.Errorf("description %+v", d)
	}
}

// A message names one file by its path and several by how many. Planted
// break: filesText naming the first of many.
func TestFilesTextNamesTheFiles(t *testing.T) {
	if got := filesText([]wire.File{file("a.yml", ""), file("b.yml", "")}); got != "the 2 files" {
		t.Errorf("got %q", got)
	}
	if got := filesText([]wire.File{file("a.yml", "")}); got != "a.yml" {
		t.Errorf("got %q", got)
	}
}
