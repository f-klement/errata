package rendered

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// pod is a Deployment of the chart whose container api, in the list
// under group, holds a port http, a mount of the volume data and an env
// value marked at its path, beside a pod volume data and a second
// container side; its marks are marks.
func pod(group string, marks ...string) provider.Object {
	o := deployment("c/templates/api.yaml", "api", "api:1.0", 1)
	spec := o.Doc["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	delete(spec, "containers")
	spec[group] = []any{
		map[string]any{"name": "side", "image": "side:1.0", "env": []any{map[string]any{"name": "K", "value": "v"}}},
		map[string]any{"name": "api", "image": "api:1.0",
			"env":          []any{map[string]any{"name": "TOKEN", "value": "aB3xQ"}},
			"ports":        []any{map[string]any{"name": "http", "containerPort": 80, "protocol": "TCP"}},
			"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/d"}},
		},
	}
	spec["volumes"] = []any{map[string]any{"name": "data", "emptyDir": map[string]any{"medium": "x"}}}
	o.Marks = marks
	return o
}

// A read of no value from a rendered object that varies is an error,
// naming the provider and the marks, wherever the path is not apart from
// a mark below the node it is read at: the object, a container of any of
// the three groups, its port or mount, or a pod volume. A mark in another
// container, port, mount or volume, or outside the pod spec, leaves an
// absent field empty, as does an object the selector does not select; a
// mark that names a list, or that is no pointer, makes the read unknown.
// Planted breaks: hopped taking any item of a list; below leaving the node
// check out; prefix cutting one token short; prefix stopping at an empty
// token; hops reading a port as a mount; hops reading a container's path
// from the object; the object selector left unchecked.
func TestAnEmptyReadReachesAMarkBelowItsRoot(t *testing.T) {
	deploy := k8s.Object{Kind: "Deployment"}
	in := func(path, container, port, volume string) Spec {
		s := spec(path, deploy)
		s.Container, s.Port, s.Volume = container, port, volume
		return s
	}
	const (
		apiEnv   = "/spec/template/spec/containers/1/env/0/value"
		sideEnv  = "/spec/template/spec/containers/0/env/0/value"
		port     = "/spec/template/spec/containers/1/ports/0/protocol"
		mount    = "/spec/template/spec/containers/1/volumeMounts/0/mountPath"
		volume   = "/spec/template/spec/volumes/0/emptyDir/medium"
		initEnv  = "/spec/template/spec/initContainers/1/env/0/value"
		replicas = "/spec/replicas"
	)
	// A pod spec copied under an empty key, the mark in the copy, so the
	// pointer to its container holds an empty token.
	emptyKey := pod("containers", "/spec//spec/containers/1/env/0/value")
	emptyKey.Doc["spec"].(map[string]any)[""] = emptyKey.Doc["spec"].(map[string]any)["template"]
	for _, c := range []struct {
		name    string
		s       Spec
		obj     provider.Object
		unknown bool
	}{
		{"a filter in the container", in("env[?@.value == 'x'].name", "api", "", ""), pod("containers", apiEnv), true},
		{"a field beside the mark in the container", in("securityContext.privileged", "api", "", ""), pod("containers", apiEnv), false},
		{"a filter in a container under an empty key", in("env[?@.value == 'x'].name", "api", "", ""), emptyKey, true},
		{"a filter in a container the mark is not in", in("env[?@.value == 'x'].name", "api", "", ""), pod("containers", sideEnv), false},
		{"a filter beside a mark in another container", in("env[?@.value == 'x'].name", "side", "", ""), pod("containers", apiEnv), false},
		{"an init container", in("env[?@.name == 'TOKEN'].valueFrom", "api", "", ""), pod("initContainers", initEnv), true},
		{"an init container apart", in("args", "api", "", ""), pod("initContainers", initEnv), false},
		{"the port", in("appProtocol[*]", "api", "http", ""), pod("containers", port), false},
		{"below the port's mark", in("protocol.x", "api", "http", ""), pod("containers", port), true},
		{"the mount", in("readOnly", "api", "", "data"), pod("containers", mount), false},
		{"below the mount's mark", in("mountPath.x", "api", "", "data"), pod("containers", mount), true},
		{"a port beside a mount's mark", in("protocol.x", "api", "http", ""), pod("containers", mount), false},
		{"the volume", in("emptyDir.medium.x", "", "", "data"), pod("containers", volume), true},
		{"the volume apart", in("hostPath", "", "", "data"), pod("containers", volume), false},
		{"a mark outside the pod spec", in("env[?@.value == 'x'].name", "api", "", ""), pod("containers", replicas), false},
		{"a mark that names a list", in("securityContext", "api", "", ""), pod("containers", "/spec/template/spec/volumes"), true},
		{"a mark that is no pointer", spec("spec.x", deploy), pod("containers", "x"), true},
		{"another kind", spec("data[?@ == 'x']", k8s.Object{Kind: "Deployment", Name: "web"}), pod("containers", apiEnv), false},
	} {
		obj := c.obj
		if c.s.Object.Name == "web" {
			obj = deployment("c/templates/web.yaml", "web", "web:1.0", 1)
			other := c.obj
			other.File = "c/templates/api.yaml"
			_, err := run(t, c.s, fake{objs: []provider.Object{obj, other}}, extracttest.Tracked(t, chart))
			if err != nil {
				t.Errorf("%s: %v, want an empty read", c.name, err)
			}
			continue
		}
		vs, err := run(t, c.s, fake{objs: []provider.Object{obj}}, extracttest.Tracked(t, chart))
		switch {
		case c.unknown && (err == nil || !strings.Contains(err.Error(), "fake marks "+obj.Marks[0]) || !strings.Contains(err.Error(), "fake cannot vouch for it")):
			t.Errorf("%s: %v, %v; want an error naming fake and its mark", c.name, vs, err)
		case !c.unknown && (err != nil || len(vs) != 0):
			t.Errorf("%s: %v, %v; want an empty read", c.name, vs, err)
		}
	}
}

