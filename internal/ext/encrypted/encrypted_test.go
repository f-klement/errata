package encrypted

import (
	"bytes"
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

// shown are the values of an extract reply, each as file:line=text, with
// ~ after the line for a value not literal, [key] and {condition} when
// set, or the reply's error or no_value as error: and no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line)
		if v.NotLiteral {
			s += "~"
		}
		s += "=" + *v.Text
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

// same fails the test unless got, as shown writes it, is want.
func same(t *testing.T, what string, got wire.ExtractReply, want ...string) {
	t.Helper()
	if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\ngot  %q\nwant %q", what, g, want)
	}
}

// describe offers protocol 1 and the plugin chooses it, naming itself
// encrypted at its version, with its fields in order and read required.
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
	if d.Protocol != 1 || d.Name != "encrypted" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "read:string path:string name:string type:string" || !d.Fields[0].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, protocol 1 alone. Planted break: describe choosing 1
// whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "encrypted" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out as the extract request carries it back, and
// describes flat values that may be not literal, labelled with the read.
// Planted breaks: written leaving name out; the description's not_literal
// false, which errata would refuse every encrypted value under.
func TestBuildWritesTheSpec(t *testing.T) {
	for _, c := range []struct{ spec, written, label string }{
		{`{"read": "keys"}`, `{"read":"keys"}`, "encrypted, keys"},
		{`{"read": "values", "path": "data.password"}`, `{"read":"values","path":"data.password"}`, "encrypted, values"},
		{`{"read": "recipients", "type": "age"}`, `{"read":"recipients","type":"age"}`, "encrypted, recipients"},
		{`{"read": "secret_refs", "name": "db"}`, `{"read":"secret_refs","name":"db"}`, "encrypted, secret_refs"},
	} {
		b := buildOne(t, c.spec)
		if b.Error != nil || string(b.Spec) != c.written || b.Description.Label != c.label || b.Description.Shape != wire.ShapeFlat ||
			!b.Description.NotLiteral || len(b.Description.Fields) != 0 || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s %+v, %v", c.spec, b.Spec, b.Description, b.Error)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: parseSpec decoding
// with json.Unmarshal, not wire.DecodeSpec; read not required; takePath
// passing a path to another read; takeName passing recipients; takeType
// passing a type to keys.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"read": "keys", "Path": "a"}`: `the member "Path" must be written "path"`,
		`{"read": "keys", "file": "a"}`: `unknown field "file"`,
		`{}`:                            "read is required: one of keys, values, recipients",
		`{"read": "data"}`:              `read is "data", which is none of keys, values`,
		`{"read": "values"}`:            "read: values needs path",
		`{"read": "values", "path": "a[?@.b != 1]"}`: "operator != is not supported",
		`{"read": "keys", "path": "a"}`:              "path is for read: values, and this entry reads keys",
		`{"read": "recipients", "name": "db"}`:       "read: recipients reads a SOPS file's metadata",
		`{"read": "lastmodified", "name": "db"}`:     "read: lastmodified reads a SOPS file's metadata",
		`{"read": "scope", "name": ""}`:              "name is empty",
		`{"read": "keys", "type": "age"}`:            "type keeps one type of master key, for read: recipients",
		`{"read": "recipients", "type": "aws"}`:      `type is "aws", which is none of kms, gcp_kms`,
		`[1]`:                                        "an object is required",
		`{"read": 1}`:                                "cannot unmarshal",
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// breaks: checkProtocol passing protocol 2; Main exiting 0 on an error.
func TestMainRefusesARequestThatBreaksTheProtocol(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "render"}`: `the request's op is "render"`,
		`{"protocol": 2, "op": "build", "entries": []}`:                                                         "written in protocol 2",
		`{"protocol": 2, "op": "extract", "spec": {"read": "keys"}, "files": [], "values": {}, "max_bytes": 1}`: "written in protocol 2",
		`{"protocol": 1, "op": "extract", "spec": {"read": "x"}, "files": [], "values": {}, "max_bytes": 1}`:    "the extract request's spec",
		`nope`: "no JSON object",
	} {
		var stdout, stderr bytes.Buffer
		if code := Main(strings.NewReader(req), &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 2 with %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"name":"encrypted"`) {
		t.Errorf("a describe: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
