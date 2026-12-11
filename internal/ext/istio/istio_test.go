package istio

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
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

// buildOne builds one entry of spec and returns its result, as errata
// reads it.
func buildOne(t tb, spec string) wire.Built {
	t.Helper()
	out := respond(t, wire.BuildRequest{Protocol: 1, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(spec)}}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	return reply.Built[0]
}

// refusal is why the build refuses spec, or "" when it does not.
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

// extractReply is extractWith at errata's default max_bytes.
func extractReply(t tb, spec string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	return extractWith(t, spec, 32<<20, files...)
}

// shown writes a reply as the tests compare it: each value as
// file:line=text, with ! for one not literal and its condition in braces,
// or the error or the reason for no value.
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
			s += " !"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return out
}

// The describe offers protocol 1, names the plugin istio at its version,
// with its fields in order, each optional, for a files entry. Planted
// break: Where set to file, which a files entry then could not use.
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
	want := "virtualservice:map destinationrule:map gateway:map serviceentry:map route:string key:string names:string cluster_domain:string root_namespace:string"
	if d.Protocol != 1 || d.Name != "istio" || d.Version != Version || d.Where != wire.WhereFiles || strings.Join(names, " ") != want {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, 1 and 5. Planted break: describe choosing 1 whatever it was
// offered.
func TestDescribeOfOtherVersionsListsItsOwn(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || !slices.Equal(v.Protocols, []int{1, 5}) || v.Name != "istio" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// Offered protocol 5, the plugin chooses it, names extract as its
// operation and says it reads rendered objects, with protocol 1's fields;
// it answers a build and an extract written in 5. Planted breaks: describe
// choosing the lowest version offered; describe leaving rendered unset;
// checkProtocol passing protocol 1 alone.
func TestDescribeChoosesProtocol5WhenOffered(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3, 4, 5}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil || d.Check() != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if d.Protocol != 5 || !d.Rendered || !slices.Equal(d.Operations, []string{"extract"}) || d.Where != wire.WhereFiles || len(d.Fields) != len(fields) {
		t.Fatalf("got %s", out)
	}
	built := respond(t, wire.BuildRequest{Protocol: 5, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(`{"names": "gateways"}`)}}})
	var b wire.BuildReply
	if err := wire.Decode(built, &b); err != nil || len(b.Built) != 1 || b.Built[0].Error != nil {
		t.Fatalf("build in protocol 5: %s, %v", built, err)
	}
	got := respond(t, wire.ExtractRequest{Protocol: 5, Op: wire.OpExtract, Spec: b.Built[0].Spec, Files: []wire.File{{Path: "m.yaml", Data: []byte("---\n{\"apiVersion\":\"networking.istio.io/v1\",\"kind\":\"Gateway\",\"metadata\":{\"name\":\"public\",\"namespace\":\"shop\"}}\n")}}, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
	if !strings.Contains(string(got), `"text":"shop/public"`) {
		t.Errorf("extract in protocol 5: %s", got)
	}
}

// A build writes the spec out with the cluster domain and the root
// namespace, defaults or not, and describes flat values that may be not
// literal. Planted breaks: written leaving the route out; parseSpec not
// reading cluster_domain.
func TestBuildWritesTheSpec(t *testing.T) {
	for spec, written := range map[string]string{
		`{"virtualservice": [{"key": "name", "value": "reviews"}], "route": "*", "key": "destination.subset"}`: `{"cluster_domain":"cluster.local","key":"destination.subset","root_namespace":"istio-system","route":"*","virtualservice":[{"key":"name","value":"reviews"}]}`,
		`{"destinationrule": [], "key": "host"}`:                                                    `{"cluster_domain":"cluster.local","destinationrule":[],"key":"host","root_namespace":"istio-system"}`,
		`{"names": "route_hosts", "cluster_domain": "corp.example", "root_namespace": "mesh-root"}`: `{"cluster_domain":"corp.example","names":"route_hosts","root_namespace":"mesh-root"}`,
	} {
		b := buildOne(t, spec)
		if b.Error != nil || string(b.Spec) != written || b.Description.Label != "istio" || b.Description.Shape != "flat" || !b.Description.NotLiteral {
			t.Errorf("%s: got %s %+v, %v", spec, b.Spec, b.Description, b.Error)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: chooseSelector
// taking the last of two selectors; readSelector passing host on a
// VirtualService, or a key written twice; checkChoice passing a names the
// kind does not list; checkRoute passing a route on a DestinationRule;
// checkDefaults passing an upper case domain.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`: "set one of virtualservice",
		`{"virtualservice": [], "gateway": [], "key": "a"}`:                                               "virtualservice and gateway are both set",
		`{"virtualservice": [{"key": "host", "value": "a"}], "key": "a"}`:                                 `virtualservice takes namespace and name, not "host"`,
		`{"gateway": [{"key": "name", "value": "a"}, {"key": "name", "value": "b"}], "key": "a"}`:         `gateway names "name" twice`,
		`{"virtualservice": [{"key": "name", "value": "` + strings.Repeat("a", 1025) + `"}], "key": "a"}`: "over the limit of 1024",
		`{"virtualservice": []}`:                                   "key is required",
		`{"virtualservice": [], "key": ""}`:                        "istio: path is required",
		`{"names": "hosts"}`:                                       `names "hosts" is not one the kind lists`,
		`{"names": "gateways", "gateway": []}`:                     "leave out gateway",
		`{"names": "gateways", "key": "a"}`:                        "names takes no key or route",
		`{"destinationrule": [], "route": "*", "key": "a"}`:        "route is a VirtualService's",
		`{"virtualservice": [], "route": "", "key": "a"}`:          "route is the name of an http route",
		`{"names": "gateways", "cluster_domain": "Cluster.Local"}`: `cluster_domain "Cluster.Local" is no DNS name`,
		`{"names": "gateways", "root_namespace": "a.b"}`:           `root_namespace "a.b" is no namespace name`,
		`{"names": "gateways", "Names": "x"}`:                      `the member "Names" must be written "names"`,
		`{"names": 1}`:                                             "cannot unmarshal",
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
		`{"protocol": 2, "op": "build", "entries": []}`:                                                      "written in protocol 2, and errata-ext-istio speaks 1 and 5",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:            "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                          "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"names": "gateways"}, "files": []}`:                       `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"names": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: istio: names ""`,
		`{"op": "describe", "protocols": null}`:                                                              "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-istio: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "istio" {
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
