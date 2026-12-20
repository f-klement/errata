package accepttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fake is a plugin that replies with built to a build request and with
// extracted to an extract request, and keeps the last request it got. It
// describes itself with one field, k of type int, in the protocol errata
// offers first, or in chooses when that is set.
type fake struct {
	built, extracted string
	chooses          int
	last             []byte
}

func (f *fake) respond(request []byte) ([]byte, error) {
	f.last = request
	var head struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(request, &head); err != nil {
		return nil, err
	}
	switch head.Op {
	case wire.OpDescribe:
		return f.describe(request)
	case wire.OpBuild:
		return []byte(f.built), nil
	case wire.OpExtract:
		return []byte(f.extracted), nil
	}
	return nil, errors.New("no such op " + head.Op)
}

// describe is f's describe reply to request.
func (f *fake) describe(request []byte) ([]byte, error) {
	var req wire.DescribeRequest
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, err
	}
	d := wire.DescribeReply{Protocol: req.Protocols[0], Name: "f", Version: "1.0.0", Where: wire.WhereFile, Fields: []wire.Field{{Name: "k", Type: wire.TypeInt}}}
	if f.chooses != 0 {
		d.Protocol = f.chooses
	}
	if d.Protocol > wire.Protocol {
		d.Operations = []string{wire.OpExtract}
	}
	return json.Marshal(d)
}

// flatBuilt is a build reply that takes its entry, with a flat description.
const flatBuilt = `{"built": [{"spec": {"k": 1}, "description": {"label": "l", "shape": "flat", "not_literal": false, "fields": [], "reads": []}}]}`

// stop is what fatal panics with, so the code after a Fatal does not run.
type stop struct{}

// rec is a T that keeps the message of the Fatal or Fatalf that stops it.
type rec struct{ msg string }

func (r *rec) Helper() {}

func (r *rec) Fatal(args ...any) {
	r.msg = fmt.Sprint(args...)
	panic(stop{})
}

func (r *rec) Fatalf(format string, args ...any) {
	r.msg = fmt.Sprintf(format, args...)
	panic(stop{})
}

// fails runs f with a rec and returns the message that stopped it, or ""
// when nothing did.
func fails(f func(T)) (msg string) {
	r := &rec{}
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(stop); !ok {
				panic(p)
			}
			msg = r.msg
		}
	}()
	f(r)
	return ""
}

// Extract fails a test whose plugin replies with a value errata refuses,
// with errata's reason: on a line past its file's last as errata counts
// lines, in a file the request did not send, past max_bytes. A plugin's
// unit tests then fail on such a reply, not only its end to end test.
// Planted break: ExtractBuilt not failing on Accept's error.
func TestExtractFailsOnAReplyErrataRefuses(t *testing.T) {
	for _, c := range []struct {
		values   string
		maxBytes int64
		want     string
	}{
		{`[{"file": "f", "line": 3, "text": "x"}]`, 0, "its line 3 is not in f, which has 2 lines"},
		{`[{"file": "g", "line": 1, "text": "x"}]`, 0, `its file "g" is none of the request's files`},
		{`[{"file": "f", "line": 1, "text": "xyz"}]`, 2, "more than 2 bytes"},
	} {
		f := &fake{built: flatBuilt, extracted: `{"values": ` + c.values + `}`}
		p := Plugin{Respond: f.respond}.Within(c.maxBytes)
		msg := fails(func(t T) { p.Extract(t, `{}`, File("f", "a\nb")) })
		if !strings.Contains(msg, "errata refuses the extract reply") || !strings.Contains(msg, c.want) {
			t.Errorf("%s within %d: got %q, want errata's refusal %q", c.values, c.maxBytes, msg, c.want)
		}
	}
}

