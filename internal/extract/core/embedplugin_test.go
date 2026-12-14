package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	ejson "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// pluginReader stands for a plugin a step sends its strings to: it keeps
// each request's files, and replies with reply, or by default with one
// value for each file, its text, at line 1 of it.
type pluginReader struct {
	calls    int
	files    []core.StringFile
	maxBytes int64
	ctx      context.Context
	desc     check.Description
	reply    func([]core.StringFile) ([]check.Value, error)
}

func (p *pluginReader) Describe() check.Description { return p.desc }

func (p *pluginReader) ReadStrings(ctx context.Context, files []core.StringFile, maxBytes int64) ([]check.Value, error) {
	p.calls++
	p.files, p.maxBytes, p.ctx = files, maxBytes, ctx
	if p.reply != nil {
		return p.reply(files)
	}
	out := []check.Value{}
	for _, f := range files {
		out = append(out, check.Value{Text: string(f.Data), At: check.Location{File: f.Path, Line: 1}})
	}
	return out, nil
}

// pluginSpec is a yaml entry of f.yaml whose path is path and whose last
// step is r's, after the steps before.
func pluginSpec(path string, r core.StringReader, before ...core.Embedded) yaml.Spec {
	return yaml.Spec{File: "f.yaml", Path: path, Embedded: append(before, core.PluginStep("fake", "p", nil, r))}
}

// paths are the paths of files, joined by spaces.
func paths(files []core.StringFile) string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return strings.Join(out, " ")
}

// Each string reaches the plugin as a file under the outer file's path and
// the string's key, each name of the key a segment, the outer file's path
// cleaned, each item by its index, and a key with a byte a path cannot
// hold, or a name a path drops, escaped; the key's last name keeps its
// extension. Planted breaks: keySegment leaving / as it is; keyNames not
// cleaning the outer file; joinKey dropping the /; walk stepping back from
// an item, not on.
func TestAPluginStepSendsEachStringUnderItsKey(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "data:\n" +
		"  config.hcl: a\n" +
		"  'c/d': b\n" +
		"  '': c\n" +
		"  '.': d\n" +
		"  '..': e\n" +
		"  '%#\\': f\n" +
		"  \"\\u202e\\t\": g\n" +
		"list: [h, i]\n"})
	r := &pluginReader{}
	s := pluginSpec("data[*]", r)
	s.File = "./f.yaml"
	vs := mustRun(t, extract.Of(yaml.Kind, s), root)
	want := "f.yaml/data/config.hcl f.yaml/data/c%2Fd f.yaml/data/'' f.yaml/data/%2E f.yaml/data/%2E%2E f.yaml/data/%25%23%5C f.yaml/data/%E2%80%AE%09"
	if got := paths(r.files); got != want {
		t.Fatalf("paths %s\nwant  %s", got, want)
	}
	if got := extracttest.Texts(vs); got != "a@2 b@3 c@4 d@5 e@6 f@7 g@8" {
		t.Fatalf("values %s", got)
	}
	mustRun(t, extract.Of(yaml.Kind, pluginSpec("list[*]", r)), root)
	if got := paths(r.files); got != "f.yaml/list/[0] f.yaml/list/[1]" {
		t.Fatalf("an item: %s", got)
	}
}

// A string selected twice, through an alias, is sent once, and its values
// come back for each selection; one key in two documents of the file is
// sent twice, the second with #2 after the key, so no two strings share a
// path. Planted breaks: send adding a file for each selection; path not
// adding #2.
func TestAPluginStepSendsEachStringOnce(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"alias.yaml": "a: &x one\nb: *x\n",
		"f.yaml":     "kind: A\nconfig: x\n---\nkind: A\nconfig: y\n",
	})
	r := &pluginReader{}
	vs := mustRun(t, extract.Of(yaml.Kind, yaml.Spec{File: "alias.yaml", Path: "[*]", Embedded: []core.Embedded{core.PluginStep("fake", "", nil, r)}}), root)
	if paths(r.files) != "alias.yaml/a" || extracttest.Texts(vs) != "one@1 one@1" {
		t.Fatalf("an alias: %s, %s", paths(r.files), extracttest.Texts(vs))
	}
	s := pluginSpec("config", r)
	s.Kind = "A"
	vs = mustRun(t, extract.Of(yaml.Kind, s), root)
	if paths(r.files) != "f.yaml/config f.yaml/config#2" || extracttest.Texts(vs) != "x@2 y@5" {
		t.Fatalf("two documents: %s, %s", paths(r.files), extracttest.Texts(vs))
	}
}

