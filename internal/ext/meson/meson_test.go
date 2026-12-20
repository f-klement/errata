package meson

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// describe offers protocol 1 and the plugin chooses it, naming itself meson
// at its version, with its fields in order and the first required.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1}})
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
	if d.Protocol != 1 || d.Name != "meson" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "call:string kwarg:string positional:int name:string" || !d.Fields[0].Required || d.Fields[1].Required || d.Fields[2].Required || d.Fields[3].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak, protocol 1 alone, which errata names in its message. Planted
// break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "meson" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out as errata keeps it, with a label naming the
// function, the argument and the name, and says the kind may return a
// value that is not literal, flat and reading no other extractor. Planted
// breaks: label naming no name; built describing NotLiteral false.
func TestBuildWritesTheSpecOut(t *testing.T) {
	for spec, want := range map[string][2]string{
		`{"call": "project", "kwarg": "version"}`:                    {`{"call":"project","kwarg":"version"}`, "meson, project keyword argument version"},
		`{"call": "project", "positional": 0}`:                       {`{"call":"project","positional":0}`, "meson, project positional argument 0"},
		`{"call": "dependency", "kwarg": "version", "name": "zlib"}`: {`{"call":"dependency","kwarg":"version","name":"zlib"}`, "meson, dependency keyword argument version, name zlib"},
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || string(b.Spec) != want[0] || b.Description.Label != want[1] || !b.Description.NotLiteral ||
			b.Description.Shape != wire.ShapeFlat || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s, %+v, %v, want %s labelled %s", spec, b.Spec, b.Description, b.Error, want[0], want[1])
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each failing its row: parseSpec
// decoding with json.Unmarshal, not wire.DecodeSpec; a call that is no
// name passing.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"call": "project", "Kwarg": "version"}`:                       `the member "Kwarg" must be written "kwarg"`,
		`{"call": "project", "call": "x", "kwarg": "v"}`:                `the member "call" is written twice`,
		`{"call": "project", "arg": 1}`:                                 `unknown field "arg"`,
		`{"kwarg": "version"}`:                                          "call is required",
		`{"call": "a.b", "kwarg": "version"}`:                           `call is "a.b", which is no name of a Meson function`,
		`{"call": "1x", "kwarg": "version"}`:                            `call is "1x"`,
		`{"call": "project", "kwarg": "version", "positional": 0}`:      "kwarg and positional are both given",
		`{"call": "project"}`:                                           "kwarg or positional is required",
		`{"call": "project", "kwarg": "ver sion"}`:                      `kwarg is "ver sion", which is no name of a keyword argument`,
		`{"call": "project", "positional": -1}`:                         "positional is -1",
		`{"call": "dependency", "kwarg": "version", "name": ""}`:        `name is ""`,
		`{"call": "dependency", "kwarg": "version", "name": "a\u0018"}`: `name "a\x18" holds a control character, a direction control or a line or paragraph separator`,
		`{"call": "dependency", "kwarg": "version", "name": "a\u200f"}`: `name "a\u200f" holds a control character`,
		`{"call": "dependency", "kwarg": "version", "name": "a\u2028"}`: `name "a\u2028" holds a control character`,
		`[1]`:         "an object is required",
		`{"call": 1}`: "cannot unmarshal",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr; errata makes the rule unknown with it. Planted
// break: checkProtocol passing protocol 2.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`[]`:             "the request is no JSON object",
		`{"protocol": 2, "op": "build", "entries": []}`:                                                      "written in protocol 2, and errata-ext-meson speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`:            "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                                          "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"call": "project", "kwarg": "version"}, "files": []}`:     `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"call": "1"}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: call is "1"`,
		`{"op": "describe", "protocols": null}`:                                                              "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-meson: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "meson" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
}

// Main fails on a stdin it cannot read, and on a stdout it cannot write.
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

// actedOn is errata's check.ActedOn over every rune, the set errata
// refuses in a build reply's label, so a set errata widens fails here
// rather than drifting back to a refused build reply. Planted break:
// actedOn leaving out U+2029.
func TestActedOnIsErratasSet(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if actedOn(r) != check.ActedOn(r) {
			t.Fatalf("actedOn(%U) is %v, and check.ActedOn(%U) is %v", r, actedOn(r), r, check.ActedOn(r))
		}
	}
}
