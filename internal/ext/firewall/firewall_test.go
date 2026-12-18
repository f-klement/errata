package firewall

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

// rows writes each record of a reply on a line of its own, as file:line
// and then each field that holds something, key=value, with "not literal"
// after a record that is not; or the reply's error as error: ....
func rows(r wire.ExtractReply) string {
	if r.Error != nil {
		return "error: " + *r.Error
	}
	var lines []string
	for _, v := range r.Values {
		lines = append(lines, row(v))
	}
	return strings.Join(lines, "\n")
}

// row is one value as rows writes it.
func row(v wire.Value) string {
	parts := []string{v.File + ":" + strconv.Itoa(v.Line)}
	for _, p := range v.Data.Map {
		switch {
		case p.Value.Scalar != nil && *p.Value.Scalar != "":
			parts = append(parts, p.Key+"="+*p.Value.Scalar)
		case len(p.Value.List) > 0:
			var items []string
			for _, n := range p.Value.List {
				items = append(items, *n.Scalar)
			}
			parts = append(parts, p.Key+"=["+strings.Join(items, ",")+"]")
		}
	}
	if v.NotLiteral {
		parts = append(parts, "not literal")
	}
	return strings.Join(parts, " ")
}

const (
	ipSpec  = `{"format": "iptables"}`
	ip6Spec = `{"format": "ip6tables"}`
	nftSpec = `{"format": "nftables"}`
)

// read is rows of an extract of spec over one file, path and text.
func read(t *testing.T, spec, path, text string) string {
	t.Helper()
	return rows(extractReply(t, spec, file(path, text)))
}

// want fails the test unless got is want, both rows.
func want(t *testing.T, name, got, want string) {
	t.Helper()
	if got != strings.TrimSpace(want) {
		t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, got, strings.TrimSpace(want))
	}
}

// refused fails the test unless the read is an error holding each of subs.
func refused(t *testing.T, name, got string, subs ...string) {
	t.Helper()
	if !strings.HasPrefix(got, "error: ") {
		t.Errorf("%s: read as\n%s\nwant an error", name, got)
		return
	}
	for _, s := range subs {
		if !strings.Contains(got, s) {
			t.Errorf("%s: %s\nwant it to hold %q", name, got, s)
		}
	}
}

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
	if d.Protocol != 1 || d.Name != "firewall" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "format:string etc:string" || !d.Fields[0].Required || d.Fields[1].Required {
		t.Fatalf("got %s", out)
	}
}

func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "firewall" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out with a record shape whose fields are the
// record's, labelled with the format. Planted break: built's Fields left
// empty.
func TestBuildWritesTheSpecOut(t *testing.T) {
	for spec, want := range map[string][2]string{
		ipSpec: {`{"format":"iptables"}`, "firewall, iptables"},
		`{"format": "nftables", "etc": "hosts/gw/etc"}`: {`{"format":"nftables","etc":"hosts/gw/etc"}`, "firewall, nftables"},
	} {
		b := buildOne(t, spec)
		if b.Error != nil || string(b.Spec) != want[0] || b.Description.Label != want[1] || !b.Description.NotLiteral ||
			b.Description.Shape != wire.ShapeRecord || strings.Join(b.Description.Fields, " ") != strings.Join(recordFields, " ") || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s, %+v, %v, want %s labelled %s", spec, b.Spec, b.Description, b.Error, want[0], want[1])
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: format defaulting
// to iptables; any format passing; etc passing with iptables; checkDir
// passing an absolute path, an unclean one and one outside.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"format": "nftables", "Etc": "x"}`:       `the member "Etc" must be written "etc"`,
		`{"etc": "etc"}`:                           "format is required",
		`{"format": "ufw"}`:                        `format is "ufw"; write iptables, ip6tables or nftables`,
		`{"format": "iptables", "etc": "etc"}`:     "goes with format: nftables alone",
		`{"format": "nftables", "etc": ""}`:        "etc is empty",
		`{"format": "nftables", "etc": "/etc"}`:    "no path of the repository",
		`{"format": "nftables", "etc": "a/./etc"}`: `write "a/etc"`,
		`{"format": "nftables", "etc": "../etc"}`:  "outside the repository",
		`[1]`: "an object is required",
	} {
		if got := refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr. Planted break: checkProtocol passing protocol 2.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`{"protocol": 2, "op": "build", "entries": []}`:                                                         "written in protocol 2, and errata-ext-firewall speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:               "written in protocol 2",
		`{"protocol": 1, "op": "extract", "spec": {"format": "pf"}, "files": [], "values": {}, "max_bytes": 1}`: `format is "pf"`,
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-firewall: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0, and fails on a stream it
// cannot read or write. Planted break: Main ignoring the write's error.
func TestMainWritesTheReplyAndFailsOnABrokenStream(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), `"firewall"`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stderr.Reset()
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

// The records a read gives are capped at errata's count of values, and a
// file over max_bytes is refused. Planted break: toValues not counting a
// record's nodes.
func TestAReadIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("*filter\n:x - [0:0]\n")
	for i := range wire.MaxValues / 16 {
		b.WriteString("-A x -p tcp --dport " + strconv.Itoa(i%65535+1) + " -j ACCEPT\n")
	}
	b.WriteString("COMMIT\n")
	refused(t, "too many values", read(t, ipSpec, "rules", b.String()), "values")
}
