package live

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// recordSpec reads the image of each live Deployment's container api, and
// the Deployment's name and replicas as its object_fields, as a record of
// the container.
func recordSpec() Spec {
	s := spec("", k8s.Object{Kind: "Deployment"})
	s.Container, s.As = "api", "record"
	s.Fields = map[string]string{"image": "image"}
	s.ObjectFields = map[string]string{"name": "metadata.name", "replicas": "spec.replicas"}
	return s
}

// A live record keeps each object's fields together, the record and every
// node of it at the object's reply path, line 0, marked as no file of the
// repository; as: map hands a node whole the same way. A rule over the
// records names the object that breaks it. Planted breaks: placed moving
// the value and not its nodes; As, Fields or ObjectFields not handed to
// the k8s reader; Describe leaving the shape flat.
func TestALiveRecordKeepsItsObjectsPlace(t *testing.T) {
	p := fake{objs: []provider.Object{deployment("api", "api:2", 3), deployment("web", "web:1", 1)}}
	s := recordSpec()
	vs, err := run(t, s, p)
	if err != nil {
		t.Fatal(err)
	}
	at := check.Location{File: "apps/v1/Deployment/prod/web.json", Missing: true}
	if len(vs) != 2 || vs[1].Text != `{"image": "web:1", "name": "web", "replicas": "1"}` || vs[1].At != at || vs[1].Data.Items[1].At != at {
		t.Fatalf("values %+v, want web's record at %v", vs, at)
	}
	m := spec("spec.template.spec", k8s.Object{Kind: "Deployment", Name: "web"})
	m.As = "map"
	vs, err = run(t, m, p)
	if err != nil || len(vs) != 1 || vs[0].Data.Items[0].Items[0].At != at {
		t.Fatalf("map %+v, %v; want every node at %v", vs, err, at)
	}
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	assert := "jobs.all(j, int(j.replicas) >= 2)"
	exs := []check.NamedExtractor{{Name: "jobs", Extractor: x, Description: Describe(s)}}
	compiled, err := rule.Compile(assert, exs)
	if err != nil {
		t.Fatal(err)
	}
	c := check.Check{ID: "replicas", Reason: "r", Scope: check.ScopeLive, Providers: []string{Kubernetes}, Kind: &check.Rule{Extractors: exs, Assert: assert, Compiled: compiled}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	res := rule.Run(t.Context(), t.TempDir(), c)
	if res.Verdict != check.VerdictFalse || !strings.Contains(res.Message, `jobs[1] = {"image": "web:1", "name": "web", "replicas": "1"} at apps/v1/Deployment/prod/web.json`) {
		t.Errorf("verdict %s, message %q; want false, naming web", res.Verdict, res.Message)
	}
}

// A $(NAME) the kubelet expands in a live container marks a map or a record
// that holds it, and one that does not hold it stays literal. Planted
// break: the k8s reader not calling markExpanded.
func TestALiveWholeValueKeepsTheKubeletsMark(t *testing.T) {
	p := fake{objs: []provider.Object{deployment("api", "api:2", 3)}}
	for _, c := range []struct {
		fields, objs map[string]string
		as           string
		want         bool
	}{
		{nil, nil, "map", true},
		{map[string]string{"args": "args"}, nil, "record", true},
		{nil, map[string]string{"pod": "spec.template"}, "record", true},
		{map[string]string{"image": "image"}, nil, "record", false},
	} {
		s := spec("", k8s.Object{Kind: "Deployment"})
		s.Container, s.As, s.Fields, s.ObjectFields = "api", c.as, c.fields, c.objs
		vs, err := run(t, s, p)
		if err != nil || len(vs) != 1 || vs[0].NotLiteral != c.want {
			t.Errorf("%s %v: values %+v, %v; want not literal %v", c.as, c.fields, vs, err, c.want)
		}
	}
}

// A live entry loads as and fields as yaml does and refuses them in the
// cases yaml refuses them, with yaml's message under its own name; an
// entry of another provider, pinned and orphans take neither. A cluster
// errata cannot reach skips a record entry as it skips a flat one, and a
// read that fails is unknown. Planted breaks: checkKubernetes not checking as;
// it checking fields alone; kubernetesKeys leaving out as or object_fields.
func TestALiveEntryRefusesAsAndFieldsAsYamlDoes(t *testing.T) {
	text := json.RawMessage(`{"path": "/etc/x"}`)
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "list"}, `live: as "list" is not one errata reads`},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "record"}, "live: as: record takes fields"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), Path: "a", Fields: map[string]string{"a": "a"}}, "live: fields takes as: record"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "record", Fields: map[string]string{"a": "x", "b": "x"}}, `live: fields: "a" and "b" both read the path "x"`},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "map", ObjectFields: map[string]string{"a": "a"}}, "live: object_fields takes as: record"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "record", Fields: map[string]string{"a": "x"}, ObjectFields: map[string]string{"a": "y"}}, `live: "a" is in both fields and object_fields`},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "map", Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "live: pinned and orphans return values of their own; leave out as, fields and object_fields"},
		{Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Pod"}), As: "record", ObjectFields: map[string]string{"a": "a"}, Pinned: &Pinned{Where: core.Where{File: "a.yaml"}}}, "live: pinned and orphans return values of their own"},
		{Spec{Provider: Kubernetes, As: "record", Fields: map[string]string{"a": "a"}, Orphans: &Orphans{Application: "argocd/shop"}}, "live: pinned and orphans return values of their own"},
		{Spec{Provider: "baremetal", Object: text, As: "map"}, "live: only a kubernetes object takes as; "},
		{Spec{Provider: "baremetal", Object: text, Fields: map[string]string{"a": "a"}}, "live: only a kubernetes object takes fields; "},
		{Spec{Provider: "baremetal", Object: text, ObjectFields: map[string]string{"a": "a"}}, "live: only a kubernetes object takes object_fields; "},
	} {
		_, err := Build(c.s, fake{})
		extracttest.WantError(t, err, c.want)
	}
	_, err := run(t, recordSpec(), fake{gap: "no cluster here"})
	var u *check.Unreached
	if !errors.As(err, &u) || u.Gap != "no cluster here" {
		t.Errorf("gap: %v, want Unreached", err)
	}
	_, err = run(t, recordSpec(), fake{err: errors.New("the API server answered 503")})
	extracttest.WantError(t, err, "503")
	_, err = run(t, recordSpec(), fake{objs: []provider.Object{}})
	extracttest.WantError(t, err, "live: fake holds no object")
}

// Place and Resolve write a kubernetes entry's path left out as $ under
// as: map and as: record, Resolve copies the fields and the object_fields,
// and Describe gives the shape, object_fields' names among the fields;
// another provider's path is left as written. Planted breaks: Place
// leaving the path out; Resolve sharing the fields or the object_fields.
func TestALiveEntrysKindFunctionsOfAsAndFields(t *testing.T) {
	s := recordSpec()
	if p := Place(s); p.Path != "$" {
		t.Errorf("Place path %q, want $", p.Path)
	}
	r := Resolve(s)
	r.Fields["image"], r.ObjectFields["name"] = "x", "x"
	if s.Fields["image"] != "image" || s.ObjectFields["name"] != "metadata.name" || r.Path != "$" {
		t.Errorf("Resolve = %+v", r)
	}
	if d := Describe(s); d.Shape != check.ShapeRecord || strings.Join(d.Fields, ",") != "image,name,replicas" || d.Scope != check.ScopeLive {
		t.Errorf("Describe = %+v", d)
	}
	if p := Place(Spec{Provider: "baremetal", As: "map"}); p.Path != "" {
		t.Errorf("Place of another provider's entry writes the path %q", p.Path)
	}
}
