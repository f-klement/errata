package k8s

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// A scalar under a tag errata does not know is not literal, at its line, in
// a container's field, a port and an object's own path; its neighbours
// untagged, or under !!str, read literal. Planted break: the yaml walker's
// unknownTag always false.
func TestK8sUnknownTagIsNotLiteral(t *testing.T) {
	files := map[string]string{"m.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  replicas: !Ref Replicas
  template:
    spec:
      containers:
      - name: api
        image: !Sub "${Repo}:1"
        ports: [{name: http, containerPort: !!str 8080}]
`}
	obj := Object{Kind: "Deployment", Name: "api"}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Object: obj, Path: "spec.replicas"}, "Replicas!@5"},
		{Spec{Object: obj, Container: "api", Path: "image"}, "${Repo}:1!@10"},
		{Spec{Object: obj, Container: "api", Path: "ports[0].containerPort"}, "8080@11"},
		{Spec{Object: obj, Path: "metadata.name"}, "api@3"},
	} {
		if got := run(t, files, c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.s.Path, got, c.want)
		}
	}
}

// A scalar below a mapping or a sequence under a tag errata does not know,
// such as !If, is not literal. An object chosen by a field the file only
// computes, its kind or the apiVersion, name or namespace the selector
// names, may not be the object the tool that fills the tag in reads, so
// every value read from it is not literal; so is one read from a container,
// a port or a volume chosen by such a name. A tagged field the selector
// does not choose by changes nothing. Planted breaks: Object.computed
// always false, or reading each field whether the selector names it or not;
// namedComputed always false; rootsOf dropping a container's mark when the
// spec names a port.
func TestK8sChosenByAComputedFieldIsNotLiteral(t *testing.T) {
	doc := func(kind, api, name, ns, container, port string) string {
		return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata: {name: " + name + ", namespace: " + ns + "}\nspec:\n  containers:\n  - name: " + container +
			"\n    image: nginx\n    args: !If [a, b]\n    ports: [{name: " + port + ", containerPort: 80}]\n  volumes: [{name: " + port + ", hostPath: {path: /x}}]\n"
	}
	plain := doc("Pod", "v1", "api", "ns", "web", "http")
	for _, c := range []struct {
		name, data string
		s          Spec
		want       string
	}{
		{"!If", plain, Spec{Object: Object{Kind: "Pod"}, Container: "web", Path: "args[1]"}, "b!@8"},
		{"plain", plain, Spec{Object: Object{Kind: "Pod", Name: "api"}, Container: "web", Path: "image"}, "nginx@7"},
		{"kind", doc("!Ref Pod", "v1", "api", "ns", "web", "http"), Spec{Object: Object{Kind: "Pod"}, Path: "metadata.name"}, "api!@3"},
		{"apiVersion", doc("Pod", "!Ref v1", "api", "ns", "web", "http"), Spec{Object: Object{Kind: "Pod", APIVersion: "v1"}, Path: "kind"}, "Pod!@2"},
		{"apiVersion not chosen by", doc("Pod", "!Ref v1", "api", "ns", "web", "http"), Spec{Object: Object{Kind: "Pod"}, Path: "kind"}, "Pod@2"},
		{"name", doc("Pod", "v1", "!Ref api", "ns", "web", "http"), Spec{Object: Object{Kind: "Pod", Name: "api"}, Path: "kind"}, "Pod!@2"},
		{"name not chosen by", doc("Pod", "v1", "!Ref api", "ns", "web", "http"), Spec{Object: Object{Kind: "Pod"}, Path: "kind"}, "Pod@2"},
		{"namespace", doc("Pod", "v1", "api", "!Ref ns", "web", "http"), Spec{Object: Object{Kind: "Pod", Namespace: "ns"}, Path: "kind"}, "Pod!@2"},
		{"namespace not chosen by", doc("Pod", "v1", "api", "!Ref ns", "web", "http"), Spec{Object: Object{Kind: "Pod"}, Path: "kind"}, "Pod@2"},
		{"container", doc("Pod", "v1", "api", "ns", "!Ref web", "http"), Spec{Object: Object{Kind: "Pod"}, Container: "web", Path: "image"}, "nginx!@7"},
		{"container, then a port", doc("Pod", "v1", "api", "ns", "!Ref web", "http"), Spec{Object: Object{Kind: "Pod"}, Container: "web", Port: "http", Path: "containerPort"}, "80!@9"},
		{"port", doc("Pod", "v1", "api", "ns", "web", "!Ref http"), Spec{Object: Object{Kind: "Pod"}, Container: "web", Port: "http", Path: "containerPort"}, "80!@9"},
		{"volume", doc("Pod", "v1", "api", "ns", "web", "!Ref http"), Spec{Object: Object{Kind: "Pod"}, Volume: "http", Path: "hostPath.path"}, "/x!@10"},
	} {
		if got := run(t, map[string]string{"m.yaml": c.data}, c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// An object whose kind, apiVersion, name or namespace the file only
// computes may be the object the selector names once the program that loads
// the file fills the tag in, whatever text the tag holds, so it is read, not
// literal, rather than passed over for a literal one beside it; so is one
// whose metadata or whole object is computed, where a name it lacks
// refuses. A literal field that differs still passes the object over.
// Planted breaks: matches comparing the text alone; fields leaving out the
// mark of the metadata or of the object; chosenBy dropping its holder's
// mark.
func TestK8sComputedFieldMayMatchAnother(t *testing.T) {
	pod := "apiVersion: v1\nkind: Pod\nmetadata: {name: api, namespace: ns}\n---\n"
	for _, c := range []struct {
		name, data string
		o          Object
		want       string
	}{
		{"kind", pod + "apiVersion: v1\nkind: !Ref Job\nmetadata: {name: db}\n", Object{Kind: "Pod"}, "api!@3 db!@7"},
		{"apiVersion", pod + "apiVersion: !Ref v2\nkind: Pod\nmetadata: {name: db}\n", Object{Kind: "Pod", APIVersion: "v1"}, "api!@3 db!@7"},
		{"name", pod + "kind: Pod\nmetadata: {name: !Ref db}\n", Object{Kind: "Pod", Name: "api"}, "api!@3 db!@6"},
		{"namespace", pod + "kind: Pod\nmetadata: {name: db, namespace: !Ref x}\n", Object{Kind: "Pod", Namespace: "ns"}, "api!@3 db!@6"},
		{"a tagged object with no kind", pod + "--- !Foo\nmetadata: {name: db}\n", Object{Kind: "Pod"}, "api!@3 db!@6"},
		{"a tagged object with no apiVersion", pod + "--- !Foo\nkind: Pod\nmetadata: {name: db}\n", Object{Kind: "Pod", APIVersion: "v1"}, "api!@3 db!@7"},
		{"a literal kind that differs", pod + "kind: Job\nmetadata: {name: !Ref db}\n", Object{Kind: "Pod"}, "api@3"},
	} {
		if got := run(t, map[string]string{"m.yaml": c.data}, Spec{Object: c.o, Path: "metadata.name"}); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct{ name, data, want string }{
		{"metadata", pod + "kind: Pod\nmetadata: !Ref m\n", `the path selects nothing in the value "m" at line 6, a node`},
		{"a tagged object with no metadata", pod + "--- !Foo\nkind: Pod\n", `the path selects nothing in a mapping at line 5, a node`},
	} {
		s := Spec{File: "m.yaml", Object: Object{Kind: "Pod", Name: "api"}, Path: "metadata.name"}
		_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, map[string]string{"m.yaml": c.data}))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", c.name, err, c.want)
		}
	}
}

// A document, a List's item or a List's items under a tag errata does not
// know that errata cannot read as an object refuses, in a file of a set
// too: the program that loads the file may make an object of it that the
// selector chooses, so skipping it would leave a value out. A tagged
// mapping is read, not literal, and a List's tagged items that hold a
// mapping read as ever. Planted breaks: FromShared not calling
// workload.Hidden; and in workload, opaque taking a tagged mapping;
// hiddenItem passing over tagged items that hold no item, or that are no
// sequence, or an item that is opaque; hidden passing over a document.
func TestK8sTaggedNodeThatIsNoObjectRefuses(t *testing.T) {
	pod := "apiVersion: v1\nkind: Pod\nmetadata: {name: api}\nspec: {}\n"
	for _, c := range []struct{ name, data, want string }{
		{"a document", pod + "--- !Include pods.yaml\n", `the value "pods.yaml" at line 5 is a node the file only computes`},
		{"a sequence document", pod + "--- !Foo [a]\n", `a sequence at line 5 is a node the file only computes`},
		{"a List's items", "kind: List\nitems: !Include pods.yaml\n", `the value "pods.yaml" at line 2 is a node`},
		{"a List's empty items", "kind: List\nitems: !Foo []\n", `a sequence at line 2 is a node`},
		{"a List's item", "kind: List\nitems:\n- !Include pod.yaml\n", `the value "pod.yaml" at line 3 is a node`},
	} {
		for _, files := range [][]string{nil, {"*.yaml"}} {
			s := Spec{Object: Object{Kind: "Pod"}, Files: files, Path: "metadata.name"}
			if files == nil {
				s.File = "m.yaml"
			}
			_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, map[string]string{"m.yaml": c.data}))
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "m.yaml: ") {
				t.Errorf("%s, files %v: %v, want an error containing %q", c.name, files, err, c.want)
			}
		}
	}
	for name, data := range map[string]string{
		"a tagged document":     "--- !Foo\n" + pod,
		"a List's tagged items": "kind: List\nitems: !Foo\n- " + "{apiVersion: v1, kind: Pod, metadata: {name: api}}\n",
	} {
		if got := run(t, map[string]string{"m.yaml": data}, Spec{Object: Object{Kind: "Pod"}, Path: "metadata.name"}); !strings.HasPrefix(got, "api!@") {
			t.Errorf("%s: got %q, want api not literal", name, got)
		}
	}
}

// An object whose kind or apiVersion the file only computes may be any
// kind once the program that loads the file fills the tag in, so its shape
// is no guide: one that holds items may be a List whose items apply after
// the object beside it, and its containers may sit where another kind's pod
// spec does. Each refuses rather than read by the tag's text, which passed
// the List's item over or read it literal, and named a container the object
// holds as missing; so does a volume at the place of another kind's pod
// spec. Planted breaks: roots not calling workload.Uncertain; Hidden passing
// over a computed kind that holds items; Uncertain leaving volumes out.
func TestK8sComputedKindLeavesItsShapeInDoubt(t *testing.T) {
	pod := "kind: Pod\nmetadata: {name: web, labels: {app: a}}\n---\n"
	list := func(kind string) string {
		return pod + "kind: " + kind + "\nitems:\n- kind: Pod\n  metadata: {name: web, labels: {app: b}}\n"
	}
	shaped := func(kind, spec string) string {
		return "kind: Pod\nmetadata: {name: web}\nspec: {containers: [{name: c, image: x}]}\n---\nkind: " + kind + "\nmetadata: {name: web}\n" + spec
	}
	web := Object{Kind: "Pod", Name: "web"}
	for _, c := range []struct {
		name, data string
		s          Spec
		want       string
	}{
		{"a List", list("!Ref K"), Spec{Object: web, Path: "metadata.labels.app"}, "the object at line 4 holds items, but the file only computes its kind"},
		{"a PodList", list("!Ref PodList"), Spec{Object: web, Path: "metadata.labels.app"}, "the object at line 4 holds items"},
		{"a Pod's containers", shaped("!Ref K", "spec: {containers: [{name: c, image: z}]}\n"), Spec{Object: Object{Kind: "Pod"}, Container: "c", Path: "image"}, "the object at line 5 holds containers or volumes at spec, but the file only computes its kind or apiVersion"},
		{"a Deployment's containers", shaped("!Ref K", "spec: {template: {spec: {containers: [{name: c, image: z}]}}}\n"), Spec{Object: Object{Kind: "Pod"}, Container: "c", Path: "image"}, "holds containers or volumes at spec.template.spec,"},
		{"a volume at another kind's place", "apiVersion: !Ref v1\nkind: CronJob\nspec: {template: {spec: {volumes: [{name: v, hostPath: {path: /x}}]}}}\n", Spec{Object: Object{Kind: "CronJob"}, Volume: "v", Path: "hostPath.path"}, "the object at line 1 holds containers or volumes at spec.template.spec,"},
		{"a volume", "kind: Pod\napiVersion: !Ref v\nspec: {volumes: [{name: v}], containers: []}\n", Spec{Object: Object{Kind: "Pod"}, Volume: "v", Path: "name"}, "the object at line 1 holds containers or volumes at spec,"},
	} {
		s := c.s
		s.File = "m.yaml"
		_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, map[string]string{"m.yaml": c.data}))
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "has no container") {
			t.Errorf("%s: %v, want an error containing %q", c.name, err, c.want)
		}
	}
}

// The kubelet expands $(X) in an object whose kind or apiVersion the file
// only computes at whichever place its kind puts the pod spec, so a path
// read straight through such an object finds $(X) not literal at every
// place, also when the selector does not choose by that field, and through
// a literal List whose item is such an object. A value the kubelet keeps as
// written stays literal. Planted breaks: workload.PodSpecs taking PodSpec's
// one place whatever the kind; leaving out the apiVersion; leaving out the
// kind.
func TestK8sComputedKindMarksEveryPodSpecPlace(t *testing.T) {
	cronJob := "apiVersion: !Ref ApiVersion\nkind: CronJob\nmetadata: {name: c}\nspec:\n  jobTemplate:\n    spec:\n      template:\n        spec:\n" +
		"          containers:\n          - name: c\n            command: [\"$(X)\", plain]\n"
	cronPath := "spec.jobTemplate.spec.template.spec.containers[0].command"
	pod := "apiVersion: !Ref apps/v1\nkind: Pod\nmetadata: {name: web}\nspec:\n  containers:\n  - name: c\n    command: [\"$(X)\"]\n"
	list := func(item string) string {
		return "apiVersion: v1\nkind: List\nmetadata: {name: l}\nitems:\n- " + item +
			"  metadata: {name: p}\n  spec:\n    containers:\n    - name: c\n      command: [\"$(X)\"]\n"
	}
	byKind, byAPI := list("kind: !Ref K\n"), list("apiVersion: !Ref apps/v1\n  kind: Pod\n")
	itemPath := "items[0].spec.containers[0].command[0]"
	for _, c := range []struct {
		name, data string
		s          Spec
		want       string
	}{
		{"a CronJob", cronJob, Spec{Object: Object{Kind: "CronJob"}, Path: cronPath + "[0]"}, "$(X)!@11"},
		{"a CronJob's plain arg", cronJob, Spec{Object: Object{Kind: "CronJob"}, Path: cronPath + "[1]"}, "plain@11"},
		{"a Pod", pod, Spec{Object: Object{Kind: "Pod", Name: "web"}, Path: "spec.containers[0].command[0]"}, "$(X)!@7"},
		{"a List's item by the List's name", byKind, Spec{Object: Object{Kind: "List", Name: "l"}, Path: itemPath}, "$(X)!@10"},
		{"a List's item by kind", byKind, Spec{Object: Object{Kind: "List"}, Path: itemPath}, "$(X)!@10"},
		{"a List's item of computed apiVersion", byAPI, Spec{Object: Object{Kind: "List"}, Path: itemPath}, "$(X)!@11"},
	} {
		if got := run(t, map[string]string{"m.yaml": c.data}, c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A workload whose pod spec, or a step to it, the file only computes, such
// as spec: !Ref s or template: !Include t.yaml, may hold the containers,
// images and volumes errata reads, so each reader of a pod spec refuses it:
// Images, which gave no value and let a rule with allow_empty pass; the
// pins, which left its pins out; and a rule that names a container or a
// volume, which said the object had none. Planted breaks: Images and
// objectPins not calling workload.HiddenSpec; workload.Uncertain not
// calling it.
func TestK8sComputedPodSpecRefuses(t *testing.T) {
	const deploy = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec:\n  template: !Include t.yaml\n"
	const want = `m.yaml: the object at line 1 holds the value "t.yaml" at spec.template (line 5)`
	if _, err := readImages(t, "m.yaml", deploy); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("images: %v, want an error starting %q", err, want)
	}
	if _, err := pinned(t, map[string]string{"m.yaml": deploy}, core.Where{File: "m.yaml"}); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("pins: %v, want an error starting %q", err, want)
	}
	obj := Object{Kind: "Deployment", Name: "api"}
	for _, s := range []Spec{{Object: obj, Container: "api", Path: "image"}, {Object: obj, Volume: "data", Path: "hostPath.path"}} {
		s.File = "m.yaml"
		_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, map[string]string{"m.yaml": deploy}))
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("container %q, volume %q: %v, want an error starting %q", s.Container, s.Volume, err, want)
		}
	}
}

// A computed list of the pod spec that a reader does not read hides
// nothing from it: Images, the pins and a rule that names a container read
// the containers beside a computed volumes, and a rule that names a volume
// alone reads the volumes beside computed init containers. A Service, which
// has no pod spec, may have its spec computed without the Deployment beside
// it reading as unknown. Planted breaks: Images, the pins or roots asking
// workload.HiddenSpec for every list; roots asking for the containers when
// the spec names a volume alone; workload.HiddenSpec refusing a tagged spec
// of a kind with no pod spec.
func TestK8sReadsBesideAListOrSpecItDoesNotRead(t *testing.T) {
	const head = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: prod}\nspec:\n  template:\n    spec:\n"
	const deploy = head + "      containers:\n      - {name: api, image: \"api:1@sha256:aa\"}\n      volumes: !Ref v\n"
	const volume = head + "      initContainers: !Ref c\n      volumes:\n      - {name: data, hostPath: {path: /d}}\n"
	const service = "apiVersion: v1\nkind: Service\nmetadata: {name: api, namespace: prod}\nspec: !Ref s\n---\n" + head + "      containers:\n      - {name: api, image: \"api:1@sha256:aa\"}\n"
	for _, c := range []struct {
		name, data string
		line       int
	}{{"volumes", deploy, 8}, {"a Service", service, 13}} {
		want := fmt.Sprintf(`api:1@sha256:aa@%d [Deployment "prod/api" container "api"]`, c.line)
		if got, err := readImages(t, "m.yaml", c.data); err != nil || got != want {
			t.Errorf("images, %s: %q, %v, want %q", c.name, got, err, want)
		}
		want = fmt.Sprintf("apps/v1 Deployment prod/api containers/api=api:1@sha256:aa@m.yaml:%d", c.line)
		if got, err := pinned(t, map[string]string{"m.yaml": c.data}, core.Where{File: "m.yaml"}); err != nil || got != want {
			t.Errorf("pins, %s: %q, %v, want %q", c.name, got, err, want)
		}
	}
	obj := Object{Kind: "Deployment", Name: "api"}
	for _, c := range []struct {
		data string
		spec Spec
		want string
	}{
		{deploy, Spec{Object: obj, Container: "api", Path: "image"}, "api:1@sha256:aa"},
		{service, Spec{Object: obj, Container: "api", Path: "image"}, "api:1@sha256:aa"},
		{volume, Spec{Object: obj, Volume: "data", Path: "hostPath.path"}, "/d"},
	} {
		c.spec.File = "m.yaml"
		vs, err := extracttest.Run(t, build, c.spec, extracttest.Tracked(t, map[string]string{"m.yaml": c.data}))
		if err != nil || len(vs) != 1 || vs[0].Text != c.want {
			t.Errorf("container %q, volume %q: %v, %v, want %q", c.spec.Container, c.spec.Volume, vs, err, c.want)
		}
	}
}
