package turtle

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// values are the values of an extract reply, each as file:line=text, with
// [condition] after a value that has one and (not literal) after one that
// is not, or the reply's error or no_value as error: and no value:.
func values(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.Condition != nil {
			s += " [" + *v.Condition + "]"
		}
		if v.NotLiteral {
			s += " (not literal)"
		}
		out = append(out, s)
	}
	return out
}

// sameValues fails the test unless got is want.
func sameValues(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	g := values(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// describe offers protocol 1 and the plugin chooses it, naming itself
// turtle at its version, with its fields in order, none required. Planted
// break: Where set to file, which a files entry then could not use.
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
		names = append(names, f.Name+":"+f.Type+":"+strconv.FormatBool(f.Required))
	}
	if d.Protocol != 1 || d.Name != "turtle" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "subject:string:false predicate:string:false object:string:false prefix:string:false prefixes:map:false" {
		t.Fatalf("got %s", out)
	}
}

// A describe that offers no version the plugin speaks gets the versions it
// does speak. Planted break: Speaks naming 3.
func TestDescribeOfOtherVersionsListsProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2, 3}})
	v, err := wire.ReadVersion(out)
	if err != nil || v.Chose() || len(v.Protocols) != 1 || v.Protocols[0] != 1 || v.Name != "turtle" {
		t.Fatalf("got %s, %v", out, err)
	}
}

