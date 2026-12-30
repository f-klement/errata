package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// tag is the spec of the test kind: a JSON string, refused when empty.
type tag string

// parseTag reads a spec, a JSON string, and refuses the empty one.
func parseTag(raw json.RawMessage) (tag, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	if s == "" {
		return "", errors.New("the tag is empty")
	}
	return tag(s), nil
}

// written is the spec as build returns it.
func (t tag) written() json.RawMessage {
	out, _ := json.Marshal(string(t) + "!")
	return out
}

// kindOf is a kind named t that speaks speaks. Its entry's description is
// labelled with its tag, and an entry of the tag "searches" names a search;
// its extract replies with one value of the tag in each file.
func kindOf(speaks ...int) Kind[tag] {
	return Kind[tag]{Name: "t", Version: "1.2.3", Speaks: speaks, Where: wire.WhereFiles,
		Fields: []wire.Field{{Name: "f", Type: wire.TypeString}},
		Parse:  parseTag, Written: tag.written,
		Description: func(t tag) wire.Description {
			d := wire.Description{Label: string(t)}
			if t == "searches" {
				d.Searches = []wire.Search{{Names: []string{"a"}}}
			}
			return d
		},
		Extract: func(t tag, req wire.ExtractRequest) wire.ExtractReply {
			text := string(t)
			values := []wire.Value{}
			for _, f := range req.Files {
				values = append(values, wire.Value{Text: &text, File: f.Path, Line: 1})
			}
			return wire.ExtractReply{Values: values}
		}}
}

// answer sends req, marshalled, to k and returns the reply or the error.
func answer(t *testing.T, k Kind[tag], req any) (string, error) {
	t.Helper()
	in, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := k.Respond(in)
	return string(out), err
}

// describe offers each list of versions to a kind and holds its reply to
// the newest of its versions errata offers, with extract as its operation
// from protocol 2 on and rendered from 5 on, or to the versions it speaks
// when errata offers none of them. Planted breaks: the oldest version
// chosen; operations left out in protocol 3; operations named in
// protocol 1 (chosen > 1 made >= 1); rendered said in protocol 1;
// rendered said by a kind that does not read rendered objects; needs_file
// said in protocol 7.
func TestDescribeChoosesTheNewestVersionOffered(t *testing.T) {
	rendered := kindOf(wire.Protocol, wire.Protocol5)
	rendered.Rendered = true
	needs := kindOf(wire.Protocol7, wire.Protocol8)
	needs.NeedsFile = true
	for _, c := range []struct {
		k      Kind[tag]
		offers []int
		want   string
	}{
		{kindOf(1), []int{1, 2, 3, 4, 5, 6}, `{"protocol":1,"name":"t","version":"1.2.3","where":"files","fields":[{"name":"f","type":"string"}]}`},
		{kindOf(3), []int{1, 2, 3}, `{"protocol":3,"name":"t","version":"1.2.3","operations":["extract"],"where":"files","fields":[{"name":"f","type":"string"}]}`},
		{rendered, []int{1, 2, 3, 4, 5, 6}, `{"protocol":5,"name":"t","version":"1.2.3","operations":["extract"],"rendered":true,"where":"files","fields":[{"name":"f","type":"string"}]}`},
		{rendered, []int{1, 2, 3, 4}, `{"protocol":1,"name":"t","version":"1.2.3","where":"files","fields":[{"name":"f","type":"string"}]}`},
		{kindOf(1, 5), []int{5}, `{"protocol":5,"name":"t","version":"1.2.3","operations":["extract"],"where":"files","fields":[{"name":"f","type":"string"}]}`},
		{kindOf(1), []int{2, 3}, `{"protocols":[1],"name":"t","version":"1.2.3"}`},
		{kindOf(1, 5), []int{3}, `{"protocols":[1,5],"name":"t","version":"1.2.3"}`},
		{needs, []int{7, 8}, `{"protocol":8,"name":"t","version":"1.2.3","operations":["extract"],"needs_file":true,"where":"files","fields":[{"name":"f","type":"string"}]}`},
		{needs, []int{7}, `{"protocol":7,"name":"t","version":"1.2.3","operations":["extract"],"where":"files","fields":[{"name":"f","type":"string"}]}`},
	} {
		got, err := answer(t, c.k, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: c.offers})
		if err != nil || got != c.want {
			t.Errorf("%v offered to a kind of %v: got %s, %v; want %s", c.offers, c.k.Speaks, got, err, c.want)
		}
	}
}

