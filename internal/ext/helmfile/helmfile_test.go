package helmfile

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, MaxBytes: 1 << 20}

// tb is what the helpers need of a test, which a rapid.T has too.
type tb interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// cells is a reply written out: each value as file:line=text, with
// " (not literal)" when it applies, or the error or the reason for no
// value.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		out = append(out, c)
	}
	return out
}

// read is the cells of spec over files.
func read(t tb, spec string, files ...wire.File) string {
	t.Helper()
	return strings.Join(cells(ext.Extract(t, spec, files...)), "\n")
}

// expectCells fails the test unless spec over files reads want, or, for a
// want that starts with "error: " or "no value: ", a reply that starts so
// and holds the rest.
func expectCells(t *testing.T, spec, want string, files ...wire.File) {
	t.Helper()
	got := read(t, spec, files...)
	for _, prefix := range []string{"error: ", "no value: "} {
		if rest, ok := strings.CutPrefix(want, prefix); ok {
			if !strings.HasPrefix(got, prefix) || !strings.Contains(got, rest) {
				t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
			}
			return
		}
	}
	if got != want {
		t.Errorf("%s\ngot  %q\nwant %q", spec, got, want)
	}
}

// file is a state file of the tests.
func file(path, text string) wire.File { return accepttest.File(path, text) }

// describe offers protocol 1 and the plugin chooses it, naming its fields.
// Planted break: a field left out of fields.
func TestDescribeChoosesProtocol1(t *testing.T) {
	var reply wire.DescribeReply
	if err := json.Unmarshal(ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}}), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Protocol != 1 || reply.Name != Name || reply.Where != wire.WhereFiles {
		t.Fatalf("describe: %+v", reply)
	}
	var names []string
	for _, f := range reply.Fields {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "release repository environment field context" {
		t.Fatalf("fields %q", got)
	}
}
