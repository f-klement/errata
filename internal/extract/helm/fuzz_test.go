package helm

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	goyaml "go.yaml.in/yaml/v3"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Any values.yaml and two values files merged over it read without a
// crash, into values each at a line of the file it names, one of the
// chart's, for any path the spec loads with. The seeds hold nulls at each
// depth, a mapping over a scalar, several documents, an alias and a
// template's block. Planted break: a merged mapping's file taken from the
// earlier file while its line is the later one's.
func FuzzHelm(f *testing.F) {
	seeds := []struct{ chart, one, two, path string }{
		{"a: {b: 1, c: 2}\nd: 3\n", "a: {b: 10, x: null}\nd: null\n", "a: {c: null}\n", "a[*]"},
		{"e: 1\nn: null\nk: {m: null}\n", "e: {f: null}\n", "---\n---\nk: {p: 1}\n", "$[*][*]"},
		{"a: &x {b: 1}\nc: *x\n", "c: {b: 2}\n---\nq: 1\n", "a: null\n", "c.b"},
		{"a: 1\n", "a: \"{{ .x }}\"\n# {{ if .y }}\nb: 2\n# {{ end }}\n", "- 1\n", "$[*]"},
	}
	for _, s := range seeds {
		f.Add(s.chart, s.one, s.two, s.path, true)
	}
	f.Fuzz(func(t *testing.T, chart, one, two, path string, tmpl bool) {
		second := "c/two.yaml"
		if tmpl {
			second = "c/two.yaml.tmpl"
		}
		s := Spec{OneFile: core.OneFile{File: "c/Chart.yaml", MaxBytes: 1 << 16}, Values: []string{"c/one.yaml", second}, Path: path}
		b, err := build(s)
		if err != nil {
			return
		}
		x := b.(extractor)
		rd := x.reading()
		bodies := map[string]string{"c/Chart.yaml": chartYAML, "c/values.yaml": chart, "c/one.yaml": one, second: two}
		for i, src := range x.files {
			if rd.add(src, []byte(bodies[src.File]), i == 1) != nil {
				return
			}
		}
		got, err := rd.selected()
		if err != nil {
			return
		}
		for _, v := range got {
			body, ok := bodies[v.At.File]
			if !ok || v.At.Line < 1 || v.At.Line > max(1, core.LastLine([]byte(body))) {
				t.Fatalf("%q at %s:%d, outside the file", v.Text, v.At.File, v.At.Line)
			}
		}
	})
}

// leaf is a string a generated document holds, and the file it is in.
type leaf struct{ text, file string }

// tagged is doc with each string a leaf of file.
func tagged(doc any, file string) any {
	switch d := doc.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range d {
			out[k] = tagged(v, file)
		}
		return out
	case []any:
		out := make([]any, len(d))
		for i, v := range d {
			out[i] = tagged(v, file)
		}
		return out
	}
	return leaf{text: doc.(string), file: file}
}

// over is user over chart as the model of Helm's merge with no nulls: a
// mapping over a mapping merges key by key, and anything else of the
// user's wins.
func over(user, chart any) any {
	u, uok := user.(map[string]any)
	c, cok := chart.(map[string]any)
	if !uok || !cok {
		return user
	}
	out := maps.Clone(c)
	for k, v := range u {
		if cv, ok := out[k]; ok {
			v = over(v, cv)
		}
		out[k] = v
	}
	return out
}

// leavesOf lists the path of every leaf of doc, in the bracket form.
func leavesOf(doc any, path string, out map[string]leaf) {
	switch d := doc.(type) {
	case map[string]any:
		for k, v := range d {
			leavesOf(v, path+"['"+k+"']", out)
		}
	case []any:
		for i, v := range d {
			leavesOf(v, path+"["+strconv.Itoa(i)+"]", out)
		}
	case leaf:
		out[path] = d
	}
}

// Every scalar of the merged values comes back once, from the file the
// model of Helm's merge says sets it, at a line of that file that holds
// its text: for a values.yaml and two values files of strings, mappings
// and lists, each under one key so a file may write a mapping where
// another writes a list or a string. Planted break: the files merged in
// the reverse order.
func TestPropertyValuesSitAtTheirFileAndLine(t *testing.T) {
	root := t.TempDir()
	names := []string{"values.yaml", "one.yaml", "two.yaml"}
	rapid.Check(t, func(t *rapid.T) {
		var model any
		lines := map[string][]string{}
		for i, name := range names {
			doc := map[string]any{"v": extracttest.GenDoc(t, 3, name)}
			data, err := goyaml.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, root, "c/"+name, data)
			lines["c/"+name] = strings.Split(string(lineend.Fold(data)), "\n")
			if i == 0 {
				model = tagged(doc, "c/"+name)
			} else {
				model = over(tagged(doc, "c/"+name), model)
			}
		}
		writeFile(t, root, "c/Chart.yaml", []byte(chartYAML))
		want := map[string]leaf{}
		leavesOf(model, "$", want)
		for _, p := range slices.Sorted(maps.Keys(want)) {
			got := extracttest.MustExtract(t, build, Spec{OneFile: core.OneFile{File: "c/Chart.yaml"}, Values: []string{"c/one.yaml", "c/two.yaml"}, Path: p}, root)
			checkLeaf(t, p, got, want[p], lines[want[p].file])
		}
	})
}

// checkLeaf fails unless got is the one value w, at a line of its file,
// whose lines are lines, that holds its text.
func checkLeaf(t *rapid.T, path string, got []check.Value, w leaf, lines []string) {
	if len(got) != 1 || got[0].Text != w.text || got[0].At.File != w.file {
		t.Fatalf("%s: got %v, want %q in %s", path, got, w.text, w.file)
	}
	if l := got[0].At.Line; l < 1 || l > len(lines) || !strings.Contains(lines[l-1], w.text) {
		t.Fatalf("%s: %q at %s:%d, a line that does not hold it", path, w.text, w.file, l)
	}
}

// writeFile writes data at name under root, making its directory.
func writeFile(t *rapid.T, root, name string, data []byte) {
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
