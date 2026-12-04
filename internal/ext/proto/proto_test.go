package proto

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

// extractPath builds the spec of path and sends it with files in an
// extract request, and returns the reply, read as errata reads it.
func extractPath(t tb, path string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractBounded(t, path, 32<<20, files...)
}

// extractBounded is extractPath with a request of max_bytes maxBytes.
func extractBounded(t tb, path string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	spec, err := json.Marshal(map[string]string{"path": path})
	if err != nil {
		t.Fatal(err)
	}
	b := buildOne(t, string(spec))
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
		s += " key " + *v.Key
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

// describe offers protocol 1 and the plugin chooses it, naming itself proto
// at its version, with path its one field, required. Planted break: Where
// set to file, which a files entry then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	if d.Protocol != 1 || d.Name != "proto" || d.Version != Version || d.Where != wire.WhereFiles ||
		len(d.Fields) != 1 || d.Fields[0] != (wire.Field{Name: "path", Type: wire.TypeString, Required: true}) {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, which errata names in its message. Planted break: describe
// choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "proto" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// breaks: checkProtocol passing protocol 2; Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                     "written in protocol 2, and errata-ext-proto speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:           "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                         "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"path": "package"}, "files": []}`:                        `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"path": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: path "": column 1`,
		`{"op": "describe", "protocols": null}`:                                                             "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-proto: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "proto" {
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

// A build writes the path one way and describes flat values any of which
// may be marked not literal. Planted breaks: written writing the path as
// the spec gave it; built describing NotLiteral false.
func TestBuildWritesThePathOneWay(t *testing.T) {
	for _, path := range []string{
		"package", "syntax", "edition", "option.go_package", "option[*]",
		"message.Order.field.id", "message[*].field[*]", "message.A.message.B.enum.C.value.X",
		"enum.Status.value.ACTIVE.option.deprecated", "service.Orders.rpc.Get",
		"service[*].rpc[*].option.(google.api.http).get", "message.M.reserved.number",
		"enum.E.reserved.name", "option.(.my.ext).size", "message.M.option.features.field_presence",
	} {
		spec, _ := json.Marshal(map[string]string{"path": path})
		got := buildOne(t, string(spec))
		if got.Error != nil || string(got.Spec) != string(spec) {
			t.Errorf("%s: got %s, %v", path, got.Spec, got.Error)
			continue
		}
		d := got.Description
		if d.Label != "proto" || !d.NotLiteral || d.Shape != wire.ShapeFlat || len(d.Fields) != 0 || len(d.Reads) != 0 {
			t.Errorf("%s: the description %+v", path, d)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error; a path that does not parse names the column it
// stops at, and one that ends where no one value is names what may follow.
// Planted breaks, each its row's: parseSpec decoding with json.Unmarshal;
// parsePath passing a step follows does not list; holds taking message;
// named passing a name that starts with a digit; optionPart passing an
// empty name in parentheses; stepAt taking reserved[*].
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"Path": "package"}`:                    `the member "Path" must be written "path"`,
		`{"path": "package", "file": "x"}`:       `unknown field "file"`,
		`{}`:                                     "path is required",
		`{"path": ""}`:                           `path "": column 1: a path starts with one of package, syntax, edition, option, message, enum, service`,
		`{"path": "field.x"}`:                    `path "field.x": column 1: a path starts with one of`,
		`{"path": "message.M.rpc.x"}`:            `path "message.M.rpc.x": column 11: after message a path names one of field, message, enum, option, reserved`,
		`{"path": "message.M"}`:                  `path "message.M" selects a message, which holds no one value; name one of field, message, enum, option, reserved in it`,
		`{"path": "service[*]"}`:                 `selects a service, which holds no one value; name one of rpc, option in it`,
		`{"path": "message"}`:                    `path "message": column 8: after message a path names one, as message.name, or every one, as message[*]`,
		`{"path": "message.2fa.field.x"}`:        `path "message.2fa.field.x": column 9: a name starts with a letter or _`,
		`{"path": "message..field.x"}`:           `column 9: a name starts with a letter or _`,
		`{"path": "package.x"}`:                  `path "package.x": column 9: a path ends after package`,
		`{"path": "message.M field.x"}`:          `column 10: a step ends at a dot`,
		`{"path": "message.M.reserved.numbers"}`: `column 20: after reserved a path names number or name`,
		`{"path": "message.M.reserved[*]"}`:      `column 19: after reserved a path names number or name`,
		`{"path": "option.()"}`:                  `column 8: an option's name is names with a dot between each, any of them a full name in parentheses`,
		`{"path": "option.(a..b)"}`:              `an option's name is names`,
		`{"path": "option.(a"}`:                  `an option's name is names`,
		`{"path": "option.a b"}`:                 `an option's name is names`,
		`{"path": "option.a."}`:                  `an option's name is names`,
		`{"path": "option.9a"}`:                  `an option's name is names`,
		`{"path": "enum.E.value.V.option[*].x"}`: `column 26: a path ends after option`,
		`{"path": "enum.E.value.V.field.x"}`:     `after value a path names one of option`,
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}
