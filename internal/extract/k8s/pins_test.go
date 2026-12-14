package k8s

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// pinned lists the pins of w in a repository of files as
// "apiVersion kind ns/name group/container=image@file:line", a ! after a
// not literal image.
func pinned(t *testing.T, files map[string]string, w core.Where) (string, error) {
	t.Helper()
	ps, err := NewPins(w, parsers)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ps.Read(t.Context(), extracttest.Tracked(t, files))
	var out []string
	for _, p := range got {
		mark := ""
		if p.Image.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s %s %s/%s %s/%s=%s%s@%s:%d", p.APIVersion, p.Kind, p.Namespace, p.Name, p.Group, p.Container, p.Image.Text, mark, p.Image.At.File, p.Image.At.Line))
	}
	return strings.Join(out, "\n"), err
}

// Every container, init container and ephemeral container of every
// workload of every file names its pin, with the object's apiVersion,
// kind, namespace as written (none for one that writes none) and name, and
// the image at its line. A CronJob's pod spec is its job template's, a
// List's items are objects, and a container with no image, a null one or
// the empty string pins nothing. A template file's computed image is not
// literal. Planted breaks: the namespace read as the k8s kind's default;
// the group written as the container's own; workload.MarkTemplated not run; a file
// of the set not read; the empty image read as a pin.
func TestPinsNameTheObjectAndTheContainer(t *testing.T) {
	files := map[string]string{
		"a.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: prod}
spec:
  template:
    spec:
      initContainers:
      - {name: migrate, image: "api:1@sha256:aa"}
      containers:
      - {name: api, image: api:1}
      - {name: sidecar}
      - {name: nulled, image: null}
      - {name: empty, image: ""}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: nightly}
spec:
  jobTemplate:
    spec:
      template:
        spec:
          containers:
          - {name: job, image: busybox}
`,
		"b.yaml.j2": "kind: List\nitems:\n- apiVersion: v1\n  kind: Pod\n  metadata: {name: p}\n  spec:\n    ephemeralContainers:\n    - {name: debug, image: \"{{ img }}\"}\n",
		"c.txt":     "not read",
	}
	got, err := pinned(t, files, core.Where{Files: []string{"*.yaml", "*.yaml.j2"}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"apps/v1 Deployment prod/api containers/api=api:1@a.yaml:10",
		"apps/v1 Deployment prod/api initContainers/migrate=api:1@sha256:aa@a.yaml:8",
		"batch/v1 CronJob /nightly containers/job=busybox@a.yaml:24",
		"v1 Pod /p ephemeralContainers/debug={{ img }}!@b.yaml.j2:8",
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// An image that is not a string is refused, as the API server refuses it,
// and so is a file that does not parse; a file that is no manifest pins
// nothing. NewPins refuses what the k8s kind refuses of its files.
// Planted breaks: a number read as its text; the parse error dropped.
func TestPinsRefuse(t *testing.T) {
	for src, want := range map[string]string{
		"kind: Pod\nspec:\n  containers:\n  - {name: c, image: 1.27}\n":   `m.yaml: line 4: the image of container "c" is a number`,
		"kind: Pod\nspec:\n  containers:\n  - {name: c, image: true}\n":   "is a boolean",
		"kind: Pod\nspec:\n  containers:\n  - {name: c, image: [a]}\n":    "is a sequence",
		"kind: Pod\nspec:\n  containers:\n  - {name: c, image: {a: b}}\n": "is a mapping",
		"kind: Pod\nspec:\n  containers:\n  - {name: c, image: [a]\n":     "m.yaml",
	} {
		if _, err := pinned(t, map[string]string{"m.yaml": src}, core.Where{File: "m.yaml"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
	if got, err := pinned(t, map[string]string{"m.yaml": "a: b\n"}, core.Where{File: "m.yaml"}); err != nil || got != "" {
		t.Errorf("no manifest: %q, %v", got, err)
	}
	if _, err := NewPins(core.Where{File: "../x.yaml"}, parsers); err == nil {
		t.Error("a file outside the repository loaded")
	}
}

// A template file that computes the namespace or the name of an object
// with a pin is refused, in each form workload.MarkTemplated reads as computed: an
// engine's tags anywhere in the value, or a line inside a block, which the
// refusal names as a block. In any file, a namespace that is no DNS-1123
// label, a name that is no DNS-1123 subdomain, a name left out, null,
// empty or not a scalar, and a namespace or a name that is a number or a
// boolean are refused too. Each pin would be indexed under
// a name no pod's owner carries. A literal namespace and name in a
// template file still pin, the longest names the API server takes pin,
// a number tagged !!str pins as a string, and an object with no pin whose name is computed or generated is not
// refused. Planted breaks: refuseComputed not run; the names of a plain
// .yaml left untested; the length bounds dropped; an object that writes no
// name passed over; a block's literal worded as computed; a number or a
// boolean namespace or name taken as its text.
func TestPinsRefuseAComputedNamespaceOrName(t *testing.T) {
	pod := func(meta string) string {
		return "apiVersion: v1\nkind: Pod\nmetadata:\n" + meta + "spec:\n  containers:\n  - {name: c, image: \"api:1\"}\n"
	}
	for _, c := range []struct{ file, meta, want string }{
		{"m.yaml.j2", "  name: api\n  namespace: \"{{ ns }}\"\n", `m.yaml.j2: line 5: the template computes the namespace "{{ ns }}" of an object with a pin`},
		{"m.yaml.j2", "  name: api\n  namespace: \"prod-{{ env }}\"\n", `line 5: the template computes the namespace "prod-{{ env }}"`},
		{"m.yaml.j2", "  name: \"{{ app }}\"\n  namespace: prod\n", `line 4: the template computes the name "{{ app }}"`},
		{"m.yaml.j2", "  name: \"api{# c #}\"\n  namespace: prod\n", `line 4: the template computes the name`},
		{"m.yaml.erb", "  name: api\n  namespace: \"<%= ns %>\"\n", `m.yaml.erb: line 5: the template computes the namespace`},
		{"m.yaml.tftpl", "  name: api\n  namespace: \"${ns}\"\n", `m.yaml.tftpl: line 5: the template computes the namespace`},
		{"m.yaml.j2", "  name: api\n#{% if prod %}\n  namespace: prod\n#{% endif %}\n", `line 6: the namespace "prod" sits inside a template block, which the rendered file may not hold`},
		{"m.yaml", "  name: api\n  namespace: \"{{ .Release.Namespace }}\"\n", `m.yaml: line 5: the namespace "{{ .Release.Namespace }}" of an object with a pin is no name the API server takes`},
		{"m.yaml", "  name: \"{{ .Release.Name }}\"\n  namespace: prod\n", `m.yaml: line 4: the name "{{ .Release.Name }}" of an object with a pin is no name the API server takes`},
		{"m.yaml", "  name: api\n  namespace: \"~\"\n", `line 5: the namespace "~" of an object`},
		{"m.yaml", "  name: api\n  namespace: Prod\n", `line 5: the namespace "Prod" of an object`},
		{"m.yaml", "  name: api\n  namespace: " + strings.Repeat("a", 64) + "\n", `line 5: the namespace "aaaa`},
		{"m.yaml", "  name: api.v2.\n", `line 4: the name "api.v2." of an object`},
		{"m.yaml", "  name: " + strings.Repeat("a", 254) + "\n", `line 4: the name "aaaa`},
		{"m.yaml", "  generateName: api-\n  namespace: prod\n", `m.yaml: line 4: an object with a pin writes no name, as one written with generateName does`},
		{"m.yaml", "  name: null\n", `line 4: an object with a pin writes no name`},
		{"m.yaml", "  name: \"\"\n", `line 4: an object with a pin writes no name`},
		{"m.yaml", "  name: {a: b}\n", `line 4: an object with a pin writes no name`},
		{"m.yaml", "  name: 123\n  namespace: prod\n", `m.yaml: line 4: the name of an object with a pin is a number, and the API server refuses the object: a name is a string, so quote it`},
		{"m.yaml", "  name: true\n", `line 4: the name of an object with a pin is a boolean`},
		{"m.yaml", "  name: api\n  namespace: 2024\n", `line 5: the namespace of an object with a pin is a number`},
	} {
		_, err := pinned(t, map[string]string{c.file: pod(c.meta)}, core.Where{File: c.file})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasSuffix(err.Error(), "or leave the file out of pinned") {
			t.Errorf("%s %q: %v, want %q", c.file, c.meta, err, c.want)
		}
	}
	files := map[string]string{
		"l.yaml.j2": pod("  name: api\n  namespace: prod\n") + "---\nkind: Deployment\nmetadata: {name: \"{{ app }}\"}\nspec: {template: {spec: {containers: [{name: c}]}}}\n",
	}
	long := strings.Repeat("a", 63) + "." + strings.Repeat("b", 189)
	valid := map[string]string{
		"v.yaml": pod("  name: "+long+"\n  namespace: "+strings.Repeat("n", 63)+"\n") + "---\nkind: Job\nmetadata: {generateName: \"{{ x }}-\"}\nspec: {template: {spec: {containers: [{name: c}]}}}\n",
	}
	if got, err := pinned(t, valid, core.Where{File: "v.yaml"}); err != nil || got != "v1 Pod "+strings.Repeat("n", 63)+"/"+long+" containers/c=api:1@v.yaml:8" {
		t.Errorf("the longest names: %q, %v", got, err)
	}
	if got, err := pinned(t, files, core.Where{File: "l.yaml.j2"}); err != nil || got != "v1 Pod prod/api containers/c=api:1@l.yaml.j2:8" {
		t.Errorf("literal: %q, %v", got, err)
	}
	tagged := map[string]string{"s.yaml": pod("  name: !!str 123\n  namespace: !!str 2024\n")}
	if got, err := pinned(t, tagged, core.Where{File: "s.yaml"}); err != nil || got != "v1 Pod 2024/123 containers/c=api:1@s.yaml:8" {
		t.Errorf("!!str: %q, %v", got, err)
	}
}

