package kustomize

import (
	"slices"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// TestAFieldKustomizeCannotWalkBreaksItsTransformers holds breaks to the
// builtin transformers whose field specs meet a scalar where the path
// goes on, as kustomize's fieldspec Filter refuses it, for each
// transformer apart where its walk differs from the others'. images
// walks spec/containers on every kind, so any `spec: 5` breaks it. It
// holds too the transformers whose own code refuses a field: the images
// transformer's legacy filter, on a list of containers at any depth or
// an image that is not a scalar, and a RoleBinding's subjects, or one
// subject's namespace or kind; an image field the images walk cannot set;
// and the images walk where kustomize v5.8.1
// and v5.8.3 part, on an image of a digest other than sha256. A release
// of the supported range refuses each object the rows of matchCases build
// or reads it apart from the other: `volumes: 5`, `envFrom: 5`, a
// Widget's `containers: 5` and deep `containers: [5]` under images,
// `selector: 5` under commonLabels, a CronJob's jobTemplate `metadata: 5`
// under commonAnnotations and includeTemplates, a StatefulSet's claim
// `metadata: 5` under includeTemplates, a RoleBinding's `subjects: [5]`
// with and without a namespace, a CronJob's volume `image: 5` and a
// sha512 image under images, a ServiceAccount subject's `namespace: null`
// with and without a namespace, a Widget's deep image mapping and its
// image volume's mapping reference under images. Planted breaks: a transformer's specs left
// out, a group, version or kind not compared, a list's items not walked,
// null taken as a scalar, a \/ split; the legacy filter not run, run on a
// CustomResourceDefinition, initContainers left out, a list's items or a
// mapping's fields not walked, a null container refused; subjects not
// checked, the namespace walk left out, null subjects refused, a null
// subject let through; digests not checked, sha256 taken as another, the
// key not compared; the CronJob volume image path dropped; an image that
// is not a scalar let through, in a container or at the end of the images
// walk; an account's namespace or kind not checked, a timestamp taken as a
// string, the group or kind not compared.
func TestAFieldKustomizeCannotWalkBreaksItsTransformers(t *testing.T) {
	const (
		common   = walkCommonLabels
		template = walkTemplateLabels | walkCommonLabels
		workload = walkNameReference | walkReplicas | walkAnnotations | template
		subjects = walkNameReference | walkNamespace
		widget   = "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\n"
		binding  = "apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nmetadata: {name: rb}\n"
		account  = "subjects: [{kind: ServiceAccount, name: a, "
	)
	x, err := build(Spec{Read: "namespace", OneFile: core.OneFile{File: "k/kustomization.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, doc string
		want      walks
	}{
		{"well formed", matchDeployment, 0},
		{"volumes", matchFiles["dv.yaml"], walkNameReference | walkImages},
		{"envFrom", matchFiles["de.yaml"], walkNameReference},
		{"null volumes", "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {volumes: null, containers: ~}}}\n", 0},
		{"a role's rules of scalars", "apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata: {name: r}\nrules: [5]\n", walkNameReference},
		{"a Widget's containers", matchFiles["wc.yaml"], walkImages},
		{"a Pod's containers", "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec: {containers: 5}\n", walkNameReference | walkImages},
		{"a Deployment's spec", matchFiles["dsp.yaml"], workload | walkImages},
		{"a Deployment's selector", matchFiles["dsel.yaml"], common},
		{"a CronJob's jobTemplate metadata", matchFiles["cj.yaml"], template | walkAnnotations},
		{"a StatefulSet's claim metadata", matchFiles["sv.yaml"], template},
		{"a StatefulSet of another group", "apiVersion: ex.com/v1\nkind: StatefulSet\nmetadata: {name: st}\nspec: {template: {spec: {affinity: 5}}}\n", 0},
		{"a StatefulSet of apps", "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: st}\nspec: {template: {spec: {affinity: 5}}}\n", common},
		{"a Service's spec", "apiVersion: v1\nkind: Service\nmetadata: {name: s}\nspec: 5\n", common | walkImages},
		{"a Service of another version", "apiVersion: ex.com/v2\nkind: Service\nmetadata: {name: s}\nspec: 5\n", walkImages},
		{"a CRD's conversion", "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: c}\nspec: {conversion: {webhook: 5}}\n", walkNamespace},
		{"a Widget's deep containers", matchFiles["wd.yaml"], walkImages},
		{"a Widget's deep null container", matchFiles["wn.yaml"], 0},
		{"a Widget's initContainers in a list", widget + "spec: {groups: [{name: g}, {initContainers: [{name: n}, [1]]}]}\n", walkImages},
		{"a Widget's deep scalar containers", widget + "spec: {a: {containers: 5, initContainers: ~}}\n", 0},
		{"a Widget's containers through an alias", widget + "spec: {a: &x [{name: n}, 5], b: {containers: *x}}\n", walkImages},
		{"a CRD's deep containers", matchFiles["cdd.yaml"], 0},
		{"a CRD of another group", "apiVersion: ex.com/v1\nkind: CustomResourceDefinition\nmetadata: {name: c}\nspec: {a: {containers: [5]}}\n", 0},
		{"a RoleBinding's subjects", matchFiles["rbs.yaml"], subjects},
		{"a RoleBinding's scalar subjects", binding + "subjects: 5\n", subjects},
		{"a RoleBinding's null subject", binding + "subjects: [{name: a}, null]\n", subjects},
		{"a RoleBinding's subjects of mappings", binding + "subjects: [{name: a}, {name: b}]\n", 0},
		{"a RoleBinding's null subjects", binding + "subjects: null\n", 0},
		{"a RoleBinding of no subjects", binding, 0},
		{"a ClusterRoleBinding of another group", "apiVersion: ex.com/v1\nkind: ClusterRoleBinding\nmetadata: {name: rb}\nsubjects: [5]\n", subjects},
		{"an image of a sha512 digest", matchFiles["dg.yaml"], walkImages},
		{"an image of a sha256 digest", matchFiles["dg2.yaml"], 0},
		{"an image volume of a sha1 digest", widget + "spec: {volumes: [{name: v, image: {reference: \"x@sha1:a\"}}]}\n", walkImages},
		{"an env value with an at sign", widget + "spec: {containers: [{name: n, image: x, env: [{name: e, value: \"u@h:1\"}]}]}\n", 0},
		{"a CronJob's volume image", matchFiles["cjv.yaml"], walkImages},
		{"a Role's subjects", "apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata: {name: r}\nsubjects: [5]\n", 0},
		{"an account of a null namespace", binding + account + "namespace: null}]\n", walkNameReference},
		{"an account of namespace 5", binding + account + "namespace: 5}]\n", walkNameReference},
		{"an account of a date namespace", binding + account + "namespace: 2024-01-02}]\n", walkNameReference},
		{"an account of a mapping namespace", binding + account + "namespace: {a: b}}]\n", walkNameReference},
		{"an account of an empty namespace", binding + account + "namespace: \"\"}]\n", 0},
		{"an account of a quoted number namespace", binding + account + "namespace: \"5\"}]\n", 0},
		{"an account of no namespace", binding + account + "x: y}]\n", 0},
		{"a null kind with a namespace", binding + "subjects: [{name: a}, {kind: null, name: a, namespace: x}]\n", walkNameReference},
		{"a kind 5 with a namespace", binding + "subjects: [{kind: 5, name: a, namespace: x}]\n", walkNameReference},
		{"a null kind and no namespace", binding + "subjects: [{kind: null, name: a}]\n", 0},
		{"a user of a null namespace", binding + "subjects: [{kind: User, name: a, namespace: null}]\n", 0},
		{"a subject of no kind", binding + "subjects: [{name: a, namespace: null}]\n", 0},
		{"an account of a RoleBinding of another group", "apiVersion: ex.com/v1\nkind: RoleBinding\nmetadata: {name: rb}\n" + account + "namespace: null}]\n", 0},
		{"an account of a ClusterRoleBinding", "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRoleBinding\nmetadata: {name: rb}\n" + account + "namespace: null}]\n", 0},
		{"a Widget's deep image mapping", matchFiles["wim.yaml"], walkImages},
		{"a Widget's image list in initContainers", widget + "spec: {a: {initContainers: [{name: n}, {name: m, image: [x]}]}}\n", walkImages},
		{"a Widget's null image", widget + "spec: {a: {containers: [{name: n, image: null}]}}\n", 0},
		{"a Widget's image mapping under images' spec", widget + "spec: {containers: [{name: n, image: {}}]}\n", walkImages},
		{"a Widget's image volume of a mapping reference", matchFiles["wvr.yaml"], walkImages},
		{"a Widget's image volume of a list reference", widget + "spec: {template: {spec: {volumes: [{name: v, image: {reference: [x]}}]}}}\n", walkImages},
		{"a CRD's deep image mapping", "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: c}\nspec: {a: {containers: [{image: {b: c}}]}}\n", 0},
	} {
		docs, r := (&walk{x: x.(extractor)}).docs("d.yaml", []byte(c.doc))
		if len(docs) != 1 {
			t.Fatalf("%s: %d documents", c.name, len(docs))
		}
		o, _, _ := r.objectOf(docs[0])
		if o.breaks != c.want {
			t.Errorf("%s: breaks %09b, want %09b", c.name, o.breaks, c.want)
		}
	}
	if got := splitPath(`metadata/annotations/a\/b`); !slices.Equal(got, []string{"metadata", "annotations", "a/b"}) {
		t.Errorf("splitPath: got %q", got)
	}
}
