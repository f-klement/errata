package workload

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	ejson "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parse is the one document of src, as the yaml reader parses it.
func parse(t *testing.T, src string) *core.Node {
	t.Helper()
	docs, err := yaml.Parse([]byte(src))
	if err != nil || len(docs) != 1 {
		t.Fatalf("parse: %d documents, %v", len(docs), err)
	}
	return docs[0]
}

// containers is the groups, names and lines Of walks, as one line.
func containers(obj *core.Node) string {
	var parts []string
	for _, c := range Of(obj) {
		parts = append(parts, fmt.Sprintf("%s/%s@%d", c.Group.Key(), c.Name, c.Line))
	}
	return strings.Join(parts, " ")
}

// pod is a pod spec with one container of each group, indented by pad
// below a line that holds its key.
func pod(pad string) string {
	return strings.ReplaceAll(`
  initContainers:
  - name: init
    image: busybox
  containers:
  - name: api
    image: api:1
  - name: side
    image: side:1
  ephemeralContainers:
  - name: debug
    image: busybox
`, "\n  ", "\n"+pad)
}

// Of finds the pod spec of every built in workload kind, where the kind
// puts it, and walks containers, then init, then ephemeral containers,
// each at its item's line. Planted breaks: the CronJob row sent to
// spec.template.spec, the PodTemplate row dropped, Pod's spec read at
// spec.template.spec, and the group order turned.
func TestOfFindsEveryWorkloadKindsPodSpec(t *testing.T) {
	for _, c := range []struct{ name, head, pad string }{
		{"Pod", "apiVersion: v1\nkind: Pod\nspec:", "  "},
		{"Deployment", "apiVersion: apps/v1\nkind: Deployment\nspec:\n  template:\n    spec:", "      "},
		{"StatefulSet", "apiVersion: apps/v1\nkind: StatefulSet\nspec:\n  template:\n    spec:", "      "},
		{"DaemonSet", "apiVersion: apps/v1\nkind: DaemonSet\nspec:\n  template:\n    spec:", "      "},
		{"ReplicaSet", "apiVersion: apps/v1\nkind: ReplicaSet\nspec:\n  template:\n    spec:", "      "},
		{"Job", "apiVersion: batch/v1\nkind: Job\nspec:\n  template:\n    spec:", "      "},
		{"ReplicationController", "apiVersion: v1\nkind: ReplicationController\nspec:\n  template:\n    spec:", "      "},
		{"Rollout", "apiVersion: argoproj.io/v1alpha1\nkind: Rollout\nspec:\n  template:\n    spec:", "      "},
		{"PodTemplate", "apiVersion: v1\nkind: PodTemplate\ntemplate:\n  spec:", "    "},
		{"CronJob", "apiVersion: batch/v1\nkind: CronJob\nspec:\n  jobTemplate:\n    spec:\n      template:\n        spec:", "          "},
	} {
		obj := parse(t, c.head+pod(c.pad))
		first := strings.Count(c.head, "\n") + 3
		want := fmt.Sprintf("containers/api@%d containers/side@%d initContainers/init@%d ephemeralContainers/debug@%d", first+3, first+5, first, first+8)
		if got := containers(obj); got != want {
			t.Errorf("%s: Of = %q, want %q", c.name, got, want)
		}
		if spec := PodSpec(obj); spec == nil || spec.Field["containers"] == nil {
			t.Errorf("%s: PodSpec is not the pod spec", c.name)
		}
	}
}

// A Pod, a PodTemplate or a CronJob of another group is a custom resource,
// read at spec.template.spec as any other kind; the core group's
// apiVersion has no slash, and batch/v1beta1 is a CronJob's. Planted
// breaks: apiGroup returning the whole apiVersion, the group test of each
// special kind dropped.
func TestOfReadsAKindOfAnotherGroupAsACustomResource(t *testing.T) {
	both := "spec:\n  containers:\n  - name: top\n  template:\n    spec:\n      containers:\n      - name: deep\n"
	for _, c := range []struct{ head, want string }{
		{"apiVersion: v1\nkind: Pod\n", "containers/top@5"},
		{"kind: Pod\n", "containers/top@4"},
		{"apiVersion: example.com/v1\nkind: Pod\n", "containers/deep@9"},
		{"apiVersion: v1\nkind: CronJob\n", "containers/deep@9"},
		{"apiVersion: example.com/v1\nkind: PodTemplate\n", "containers/deep@9"},
		{"apiVersion: batch/v1beta1\nkind: CronJob\nspec:\n  jobTemplate:\n    spec:\n      template:\n        spec:\n          containers:\n          - name: job\n", "containers/job@9"},
	} {
		src := c.head
		if !strings.Contains(src, "spec:") {
			src += both
		}
		if got := containers(parse(t, src)); got != c.want {
			t.Errorf("%q: Of = %q, want %q", c.head, got, c.want)
		}
	}
	for apiVersion, want := range map[string]string{"v1": "", "apps/v1": "apps", "": "", "a/b/c": "a"} {
		if got := apiGroup(apiVersion); got != want {
			t.Errorf("apiGroup(%q) = %q, want %q", apiVersion, got, want)
		}
	}
}

