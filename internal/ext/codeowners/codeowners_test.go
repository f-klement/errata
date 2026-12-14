package codeowners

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
	return extractBounded(t, spec, 32<<20, files...)
}

// extractBounded is extractReply with a max_bytes of maxBytes.
func extractBounded(t tb, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, spec)
	if b.Error != nil {
		t.Fatalf("build %s: %s", spec, *b.Error)
	}
	if files == nil {
		files = []wire.File{}
	}
	out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: maxBytes})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the extract reply %s: %v", out, err)
	}
	return reply
}

// specOf is the spec of path for forge as a config writes it.
func specOf(forge, path string) string {
	out, _ := json.Marshal(map[string]string{"path": path, "forge": forge})
	return string(out)
}

// cells are the values of an extract reply, each as file:line=text, with
// [key] after it when it has a key, or the reply's error or no_value as
// error: and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.Key != nil {
			c += " [" + *v.Key + "]"
		}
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
// extract, naming itself codeowners at its version, with its fields in
// order, path and forge required. Planted break: Where set to file, which
// an entry whose search finds files in three directories could not use.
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
		names = append(names, f.Name+":"+f.Type+":"+strconv.FormatBool(f.Required))
	}
	if d.Protocol != 3 || !d.Provides(wire.OpExtract) || d.Name != "codeowners" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path:string:true forge:string:true required:bool:false" {
		t.Fatalf("got %s", out)
	}
}

// An errata that does not offer protocol 3 is told the plugin speaks 3
// alone, and refuses it so: protocol 1 cannot show which of the three
// places holds no CODEOWNERS.
func TestDescribeOfOtherVersionsListsProtocol3(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	var v wire.Version
	if err := wire.Decode(out, &v); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if len(v.Protocols) != 1 || v.Protocols[0] != 3 || v.Name != "codeowners" {
		t.Fatalf("got %s", out)
	}
}

// A build writes the spec out with required, and its description
// searches, from the root, the three places the forge looks, in its
// order; errata checks the searches. Planted breaks: gitlab's locations
// set to GitHub's, and required left out of the written spec.
func TestBuildWritesTheSpecAndTheForgesSearch(t *testing.T) {
	for _, c := range []struct{ spec, written, names string }{
		{specOf("github", "infra/main.tf"), `{"path":"infra/main.tf","forge":"github","required":false}`, ".github/CODEOWNERS CODEOWNERS docs/CODEOWNERS"},
		{`{"path": "infra/", "forge": "gitlab", "required": true}`, `{"path":"infra/","forge":"gitlab","required":true}`, "CODEOWNERS docs/CODEOWNERS .gitlab/CODEOWNERS"},
	} {
		b := buildOne(t, c.spec)
		if b.Error != nil {
			t.Fatalf("%s: %s", c.spec, *b.Error)
		}
		d := b.Description
		if string(b.Spec) != c.written || d.Label != "codeowners" || d.Shape != wire.ShapeFlat || d.NotLiteral || len(d.Searches) != 1 {
			t.Fatalf("%s: got %s %+v", c.spec, b.Spec, d)
		}
		s := d.Searches[0]
		if err := d.CheckSearches(3); err != nil || s.Dir == nil || *s.Dir != "." || s.Up || strings.Join(s.Names, " ") != c.names {
			t.Fatalf("%s: search %+v: %v", c.spec, s, err)
		}
	}
}