// Every value the plugin returns, and every node of its data, is at the
// outer file and the line its string starts on: the line of a block
// scalar's key and |, of a quoted string's opening quote, whatever line of
// the string the plugin names, and through a step before it, the line of
// the outer string. Planted breaks: placed keeping the plugin's line;
// dataAt leaving the nodes below the top where the plugin put them.
func TestAPluginStepsValuesAreAtTheStringsLine(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "x: 1\n" +
		"block: |\n" +
		"  a\n" +
		"  b\n" +
		"quoted: \"a\n" +
		"  b\"\n" +
		"outer: |\n" +
		"  inner: 'c'\n"})
	data := &check.Data{Kind: check.DataMap, Keys: []string{"k"}, At: check.Location{Line: 2}, Items: []*check.Data{{Kind: check.DataScalar, Text: "v", At: check.Location{Line: 3}}}}
	r := &pluginReader{reply: func(files []core.StringFile) ([]check.Value, error) {
		d := *data
		d.At.File, d.Items[0].At.File = files[0].Path, files[0].Path
		return []check.Value{{Text: "v", At: check.Location{File: files[0].Path, Line: 2}, Data: &d}}, nil
	}}
	for path, want := range map[string]int{"block": 2, "quoted": 5} {
		vs := mustRun(t, extract.Of(yaml.Kind, pluginSpec(path, r)), root)
		at := check.Location{File: "f.yaml", Line: want}
		if len(vs) != 1 || vs[0].At != at || vs[0].Data.At != at || vs[0].Data.Items[0].At != at {
			t.Errorf("%s: got %+v", path, vs)
		}
	}
	vs := mustRun(t, extract.Of(yaml.Kind, pluginSpec("outer", r, core.Embedded{Format: "yaml", Path: "inner"})), root)
	if len(vs) != 1 || vs[0].At != (check.Location{File: "f.yaml", Line: 8}) || paths(r.files) != "f.yaml/outer/inner" {
		t.Fatalf("through a yaml step: %+v, sent %s", vs, paths(r.files))
	}
}

// A value the plugin marks not literal stays so, and every value of a
// string the file only computes, as one under a tag errata does not know,
// is not literal whatever the plugin says. Planted break: placed dropping
// the string node's mark.
func TestAPluginStepKeepsWhatIsNotLiteral(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "sub: !Sub a\nplain: b\n"})
	r := &pluginReader{}
	if got := literalTexts(mustRun(t, extract.Of(yaml.Kind, pluginSpec("[*]", r)), root)); got != "a@1 not literal b@2" {
		t.Fatalf("got %s", got)
	}
	r.reply = func(files []core.StringFile) ([]check.Value, error) {
		return []check.Value{{Text: "c", At: check.Location{File: files[0].Path, Line: 1}, NotLiteral: true}}, nil
	}
	if got := literalTexts(mustRun(t, extract.Of(yaml.Kind, pluginSpec("plain", r)), root)); got != "c@2 not literal" {
		t.Fatalf("the plugin's mark: %s", got)
	}
}

// A step whose path selects nothing starts no plugin and finds no value,
// which allow_empty decides; a value that is no string is refused, naming
// the plugin's format; strings past max_bytes are refused before the
// plugin starts, strings of exactly max_bytes are sent, and the request
// carries the outer entry's max_bytes. Planted breaks: fromPlugin calling
// the plugin with no string; send not counting the bytes; send refusing
// max_bytes itself; isText skipped.
func TestAPluginStepRefusesWhatItCannotSend(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "n: 5\no: |\n  s: " + strings.Repeat("s", 300) + "\n"})
	r := &pluginReader{}
	if vs := mustRun(t, extract.Of(yaml.Kind, pluginSpec("missing", r)), root); len(vs) != 0 || vs == nil || r.calls != 0 {
		t.Fatalf("nothing selected: %+v, %d calls", vs, r.calls)
	}
	_, err := run(t, extract.Of(yaml.Kind, pluginSpec("n", r)), root)
	extracttest.WantError(t, err, `f.yaml: path "n" then fake path "p": the value at line 1 is a number, not a string that holds a fake document`)
	// The yaml step parses o's 304 bytes, and the plugin's string, 300
	// more, passes 500 with them.
	s := pluginSpec("o", r, core.Embedded{Format: "yaml", Path: "s"})
	s.MaxBytes = 500
	_, err = run(t, extract.Of(yaml.Kind, s), root)
	extracttest.WantError(t, err, "the strings sent to the plugin and the documents in strings hold more than 500 bytes in all")
	s.MaxBytes = 700
	mustRun(t, extract.Of(yaml.Kind, s), root)
	if r.calls != 1 || r.maxBytes != 700 {
		t.Fatalf("%d calls, max_bytes %d", r.calls, r.maxBytes)
	}
	// 304 and 300 bytes reach max_bytes exactly, which they may.
	s.MaxBytes = 604
	mustRun(t, extract.Of(yaml.Kind, s), root)
	s.MaxBytes = 603
	_, err = run(t, extract.Of(yaml.Kind, s), root)
	extracttest.WantError(t, err, "hold more than 603 bytes in all")
}

