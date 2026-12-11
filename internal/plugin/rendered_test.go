package plugin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
)

// chartFiles are a chart the fake renders as the objects its files hold:
// two objects from c/a.yaml, the second marked not literal, and one from
// c/b.yaml.
var chartFiles = map[string]string{
	"c/a.yaml": "kind: A\nmetadata: {name: a}\nzz: {v: \"@one\"}\n---\nkind: A\nmetadata: {name: a2, annotations: {errata/not-literal: \"true\"}}\nzz: {v: \"@two\"}\n",
	"c/b.yaml": "kind: B\nmetadata: {name: b}\nzz: {v: \"@three\"}\n",
}

// renderEntry is an entry of the manifests kind that reads the chart c
// rendered by kube, with the fields of extra after it.
func renderEntry(extra string) string {
	return `{"files": ["c/**"], "render": {"provider": "kube", "dir": "c"}, "word": "@"` + extra + `}`
}

// An entry that names a render sends the plugin the objects the render
// returns, as YAML documents under the files they came from, and each
// value is at its file's line 0, not literal where its object is. The
// entry is described as rendered, and as one whose values may be not
// literal, and errata list prints its render. Planted breaks: sources
// sending the entry's own files; fromRender keeping the rendered line;
// fromRender leaving the render's mark out; describe leaving NotLiteral as
// the plugin wrote it; MarshalJSON leaving the render out; resolved
// sharing the render's settings with the entry.
func TestAnEntryReadsTheObjectsARenderReturns(t *testing.T) {
	root := newRepo(t, chartFiles, "manifests", "kube")
	vs, err := extractOne(t, root, "manifests", renderEntry(""))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range vs {
		got = append(got, v.Text+" "+v.At.String()+" "+map[bool]string{true: "computed", false: "literal"}[v.NotLiteral])
	}
	want := []string{`one"}} c/a.yaml literal`, `two"}} c/a.yaml computed`, `three"}} c/b.yaml literal`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("values:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	vs, err = extractOne(t, root, "manifests", renderEntry(`, "mode": "files"`))
	if err != nil || len(vs) != 2 || !strings.HasPrefix(vs[0].Text, "c/a.yaml=---\n{") || strings.Count(vs[0].Text, "---\n") != 2 || strings.Contains(vs[0].Text, "kind: A") {
		t.Fatalf("files sent: %+v, %v", vs, err)
	}
	set := openSet(t, root)
	s := entries(t, set, "manifests", renderEntry(""))[0]
	if d := s.describe(); d.Label != "fake, rendered" || !d.NotLiteral {
		t.Errorf("description = %+v", d)
	}
	listed, err := json.Marshal(s.resolved())
	if err != nil || !strings.Contains(string(listed), `"render":{"provider":"kube","dir":"c"}`) {
		t.Errorf("errata list prints %s, %v", listed, err)
	}
	s = entries(t, set, "manifests", `{"files": ["c/**"], "render": {"provider": "kube", "dir": "c", "settings": {"values": ["a"]}}, "word": "@"}`)[0]
	r := s.resolved()
	r.render.Settings["values"][0] = "b"
	if s.render.Settings["values"][0] != "a" {
		t.Error("resolved shares the render's settings with the entry")
	}
}

// A data value's nodes are at line 0 too. Planted break: atLine0 leaving
// the items below the top where the plugin put them.
func TestARenderedRecordIsAtLine0(t *testing.T) {
	root := newRepo(t, chartFiles, "manifests", "kube")
	vs, err := extractOne(t, root, "manifests", renderEntry(`, "mode": "record"`))
	if err != nil || len(vs) != 3 {
		t.Fatalf("values = %+v, %v", vs, err)
	}
	for _, v := range vs {
		if v.At.Line != 0 || v.Data == nil || v.Data.At.Line != 0 || v.Data.Items[0].At.Line != 0 {
			t.Errorf("%+v is not at line 0", v)
		}
	}
}

// fluxRender is a render in which a text that holds a Flux variable is not
// literal, as in a repository where Flux substitutes.
type fluxRender struct{}

func (fluxRender) Files() []provider.File { return nil }

func (fluxRender) NotLiteral(_ string, _ int, text string) bool {
	return strings.Contains(text, "${")
}

// A Flux variable in a scalar or a key of a map or a record value makes it
// not literal, though the value's text, which shows its first 256 bytes,
// does not hold it. Planted break: fromRender judging the text alone.
func TestAFluxVariableInsideAValueIsNotLiteral(t *testing.T) {
	scalar := func(s string) *check.Data { return &check.Data{Kind: check.DataScalar, Text: s} }
	inItem := &check.Data{Kind: check.DataMap, Keys: []string{"image"}, Items: []*check.Data{scalar("api:${tag}")}}
	inKey := &check.Data{Kind: check.DataMap, Keys: []string{"${k}"}, Items: []*check.Data{scalar("v")}}
	plain := &check.Data{Kind: check.DataList, Items: []*check.Data{scalar("api:1.0")}}
	vs := fromRender([]check.Value{
		{Text: strings.Repeat("x", 256), Data: inItem},
		{Text: "k", Data: inKey},
		{Text: "api:1.0", Data: plain},
	}, fluxRender{})
	if !vs[0].NotLiteral || !vs[1].NotLiteral || vs[2].NotLiteral {
		t.Errorf("not literal: in an item %v, in a key %v, in neither %v; want true, true, false", vs[0].NotLiteral, vs[1].NotLiteral, vs[2].NotLiteral)
	}
}

// A render that fails, a provider the lock does not pin, and a read of
// the render's files that fails make the rule unknown with their word; a
// render whose globs match no file sends the plugin nothing and returns no
// value. Planted breaks: sources dropping the render's error; Render
// taking no files as a render of nothing; Render dropping a read error.
func TestARenderThatFailsMakesTheRuleUnknown(t *testing.T) {
	root := newRepo(t, chartFiles, "manifests", "kube")
	_, err := extractOne(t, root, "manifests", `{"files": ["c/**"], "render": {"provider": "kube", "dir": "c", "settings": {"mode": "error"}}, "word": "@"}`)
	if err == nil || !strings.Contains(err.Error(), "manifests: kube could not render c") || !strings.Contains(err.Error(), "no cluster") {
		t.Errorf("a render that fails: %v", err)
	}
	_, err = extractOne(t, root, "manifests", `{"files": ["c/**"], "render": {"provider": "absent", "dir": "c"}, "word": "@"}`)
	if err == nil || !strings.Contains(err.Error(), "errata-ext-absent is not installed; install it with errata plugin install absent") {
		t.Errorf("a provider not pinned: %v", err)
	}
	_, err = extractOne(t, root, "manifests", `{"files": ["c/**"], "render": {"provider": "kube", "dir": "c"}, "word": "@", "max_bytes": 10}`)
	if err == nil || !strings.Contains(err.Error(), "manifests: read c/a.yaml: the file is 136 bytes, over the limit of 10 bytes") {
		t.Errorf("a read of the render's files that fails: %v", err)
	}
	vs, err := extractOne(t, root, "manifests", `{"files": ["none/**"], "render": {"provider": "kube", "dir": "none"}, "word": "@", "mode": "exit"}`)
	if err != nil || len(vs) != 0 {
		t.Errorf("globs that match nothing: %+v, %v", vs, err)
	}
}

// render is errata's key only for a plugin that declares rendered: under
// any other it is a key the kind does not take. An entry that names a
// render with file, with a key a render does not take, or whose
// description declares searches does not load. Planted breaks: set taking
// render whatever the description; decodeRender taking unknown keys;
// rendering not refusing searches; rendering not checking the source.
func TestARenderIsRefusedWhereItCannotBeRead(t *testing.T) {
	root := newRepo(t, chartFiles, "manifests", "kube", "fake")
	set := openSet(t, root)
	if _, err := set.Kind(context.Background(), "fake").Decode([]byte(`{"files": ["c/**"], "render": {"provider": "kube", "dir": "c"}, "word": "@"}`)); err == nil || !strings.Contains(err.Error(), "fake.render: the kind takes no such key") {
		t.Errorf("render under a plugin without rendered: %v", err)
	}
	k := set.Kind(context.Background(), "manifests")
	if _, err := k.Decode([]byte(`{"files": ["c/**"], "render": {"provider": "kube", "dir": "c", "chart": "x"}, "word": "@"}`)); err == nil || !strings.Contains(err.Error(), `unknown field "chart"`) {
		t.Errorf("a render with a key it does not take: %v", err)
	}
	for raw, want := range map[string]string{
		`{"file": "c/a.yaml", "render": {"provider": "kube", "dir": "c"}, "word": "@"}`:                                                        "manifests: write files, the globs of every file the render reads, such as [c/**]",
		`{"files": ["c/**"], "render": {"provider": "kube", "dir": "c"}, "word": "@", "mode": "search", "names": ["x"], "tags": {"dir": "c"}}`: "plugin errata-ext-manifests 0.1.0 searches the repository for its tool's files",
		`{"files": ["c/**"], "render": {"dir": "c"}, "word": "@"}`:                                                                             "manifests: provider names no plugin",
		`{"files": ["c/a.yaml"], "render": {"provider": "kube", "dir": "c"}, "word": "@"}`:                                                     "",
	} {
		s := entries(t, set, "manifests", raw)[0]
		_, err := k.Build(s)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", raw, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
}

// A set that config handed no check of a render refuses an entry that
// names one, saying it is errata's defect, rather than reading the
// entry's files as committed. Planted break: rendering not checking that
// the set has a check.
func TestARenderNeedsTheSetsCheck(t *testing.T) {
	root := newRepo(t, chartFiles, "manifests", "kube")
	set, err := Open(root, []string{"yaml"})
	if err != nil {
		t.Fatal(err)
	}
	s := entries(t, set, "manifests", renderEntry(""))[0]
	if _, err := set.Kind(context.Background(), "manifests").Build(s); err == nil || !strings.Contains(err.Error(), "errata was given no way to render here") {
		t.Errorf("a set with no check: %v", err)
	}
}
