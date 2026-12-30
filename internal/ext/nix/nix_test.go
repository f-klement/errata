package nix

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// describe offers protocol 1 and the plugin chooses it, naming itself nix
// at its version, with its two fields, neither required alone.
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
	if d.Protocol != 1 || d.Name != "nix" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path:string let:string" || d.Fields[0].Required || d.Fields[1].Required {
		t.Fatalf("got %s", out)
	}
}

// A build writes the spec out with its path in one spelling, labelled with
// the path, and says the kind may return a value that is not literal.
// Planted break: written keeping the path as the spec spelled it.
func TestBuildWritesTheSpecOut(t *testing.T) {
	for spec, want := range map[string][2]string{
		`{"path": "inputs.nixpkgs.url"}`:      {`{"path":"inputs.nixpkgs.url"}`, "nix, path inputs.nixpkgs.url"},
		`{"path": "\"inputs\".\"a b\".*"}`:    {`{"path":"inputs.\"a b\".*"}`, `nix, path inputs."a b".*`},
		`{"path": "\"*\".\"\\\\\".\"\\\"\""}`: {`{"path":"\"*\".\"\\\\\".\"\\\"\""}`, `nix, path "*"."\\"."\""`},
		`{"let": "version"}`:                  {`{"let":"version"}`, "nix, let version"},
		`{"let": "src.\"rev\""}`:              {`{"let":"src.rev"}`, "nix, let src.rev"},
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || string(b.Spec) != want[0] || b.Description.Label != want[1] || !b.Description.NotLiteral ||
			b.Description.Shape != wire.ShapeFlat || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s, %+v, %v, want %s labelled %s", spec, b.Spec, b.Description, b.Error, want[0], want[1])
		}
	}
}

// A spec the kind cannot read is refused with the reason. Planted breaks,
// each failing its row: parseSpec decoding with json.Unmarshal, not
// wire.DecodeSpec; pathStep taking a name that starts with a digit.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"Path": "a"}`:              `the member "Path" must be written "path"`,
		`{"path": "a", "path": "b"}`: `the member "path" is written twice`,
		`{"path": "a", "key": "b"}`:  `unknown field "key"`,
		`{}`:                         "path or let is required",
		`{"path": "a", "let": "b"}`:  "path and let are both given",
		`{"path": ""}`:               `path "": it ends where a name should be`,
		`{"path": "a."}`:             `path "a.": it ends where a name should be`,
		`{"path": "a..b"}`:           `"." at byte 2 starts no name`,
		`{"path": "1a"}`:             `"1" at byte 0 starts no name`,
		`{"path": "a b"}`:            `" " at byte 1 is no dot`,
		`{"path": "a*"}`:             `"*" at byte 1 is no dot`,
		`{"let": "\"a"}`:             `let "\"a": the quote at byte 0 is not closed`,
		`{"path": "a\u0018"}`:        "holds a control character, a direction control or a line or paragraph separator",
		`{"path": "\"a\u200f\""}`:    "holds a control character",
		`{"path": "\"a\u2028\""}`:    "holds a control character",
		`[1]`:                        "an object is required",
		`{"path": 1}`:                "cannot unmarshal",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`{"protocol": 2, "op": "build", "entries": []}`:                                                      "written in protocol 2, and errata-ext-nix speaks 1",
		`{"protocol": 1, "op": "extract", "spec": {"path": "a"}, "files": []}`:                               `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {"path": "1"}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: path "1"`,
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-nix: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0, and fails on a stdin it
// cannot read and a stdout it cannot write.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "nix" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
	stderr.Reset()
	if code := Main(failing{}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdin: exit %d, stderr %q", code, stderr.String())
	}
}

// failing is a stream that fails every read and write.
type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

var errBroken = errors.New("broken")

// actedOn is errata's check.ActedOn over every rune. Planted break:
// actedOn leaving out U+2029.
func TestActedOnIsErratasSet(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if actedOn(r) != check.ActedOn(r) {
			t.Fatalf("actedOn(%U) is %v, and check.ActedOn(%U) is %v", r, actedOn(r), r, check.ActedOn(r))
		}
	}
}

// globalNames are the names Nix's own parser took as variables of its base
// environment, as run.sh globals printed them from the pinned image. A
// name Nix does not bind passing would read a file Nix refuses. Planted
// break: globalNames holding "or".
func TestGlobalsAreNixs(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle/globals.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields(string(data))
	if strings.Join(globalNames, " ") != strings.Join(want, " ") {
		t.Fatalf("globalNames are\n%v\nand Nix bound\n%v", globalNames, want)
	}
}