// Extract returns a reply errata takes, and Accept its values as errata
// holds them; a request is written in protocol 1 with max_bytes 32 MiB
// unless the Plugin says otherwise, and sends no files as an empty list,
// which a plugin can read, not null. Planted breaks: protocol defaulting
// to 0; maxBytes ignoring MaxBytes; Accept sending nil files; Accept
// sending a max_bytes other than the one it checks.
func TestExtractReturnsAReplyErrataTakes(t *testing.T) {
	f := &fake{built: flatBuilt, extracted: `{"values": [{"file": "f", "line": 2, "text": "b"}]}`}
	p := Plugin{Respond: f.respond}
	reply := p.Extract(t, `{}`, File("f", "a\nb"))
	if len(reply.Values) != 1 || *reply.Values[0].Text != "b" {
		t.Fatalf("got %+v", reply)
	}
	var req wire.ExtractRequest
	if err := json.Unmarshal(f.last, &req); err != nil || req.Protocol != 1 || req.MaxBytes != MaxBytes || string(req.Spec) != `{"k":1}` {
		t.Fatalf("sent %s, %v", f.last, err)
	}
	reply, got, err := Plugin{Respond: f.respond, Protocol: 3}.Within(5).Accept(t, p.Build(t, `{}`), File("f", "a\nb"))
	if err != nil || len(reply.Values) != 1 || len(got) != 1 || got[0].At != (check.Location{File: "f", Line: 2}) {
		t.Fatalf("got %+v, %+v, %v", reply, got, err)
	}
	if err := json.Unmarshal(f.last, &req); err != nil || req.Protocol != 3 || req.MaxBytes != 5 {
		t.Fatalf("sent %s, %v", f.last, err)
	}
	f.extracted = `{"no_value": "none"}`
	if _, got, err := p.Accept(t, p.Build(t, `{}`)); err != nil || got != nil || !strings.Contains(string(f.last), `"files":[]`) {
		t.Fatalf("no files: got %+v, %v, sent %s", got, err, f.last)
	}
}

// Build fails a test whose plugin replies with a build reply errata
// refuses: one that does not decode, one with a result for each of two
// entries, a spec written out with a member the plugin does not declare or
// of another type than it declares, a description errata refuses; and
// Extract one whose build refuses the spec. Refusal is the error of a
// build that refuses, and "" for one that builds. Planted breaks: Build
// skipping AcceptBuilt; Build reading the first of two results; the host's
// builtFields taking an undeclared member or skipping the type check;
// Extract going on past a refused spec.
func TestBuildFailsOnAReplyErrataRefuses(t *testing.T) {
	refused := `{"built": [{"error": "no"}]}`
	for built, want := range map[string]string{
		`{"built": 1}`: "errata refuses the build reply",
		`{"built": [{"error": "a"}, {"error": "b"}]}`: "it holds 2 results for 1 entries",
		`{"built": [{"spec": {"j": 1}, "description": {"label": "l", "shape": "flat", "not_literal": false, "fields": [], "reads": []}}]}`:   `its spec holds "j", which the plugin does not declare`,
		`{"built": [{"spec": {"k": "1"}, "description": {"label": "l", "shape": "flat", "not_literal": false, "fields": [], "reads": []}}]}`: "result 0: its spec's k: an integer is required",
		`{"built": [{"spec": {}, "description": {"label": "", "shape": "flat", "not_literal": false, "fields": [], "reads": []}}]}`:          "the label",
	} {
		p := Plugin{Respond: (&fake{built: built}).respond}
		if msg := fails(func(t T) { p.Build(t, `{}`) }); !strings.Contains(msg, want) {
			t.Errorf("%s: got %q, want %q", built, msg, want)
		}
	}
	p := Plugin{Respond: (&fake{built: refused}).respond}
	if got := p.Refusal(t, `{}`); got != "no" {
		t.Errorf("a refused spec: got %q", got)
	}
	if got := (Plugin{Respond: (&fake{built: flatBuilt}).respond}).Refusal(t, `{}`); got != "" {
		t.Errorf("a spec that builds: got %q", got)
	}
	if msg := fails(func(t T) { p.Extract(t, `{"s": 1}`) }); msg != `build {"s": 1}: no` {
		t.Errorf("extract of a refused spec: got %q", msg)
	}
	b := p.Build(t, `{}`)
	if msg := fails(func(t T) { _, _, _ = p.Accept(t, b) }); !strings.Contains(msg, "takes no entry") {
		t.Errorf("accept of a refused result: got %q", msg)
	}
	b = wire.Built{Spec: json.RawMessage(`{}`), Description: &wire.Description{Shape: wire.ShapeFlat}}
	if msg := fails(func(t T) { _, _, _ = p.Accept(t, b) }); !strings.Contains(msg, "errata refuses the build result") {
		t.Errorf("accept of a result errata refuses: got %q", msg)
	}
}