// Every describe reply the module writes is one errata accepts. Planted
// break: operations left out from protocol 2 on, which errata refuses.
func TestErrataAcceptsEveryDescribeReply(t *testing.T) {
	rendered := kindOf(wire.Protocol, wire.Protocol3, wire.Protocol5, wire.Protocol7, wire.Protocol8)
	rendered.Rendered = true
	for _, offered := range Protocols {
		got, err := answer(t, rendered, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{offered}})
		if err != nil {
			t.Fatal(err)
		}
		var d wire.DescribeReply
		if err := wire.Decode([]byte(got), &d); err != nil {
			t.Fatalf("protocol %d: errata refuses %s: %v", offered, got, err)
		}
		if err := d.Check(); err != nil || d.Protocol != offered {
			t.Fatalf("protocol %d: errata refuses %s: %v", offered, got, err)
		}
	}
}

// A build or extract request in a version the kind does not speak is
// refused, naming the versions it does; one in a version it speaks is
// answered. Planted breaks: checkProtocol passing any version; the message
// naming the first version alone.
func TestARequestInAnotherVersionIsRefused(t *testing.T) {
	k := kindOf(wire.Protocol, wire.Protocol5)
	for _, c := range []struct {
		req  any
		want string
	}{
		{wire.BuildRequest{Protocol: 3, Op: wire.OpBuild, Entries: []wire.Entry{}}, "the request is written in protocol 3, and errata-ext-t speaks 1 and 5"},
		{wire.ExtractRequest{Protocol: 2, Op: wire.OpExtract, Spec: json.RawMessage(`"a"`), Files: []wire.File{}, Values: map[string][]wire.Value{}, MaxBytes: 1}, "the request is written in protocol 2, and errata-ext-t speaks 1 and 5"},
	} {
		if _, err := answer(t, k, c.req); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
	for _, v := range []int{1, 5} {
		if got, err := answer(t, k, wire.BuildRequest{Protocol: v, Op: wire.OpBuild, Entries: []wire.Entry{}}); err != nil || got != `{"built":[]}` {
			t.Errorf("protocol %d: got %s, %v", v, got, err)
		}
	}
}

// A kind that states a version this package does not answer, lists its
// versions out of order or none, or reads rendered objects or needs an
// entry's file without a version that says so, answers no request at all, so every test of that
// plugin fails. Planted breaks: check passing any version Protocols does
// not hold; the order check comparing with the first version; Rendered
// passed with 1 alone; NeedsFile passed with 7 last.
func TestAKindOfAVersionTheModuleDoesNotAnswerIsRefused(t *testing.T) {
	rendered := kindOf(wire.Protocol, wire.Protocol3)
	rendered.Rendered = true
	needs := kindOf(wire.Protocol3, wire.Protocol7)
	needs.NeedsFile = true
	for _, c := range []struct {
		k    Kind[tag]
		want string
	}{
		{kindOf(), "errata-ext-t speaks no version of the protocol"},
		{kindOf(2), "errata-ext-t speaks protocol 2, which package serve does not answer; it answers 1 and 3 and 5"},
		{kindOf(1, 3, 6), "errata-ext-t speaks protocol 6, which package serve does not answer"},
		{kindOf(1, 4), "errata-ext-t speaks protocol 4, which package serve does not answer"},
		{kindOf(5, 3), "errata-ext-t lists the versions it speaks as 5 and 3, not lowest first"},
		{kindOf(1, 3, 3), "errata-ext-t lists the versions it speaks as 1 and 3 and 3, not lowest first"},
		{kindOf(1, 5, 3), "errata-ext-t lists the versions it speaks as 1 and 5 and 3, not lowest first"},
		{rendered, "errata-ext-t reads rendered objects and speaks 1 and 3, none of which says so"},
		{needs, "errata-ext-t needs an entry's file and speaks 3 and 7, none of which says so"},
	} {
		_, err := answer(t, c.k, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: wire.Protocols})
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("a kind of %v: got %v, want %s", c.k.Speaks, err, c.want)
		}
	}
}

// Every version this package answers is one wire defines, so a plugin
// that speaks it speaks a version errata knows. Planted break: Protocols
// holding 7.
func TestTheModuleAnswersOnlyVersionsWireDefines(t *testing.T) {
	for _, v := range Protocols {
		if !slices.Contains(wire.Protocols, v) {
			t.Errorf("Protocols holds %d, which wire does not define", v)
		}
	}
}

