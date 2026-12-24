package cue

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// oracleCase is a case testdata/oracle/gen.go wrote, with what the cue
// command printed for it (testdata/oracle/oracle.sh asked it): the whole
// export, or where that failed, the own export of each path Fields names.
type oracleCase struct {
	Files   map[string]string          `json:"files"`
	Entry   string                     `json:"entry"`
	Tags    []string                   `json:"tags"`
	Imports []string                   `json:"imports"`
	Fields  []string                   `json:"fields"`
	Output  json.RawMessage            `json:"output"`
	Failed  bool                       `json:"failed"`
	Each    map[string]json.RawMessage `json:"each"`
}

// object is a JSON object with its fields in the order the command
// printed them.
type object struct {
	keys []string
	vals map[string]any
}

// decodeOrdered decodes JSON keeping each object's order, and each number
// as the text the command printed.
func decodeOrdered(t *testing.T, data []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func() any
	value = func() any {
		tok, err := d.Token()
		if err != nil {
			t.Fatal(err)
		}
		switch tok {
		case json.Delim('{'):
			o := object{vals: map[string]any{}}
			for d.More() {
				k, _ := d.Token()
				o.keys = append(o.keys, k.(string))
				o.vals[k.(string)] = value()
			}
			_, _ = d.Token()
			return o
		case json.Delim('['):
			var l []any
			for d.More() {
				l = append(l, value())
			}
			_, _ = d.Token()
			return l
		}
		return tok
	}
	return value()
}

// jsonNode is a Node over what the cue command printed, decoded.
type jsonNode struct{ v any }

