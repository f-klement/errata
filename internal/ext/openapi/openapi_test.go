package openapi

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

// file is a file of an extract request.
func file(path, data string) wire.File { return wire.File{Path: path, Data: []byte(data)} }

// extractSpec builds spec, a JSON object, and sends it with files in an
// extract request, and returns the reply, read as errata reads it.
func extractSpec(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractBounded(t, spec, 32<<20, files...)
}

// extractBounded is extractSpec with a request of max_bytes maxBytes.
func extractBounded(t tb, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: append([]wire.File{}, files...), Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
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

// describe offers protocol 1 and the plugin chooses it, naming itself
// openapi at its version, with its two fields, neither required, since
// an entry takes one or the other. Planted break: Where set to file,
// which an entry with the files its $refs name then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
		if f.Required || f.Type != wire.TypeString {
			t.Errorf("the field %+v", f)
		}
	}
	if d.Protocol != 1 || d.Name != "openapi" || d.Version != Version || d.Where != wire.WhereFiles || strings.Join(names, " ") != "path select" {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak. Planted break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "openapi" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A spec takes a path or a selector, never both, and a path that does not
// parse is refused naming its column; a path is written back one way and
// a selector as it is, and only a path may give a value marked not
// literal. A dot with no key after it is refused, which a path written
// back as "" was until the fuzz target found it. Planted breaks: parseSpec
// passing both a path and a selector; name taking an empty key;
// built marking a selector's values as possibly not literal.
func TestASpecTakesAPathOrASelector(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                               "path or select is required",
		`{"path": "a", "select": "paths"}`: "path and select both choose the values",
		`{"select": "tags"}`:               `select is "tags", none of paths, operation_ids, server_urls`,
		`{"path": ""}`:                     `path is ""`,
		`{"path": "$"}`:                    `path is "$"`,
		`{"path": "paths./pets"}`:          `column 7: a key after a dot starts with a letter or _`,
		`{"path": "a[x]"}`:                 "column 3: write [*], an index",
		`{"path": "a[01]"}`:                "column 3: an index is 0",
		`{"path": "a[0"}`:                  "column 4: ] is missing",
		`{"path": "a["}`:                   "column 3: [ is not closed",
		`{"path": "a['x"}`:                 "the quoted key is not closed",
		`{"path": "a['\\x']"}`:             `in a quoted key a backslash is written \\ and the quote \'`,
		`{"path": "a\u0001"}`:              "column 2: a path holds no control character",
		`{"path": "."}`:                    "column 2: a key after a dot starts with a letter or _",
		`{"path": "a."}`:                   "column 3: a key after a dot starts with a letter or _",
		`{"path": "a b"}`:                  "column 2: a step starts with . or [",
		`{"path": "paths['/p']['$ref']"}`:  "column 12: a $ref is followed",
		`{"path": "x", "file": "a.yaml"}`:  "unknown field",
	} {
		b := buildOne(t, spec)
		if b.Error == nil || !strings.Contains(*b.Error, want) {
			t.Errorf("%s: got %+v, want a refusal with %q", spec, b, want)
		}
	}
	for spec, want := range map[string]string{
		`{"path": "$.servers[*].url"}`:            `{"path":"servers[*].url"}`,
		`{"path": "paths[\"/pets\"]['get'].x-y"}`: `{"path":"paths[\"/pets\"].get.x-y"}`,
		`{"path": "a['it''s']"}`:                  "",
		`{"path": "a['\\'\\\\']"}`:                `{"path":"a[\"'\\\\\"]"}`,
		`{"path": "ä.b"}`:                         `{"path":"ä.b"}`,
		`{"select": "server_urls"}`:               `{"select":"server_urls"}`,
	} {
		b := buildOne(t, spec)
		if want == "" {
			if b.Error == nil {
				t.Errorf("%s: built %s", spec, b.Spec)
			}
			continue
		}
		if b.Error != nil || string(b.Spec) != want {
			t.Errorf("%s: got %s %v, want %s", spec, b.Spec, b.Error, want)
			continue
		}
		if b.Description.NotLiteral != strings.Contains(spec, "path") {
			t.Errorf("%s: not_literal %v", spec, b.Description.NotLiteral)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr. Planted breaks: checkProtocol passing protocol 2;
// Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                     "written in protocol 2, and errata-ext-openapi speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:           "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                         "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"path": "a"}, "files": []}`:                              `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"path": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: path is ""`,
		`{"op": "describe", "protocols": null}`:                                                             "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-openapi: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "openapi" {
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