// An object with no pod spec, or one whose steps are not mappings, has no
// containers; an item that is not a mapping is passed over, and a
// container with no name, or a name that is not a scalar, has the name "".
// Planted breaks: mapping's shape test of a step dropped, Of keeping a
// scalar item, text reading a mapping's name.
func TestOfPassesOverWhatIsNoContainer(t *testing.T) {
	for _, src := range []string{
		"kind: Service\nspec:\n  ports: []\n",
		"kind: Deployment\nspec: 3\n",
		"kind: Deployment\nspec:\n  template: [a]\n",
		"kind: Deployment\nspec:\n  template:\n    spec: x\n",
		"kind: Pod\nspec:\n  containers: {a: b}\n",
		"[1, 2]\n",
		"x\n",
	} {
		obj := parse(t, src)
		if got := Of(obj); got != nil {
			t.Errorf("%q: Of = %v, want none", src, got)
		}
	}
	if PodSpec(parse(t, "kind: Deployment\nspec: 3\n")) != nil || PodSpec(parse(t, "kind: Pod\n")) != nil {
		t.Error("PodSpec found a pod spec where the steps are no mapping")
	}
	if PodSpec(nil) != nil || Of(nil) != nil {
		t.Error("a nil object has a pod spec")
	}
	got := containers(parse(t, "kind: Pod\nspec:\n  containers:\n  - x\n  - image: a\n  - name: [n]\n  - name: b\n"))
	if want := "containers/@5 containers/@6 containers/b@7"; got != want {
		t.Errorf("Of = %q, want %q", got, want)
	}
}

// A List has no pod spec, so Of finds no container in one that writes
// spec.template.spec beside its items: kubectl applies the items alone. A
// kind that ends in List with no items sequence is read as any other kind.
// Planted break: PodSpec without the List check.
func TestOfFindsNoContainerInAList(t *testing.T) {
	stray := "spec:\n  template:\n    spec:\n      containers:\n      - name: stray\n"
	for _, head := range []string{"kind: List\nitems: []\n", "apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- kind: Pod\n"} {
		obj := parse(t, head+stray)
		if got := Of(obj); got != nil {
			t.Errorf("%q: Of = %v, want none", head, containers(obj))
		}
		if PodSpec(obj) != nil {
			t.Errorf("%q: a List has a pod spec", head)
		}
	}
	if got := containers(parse(t, "kind: FooList\n"+stray)); got != "containers/stray@6" {
		t.Errorf("a kind ending in List with no items: Of = %q, want containers/stray@6", got)
	}
}

// Every container Of returns is the item's own mapping, so a reader
// selects its keys from it.
func TestOfHandsTheContainersMapping(t *testing.T) {
	cs := Of(parse(t, "kind: Pod\nspec:\n  containers:\n  - name: a\n    image: x:1\n"))
	if len(cs) != 1 || cs[0].Node.Field["image"].Text != "x:1" || cs[0].Group != Regular {
		t.Fatalf("Of = %+v", cs)
	}
}

// Group.Key names each group as a pod spec writes it.
func TestGroupKey(t *testing.T) {
	for g, want := range map[Group]string{Regular: "containers", Init: "initContainers", Ephemeral: "ephemeralContainers"} {
		if got := g.Key(); got != want {
			t.Errorf("Key(%d) = %q, want %q", g, got, want)
		}
	}
}