// Describe returns the plugin's describe reply in the protocol errata
// offers, and Build fails a test whose plugin replies with a describe reply
// that does not decode, breaks DescribeReply.Check or chooses another
// protocol than the one offered. Planted breaks: Describe skipping Check;
// Describe taking any protocol; Describe offering wire.Protocols.
func TestDescribeFailsOnAReplyErrataRefuses(t *testing.T) {
	f := &fake{built: flatBuilt}
	if d := (Plugin{Respond: f.respond, Protocol: 3}).Describe(t); d.Protocol != 3 || string(f.last) != `{"op":"describe","protocols":[3]}` {
		t.Errorf("got %+v, sent %s", d, f.last)
	}
	for name, c := range map[string]struct {
		respond func([]byte) ([]byte, error)
		want    string
	}{
		"no decode": {func([]byte) ([]byte, error) { return []byte(`{"protocol": 1}`), nil }, "errata refuses the describe reply"},
		"check": {func([]byte) ([]byte, error) {
			return []byte(`{"protocol": 1, "name": "f", "version": "1.0.0", "where": "x", "fields": []}`), nil
		}, "where is \"x\""},
		"protocol": {(&fake{built: flatBuilt, chooses: 3}).respond, "chooses protocol 3, and errata offered 1 alone"},
	} {
		p := Plugin{Respond: c.respond}
		if msg := fails(func(t T) { p.Build(t, `{}`) }); !strings.Contains(msg, c.want) {
			t.Errorf("%s: got %q, want %q", name, msg, c.want)
		}
	}
}

// Send fails a test on a request the plugin cannot answer and on one that
// does not marshal. Planted break: Send returning the error's reply.
func TestSendFailsOnARequestThePluginCannotAnswer(t *testing.T) {
	p := Plugin{Respond: (&fake{}).respond}
	if msg := fails(func(t T) { p.Send(t, map[string]string{"op": "x"}) }); !strings.Contains(msg, `{"op":"x"}: no such op x`) {
		t.Errorf("got %q", msg)
	}
	if msg := fails(func(t T) { p.Send(t, func() {}) }); !strings.Contains(msg, "unsupported type") {
		t.Errorf("got %q", msg)
	}
}

// Data is the bytes of the file a value lies in, and nil for a value in
// none of the files; JSON is a value marshalled, and "" for one that does
// not marshal; File is a file of a path and its data. Planted break: Data
// returning the first file's bytes.
func TestDataAndJSON(t *testing.T) {
	files := []wire.File{File("a", "1"), File("b", "2")}
	if got := Data(files, wire.Value{File: "b"}); string(got) != "2" {
		t.Errorf("got %q", got)
	}
	if got := Data(files, wire.Value{File: "c"}); got != nil {
		t.Errorf("got %q", got)
	}
	if got := JSON(map[string]int{"a": 1}); got != `{"a":1}` {
		t.Errorf("got %q", got)
	}
	if got := JSON(func() {}); got != "" {
		t.Errorf("got %q", got)
	}
	if got := File("p", "d"); got.Path != "p" || string(got.Data) != "d" {
		t.Errorf("got %+v", got)
	}
}
