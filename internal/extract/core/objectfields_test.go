package core_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// CheckObjectFields loads fields, object_fields or both under as: record,
// sorted by name together, and refuses each shape of the two keys with
// words that name the key at fault. Planted breaks: each refusal's test
// inverted, which loaded the shape it refuses or refused the shape before
// it; the nil test of fields inverted, which read a record of
// object_fields alone with CheckFields and refused it; the error tests
// of CheckFields and checkedFields inverted, which loaded nothing.
func TestCheckObjectFields(t *testing.T) {
	for _, c := range []struct {
		as           string
		fields, objs map[string]string
		want         string
	}{
		{"record", map[string]string{"b": "x"}, nil, "b"},
		{"record", nil, map[string]string{"a": "metadata.name"}, "a*"},
		{"record", map[string]string{"c": "name", "a": "image"}, map[string]string{"b": "metadata.name"}, "a b* c"},
		{"", nil, nil, ""},
	} {
		got, err := core.CheckObjectFields("k", c.as, c.fields, c.objs)
		if err != nil {
			t.Errorf("as %q, fields %v, object_fields %v: %v", c.as, c.fields, c.objs, err)
			continue
		}
		if s := fieldList(got); s != c.want {
			t.Errorf("as %q, fields %v, object_fields %v: %q, want %q", c.as, c.fields, c.objs, s, c.want)
		}
	}
	for _, c := range []struct {
		as           string
		fields, objs map[string]string
		want         string
	}{
		{"record", nil, nil, "k: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}, or object_fields"},
		{"record", map[string]string{}, nil, "k: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}, or object_fields"},
		{"map", nil, map[string]string{"a": "x"}, "k: object_fields takes as: record"},
		{"record", nil, map[string]string{}, "k: object_fields names no field"},
		{"record", map[string]string{}, map[string]string{"a": "x"}, "k: fields names no field"},
		{"record", map[string]string{"a": "x["}, map[string]string{"b": "y"}, "k: fields: a: "},
		{"record", map[string]string{"a": "x"}, map[string]string{"b": "y["}, "k: object_fields: b: "},
		{"record", map[string]string{"a": "x"}, map[string]string{"a": "y"}, `k: "a" is in both fields and object_fields`},
	} {
		_, err := core.CheckObjectFields("k", c.as, c.fields, c.objs)
		extracttest.WantError(t, err, c.want)
	}
}