// A pin read through a field the file only computes, under a tag errata
// does not know, is not literal: the image itself, the object's kind or
// apiVersion, or the container's name. A namespace or a name under such a
// tag, or a document that is one, is refused: the pin would be indexed
// under the tag's text, and the pods below the object passed over.
// Planted breaks: the image's mark dropped; the kind's mark not read; the
// container name's mark not read; a tagged name pinned as its text;
// workload.Hidden not run.
func TestPinsUnderATag(t *testing.T) {
	src := `apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: prod}
spec:
  template:
    spec:
      containers:
      - {name: api, image: !Ref img}
      - {name: !Ref c, image: "api:1"}
---
apiVersion: !Ref v
kind: Pod
metadata: {name: p, namespace: prod}
spec:
  containers:
  - {name: p, image: busybox}
`
	got, err := pinned(t, map[string]string{"m.yaml": src}, core.Where{File: "m.yaml"})
	want := strings.Join([]string{
		"apps/v1 Deployment prod/api containers/api=img!@m.yaml:8",
		"apps/v1 Deployment prod/api containers/c=api:1!@m.yaml:9",
		"v Pod prod/p containers/p=busybox!@m.yaml:16",
	}, "\n")
	if err != nil || got != want {
		t.Errorf("got\n%s\nwant\n%s\n%v", got, want, err)
	}
	pod := "kind: Pod\nmetadata:\n%sspec:\n  containers:\n  - {name: c, image: \"api:1\"}\n"
	for _, c := range []struct{ src, want string }{
		{fmt.Sprintf(pod, "  name: !Ref api\n  namespace: prod\n"), `m.yaml: line 3: the file only computes the name of an object with a pin, under a tag errata does not know`},
		{fmt.Sprintf(pod, "  name: api\n  namespace: !Ref prod\n"), `m.yaml: line 4: the file only computes the namespace of an object with a pin`},
		{fmt.Sprintf(pod, "  name: api\n") + "--- !Include pods.yaml\n", `m.yaml: the value "pods.yaml" at line 7 is a node the file only computes`},
	} {
		if _, err := pinned(t, map[string]string{"m.yaml": c.src}, core.Where{File: "m.yaml"}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.src, err, c.want)
		}
	}
}

