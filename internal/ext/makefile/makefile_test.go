package makefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// tb is what the helpers need of a test, which a rapid.T has too.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// respond runs one request through Respond and fails the test on an error.
func respond(t tb, req any) []byte {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Respond(data)
	if err != nil {
		t.Fatalf("Respond: %v", err)
	}
	return out
}

// buildOne builds the one entry whose spec is raw.
func buildOne(t tb, raw string) wire.Built {
	t.Helper()
	out := respond(t, wire.BuildRequest{Protocol: 3, Op: wire.OpBuild, Entries: []wire.Entry{{Rule: "r", Spec: json.RawMessage(raw)}}})
	var reply wire.BuildReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the build reply %s: %v", out, err)
	}
	return reply.Built[0]
}

// file is a file of a request.
func file(name, text string) wire.File { return wire.File{Path: name, Data: []byte(text)} }

// extractReply builds raw and extracts it from files, through the protocol.
func extractReply(t tb, raw string, files ...wire.File) wire.ExtractReply {
	t.Helper()
	b := buildOne(t, raw)
	if b.Error != nil {
		t.Fatalf("the spec %s is refused: %s", raw, *b.Error)
	}
	out := respond(t, wire.ExtractRequest{Protocol: 3, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	return reply
}

// cells are the values of a reply as text@line, with ! after a value that
// is not literal and its condition in brackets; or no value: or error:
// and the reason.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		c := *v.Text + "@" + strconv.Itoa(v.Line)
		if v.NotLiteral {
			c += "!"
		}
		if v.Condition != nil {
			c += " [" + *v.Condition + "]"
		}
		out = append(out, c)
	}
	return out
}

// read is the cells of the value of variable in a Makefile of text.
func read(t tb, text, variable string) []string {
	t.Helper()
	return cells(extractReply(t, `{"variable":"`+variable+`"}`, file("Makefile", text)))
}

// The protocol: describe offers protocol 3 and the kind's fields, an
// errata that offers no 3 hears the versions the plugin speaks, and an
// unknown op or a request of another protocol is refused. Planted break:
// describe answering protocol 1, which errata reads with no searches.
func TestDescribe(t *testing.T) {
	var d wire.DescribeReply
	if err := wire.Decode(respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: wire.Protocols}), &d); err != nil {
		t.Fatal(err)
	}
	if d.Protocol != 3 || d.Name != "make" || d.Where != wire.WhereFile || len(d.Fields) != 5 {
		t.Fatalf("describe: %+v", d)
	}
	out := respond(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	if !bytes.Contains(out, []byte(`"protocols":[3]`)) {
		t.Fatalf("an errata without protocol 3 hears %s", out)
	}
	for req, want := range map[string]string{
		`{"op":"render"}`:                          "none of describe, build and extract",
		`{"protocol":1,"op":"build","entries":[]}`: "speaks 3",
		`{"protocol":3,"op":"extract","spec":{},"files":[],"values":{},"max_bytes":1}`: "set one of variable and target",
		`[`: "no JSON object",
	} {
		if _, err := Respond([]byte(req)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", req, err, want)
		}
	}
}