// A build writes the spec out with its prefixes sorted, so two entries
// that bind the same prefixes in another order are one place, and leaves
// out what the entry leaves out. The label says when the values are
// subjects or namespaces, and every value is flat text, of which a blank
// node is not literal. Planted breaks: parsePrefixes without its sort;
// label naming subjects for every spec; written leaving out the object;
// describe saying not_literal false.
func TestBuildWritesTheSpecOut(t *testing.T) {
	for spec, want := range map[string][2]string{
		`{"subject": "ex:Core", "predicate": "owl:versionInfo"}`: {`{"subject":"ex:Core","predicate":"owl:versionInfo"}`, "turtle"},
		`{"subject": "<http://e/a>", "predicate": "a", "prefixes": [{"key": "z", "value": "http://z/"}, {"key": "", "value": "http://d/"}]}`: {
			`{"subject":"\u003chttp://e/a\u003e","predicate":"a","prefixes":[{"key":"","value":"http://d/"},{"key":"z","value":"http://z/"}]}`, "turtle"},
		`{"predicate": "rdf:type"}`:                 {`{"predicate":"rdf:type"}`, "turtle"},
		`{"predicate": "a", "object": "owl:Class"}`: {`{"predicate":"a","object":"owl:Class"}`, "turtle, subjects"},
		`{}`:               {`{}`, "turtle, subjects"},
		`{"prefixes": []}`: {`{}`, "turtle, subjects"},
		`{"prefix": "ex"}`: {`{"prefix":"ex"}`, "turtle, namespaces"},
		`{"prefix": ""}`:   {`{"prefix":""}`, "turtle, namespaces"},
	} {
		b := ext.Build(t, spec)
		if b.Error != nil || string(b.Spec) != want[0] || b.Description.Label != want[1] ||
			b.Description.Shape != wire.ShapeFlat || !b.Description.NotLiteral || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s, %+v, %v, want %s labelled %s", spec, b.Spec, b.Description, b.Error, want[0], want[1])
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error. Planted breaks, each its row's: check without its
// case of subject without predicate, of object without predicate, of all
// three, or of prefix with another key; checkPrefix passing a prefix with
// its colon; readName passing a blank node
// label, an IRI with no scheme, an IRI with text after its >, a for a
// subject, a name with no colon, a local part the grammar refuses or text
// after one; parsePrefixes passing a prefix written twice, a prefix with a
// _ first or a dot last, an IRI with no scheme, or one with a space.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"subject": "ex:a"}`:                     "predicate is required with subject",
		`{"subject": "_:b", "predicate": "ex:p"}`: `subject is "_:b": a blank node label names a node only inside its own file`,
		`{"predicate": "<a/b>"}`:                  `predicate is "<a/b>": write a full IRI with its scheme in < and >`,
		`{"predicate": "<http://a/b>x"}`:          `predicate is "<http://a/b>x": write a full IRI`,
		`{"predicate": "<http://a b>"}`:           `predicate is "<http://a b>": write a full IRI`,
		`{"subject": "a", "predicate": "ex:p"}`:   `subject is "a": write a prefixed name such as ex:Core`,
		`{"predicate": "Core"}`:                   `predicate is "Core": write a prefixed name`,
		`{"predicate": "ex:-a"}`:                  `predicate is "ex:-a": the part after the colon is no local name of Turtle's`,
		`{"predicate": "ex:a b"}`:                 `predicate is "ex:a b": the part after the colon`,
		`{"predicate": "ex:a\\q"}`:                `predicate is "ex:a\\q": the part after the colon`,
		`{"predicate": "ex:a."}`:                  `predicate is "ex:a.": the part after the colon`,
		`{"predicate": ""}`:                       `predicate is "": write a prefixed name`,
		`{"prefixes": [{"key": "a", "value": "http://a/"}, {"key": "a", "value": "http://b/"}]}`: `prefixes binds "a:" twice`,
		`{"prefixes": [{"key": "_a", "value": "http://a/"}]}`:                                    `prefixes binds "_a", which is no prefix of Turtle's`,
		`{"prefixes": [{"key": "a.", "value": "http://a/"}]}`:                                    `prefixes binds "a.", which is no prefix`,
		`{"prefixes": [{"key": "a:", "value": "http://a/"}]}`:                                    `prefixes binds "a:", which is no prefix`,
		`{"prefixes": [{"key": "a", "value": "a/b"}]}`:                                           `prefixes binds "a:" to "a/b"; write a full IRI with its scheme`,
		`{"prefixes": [{"key": "a", "value": "http://a b/"}]}`:                                   `prefixes binds "a:" to "http://a b/"`,
		`{"prefixes": [{"key": "a", "value": "http://a/>"}]}`:                                    `prefixes binds "a:" to "http://a/>"`,
		`{"predicate": "ex:a", "object": "x"}`:                                                   `object is "x": write a prefixed name`,
		`{"predicate": "ex:a", "object": "a"}`:                                                   `object is "a": write a prefixed name`,
		`{"predicate": "ex:a", "object": "\"x\""}`:                                               `object is "\"x\"": write a prefixed name`,
		`{"object": "ex:o"}`:                                                  "predicate is required with object",
		`{"subject": "ex:s", "object": "ex:o"}`:                               "predicate is required with subject",
		`{"subject": "ex:s", "predicate": "ex:p", "object": "ex:o"}`:          "subject, predicate and object together leave no position",
		`{"prefix": "ex", "predicate": "ex:p"}`:                               "prefix takes no subject, predicate, object or prefixes",
		`{"prefix": "ex", "prefixes": [{"key": "ex", "value": "http://e/"}]}`: "prefix takes no subject, predicate, object or prefixes",
		`{"prefix": "ex:"}`:                                                   `prefix is "ex:", which is no prefix of Turtle's`,
		`{"prefix": "_x"}`:                                                    `prefix is "_x", which is no prefix`,
		`{"prefix": 1}`:                                                       "cannot unmarshal",
		`{"wanted": "ex"}`:                                                    `unknown field "wanted"`,
		`{"Predicate": "ex:a"}`:                                               `the member "Predicate" must be written "predicate"`,
		`[1]`:                                                                 "an object is required",
		`{"predicate": 1}`:                                                    "cannot unmarshal",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// The names a spec may write: a prefixed name with any part Turtle allows,
// the empty prefix, a full IRI with escapes, and a for rdf:type only as a
// predicate. Planted breaks: readName decoding no escape in a local part;
// readName taking a as a prefixed name.
func TestReadNameReadsTurtlesNames(t *testing.T) {
	for text, want := range map[string]name{
		"ex:Core":      {written: "ex:Core", prefix: "ex", local: "Core"},
		":x":           {written: ":x", local: "x"},
		"ex:":          {written: "ex:", prefix: "ex"},
		`ex:a\,b%20c`:  {written: `ex:a\,b%20c`, prefix: "ex", local: "a,b%20c"},
		"e.x:a:b.c":    {written: "e.x:a:b.c", prefix: "e.x", local: "a:b.c"},
		`<http://e/é>`: {written: `<http://e/é>`, iri: "http://e/é"},
		"a":            {written: "a", iri: rdfType},
	} {
		got, err := readName(text, true)
		if err != nil || *got != want {
			t.Errorf("%s: got %+v, %v, want %+v", text, got, err, want)
		}
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr. Planted break: Main exiting 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`{"protocol": 2, "op": "build", "entries": []}`:                                                         "written in protocol 2, and errata-ext-turtle speaks 1",
		`{"protocol": 1, "op": "extract", "spec": {"subject": "x"}, "files": [], "values": {}, "max_bytes": 1}`: "predicate is required with subject",
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-turtle: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0, and fails on a stream it
// cannot read or write. Planted break: Main ignoring the write's error.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "turtle" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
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

// file is a request's file of Turtle at path.
func file(path, data string) wire.File { return accepttest.File(path, data) }
