package rendered

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// rollme is the Deployment of the chart at file named name, with a rollme
// annotation the render marks by its path and a securityContext it does
// not.
func rollme(file, name string) provider.Object {
	o := deployment(file, name, name+":1.0", 1)
	o.Doc["metadata"].(map[string]any)["annotations"] = map[string]any{"rollme": "aB3xQ", "team": "web"}
	c := o.Doc["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	c["securityContext"] = map[string]any{"runAsNonRoot": true}
	o.Marks = []string{"/metadata/annotations/rollme"}
	return o
}

// literals reads s over objs and returns whether each value is not
// literal, failing the test on an error.
func literals(t *testing.T, s Spec, objs ...provider.Object) []bool {
	t.Helper()
	vs, err := run(t, s, fake{objs: objs}, extracttest.Tracked(t, chart))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]bool, len(vs))
	for i, v := range vs {
		out[i] = v.NotLiteral
	}
	return out
}

// A value at a path the render marks is not literal, and every other
// value of the object is: a rule over the rollme annotation is unknown,
// and one over the container's securityContext, or over the other
// annotations, is judged. A value handed over whole is not literal when a
// node of it is marked. A filter selects by a value, so an object with
// marks is read whole under one, as is a stream that holds the sentinel
// already, and a mark that names no node of the object. Planted breaks:
// placed reading marks at the object's grain; atMarks marking nothing;
// filters reading only path; the check of the stream for the sentinel
// left out; sentinelled passing a mark it cannot write.
func TestOnlyAMarkedPathIsNotLiteral(t *testing.T) {
	deploy := k8s.Object{Kind: "Deployment"}
	api, web := rollme("c/templates/api.yaml", "api"), deployment("c/templates/web.yaml", "web", "web:1.0", 1)
	for _, c := range []struct {
		name string
		s    Spec
		objs []provider.Object
		want []bool
	}{
		{"the marked annotation", spec("metadata.annotations.rollme", deploy), []provider.Object{api}, []bool{true}},
		{"another annotation", spec("metadata.annotations.team", deploy), []provider.Object{api}, []bool{false}},
		{"the securityContext", spec("spec.template.spec.containers[*].securityContext.runAsNonRoot", deploy), []provider.Object{api, web}, []bool{false}},
		{"the annotations whole", Spec{Where: spec("", deploy).Where, Provider: "fake", Dir: "c", Select: Select{Object: deploy, Path: "metadata.annotations"}, As: "map"}, []provider.Object{api}, []bool{true}},
		{"a container", func() Spec { s := spec("image", deploy); s.Container = "api"; return s }(), []provider.Object{api, web}, []bool{false, false}},
		{"a filter", spec("spec.template.spec.containers[?@.name == 'api'].image", deploy), []provider.Object{api, web}, []bool{true, false}},
		{"a filter in fields", Spec{Where: spec("", deploy).Where, Provider: "fake", Dir: "c", Select: Select{Object: deploy, Path: "metadata"}, As: "record", Fields: map[string]string{"n": "name"}, ObjectFields: map[string]string{"i": "spec.template.spec.containers[?@.name == 'api'].image"}}, []provider.Object{api}, []bool{true}},
		{"the sentinel in the stream", spec("spec.replicas", deploy), []provider.Object{api, deployment("c/templates/web.yaml", "web", sentinel, 1)}, []bool{true, false}},
		{"a mark that names no node", spec("spec.replicas", deploy), []provider.Object{func() provider.Object {
			o := rollme("c/templates/api.yaml", "api")
			o.Marks = []string{"/spec/x"}
			return o
		}()}, []bool{true}},
	} {
		got := literals(t, c.s, c.objs...)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d values, want %d", c.name, len(got), len(c.want))
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: value %d not literal %v, want %v", c.name, i, got[i], c.want[i])
			}
		}
	}
}

// An object marked whole stays whole beside its marks. Planted break:
// placed taking marked over the object's whole mark.
func TestAWholeMarkOutranksThePaths(t *testing.T) {
	api := rollme("c/templates/api.yaml", "api")
	api.NotLiteral = true
	if got := literals(t, spec("metadata.annotations.team", k8s.Object{Kind: "Deployment"}), api); len(got) != 1 || !got[0] {
		t.Errorf("not literal = %v, want [true]", got)
	}
}