// Expands holds where the kubelet changes the text and not where it
// keeps it, the cases its expansion package tests. Planted breaks: the $$
// case dropped, a $( with no ) taken as a reference, $() taken as one,
// the scan stopped at the first $( with no ).
func TestExpands(t *testing.T) {
	for text, want := range map[string]bool{
		"":             false,
		"plain":        false,
		"$":            false,
		"a$":           false,
		"$a":           false,
		"$(":           false,
		"$(a":          false,
		"$()":          false,
		"$()$(":        false,
		"$(a)":         true,
		"x$(VAR_1)y":   true,
		"$$":           true,
		"$$(a)":        true,
		"a$(b $$":      true,
		"$()$(b)":      true,
		"${HOME}":      false,
		"echo $HOME":   false,
		"$(a b c) end": true,
	} {
		if got := Expands(text); got != want {
			t.Errorf("Expands(%q) = %v, want %v", text, got, want)
		}
		if got := expand(text) != text; got != want {
			t.Errorf("the kubelet's expansion of %q changes it: %v, want %v", text, got, want)
		}
	}
}

// JSON takes a name that ends in .json once a template suffix comes off,
// and reads every other name as YAML. Planted breaks: the template suffix
// left on, the comparison made without case.
func TestJSONByName(t *testing.T) {
	for file, want := range map[string]bool{
		"deploy.json":         true,
		"a/b/deploy.json":     true,
		"deploy.json.j2":      true,
		"deploy.json.tmpl":    true,
		"deploy.yaml":         false,
		"deploy.yml":          false,
		"deploy.yaml.j2":      false,
		"deploy.JSON":         false,
		"deploy.json5":        false,
		"json":                false,
		"deploy.json.d/x.yml": false,
	} {
		if got := JSON(file); got != want {
			t.Errorf("JSON(%q) = %v, want %v", file, got, want)
		}
	}
}

// objectKinds is the kind and line of each object Objects returns, as one
// line.
func objectKinds(objs []*core.Node) string {
	var parts []string
	for _, o := range objs {
		parts = append(parts, fmt.Sprintf("%s@%d", text(o, "kind"), o.Line))
	}
	return strings.Join(parts, " ")
}

// Objects is each document that is a mapping, and after a List its items,
// nested Lists too, in the file's order. A kind that does not end in List,
// and a List whose items are no sequence, hold no objects. Planted breaks:
// the items not read, a nested List's items not read, the List left out
// of the result, the suffix test dropped.
func TestObjectsWalksDocumentsAndListItems(t *testing.T) {
	docs, err := yaml.Parse([]byte(`kind: Pod
---
- not an object
---
kind: List
items:
- kind: Service
- plain
- kind: DeploymentList
  items:
  - kind: Deployment
- kind: ConfigMap
---
kind: Secret
items:
- kind: Pod
---
kind: PodList
items: {kind: Pod}
`))
	if err != nil {
		t.Fatal(err)
	}
	want := "Pod@1 List@5 Service@7 DeploymentList@9 Deployment@11 ConfigMap@12 Secret@14 PodList@18"
	if got := objectKinds(Objects(docs)); got != want {
		t.Errorf("Objects = %q, want %q", got, want)
	}
	if got := Objects(nil); got != nil {
		t.Errorf("Objects(nil) = %v", got)
	}
}

// Origin names the object by its kind, its namespace and its name, and the
// container by its group and its name; a kind that is no identifier is
// quoted, and an object with no kind or no name is named by what it has.
// Planted breaks: the namespace written without a name; the group's name
// left out; an identifier of 64 bytes written bare.
func TestOrigin(t *testing.T) {
	for src, want := range map[string]string{
		"kind: Deployment\nmetadata: {name: api, namespace: prod}\nspec: {template: {spec: {initContainers: [{name: c}]}}}": `Deployment "prod/api" init container "c"`,
		"kind: Pod\nmetadata: {namespace: prod}\nspec: {ephemeralContainers: [{name: c}]}":                                  `Pod ephemeral container "c"`,
		"metadata: {name: x}\nspec: {template: {spec: {containers: [{name: c}]}}}":                                          `object "x" container "c"`,
		"kind: " + strings.Repeat("P", 64) + "\nspec: {template: {spec: {containers: [{name: c}]}}}":                        `"` + strings.Repeat("P", 64) + `" container "c"`,
		"kind: Pod\nmetadata: [x]\nspec: {containers: [{}]}":                                                                `Pod container ""`,
	} {
		obj := parse(t, src)
		cs := Of(obj)
		if len(cs) != 1 {
			t.Fatalf("%q: %d containers", src, len(cs))
		}
		if got := Origin(obj, cs[0]); got != want {
			t.Errorf("%q:\ngot  %s\nwant %s", src, got, want)
		}
	}
}

