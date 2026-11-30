package rendered

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// predictedOf is doc, a predicted object as JSON, from file, decoded as
// the plugin host decodes a predict's reply.
func predictedOf(t *testing.T, file, doc string) provider.Object {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatalf("%s: %v", doc, err)
	}
	meta, _ := m["metadata"].(map[string]any)
	return provider.Object{File: file, APIVersion: str(m["apiVersion"]), Kind: str(m["kind"]), Namespace: str(meta["namespace"]), Name: str(meta["name"]), Doc: m}
}

// entry is a managedFields entry of manager by operation in apps/v1, with
// fields its fieldsV1 as JSON.
func entry(manager, operation, fields string) string {
	return entryAt("apps/v1", manager, operation, fields)
}

// entryAt is a managedFields entry of manager by operation in version, as
// the API server writes one: with its apiVersion and time.
func entryAt(version, manager, operation, fields string) string {
	return `{"manager": "` + manager + `", "operation": "` + operation + `", "apiVersion": "` + version + `", "time": "2026-11-29T12:00:00Z", "fieldsType": "FieldsV1", "fieldsV1": ` + fields + `}`
}

// apiObject is the Deployment api in prod the server would store, its
// managedFields entries, and spec.
func apiObject(entries []string, spec string) string {
	return `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": "prod", "managedFields": [` + strings.Join(entries, ",") + `]}, "spec": ` + spec + `}`
}

// sentAPI is the manifest of api as git writes it: three replicas, the
// container api on port 80 with no protocol, and the finalizer git.
const sentAPI = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, finalizers: [git]}\nspec:\n  replicas: 3\n  template:\n    spec:\n      containers:\n      - name: api\n        image: api:1\n        ports: [{containerPort: 80}]\n"

// keptSpec is what the server would store under spec for api: git's
// fields with the port's protocol defaulted, and paused and an env entry
// that other managers wrote.
const keptSpec = `{"replicas": 3, "paused": true, "template": {"spec": {"containers": [{"name": "api", "image": "api:1", "ports": [{"containerPort": 80, "protocol": "TCP"}], "env": [{"name": "DEBUG", "value": "1"}]}]}}}`

// gitEntry is the reconciler's apply of sentAPI, which keys the port by the
// protocol the server defaulted.
var gitEntry = entry("argocd-controller", "Apply", `{"f:metadata": {"f:finalizers": {"v:\"git\"": {}}}, "f:spec": {"f:replicas": {}, "f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}": {".": {}, "f:image": {}, "f:name": {}, "f:ports": {"k:{\"containerPort\":80,\"protocol\":\"TCP\"}": {".": {}, "f:containerPort": {}, "f:protocol": {}}}}}}}}}`)

