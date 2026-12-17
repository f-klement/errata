package taskrunner

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// tb is what the helpers need of a test, which a rapid.T has too.
type tb interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// respond answers req as Respond does, failing the test on an error.
func respond(t tb, req any) []byte {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Respond(data)
	if err != nil {
		t.Fatalf("Respond(%s): %v", data, err)
	}
	return out
}

// buildOne is the build reply's result for one entry of spec.
func buildOne(t tb, spec string) wire.Built {
	t.Helper()
	out := respond(t, wire.BuildRequest{Protocol: wire.Protocol, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	return reply.Built[0]
}

// file is a file of a request.
func file(name, text string) wire.File { return wire.File{Path: name, Data: []byte(text)} }

// extractReply is the reply to an extract request of spec, which must
// build, over files.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("the spec %s does not build: %s", spec, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: wire.Protocol, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	return reply
}

// cells is a reply written out: each value as file:line=text, with
// " (not literal)" and " [condition]" when they apply, or the error or the
// reason for no value.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		if v.Condition != nil {
			c += " [" + *v.Condition + "]"
		}
		out = append(out, c)
	}
	return out
}

// read is the cells of spec over files.
func read(t tb, spec string, files ...wire.File) string {
	t.Helper()
	return strings.Join(cells(extractReply(t, spec, files...)), "\n")
}

// expectCells fails the test unless spec over files reads want, or, for a
// want that starts with "error: " or "no value: ", a reply that starts so
// and holds the rest.
func expectCells(t *testing.T, spec, want string, files ...wire.File) {
	t.Helper()
	got := read(t, spec, files...)
	for _, prefix := range []string{"error: ", "no value: "} {
		if rest, ok := strings.CutPrefix(want, prefix); ok {
			if !strings.HasPrefix(got, prefix) || !strings.Contains(got, rest) {
				t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
			}
			return
		}
	}
	if got != want {
		t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
	}
}

// describe offers protocol 1 and the plugin chooses it, naming its fields;
// offered only another, it answers with the version it speaks. Planted
// break: describe answering protocol 3.
func TestDescribeChoosesProtocol1(t *testing.T) {
	var reply wire.DescribeReply
	if err := json.Unmarshal(respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}}), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Protocol != 1 || reply.Name != "taskrunner" || reply.Where != wire.WhereFiles || len(reply.Fields) != 6 || reply.Fields[0].Name != "format" || !reply.Fields[0].Required {
		t.Fatalf("describe: %+v", reply)
	}
	var v wire.Version
	if err := json.Unmarshal(respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2}}), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Protocols) != 1 || v.Protocols[0] != 1 {
		t.Fatalf("offered 2 alone: %+v", v)
	}
}

// A request the plugin cannot answer is an error: no JSON, an unknown op,
// another protocol. Planted break: checkProtocol passing 3.
func TestARequestOutsideTheProtocolIsAnError(t *testing.T) {
	for req, want := range map[string]string{
		`[`:               "no JSON object",
		`{"op":"render"}`: "none of describe, build and extract",
		`{"op":"build","protocol":3,"entries":[]}`: "speaks 1",
	} {
		if _, err := Respond([]byte(req)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want one naming %q", req, err, want)
		}
	}
}

// A spec is refused for what it cannot read, each naming the reason; one
// that builds is written back with its context sorted. Planted breaks:
// pick passing two of var, env and setting; checkName passing a just name
// that starts with a digit; check passing env for ninja.
func TestASpecIsRefusedForWhatItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                                           "format is required",
		`{"format":"make","var":"x"}`:                  `format is "make"`,
		`{"format":"just"}`:                            "give one of var, env and setting",
		`{"format":"just","var":"a","env":"b"}`:        "the entry gives 2",
		`{"format":"just","env":"A"}`:                  "env reads a Taskfile's env entries",
		`{"format":"ninja","env":"A"}`:                 "env reads a Taskfile's env entries",
		`{"format":"ninja","setting":"shell"}`:         "setting reads a justfile's set statements",
		`{"format":"just","setting":"shell","in":"b"}`: "leave in out",
		`{"format":"task","var":"A","in":""}`:          "in is empty",
		`{"format":"just","var":"1a"}`:                 "no just name",
		`{"format":"just","setting":"nope"}`:           "none of just's settings",
		`{"format":"ninja","var":"a/b"}`:               "no ninja variable name",
		`{"format":"ninja","var":"out","in":"a.o"}`:    "ninja computes",
		`{"format":"task","var":""}`:                   "names no Taskfile variable",
		`{"format":"just","var":"a","context":[""]}`:   "context holds",
		`{"format":"just","var":"a","bogus":1}`:        "bogus",
	} {
		b := buildOne(t, spec)
		if b.Error == nil || !strings.Contains(*b.Error, want) {
			t.Errorf("%s: built %+v, want a refusal naming %q", spec, b, want)
		}
	}
	b := buildOne(t, `{"format":"task","env":"GOOS","in":"build","context":["z.yml","a.yml"]}`)
	if b.Error != nil || string(b.Spec) != `{"context":["a.yml","z.yml"],"env":"GOOS","format":"task","in":"build"}` || !b.Description.NotLiteral {
		t.Fatalf("built %s %+v", b.Spec, b.Description)
	}
}