// build answers each entry in order: a spec Parse refuses gets its error,
// and one it reads gets the spec written out and its description, with
// the shape flat and the fields and reads empty where the kind left them
// out, and kept where it set them. Planted breaks: the results in reverse
// order; Fields left nil, which wire writes as null; a set shape replaced
// with flat.
func TestBuildAnswersEachEntryInOrder(t *testing.T) {
	k := kindOf(wire.Protocol3)
	record := k.Description
	k.Description = func(t tag) wire.Description {
		if t == "record" {
			return wire.Description{Label: "r", Shape: wire.ShapeRecord, Fields: []string{"x"}, Reads: []string{"y"}}
		}
		return record(t)
	}
	got, err := answer(t, k, wire.BuildRequest{Protocol: 3, Op: wire.OpBuild, Entries: []wire.Entry{
		{Rule: "a", Spec: json.RawMessage(`"one"`)},
		{Rule: "b", Spec: json.RawMessage(`""`)},
		{Rule: "c", Spec: json.RawMessage(`"record"`)},
		{Rule: "d", Spec: json.RawMessage(`"searches"`)},
	}})
	want := `{"built":[` +
		`{"spec":"one!","description":{"label":"one","not_literal":false,"shape":"flat","fields":[],"reads":[]}},` +
		`{"error":"the tag is empty"},` +
		`{"spec":"record!","description":{"label":"r","not_literal":false,"shape":"record","fields":["x"],"reads":["y"]}},` +
		`{"spec":"searches!","description":{"label":"searches","not_literal":false,"shape":"flat","fields":[],"reads":[],"searches":[{"names":["a"]}]}}]}`
	if err != nil || got != want {
		t.Fatalf("got %s, %v\nwant %s", got, err, want)
	}
	var reply wire.BuildReply
	if err := wire.Decode([]byte(got), &reply); err != nil {
		t.Fatalf("errata refuses %s: %v", got, err)
	}
}

// extract answers with what the kind's Extract makes of the spec and the
// files; a spec Parse refuses breaks the protocol, since errata sends only
// a spec its build returned. Planted breaks: the spec's refusal answered
// as an error reply; the request's files left out of Extract's request.
func TestExtractAnswersWithTheKindsReply(t *testing.T) {
	k := kindOf(wire.Protocol)
	got, err := answer(t, k, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: json.RawMessage(`"v"`),
		Files: []wire.File{{Path: "a", Data: []byte("x")}, {Path: "b", Data: []byte("y")}}, Values: map[string][]wire.Value{}, MaxBytes: 1})
	if want := `{"values":[{"text":"v","file":"a","line":1},{"text":"v","file":"b","line":1}]}`; err != nil || got != want {
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
	_, err = answer(t, k, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: json.RawMessage(`""`), Files: []wire.File{}, Values: map[string][]wire.Value{}, MaxBytes: 1})
	if want := "the extract request's spec: the tag is empty"; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

// A request that is no JSON object, names another op, or breaks wire's
// strict decode is refused, and Main exits 2 with the reason on stderr
// under the plugin's name, writing nothing to stdout. Planted breaks: the
// op's refusal dropped, so an unknown op reads as describe; Main exiting
// 0 on an error.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`[]`:             "errata-ext-t: the request is no JSON object",
		`{"op": "list"}`: `errata-ext-t: the request's op is "list", none of describe, build and extract`,
		`{"op": "describe", "protocols": [1], "x": 1}`:                             "unknown field",
		`{"protocol": 1, "op": "build", "entries": null}`:                          "null",
		`{"protocol": 1, "op": "extract", "spec": "a", "files": [], "values": {}}`: `"max_bytes" is missing`,
	} {
		var stdout, stderr bytes.Buffer
		code := kindOf(1).Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "errata-ext-t: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// failing is a writer that refuses every write.
type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// Main writes the reply to stdout and exits 0, and exits 2 naming the
// error when stdout refuses the reply. Planted breaks: Main writing the
// request back; the write's error dropped.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := kindOf(1).Main(strings.NewReader(`{"op": "describe", "protocols": [2]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 ||
		stdout.String() != `{"protocols":[1],"name":"t","version":"1.2.3"}` {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stderr.Reset()
	if code := kindOf(1).Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), failing{}, &stderr); code != 2 || stderr.String() != "errata-ext-t: broken pipe\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}
