package jsdeps

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// shown are the values of an extract reply, each as file:line=text, with
// ~ when not literal, [key] and {condition} when set, or the reply's
// error as error:.
func shown(r wire.ExtractReply) []string {
	if r.Error != nil {
		return []string{"error: " + *r.Error}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s += " ~"
		}
		if v.Key != nil {
			s += " [" + *v.Key + "]"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return out
}

// read is what an entry of the package name reads in files.
func read(t *testing.T, name string, files ...wire.File) []string {
	t.Helper()
	return shown(ext.Extract(t, `{"name": `+strconv.Quote(name)+`}`, files...))
}

// same fails t unless got is want.
func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// describe chooses protocol 1, names the plugin js-deps at its version and
// takes files, with name its one field, required. Planted break: Where set
// to file, which the ticket's entry of five files could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	d := ext.Describe(t)
	if d.Protocol != 1 || d.Name != "js-deps" || d.Version != Version || d.Where != wire.WhereFiles ||
		len(d.Fields) != 1 || d.Fields[0].Name != "name" || !d.Fields[0].Required {
		t.Fatalf("got %s", accepttest.JSON(d))
	}
}

// A build refuses a spec with no name, one no package holds, and a member
// the kind does not declare; it writes a name out as given and describes
// flat values, some not literal. Planted break: the blank check dropped.
func TestBuildRefusesWhatNamesNoPackage(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                      "name is required",
		`{"name": ""}`:            "name is required",
		`{"name": "a b"}`:         "holds a blank",
		`{"name": "a\u001bb"}`:    "holds a blank",
		`{"name": "zod", "x": 1}`: "x",
		`{"name": "` + strings.Repeat("a", maxName+1) + `"}`: "over the limit",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: refusal %q, want %q", spec, got, want)
		}
	}
	b := ext.Build(t, `{"name": "@std/assert"}`)
	if b.Error != nil || string(b.Spec) != `{"name":"@std/assert"}` || !b.Description.NotLiteral || b.Description.Shape != wire.ShapeFlat {
		t.Fatalf("got %s", accepttest.JSON(b))
	}
}

// A file the kind does not read refuses the entry, naming what it reads.
func TestAFileOfAnotherNameIsRefused(t *testing.T) {
	same(t, read(t, "zod", accepttest.File("app/yarn.lock", "")),
		"error: app/yarn.lock: js-deps reads package.json, pnpm-workspace.yaml, bun.lock, deno.json, deno.jsonc and deno.lock, and not this file")
}