// A field another manager owns and git does not write is kept, a record
// of its path and every manager that owns it or a field below it, each
// once, by name, operation and subresource, and the origin says when each
// manager's claim ends: paused, which an update and an apply both own;
// labels, which git writes none of; a set's item; a list item by its key,
// whose manager owns four fields of it; and a sidecar a manager owns only
// as the item itself ("."). A port git writes without the protocol the
// server keys it by is git's, protocol included, and so is every field git
// writes, whoever else owns it. A status the controller writes through its
// subresource is no field of git's. Planted breaks: the status entry read;
// the owners of only the node itself named; a partial key taken for an
// absent item; the key field git leaves to the default reported; the
// owners in the entries' order; an owner named once for each field it
// owns (slices.Compact); "." no longer making a node a member.
func TestKeptNamesTheFieldsAnotherManagerKeeps(t *testing.T) {
	o := predictedOf(t, "m/api.yaml", apiObject([]string{
		gitEntry,
		entry("kustomize-controller", "Apply", `{"f:spec": {"f:paused": {}}}`),
		entry("kubectl-patch", "Update", `{"f:metadata": {"f:labels": {"f:team": {}}}, "f:spec": {"f:paused": {}, "f:replicas": {}}}`),
		entry("finalizer-bot", "Update", `{"f:metadata": {"f:finalizers": {".": {}, "v:\"x\"": {}}}}`),
		entry("kubectl-edit", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}": {"f:env": {".": {}, "k:{\"name\":\"DEBUG\"}": {".": {}, "f:name": {}, "f:value": {}}}}}}}}}`),
		entry("injector", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"proxy\"}": {".": {}}}}}}}`),
		`{"manager": "kube-controller-manager", "operation": "Update", "apiVersion": "apps/v1", "subresource": "status", "fieldsType": "FieldsV1", "fieldsV1": {"f:status": {"f:replicas": {}}}}`,
	}, keptSpec))
	vs, err := keptValues([]provider.File{{Path: "m/api.yaml", Data: []byte(sentAPI)}}, []provider.Object{o}, k8s.Object{})
	if err != nil {
		t.Fatal(err)
	}
	const (
		update = ", which wrote it by an update: the field stays until %[1]s no longer writes it and it is deleted from the live object, such as with kubectl edit"
		apply  = ", which applied it: the field stays until %[1]s applies again without it, as kubectl apply --server-side does with --field-manager naming it"
	)
	byUpdate := func(m string) string { return m + fmt.Sprintf(update, m) }
	record := func(path string, managers ...string) string {
		return `{"managers": [` + strings.Join(managers, ", ") + `], "path": "` + path + `"}`
	}
	manager := func(name, op string) string {
		return `{"name": "` + name + `", "operation": "` + op + `", "subresource": ""}`
	}
	want := []struct{ path, text, origin string }{
		{"metadata.finalizers[?@ == 'x']", record("metadata.finalizers[?@ == 'x']", manager("finalizer-bot", "Update")), byUpdate("finalizer-bot")},
		{"metadata.labels", record("metadata.labels", manager("kubectl-patch", "Update")), byUpdate("kubectl-patch")},
		{"spec.paused", record("spec.paused", manager("kubectl-patch", "Update"), manager("kustomize-controller", "Apply")),
			byUpdate("kubectl-patch") + "; kustomize-controller" + fmt.Sprintf(apply, "kustomize-controller")},
		{"spec.template.spec.containers[?@.name == 'api'].env", record("spec.template.spec.containers[?@.name == 'api'].env", manager("kubectl-edit", "Update")), byUpdate("kubectl-edit")},
		{"spec.template.spec.containers[?@.name == 'proxy']", record("spec.template.spec.containers[?@.name == 'proxy']", manager("injector", "Update")), byUpdate("injector")},
	}
	if len(vs) != len(want) {
		t.Fatalf("values = %+v", vs)
	}
	for i, w := range want {
		v := vs[i]
		if v.Text != w.text || v.At != (check.Location{File: "m/api.yaml"}) || v.Origin != "Deployment prod/api, kept by "+w.origin || v.NotLiteral || v.Data == nil || v.Data.Field("path").Text != w.path {
			t.Errorf("value %d = %+v\nwant %s from %s", i, v, w.text, w.origin)
		}
		if _, err := core.CheckPath("applied", w.path); err != nil {
			t.Errorf("value %d: %v", i, err)
		}
	}
}