// A spec sets one of variable and target, recipe with target alone, a
// dialect of gnu or bsd, and includes as paths from the top; the build
// writes the dialect out and searches the Makefiles make prefers, for bsd
// the .depend beside them, and the includes. Planted breaks: checkName
// passing a blank; includePath passing a * before the last name; searches
// asking for no .depend.
func TestSpecs(t *testing.T) {
	for raw, want := range map[string]string{
		`{}`:                                          "set one of variable and target",
		`{"variable":"A","target":"b"}`:               "set one of variable and target",
		`{"variable":"A","recipe":"x"}`:               "recipe reads the recipe lines of a target",
		`{"variable":"A B"}`:                          "holds a blank",
		`{"variable":""}`:                             "give a name of 1 to 256 bytes",
		`{"target":"a:b"}`:                            "holds a blank, a control character or one of",
		`{"target":"t","recipe":"("}`:                 "no regular expression",
		`{"variable":"A","dialect":"nmake"}`:          "neither gnu nor bsd",
		`{"variable":"A","includes":["../x"]}`:        "is not names joined by /",
		`{"variable":"A","includes":["a/*/b.mk"]}`:    "holds a * before its last name",
		`{"variable":"A","includes":["a{b}.mk"]}`:     "which errata does not take",
		`{"variable":"A","includes":["a.mk","a.mk"]}`: "names \"a.mk\" twice",
		`{"variable":"A","Variable":"B"}`:             "",
	} {
		b := buildOne(t, raw)
		if b.Error == nil || !strings.Contains(*b.Error, want) {
			t.Errorf("%s: %v, want an error holding %q", raw, b.Error, want)
		}
	}
	b := buildOne(t, `{"target":"build","recipe":"go build","includes":["mk/a.mk","mk/*.mk"]}`)
	if b.Error != nil || string(b.Spec) != `{"target":"build","recipe":"go build","dialect":"gnu","includes":["mk/a.mk","mk/*.mk"]}` {
		t.Fatalf("build: %v %s", b.Error, b.Spec)
	}
	d := b.Description
	if err := d.CheckSearches(3); err != nil || !d.NotLiteral || len(d.Searches) != 2 ||
		strings.Join(d.Searches[0].Names, ",") != "GNUmakefile,makefile,Makefile" ||
		*d.Searches[1].Dir != "." || strings.Join(d.Searches[1].Names, ",") != "mk/a.mk" || strings.Join(d.Searches[1].Patterns, ",") != "mk/*.mk" {
		t.Fatalf("description: %+v, %v", d, err)
	}
	if bsdSpec := buildOne(t, `{"variable":"A","dialect":"bsd"}`); len(bsdSpec.Description.Searches) != 2 || strings.Join(bsdSpec.Description.Searches[0].Names, ",") != "makefile,Makefile" ||
		bsdSpec.Description.Searches[1].Dir != nil || strings.Join(bsdSpec.Description.Searches[1].Names, ",") != ".depend" {
		t.Fatalf("bsd: %+v", bsdSpec.Description)
	}
}

// Main writes the reply and exits 0, and on a request it cannot answer
// writes the reason to stderr and exits 2; so does a stream that fails.
func TestMainWritesTheReply(t *testing.T) {
	var out, errOut bytes.Buffer
	in := `{"op": "describe", "protocols": [3]}`
	if code := Main(strings.NewReader(in), &out, &errOut); code != 0 || !strings.Contains(out.String(), `"name":"make"`) || errOut.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Main(strings.NewReader(`{"op": "x"}`), &out, &errOut); code != 2 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "errata-ext-make: ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	errOut.Reset()
	if code := Main(failing{}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), errBroken.Error()) {
		t.Fatalf("read: exit %d, stderr %q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main(strings.NewReader(in), failing{}, &errOut); code != 2 || !strings.Contains(errOut.String(), errBroken.Error()) {
		t.Fatalf("write: exit %d, stderr %q", code, errOut.String())
	}
}

var errBroken = errors.New("the stream broke")

type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

// A name of exactly maxName bytes and includes of exactly maxIncludes
// entries are taken, one more is refused; an includes entry with one *
// covers a pattern as long as its text around the * and no shorter one
// whose ends overlap. Planted breaks (mutants of the round-10 run):
// checkName and checkIncludes refusing at the bound; covers refusing a
// pattern of the entry's fixed length, or subtracting the suffix's length.
func TestSpecBounds(t *testing.T) {
	ok := func(raw string) bool { return buildOne(t, raw).Error == nil }
	if !ok(`{"variable":"`+strings.Repeat("V", maxName)+`"}`) || ok(`{"variable":"`+strings.Repeat("V", maxName+1)+`"}`) {
		t.Errorf("a name of %d bytes must be taken and one of %d refused", maxName, maxName+1)
	}
	includes := func(n int) string {
		var es []string
		for i := range n {
			es = append(es, strconv.Quote("i"+strconv.Itoa(i)+".mk"))
		}
		return `{"variable":"V","includes":[` + strings.Join(es, ",") + `]}`
	}
	if !ok(includes(maxIncludes)) || ok(includes(maxIncludes+1)) {
		t.Errorf("includes of %d entries must be taken and %d refused", maxIncludes, maxIncludes+1)
	}
	for _, c := range []struct {
		e, p string
		want bool
	}{
		{"a*b", "ab", true},
		{"a*b", "a?b", true},
		{"a*a", "a", false},
		{"ab*ba", "aba", false},
	} {
		if got := covers(c.e, c.p); got != c.want {
			t.Errorf("covers(%q, %q) = %v, want %v", c.e, c.p, got, c.want)
		}
	}
}
