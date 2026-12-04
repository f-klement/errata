package msbuild

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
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
	out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: append([]wire.File{}, files...), Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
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

// describe offers protocols 1 to 3 and the plugin chooses 3, naming itself
// msbuild at its version, providing extract, with its three fields, two
// strings and a list of strings, none required. Planted break: Where set to file, which an entry
// of a project and its imports then could not use.
func TestDescribeChoosesProtocol3(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: wire.Protocols})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+" "+f.Type)
		if f.Required {
			t.Errorf("the field %+v", f)
		}
	}
	if d.Protocol != 3 || d.Name != "msbuild" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(d.Operations, " ") != "extract" || strings.Join(names, ", ") != "property string, package string, imports strings" {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak: an errata of protocols 1 and 2 cannot send the files
// searches finds. Planted break: describe choosing 3 whatever it was
// offered.
func TestDescribeOfOtherVersionsListsProtocol3(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 3 || v.Name != "msbuild" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// Every entry's description declares the searches for what MSBuild reads
// beside a project without its naming it, folded, and errata takes them.
// Planted breaks: the first search without up; either without fold; a name
// dropped from implicitNames; the .user pattern without {file}.
func TestTheBuildDeclaresTheSearchesForMSBuildsImplicitFiles(t *testing.T) {
	want := []wire.Search{
		{Names: []string{}, Patterns: []string{"Directory.Build.props", "Directory.Packages.props", "Directory.Build.targets", "Directory.Build.rsp"}, Fold: true, Up: true},
		{Names: []string{}, Patterns: []string{"MSBuild.rsp", "{file}.user", "obj/{file}.*.props", "obj/{file}.*.targets"}, Fold: true},
	}
	for _, spec := range []string{`{"property": "V"}`, `{"package": "X"}`} {
		d := buildOne(t, spec).Description
		if d == nil || !reflect.DeepEqual(d.Searches, want) {
			t.Fatalf("%s: got %+v, want the searches %+v", spec, d, want)
		}
		if err := d.CheckSearches(wire.Protocol3); err != nil {
			t.Fatalf("%s: errata refuses the searches: %v", spec, err)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr. Planted breaks: checkProtocol passing protocol 1;
// Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 1, "op": "build", "entries": []}`:                                           "written in protocol 1, and errata-ext-msbuild speaks 3",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`: "written in protocol 2",
		`{"protocol": 3, "op": "build", "entries": [], "extra": 1}`:                               "unknown field",
		`{"protocol": 3, "op": "extract", "spec": {"property": "A"}, "files": []}`:                `"values" is missing`,
		`{"protocol": 3, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: set one of property and package`,
		`{"op": "describe", "protocols": null}`:                                                   "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-msbuild: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "msbuild" {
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

// A spec names one property or one package, by a name MSBuild takes for a
// property or an id NuGet takes for a package. Planted breaks: parseSpec
// passing a property name MSBuild refuses; a package id with a blank.
func TestASpecNamesOnePropertyOrOnePackage(t *testing.T) {
	for spec, want := range map[string]string{
		`{"property": "Version"}`:           "",
		`{"package": "Newtonsoft.Json"}`:    "",
		`{"property": "A", "package": "B"}`: "set one of property and package",
		`{"property": "1A"}`:                `property "1A" is no name MSBuild takes`,
		`{"package": "a b"}`:                `package "a b" is no NuGet package id`,
	} {
		if got := refusal(t, spec); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: refused with %q, want %q", spec, got, want)
		}
	}
}

// imports adds a search from the top of the repository: an entry without
// a * by its name, one with a * as a pattern, neither folded; errata takes
// it, and the build writes the field back. Planted breaks: search putting
// every entry in names; search folding.
func TestTheImportsFieldAddsASearchFromTheTop(t *testing.T) {
	b := buildOne(t, `{"property": "V", "imports": ["eng/Versions.props", "build/*.props", "Directory.Build.props"]}`)
	if b.Description == nil {
		t.Fatalf("refused: %s", *b.Error)
	}
	top := "."
	want := wire.Search{Dir: &top, Names: []string{"eng/Versions.props", "Directory.Build.props"}, Patterns: []string{"build/*.props"}}
	if got := b.Description.Searches; len(got) != 3 || !reflect.DeepEqual(got[2], want) {
		t.Fatalf("got the searches %+v, want the third %+v", got, want)
	}
	if err := b.Description.CheckSearches(wire.Protocol3); err != nil {
		t.Fatalf("errata refuses the searches: %v", err)
	}
	if string(b.Spec) != `{"property":"V","imports":["eng/Versions.props","build/*.props","Directory.Build.props"]}` {
		t.Fatalf("the spec is written %s", b.Spec)
	}
	if got := buildOne(t, `{"package": "X", "imports": []}`).Description; got == nil || len(got.Searches) != 2 {
		t.Fatalf("an empty imports: got %+v, want the two implicit searches", got)
	}
}

// An entry of imports that leaves the repository, starts with a drive,
// holds a byte errata does not take in a path it searches, or a * before
// its last name is refused, and so are an entry named twice and more than
// 64. Planted breaks: importPath passing a path CheckPath refuses; passing
// importBytes; passing a * in a directory; checkImports passing a
// duplicate, or 65 entries.
func TestAnImportsEntryErrataCannotSearchIsRefused(t *testing.T) {
	const notNames = "is not names joined by / inside the repository"
	for entry, want := range map[string]string{
		`../x.props`:     notNames,
		`/x.props`:       notNames,
		`./x.props`:      notNames,
		`eng//x.props`:   notNames,
		`eng\\x.props`:   notNames,
		`C:/x.props`:     "starts with a drive",
		`eng/?.props`:    `holds "?"`,
		`eng/[ab].props`: `holds "["`,
		`eng/a].props`:   `holds "]"`,
		`{file}.props`:   `holds "{"`,
		`eng/a}.props`:   `holds "}"`,
		`eng/a,b.props`:  `holds ","`,
		`*/x.props`:      "holds a * before its last name",
		`eng/*/x.props`:  "holds a * before its last name",
	} {
		got := refusal(t, `{"property": "V", "imports": ["`+entry+`"]}`)
		if !strings.Contains(got, want) || !strings.Contains(got, "write a path from the top of the repository") {
			t.Errorf("%s: refused with %q, want %q", entry, got, want)
		}
	}
	if got := refusal(t, `{"property": "V", "imports": ["a.props", "a.props"]}`); !strings.Contains(got, `imports names "a.props" twice`) {
		t.Errorf("a duplicate: refused with %q", got)
	}
	many := make([]string, 65)
	for i := range many {
		many[i] = strconv.Quote("x" + strconv.Itoa(i) + ".props")
	}
	if got := refusal(t, `{"property": "V", "imports": [`+strings.Join(many, ", ")+`]}`); !strings.Contains(got, "imports names 65 files, more than 64") {
		t.Errorf("65 entries: refused with %q", got)
	}
	if got := refusal(t, `{"property": "V", "imports": [`+strings.Join(many[:64], ", ")+`]}`); got != "" {
		t.Errorf("64 entries: refused with %q", got)
	}
}