// The objects object selects are read, each by the object of its file
// that names it, and an object with no managedFields has no field kept. A
// selector's namespace and apiVersion select as its kind and name do, and
// a sent object of the predicted one's kind and name in another
// apiVersion is another object. Planted breaks: the selector ignored; the
// selector's namespace ignored; its apiVersion ignored; the namespace the
// sent object writes ignored; the sent object's apiVersion ignored.
func TestKeptReadsTheObjectsObjectSelects(t *testing.T) {
	paused := []string{entry("kubectl-patch", "Update", `{"f:spec": {"f:paused": {}}}`)}
	api := predictedOf(t, "m/a.yaml", apiObject(paused, `{"paused": true}`))
	web := predictedOf(t, "m/a.yaml", strings.Replace(apiObject(paused, `{"paused": true}`), `"api"`, `"web"`, 1))
	quiet := predictedOf(t, "m/a.yaml", `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "db", "namespace": "prod"}, "spec": {"paused": true}}`)
	sent := []provider.File{{Path: "m/a.yaml", Data: []byte("kind: Deployment\napiVersion: apps/v1\nmetadata: {name: api, namespace: prod}\nspec: {}\n---\n---\n{kind: Deployment, apiVersion: apps/v1, metadata: {name: web}, spec: {}}\n---\n{kind: Deployment, apiVersion: apps/v1, metadata: {name: db}}\n")}}
	for _, tc := range []struct {
		sel  k8s.Object
		want []string
	}{
		{k8s.Object{Kind: "Deployment", Name: "web"}, []string{"Deployment prod/web,"}},
		{k8s.Object{}, []string{"Deployment prod/api,", "Deployment prod/web,"}},
		{k8s.Object{Namespace: "staging"}, nil},
		{k8s.Object{APIVersion: "apps/v1beta2"}, nil},
		{k8s.Object{APIVersion: "apps/v1", Namespace: "prod", Name: "api"}, []string{"Deployment prod/api,"}},
	} {
		vs, err := keptValues(sent, []provider.Object{api, web, quiet}, tc.sel)
		if err != nil || len(vs) != len(tc.want) {
			t.Errorf("%+v: values = %+v, %v", tc.sel, vs, err)
			continue
		}
		for i, w := range tc.want {
			if vs[i].Data.Field("path").Text != "spec.paused" || !strings.HasPrefix(vs[i].Origin, w) {
				t.Errorf("%+v: value %d = %+v, want %s", tc.sel, i, vs[i], w)
			}
		}
	}
	versions := []provider.File{{Path: "m/a.yaml", Data: []byte("{kind: Deployment, apiVersion: apps/v1beta2, metadata: {name: api}, spec: {paused: true}}\n---\n{kind: Deployment, apiVersion: apps/v1, metadata: {name: api}}\n")}}
	vs, err := keptValues(versions, []provider.Object{api}, k8s.Object{})
	if err != nil || len(vs) != 1 || vs[0].Data.Field("path").Text != "spec" {
		t.Errorf("an object in two apiVersions: values = %+v, %v", vs, err)
	}
	other := []provider.File{{Path: "m/a.yaml", Data: []byte("{kind: Deployment, apiVersion: apps/v1, metadata: {name: api, namespace: staging}}\n")}}
	_, err = keptValues(other, []provider.Object{api}, k8s.Object{})
	extracttest.WantError(t, err, "applied: m/a.yaml, Deployment prod/api: no object the predict was sent from this file is this one, so errata cannot tell which fields git writes")
}

