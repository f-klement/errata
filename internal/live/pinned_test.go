package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// Digests the tests pin and run: g is the one the manifests pin, x
// another image's, and p one platform's manifest of g's index.
var (
	g = "sha256:" + strings.Repeat("a", 64)
	x = "sha256:" + strings.Repeat("b", 64)
	p = "sha256:" + strings.Repeat("c", 64)
)

// cluster reads the objects of each kind it holds, records each query,
// and answers a kind in gaps with that gap.
type cluster struct {
	byKind  map[string][]provider.Object
	gaps    map[string]string
	queries *[]provider.Query
}

func (cluster) Name() string                        { return "fake" }
func (cluster) Capabilities() provider.Capabilities { return provider.Capabilities{Read: true} }
func (cluster) Render(context.Context, provider.Source) ([]provider.Object, error) {
	return nil, errors.New("no render")
}
func (c cluster) ReadObjects(_ context.Context, q provider.Query) ([]provider.Object, string, error) {
	if c.queries != nil {
		*c.queries = append(*c.queries, q)
	}
	return c.byKind[q.Kind], c.gaps[q.Kind], nil
}

// ctr is one container of a test pod: its group, containers or
// initContainers, name, the image its spec names, and the image and image
// ID its status reports.
type ctr struct{ group, name, spec, status, imageID string }

// podDoc is a running pod of namespace prod named name, controlled by
// owner when it is set, after an owner reference that does not control,
// holding cs.
func podDoc(name string, owner map[string]any, cs ...ctr) provider.Object {
	meta := map[string]any{"name": name, "namespace": "prod"}
	if owner != nil {
		meta["ownerReferences"] = []any{map[string]any{"apiVersion": "v1", "kind": "Other", "name": "x", "controller": false}, owner}
	}
	spec, status := map[string]any{}, map[string]any{"phase": "Running"}
	for _, c := range cs {
		spec[c.group] = append(list(spec[c.group]), map[string]any{"name": c.name, "image": c.spec})
		key := strings.TrimSuffix(c.group, "s") + "Statuses"
		st := map[string]any{"name": c.name, "image": c.status}
		if c.imageID != "" {
			st["imageID"] = c.imageID
		}
		status[key] = append(list(status[key]), st)
	}
	return provider.Object{File: "v1/Pod/prod/" + name + ".json", APIVersion: "v1", Kind: "Pod", Namespace: "prod", Name: name,
		Doc: map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": meta, "spec": spec, "status": status}}
}

// ref is an owner reference that controls.
func ref(apiVersion, kind, name, uid string) map[string]any {
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "name": name, "uid": uid, "controller": true}
}

// ownerDoc is an object of kind in prod, of uid, controlled by owner.
func ownerDoc(apiVersion, kind, name, uid string, owner map[string]any) provider.Object {
	meta := map[string]any{"name": name, "namespace": "prod", "uid": uid}
	if owner != nil {
		meta["ownerReferences"] = []any{owner}
	}
	return provider.Object{APIVersion: apiVersion, Kind: kind, Namespace: "prod", Name: name, Doc: map[string]any{"metadata": meta}}
}

// apiManifest is deploy/api.yaml: the Deployment prod/api, whose
// container api pins image on line 9 and whose init container migrate
// pins nginx@g on line 7.
func apiManifest(image string) string {
	return `apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: prod}
spec:
  template:
    spec:
      initContainers:
      - {name: migrate, image: "nginx@` + g + `"}
      containers:
      - {name: api, image: "` + image + `"}
`
}

