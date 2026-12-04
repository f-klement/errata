package k8senv

import (
	"strings"
	"testing"
)

// An env value under a tag errata does not know is not literal, at its
// line, and one under !!str reads literal. Planted break: entryValue
// leaving the node's mark out.
func TestUnknownTagIsNotLiteral(t *testing.T) {
	data := "kind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n  - name: c\n    env:\n    - {name: A, value: !Ref Port}\n    - {name: B, value: !!str 8080}\n"
	for v, want := range map[string]string{"A": `!Port@7 [Pod "p" container "c"]`, "B": `8080@8 [Pod "p" container "c"]`} {
		got, err := read(t, spec(v), data)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", v, got, err, want)
		}
	}
}

// An env value below a sequence under a tag errata does not know, such as
// !If, is not literal; so is one read from a container, or an env: entry,
// chosen by a name the file only computes, which may not be the one the
// tool that fills the tag in reads. A container's tagged name the spec
// does not choose by changes nothing. Planted breaks: object not marking a
// container chosen by a tagged name; lastValue leaving the entry name's
// mark out.
func TestChosenByAComputedNameIsNotLiteral(t *testing.T) {
	pod := func(container, env string) string {
		return "kind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n  - name: " + container + "\n    env: " + env + "\n"
	}
	in := func(container string) Spec { s := spec("A"); s.Container = container; return s }
	for _, c := range []struct {
		name, data string
		s          Spec
		want       string
	}{
		{"!If", pod("c", "!If [{name: A, value: x}]"), spec("A"), `!x@6 [Pod "p" container "c"]`},
		{"container", pod("!Ref c", "[{name: A, value: x}]"), in("c"), `!x@6 [Pod "p" container "c"]`},
		{"container not chosen by", pod("!Ref c", "[{name: A, value: x}]"), spec("A"), `x@6 [Pod "p" container "c"]`},
		{"entry", pod("c", "[{name: !Ref A, value: x}]"), in("c"), `!x@6 [Pod "p" container "c"]`},
		{"plain", pod("c", "[{name: A, value: x}]"), in("c"), `x@6 [Pod "p" container "c"]`},
	} {
		got, err := read(t, c.s, c.data)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

// A document under a tag errata does not know that is no mapping may load
// as a workload that sets the variable, so it refuses rather than be passed
// over (workload.Hidden). Planted break: fromData not calling it.
func TestTaggedDocumentThatIsNoObjectRefuses(t *testing.T) {
	data := "kind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n  - name: c\n    env: [{name: A, value: x}]\n--- !Include more.yaml\n"
	_, err := read(t, spec("A"), data)
	if err == nil || !strings.HasPrefix(err.Error(), `deploy.yaml: the value "more.yaml" at line 7 is a node the file only computes`) {
		t.Errorf("got %v, want the tagged document refused", err)
	}
}

// A workload whose kind or apiVersion the file only computes may be any
// kind, so its containers may sit where another kind's pod spec does, and
// one that holds items may be a List of workloads. Each refuses: reading by
// the tag's text left the containers out, or read them literal from a place
// another kind's pod spec is. A computed kind that holds no containers is
// passed over as before. Planted breaks: object not calling
// workload.Uncertain; Hidden passing over a computed kind that holds items.
func TestComputedKindRefuses(t *testing.T) {
	pod := "kind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n  - name: c\n    env: [{name: A, value: x}]\n---\n"
	env := "[{name: c, env: [{name: A, value: z}]}]"
	for _, c := range []struct{ name, data, want string }{
		{"a Pod's shape", pod + "kind: !Ref K\nspec: {containers: " + env + "}\n", "the object at line 8 holds containers or volumes at spec, but the file only computes its kind or apiVersion"},
		{"a Deployment's shape", pod + "kind: !Ref K\nspec: {template: {spec: {containers: " + env + "}}}\n", "the object at line 8 holds containers or volumes at spec.template.spec,"},
		{"a CronJob's group", pod + "apiVersion: !Ref v\nkind: CronJob\nspec: {jobTemplate: {spec: {template: {spec: {containers: " + env + "}}}}}\n", "holds containers or volumes at spec.jobTemplate.spec.template.spec,"},
		{"a List", pod + "kind: !Ref K\nitems:\n- kind: Pod\n  spec: {containers: " + env + "}\n", "the object at line 8 holds items, but the file only computes its kind"},
	} {
		_, err := read(t, spec("A"), c.data)
		if err == nil || !strings.HasPrefix(err.Error(), "deploy.yaml: ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", c.name, err, c.want)
		}
	}
	got, err := read(t, spec("A"), pod+"kind: !Ref K\nmetadata: {name: cm}\ndata: {A: z}\n")
	if want := `x@6 [Pod "p" container "c"]`; err != nil || got != want {
		t.Errorf("no containers: got %q, %v, want %q", got, err, want)
	}
}
