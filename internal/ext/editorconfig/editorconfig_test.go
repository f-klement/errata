package editorconfig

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
	out := respond(t, wire.BuildRequest{Protocol: 3, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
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

// extractReply sends spec, as a build writes it out, and files in an
// extract request of protocol 3, and returns the reply, read as errata
// reads it.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	if files == nil {
		files = []wire.File{}
	}
	out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
}

// spec is the spec of path and key as a config writes it.
func specOf(path, key string) string {
	out, _ := json.Marshal(map[string]string{"path": path, "key": key})
	return string(out)
}

// cells are the values of an extract reply, each as file:line=text, with
// [key] after it and "not literal" when it is not, or the reply's error or
// no_value as error: and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text + " [" + *v.Key + "]"
		if v.NotLiteral {
			c += " not literal"
		}
		out = append(out, c)
	}
	return out
}

// sameCells fails the test unless got is want.
func sameCells(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	g := cells(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// describe offers protocol 3 and the plugin chooses it, providing
// extract, naming itself editorconfig at its version, with its fields in
// order, both required. Planted break: Where set to file, which an entry
// whose search finds the files of several directories could not use.
func TestDescribeChoosesProtocol3(t *testing.T) {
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
		names = append(names, f.Name+":"+f.Type)
	}
	if d.Protocol != 3 || !d.Provides(wire.OpExtract) || d.Name != "editorconfig" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path:string key:string" || !d.Fields[0].Required || !d.Fields[1].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, protocol 3 alone, which errata names in its message: protocol
// 1 cannot show that a .editorconfig is not there. Planted break: describe
// choosing 3 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol3(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 3 || v.Name != "editorconfig" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out as errata keeps it, with the key lower case,
// and says the kind returns only literal values, flat, reading no other
// extractor. Planted breaks: written keeping the key's case; built
// describing NotLiteral true.
func TestBuildWritesTheSpecOut(t *testing.T) {
	b := buildOne(t, `{"path": "src/main.go", "key": "Indent_Style"}`)
	if b.Error != nil || string(b.Spec) != `{"path":"src/main.go","key":"indent_style"}` || b.Description.Label != "editorconfig" ||
		b.Description.NotLiteral || b.Description.Shape != wire.ShapeFlat || len(b.Description.Reads) != 0 {
		t.Fatalf("got %s, %+v, %v", b.Spec, b.Description, b.Error)
	}
}

// The build's description searches .editorconfig from the path's
// directory up to the root, as the cores look for it, so errata sends
// every one there is; a path at the root searches from the root. errata
// accepts the searches. Planted breaks: built searching without Up;
// built searching from the path itself.
func TestBuildSearchesUpFromThePathsDirectory(t *testing.T) {
	for p, dir := range map[string]string{"src/pkg/main.go": "src/pkg", "main.go": "."} {
		d := buildOne(t, specOf(p, "k")).Description
		if err := d.CheckSearches(wire.Protocol3); err != nil {
			t.Fatalf("%s: errata refuses the searches: %v", p, err)
		}
		got, _ := json.Marshal(d.Searches)
		want := `[{"dir":"` + dir + `","names":[".editorconfig"],"up":true}]`
		if string(got) != want {
			t.Errorf("%s: searches %s, want %s", p, got, want)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks: parseSpec decoding with
// json.Unmarshal, not wire.DecodeSpec; checkPath passing an empty name or
// a \; checkKey passing root or a leading [.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	long := strings.Repeat("a", maxPathLen+1)
	for spec, want := range map[string]string{
		`{"path": "a", "Key": "x"}`:                   `the member "Key" must be written "key"`,
		`{"path": "a", "key": "x", "key": "y"}`:       `the member "key" is written twice`,
		`{"path": "a", "key": "x", "dir": "b"}`:       `unknown field "dir"`,
		`{"key": "x"}`:                                "path is required",
		`{"path": "a"}`:                               "key is required",
		`{"path": "", "key": "x"}`:                    "is not names joined by /",
		`{"path": "a//b", "key": "x"}`:                "is not names joined by /",
		`{"path": "a/", "key": "x"}`:                  "is not names joined by /",
		`{"path": "../a", "key": "x"}`:                "is not names joined by /",
		`{"path": "/a", "key": "x"}`:                  "is not names joined by /",
		`{"path": "a/./b", "key": "x"}`:               "is not names joined by /",
		`{"path": "a\\b", "key": "x"}`:                `holds a \ or a control character`,
		`{"path": "a\nb", "key": "x"}`:                `holds a \ or a control character`,
		`{"path": "` + long + `", "key": "x"}`:        "longer than 4096",
		`{"path": "a", "key": ""}`:                    "key is empty",
		`{"path": "a", "key": " x"}`:                  "has blanks at an end",
		`{"path": "a", "key": "x\t"}`:                 "has blanks at an end",
		`{"path": "a", "key": "K"}`:                   "not printable ASCII",
		`{"path": "a", "key": "a=b"}`:                 "holds =, :, ; or #",
		`{"path": "a", "key": "a:b"}`:                 "holds =, :, ; or #",
		`{"path": "a", "key": "[a"}`:                  "starts with [",
		`{"path": "a", "key": "ROOT"}`:                "key root is no setting of a path",
		`{"path": "a", "key": "` + long[:1025] + `"}`: "longer than the 1024 every core reads",
		`[1]`:                     "an object is required",
		`{"path": 1, "key": "x"}`: "cannot unmarshal",
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%.80s: got %q, want it refused with %q", spec, got, want)
		}
	}
	if got := refusal(t, `{"path": "a", "key": "`+long[:1024]+`"}`); got != "" {
		t.Errorf("a key of 1024 bytes: %s", got)
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// breaks: checkProtocol passing protocol 1 or 2; Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 1, "op": "build", "entries": []}`:                                                      "written in protocol 1, and errata-ext-editorconfig speaks 3",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:            "written in protocol 2",
		`{"protocol": 3, "op": "build", "entries": [], "extra": 1}`:                                          "unknown field",
		`{"protocol": 3, "op": "extract", "spec": {"path": "a", "key": "k"}, "files": []}`:                   `"values" is missing`,
		`{"protocol": 3, "op": "extract", "spec": {"path": "a"}, "files": [], "values": {}, "max_bytes": 1}`: "the extract request's spec: key is required",
		`{"op": "describe", "protocols": null}`:                                                              "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-editorconfig: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0. Planted break: Main
// writing the request back instead of the reply.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1, 2, 3]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "editorconfig" {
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
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1, 2, 3]}`), failing{}, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdout: exit %d, stderr %q", code, stderr.String())
	}
}

// failing is a stream that fails every read and write.
type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

var errBroken = errors.New("broken")