// A read of no value is an error for an object marked whole, which names
// it so, and none for an object that does not vary or for a read that
// took a value of the varying object. An object marked whole is selected
// by its kind alone, since the mark may hold its apiVersion, name or
// namespace: a selector by any of them that reads a literal object beside
// it is unknown, and one of another kind still reads empty. Planted breaks: read
// left unset, which made every read of a marked object fail; the
// selector's name and namespace not cleared for an object marked whole;
// the selector's apiVersion kept for an object marked whole; the kind
// dropped from the check.
func TestAnEmptyReadOfAWholeMarkIsUnknown(t *testing.T) {
	deploy := k8s.Object{Kind: "Deployment"}
	whole := deployment("c/templates/api.yaml", "api", "api:1.0", 1)
	whole.NotLiteral = true
	root := extracttest.Tracked(t, chart)
	if _, err := run(t, spec("spec.hostNetwork", deploy), fake{objs: []provider.Object{whole}}, root); err == nil || !strings.Contains(err.Error(), "fake marks it whole") {
		t.Errorf("whole: %v, want an error saying fake marks it whole", err)
	}
	steady := deployment("c/templates/api.yaml", "api", "api:1.0", 1)
	if vs, err := run(t, spec("spec.hostNetwork", deploy), fake{objs: []provider.Object{steady}}, root); err != nil || len(vs) != 0 {
		t.Errorf("steady: %v, %v; want an empty read", vs, err)
	}
	steadyAPI := deployment("c/templates/api.yaml", "api", "api:1.0", 1)
	steadyAPI.Doc["metadata"].(map[string]any)["namespace"] = "prod"
	steadyAPI.Namespace = "prod"
	renamed := deployment("c/templates/web.yaml", "web", "web:1.0", 1)
	renamed.NotLiteral = true
	for _, sel := range []k8s.Object{{Kind: "Deployment", Name: "api"}, {Kind: "Deployment", Namespace: "prod"}} {
		if _, err := run(t, spec("spec.hostNetwork", sel), fake{objs: []provider.Object{steadyAPI, renamed}}, root); err == nil || !strings.Contains(err.Error(), "Deployment web") {
			t.Errorf("%v beside a whole mark of another name: %v, want an error naming web", sel, err)
		}
	}
	steadyOld := deployment("c/templates/api.yaml", "old", "old:1.0", 1)
	steadyOld.APIVersion = "extensions/v1beta1"
	steadyOld.Doc["apiVersion"] = "extensions/v1beta1"
	if _, err := run(t, spec("spec.hostNetwork", k8s.Object{APIVersion: "extensions/v1beta1", Kind: "Deployment"}), fake{objs: []provider.Object{steadyOld, renamed}}, root); err == nil || !strings.Contains(err.Error(), "Deployment web") {
		t.Errorf("an apiVersion beside a whole mark of another: %v, want an error naming web", err)
	}
	service := provider.Object{File: "c/templates/api.yaml", APIVersion: "v1", Kind: "Service", Name: "api", Doc: map[string]any{
		"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "api"}, "spec": map[string]any{"type": "ClusterIP"},
	}}
	if vs, err := run(t, spec("spec.externalName", k8s.Object{Kind: "Service"}), fake{objs: []provider.Object{service, renamed}}, root); err != nil || len(vs) != 0 {
		t.Errorf("a Service beside a whole mark of another kind: %v, %v; want an empty read", vs, err)
	}
	marked := pod("containers", "/spec/template/spec/containers/1/env/0/value")
	if vs, err := run(t, spec("spec.template.spec.containers[?@.name == 'api'].image", deploy), fake{objs: []provider.Object{marked}}, root); err != nil || len(vs) != 1 {
		t.Errorf("a value read: %v, %v; want one value", vs, err)
	}
}