// A context file the entry does not send is refused, and every file
// being context gives no value, saying why. Planted break: read skipping
// the check of context.
func TestContextNamesTheEntrysFiles(t *testing.T) {
	expectCells(t, `{"format":"just","var":"a","context":["other.just"]}`, `error: context names "other.just"`, file("justfile", "a := 'x'\n"))
	expectCells(t, `{"format":"just","var":"a","context":["justfile"]}`, "no value: every file of the entry is context", file("justfile", "a := 'x'\n"))
}

// Each file the entry does not name as context gives its value, in the
// files' order. Planted break: read stopping at the first file.
func TestEachRootFileGivesItsValue(t *testing.T) {
	expectCells(t, `{"format":"just","var":"v"}`, "a/justfile:1=1\nb/justfile:2=2",
		file("a/justfile", "v := '1'\n"), file("b/justfile", "\nv := '2'\n"))
	expectCells(t, `{"format":"just","var":"w"}`, "no value: nothing in the 2 files sets the variable w",
		file("a/justfile", "v := '1'\n"), file("b/justfile", "v := '2'\n"))
}

// A file whose bytes errata and the tool could read apart is refused, in
// every format. Planted break: checkBytes passing a lone CR.
func TestAFileErrataAndTheToolCouldReadApartIsRefused(t *testing.T) {
	for _, f := range []string{`{"format":"just","var":"a"}`, `{"format":"ninja","var":"a"}`, `{"format":"task","var":"a"}`} {
		for data, want := range map[string]string{"a := 'x'\rb := 'y'\n": "a CR that ends no CRLF", "a = \x00\n": "a NUL byte", "a = \xff\n": "not UTF-8"} {
			expectCells(t, f, "error: "+want, file("f", data))
		}
	}
}

// An import or include outside the repository, one the entry does not
// send, and one whose path the tool computes are refused, naming it.
// Planted breaks: inside passing a path that climbs above the root;
// inside passing a ~ path; includePath passing a templated path.
func TestAnImportOutsideTheRepositoryOrNotSentIsRefused(t *testing.T) {
	expectCells(t, `{"format":"just","var":"a"}`, "error: names a file outside the repository", file("justfile", "import '../x.just'\n"))
	expectCells(t, `{"format":"just","var":"a"}`, "error: absolute, starts with ~", file("justfile", "import '/etc/x.just'\n"))
	expectCells(t, `{"format":"just","var":"a"}`, "error: justfile:1: it reads x.just, which the entry does not send", file("justfile", "import 'x.just'\n"))
	expectCells(t, `{"format":"ninja","var":"a"}`, "error: names a file outside the repository", file("sub/build.ninja", "include ../../x.ninja\n"))
	expectCells(t, `{"format":"task","var":"A"}`, "error: names a file outside the repository", file("Taskfile.yml", "version: '3'\nincludes:\n  x: ../x.yml\n"))
	// just expands a leading ~ to the home directory, so a file the entry
	// sends at ~/x.just in the repository is not the one just opens.
	expectCells(t, `{"format":"just","var":"a","context":["~/x.just"]}`, "error: absolute, starts with ~",
		file("justfile", "import '~/x.just'\n"), file("~/x.just", "a := '1'\n"))
	// go-task renders a templated include path, so a file the entry sends
	// at the path as written is not the one go-task opens.
	expectCells(t, `{"format":"task","var":"A","context":["{{.D}}/x.yml"]}`, "error: is a template or a URL",
		file("Taskfile.yml", "version: '3'\nincludes:\n  x: '{{.D}}/x.yml'\n"), file("{{.D}}/x.yml", "version: '3'\nvars:\n  A: '1'\n"))
}

// Main writes the reply to a request it can answer and exits 0, and exits
// 2 with the reason on stderr and nothing on stdout for one it cannot.
// Planted break: Main exiting 0 on an error.
func TestMainExitsTwoOnARequestItCannotAnswer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"render"}`), &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-taskrunner: ") {
		t.Errorf("a request outside the protocol: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Main(strings.NewReader(`{"op":"describe","protocols":[1]}`), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"name":"taskrunner"`) || stderr.Len() != 0 {
		t.Errorf("a describe: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