// fieldList is the names of fields in their order, each of object_fields
// marked *.
func fieldList(fields []core.Field) string {
	var out []string
	for _, f := range fields {
		name := f.Name
		if core.IsObjectField(f) {
			name += "*"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

// objectRecords reads the records of the elements path selects in roots,
// each root part of the object of the same index, with fields and
// object_fields, from file.
func objectRecords(t *testing.T, file, path string, roots, objects []*core.Node, fields, objs map[string]string) ([]check.Value, error) {
	t.Helper()
	fs, err := core.CheckObjectFields("k", "record", fields, objs)
	if err != nil {
		t.Fatal(err)
	}
	src, err := core.CheckSource("k", "m.yaml", 0)
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.ParsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	reading := core.Reading{Last: core.LastLine([]byte(file)), Fields: fs, Objects: objects}
	return src.EmbeddedValues(p, core.Embedding{}, reading, &core.Spent{}, roots...)
}

// parsed is the documents of file and the nodes path selects in doc i.
func parsed(t *testing.T, file string) (docs []*core.Node, sel func(i int, path string) []*core.Node) {
	t.Helper()
	docs, err := yaml.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	return docs, func(i int, path string) []*core.Node {
		t.Helper()
		p, err := core.ParsePath(path)
		if err != nil {
			t.Fatal(err)
		}
		nodes, err := core.Select(p, docs[i:i+1])
		if err != nil {
			t.Fatal(err)
		}
		return nodes
	}
}

// recordsShown is each record's text and the lines of it and its fields.
func recordsShown(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Text+"@"+lines(v.Data))
	}
	return strings.Join(out, " ")
}

const twoThings = "kind: Thing\n" +
	"metadata: {name: a}\n" +
	"items: [1, 2]\n" +
	"---\n" +
	"kind: Thing\n" +
	"metadata: {name: b}\n" +
	"items: [3]\n"

// A record of an element that is part of an object reads object_fields
// from that object, the one the element's root belongs to, and its other
// fields from the element, at the element's line. Planted breaks: the
// embedded test of EmbeddedValues inverted or taken as >= 0, and the
// Fields test of selectNodes inverted, each of which read object_fields
// from the element; selectNodes' error test inverted, which returned no
// record; the record put at its object's line whatever stands later.
func TestObjectFieldsReadTheElementsObject(t *testing.T) {
	docs, sel := parsed(t, twoThings)
	roots := append(sel(0, "items[*]"), sel(1, "items[*]")...)
	objects := []*core.Node{docs[0], docs[0], docs[1]}
	got, err := objectRecords(t, twoThings, "$", roots, objects, map[string]string{"v": "$"}, map[string]string{"name": "metadata.name"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name": "a", "v": "1"}@m.yaml:3 name=m.yaml:2 v=m.yaml:3 ` +
		`{"name": "a", "v": "2"}@m.yaml:3 name=m.yaml:2 v=m.yaml:3 ` +
		`{"name": "b", "v": "3"}@m.yaml:7 name=m.yaml:6 v=m.yaml:7`
	if s := recordsShown(got); s != want {
		t.Errorf("records:\n got %s\nwant %s", s, want)
	}
}

// A record of a node an alias shares from before its object stands at
// its object's line, where the object reads it. Planted break: the line
// test inverted, which put it at the shared node's line.
func TestObjectFieldsRecordOfASharedNodeIsAtItsObject(t *testing.T) {
	const file = "shared: &s {v: 1}\n" +
		"objs:\n" +
		"  - name: a\n" +
		"    item: *s\n"
	_, sel := parsed(t, file)
	got, err := objectRecords(t, file, "$", sel(0, "objs[*].item"), sel(0, "objs[*]"), map[string]string{"v": "v"}, map[string]string{"name": "name"})
	if err != nil {
		t.Fatal(err)
	}
	if s, want := recordsShown(got), `{"name": "a", "v": "1"}@m.yaml:3 name=m.yaml:3 v=m.yaml:1`; s != want {
		t.Errorf("record of a shared node:\n got %s\nwant %s", s, want)
	}
}

// When the element is its object, a field and an object field over one
// path hold one node and are refused, as two fields over one path are;
// over two paths, or when the element is part of the object, they load.
// An object field that selects nothing is no such pair. Planted breaks:
// each test of checkPicks and samePath inverted: the element test, which
// refused the element of an object and loaded the object; the test that
// a pair was found, which read a nil pair; the test that the object
// field selected a node, which skipped the pair; the test that the pair
// is of fields, which paired the object field with itself; the paths'
// comparison, which paired fields of different paths.
func TestObjectFieldsOverTheFieldsPath(t *testing.T) {
	const file = "metadata: {name: o}\nspec: {name: s, image: i}\n"
	docs, sel := parsed(t, file)
	self := []*core.Node{docs[0]}
	for _, c := range []struct {
		name         string
		roots        []*core.Node
		fields, objs map[string]string
		want         string
	}{
		{"one path of the object", self, map[string]string{"a": "metadata.name"}, map[string]string{"b": "metadata.name"},
			`m.yaml: path "$": field "a" of fields and "b" of object_fields both read the path "metadata.name" of the object, at line 1`},
		{"two paths of the object", self, map[string]string{"a": "spec.name"}, map[string]string{"b": "metadata.name"},
			`{"a": "s", "b": "o"}@m.yaml:1 a=m.yaml:2 b=m.yaml:1`},
		{"a path that selects nothing", self, map[string]string{"a": "none"}, map[string]string{"b": "none", "c": "spec.image"},
			`{"c": "i"}@m.yaml:1 c=m.yaml:2`},
		{"one path of an element and its object", sel(0, "spec"), map[string]string{"a": "name"}, map[string]string{"b": "name"},
			`{"a": "s"}@m.yaml:2 a=m.yaml:2`},
	} {
		got, err := objectRecords(t, file, "$", c.roots, self, c.fields, c.objs)
		if err != nil {
			if !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("%s:\n got %v\nwant %s", c.name, err, c.want)
			}
		} else if s := recordsShown(got); s != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, s, c.want)
		}
	}
}

// An object field found does not stand for the element's own fields, so
// a scalar whose fields select nothing is refused beside it; a record of
// object_fields alone is held by what they select. Planted breaks: the
// test for object_fields alone inverted, which counted the object field
// toward the element's own; its test of a selected node inverted, which
// refused the scalar that object_fields alone hold.
func TestObjectFieldsDoNotHoldTheElement(t *testing.T) {
	docs, sel := parsed(t, twoThings)
	roots, objects := sel(0, "items[0]"), docs[:1]
	_, err := objectRecords(t, twoThings, "$", roots, objects, map[string]string{"x": "nope"}, map[string]string{"name": "metadata.name"})
	extracttest.WantError(t, err, `m.yaml: path "$" selects a scalar at line 3, which holds none of the fields x;`)
	got, err := objectRecords(t, twoThings, "$", roots, objects, nil, map[string]string{"name": "metadata.name"})
	if err != nil {
		t.Fatal(err)
	}
	if s, want := recordsShown(got), `{"name": "a"}@m.yaml:3 name=m.yaml:2`; s != want {
		t.Errorf("a record of object_fields alone:\n got %s\nwant %s", s, want)
	}
}

// The nodes selectNodes selects one root at a time may reach MaxValues
// together and not pass it: the read then goes on to the records, whose
// walk refuses their nodes in its own words. Planted break: the limit
// taken as reached, which refused in the selection's words.
func TestObjectFieldsSelectUpToMaxValues(t *testing.T) {
	file := fmt.Sprintf("items: [%s1]\n", strings.Repeat("1,", core.MaxValues/2-1))
	docs, sel := parsed(t, file)
	list := sel(0, "items")
	_, err := objectRecords(t, file, "[*]", []*core.Node{list[0], list[0]}, []*core.Node{docs[0], docs[0]}, map[string]string{"v": "$"}, nil)
	extracttest.WantError(t, err, fmt.Sprintf("m.yaml: the mappings the path selects hold more than %d nodes in all", core.MaxValues))
}
