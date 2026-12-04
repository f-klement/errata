package gemspec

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

// buildError is the error a build of spec replies with, or "" when it builds.
func buildError(t *testing.T, spec string) string {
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
// extract request, and returns the reply, read as errata reads it.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
}

// cells are the values of an extract reply, each as file:line=text, or the
// reply's error or no_value as error: and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		out = append(out, v.File+":"+strconv.Itoa(v.Line)+"="+*v.Text)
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

// describe offers protocol 1 and the plugin chooses it, naming itself
// gemspec at its version, with its two fields in order and neither
// required, since an entry sets one or the other. Planted break: Where set
// to file, which a files entry then could not use.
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
		names = append(names, f.Name+":"+f.Type)
	}
	if d.Protocol != 1 || d.Name != "gemspec" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "attribute:string dependency:string" || d.Fields[0].Required || d.Fields[1].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, which errata names in its message. Planted break: describe
// choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "gemspec" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec back with its one member, and describes every
// value as flat text that may be marked not literal and reads no other
// extractor. Planted breaks: written writing the attribute for a
// dependency; built leaving NotLiteral false.
func TestBuildWritesTheSpecBack(t *testing.T) {
	for spec, want := range map[string]string{
		`{"attribute": "version"}`:               `{"attribute":"version"}`,
		`{"dependency": "rails"}`:                `{"dependency":"rails"}`,
		`{"attribute": "required_ruby_version"}`: `{"attribute":"required_ruby_version"}`,
	} {
		b := buildOne(t, spec)
		if b.Error != nil || string(b.Spec) != want {
			t.Errorf("%s: got %s, %v, want %s", spec, b.Spec, b.Error, want)
			continue
		}
		if d := b.Description; d.Label != "gemspec" || d.Shape != wire.ShapeFlat || !d.NotLiteral || len(d.Reads) != 0 {
			t.Errorf("%s: got %+v", spec, d)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: parseSpec decoding
// with json.Unmarshal, not wire.DecodeSpec; passing both members, or
// neither; passing an empty dependency; checkAttribute passing a singular,
// files, or a name no gemspec sets.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"Attribute": "version"}`:                      `the member "Attribute" must be written "attribute"`,
		`{"attribute": "version", "attribute": "name"}`: `the member "attribute" is written twice`,
		`{"attribute": "version", "type": "runtime"}`:   `unknown field "type"`,
		`{}`: "set one of attribute, such as version, and dependency, such as rails",
		`{"attribute": "version", "dependency": "rake"}`: "set one of attribute",
		`{"dependency": ""}`:                             `dependency is ""; name the gem`,
		`{"attribute": "author"}`:                        "attribute is author; read authors, which author= sets too",
		`{"attribute": "license"}`:                       "read licenses, which license= sets too",
		`{"attribute": "require_path"}`:                  "read require_paths",
		`{"attribute": "files"}`:                         "RubyGems' reader of files adds test_files",
		`{"attribute": "add_dependency"}`:                "read one dependency with dependency: and its name",
		`{"attribute": "platform"}`:                      `attribute is "platform"; the reader reads authors, bindir, description,`,
		`{"attribute": ""}`:                              `attribute is ""`,
		`[1]`:                                            "an object is required",
		`{"attribute": 1}`:                               "cannot unmarshal",
	} {
		if got := buildError(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// An extract that finds nothing says so, naming the file or counting the
// files, and a file the reader refuses makes the reply an error that names
// the file and line. Planted breaks: extract replying with no values and
// no reason; read leaving the path out of a refusal.
func TestAnExtractOfNothingSaysSo(t *testing.T) {
	empty := "Gem::Specification.new do |s|\nend\n"
	sameCells(t, extractReply(t, `{"attribute": "version"}`, file("a.gemspec", empty)), "no value: a.gemspec sets no version")
	sameCells(t, extractReply(t, `{"dependency": "rails"}`, file("a.gemspec", empty), file("b.gemspec", empty)),
		`no value: none of the 2 files adds the dependency "rails"`)
	sameCells(t, extractReply(t, `{"dependency": "rails"}`, file("a.gemspec", empty)), `no value: a.gemspec adds no dependency "rails"`)
	sameCells(t, extractReply(t, `{"attribute": "version"}`, file("a.gemspec", "x = 1\n\n(")), "error: a.gemspec:3: ( is never closed")
}

// An extract of no files is an empty list of values, not a no value,
// which names the files that set nothing.
func TestAnExtractOfNoFilesIsEmpty(t *testing.T) {
	sameCells(t, extractReply(t, `{"attribute": "version"}`, []wire.File{}...))
}

// The files of one extract hold at most wire.MaxValues values together: a
// file that holds that many is read whole, and one more value in a file
// before it refuses the second file, at the value past the limit. The
// reply is read for its count and its error alone, since errata's own
// check of 100,000 values takes seconds.
func TestTheLimitCountsTheValuesOfEveryFile(t *testing.T) {
	authors := func(path string, n int) wire.File {
		names := make([]string, n)
		for i := range names {
			names[i] = "a" + strconv.Itoa(i)
		}
		return file(path, "Gem::Specification.new do |s|\n  s.authors = %w[\n"+strings.Join(names, "\n")+"\n]\nend\n")
	}
	b := buildOne(t, `{"attribute": "authors"}`)
	extract := func(files ...wire.File) (int, string) {
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var r struct {
			Values []struct{} `json:"values"`
			Error  *string    `json:"error"`
		}
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("the reply %.200s: %v", out, err)
		}
		if r.Error == nil {
			return len(r.Values), ""
		}
		return len(r.Values), *r.Error
	}
	if n, err := extract(authors("a.gemspec", wire.MaxValues)); n != wire.MaxValues || err != "" {
		t.Fatalf("a file of %d values: got %d values, error %q", wire.MaxValues, n, err)
	}
	_, err := extract(authors("a.gemspec", 1), authors("b.gemspec", wire.MaxValues))
	if want := "b.gemspec:" + strconv.Itoa(wire.MaxValues+2) + ": the files hold more than"; !strings.HasPrefix(err, want) {
		t.Fatalf("one value past the limit: got error %q, want %s", err, want)
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// breaks: checkProtocol passing protocol 2; Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                          "written in protocol 2, and errata-ext-gemspec speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:                "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                              "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"attribute": "version"}, "files": []}`:                        `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"attribute": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: attribute is ""`,
		`{"op": "describe", "protocols": null}`:                                                                  "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-gemspec: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "gemspec" {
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