// PinsOf reads the pins of a render's objects, one JSON object on a line
// after each ---, each image at its line in the stream, with the refusals
// Read holds a manifest to, under the name the caller gives. Planted
// breaks: the stream's limit left at zero; a nameless object let through.
func TestPinsOfReadsARenderedStream(t *testing.T) {
	stream := "---\n" + `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"api","namespace":"prod"},"spec":{"template":{"spec":{"containers":[{"name":"api","image":"nginx:1.27"}]}}}}` + "\n"
	ps, err := PinsOf("c/templates/api.yaml as rendered", []byte(stream), 0, parsers)
	if err != nil || len(ps) != 1 || ps[0].Namespace != "prod" || ps[0].Name != "api" || ps[0].Container != "api" || ps[0].Image.Text != "nginx:1.27" || ps[0].Image.At.Line != 2 || ps[0].Image.At.File != "c/templates/api.yaml as rendered" {
		t.Fatalf("got %+v, %v", ps, err)
	}
	nameless := strings.Replace(stream, `"name":"api","namespace"`, `"namespace"`, 1)
	if _, err := PinsOf("x as rendered", []byte(nameless), 0, parsers); err == nil || !strings.HasPrefix(err.Error(), "x as rendered: line 2: an object with a pin writes no name") {
		t.Errorf("nameless: %v", err)
	}
}