// A spec the kind cannot read is refused with the reason. Planted breaks:
// checkPath taking a trailing // as a directory, and check passing a
// directory on GitHub.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{`{"forge": "github"}`, "path is required"},
		{`{"path": "a"}`, "forge is required"},
		{`{"path": "a", "forge": "GitHub"}`, `forge is "GitHub", neither github nor gitlab`},
		{`{"path": "a", "forge": "bitbucket"}`, "neither github nor gitlab"},
		{`{"path": "", "forge": "gitlab"}`, "is not names joined by /"},
		{`{"path": "/a", "forge": "gitlab"}`, "is not names joined by /"},
		{`{"path": "a//", "forge": "gitlab"}`, "is not names joined by /"},
		{`{"path": "a/../b", "forge": "gitlab"}`, "is not names joined by /"},
		{`{"path": "./a", "forge": "gitlab"}`, "is not names joined by /"},
		{`{"path": "a\\b", "forge": "gitlab"}`, `holds a \, a control character`},
		{`{"path": "a\tb", "forge": "gitlab"}`, `holds a \, a control character`},
		{`{"path": "a\u00a0b", "forge": "gitlab"}`, "a blank outside ASCII"},
		{`{"path": "` + strings.Repeat("a", 4097) + `", "forge": "gitlab"}`, "path is 4097 bytes, longer than 4096"},
		{`{"path": "infra/", "forge": "github"}`, "is a directory, and GitHub assigns owners to files alone"},
		{`{"path": "a", "forge": "github", "required": true}`, "GitHub has none"},
		{`{"path": "a", "forge": "gitlab", "Path": "b"}`, `the member "Path" must be written "path"`},
		{`{"path": "a", "forge": "gitlab", "owners": 1}`, `unknown field "owners"`},
	} {
		if got := refusal(t, c.spec); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want it to say %q", c.spec, got, c.want)
		}
	}
	for _, ok := range []string{specOf("gitlab", "infra/"), specOf("github", "a/b c/[x]*#"), `{"path": "a", "forge": "github", "required": false}`} {
		if got := refusal(t, ok); got != "" {
			t.Errorf("%s: refused: %s", ok, got)
		}
	}
}

// A request that breaks the protocol fails the run with the reason.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	spec := json.RawMessage(specOf("gitlab", "a"))
	for _, c := range []struct {
		req  any
		want string
	}{
		{"[", "no JSON object"},
		{map[string]string{"op": "render"}, `"render", none of describe, build and extract`},
		{wire.BuildRequest{Protocol: 1, Op: wire.OpBuild, Entries: []wire.Entry{}}, "written in protocol 1"},
		{wire.ExtractRequest{Protocol: 2, Op: wire.OpExtract, Spec: spec, Files: []wire.File{}, Values: map[string][]wire.Value{}, MaxBytes: 1}, "written in protocol 2"},
		{wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: json.RawMessage(`{"path": "a"}`), Files: []wire.File{}, Values: map[string][]wire.Value{}, MaxBytes: 1}, "the extract request's spec: forge is required"},
		{map[string]any{"op": "describe"}, "protocols"},
		{map[string]any{"op": "build", "protocol": 3}, "entries"},
	} {
		in, _ := json.Marshal(c.req)
		if s, ok := c.req.(string); ok {
			in = []byte(s)
		}
		if _, err := Respond(in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", in, err, c.want)
		}
	}
}

// Main writes the reply and exits 0, and on a request it cannot answer
// writes the reason to stderr and exits 2.
func TestMainWritesTheReply(t *testing.T) {
	var out, errOut bytes.Buffer
	in := `{"op": "describe", "protocols": [3]}`
	if code := Main(strings.NewReader(in), &out, &errOut); code != 0 || !strings.Contains(out.String(), `"name":"codeowners"`) || errOut.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Main(strings.NewReader(`{"op": "x"}`), &out, &errOut); code != 2 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "errata-ext-codeowners: ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

// A stream that fails to read or write exits 2, naming the failure.
func TestMainFailsOnABrokenStream(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main(failing{}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), errBroken.Error()) {
		t.Fatalf("read: exit %d, stderr %q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [3]}`), failing{}, &errOut); code != 2 || !strings.Contains(errOut.String(), errBroken.Error()) {
		t.Fatalf("write: exit %d, stderr %q", code, errOut.String())
	}
}

var errBroken = errors.New("the stream broke")

type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }
