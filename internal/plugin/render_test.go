package plugin

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/provider"
)

// Render sends the source's dir and settings, in their order, as the spec,
// with its files, and for a render a predict follows, the predict's
// settings, and reads each document of a reply file as an object from
// that file, its kind, name and namespace from the document. Planted
// breaks: the settings left out of the spec; an empty document read as an
// object; Namespace read from the top of the document; Applied not read.
func TestRenderReadsEachDocumentAsAnObject(t *testing.T) {
	v := kubeProvider(t)
	src := provider.Source{
		Dir: "c",
		Files: []provider.File{
			{Path: "c/a.yaml", Data: []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec: {replicas: 3}\n---\n---\nkind: Service\nmetadata: {name: api}\n")},
			{Path: "c/spec.yaml", Data: []byte("")},
			{Path: "other/b.yaml", Data: []byte("kind: Secret\nmetadata: {name: s}\n")},
		},
		Settings: []provider.Setting{{Key: "values", Value: "b.yaml"}, {Key: "release", Value: "r"}, {Key: "values", Value: "a.yaml"}},
	}
	objs, err := v.Render(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objs {
		got = append(got, strings.Join([]string{o.File, o.APIVersion, o.Kind, o.Namespace, o.Name}, " "))
	}
	want := []string{"c/a.yaml apps/v1 Deployment prod api", "c/a.yaml  Service  api", "c/spec.yaml  Spec  spec"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("objects = %q, want %q", got, want)
	}
	if r := objs[0].Doc["spec"].(map[string]any)["replicas"]; r != 3 {
		t.Errorf("the Deployment's replicas are %v", r)
	}
	spec, _ := json.Marshal(objs[2].Doc["spec"])
	if string(spec) != `{"dir":"c","settings":[{"key":"values","value":"b.yaml"},{"key":"release","value":"r"},{"key":"values","value":"a.yaml"}]}` {
		t.Errorf("the plugin got the spec %s", spec)
	}
	src.Applied, src.Predict = true, []provider.Setting{{Key: "namespace", Value: "prod"}}
	if objs, err = v.Render(t.Context(), src); err != nil || len(objs) != 3 {
		t.Fatal(objs, err)
	}
	spec, _ = json.Marshal(objs[2].Doc["spec"])
	if want := `"predict":{"settings":[{"key":"namespace","value":"prod"}]}`; !strings.Contains(string(spec), want) {
		t.Errorf("a render a predict follows: the plugin got the spec %s, want %s in it", spec, want)
	}
}

// A reply document that is not a mapping, and objects src.Check refuses,
// fail the render, naming the plugin. Planted break: src.Check not called.
func TestRenderRefusesWhatIsNoObject(t *testing.T) {
	v := kubeProvider(t)
	for data, want := range map[string]string{
		"- a\n": "plugin errata-ext-kube 0.1.0 rendered c/a.yaml: document 1: yaml: unmarshal errors",
		"kind: A\nmetadata: {name: a}\n---\n- a\n": "rendered c/a.yaml: document 2: yaml",
		"kind: A\nmetadata: {}\n":                  "plugin errata-ext-kube 0.1.0: rendered object 1 from c/a.yaml has no kind or no name",
		"kind: A\nmetadata: x\n":                   "has no kind or no name",
		"kind: [A]\nmetadata: {}\n":                "has no kind or no name",
	} {
		_, err := v.Render(t.Context(), provider.Source{Dir: "c", Files: []provider.File{{Path: "c/a.yaml", Data: []byte(data)}}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

// Predict sends the prediction's settings, in their order, as the spec,
// with its files, and reads each document of a reply file as an object
// from that file; a gap comes back as the gap, and objects the prediction
// did not send are refused; a refusal comes back as a provider.Refused,
// held to the prediction as its objects are; the settings of the render
// the files came from go as render. Planted breaks: the settings left out
// of the spec; the gap dropped; p.Check not called; the render's settings
// left out; CheckRefused not called; its place check dropped.
func TestPredictReadsEachDocumentAsAnObject(t *testing.T) {
	v := kubeProvider(t)
	p := provider.Prediction{
		Files:    []provider.File{{Path: "m/a.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n")}, {Path: "m/b.yaml", Data: []byte("kind: Secret\nmetadata: {name: b}\n")}},
		Settings: []provider.Setting{{Key: "field_manager", Value: "flux"}, {Key: "namespace", Value: "prod"}},
	}
	objs, gap, err := v.Predict(t.Context(), p)
	if err != nil || gap != "" {
		t.Fatal(gap, err)
	}
	var got []string
	for _, o := range objs {
		got = append(got, o.File+" "+o.Kind+" "+o.Name)
	}
	if want := []string{"m/a.yaml ConfigMap a", "m/a.yaml Spec spec", "m/b.yaml Secret b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("objects = %q, want %q", got, want)
	}
	spec, _ := json.Marshal(objs[1].Doc["spec"])
	if string(spec) != `{"settings":[{"key":"field_manager","value":"flux"},{"key":"namespace","value":"prod"}]}` {
		t.Errorf("the plugin got the spec %s", spec)
	}
	p.Render = []provider.Setting{{Key: "release", Value: "api"}}
	if objs, _, err = v.Predict(t.Context(), p); err != nil || len(objs) != 3 {
		t.Fatal(objs, err)
	}
	spec, _ = json.Marshal(objs[1].Doc["spec"])
	if want := `"render":[{"key":"release","value":"api"}]`; !strings.Contains(string(spec), want) {
		t.Errorf("a render's objects: the plugin got the spec %s, want %s in it", spec, want)
	}
	p.Settings = []provider.Setting{{Key: "mode", Value: "gap"}}
	if objs, gap, err := v.Predict(t.Context(), p); err != nil || objs != nil || gap != `plugin errata-ext-kube 0.1.0 says "no cluster\nhere"` {
		t.Errorf("a gap: %v, %q, %v", objs, gap, err)
	}
	p.Settings = []provider.Setting{{Key: "mode", Value: "elsewhere"}}
	if _, _, err := v.Predict(t.Context(), p); err == nil || err.Error() != `plugin errata-ext-kube 0.1.0: predicted object 1 (A a) names the file "z.yaml", which the predict was not given` {
		t.Errorf("an object from elsewhere: %v", err)
	}
	var refused *provider.Refused
	p.Settings = []provider.Setting{{Key: "mode", Value: "refused"}}
	if _, _, err := v.Predict(t.Context(), p); !errors.As(err, &refused) || len(refused.Objects) != 2 {
		t.Errorf("a refusal: %v", err)
	}
	for mode, want := range map[string]string{
		"refusedelsewhere": `plugin errata-ext-kube 0.1.0: refused object 1 (ConfigMap a) names the file "z.yaml", which the predict was not given`,
		"refusedat0":       `plugin errata-ext-kube 0.1.0: refused object 1 (ConfigMap a) is at place 0 of its file, and a place counts from 1`,
	} {
		p.Settings = []provider.Setting{{Key: "mode", Value: mode}}
		if _, _, err := v.Predict(t.Context(), p); errors.As(err, &refused) || err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", mode, err, want)
		}
	}
}

// An object the plugin marks with wire.NotLiteralAnnotation is not
// literal, and the mark is gone from its document, with the annotations
// when it was their only one; an object marked "false" or not at all is
// literal. Planted breaks: objects leaving NotLiteral unset; notLiteral
// keeping the annotation.
func TestTheNotLiteralMarkBecomesTheObjectsOwn(t *testing.T) {
	v := kubeProvider(t)
	src := provider.Source{Dir: "c", Files: []provider.File{{Path: "c/a.yaml", Data: []byte(
		"kind: A\nmetadata: {name: a, annotations: {errata/not-literal: \"true\"}}\n---\n" +
			"kind: B\nmetadata: {name: b, annotations: {errata/not-literal: \"true\", keep: x}}\n---\n" +
			"kind: C\nmetadata: {name: c, annotations: {errata/not-literal: \"false\"}}\n---\n" +
			"kind: D\nmetadata: {name: d}\n")}}}
	objs, err := v.Render(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objs[:4] {
		meta, _ := json.Marshal(o.Doc["metadata"])
		got = append(got, o.Name+" "+strconv.FormatBool(o.NotLiteral)+" "+string(meta))
	}
	want := []string{`a true {"name":"a"}`, `b true {"annotations":{"keep":"x"},"name":"b"}`, `c false {"name":"c"}`, `d false {"name":"d"}`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("objects = %q, want %q", got, want)
	}
}

// In a reply of protocol 6, an object the plugin marks with
// wire.NotLiteralPathsAnnotation has those paths for its marks, read as
// pointers once errata's annotations are gone, and is not literal whole
// only where a path is the object's or ends at a key a selector reads; the
// annotation is gone from its document. Planted breaks: objects leaving
// Marks unset; pathMarks keeping the annotation; a mark at a selector's
// key or at the whole object kept as a path.
func TestPathMarksBecomeTheObjectsOwn(t *testing.T) {
	v := fakeProvider(t, "paths")
	objs, err := v.Render(t.Context(), provider.Source{Dir: "c", Files: []provider.File{{Path: "c/a.yaml", Data: []byte(
		"kind: A\nmetadata: {name: a, annotations: {errata/not-literal-paths: '[\"/metadata/annotations/rollme\"]', rollme: x}}\n---\n" +
			"kind: B\nmetadata: {name: b, annotations: {errata/not-literal-paths: '[\"/spec/a~1b/0\"]'}}\nspec: {a/b: [1]}\n---\n" +
			"kind: C\nmetadata: {name: c, annotations: {errata/not-literal-paths: '[\"/spec/containers/0/name\"]'}}\nspec: {containers: [{name: x}]}\n---\n" +
			"kind: D\nmetadata: {name: d, annotations: {errata/not-literal-paths: '[\"\"]'}}\n---\n" +
			"kind: E\nmetadata: {name: e, annotations: {errata/not-literal-paths: '[]'}}\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objs {
		meta, _ := json.Marshal(o.Doc["metadata"])
		got = append(got, o.Name+" "+strconv.FormatBool(o.NotLiteral)+" "+strings.Join(o.Marks, ",")+" "+string(meta))
	}
	want := []string{
		`a false /metadata/annotations/rollme {"annotations":{"rollme":"x"},"name":"a"}`,
		`b false /spec/a~1b/0 {"name":"b"}`,
		`c true  {"name":"c"}`,
		`d true  {"name":"d"}`,
		`e false  {"name":"e"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("objects = %q, want %q", got, want)
	}
}

// A path mark errata cannot place is refused, never read as no mark: one
// in a reply below protocol 6, a value that is no JSON array of strings,
// and a pointer that names no node of the object or is no RFC 6901
// pointer. Planted breaks: pathMarks reading the annotation below protocol
// 6; null taken as no marks; marked not finding each pointer; tokensOf
// taking a ~ followed by 2.
func TestAPathMarkErrataCannotPlaceIsRefused(t *testing.T) {
	doc := func(paths string) []byte {
		return []byte("kind: A\nmetadata: {name: a, annotations: {errata/not-literal-paths: '" + paths + "'}}\nspec: {x: [1]}\n")
	}
	for _, c := range []struct {
		name, paths, want string
	}{
		{"kube", `["/spec/x"]`, "rendered c/a.yaml: document 1: the annotation errata/not-literal-paths is protocol 6's, and the reply is in protocol 2"},
		{"paths", `x`, "the annotation errata/not-literal-paths is x, no JSON array of RFC 6901 pointers"},
		{"paths", `null`, "the annotation errata/not-literal-paths is null, no JSON array"},
		{"paths", `["/spec/y"]`, `the annotation errata/not-literal-paths: the pointer "/spec/y": no member "y"`},
		{"paths", `["/spec/x/1"]`, `the pointer "/spec/x/1": index 1 is past the end of a sequence of 1`},
		{"paths", `["/spec/x/01"]`, `the pointer "/spec/x/01": "01" is no index of a sequence`},
		{"paths", `["/kind/a"]`, `the pointer "/kind/a": "a" steps into a scalar`},
		{"paths", `["spec"]`, `the pointer "spec" does not start with /`},
		{"paths", `["/spec/~2"]`, `the pointer "/spec/~2" holds a ~ followed by neither 0 nor 1`},
	} {
		_, err := fakeProvider(t, c.name).Render(t.Context(), provider.Source{Dir: "c", Files: []provider.File{{Path: "c/a.yaml", Data: doc(c.paths)}}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: %v, want %q", c.name, c.paths, err, c.want)
		}
	}
}
