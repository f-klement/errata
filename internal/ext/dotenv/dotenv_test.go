package dotenv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// values are the values of an extract reply, each as file:line:key=text,
// with a ~ before the = when it is not literal, or the reply's error or
// no_value as error: and no value:.
func values(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		eq := "="
		if v.NotLiteral {
			eq = "~="
		}
		out = append(out, v.File+":"+strconv.Itoa(v.Line)+":"+*v.Key+eq+*v.Text)
	}
	return out
}

// sameValues fails the test unless got is want.
func sameValues(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	g := values(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %q\nwant\n  %q", g, want)
	}
}

// read is what the dialect of spec reads from data, as line:key=value,
// with ~= for a value not literal, in the order of their lines; or error:
// and the message.
func read(t *testing.T, spec, data string) []string {
	t.Helper()
	got := values(ext.Extract(t, spec, accepttest.File("f", data)))
	for i, g := range got {
		got[i] = strings.TrimPrefix(g, "f:")
	}
	return got
}

// describe offers protocol 1 and the plugin chooses it, naming itself
// dotenv at its version, with its fields in order and dialect required.
// Planted break: Where set to file, which a files entry then could not use.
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
	if d.Protocol != 1 || d.Name != "dotenv" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "dialect:string name:string expand:bool" || !d.Fields[0].Required || d.Fields[1].Required {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak. Planted break: describe choosing 1 whatever it was offered.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "dotenv" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes every default out, so that two entries the defaults make
// equal are one place: python's expand is true unless the spec says not,
// node's false unless it says so, and ruby and vite always expand. Planted
// breaks: expandOf giving python false by default; written leaving expand
// out.
func TestBuildWritesTheDefaultsOut(t *testing.T) {
	for spec, want := range map[string]string{
		`{"dialect": "node"}`:                                `{"dialect":"node","expand":false}`,
		`{"dialect": "node", "expand": true}`:                `{"dialect":"node","expand":true}`,
		`{"dialect": "python"}`:                              `{"dialect":"python","expand":true}`,
		`{"dialect": "python", "expand": false}`:             `{"dialect":"python","expand":false}`,
		`{"dialect": "ruby", "name": "API_URL"}`:             `{"dialect":"ruby","name":"API_URL","expand":true}`,
		`{"dialect": "vite", "expand": true, "name": "a-b"}`: `{"dialect":"vite","name":"a-b","expand":true}`,
	} {
		if got := ext.Build(t, spec); got.Error != nil || string(got.Spec) != want {
			t.Errorf("%s: got %s, %v, want %s", spec, got.Spec, got.Error, want)
		}
	}
}

// The label names the dialect, and how it expands when the spec turns the
// loader's default around; every value is flat text that reads no other
// extractor, and any may be not literal. Planted break: label leaving the
// expansion out.
func TestTheLabelNamesTheDialect(t *testing.T) {
	for spec, want := range map[string]string{
		`{"dialect": "node"}`:                    "dotenv, node dialect",
		`{"dialect": "node", "expand": true}`:    "dotenv, node dialect with dotenv-expand",
		`{"dialect": "python"}`:                  "dotenv, python dialect",
		`{"dialect": "python", "expand": false}`: "dotenv, python dialect without interpolation",
		`{"dialect": "ruby"}`:                    "dotenv, ruby dialect",
		`{"dialect": "vite"}`:                    "dotenv, vite dialect",
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || b.Description.Label != want || b.Description.Shape != wire.ShapeFlat || !b.Description.NotLiteral || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %+v, %v, want the label %s", spec, b.Description, b.Error, want)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: parseSpec
// decoding with json.Unmarshal, not wire.DecodeSpec; parseSpec passing a
// spec with no dialect; expandOf passing any dialect, or expand false for
// ruby and vite; checkName passing a name the dialect's keys cannot hold.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"dialect": "node", "Name": "A"}`:         `the member "Name" must be written "name"`,
		`{"dialect": "node", "dialect": "ruby"}`:   `the member "dialect" is written twice`,
		`{"dialect": "node", "file": ".env"}`:      `unknown field "file"`,
		`{"name": "A"}`:                            "dialect is required",
		`{}`:                                       "dialect is required",
		`{"dialect": "bash"}`:                      `dialect is "bash"; write node, python, ruby or vite`,
		`{"dialect": "Node"}`:                      `dialect is "Node"`,
		`{"dialect": "ruby", "expand": false}`:     "expand is false, and ruby's dotenv always expands",
		`{"dialect": "vite", "expand": false}`:     "expand is false, and Vite always expands",
		`{"dialect": "node", "name": ""}`:          `name is "", which no line node's dotenv reads can set`,
		`{"dialect": "node", "name": "A B"}`:       `name is "A B"`,
		`{"dialect": "node", "name": "__proto__"}`: `name is "__proto__"`,
		`{"dialect": "vite", "name": "é"}`:         `name is "\u00e9"`,
		`{"dialect": "ruby", "name": "a-b"}`:       `name is "a-b", which no line ruby's dotenv reads can set`,
		`{"dialect": "python", "name": "'a b"}`:    `name is "'a b", which no line python-dotenv reads can set`,
		`{"dialect": "python", "name": "a'b c"}`:   `name is "a'b c"`,
		`{"dialect": "python", "name": ""}`:        `name is ""`,
		`[1]`:                                      "an object is required",
		`{"dialect": 1}`:                           "cannot unmarshal",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
	// What each dialect's keys can hold builds.
	for _, spec := range []string{
		`{"dialect": "node", "name": "a.b-c_1"}`, `{"dialect": "ruby", "name": "a.b_1"}`,
		`{"dialect": "python", "name": "a b"}`, `{"dialect": "python", "name": "a=b#c"}`, `{"dialect": "python", "name": "é"}`,
		`{"dialect": "python", "name": "a'b"}`,
	} {
		if got := ext.Refusal(t, spec); got != "" {
			t.Errorf("%s: refused, %s", spec, got)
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
		`{"protocol": 2, "op": "build", "entries": []}`:                                           "written in protocol 2, and errata-ext-dotenv speaks 1",
		`{"protocol": 2, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`: "written in protocol 2",
		`{"protocol": 1, "op": "build", "entries": [], "extra": 1}`:                               "unknown field",
		`{"protocol": 1, "op": "extract", "spec": {"dialect": "node"}, "files": []}`:              `"values" is missing`,
		`{"protocol": 1, "op": "extract", "spec": {}, "files": [], "values": {}, "max_bytes": 1}`: "the extract request's spec: dialect is required",
		`{"op": "describe", "protocols": null}`:                                                   "null",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-dotenv: ") || !strings.Contains(stderr.String(), want) {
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
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "dotenv" {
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

// An extract replies with each key the file sets, at the line of its key,
// in the order of their lines, the last value of a key written twice; with
// name, only that key's, across every file in order; and no value, saying
// so, when no file sets the name. Planted breaks: read keeping every key
// whatever the name; extract replying values when none was found; keep
// keeping the first value of a key.
func TestExtractRepliesWithEachKeyAtItsLine(t *testing.T) {
	sameValues(t, ext.Extract(t, `{"dialect": "node"}`, accepttest.File(".env", "# c\nB=2\nA=1\n\nB=3\n")),
		".env:3:A=1", ".env:5:B=3")
	sameValues(t, ext.Extract(t, `{"dialect": "ruby", "name": "B"}`, accepttest.File("a/.env", "A=1\nB=2\n"), accepttest.File("b/.env", "B=4\n")),
		"a/.env:2:B=2", "b/.env:1:B=4")
	sameValues(t, ext.Extract(t, `{"dialect": "python", "name": "C"}`, accepttest.File(".env", "A=1\n")),
		`no value: .env sets no key "C"`)
	sameValues(t, ext.Extract(t, `{"dialect": "python", "name": "C"}`, accepttest.File("a", "A=1\n"), accepttest.File("b", "")),
		`no value: none of the 2 files sets key "C"`)
	sameValues(t, ext.Extract(t, `{"dialect": "vite"}`, accepttest.File(".env", "")))
}

// A file the loader refuses, or skips a line of, makes the rule unknown,
// with the file and the line named. Planted breaks: read leaving out the
// line; skipped passing a line that is not a comment; prepare passing a
// NUL; readVite passing a key Object.prototype names. The endless
// references of A=$B, where dotenv-expand overflows its stack, are refused
// at the depth bound, and with a $D that reads the environment, as a
// cycle before it. A line of a lone quote after A= is skipped by the
// loaders, although the quoted values' \s* could cross the line end to it
// (finding 4 of the review: lastClosing taking the opening quote for the
// closing one read A as ").
func TestAFileTheLoaderSkipsALineOfIsRefused(t *testing.T) {
	for _, c := range []struct{ spec, data, want string }{
		{`{"dialect": "node"}`, "A=1\nnot a line\nB=2\n", "error: .env:2: node's dotenv skips this line"},
		{`{"dialect": "vite"}`, "A=1\n\n  -x\n", "error: .env:3: node's dotenv skips this line"},
		{`{"dialect": "ruby"}`, "lol$wut\n", "error: .env:1: ruby's dotenv skips this line"},
		{`{"dialect": "ruby"}`, "A=2\nexport B\n", "error: .env:2: export B with no value, before the file sets B"},
		{`{"dialect": "python"}`, "A=1\nB='x' y\n", "error: .env:2: python-dotenv skips this line"},
		{`{"dialect": "python"}`, "A='open\n", "error: .env:1: python-dotenv skips this line"},
		{`{"dialect": "node"}`, "A=\xff\n", "error: .env:1: the file is not UTF-8, and node's dotenv reads text"},
		{`{"dialect": "python"}`, "A=1\nB=\xc3\n", "error: .env:2: the file is not UTF-8, and python-dotenv reads text"},
		{`{"dialect": "node"}`, "A=1 B=2\n", "error: .env:1: a line or paragraph separator"},
		{`{"dialect": "node"}`, "__proto__=1\n", "error: .env:1: the key __proto__, which node's dotenv drops"},
		{`{"dialect": "ruby"}`, "A=1\n# \x00\n", "error: .env:2: a NUL byte"},
		{`{"dialect": "vite"}`, "A=1\ntoString=x\n", "error: .env:2: the key toString, which Vite looks up in a copy of process.env"},
		{`{"dialect": "node", "expand": true}`, "A=1\nB=${A}x\nC=${A}\nA=$B\n", "error: .env:3: the references expand more than 200 levels deep"},
		{`{"dialect": "node", "expand": true}`, "A=1\nB=${A}x\nC=${A}\nA=$B$D\n", "error: .env:4: \"A\" is on a reference cycle that reads the environment"},
		{`{"dialect": "node"}`, "A=\n\"\nB=1\n", "error: .env:2: node's dotenv skips this line"},
		{`{"dialect": "ruby"}`, "A=\n\"\nB=1\n", "error: .env:2: ruby's dotenv skips this line"},
		{`{"dialect": "python"}`, "\x00A=1\n", "error: .env:1: a NUL byte"},
		{`{"dialect": "ruby"}`, "A=1\nB=$" + strings.Repeat("(", 1002) + strings.Repeat(")", 1002) + "\n", "error: .env:2: a $( with parentheses nested more than 1000 deep"},
		{`{"dialect": "vite"}`, "\u2028A=1\n", "error: .env:1: a line or paragraph separator"},
	} {
		got := values(ext.Extract(t, c.spec, accepttest.File(".env", c.data)))
		if len(got) != 1 || !strings.HasPrefix(got[0], c.want) {
			t.Errorf("%s %q: got %q, want %q", c.spec, c.data, got, c.want)
		}
	}
}

// Ruby's dotenv and python-dotenv read a file whose line breaks are a
// separator of their own in Unicode; so do node's and Vite's for every
// one but U+2028 and U+2029, which end a line for JavaScript and not for
// errata. A line break of U+0085 ends no line in any. Planted break:
// prepare refusing U+2028 for every dialect.
func TestALineSeparatorIsRefusedWhereJavaScriptEndsALineAtIt(t *testing.T) {
	for spec, want := range map[string][]string{
		`{"dialect": "ruby"}`:   {"1:A=1 B=2"},
		`{"dialect": "python"}`: {"1:A=1 B=2"},
	} {
		if got := read(t, spec, "A=1 B=2"); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	if got := read(t, `{"dialect": "node"}`, "A=1\u0085B=2"); strings.Join(got, "|") != "1:A=1\u0085B=2" {
		t.Errorf("got %q", got)
	}
}

// Work is bound by max_bytes: a file of more lines than it allows, a value
// that expands past it and references that cost more than workPerByte
// times it are refused, naming the limit: 34 values of 512 bytes cost
// 17408 bytes of work at max_bytes 1024. Planted breaks: prepare not
// counting lines; budget.value passing any length; budget.spend never
// refusing; pyResolve and rubyValue not charging what they build; and
// rubyValue charging a byte less for each value, n - 1, which the ruby
// row a byte past the bound that TestTheBoundsHoldAtTheirLimit reads
// exactly kills.
func TestWorkIsBoundByMaxBytes(t *testing.T) {
	for _, c := range []struct {
		spec, data string
		maxBytes   int64
		want       string
	}{
		{`{"dialect": "node"}`, strings.Repeat("\n", 64), 1024, "error: .env: the file has 65 lines, more than the 64 that max_bytes 1024 allows"},
		{`{"dialect": "ruby"}`, "A=" + strings.Repeat("x", 300) + "\nB=$A$A$A$A\n", 1024, "error: .env:2: the value expands to more than max_bytes, 1024 bytes"},
		{`{"dialect": "node", "expand": true}`, "A=" + strings.Repeat("x", 300) + "\nB=$A$A$A$A\n", 1024, "error: .env:2: the value expands to more than max_bytes"},
		{`{"dialect": "vite"}`, "A=" + strings.Repeat("x", 300) + "\nB=$A$A$A$A\n", 1024, "error: .env:2: the value expands to more than max_bytes"},
		{`{"dialect": "node", "expand": true}`, doubling(20), 4096, "error: .env: reading the file costs more than 16 times max_bytes of work"},
		{`{"dialect": "python"}`, "A=" + strings.Repeat("x", 512) + "\n" + strings.Repeat("B=${A}\n", 34), 1024, "error: .env: reading the file costs more than 16 times max_bytes of work"},
		{`{"dialect": "ruby"}`, "A=" + strings.Repeat("x", 512) + "\n" + strings.Repeat("B=${A}\n", 34), 1024, "error: .env: reading the file costs more than 16 times max_bytes of work"},
		{`{"dialect": "ruby"}`, rubyAtWorkBound + "C=\n", 1024, "error: .env: reading the file costs more than 16 times max_bytes of work"},
		{`{"dialect": "vite"}`, "A=$B$B\nB=$A$A\nC=${A}${B}\n", 64, "error: .env"},
	} {
		got := values(ext.Within(c.maxBytes).Extract(t, c.spec, accepttest.File(".env", c.data)))
		if len(got) != 1 || !strings.HasPrefix(got[0], c.want) {
			t.Errorf("%s %.40q: got %.200q, want %q", c.spec, c.data, got, c.want)
		}
	}
}

// A python value that interpolates past max_bytes is carried as the file
// writes it, not literal, and so is each value that names it, directly, in
// a default or by a self reference; the values beside them are read as
// python-dotenv 1.0.1 reads them. In the first row python-dotenv holds B
// and C as 1200 x and D as 300 x. In the second it holds MY_NAME as v,
// while B3, B4 and B5 of a doubling chain hold 361, 722 and 1445 bytes,
// past max_bytes, the file's own size, and a name asks only for MY_NAME.
// The rows read without a reply's bound: a value of exactly max_bytes
// stays literal and one a byte longer does not; E, F and G name B, past
// the bound, in a default, and H's default is ${B up to the first }, so H
// is A's value and a }, 71 bytes; B set again as ${B}y and C after it are
// not literal. 33 values that name A, 512 bytes, and then HOME, which the
// file does not set, are not literal and charge no work, as at the base.
// Planted breaks: readPython refusing the value past max_bytes, which
// refused the first two rows; keeping it literal; demoting a value of
// exactly max_bytes; and pyResolve charging the value before it meets
// HOME, which refused the last row on the work bound.
func TestAPythonValuePastMaxBytesIsNotLiteral(t *testing.T) {
	a := strings.Repeat("x", 300)
	chain := "B0=" + strings.Repeat("b", 45) + "\nB1=${B0}${B0}\nB2=${B1}${B1}\nB3=${B2}x${B2}\nB4=${B3}${B3}\nB5=${B4}x${B4}\nMY_NAME=v\n"
	for _, c := range []struct {
		spec, data string
		maxBytes   int64
		want       string
	}{
		{`{"dialect": "python"}`, "A=" + a + "\nB=${A}${A}${A}${A}\nC=${B}\nD=${A}\n", 1024,
			".env:1:A=" + a + "|.env:2:B~=${A}${A}${A}${A}|.env:3:C~=${B}|.env:4:D=" + a},
		{`{"dialect": "python", "name": "MY_NAME"}`, chain, int64(len(chain)), ".env:7:MY_NAME=v"},
	} {
		if got := strings.Join(values(ext.Within(c.maxBytes).Extract(t, c.spec, accepttest.File(".env", c.data))), "|"); got != c.want {
			t.Errorf("%s %.40q: got %.200q, want %q", c.spec, c.data, got, c.want)
		}
	}
	x := strings.Repeat("x", 70)
	s, _ := parseSpec(json.RawMessage(`{"dialect": "python"}`))
	for _, c := range []struct {
		data     string
		maxBytes int64
		want     string
	}{
		{"A=" + strings.Repeat("x", 256) + "\nB=${A}${A}${A}${A}\n", 1024, ".env:1:A=" + strings.Repeat("x", 256) + "|.env:2:B=" + strings.Repeat("x", 1024)},
		{"A=" + strings.Repeat("x", 256) + "\nB=${A}${A}${A}${A}y\n", 1024, ".env:1:A=" + strings.Repeat("x", 256) + "|.env:2:B~=${A}${A}${A}${A}y"},
		{"A=" + x + "\nB=${A}${A}\nE=${B:-z}\nF=${NOPE:-${B}}\nG=${B:-}\nH=${A:-${B}}\n", 128,
			".env:1:A=" + x + "|.env:2:B~=${A}${A}|.env:3:E~=${B:-z}|.env:4:F~=${NOPE:-${B}}|.env:5:G~=${B:-}|.env:6:H=" + x + "}"},
		{"A=" + x + "\nB=${A}${A}\nB=${B}y\nC=${B}\n", 128, ".env:1:A=" + x + "|.env:3:B~=${B}y|.env:4:C~=${B}"},
		{"A=" + strings.Repeat("x", 512) + "\n" + strings.Repeat("B=${A}${HOME}\n", 33), 1024, ".env:1:A=" + strings.Repeat("x", 512) + "|.env:34:B~=${A}${HOME}"},
	} {
		read, err := s.read(accepttest.File(".env", c.data), c.maxBytes, wire.MaxValues, newReply(1<<20))
		if got := strings.Join(values(wire.ExtractReply{Values: read}), "|"); err != nil || got != c.want {
			t.Errorf("%.60q at max_bytes %d: got %.200q, %v, want %.200q", c.data, c.maxBytes, got, err, c.want)
		}
	}
}

// Interpolation allocates in proportion to max_bytes: a value that names
// a key of max_bytes/2 bytes again and again, to the file's size, and the
// same value ending in a name the file does not set, cost about 4 times as
// much at 4 times max_bytes. Before, python and ruby built the whole
// value, about max_bytes squared over 16 bytes, before they charged its
// work or met the unset name: 16.8 times as much at 16384 as at 4096, and
// 1.6 GB at 65536. Planted breaks: pyResolve building before it measures;
// rubyVariables writing each piece whatever its length.
func TestInterpolationAllocatesInProportionToMaxBytes(t *testing.T) {
	file := func(m int, end string) []byte {
		var b strings.Builder
		b.WriteString("A=" + strings.Repeat("x", m/2) + "\nB=")
		for b.Len() < m-5-len(end) {
			b.WriteString("${A}")
		}
		return []byte(b.String() + end + "\n")
	}
	for _, spec := range []string{`{"dialect": "python"}`, `{"dialect": "ruby"}`, `{"dialect": "node", "expand": true}`, `{"dialect": "vite"}`} {
		s, _ := parseSpec(json.RawMessage(spec))
		for _, end := range []string{"", "${NOPE}"} {
			var alloc [2]uint64
			for i, m := range []int{4096, 16384} {
				data := file(m, end)
				alloc[i] = extracttest.Allocated(func() { _, _ = s.bindings(data, int64(m)) })
			}
			if ratio := float64(alloc[1]) / float64(alloc[0]); ratio > 8 {
				t.Errorf("%s ending %q: %d bytes at max_bytes 4096 and %d at 16384, %.1f times, want at most 8", spec, end, alloc[0], alloc[1], ratio)
			}
		}
	}
}

// The values of a reply hold at most max_bytes, counting each key, as
// errata counts them: a literal value that would pass that bound is carried
// as the file writes it, not literal, and the values after it, in its file
// and the next, are carried as before while they fit. A reply whose values
// pass the bound even as the files write them is refused at the key that
// passes it. Vite 7.3.8 reads the fuzz input 44058f1fa9822252 whole, its
// values 75211 bytes in all with their keys; at max_bytes 65536 the plugin
// carried each as Vite holds it and errata refused the reply; the input
// is in FuzzDotenv's corpus. Planted breaks: within never marking a value
// not literal, and never refusing; each file of a request given room of
// its own; read carrying each value whole, which FuzzDotenv fails too.
func TestTheReplyHoldsAtMostMaxBytes(t *testing.T) {
	a := strings.Repeat("x", 300)
	e := strings.Repeat("e", 30)
	for _, c := range []struct {
		spec  string
		files []wire.File
		want  string
	}{
		{`{"dialect": "vite"}`, []wire.File{accepttest.File("a", "A="+a+"\nB=$A$A$A\nC=$A$A\n"), accepttest.File("b", "E="+e+"\nD=$E$E$E$E\n")},
			"a:1:A=" + a + "|a:2:B~=$A$A$A|a:3:C=" + a + a + "|b:1:E=" + e + "|b:2:D~=$E$E$E$E"},
		{`{"dialect": "ruby"}`, []wire.File{accepttest.File("a", "A="+a+"\nB=$A$A\nC=$A$A\n")},
			"a:1:A=" + a + "|a:2:B=" + a + a + "|a:3:C~=$A$A"},
		{`{"dialect": "vite", "name": "C"}`, []wire.File{accepttest.File("a", "A="+a+"\nB=$A$A$A\nC=$A$A$A\n")},
			"a:3:C=" + a + a + a},
		{`{"dialect": "node"}`, []wire.File{accepttest.File("a", "A="+a+a+a), accepttest.File("b", "B="+a[:200])},
			"error: b:1: the values hold more than max_bytes, 1024 bytes, in all"},
	} {
		got := strings.Join(values(ext.Within(1024).Extract(t, c.spec, c.files...)), "|")
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %.200q, want %q", c.spec, got, c.want)
		}
	}
}

// doubling is a file whose key n names the key before it twice, and the
// first of which names an empty key: dotenv-expand interpolates each key
// again at each reference, so key n costs 2^n interpolations and holds "".
func doubling(n int) string {
	var b strings.Builder
	b.WriteString("Y=\nK0=$Y\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "K%d=$K%d$K%d\n", i, i-1, i-1)
	}
	return b.String()
}

// A request's files hold at most wire.MaxValues values. Planted break:
// read passing room.
func TestTheValuesAreBounded(t *testing.T) {
	s, _ := parseSpec(json.RawMessage(`{"dialect": "ruby"}`))
	if _, err := s.read(accepttest.File("a", "A=1\nB=2\n"), 1<<20, 1, newReply(1<<20)); err == nil || !strings.Contains(err.Error(), "a:2: the files hold more than 100000 values") {
		t.Fatalf("got %v", err)
	}
}

// A bound refuses past its limit, never at it: a file of as many lines as
// max_bytes allows and a value exactly max_bytes long are read. The value
// is read by the plugin's read and not through a reply: errata counts each
// value's bytes and key to max_bytes in all, so it refuses a reply whose
// one value is max_bytes long, past the plugin's own bound. rubyAtWorkBound
// costs exactly 16 times max_bytes 1024 of work, and is read. Planted
// breaks: prepare and budget.value refusing at the limit; rubyValue
// charging a byte more for each value, n + 2.
func TestTheBoundsHoldAtTheirLimit(t *testing.T) {
	if got := values(ext.Within(1024).Extract(t, `{"dialect": "node"}`, accepttest.File(".env", strings.Repeat("\n", 63)+"A=1"))); strings.Join(got, "|") != ".env:64:A=1" {
		t.Errorf("64 lines at max_bytes 1024: got %q", got)
	}
	s, _ := parseSpec(json.RawMessage(`{"dialect": "ruby"}`))
	read, err := s.read(accepttest.File(".env", "A="+strings.Repeat("x", 256)+"\nB=$A$A$A$A\n"), 1024, wire.MaxValues, newReply(1<<20))
	got := values(wire.ExtractReply{Values: read})
	if err != nil || len(got) != 2 || got[1] != ".env:2:B="+strings.Repeat("x", 1024) {
		t.Errorf("a value of max_bytes: got %.80q, %v", got, err)
	}
	if read, err := s.read(accepttest.File(".env", rubyAtWorkBound), 1024, wire.MaxValues, newReply(1<<20)); err != nil || len(read) != 2 {
		t.Errorf("a read of 16 times max_bytes of work: got %d values, %v", len(read), err)
	}
}

// rubyAtWorkBound is a file ruby reads at exactly 16 times max_bytes 1024
// of work: its text, and each value and its line end.
var rubyAtWorkBound = "A=" + strings.Repeat("x", 511) + "\n" + strings.Repeat("B=${A}\n", 31)

// A reference cycle that reads the environment is refused when a key
// after it in the object's order reaches it: once the environment sets the
// name, dotenv-expand interpolates the cycle without end and the load
// fails, so no value of the file reaches the program. Each refused row
// overflows dotenv-expand 11.0.7's stack with X=x; each read row loads
// with it, and in the fourth, C is not literal although process.env holds
// A's value as it expanded. A self reference that no later key reaches
// loads, the key 1 coming before A, which the file sets first, in the
// object's order. The row of E and D is refused at E, the first key, so
// its component takes the environment that B reaches through A. Planted
// breaks: expandNode not calling refuseCycles; references skipping
// defaults, and reading an escaped reference; follow keeping what a closed
// component reaches from key, and not lowering low; visit not following a
// key from the one that reached it; close leaving each member with its
// own reach, and keeping the stack's own slice; refuse taking a component
// of one key as a cycle always or never, refusing one of more keys only
// when a key outside it reaches it, and refusing a cycle whatever reaches
// it; reachedLater reading positions in the file's order; spread not
// carrying a reach on past the next component.
func TestAReferenceCycleThatReadsTheEnvironmentIsRefused(t *testing.T) {
	for in, line := range map[string]int{
		"A=$X${A}\nB=$A\nC=1\n":        1,
		"A=$B\nB=$X${A}\nC=$A\n":       1,
		"B=$X\nA=$B$A\nC=$A\n":         2,
		"D=$A\nB=$X\nA=$B$A\nC=$A\n":   3,
		"A=$X${Y:-${A}}\nB=$A\nC=1\n":  1,
		"N=$M\nM=${M}$X\nL=$N\n":       2,
		"M=${M}$X\nN=$M\nL=1\n":        1,
		"A=$X${1}\n1=$X${1}\n":         2,
		"E=$D\nD=$E$A\nA=$B\nB=$A$X\n": 1,
	} {
		want := fmt.Sprintf("error: .env:%d: ", line)
		got := values(ext.Extract(t, `{"dialect": "node", "expand": true}`, accepttest.File(".env", in)))
		if len(got) != 1 || !strings.HasPrefix(got[0], want) || !strings.Contains(got[0], "reference cycle that reads the environment") {
			t.Errorf("%q: got %q, want a refusal at %s", in, got, want)
		}
	}
	for in, want := range map[string]map[string]string{
		"A=$A\nB=$X$A\n":             {"A": "$A", "B": "~$X$A"},
		"A=$B\nB=$A\nC=$X\n":         {"A": "$A", "B": "$A", "C": "~$X"},
		"A=\\$A$X\nC=1\n":            {"A": "~\\$A$X", "C": "1"},
		"B=\\$B\\$X\nA=$B$X\nC=$A\n": {"B": "$B$X", "A": "~$B$X", "C": "~$A"},
		"A=${A}${B}\n":               {"A": "~${A}${B}"},
		"A=$X${A}\nC=1\n":            {"A": "~$X${A}", "C": "1"},
		"N=$M\nM=${M}$X\n":           {"N": "${M}$X", "M": "~${M}$X"},
		"1=$X${1}\nA=1\n":            {"1": "~$X${1}", "A": "1"},
	} {
		sameKeys(t, in, readKeys(t, `{"dialect": "node", "expand": true}`, in), want, true)
	}
}

// Each name Object.prototype answers is refused as a key in vite, and as a
// reference to a name the file does not set in node with expand and in
// vite. The names are written out here, not read from inherited, so a
// name the list drops fails the test. Planted break: inherited without
// valueOf, on which Vite fails with "value$1.replace is not a function".
func TestEveryNameObjectPrototypeAnswersIsRefused(t *testing.T) {
	for _, name := range []string{
		"__proto__", "__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__",
		"constructor", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable", "toLocaleString",
		"toString", "valueOf",
	} {
		for _, c := range []struct{ spec, data, reason string }{
			{`{"dialect": "vite"}`, name + "=x\n", keyReason(name)},
			{`{"dialect": "node", "expand": true}`, "A=$" + name + "\n", "Object.prototype"},
			{`{"dialect": "vite"}`, "A=$" + name + "\n", "Object.prototype"},
		} {
			if got := values(ext.Extract(t, c.spec, accepttest.File(".env", c.data))); len(got) != 1 || !strings.Contains(got[0], c.reason) {
				t.Errorf("%s %q: got %q, want a refusal naming %q", c.spec, c.data, got, c.reason)
			}
		}
	}
}

// keyReason is what the refusal of name as a key in vite names: node's
// dotenv drops __proto__ before Vite sees it.
func keyReason(name string) string {
	if name == "__proto__" {
		return "node's dotenv drops"
	}
	return "Vite looks up"
}

// chain is a file of n+1 keys, each but the first naming the one before:
// dotenv-expand reads key n's reference from process.env, which holds the
// key before it as written, and so on down, n-1 levels deep.
func chain(n int) string {
	var b strings.Builder
	b.WriteString("K0=x\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "K%d=$K%d\n", i, i-1)
	}
	return b.String()
}

// The depth bound refuses before the work budget does: a chain 201 levels
// deep is refused as too deep, well inside max_bytes, and one of 200 is
// read. node reads both, but would fail on one some thousands deep, which
// the bound keeps the plugin from reading. Planted break: maxDepth a
// hundred times larger.
func TestTheDepthBoundComesBeforeTheBudget(t *testing.T) {
	spec := `{"dialect": "node", "expand": true}`
	if got := values(ext.Within(1<<16).Extract(t, spec, accepttest.File(".env", chain(201)))); len(got) != 202 || got[201] != ".env:202:K201=x" {
		t.Errorf("200 levels: got %.200q", got)
	}
	got := values(ext.Within(1<<16).Extract(t, spec, accepttest.File(".env", chain(202))))
	if len(got) != 1 || !strings.HasPrefix(got[0], "error: .env:203: the references expand more than 200 levels deep") {
		t.Errorf("201 levels: got %.200q", got)
	}
}

// The bound on values holds across a request's files: each file has the
// room the files before it left. Planted break: extract giving each file
// wire.MaxValues.
func TestTheValueBoundHoldsAcrossFiles(t *testing.T) {
	var half strings.Builder
	for i := range wire.MaxValues / 2 {
		fmt.Fprintf(&half, "K%d=1\n", i)
	}
	r := ext.Extract(t, `{"dialect": "node"}`, accepttest.File("a", half.String()), accepttest.File("b", half.String()), accepttest.File("c", "B=1\n"))
	if r.Error == nil || !strings.HasPrefix(*r.Error, "c:1: the files hold more than 100000 values") {
		t.Errorf("got %d values, error %v", len(r.Values), r.Error)
	}
}

// A value that fills exactly what the reply has left stays literal, and
// one a byte over is carried as the file writes it. The values hold
// key and text: ABC and 255 bytes, then B and 765, 1024 in all, which
// Vite and dotenv-expand expand as written, B three times A's text.
// Planted breaks: within taking a value that fits exactly as past the
// room, and refusing a reply that ends with no room left.
func TestAValueMayFillTheRoomExactly(t *testing.T) {
	a := strings.Repeat("x", 255)
	f := accepttest.File("a", "ABC="+a+"\nB=$ABC$ABC$ABC\n")
	for _, c := range []struct {
		maxBytes int64
		want     string
	}{
		{1024, "a:1:ABC=" + a + "|a:2:B=" + a + a + a},
		{1023, "a:1:ABC=" + a + "|a:2:B~=$ABC$ABC$ABC"},
	} {
		got := strings.Join(values(ext.Within(c.maxBytes).Extract(t, `{"dialect": "vite"}`, f)), "|")
		if got != c.want {
			t.Errorf("max_bytes %d: got %.120q, want %.120q", c.maxBytes, got, c.want)
		}
	}
}

// rubyVariables gives a value past max_bytes no text and marks it not
// literal, beside its length, so a caller that skips budget.length carries
// no value cut short as literal. Planted break: rubyVariables returning the
// text it built up to the bound, literal.
func TestRubyVariablesPastTheBoundIsNotLiteral(t *testing.T) {
	k := newKeep()
	k.set(binding{key: "A", text: "xyz", literal: true})
	if r, n := rubyVariables("$A$A", k, 5); r != (rbVal{}) || n != 6 {
		t.Errorf("got %+v and %d, want no value and 6", r, n)
	}
	if r, n := rubyVariables("$A$A", k, 6); r != (rbVal{"xyzxyz", true}) || n != 6 {
		t.Errorf("at the bound: got %+v and %d, want xyzxyz literal and 6", r, n)
	}
}