// A path element whose item errata cannot place in the manifest, and a
// managedFields errata does not read as the API server writes it, are
// refused naming the path, never guessed. Planted breaks: an unknown
// element dropped, as structured-merge-diff drops it; an index read as a
// field; a port the manifest writes without its protocol taken for the
// first of two the server holds; two manifest items taken for one.
func TestKeptRefusesWhatItCannotPlace(t *testing.T) {
	two := `{"template": {"spec": {"containers": [{"name": "api", "ports": [{"containerPort": 80, "protocol": "TCP"}, {"containerPort": 80, "protocol": "UDP"}]}]}}}`
	for _, tc := range []struct{ name, sent, obj, want string }{
		{"an index", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"i:0": {}}}}}}`)}, keptSpec),
			"spec.template.spec.containers: the server tracks an item of a list by its index, i:0, which places no item of the manifest's list"},
		{"an unknown element", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"x:paused": {}}}`)}, keptSpec),
			`metadata.managedFields[0]: fieldsV1 holds the key "x:paused", which is no path element structured-merge-diff writes`},
		{"no colon", sentAPI, apiObject([]string{entry("m", "Update", `{"fspec": {}}`)}, keptSpec), `the key "fspec"`},
		{"a short key", sentAPI, apiObject([]string{entry("m", "Update", `{"f": {}}`)}, keptSpec), `the key "f"`},
		{"no mapping", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": true}`)}, keptSpec), `fieldsV1 holds "f:spec", whose value is no mapping`},
		{"fieldsV1 no mapping", sentAPI, apiObject([]string{entry("m", "Update", `[]`)}, keptSpec), "metadata.managedFields[0]: fieldsV1 is no mapping"},
		{"another fieldsType", sentAPI, apiObject([]string{`{"manager": "m", "fieldsType": "FieldsV2", "fieldsV1": {}}`}, keptSpec), `fieldsType is "FieldsV2", and errata reads only FieldsV1`},
		{"an entry no mapping", sentAPI, apiObject([]string{`"m"`}, keptSpec), "metadata.managedFields[0]: the entry is no mapping"},
		{"a key of a mapping", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":{\"a\":1}}": {}}}}}}`)}, keptSpec), `the key field "name" of k:{"name":{"a":1}} is no name and scalar`},
		{"a key that is no object", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:[1]": {}}}}}}`)}, keptSpec), "k:[1] is no JSON object of key fields"},
		{"text after a key", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}x": {}}}}}}`)}, keptSpec), "is no JSON object of key fields"},
		{"a value of a list", sentAPI, apiObject([]string{entry("m", "Update", `{"f:metadata": {"f:finalizers": {"v:[1]": {}}}}`)}, keptSpec), "metadata.finalizers: v:[1] is no JSON scalar a path can compare"},
		{"a field of a control character", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:a\u0007": {}}}`)}, keptSpec), `spec: the field "a\a" holds a character a path cannot`},
		{"a scalar where a field is", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:replicas": {"f:x": {}}}}`)}, keptSpec), `spec.replicas.x: the manifest writes a scalar where the server holds the field "x"`},
		{"a mapping where a list is", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"v:\"x\"": {}}}}`)}, keptSpec), "the manifest writes a mapping where the server holds a list"},
		{"a scalar item", "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec: {template: {spec: {containers: [api]}}}\n", apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}": {}}}}}}`)}, keptSpec),
			"the list holds a scalar where the server keys its items by fields"},
		{"two items git writes", "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec: {template: {spec: {containers: [{name: api}, {name: api}]}}}\n", apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}": {"f:x": {}}}}}}}`)}, keptSpec),
			"the manifest's list holds 2 items that may be the server's [?@.name == 'api']"},
		{"a port of two the server holds", sentAPI, apiObject([]string{entry("m", "Update", `{"f:spec": {"f:template": {"f:spec": {"f:containers": {"k:{\"name\":\"api\"}": {"f:ports": {"k:{\"containerPort\":80,\"protocol\":\"UDP\"}": {".": {}}}}}}}}}`)}, two),
			"spec.template.spec.containers[?@.name == 'api'].ports[?@.containerPort == 80 && @.protocol == 'UDP']: the manifest's item writes only containerPort of the key fields containerPort, protocol, and errata cannot tell which item of the server's list it is"},
		{"managedFields no list", sentAPI, `{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "api", "namespace": "prod", "managedFields": {}}}`, "metadata.managedFields is no list"},
		{"two objects sent", sentAPI + "---\n" + sentAPI, apiObject(nil, keptSpec), "2 objects the predict was sent from this file may be this one"},
		{"an entry of another version", sentAPI, apiObject([]string{entryAt("apps/v1beta2", "helm", "Update", `{"f:spec": {"f:paused": {}}}`)}, keptSpec),
			"metadata.managedFields[0]: the entry's fields are of apps/v1beta2 and the object is apps/v1; the API server keeps a manager's fields in the version it wrote them in"},
		{"an entry of no version", sentAPI, apiObject([]string{`{"manager": "m", "operation": "Update", "fieldsType": "FieldsV1", "fieldsV1": {"f:spec": {"f:paused": {}}}}`}, keptSpec),
			"metadata.managedFields[0]: the entry names no apiVersion, so errata cannot tell which version its fields are in"},
	} {
		o := predictedOf(t, "m/api.yaml", tc.obj)
		_, err := keptValues([]provider.File{{Path: "m/api.yaml", Data: []byte(tc.sent)}}, []provider.Object{o}, k8s.Object{})
		if err == nil || !strings.HasPrefix(err.Error(), "applied: m/api.yaml, Deployment prod/api: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	_, err := keptValues([]provider.File{{Path: "m/api.yaml", Data: []byte("- a\n")}}, nil, k8s.Object{})
	extracttest.WantError(t, err, "applied: m/api.yaml: document 1: error unmarshaling JSON: while decoding JSON: json: cannot unmarshal array into Go value of type map[string]interface {}")
	hpa := predictedOf(t, "h.yaml", `{"apiVersion": "autoscaling/v1", "kind": "HorizontalPodAutoscaler", "metadata": {"name": "api", "managedFields": [`+
		entryAt("autoscaling/v1", "argocd-controller", "Apply", `{"f:spec": {"f:targetCPUUtilizationPercentage": {}}}`)+`, `+
		entryAt("autoscaling/v2", "helm", "Update", `{"f:spec": {"f:metrics": {}}}`)+`]}, "spec": {"targetCPUUtilizationPercentage": 80}}`)
	_, err = keptValues([]provider.File{{Path: "h.yaml", Data: []byte("{apiVersion: autoscaling/v1, kind: HorizontalPodAutoscaler, metadata: {name: api}, spec: {targetCPUUtilizationPercentage: 80}}\n")}}, []provider.Object{hpa}, k8s.Object{})
	if err == nil || !strings.Contains(err.Error(), "HorizontalPodAutoscaler api: metadata.managedFields[1]: the entry's fields are of autoscaling/v2 and the object is autoscaling/v1") {
		t.Errorf("an autoscaling/v2 entry of an autoscaling/v1 object: %v", err)
	}
}

// An entry that adds no field, written through the status subresource
// or holding no fieldsV1, is left out before its version is read: the
// controller writes an autoscaling/v1 HorizontalPodAutoscaler's status
// in autoscaling/v2, and that refused would make every such autoscaler
// unknown. Each skip has a row of its own, so a failure names the one
// that broke. Planted break: the version read first, ahead of each skip.
func TestKeptLeavesOutAnEntryOfNoFieldInAnyVersion(t *testing.T) {
	const sent = "{apiVersion: autoscaling/v1, kind: HorizontalPodAutoscaler, metadata: {name: api}, spec: {targetCPUUtilizationPercentage: 80}}\n"
	for _, tc := range []struct{ name, entry string }{
		{"status", `{"manager": "k3s", "operation": "Update", "subresource": "status", "apiVersion": "autoscaling/v2", "time": "2026-11-29T12:00:00Z", "fieldsType": "FieldsV1", "fieldsV1": {"f:status": {"f:currentMetrics": {}}}}`},
		{"no fieldsV1", `{"manager": "x", "operation": "Update", "apiVersion": "autoscaling/v2", "time": "2026-11-29T12:00:00Z"}`},
	} {
		hpa := predictedOf(t, "h.yaml", `{"apiVersion": "autoscaling/v1", "kind": "HorizontalPodAutoscaler", "metadata": {"name": "api", "managedFields": [`+
			entryAt("autoscaling/v1", "argocd-controller", "Apply", `{"f:spec": {"f:targetCPUUtilizationPercentage": {}}}`)+`, `+tc.entry+
			`]}, "spec": {"targetCPUUtilizationPercentage": 80}, "status": {"currentMetrics": []}}`)
		if vs, err := keptValues([]provider.File{{Path: "h.yaml", Data: []byte(sent)}}, []provider.Object{hpa}, k8s.Object{}); err != nil || len(vs) != 0 {
			t.Errorf("%s: values = %+v, %v", tc.name, vs, err)
		}
	}
}

// A manager that wrote through a subresource other than status is named
// with it: the autoscaler sets replicas through scale on a Deployment
// whose chart leaves them to it. Planted break: the subresource left out
// of the record.
func TestKeptNamesTheSubresourceAManagerWroteThrough(t *testing.T) {
	const sent = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec: {minReadySeconds: 5}\n"
	o := predictedOf(t, "m/api.yaml", apiObject([]string{
		entry("argocd-controller", "Apply", `{"f:spec": {"f:minReadySeconds": {}}}`),
		`{"manager": "kube-controller-manager", "operation": "Update", "subresource": "scale", "apiVersion": "apps/v1", "time": "2026-11-29T12:00:00Z", "fieldsType": "FieldsV1", "fieldsV1": {"f:spec": {"f:replicas": {}}}}`,
	}, `{"minReadySeconds": 5, "replicas": 4}`))
	vs, err := keptValues([]provider.File{{Path: "m/api.yaml", Data: []byte(sent)}}, []provider.Object{o}, k8s.Object{})
	want := `{"managers": [{"name": "kube-controller-manager", "operation": "Update", "subresource": "scale"}], "path": "spec.replicas"}`
	if err != nil || len(vs) != 1 || vs[0].Text != want || vs[0].Data.Field("managers").Items[0].Field("subresource").Text != "scale" ||
		!strings.HasSuffix(vs[0].Origin, "which wrote it through the scale subresource: the field stays until kube-controller-manager no longer writes it and it is deleted from the live object") {
		t.Errorf("values = %+v, %v", vs, err)
	}
}

// The files sent are read as the plugin and the API server read them, in
// YAML 1.1: the plain keys on and no are the keys "true" and "false", and
// 0777 is "511", so the reconciler's own apply of them keeps nothing; a
// field only another manager owns is still kept. Planted break: the files
// decoded as YAML 1.2, with go.yaml.in/yaml/v3.
func TestKeptReadsTheFilesAsTheServerDoes(t *testing.T) {
	sent := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\ndata: {on: a, no: b, 0777: c}\n"
	fields := `{"f:data": {"f:true": {}, "f:false": {}, "f:511": {}}}`
	o := predictedOf(t, "c.yaml", `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "c", "managedFields": [`+
		entryAt("v1", "argocd-controller", "Apply", fields)+`, `+entryAt("v1", "kubectl-edit", "Update", `{"f:data": {"f:extra": {}}}`)+
		`]}, "data": {"true": "a", "false": "b", "511": "c", "extra": "d"}}`)
	vs, err := keptValues([]provider.File{{Path: "c.yaml", Data: []byte(sent)}}, []provider.Object{o}, k8s.Object{})
	if err != nil || len(vs) != 1 || vs[0].Data.Field("path").Text != "data.extra" {
		t.Fatalf("values = %+v, %v", vs, err)
	}
}

// A field's name and a key's value are written as errata's path grammar
// reads them: a name that cannot follow a dot in brackets, quotes and
// backslashes escaped, numbers, booleans and null as JSON writes them, and
// a key the manifest writes as another number of the same value is the
// same key. Planted breaks: a digit allowed at the start of a plain key; a
// quote left unescaped; numbers compared as text.
func TestKeptWritesPathsErrataReads(t *testing.T) {
	sent := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\ndata: {}\nitems: [{p: 8.0e1, b: true, z: null}]\n"
	fields := `{"f:data": {"f:a.b": {}, "f:it's": {}, "f:0x": {}, "f:_ok-1": {}, "f:é": {}, "f:back\\slash": {}}, "f:items": {"k:{\"p\":80,\"b\":true,\"z\":null}": {"f:x": {}}, "k:{\"p\":81}": {}}}`
	o := predictedOf(t, "c.yaml", `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "c", "managedFields": [`+entryAt("v1", "m", "Update", fields)+`]}}`)
	vs, err := keptValues([]provider.File{{Path: "c.yaml", Data: []byte(sent)}}, []provider.Object{o}, k8s.Object{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"data['0x']", "data._ok-1", "data['a.b']", `data['back\\slash']`, `data['it\'s']`, "data.é",
		"items[?@.b == true && @.p == 80 && @.z == null].x", "items[?@.p == 81]",
	}
	if len(vs) != len(want) {
		t.Fatalf("values = %+v", vs)
	}
	for i, w := range want {
		path := vs[i].Data.Field("path").Text
		if path != w || !strings.HasPrefix(vs[i].Origin, "ConfigMap c, kept by m,") {
			t.Errorf("value %d = %q from %q, want %q", i, path, vs[i].Origin, w)
		}
		if _, err := core.CheckPath("applied", path); err != nil {
			t.Errorf("value %d: %v", i, err)
		}
	}
	if got := shownPath("['a']"); got != "$['a']" {
		t.Errorf("a path from a bracket is %q", got)
	}
}

// Numbers are one value whatever their type and spelling, and no number
// equals a string or a boolean. Planted breaks: a float, as
// apimachinery's decoder makes every number of the files sent, read as no
// number; an int64 read as no number.
func TestSameComparesNumbersByValue(t *testing.T) {
	for _, tc := range []struct {
		a, b any
		want bool
	}{
		{80, json.Number("80"), true}, {80.0, json.Number("8e1"), true}, {80, json.Number("80.0"), true}, {math.Inf(1), json.Number("1e400"), false}, {int64(80), json.Number("80"), true}, {uint64(80), json.Number("80"), true},
		{80, json.Number("81"), false}, {"80", json.Number("80"), false}, {80, "80", false}, {true, true, true}, {true, "true", false},
		{nil, nil, true}, {"a", "a", true}, {[]any{}, nil, false}, {json.Number("x"), json.Number("x"), false},
	} {
		if got := same(tc.a, tc.b); got != tc.want {
			t.Errorf("same(%#v, %#v) = %v", tc.a, tc.b, got)
		}
	}
}

// The update and the apply say when their claim ends, in words that fit a
// person's tool and a controller alike, and so do a write through another
// subresource and another operation; a manager's name the
// server wrote with a character a report would not show is quoted.
// Planted breaks: the subresource clause never taken; a name left
// unquoted.
func TestClaimSaysWhenItEnds(t *testing.T) {
	for _, tc := range []struct {
		ow   owner
		want string
	}{
		{owner{manager: "kube-controller-manager", operation: "Update", subresource: "scale"}, "kube-controller-manager, which wrote it through the scale subresource: the field stays until kube-controller-manager no longer writes it and it is deleted from the live object"},
		{owner{manager: "m", operation: "Apply", subresource: "scale"}, "m, which wrote it through the scale subresource"},
		{owner{manager: "x\ny", operation: "Patch"}, `"x\ny", which wrote it by Patch: `},
		{owner{manager: "", operation: "Update"}, `"", which wrote it by an update`},
	} {
		if got := tc.ow.claim(); !strings.HasPrefix(got, tc.want) {
			t.Errorf("claim of %+v = %q, want %q", tc.ow, got, tc.want)
		}
	}
	if got := objectName(provider.Object{Kind: "Namespace", Name: "prod"}); got != "Namespace prod" {
		t.Errorf("a cluster scoped object is named %q", got)
	}
}

// kept is an applied entry's other reading: it takes no path or other
// selector, its values are literal records of managers and path, and run
// through the extractor it reads the files the predict was sent beside
// what it returned. Planted breaks: kept read as a path; kept left unread
// after the predict; kept values described as maybe not literal; kept
// values described as flat.
func TestKeptIsAnAppliedEntry(t *testing.T) {
	s := AppliedSpec{Where: core.Where{Files: []string{"m/**"}}, Provider: "fake", Kept: true, Select: Select{Object: k8s.Object{Kind: "Deployment"}}}
	if d := DescribeApplied(s); d.NotLiteral || d.Shape != check.ShapeRecord || !slices.Equal(d.Fields, []string{"managers", "path"}) {
		t.Errorf("kept values are described as %+v", d)
	}
	for _, sel := range []Select{{Path: "spec"}, {Container: "api"}, {Port: "http"}, {Volume: "data"}} {
		bad := s
		bad.Select = sel
		_, err := BuildApplied(bad, predictor{})
		extracttest.WantError(t, err, "applied: kept reads every field git cannot remove from the objects object selects, so it takes no path, container, port or volume")
	}
	root := extracttest.Tracked(t, map[string]string{"m/api.yaml": sentAPI})
	o := predictedOf(t, "m/api.yaml", apiObject([]string{gitEntry, entry("kubectl-patch", "Update", `{"f:spec": {"f:paused": {}}}`)}, keptSpec))
	vs, err := runApplied(t, s, predictor{predicted: []provider.Object{o}}, root)
	if err != nil || len(vs) != 1 || vs[0].Data.Field("path").Text != "spec.paused" {
		t.Fatalf("values = %+v, %v", vs, err)
	}
	rendered := deployment("c/templates/a.yaml", "api", "api:1", 3)
	rendered.Doc["metadata"].(map[string]any)["finalizers"] = []any{"git"}
	c := s
	c.Dir, c.Files = "c", []string{"c/**"}
	o = predictedOf(t, "c/templates/a.yaml", apiObject([]string{entry("kubectl-patch", "Update", `{"f:spec": {"f:paused": {}}}`)}, keptSpec))
	root = extracttest.Tracked(t, map[string]string{"c/Chart.yaml": "apiVersion: v2\nname: c\nversion: 0.1.0\n", "c/templates/a.yaml": "kind: Deployment\n"})
	vs, err = runApplied(t, c, predictor{fake: fake{objs: []provider.Object{rendered}}, predicted: []provider.Object{o}}, root)
	if err != nil || len(vs) != 1 || vs[0].Data.Field("path").Text != "spec.paused" || vs[0].At.File != "c/templates/a.yaml" {
		t.Fatalf("with dir: values = %+v, %v", vs, err)
	}
}
