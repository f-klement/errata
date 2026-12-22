package jsonnet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what the jsonnet
// command printed for it (testdata/oracle/oracle.sh asked it).
type oracleCase struct {
	Files   map[string]string `json:"files"`
	Jpath   []string          `json:"jpath"`
	Imports []string          `json:"imports"`
	Tla     map[string]string `json:"tla"`
	ExtVars map[string]string `json:"ext_vars"`
	Output  json.RawMessage   `json:"output"`
	Failed  bool              `json:"failed"`
}

// jsonNode is a Node over what the jsonnet command printed, decoded.
type jsonNode struct{ v any }

func (n jsonNode) Kind() (evaltree.Kind, error) {
	switch n.v.(type) {
	case map[string]any:
		return evaltree.Object, nil
	case []any:
		return evaltree.Array, nil
	case string:
		return evaltree.String, nil
	case bool:
		return evaltree.Boolean, nil
	case nil:
		return evaltree.Null, nil
	}
	return evaltree.Number, nil
}

func (n jsonNode) Fields() ([]string, error) {
	var out []string
	for k := range n.v.(map[string]any) {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (n jsonNode) Field(name string) (evaltree.Node, bool, error) {
	v, ok := n.v.(map[string]any)[name]
	return jsonNode{v}, ok, nil
}

func (n jsonNode) Len() (int, error)        { return len(n.v.([]any)), nil }
func (n jsonNode) Item(i int) evaltree.Node { return jsonNode{n.v.([]any)[i]} }
func (n jsonNode) Text() (string, error) {
	switch v := n.v.(type) {
	case string:
		return v, nil
	case nil:
		return "null", nil
	}
	return fmt.Sprint(n.v), nil
}

// oracleQueries are the paths the test asks about a case's output: every
// scalar's path, up to 12, a wildcard over each container, a filter on
// name over each list, and a path the output does not hold.
func oracleQueries(v any) []string {
	var leaves, more []string
	var walk func(segs []evaltree.Seg, v any)
	walk = func(segs []evaltree.Seg, v any) {
		switch v := v.(type) {
		case map[string]any:
			if len(segs) > 0 {
				more = append(more, evaltree.Text(segs)+"[*]")
			} else {
				more = append(more, "[*]")
			}
			for _, k := range slices.Sorted(func(yield func(string) bool) {
				for k := range v {
					if !yield(k) {
						return
					}
				}
			}) {
				walk(append(slices.Clone(segs), evaltree.Seg{Name: k}), v[k])
			}
		case []any:
			if len(segs) > 0 {
				more = append(more, evaltree.Text(segs)+"[*]", evaltree.Text(segs)+"[?@.name == 'api0'].v")
			}
			for i, x := range v {
				walk(append(slices.Clone(segs), evaltree.Seg{Index: i, IsIndex: true}), x)
			}
		default:
			if len(segs) > 0 && len(leaves) < 12 {
				leaves = append(leaves, evaltree.Text(segs))
			}
		}
	}
	walk(nil, v)
	return append(append(leaves, more...), "zz.missing")
}

// oracleWant is what the kind should reply for p over the command's
// output, as cells: each match's text, an error when one is no scalar,
// or no value.
func oracleWant(t *testing.T, out any, p string) []string {
	t.Helper()
	sel, err := evaltree.Parse(p)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := sel.Select(jsonNode{out}, wire.MaxValues)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		return []string{"no value"}
	}
	var texts []string
	for _, m := range ms {
		if k, _ := m.Node.Kind(); !k.Scalar() {
			return []string{"error"}
		}
		s, _ := m.Node.Text()
		texts = append(texts, s)
	}
	return texts
}

// oracleGot is the kind's reply for p in the same shape.
func oracleGot(t *testing.T, c oracleCase, fs []wire.File, p string) []string {
	t.Helper()
	o := opts{jpath: c.Jpath, imports: c.Imports}
	for k, v := range c.Tla {
		o.tla = append(o.tla, k, v)
	}
	for k, v := range c.ExtVars {
		o.extVars = append(o.extVars, k, v)
	}
	b := ext.Build(t, specOf(p, o))
	if b.Error != nil {
		t.Fatalf("%s: %s", p, *b.Error)
	}
	r := ext.ExtractBuilt(t, b, fs...)
	switch {
	case r.Error != nil:
		return []string{"error"}
	case r.NoValue != nil:
		return []string{"no value"}
	}
	var texts []string
	for _, v := range r.Values {
		texts = append(texts, *v.Text)
	}
	return texts
}

// Differential: for each of 600 generated cases (testdata/oracle) the
// kind reads every path drawn from what the jsonnet command printed as the
// command printed it. A refusal costs a value and never gives a wrong one,
// so the test allows two kinds, counted: an import errata did not look
// for, and an entry that is a function while the spec gives no tla, which
// errata refuses rather than take the defaults. It allows no other
// refusal and no value that differs from the command's. Where the command
// failed, the kind may read a value its lazy selection never needed the
// failing part for. Planted break: candidates trying the -J directories
// from the left, which read lib's library where vendor's shadows it.
func TestTheKindReadsWhatTheJsonnetCommandPrints(t *testing.T) {
	data, err := os.ReadFile(path.Join("testdata", "oracle.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var agree, unlooked, untold, failed, lazy int
	for i, c := range cases {
		fs := []wire.File{{Path: "env/main.jsonnet", Data: []byte(c.Files["env/main.jsonnet"])}}
		for _, name := range slices.Sorted(func(yield func(string) bool) {
			for k := range c.Files {
				if !yield(k) {
					return
				}
			}
		}) {
			if name != "env/main.jsonnet" {
				fs = append(fs, wire.File{Path: name, Data: []byte(c.Files[name])})
			}
		}
		if c.Failed {
			failed++
			if got := oracleGot(t, c, fs, "a"); !slices.Equal(got, []string{"error"}) {
				lazy++
			}
			continue
		}
		d := json.NewDecoder(bytes.NewReader(c.Output))
		d.UseNumber()
		var out any
		if err := d.Decode(&out); err != nil {
			t.Fatal(err)
		}
		for _, p := range oracleQueries(out) {
			want, got := oracleWant(t, out, p), oracleGot(t, c, fs, p)
			switch {
			case slices.Equal(got, want):
				agree++
			case slices.Equal(got, []string{"error"}) && c.Imports == nil && strings.Contains(c.Files["env/main.jsonnet"], "k.json"):
				unlooked++
			case slices.Equal(got, []string{"error"}) && c.Tla == nil && strings.Contains(c.Files["env/main.jsonnet"], "function("):
				untold++
			default:
				t.Errorf("case %d, path %s: got %q, jsonnet printed %q\n%s", i, p, got, want, c.Files["env/main.jsonnet"])
			}
		}
	}
	t.Logf("%d paths agree, %d unknown for an import errata did not look for, %d unknown for a top-level function without tla; of %d cases jsonnet failed, %d read a value lazily", agree, unlooked, untold, failed, lazy)
	if agree < 3000 {
		t.Errorf("only %d paths agree; the corpus shrank", agree)
	}
}