func (n jsonNode) Kind() (evaltree.Kind, error) {
	switch n.v.(type) {
	case object:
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

func (n jsonNode) Fields() ([]string, error) { return n.v.(object).keys, nil }

func (n jsonNode) Field(name string) (evaltree.Node, bool, error) {
	v, ok := n.v.(object).vals[name]
	return jsonNode{v}, ok, nil
}

func (n jsonNode) Len() (int, error)        { return len(n.v.([]any)), nil }
func (n jsonNode) Item(i int) evaltree.Node { return jsonNode{n.v.([]any)[i]} }
func (n jsonNode) Text() (string, error) {
	switch v := n.v.(type) {
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool:
		return map[bool]string{true: "true", false: "false"}[v], nil
	}
	return "null", nil
}

// suffix is the text of segs with a step text after it.
func suffix(segs []evaltree.Seg, step string) string {
	if len(segs) == 0 {
		return step
	}
	return evaltree.Text(segs) + step
}

// oracleQueries are the paths the test asks about an output printed for
// the path at: every scalar's path, up to 12, a wildcard over each
// container, a filter on name over each list, and, at the top, a path the
// output does not hold. Each is a pair of texts, from the top and from the
// output.
func oracleQueries(at []evaltree.Seg, v any) [][2]string {
	var leaves, more [][2]string
	add := func(to *[][2]string, rel []evaltree.Seg, step string) {
		whole := slices.Concat(at, rel)
		*to = append(*to, [2]string{suffix(whole, step), suffix(rel, step)})
	}
	var walk func(segs []evaltree.Seg, v any)
	walk = func(segs []evaltree.Seg, v any) {
		switch v := v.(type) {
		case object:
			add(&more, segs, "[*]")
			for _, k := range v.keys {
				walk(append(slices.Clone(segs), evaltree.Seg{Name: k}), v.vals[k])
			}
		case []any:
			if len(at)+len(segs) > 0 {
				add(&more, segs, "[*]")
				add(&more, segs, "[?@.name == 'api0'].v")
			}
			for i, x := range v {
				walk(append(slices.Clone(segs), evaltree.Seg{Index: i, IsIndex: true}), x)
			}
		default:
			if len(at)+len(segs) > 0 && len(leaves) < 12 {
				add(&leaves, segs, "")
			}
		}
	}
	walk(nil, v)
	out := slices.Concat(leaves, more)
	if len(at) == 0 {
		out = append(out, [2]string{"zz.missing", "zz.missing"})
	}
	return out
}

// segsOf is the segments of p, a path gen.go names: names and indices.
func segsOf(t *testing.T, p string) []evaltree.Seg {
	t.Helper()
	var out []evaltree.Seg
	for _, part := range strings.Split(strings.ReplaceAll(p, "[", ".["), ".") {
		switch {
		case part == "":
		case strings.HasPrefix(part, "["):
			i, err := strconv.Atoi(strings.Trim(part, "[]"))
			if err != nil {
				t.Fatalf("path %s: %v", p, err)
			}
			out = append(out, evaltree.Seg{Index: i, IsIndex: true})
		default:
			out = append(out, evaltree.Seg{Name: part})
		}
	}
	return out
}

// oracleWant is what the kind should reply for p over the command's
// output, as cells: each match's text, an error when one is no scalar, or
// no value. An empty p is the output itself.
func oracleWant(t *testing.T, out any, p string) []string {
	t.Helper()
	if p == "" {
		n := jsonNode{out}
		if k, _ := n.Kind(); !k.Scalar() {
			return []string{"error"}
		}
		s, _ := n.Text()
		return []string{s}
	}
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
	b := ext.Build(t, specOf(p, opts{tags: c.Tags, imports: c.Imports}))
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

// filesOf is a case's files, the entry first.
func filesOf(c oracleCase) []wire.File {
	fs := []wire.File{{Path: c.Entry, Data: []byte(c.Files[c.Entry])}}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range c.Files {
			if !yield(k) {
				return
			}
		}
	}) {
		if name != c.Entry {
			fs = append(fs, wire.File{Path: name, Data: []byte(c.Files[name])})
		}
	}
	return fs
}

// usesLib reports whether a file of c imports the module's lib package.
func usesLib(c oracleCase) bool {
	for _, text := range c.Files {
		if strings.Contains(text, `"ex.com/m/lib"`) {
			return true
		}
	}
	return false
}

// tagged reports whether a file of c uses @if or @tag.
func tagged(c oracleCase) bool {
	for _, text := range c.Files {
		if strings.Contains(text, "@tag(") || strings.Contains(text, "@if(") {
			return true
		}
	}
	return false
}

// Differential: for each of 600 generated cases (testdata/oracle) the
// kind reads every path drawn from what the cue command printed as the
// command printed it, in its order. A refusal costs a value and never
// gives a wrong one, so the test allows two kinds, counted: an import of
// a directory imports does not name, and a package that reads a tag when
// the spec gives no tags. It allows no other refusal and no value that
// differs from the command's. Where the whole export failed, each path the
// case names, a top-level field or a path into a value CUE cannot finish,
// is read as its own `cue export -e` printed it; where that failed, the
// kind reads no value at the path, and none through a wildcard over it or
// over the top. Planted breaks: Fields sorting the names, which read a
// wildcard in another order than the command prints, and Kind taking a
// struct CUE cannot finish for an object.
func TestTheKindReadsWhatTheCueCommandPrints(t *testing.T) {
	data, err := os.ReadFile(path.Join("testdata", "oracle.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	var agree, unlooked, untagged, failed, unknown int
	for i, c := range cases {
		fs := filesOf(c)
		check := func(at []evaltree.Seg, out any) {
			for _, q := range oracleQueries(at, out) {
				want, got := oracleWant(t, out, q[1]), oracleGot(t, c, fs, q[0])
				switch {
				case slices.Equal(got, want):
					agree++
				case slices.Equal(got, []string{"error"}) && !slices.Contains(c.Imports, "m/lib") && usesLib(c):
					unlooked++
				case slices.Equal(got, []string{"error"}) && c.Tags == nil && tagged(c):
					untagged++
				default:
					t.Errorf("case %d, path %s: got %q, cue printed %q\n%v", i, q[0], got, want, c.Files)
				}
			}
		}
		if !c.Failed {
			check(nil, decodeOrdered(t, c.Output))
			continue
		}
		failed++
		for _, p := range append([]string{"[*]"}, c.Fields...) {
			out, ok := c.Each[p]
			if ok {
				check(segsOf(t, p), decodeOrdered(t, out))
				continue
			}
			qs := []string{p}
			if p != "[*]" {
				qs = append(qs, p+"[*]")
			}
			for _, q := range qs {
				if got := oracleGot(t, c, fs, q); !slices.Equal(got, []string{"error"}) {
					t.Errorf("case %d, path %s: got %q, where cue export -e %s failed\n%v", i, q, got, p, c.Files)
				}
				unknown++
			}
		}
	}
	t.Logf("%d paths agree, %d unknown for an import errata did not look for, %d unknown for tags not given; of %d cases whose export failed, %d paths unknown where their own export failed", agree, unlooked, untagged, failed, unknown)
	if agree < 3000 {
		t.Errorf("only %d paths agree; the corpus shrank", agree)
	}
}