// The plugin's error names the outer file and every path of the reading,
// and a no_value stays check.NoValue for allow_empty; a value in a file
// it was not sent, and more values than an extractor may return, are
// refused, and exactly as many may be returned. Planted breaks: fromPlugin
// dropping the plugin's error; placed taking a value of an unknown file;
// placed not counting the values; placed refusing MaxValues itself.
func TestAPluginStepsFailuresAreErrors(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "a: x\nb: y\n"})
	spec := func(r core.StringReader) extract.Spec {
		return extract.Of(yaml.Kind, yaml.Spec{File: "f.yaml", Path: "[*]", Embedded: []core.Embedded{core.PluginStep("fake", "p", nil, r)}})
	}
	for _, c := range []struct {
		reply func([]core.StringFile) ([]check.Value, error)
		want  string
	}{
		{func([]core.StringFile) ([]check.Value, error) { return nil, errors.New("boom") }, `f.yaml: path "[*]" then fake path "p": boom`},
		{func([]core.StringFile) ([]check.Value, error) {
			return []check.Value{{Text: "v", At: check.Location{File: "f.yaml/c"}}}, nil
		}, `the plugin returned a value in "f.yaml/c", which is none of the strings sent`},
	} {
		_, err := run(t, spec(&pluginReader{reply: c.reply}), root)
		extracttest.WantError(t, err, c.want)
	}
	many := func(each int) *pluginReader {
		return &pluginReader{reply: func(files []core.StringFile) ([]check.Value, error) {
			out := make([]check.Value, 0, len(files)*each)
			for _, f := range files {
				for range each {
					out = append(out, check.Value{Text: "v", At: check.Location{File: f.Path}})
				}
			}
			return out, nil
		}}
	}
	if _, err := run(t, spec(many(core.MaxValues/2+1)), root); err == nil || err.Error() != core.TooManyValues("f.yaml").Error() {
		t.Errorf("too many values: %v", err)
	}
	if vs, err := run(t, spec(many(core.MaxValues/2)), root); err != nil || len(vs) != core.MaxValues {
		t.Errorf("exactly MaxValues: %d values, %v", len(vs), err)
	}
	r := &pluginReader{reply: func([]core.StringFile) ([]check.Value, error) { return nil, &check.NoValue{Reason: "none"} }}
	_, err := run(t, extract.Of(yaml.Kind, pluginSpec("a", r)), root)
	if none := (*check.NoValue)(nil); !errors.As(err, &none) {
		t.Fatalf("no_value: %v", err)
	}
}

// A string the file only computes, as one under a tag errata does not know,
// in which the plugin finds no value, or of which it says no_value, is
// refused, as a built in step refuses a path that selects nothing in a
// node the file only computes: the plugin read what the file wrote, so
// that it holds no value is not the file's, and allow_empty would read it
// as the file's. A string the file writes may hold no value. Planted
// breaks: placed without its refusal; fromPlugin passing a no_value on.
func TestAPluginStepRefusesNoValueInAComputedString(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "plain: |\n  ui = true\ncomputed: !Custom |\n  ui = true\n"})
	none := &pluginReader{reply: func([]core.StringFile) ([]check.Value, error) { return []check.Value{}, nil }}
	noValue := &pluginReader{reply: func([]core.StringFile) ([]check.Value, error) { return nil, &check.NoValue{Reason: "none"} }}
	for _, r := range []*pluginReader{none, noValue} {
		_, err := run(t, extract.Of(yaml.Kind, pluginSpec("computed", r)), root)
		extracttest.WantError(t, err, `f.yaml: path "computed" then fake path "p": the plugin finds no value in the string at line 3, a string the file only computes`)
		_, err = run(t, extract.Of(yaml.Kind, pluginSpec("[*]", r)), root)
		extracttest.WantError(t, err, "a string the file only computes")
	}
	if vs, err := run(t, extract.Of(yaml.Kind, pluginSpec("plain", none)), root); err != nil || len(vs) != 0 {
		t.Fatalf("a string the file writes: %+v, %v", vs, err)
	}
	if _, err := run(t, extract.Of(yaml.Kind, pluginSpec("plain", noValue)), root); !errors.As(err, new(*check.NoValue)) {
		t.Fatalf("no_value in a string the file writes: %v", err)
	}
}