// pinnedSpec is a pinned entry over the pods of prod and the manifests
// under deploy.
var pinnedSpec = Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod", Namespace: "prod"}), Pinned: &Pinned{Where: core.Where{Files: []string{"deploy/*"}}}}

// runPinned extracts pinnedSpec from c in a repository of files.
func runPinned(t *testing.T, c cluster, files map[string]string) ([]check.Value, error) {
	t.Helper()
	x, err := Build(pinnedSpec, c)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), extracttest.Tracked(t, files))
}

// shown is vs as "text@file:line !origin", a ! before a not literal one's.
func shown(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s@%s:%d %s%s", v.Text, v.At.File, v.At.Line, mark, v.Origin))
	}
	return strings.Join(out, "\n")
}

// deployed is a cluster whose pod api-1 of the ReplicaSet api-7d of the
// Deployment api runs cs.
func deployed(cs ...ctr) cluster {
	return cluster{byKind: map[string][]provider.Object{
		"Pod":        {podDoc("api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), cs...)},
		"ReplicaSet": {ownerDoc("apps/v1", "ReplicaSet", "api-7d", "u1", ref("apps/v1", "Deployment", "api", "u0"))},
	}}
}

// The running digest is compared with the pinned one. The image ID agrees
// in any form that names a repository; a spec that names the pinned digest
// agrees when the runtime confirms the container started from it, even
// with an image ID of a platform's manifest; a spec of another digest that
// the runtime confirms is a value naming the pod, the container, both
// digests and the pin's file and line, and says the spec's digest may be a
// platform's manifest of the pinned index. Every other case, where the
// image ID may be a platform's manifest of the pinned index, is refused,
// never reported; where the spec names the pin already, the refusal says
// the runtime does not confirm it, and otherwise to name the pin in the
// spec. Planted breaks: the image ID's scheme kept; started taking the
// spec's digest unconfirmed; a differing image ID reported as a mismatch;
// the spec's pin given the advice to name the pin.
func TestARunningDigestIsComparedWithThePin(t *testing.T) {
	pin := "nginx:1.27@" + g
	for _, c := range []struct {
		name string
		run  ctr
		want string
	}{
		{"containerd image ID", ctr{spec: "nginx:1.27", imageID: "docker.io/library/nginx@" + g}, ""},
		{"docker shim image ID", ctr{spec: "nginx:1.27", imageID: "docker-pullable://nginx@" + g}, ""},
		{"spec digest, status confirms", ctr{spec: "nginx@" + g, status: "docker.io/library/nginx@" + g, imageID: "docker.io/library/nginx@" + p}, ""},
		{"another digest, image ID confirms", ctr{spec: "nginx@" + x, status: "nginx:1.27", imageID: "docker.io/library/nginx@" + x},
			pin + `@deploy/api.yaml:10 pod "prod/api-1" container "api", whose spec names ` + x + ` where git pins ` + g + `, as the runtime confirms; ` + x + ` may be another image, or one platform's manifest of the index ` + g},
		{"another digest, status confirms", ctr{spec: "nginx@" + x, status: "nginx@" + x, imageID: "sha256:" + strings.Repeat("d", 64)},
			pin + `@deploy/api.yaml:10 pod "prod/api-1" container "api", whose spec names ` + x + ` where git pins ` + g + `, as the runtime confirms; ` + x + ` may be another image, or one platform's manifest of the index ` + g},
	} {
		c.run.group, c.run.name = "containers", "api"
		vs, err := runPinned(t, deployed(c.run), map[string]string{"deploy/api.yaml": apiManifest(pin)})
		if err != nil || shown(vs) != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, shown(vs), err, c.want)
		}
	}
	toPin := "without asking the registry; name the pinned digest in the pod's image"
	for _, c := range []struct {
		name string
		run  ctr
		fix  string
	}{
		{"spec of the pin, a platform's image ID, a tag in status", ctr{spec: "nginx@" + g, status: "nginx:1.27", imageID: "docker.io/library/nginx@" + p},
			`runs the image the runtime holds as ` + p + `, and deploy/api.yaml:10 pins ` + g + `: errata cannot tell from the cluster whether that is the image ` + g + ` names, such as one platform's manifest of an index, without asking the registry; the runtime does not confirm the spec's digest: its status image "nginx:1.27" does not name ` + g},
		{"a tag in spec, a platform's image ID", ctr{spec: "nginx:1.27", status: "nginx:1.27", imageID: "docker-pullable://nginx@" + p}, toPin},
		{"another digest the runtime does not confirm", ctr{spec: "nginx@" + x, status: "nginx:1.27", imageID: "docker://sha256:" + strings.Repeat("d", 64)}, toPin},
	} {
		c.run.group, c.run.name = "containers", "api"
		_, err := runPinned(t, deployed(c.run), map[string]string{"deploy/api.yaml": apiManifest(pin)})
		if err == nil || !strings.Contains(err.Error(), `live: pod "prod/api-1" container "api", whose spec names`) || !strings.Contains(err.Error(), "deploy/api.yaml:10 pins "+g) || !strings.HasSuffix(err.Error(), c.fix) {
			t.Errorf("%s: %v, want a refusal ending %q", c.name, err, c.fix)
		}
	}
}

// A pin with a tag and no digest is a value, unpinned and not compared; a
// pin a template computes, or that is no reference errata reads, is a value
// not literal. Planted breaks: the unpinned case compared; the template
// mark ignored; a pin imageref refuses read as unpinned.
func TestAPinWithNoDigestIsUnpinned(t *testing.T) {
	run := ctr{group: "containers", name: "api", spec: "nginx:1.27", imageID: "docker.io/library/nginx@" + x}
	for pin, want := range map[string]string{
		"nginx:1.27": `nginx:1.27@deploy/api.yaml:10 pod "prod/api-1" container "api", which runs the image the runtime holds as ` + x + `; the pin names a tag and no digest: unpinned, so errata compares nothing`,
		"${REG}/api": `${REG}/api@deploy/api.yaml:10 !pod "prod/api-1" container "api"; the pin is no image reference errata reads, so it compares nothing: `,
	} {
		vs, err := runPinned(t, deployed(run), map[string]string{"deploy/api.yaml": apiManifest(pin)})
		if err != nil || !strings.HasPrefix(shown(vs), want) {
			t.Errorf("%s: got %q, %v, want %q", pin, shown(vs), err, want)
		}
	}
	own := run
	own.imageID = "docker://sha256:" + strings.Repeat("d", 64)
	vs, err := runPinned(t, deployed(own), map[string]string{"deploy/api.yaml": apiManifest("nginx:1.27")})
	if want := `which runs an image whose ID "docker://sha256:dddd`; err != nil || !strings.Contains(shown(vs), want) {
		t.Errorf("an image's own ID: got %q, %v, want %q", shown(vs), err, want)
	}
	vs, err = runPinned(t, deployed(run), map[string]string{"deploy/api.yaml.j2": apiManifest("{{ image }}")})
	if want := `{{ image }}@deploy/api.yaml.j2:10 !pod "prod/api-1" container "api"; the pin is not literal, so errata compares nothing`; err != nil || shown(vs) != want {
		t.Errorf("template: got %q, %v, want %q", shown(vs), err, want)
	}
}

// Init containers are compared with the init containers' pins; a
// container no manifest pins, such as an injected sidecar, one that has
// not started, an ephemeral container, and a pod that has finished are
// passed over. Planted breaks: initContainerStatuses not read; a container
// with no image ID compared; a succeeded pod compared; a failed pod
// compared.
func TestWhichContainersAreCompared(t *testing.T) {
	c := deployed(
		ctr{group: "initContainers", name: "migrate", spec: "nginx@" + x, imageID: "nginx@" + x},
		ctr{group: "containers", name: "api", spec: "api@" + x, imageID: ""},
		ctr{group: "containers", name: "istio-proxy", spec: "proxy@" + x, imageID: "proxy@" + x},
	)
	pod := c.byKind["Pod"][0]
	status := object(pod.Doc["status"])
	status["ephemeralContainerStatuses"] = []any{map[string]any{"name": "api", "imageID": "nginx@" + x}}
	done := podDoc("api-0", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x})
	object(done.Doc["status"])["phase"] = "Succeeded"
	failed := podDoc("api-f", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x})
	object(failed.Doc["status"])["phase"] = "Failed"
	c.byKind["Pod"] = append(c.byKind["Pod"], done, failed)
	vs, err := runPinned(t, c, map[string]string{"deploy/api.yaml": apiManifest("api@" + g)})
	if want := `nginx@` + g + `@deploy/api.yaml:8 pod "prod/api-1" container "migrate", whose spec names ` + x + ` where git pins ` + g + `, as the runtime confirms; ` + x + ` may be another image, or one platform's manifest of the index ` + g; err != nil || shown(vs) != want {
		t.Errorf("got %q, %v, want %q", shown(vs), err, want)
	}
}

// A pod is pinned by the nearest object above it that a manifest holds:
// itself, its controller, or the controller of its ReplicaSet or Job,
// which the entry reads in the pods' namespace only when it needs it. A
// ReplicaSet of another uid is not the pod's, an owner reference that
// does not control is no controller, and an object three steps above the
// pod is not read, though the one two steps above is a Job. Planted
// breaks: the uid not compared; the ReplicaSet read when the controller is
// pinned; the Job not read; a reference with controller false taken as
// the controller; a third level of owners read.
func TestAPodIsPinnedByTheObjectAboveIt(t *testing.T) {
	running := ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x}
	statefulSet := "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: db, namespace: prod}\nspec:\n  template:\n    spec:\n      containers:\n      - {name: api, image: \"api@" + g + "\"}\n"
	cronJob := "apiVersion: batch/v1\nkind: CronJob\nmetadata: {name: nightly, namespace: prod}\nspec:\n  jobTemplate:\n    spec:\n      template:\n        spec:\n          containers:\n          - {name: api, image: \"api@" + g + "\"}\n"
	bare := "apiVersion: v1\nkind: Pod\nmetadata: {name: lone, namespace: prod}\nspec:\n  containers:\n  - {name: api, image: \"api@" + g + "\"}\n"
	var queries []provider.Query
	c := cluster{queries: &queries, byKind: map[string][]provider.Object{
		"Pod": {
			podDoc("db-0", ref("apps/v1", "StatefulSet", "db", "s"), running),
			podDoc("nightly-1-x", ref("batch/v1", "Job", "nightly-1", "j"), running),
			podDoc("lone", nil, running),
			podDoc("stale", ref("apps/v1", "ReplicaSet", "api-7d", "old"), running),
			podDoc("deep", ref("apps/v1", "ReplicaSet", "deep-rs", "d"), running),
		},
		"Job": {ownerDoc("batch/v1", "Job", "nightly-1", "j", ref("batch/v1", "CronJob", "nightly", "c"))},
		"ReplicaSet": {
			ownerDoc("apps/v1", "ReplicaSet", "api-7d", "u1", ref("apps/v1", "Deployment", "api", "u0")),
			ownerDoc("apps/v1", "ReplicaSet", "deep-rs", "d", ref("batch/v1", "Job", "nightly-1", "j")),
		},
	}}
	vs, err := runPinned(t, c, map[string]string{"deploy/db.yaml": statefulSet, "deploy/cron.yaml": cronJob, "deploy/pod.yaml": bare, "deploy/api.yaml": apiManifest("api@" + g)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range vs {
		pod, _, _ := strings.Cut(v.Origin, " container")
		got = append(got, v.At.File+" "+pod)
	}
	if want := `deploy/db.yaml pod "prod/db-0"|deploy/cron.yaml pod "prod/nightly-1-x"|deploy/pod.yaml pod "prod/lone"`; strings.Join(got, "|") != want {
		t.Errorf("got %q, want %q", strings.Join(got, "|"), want)
	}
	var kinds []string
	for _, q := range queries {
		kinds = append(kinds, q.APIVersion+" "+q.Kind+" "+q.Namespace)
	}
	if want := " Pod prod|batch/v1 Job prod|apps/v1 ReplicaSet prod"; strings.Join(kinds, "|") != want {
		t.Errorf("queries %q, want %q", strings.Join(kinds, "|"), want)
	}
}

// A selector none of whose pods a manifest pins fails, so a glob that
// names no manifest of theirs, or manifests of another namespace, is no
// pass. A container two manifests pin fails
// too, naming both. A pod controlled by a kind errata does not read above,
// such as a Node's mirror pod, is not pinned. Planted breaks: the count of
// pinned pods dropped; the second pin ignored; every owner kind read.
func TestNoPinOrTwoPinsFail(t *testing.T) {
	run := ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x}
	noNamespace := strings.Replace(apiManifest("api@"+g), "namespace: prod", "namespace: default", 1)
	var queries []provider.Query
	c := deployed(run)
	c.queries = &queries
	c.byKind["Pod"] = append(c.byKind["Pod"], podDoc("mirror", ref("v1", "Node", "n1", "n"), run))
	_, err := runPinned(t, c, map[string]string{"deploy/api.yaml": noNamespace})
	if err == nil || !strings.Contains(err.Error(), "none of the 2 pods read is pinned by the files pinned names; name the manifests of their workloads") {
		t.Errorf("no pin: %v", err)
	}
	if len(queries) != 2 {
		t.Errorf("queries %+v, want the pods and the ReplicaSets alone", queries)
	}
	_, err = runPinned(t, deployed(run), map[string]string{"deploy/api.yaml": apiManifest("api@" + g), "deploy/b.yaml": apiManifest("api@" + x)})
	if err == nil || !strings.Contains(err.Error(), `pod "prod/api-1" container "api" is pinned twice, at deploy/api.yaml:10 and at deploy/b.yaml:10`) {
		t.Errorf("two pins: %v", err)
	}
}

// A gap reading the pods or the ReplicaSets skips the rule; no pod fails
// it whatever allow_empty says. Planted break: the owners' gap returned as
// no object.
func TestAPinnedEntryReadsAsALiveOne(t *testing.T) {
	run := ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x}
	files := map[string]string{"deploy/api.yaml": apiManifest("api@" + g)}
	var u *check.Unreached
	for _, kind := range []string{"Pod", "ReplicaSet"} {
		c := deployed(run)
		c.gaps = map[string]string{kind: "no permission to list"}
		if _, err := runPinned(t, c, files); !errors.As(err, &u) || u.Gap != "no permission to list" {
			t.Errorf("%s gap: %v", kind, err)
		}
	}
	if _, err := runPinned(t, cluster{}, files); err == nil || !strings.Contains(err.Error(), `holds no object of kind "Pod", namespace "prod"`) {
		t.Errorf("no pod: %v", err)
	}
	c := deployed(run)
	x, _ := Build(pinnedSpec, c)
	if _, err := x.Extract(t.Context(), extracttest.Tracked(t, map[string]string{"deploy/api.yaml": "kind: Pod\nspec: {containers: [{name: a, image: 1}]}\n"})); err == nil || !strings.Contains(err.Error(), "live: pinned: deploy/api.yaml: line 2") {
		t.Errorf("a manifest the API server refuses: %v", err)
	}
	if _, err := Build(pinnedSpec, missing{}); err != nil {
		t.Fatal(err)
	}
}

// Build refuses pinned beside a path, a container, a port or a volume, on a
// kind other than Pod, and with files the k8s kind refuses; Place and
// Resolve write pinned's files and bound. Planted breaks: the kind not
// checked; Place leaving pinned's files as written.
func TestBuildRefusesAPinnedEntryOfAnotherShape(t *testing.T) {
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Path: "a", Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "leave out path, container, port and volume"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Container: "a", Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "leave out path"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Deployment"}), Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "pinned reads pods"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{APIVersion: "apps/v1", Kind: "Pod"}), Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "pinned reads pods"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Pinned: &Pinned{Where: core.Where{}}}, "live: pinned: k8s:"},
	} {
		if _, err := Build(c.s, cluster{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.s, err, c.want)
		}
	}
	if _, err := Build(Spec{Provider: Kubernetes, Object: obj(k8s.Object{APIVersion: "v1", Kind: "Pod"}), Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, cluster{}); err != nil {
		t.Errorf("v1 Pod: %v", err)
	}
	s := Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Pinned: &Pinned{Where: core.Where{Files: []string{"b/*.yaml", "./a/*.yaml"}, MaxBytes: 7}}}
	if p := Place(s); p.Pinned.MaxBytes != 0 || strings.Join(p.Pinned.Files, ",") != "a/*.yaml,b/*.yaml" {
		t.Errorf("Place %+v", p.Pinned)
	}
	if r := Resolve(Spec{Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}); r.Pinned.MaxBytes != check.DefaultMaxBytes || r.MaxBytes != check.DefaultMaxBytes {
		t.Errorf("Resolve %+v", r.Pinned)
	}
	if s.Pinned.MaxBytes != 7 {
		t.Error("Place changed the spec it was given")
	}
}

// An object a manifest writes with no namespace, or a null one, pins no
// pod: kubectl's context, a kustomization or an Argo destination decides
// its namespace. A pod whose owner chain reaches its group, kind and name
// is refused, in default too, naming the manifest and the pod, though
// another manifest pins other pods, which the same files compare when the
// refused pod is not read. A pod that reaches no such object is compared.
// Planted breaks: the namespace-less pin matched as default; the pod
// passed over as unpinned; the pod itself not looked up; a null namespace
// read as its text; every pod refused once any object writes no
// namespace.
func TestAManifestWithNoNamespacePinsNoPod(t *testing.T) {
	run := ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x}
	web := strings.Replace(apiManifest("api@"+g), "name: api,", "name: web,", 1)
	bare := strings.Replace(apiManifest("api@"+g), ", namespace: prod", "", 1)
	lone := "apiVersion: v1\nkind: Pod\nmetadata: {name: lone}\nspec:\n  containers:\n  - {name: api, image: \"api@" + g + "\"}\n"
	asJSON := `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": null},
"spec": {"template": {"spec": {"containers": [{"name": "api", "image": "api@` + g + `"}]}}}}`
	type row struct {
		name, ns, pod string
		owner         map[string]any
		files         map[string]string
		want          string
	}
	rows := []row{
		{"prod", "prod", "api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), map[string]string{"deploy/web.yaml": web, "deploy/api.yaml": bare},
			`live: pod "prod/api-1" comes from Deployment "api", which deploy/api.yaml writes with no namespace`},
		{"default", "default", "api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), map[string]string{"deploy/api.yaml": bare},
			`live: pod "default/api-1" comes from Deployment "api", which deploy/api.yaml writes with no namespace`},
		{"the pod", "prod", "lone", nil, map[string]string{"deploy/web.yaml": web, "deploy/pod.yaml": lone},
			`live: pod "prod/lone" comes from Pod "lone", which deploy/pod.yaml writes with no namespace`},
		{"JSON null", "prod", "api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), map[string]string{"deploy/web.yaml": web, "deploy/api.json": asJSON},
			`live: pod "prod/api-1" comes from Deployment "api", which deploy/api.json writes with no namespace`},
	}
	for _, null := range []string{"null", "~", "Null", "NULL", ""} {
		rows = append(rows, row{"namespace: " + null, "prod", "api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"),
			map[string]string{"deploy/web.yaml": web, "deploy/api.yaml": strings.Replace(apiManifest("api@"+g), ", namespace: prod", ", namespace: "+null, 1)},
			`live: pod "prod/api-1" comes from Deployment "api", which deploy/api.yaml writes with no namespace`})
	}
	webPod := podDoc("web-1", ref("apps/v1", "Deployment", "web", "w"), run)
	for _, c := range rows {
		pod := podDoc(c.pod, c.owner, run)
		object(pod.Doc["metadata"])["namespace"] = c.ns
		rs := ownerDoc("apps/v1", "ReplicaSet", "api-7d", "u1", ref("apps/v1", "Deployment", "api", "u0"))
		object(rs.Doc["metadata"])["namespace"] = c.ns
		cl := cluster{byKind: map[string][]provider.Object{"Pod": {webPod, pod}, "ReplicaSet": {rs}}}
		_, err := runPinned(t, cl, c.files)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) || !strings.HasSuffix(err.Error(), "; write the namespace in the manifest") {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if c.files["deploy/web.yaml"] == "" {
			continue
		}
		cl.byKind["Pod"] = []provider.Object{webPod}
		if vs, err := runPinned(t, cl, c.files); err != nil || len(vs) != 1 || !strings.HasPrefix(vs[0].Origin, `pod "prod/web-1" container "api"`) {
			t.Errorf("%s, web-1 alone: %q, %v", c.name, shown(vs), err)
		}
	}
	vs, err := runPinned(t, deployed(run), map[string]string{"deploy/api.yaml": apiManifest("api@" + g), "deploy/web.yaml": strings.Replace(web, ", namespace: prod", "", 1)})
	if err != nil || len(vs) != 1 || !strings.HasPrefix(vs[0].Origin, `pod "prod/api-1" container "api"`) {
		t.Errorf("a pod the namespace-less object is not above: %q, %v", shown(vs), err)
	}
	cl := deployed(run)
	cl.byKind["Pod"] = append(cl.byKind["Pod"], webPod)
	if _, err := runPinned(t, cl, map[string]string{"deploy/api.yaml": apiManifest("api@" + g), "deploy/web.yaml": strings.Replace(web, ", namespace: prod", "", 1)}); err == nil || !strings.Contains(err.Error(), `pod "prod/web-1" comes from Deployment "web", which deploy/web.yaml writes with no namespace`) {
		t.Errorf("the namespace-less web object is not indexed: %v", err)
	}
}

// An object with a pin whose namespace or name no pod's owner can carry is
// refused in every file, naming the file and the line, and the pods of the
// cluster are not compared: a Helm template's text in a plain .yaml, a
// quoted "~", a name left to generateName, and a whole object inside a
// Jinja block. A block that closes before the object leaves it pinned.
// These are the verify pass's probes. Planted breaks: the names of a plain
// .yaml left untested; an object that writes no name passed over.
func TestAnObjectNoPodCanComeFromIsRefused(t *testing.T) {
	run := ctr{group: "containers", name: "api", spec: "api@" + x, imageID: "api@" + x}
	web := strings.Replace(apiManifest("api@"+g), "name: api,", "name: web,", 1)
	webPod := podDoc("web-1", ref("apps/v1", "Deployment", "web", "w"), run)
	api := podDoc("api-1", ref("apps/v1", "ReplicaSet", "api-7d", "u1"), run)
	rs := ownerDoc("apps/v1", "ReplicaSet", "api-7d", "u1", ref("apps/v1", "Deployment", "api", "u0"))
	withNS := func(ns string) string {
		return strings.Replace(apiManifest("api@"+g), "namespace: prod", "namespace: "+ns, 1)
	}
	withName := func(n string) string { return strings.Replace(apiManifest("api@"+g), "name: api,", "name: "+n+",", 1) }
	job := "apiVersion: batch/v1\nkind: Job\nmetadata: {generateName: migrate-, namespace: prod}\nspec:\n  template:\n    spec:\n      containers:\n      - {name: api, image: \"api@" + g + "\"}\n"
	jobPod := podDoc("migrate-abc-x", ref("batch/v1", "Job", "migrate-abc", "j"), run)
	deployment := cluster{byKind: map[string][]provider.Object{"Pod": {webPod, api}, "ReplicaSet": {rs}}}
	for _, c := range []struct {
		name  string
		cl    cluster
		files map[string]string
		want  string
	}{
		{"helm namespace", deployment, map[string]string{"deploy/web.yaml": web, "deploy/api.yaml": withNS(`"{{ .Release.Namespace }}"`)},
			`deploy/api.yaml: line 3: the namespace "{{ .Release.Namespace }}" of an object with a pin is no name the API server takes`},
		{"helm name", deployment, map[string]string{"deploy/web.yaml": web, "deploy/api.yaml": withName(`"{{ .Release.Name }}"`)},
			`deploy/api.yaml: line 3: the name "{{ .Release.Name }}" of an object with a pin is no name the API server takes`},
		{"quoted tilde", deployment, map[string]string{"deploy/web.yaml": web, "deploy/api.yaml": withNS(`"~"`)},
			`deploy/api.yaml: line 3: the namespace "~" of an object with a pin is no name the API server takes`},
		{"generateName", cluster{byKind: map[string][]provider.Object{"Pod": {webPod, jobPod}, "Job": {ownerDoc("batch/v1", "Job", "migrate-abc", "j", nil)}}},
			map[string]string{"deploy/web.yaml": web, "deploy/job.yaml": job},
			`deploy/job.yaml: line 3: an object with a pin writes no name, as one written with generateName does`},
		{"whole object in a block", deployment, map[string]string{"deploy/api.yaml.j2": "#{% if x %}\n" + apiManifest("api@"+g) + "#{% endif %}\n"},
			`deploy/api.yaml.j2: line 4: the namespace "prod" sits inside a template block, which the rendered file may not hold`},
	} {
		vs, err := runPinned(t, c.cl, c.files)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasSuffix(err.Error(), "or leave the file out of pinned") {
			t.Errorf("%s: %q, %v, want %q", c.name, shown(vs), err, c.want)
		}
	}
	before := "#{% if x %}\n# nothing\n#{% endif %}\n" + apiManifest("api@"+g)
	if vs, err := runPinned(t, deployed(run), map[string]string{"deploy/api.yaml.j2": before}); err != nil || len(vs) != 1 || !strings.HasPrefix(vs[0].Origin, `pod "prod/api-1" container "api"`) {
		t.Errorf("a block closed before the object: %q, %v", shown(vs), err)
	}
}