// Hidden refuses a document, a List's items or a List's item under a tag
// errata does not know that is no mapping, and a List's tagged items that
// hold no item, naming the first such node; a tagged mapping, a List's
// tagged items that hold a mapping, and a plain node that is no object
// pass. So does an object of a computed kind with no items, while one that
// holds items refuses, the kind under a tag or the whole object; its
// apiVersion does not make it a List. Planted breaks: hiddenIn passing over
// a computed kind; kindComputed leaving out the object's own mark;
// opaque taking a tagged mapping; hiddenItem passing
// over tagged items that hold no item, or that are no sequence, or an item
// that is opaque; hidden passing over a document.
func TestHiddenRefusesATaggedNodeThatIsNoObject(t *testing.T) {
	for src, want := range map[string]string{
		"kind: Pod\n--- !Include pods.yaml\n":               `the value "pods.yaml" at line 2 is a node the file only computes`,
		"--- !Foo [a]\n":                                    "a sequence at line 1 is a node the file only computes",
		"kind: List\nitems: !Include pods.yaml\n":           `the value "pods.yaml" at line 2`,
		"kind: List\nitems: !Foo {a: 1}\n":                  "a mapping at line 2",
		"kind: List\nitems: !Foo []\n":                      "a sequence at line 2",
		"kind: PodList\nitems:\n- kind: Pod\n- !Inc p\n":    `the value "p" at line 4`,
		"--- !Foo\nkind: Pod\n":                             "",
		"kind: List\nitems: !Foo\n- kind: Pod\n":            "",
		"- plain\n---\nkind: List\nitems: plain\n":          "",
		"kind: Pod\nitems: !Foo x\n":                        "",
		"kind: !Ref K\nitems: []\n":                         "the object at line 1 holds items, but the file only computes its kind",
		"kind: !Ref PodList\nitems:\n- kind: Pod\n":         "the object at line 1 holds items",
		"--- !Foo\nkind: List\nitems: []\n":                 "the object at line 1 holds items",
		"kind: List\nitems:\n- {kind: !Ref K, items: []}\n": "the object at line 3 holds items",
		"kind: !Ref K\nspec: {}\n":                          "",
		"--- !Foo\nitems: []\n":                             "the object at line 1 holds items",
		"apiVersion: !Ref v\nkind: Pod\nitems: []\n":        "",
	} {
		docs, err := yaml.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		err = Hidden(docs)
		if want == "" && err != nil || want != "" && (err == nil || !strings.HasPrefix(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
}

// An object whose kind or apiVersion the file only computes, under its own
// tag or the object's, may have its pod spec at the place of any kind's, so
// Uncertain refuses one that holds containers or volumes at any of them,
// naming the first. A literal kind, and a computed kind with neither, pass.
// Planted breaks: computed leaving out the apiVersion; kindComputed leaving
// out the object's own mark; guessed taking every mapping on the way, or
// leaving the volumes out.
func TestComputedKindLeavesThePodSpecInDoubt(t *testing.T) {
	for src, want := range map[string]string{
		"apiVersion: !Ref v\nkind: CronJob\nspec: {template: {spec: {volumes: []}}}\n":                           "holds containers or volumes at spec.template.spec,",
		"kind: !Ref K\nspec: {containers: []}\n":                                                                 "holds containers or volumes at spec,",
		"kind: !Ref K\nspec: {template: {spec: {initContainers: []}}}\n":                                         "holds containers or volumes at spec.template.spec,",
		"apiVersion: !Ref v\nkind: CronJob\nspec: {jobTemplate: {spec: {template: {spec: {containers: []}}}}}\n": "holds containers or volumes at spec.jobTemplate.spec.template.spec,",
		"--- !Foo\nkind: Pod\ntemplate: {spec: {ephemeralContainers: []}}\nspec: {containers: []}\n":             "holds containers or volumes at spec,",
		"--- !Foo\nspec: {containers: []}\n":                                                                     "the object at line 1 holds containers or volumes at spec,",
		"kind: !Ref K\nspec: {template: {}}\n":                                                                   "",
		"kind: Pod\nspec: {containers: []}\n":                                                                    "",
	} {
		err := Uncertain(parse(t, src), Containers)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
}

// PodSpecs is PodSpec's one mapping for an object of a literal kind, and
// none for a List. For an object whose kind or apiVersion the file only
// computes it is the mapping at the place of every kind's pod spec that the
// object holds, in specPaths' order, since the program that loads the file
// may make it any of those kinds. Planted breaks: PodSpecs taking PodSpec's
// one place whatever the kind (the k8s rows witness the same break).
func TestPodSpecsOfAComputedKind(t *testing.T) {
	cronJob := "spec: {jobTemplate: {spec: {template: {spec: {}}}}, template: {spec: {}}}\n"
	for _, c := range []struct {
		src  string
		want []string
	}{
		{"kind: Pod\nspec: {template: {spec: {}}}\n", []string{"spec"}},
		{"apiVersion: batch/v1\nkind: CronJob\n" + cronJob, []string{"spec.jobTemplate.spec.template.spec"}},
		{"kind: List\nitems: []\nspec: {}\n", nil},
		{"kind: !Ref K\nspec: {}\n", []string{"spec"}},
		{"apiVersion: !Ref v\nkind: CronJob\n" + cronJob, []string{"spec", "spec.jobTemplate.spec.template.spec", "spec.template.spec"}},
		{"--- !Foo\ntemplate: {spec: {}}\nspec: {template: {spec: {}}}\n", []string{"spec", "template.spec", "spec.template.spec"}},
	} {
		obj := parse(t, c.src)
		var want []*core.Node
		for _, p := range c.want {
			want = append(want, mapping(obj, strings.Split(p, ".")...))
		}
		if got := PodSpecs(obj); !slices.Equal(got, want) || slices.Contains(want, nil) {
			t.Errorf("%q: got %d mappings, want those at %q", c.src, len(got), c.want)
		}
	}
}

// Parse reads a name that ends in .json, a template suffix off, as JSON
// and any other as YAML, holds either to the node limit, and names the
// file in a parse error. Planted breaks: the JSON branch dropped, which
// refuses JSON's escape \/, the node limit not checked in either branch,
// the file left out of the error.
func TestParse(t *testing.T) {
	ps := core.Parsers{JSON: ejson.Parse, YAML: func(d []byte, n int) ([]*core.Node, int, error) { return yaml.ParseNoted(d, n, nil) }}
	parsed := func(file, data string, limit int64) string {
		docs, err := Parse(core.Source{File: file, Limit: limit}, ps, []byte(data), &core.Spent{})
		if err != nil {
			return err.Error()
		}
		return docs[0].Field["a"].Text
	}
	for _, c := range []struct {
		file, data string
		limit      int64
		want       string
	}{
		{"a.json", `{"a": "b\/c"}`, 1 << 20, "b/c"},
		{"a.json.j2", `{"a": "b\/c"}`, 1 << 20, "b/c"},
		{"a.yaml", "a: b\n", 1 << 20, "b"},
		{"a.yaml", "a: [", 1 << 20, "a.yaml: "},
		{"a.json", `{"a": "b"`, 1 << 20, "a.json: "},
		{"a.json", `{"a": [1,1,1,1,1,1,1,1,1,1]}`, 8, "a.json: the file can hold up to"},
		{"a.yaml", "a: [1,1,1,1,1,1,1,1,1,1]\n", 8, "a.yaml: the file can hold up to"},
	} {
		if got := parsed(c.file, c.data, c.limit); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %q: got %q, want %q", c.file, c.data, got, c.want)
		}
	}
}

// MarkTemplated marks a value of a template file that holds the engine's
// tags or stands inside one of its blocks, and leaves the others and every
// value of any other file as they are. Planted breaks: the blocks not
// asked, the tags not asked, a mark the value had dropped.
func TestMarkTemplated(t *testing.T) {
	data := []byte("a: '{{ x }}'\n{% if c %}\nb: y\n{% endif %}\nc: z\nd: w\n")
	vs := func() []check.Value {
		return []check.Value{{Text: "{{ x }}", At: check.Location{Line: 1}}, {Text: "y", At: check.Location{Line: 3}},
			{Text: "z", At: check.Location{Line: 5}}, {Text: "w", At: check.Location{Line: 6}, NotLiteral: true}}
	}
	for file, want := range map[string]string{"a.yaml.j2": "true true false true", "a.yaml": "false false false true"} {
		got, err := MarkTemplated(file, data, vs())
		var marks []string
		for _, v := range got {
			marks = append(marks, strconv.FormatBool(v.NotLiteral))
		}
		if err != nil || strings.Join(marks, " ") != want {
			t.Errorf("%s: got %v, %v; want %s", file, marks, err, want)
		}
	}
}

// A node the file only computes that is no mapping, on the way to an
// object's pod spec, or a computed list of containers or volumes that is no
// sequence or holds no item, or an item of one that is no mapping, may hold
// containers Of would pass over as absent, so HiddenSpec refuses it and
// Uncertain does too. For a built-in kind whose steps the API server
// requires, so does a tagged mapping that lacks the next step or a tagged
// pod spec that lacks its containers. A kind outside that table, such as a
// Service, a custom resource, a ReplicationController or a Deployment of
// no group, may have no pod spec, so its tagged spec passes and only
// spec.template on refuses. A tagged mapping that holds the next step, a
// tagged list with items, a computed node beside the pod spec, and a List
// pass. An object whose kind the file only computes is tested on every
// kind's steps. Planted breaks: along taking a tagged mapping as hidden,
// or leaving out the steps above the pod spec, or refusing a tagged spec of
// a kind outside the table; step not refusing a tagged mapping that lacks
// the next step; hiddenOnPath not refusing a tagged pod spec with no
// containers; specPath leaving out a kind's group; hiddenList passing over a
// tagged list that is no sequence, or empty, or an item that is opaque;
// HiddenSpec walking PodSpec's steps alone for a computed kind; Uncertain
// not calling it.
func TestHiddenSpecRefusesAComputedPodSpec(t *testing.T) {
	const apps, batch = "apiVersion: apps/v1\n", "apiVersion: batch/v1\n"
	for src, want := range map[string]string{
		apps + "kind: Deployment\nspec: !Ref s\n":                                             `holds the value "s" at spec (line 3), a node the file only computes`,
		apps + "kind: Deployment\nspec:\n  template: !Include t.yaml\n":                       `holds the value "t.yaml" at spec.template (line 4)`,
		apps + "kind: StatefulSet\nspec: {template: {spec: !Ref p}}\n":                        `at spec.template.spec (line 3)`,
		"kind: Pod\nspec: !Ref p\n":                                                           `at spec (line 2)`,
		"kind: PodTemplate\ntemplate: !Ref t\n":                                               `at template (line 2)`,
		batch + "kind: CronJob\nspec: {jobTemplate: !Ref j}\n":                                `at spec.jobTemplate (line 3)`,
		batch + "kind: CronJob\nspec: {jobTemplate: {spec: !Ref j}}\n":                        `at spec.jobTemplate.spec (line 3)`,
		batch + "kind: CronJob\nspec: {jobTemplate: {spec: {template: !Ref j}}}\n":            `at spec.jobTemplate.spec.template (line 3)`,
		batch + "kind: Job\nspec: !Ref s\n":                                                   `at spec (line 3)`,
		apps + "kind: DaemonSet\nspec: !Ref s\n":                                              `at spec (line 3)`,
		apps + "kind: ReplicaSet\nspec: !Ref s\n":                                             `at spec (line 3)`,
		"kind: Pod\nspec: {containers: !Ref c}\n":                                             `holds the value "c" at spec.containers (line 2)`,
		"kind: Pod\nspec: {initContainers: !Foo {}}\n":                                        `holds a mapping at spec.initContainers`,
		"kind: Pod\nspec: {volumes: !Foo []}\n":                                               `holds a sequence at spec.volumes`,
		"kind: Pod\nspec:\n  containers:\n  - {name: a}\n  - !Include c.yaml\n":               `holds the value "c.yaml" at spec.containers (line 5)`,
		"kind: !Ref K\nspec: !Ref s\n":                                                        `at spec (line 2)`,
		"kind: !Ref K\ntemplate: !Ref t\n":                                                    `at template (line 2)`,
		"apiVersion: !Ref v\nkind: Service\nspec: !Ref s\n":                                   `at spec (line 3)`,
		apps + "kind: Deployment\nspec: !Foo {replicas: 1}\n":                                 `holds a mapping at spec (line 3) that the file only computes and that writes no template, which a Deployment must have`,
		apps + "kind: Deployment\nspec: !Foo {template: {metadata: {}}}\n":                    `holds a mapping at spec.template (line 3) that the file only computes and that writes no spec, which a Deployment`,
		apps + "kind: Deployment\nspec: !Foo {template: {spec: {hostname: a}}}\n":             `holds a mapping at spec.template.spec (line 3) that the file only computes and that writes no containers`,
		batch + "kind: CronJob\nspec:\n  jobTemplate: !Foo {metadata: {}}\n":                  `holds a mapping at spec.jobTemplate (line 4) that the file only computes and that writes no spec, which a CronJob`,
		"kind: Pod\nspec: !Foo {hostname: a}\n":                                               `holds a mapping at spec (line 2) that the file only computes and that writes no containers, which a Pod`,
		"kind: PodTemplate\ntemplate: !Foo {}\n":                                              `holds a mapping at template (line 2) that the file only computes and that writes no spec`,
		"kind: Service\nspec: !Ref s\n":                                                       "",
		"apiVersion: cert-manager.io/v1\nkind: Certificate\nspec: !Ref s\n":                   "",
		"apiVersion: argoproj.io/v1alpha1\nkind: Rollout\nspec: !Ref s\n":                     "",
		"apiVersion: argoproj.io/v1alpha1\nkind: Rollout\nspec: !Foo {replicas: 1}\n":         "",
		"apiVersion: argoproj.io/v1alpha1\nkind: Rollout\nspec: {template: !Ref t}\n":         `at spec.template (line 3)`,
		"apiVersion: v1\nkind: ReplicationController\nspec: !Foo {replicas: 1}\n":             "",
		"apiVersion: v1\nkind: ReplicationController\nspec: {template: {spec: !Ref p}}\n":     `at spec.template.spec (line 3)`,
		"apiVersion: example.com/v1\nkind: Deployment\nspec: !Foo {replicas: 1}\n":            "",
		"kind: Deployment\nspec: !Foo {replicas: 1}\n":                                        "",
		apps + "kind: Deployment\nspec: !Foo {template: {spec: {containers: [{name: a}]}}}\n": "",
		"kind: Pod\nspec: {containers: !Foo [{name: a}]}\n":                                   "",
		"kind: Pod\nspec: {containers: [{name: a}], hostname: !Ref h}\n":                      "",
		"kind: Pod\nmetadata: !Ref m\nspec: {containers: []}\n":                               "",
		apps + "kind: Deployment\nspec: {replicas: !Ref r, template: {spec: {}}}\n":           "",
		"kind: List\nspec: !Ref s\nitems: []\n":                                               "",
		"kind: ConfigMap\ndata: !Ref d\n":                                                     "",
	} {
		obj := parse(t, src)
		for name, err := range map[string]error{"HiddenSpec": HiddenSpec(obj, Containers|Volumes), "Uncertain": Uncertain(obj, Containers|Volumes)} {
			if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "the object at line 1 ")) {
				t.Errorf("%s %q: %v, want %q", name, src, err, want)
			}
		}
	}
}

// HiddenSpec and Uncertain check only the lists of the pod spec the reader
// reads: a computed volumes list hides no container, and computed
// containers hide no volume. The steps above the pod spec are checked
// whatever the lists. Planted breaks: Lists.keys giving every list, or
// leaving one out.
func TestHiddenSpecChecksTheListsItReads(t *testing.T) {
	for _, c := range []struct {
		src  string
		read Lists
		want string
	}{
		{"kind: Pod\nspec: {containers: [{name: a}], volumes: !Ref v}\n", Containers, ""},
		{"kind: Pod\nspec: {containers: [{name: a}], volumes: !Ref v}\n", Volumes, `holds the value "v" at spec.volumes`},
		{"kind: Pod\nspec: {containers: [], initContainers: !Ref c, volumes: []}\n", Volumes, ""},
		{"kind: Pod\nspec: {containers: [], initContainers: !Ref c, volumes: []}\n", Containers, `at spec.initContainers`},
		{"kind: Pod\nspec: {containers: [], ephemeralContainers: !Ref c}\n", Containers, `at spec.ephemeralContainers`},
		{"kind: Pod\nspec: {containers: [], volumes: [!Include v.yaml]}\n", Containers | Volumes, `holds the value "v.yaml" at spec.volumes`},
		{"kind: Pod\nspec: !Ref s\n", Volumes, `at spec (line 2)`},
	} {
		obj := parse(t, c.src)
		for name, err := range map[string]error{"HiddenSpec": HiddenSpec(obj, c.read), "Uncertain": Uncertain(obj, c.read)} {
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("%s %q, lists %d: %v, want %q", name, c.src, c.read, err, c.want)
			}
		}
	}
}