// A plugin's format only in the last step, and with no as, which shapes
// what the last step selects; a step of a plugin's format otherwise loads,
// on a json entry too. Planted breaks: checkPluginStep's two refusals.
func TestAPluginStepIsTheLastAndTakesNoAs(t *testing.T) {
	r := &pluginReader{}
	middle := extract.Of(yaml.Kind, yaml.Spec{File: "f", Path: "a", Embedded: []core.Embedded{core.PluginStep("fake", "", nil, r), {Format: "yaml", Path: "b"}}})
	_, err := extract.Build(middle)
	extracttest.WantError(t, err, "yaml: embedded[0]: format fake is a plugin's kind, which only the last step may name")
	as := pluginSpec("a", r)
	as.As = "map"
	_, err = extract.Build(extract.Of(yaml.Kind, as))
	extracttest.WantError(t, err, "yaml: embedded[0]: format fake is a plugin's kind, whose values the plugin shapes as its description says, so as: map does not apply")
	if _, err := extract.Build(extract.Of(ejson.Kind, ejson.Spec{File: "f", Path: "a", Embedded: []core.Embedded{{Format: "yaml", Path: "b"}, core.PluginStep("fake", "", nil, r)}})); err != nil {
		t.Fatal(err)
	}
}

// An entry whose last step is a plugin's is described by the plugin: its
// label after the entry's kind, its shape and fields, and values that may
// be not literal, on a json entry, whose own are literal, too. Planted
// break: DescribeSteps returning d as it is.
func TestAPluginStepDescribesThePluginsValues(t *testing.T) {
	r := &pluginReader{desc: check.Description{Label: "fake", Shape: check.ShapeRecord, Fields: []string{"word"}}}
	d := extract.Of(ejson.Kind, ejson.Spec{File: "f", Path: "a", Embedded: []core.Embedded{core.PluginStep("fake", "", nil, r)}}).Describe()
	if d.Label != "json, then fake" || !d.NotLiteral || d.Shape != check.ShapeRecord || fmt.Sprint(d.Fields) != "[word]" {
		t.Fatalf("got %+v", d)
	}
	if d := extract.Of(ejson.Kind, ejson.Spec{File: "f", Path: "a"}).Describe(); d.Label != "json" || d.NotLiteral {
		t.Fatalf("no step: %+v", d)
	}
}

// A step of a plugin's format is listed as the config wrote it: format,
// then every key of the plugin's entry. Planted break: MarshalJSON
// writing format and path alone.
func TestAPluginStepIsListedAsWritten(t *testing.T) {
	e := core.PluginStep("fake", "p", map[string]json.RawMessage{"path": json.RawMessage(`"p"`), "word": json.RawMessage(`"w"`)}, &pluginReader{})
	raw, err := json.Marshal(e)
	if err != nil || string(raw) != `{"format":"fake","path":"p","word":"w"}` {
		t.Fatalf("got %s, %v", raw, err)
	}
	raw, _ = json.Marshal(core.Embedded{Format: "yaml", Path: "a"})
	if string(raw) != `{"format":"yaml","path":"a"}` {
		t.Fatalf("a yaml step: %s", raw)
	}
}

// ctxKey keys the value TestAPluginStepRunsUnderTheReadsContext puts in
// the context of a read.
type ctxKey struct{}

// The plugin runs under the context of the read, of one file and of each
// file of a set, so a run that stops stops it. Planted breaks: ExtractOne
// and FileSet leaving the Spent's context unset.
func TestAPluginStepRunsUnderTheReadsContext(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "a: x\n"})
	ctx := context.WithValue(context.Background(), ctxKey{}, "read")
	for _, s := range []yaml.Spec{pluginSpec("a", nil), {Files: []string{"f.yaml"}, Path: "a"}} {
		r := &pluginReader{}
		s.Embedded = []core.Embedded{core.PluginStep("fake", "", nil, r)}
		x, err := extract.Build(extract.Of(yaml.Kind, s))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.Extract(ctx, root); err != nil {
			t.Fatal(err)
		}
		if r.ctx == nil || r.ctx.Value(ctxKey{}) != "read" {
			t.Errorf("%+v: the plugin ran under another context", s.Where)
		}
	}
}
