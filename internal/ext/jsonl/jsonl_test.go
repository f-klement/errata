package jsonl

import (
	"bytes"
	"encoding/json"
	"errors"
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

// refusal is the error a build of spec replies with, or "" when it builds.
func refusal(t *testing.T, spec string) string {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error == nil {
		return ""
	}
	return *b.Error
}

// file is a file of an extract request.
func file(path, data string) wire.File { return wire.File{Path: path, Data: []byte(data)} }

// extractWith sends spec, as a build writes it out, and files in an
// extract request with maxBytes, and returns the reply, read as errata
// reads it.
func extractWith(t tb, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
}

// extractReply is extractWith at the default max_bytes.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractWith(t, spec, 32<<20, files...)
}

// shown are the values of an extract reply, each as file:line=text, a
// mapping as its JSON, with [key] and {condition} when set, or the reply's
// error or no_value as error: and no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "="
		if v.Text != nil {
			s += *v.Text
		} else {
			s += mustJSON(v.Data)
		}
		if v.Key != nil {
			s += " [" + *v.Key + "]"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return out
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// describe offers protocol 1 and the plugin chooses it, naming itself
// jsonl at its version, with its fields in order and path required.
// Planted break: Where set to file, which a files entry then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+":"+f.Type)
	}
	if d.Protocol != 1 || d.Name != "jsonl" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path:string where:map as:string fields:map" || !d.Fields[0].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, protocol 1 alone, which errata names in its message. Planted
// break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "jsonl" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out as the extract request carries it back, and
// describes its values as the json kind describes its own: flat, mappings,
// or records of the fields in name order. Planted breaks: written leaving
// where out; description calling every shape flat.
func TestBuildWritesTheSpecAndItsShape(t *testing.T) {
	for _, c := range []struct{ spec, written, shape, fields string }{
		{`{"path": "level"}`, `{"path":"level"}`, "flat", ""},
		{`{"path": "$", "where": [{"key": "type", "value": "audit"}]}`, `{"path":"$","where":[{"key":"type","value":"audit"}]}`, "flat", ""},
		{`{"path": "$", "as": "map"}`, `{"path":"$","as":"map"}`, "map", ""},
		{`{"path": "$", "as": "record", "fields": [{"key": "z", "value": "a"}, {"key": "b", "value": "c"}]}`, `{"path":"$","as":"record","fields":[{"key":"z","value":"a"},{"key":"b","value":"c"}]}`, "record", "b z"},
		{`{"path": "a", "where": []}`, `{"path":"a"}`, "flat", ""},
	} {
		b := buildOne(t, c.spec)
		if b.Error != nil || string(b.Spec) != c.written || b.Description.Label != "jsonl" || b.Description.Shape != c.shape ||
			strings.Join(b.Description.Fields, " ") != c.fields || b.Description.NotLiteral || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s %+v, %v", c.spec, b.Spec, b.Description, b.Error)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error: the json kind's own for the path, as and fields.
// Planted breaks, each its row's: parseSpec decoding with json.Unmarshal,
// not wire.DecodeSpec; path not required; check skipping CheckAs, or
// once for where, or for fields.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"path": "a", "Where": []}`:                            `the member "Where" must be written "where"`,
		`{"path": "a", "embedded": []}`:                         `unknown field "embedded"`,
		`{"where": []}`:                                         "path is required",
		`{"path": ""}`:                                          "jsonl: path is required",
		`{"path": "a[?@.b != 1]"}`:                              "operator != is not supported",
		`{"path": "a", "as": "list"}`:                           `jsonl: as "list" is not one errata reads`,
		`{"path": "a", "fields": [{"key": "x", "value": "y"}]}`: "fields takes as: record",
		`{"path": "a", "as": "record"}`:                         "as: record takes fields",
		`{"path": "a", "where": [{"key": "n", "value": "1"}, {"key": "n", "value": "2"}]}`:                  `where names the member "n" twice`,
		`{"path": "a", "as": "record", "fields": [{"key": "n", "value": "a"}, {"key": "n", "value": "b"}]}`: `fields names the field "n" twice`,
		`[1]`:         "an object is required",
		`{"path": 1}`: "cannot unmarshal",
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// breaks: checkProtocol passing protocol 2; Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                     "written in protocol 2, and errata-ext-jsonl speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:           "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                         "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"path": "a"}, "files": []}`:                              `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"path": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: jsonl: path is required`,
		`{"op": "describe", "protocols": null}`:                                                             "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-jsonl: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0. Planted break: Main
// writing the request back instead of the reply.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "jsonl" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
}

// Main fails on a stdin it cannot read, and on a stdout it cannot write.
// Planted break: Main ignoring the write's error.
func TestMainFailsOnABrokenStream(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(failing{}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdin: exit %d, stderr %q", code, stderr.String())
	}
	stderr.Reset()
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), failing{}, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdout: exit %d, stderr %q", code, stderr.String())
	}
}

// failing is a stream that fails every read and write.
type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

var errBroken = errors.New("broken")
