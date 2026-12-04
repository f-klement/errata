package pythontool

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
func extractWith(t tb, maxBytes int64, spec string, files ...wire.File) wire.ExtractReply {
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

// extractReply is extractWith at errata's default max_bytes, 32 MiB.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractWith(t, 32<<20, spec, files...)
}

// shown are the values of an extract reply, each as file:line=text, with
// (not literal) after one that is, or the reply's error or no_value as
// error: and no value:.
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
		out = append(out, s)
	}
	return out
}

// files are a request's files from path, text pairs.
func files(pairs ...string) []wire.File {
	out := make([]wire.File, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, file(pairs[i], pairs[i+1]))
	}
	return out
}

// describe offers protocol 1 and the plugin chooses it, naming itself
// python-tool at its version, reading files, with its fields in order and
// tool and key required. Planted break: Where set to file, which reads one
// file a request.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+":"+f.Type+":"+strconv.FormatBool(f.Required))
	}
	if d.Protocol != 1 || d.Name != "python-tool" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "tool:string:true key:string:true dir:string:false" {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak. Planted break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "python-tool" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes dir out, "." for the root, so an entry that leaves it
// out and one that writes it are one place, and the label names the tool.
// Every description may hold not literal values, flat, reading no other
// extractor. Planted breaks: written leaving dir as written; cleanDir
// keeping a trailing /; built describing NotLiteral false.
func TestBuildWritesTheDirOut(t *testing.T) {
	for spec, want := range map[string]string{
		`{"tool": "ruff", "key": "line-length"}`:                      `{"tool":"ruff","key":"line-length","dir":"."}`,
		`{"tool": "ruff", "key": "line-length", "dir": "."}`:          `{"tool":"ruff","key":"line-length","dir":"."}`,
		`{"tool": "mypy", "key": "strict", "dir": "services/api/"}`:   `{"tool":"mypy","key":"strict","dir":"services/api"}`,
		`{"tool": "coverage", "key": "run.branch", "dir": "a"}`:       `{"tool":"coverage","key":"run.branch","dir":"a"}`,
		`{"tool": "ruff", "key": "lint.isort.known-first-party"}`:     `{"tool":"ruff","key":"lint.isort.known-first-party","dir":"."}`,
		`{"tool": "pyright", "key": "typeCheckingMode", "dir": "./"}`: `{"tool":"pyright","key":"typeCheckingMode","dir":"."}`,
	} {
		b := buildOne(t, spec)
		if b.Error != nil || string(b.Spec) != want {
			t.Errorf("%s: got %s, %v, want %s", spec, b.Spec, b.Error, want)
			continue
		}
		var s struct{ Tool string }
		_ = json.Unmarshal(b.Spec, &s)
		if d := b.Description; d.Label != "python-tool, "+s.Tool || !d.NotLiteral || d.Shape != wire.ShapeFlat || len(d.Reads) != 0 {
			t.Errorf("%s: got %+v", spec, d)
		}
	}
}

// A spec the kind cannot read is refused with the reason. Planted breaks,
// each its row's: parseSpec decoding with json.Unmarshal; toolNamed
// passing an unknown tool; checkKey passing an empty part, a part of other
// characters, or a coverage key of one part; cleanDir passing an absolute
// dir, a .., or a backslash.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"tool": "ruff", "Key": "a"}`:              `the member "Key" must be written "key"`,
		`{"tool": "ruff", "key": "a", "key": "b"}`:  `the member "key" is written twice`,
		`{"tool": "ruff", "key": "a", "file": "x"}`: `unknown field "file"`,
		`{"key": "a"}`:                                   "tool and key are required",
		`{"tool": "ruff"}`:                               "tool and key are required",
		`{"tool": "tox", "key": "a"}`:                    `tool is "tox"; write one of ruff, black, mypy, pyright, pytest, flake8, isort, coverage, pylint`,
		`{"tool": "ruff", "key": ""}`:                    `key is ""`,
		`{"tool": "ruff", "key": "lint..select"}`:        `key is "lint..select"`,
		`{"tool": "ruff", "key": "line length"}`:         `key is "line length"`,
		`{"tool": "coverage", "key": "branch"}`:          `key "branch" has 1 parts, and a key of coverage has 2: a section and an option, such as run.branch`,
		`{"tool": "mypy", "key": "mypy.strict"}`:         `key "mypy.strict" has 2 parts, and a key of mypy has 1`,
		`{"tool": "ruff", "key": "a", "dir": "/etc"}`:    `dir is "/etc"`,
		`{"tool": "ruff", "key": "a", "dir": "a/../.."}`: `dir is "a/../.."`,
		`{"tool": "ruff", "key": "a", "dir": "a\\b"}`:    `dir is "a\\b"`,
		`{"tool": "ruff", "key": "a", "dir": "a//b"}`:    `dir is "a//b"`,
		`{"tool": "ruff", "key": "a", "dir": "./a"}`:     `dir is "./a"`,
		`[1]`:                     "an object is required",
		`{"tool": 1, "key": "a"}`: "cannot unmarshal",
		`{"tool": "ruff", "key": "` + strings.Repeat("a", 129) + `"}`: "key is",
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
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
		`{"protocol": 2, "op": "build", "entries": []}`:                                                                  "written in protocol 2, and errata-ext-python-tool speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:                        "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                                      "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"tool": "ruff", "key": "a"}, "files": []}`:                            `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"tool": "x", "key": "a"}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: tool is "x"`,
		`{"op": "describe", "protocols": null}`:                                                                          "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-python-tool: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "python-tool" {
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
