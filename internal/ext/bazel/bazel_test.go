package bazel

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

// extractSpec builds spec, a JSON object, and sends it with files in an
// extract request of max_bytes maxBytes, and returns the reply, read as
// errata reads it.
func extractSpec(t tb, spec string, maxBytes int64, files ...wire.File) wire.ExtractReply {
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

// read reads arg of the calls of call in files, each call passing the
// keywords of where, written k=v with a comma between, at the default
// max_bytes of 32 MiB.
func read(t tb, call, arg, where string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractSpec(t, specOf(t, call, arg, where), 32<<20, files...)
}

// specOf is the JSON spec of call, arg and where, written k=v with a
// comma between.
func specOf(t tb, call, arg, where string) string {
	t.Helper()
	kvs := []wire.KeyValue{}
	for kv := range strings.SplitSeq(where, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			kvs = append(kvs, wire.KeyValue{Key: k, Value: v})
		}
	}
	spec, err := json.Marshal(map[string]any{"call": call, "arg": arg, "where": kvs})
	if err != nil {
		t.Fatal(err)
	}
	return string(spec)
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

// describe answers a describe request offering protocols with the
// plugin's own name and version, and names its fields; one that offers no
// version it speaks gets the versions it does. Planted break: describe
// declaring call not required.
func TestDescribeNamesTheKindAndItsFields(t *testing.T) {
	var reply wire.DescribeReply
	if err := wire.Decode(respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}}), &reply); err != nil {
		t.Fatal(err)
	}
	if err := reply.Check(); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(reply)
	want := `{"protocol":1,"name":"bazel","version":"0.0.0-dev","where":"files","fields":[{"name":"call","type":"string","required":true},{"name":"arg","type":"string","required":true},{"name":"where","type":"map"}]}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if out := string(respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{9}})); out != `{"protocols":[1],"name":"bazel","version":"0.0.0-dev"}` {
		t.Errorf("for protocol 9 alone: %s", out)
	}
}

// A request the plugin cannot answer is an error, not a reply: no JSON,
// an op it does not know, and a build or extract written in another
// protocol. Main writes the error to stderr and exits 2.
func TestARequestThePluginCannotAnswerIsAnError(t *testing.T) {
	for in, want := range map[string]string{
		`[`:               "the request is no JSON object",
		`{"op":"render"}`: `the request's op is "render"`,
		`{"protocol":2,"op":"build","entries":[]}`:                                                         "the request is written in protocol 2, and errata-ext-bazel speaks 1",
		`{"protocol":2,"op":"extract","spec":{"call":"f","arg":"a"},"files":[],"values":{},"max_bytes":1}`: "protocol 2",
		`{"protocol":1,"op":"extract","spec":{"arg":"a"},"files":[],"values":{},"max_bytes":1}`:            "the extract request's spec: call is required",
	} {
		if _, err := Respond([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", in, err, want)
		}
	}
	var out, errOut bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"x"}`), &out, &errOut); code != 2 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "errata-ext-bazel: ") {
		t.Errorf("Main: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	if code := Main(failing{}, &out, &errOut); code != 2 {
		t.Errorf("Main on a stdin that fails: exit %d, want 2", code)
	}
}

// failing is a stdin whose read fails.
type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("broken") }

// A build writes the spec one way, where left out when it names nothing,
// and describes values that may be not literal; it refuses a spec
// without call or arg, a call that is not names joined by dots, an arg or
// a where key that is no name or a keyword of Bazel's, a where key twice
// and a where key that is the arg. Planted breaks: isIdent taking a digit
// first; isIdent taking a keyword; check skipping the where keys.
func TestABuildWritesTheSpecAndRefusesWhatNoCallHas(t *testing.T) {
	b := buildOne(t, `{"call":"maven.install","arg":"artifacts","where":[]}`)
	if b.Error != nil || string(b.Spec) != `{"call":"maven.install","arg":"artifacts"}` || !b.Description.NotLiteral {
		t.Fatalf("got %s %+v", b.Spec, b)
	}
	b = buildOne(t, `{"call":"bazel_dep","arg":"version","where":[{"key":"name","value":"rules_go"}]}`)
	if string(b.Spec) != `{"call":"bazel_dep","arg":"version","where":[{"key":"name","value":"rules_go"}]}` {
		t.Fatalf("got %s", b.Spec)
	}
	for spec, want := range map[string]string{
		`{"arg":"v"}`:              "call is required",
		`{"call":"f"}`:             "arg is required",
		`{"call":"f.","arg":"v"}`:  `call is "f."`,
		`{"call":"a-b","arg":"v"}`: `call is "a-b"`,
		`{"call":"1f","arg":"v"}`:  `call is "1f"`,
		`{"call":"f","arg":"if"}`:  `arg is "if"`,
		`{"call":"f","arg":"é"}`:   `arg is "é"`,
		`{"call":"f","arg":"v","where":[{"key":"n m","value":"x"}]}`:                       `where names "n m"`,
		`{"call":"f","arg":"v","where":[{"key":"v","value":"x"}]}`:                         `where names "v", the arg itself`,
		`{"call":"f","arg":"v","where":[{"key":"n","value":"x"},{"key":"n","value":"y"}]}`: `where names "n" twice`,
		`{"call":"f","arg":"v","x":1}`:                                                     "unknown field",
	} {
		if got := buildError(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q in it", spec, got, want)
		}
	}
}
