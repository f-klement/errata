package k8s

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/rule"
)

// shown lists whole values as "shown@file:line", with a ! after a not
// literal one, and each node of the value at its own line after it, as
// "|key@line" for each key of the top mapping.
func shown(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		var s strings.Builder
		s.WriteString(v.Text + mark + "@" + v.At.String())
		if v.Data != nil {
			for i, k := range v.Data.Keys {
				s.WriteString("|" + k + "@" + v.Data.Items[i].At.String())
			}
		}
		out = append(out, s.String())
	}
	return strings.Join(out, " ")
}

// cronJobs is three CronJobs, the second without a ttl.
const cronJobs = `apiVersion: batch/v1
kind: CronJob
metadata: {name: backup}
spec:
  jobTemplate:
    spec: {ttlSecondsAfterFinished: 900}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: prune}
spec:
  jobTemplate:
    spec: {backoffLimit: 2}
---
apiVersion: batch/v1
kind: CronJob
metadata: {name: report}
spec:
  jobTemplate:
    spec: {ttlSecondsAfterFinished: 600}
`

// cronJobRecord reads each CronJob's name and ttl as a record, with no
// path: the object whole.
var cronJobRecord = Spec{Object: Object{Kind: "CronJob"}, As: "record",
	Fields: map[string]string{"name": "metadata.name", "ttl": "spec.jobTemplate.spec.ttlSecondsAfterFinished"}}

// A record keeps the fields of one object together, each at its own line
// and the record at the object's, and a field the object lacks is left out.
// as: map with no path hands the object whole. Planted breaks: Fields not
// passed to the reading (flat values, refused as no scalar); the path left
// out not read as $ (path is required).
func TestK8sRecordsAndMapsOfObjects(t *testing.T) {
	files := map[string]string{"m.yaml": cronJobs}
	got := shown(extracttest.MustRun(t, build, withFile(cronJobRecord), extracttest.Tracked(t, files)))
	want := `{"name": "backup", "ttl": "900"}@m.yaml:1|name@m.yaml:3|ttl@m.yaml:6 ` +
		`{"name": "prune"}@m.yaml:8|name@m.yaml:10 ` +
		`{"name": "report", "ttl": "600"}@m.yaml:15|name@m.yaml:17|ttl@m.yaml:20`
	if got != want {
		t.Errorf("records:\n got %s\nwant %s", got, want)
	}
	m := Spec{Object: Object{Kind: "CronJob", Name: "prune"}, Path: "spec.jobTemplate", As: "map"}
	got = shown(extracttest.MustRun(t, build, withFile(m), extracttest.Tracked(t, files)))
	if want := `{"spec": {"backoffLimit": "2"}}@m.yaml:13|spec@m.yaml:13`; got != want {
		t.Errorf("map: got %s, want %s", got, want)
	}
	whole := Spec{Object: Object{Kind: "CronJob", Name: "prune"}, As: "map"}
	got = shown(extracttest.MustRun(t, build, withFile(whole), extracttest.Tracked(t, files)))
	if !strings.HasPrefix(got, `{"apiVersion": "batch/v1", "kind": "CronJob", "metadata": {"name": "prune"}, `) || !strings.Contains(got, "@m.yaml:8|apiVersion@m.yaml:8") {
		t.Errorf("the object whole: got %s", got)
	}
}

// withFile is s reading m.yaml.
func withFile(s Spec) Spec {
	s.File = "m.yaml"
	return s
}

// A rule over the records of three CronJobs, one without a ttl, is false
// and names that CronJob at its line. Planted break: Describe leaving the
// shape flat (j.ttl does not load over strings).
func TestK8sRecordRuleNamesTheObjectThatBreaksIt(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"m.yaml": cronJobs})
	s := withFile(cronJobRecord)
	x, err := build(s)
	if err != nil {
		t.Fatal(err)
	}
	res := runRule(t, root, x, Describe(s), "jobs.all(j, has(j.ttl) && int(j.ttl) >= 600)")
	if res.Verdict != check.VerdictFalse || !strings.Contains(res.Message, `jobs[1] = {"name": "prune"} at m.yaml:8`) {
		t.Errorf("verdict %s, message %q; want false, naming prune at m.yaml:8", res.Verdict, res.Message)
	}
}

// runRule runs assert over the values of x, described as d, named jobs,
// in a repo check under root.
func runRule(t *testing.T, root string, x check.Extractor, d check.Description, assert string) check.Result {
	t.Helper()
	exs := []check.NamedExtractor{{Name: "jobs", Extractor: x, Description: d}}
	compiled, err := rule.Compile(assert, exs)
	if err != nil {
		t.Fatal(err)
	}
	c := check.Check{ID: "ttl", Reason: "r", Scope: check.ScopeRepo, Kind: &check.Rule{Extractors: exs, Assert: assert, Compiled: compiled}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return rule.Run(t.Context(), root, c)
}

// pod is a Deployment whose container api drops ALL and mounts data, beside
// a sidecar, and whose pod has the volume data.
const pod = `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  template:
    spec:
      containers:
      - name: log
        image: log:1
      - name: api
        image: api:2
        securityContext: {capabilities: {drop: [ALL]}}
        volumeMounts: [{name: data, mountPath: /d}]
      volumes:
      - {name: data, emptyDir: {}}
`

// With container set, a record's fields read from the container, $
// included, and its object_fields from the object that holds it, so the
// container's dropped capabilities pair with its object's name and its
// pod's volumes in one record. The same holds for a volume mount. Planted
// breaks: Objects not passed to the reading (object_fields read from the
// container, which has no metadata); every record given the first root's
// object; record reading every field from the object; CheckObjectFields
// marking fields as object_fields; k8s.Build checking fields alone.
func TestK8sRecordOfAContainerReadsObjectFieldsFromItsObject(t *testing.T) {
	files := map[string]string{"m.yaml": pod + "---\n" + strings.Replace(pod, "{name: api}", "{name: web}", 1)}
	s := withFile(Spec{Object: Object{Kind: "Deployment"}, Container: "api", As: "record",
		Fields:       map[string]string{"drop": "securityContext.capabilities.drop", "self": "$.name", "meta": "$.metadata.name"},
		ObjectFields: map[string]string{"object": "metadata.name", "volumes": "spec.template.spec.volumes[*].name"}})
	got := shown(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
	want := `{"drop": ["ALL"], "object": "api", "self": "api", "volumes": "data"}@m.yaml:10|drop@m.yaml:12|object@m.yaml:3|self@m.yaml:10|volumes@m.yaml:15 ` +
		`{"drop": ["ALL"], "object": "web", "self": "api", "volumes": "data"}@m.yaml:26|drop@m.yaml:28|object@m.yaml:19|self@m.yaml:26|volumes@m.yaml:31`
	if got != want {
		t.Errorf("container records:\n got %s\nwant %s", got, want)
	}
	s.Volume, s.Fields, s.ObjectFields = "data", map[string]string{"at": "mountPath"}, map[string]string{"object": "metadata.name"}
	got = shown(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
	if want := `{"at": "/d", "object": "api"}@m.yaml:13|at@m.yaml:13|object@m.yaml:3 {"at": "/d", "object": "web"}@m.yaml:29|at@m.yaml:29|object@m.yaml:19`; got != want {
		t.Errorf("mount records:\n got %s\nwant %s", got, want)
	}
	m := withFile(Spec{Object: Object{Kind: "Deployment", Name: "api"}, Container: "api", As: "map"})
	got = shown(extracttest.MustRun(t, build, m, extracttest.Tracked(t, files)))
	if !strings.HasPrefix(got, `{"name": "api", "image": "api:2", `) {
		t.Errorf("the container whole: got %s", got)
	}
}

// When the node is the object, object_fields read the node, as fields do,
// so a record of object_fields alone is the record of the same fields.
// Planted break: CheckObjectFields requiring fields beside object_fields.
func TestK8sObjectFieldsOfTheObjectReadTheNode(t *testing.T) {
	files := map[string]string{"m.yaml": cronJobs}
	s := withFile(Spec{Object: Object{Kind: "CronJob"}, As: "record", ObjectFields: cronJobRecord.Fields})
	got := shown(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
	if want := shown(extracttest.MustRun(t, build, withFile(cronJobRecord), extracttest.Tracked(t, files))); got != want {
		t.Errorf("object_fields of the object:\n got %s\nwant %s", got, want)
	}
}

// k8s loads as and fields as yaml does, and refuses them in the cases yaml
// refuses them, with yaml's message under its own name; a record with no
// field, which may take object_fields here, is refused in
// TestK8sRefusesObjectFieldsAsItRefusesFields. Planted breaks: CheckAs not
// called (as: list loads); CheckFields not called.
func TestK8sRefusesAsAndFieldsAsYamlDoes(t *testing.T) {
	for _, c := range []struct {
		as     string
		fields map[string]string
	}{
		{"list", nil},
		{"", map[string]string{"a": "a"}},
		{"map", map[string]string{"a": "a"}},
		{"record", map[string]string{"a": "x", "b": "x"}},
		{"record", map[string]string{"1a": "x"}},
		{"record", map[string]string{"in": "x"}},
		{"record", map[string]string{"a": "x["}},
	} {
		_, yerr := yaml.Build(yaml.Spec{Where: core.Where{File: "m.yaml"}, Path: "$", As: c.as, Fields: c.fields}, parsers)
		if yerr == nil {
			t.Fatalf("yaml loads as %q, fields %v", c.as, c.fields)
		}
		_, err := build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Pod"}, Path: "$", As: c.as, Fields: c.fields})
		extracttest.WantError(t, err, "k8s:"+strings.TrimPrefix(yerr.Error(), "yaml:"))
	}
	_, err := build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Pod"}})
	extracttest.WantError(t, err, "k8s: path is required")
}

// object_fields is checked as fields is, under its own name, takes as:
// record, and names no field that fields names. A record with neither key
// is refused in words that name both, and an empty fields beside
// object_fields as an empty object_fields is. Planted breaks: the as:
// record test dropped (as: map loads object_fields); the empty map
// loaded; the name in both maps loaded; object_fields' names and paths
// left unchecked; their paths checked once only across both maps; the
// record with neither key refused with CheckFields' words; the empty
// fields beside object_fields loaded.
func TestK8sRefusesObjectFieldsAsItRefusesFields(t *testing.T) {
	for _, c := range []struct {
		as           string
		fields, objs map[string]string
		want         string
	}{
		{"", nil, map[string]string{"a": "a"}, "k8s: object_fields takes as: record, which reads each field from the object that holds the element the path selects into one record"},
		{"map", nil, map[string]string{"a": "a"}, "k8s: object_fields takes as: record"},
		{"record", nil, map[string]string{}, "k8s: object_fields names no field; name a path read from the object that holds the element, such as object_fields: {name: metadata.name}, or leave it out"},
		{"record", map[string]string{"a": "x"}, map[string]string{"a": "y"}, `k8s: "a" is in both fields and object_fields; a record holds each field once, so name one of them otherwise`},
		{"record", nil, map[string]string{"1a": "x"}, `k8s: object_fields: "1a" is no field name`},
		{"record", nil, map[string]string{"in": "x"}, `k8s: object_fields: "in" is a word CEL reserves`},
		{"record", nil, map[string]string{"a": "x["}, "k8s: object_fields: a: "},
		{"record", nil, map[string]string{"a": "x", "b": "x"}, `k8s: object_fields: "a" and "b" both read the path "x"`},
		{"record", map[string]string{"a": "x["}, map[string]string{"b": "y"}, "k8s: fields: a: "},
		{"record", map[string]string{}, map[string]string{"b": "y"}, "k8s: fields names no field; name a path read from the element the path selects, such as fields: {name: name}, or leave it out beside object_fields"},
		{"record", nil, nil, "k8s: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}, or object_fields, a name for each path read from the object that holds it"},
		{"record", map[string]string{}, nil, "k8s: as: record takes fields, a name for each path read from the element the path selects, such as fields: {name: name, url: url}, or object_fields"},
	} {
		_, err := build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "Pod"}, As: c.as, Fields: c.fields, ObjectFields: c.objs})
		extracttest.WantError(t, err, c.want)
	}
	if _, err := build(withFile(Spec{Object: Object{Kind: "Pod"}, As: "record", Fields: map[string]string{"a": "x"}, ObjectFields: map[string]string{"b": "x"}})); err != nil {
		t.Errorf("a field and an object field over one path, which read different nodes, do not load: %v", err)
	}
}

// A read under as: map or as: record refuses what yaml's refuses: a node
// that is no mapping under as: map, a scalar that holds none of the fields,
// and a field that selects more than one node, each at its line, as an
// unknown and never as a pass; a field of object_fields as a field, at its
// object's line. A field of object_fields found does not stand for the
// element's own fields, so a scalar beside mappings is still refused. A
// field and an object field over one path when the node is the object are
// refused as two fields over one path are. Planted breaks: the map's
// mapping check dropped; the count of what the element holds taken over
// object_fields too; the same path check dropped; the object field's
// refusal at the element's line.
func TestK8sWholeReadRefusesAsYamlDoes(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"m.yaml": cronJobs})
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Object: Object{Kind: "CronJob"}, Path: "metadata.name", As: "map"}, `m.yaml: path "metadata.name" selects a scalar at line 3, not a mapping`},
		{Spec{Object: Object{Kind: "CronJob"}, Path: "metadata.name", As: "record", Fields: map[string]string{"a": "a"}}, `m.yaml: path "metadata.name" selects a scalar at line 3, which holds none of the fields a`},
		{Spec{Object: Object{Kind: "CronJob"}, As: "record", Fields: map[string]string{"a": "[*]"}}, `m.yaml: path "$": field "a" selects 4 nodes in the element at line 1`},
		{Spec{Object: Object{Kind: "CronJob"}, Path: "metadata.name", As: "record", ObjectFields: map[string]string{"a": "a"}}, `m.yaml: path "metadata.name" selects a scalar at line 3, which holds none of the fields a`},
		{Spec{Object: Object{Kind: "CronJob"}, Path: "metadata", As: "record", ObjectFields: map[string]string{"a": "[*]"}}, `m.yaml: path "metadata": field "a" selects 4 nodes in its object at line 1`},
		{Spec{Object: Object{Kind: "CronJob"}, Path: "spec.jobTemplate.spec[*]", As: "record", Fields: map[string]string{"s": "spec"}, ObjectFields: map[string]string{"name": "metadata.name"}}, `m.yaml: path "spec.jobTemplate.spec[*]" selects a scalar at line 6, which holds none of the fields s;`},
		{Spec{Object: Object{Kind: "CronJob"}, As: "record", Fields: map[string]string{"a": "metadata.name"}, ObjectFields: map[string]string{"b": "metadata.name"}}, `m.yaml: path "$": field "a" of fields and "b" of object_fields both read the path "metadata.name" of the object, at line 3; two fields of one path hold the same node`},
	} {
		_, err := extracttest.Run(t, build, withFile(c.s), root)
		extracttest.WantError(t, err, c.want)
	}
}

// The kind functions write the path left out as $ under as: map and as:
// record, so the two spellings are one place, copy the fields and the
// object_fields, and describe the shape, object_fields' names among the
// fields. Planted breaks: Place leaving the path out; Resolve sharing the
// fields or the object_fields; Describe leaving out the object_fields.
func TestK8sKindFunctionsOfAsAndFields(t *testing.T) {
	s := Spec{Object: Object{Kind: "Pod"}, As: "record", Fields: map[string]string{"b": "b", "a": "a"}, ObjectFields: map[string]string{"c": "c"}}
	if p := Place(s); p.Path != "$" {
		t.Errorf("Place path %q, want $", p.Path)
	}
	r := Resolve(s)
	r.Fields["a"], r.ObjectFields["c"] = "x", "x"
	if s.Fields["a"] != "a" || s.ObjectFields["c"] != "c" || r.Path != "$" {
		t.Errorf("Resolve shares the fields or keeps the path out: %+v", r)
	}
	if d := Describe(s); d.Shape != check.ShapeRecord || strings.Join(d.Fields, ",") != "a,b,c" {
		t.Errorf("Describe = %+v", d)
	}
	if d := Describe(Spec{As: "map"}); d.Shape != check.ShapeMap || d.Fields != nil {
		t.Errorf("Describe of a map = %+v", d)
	}
	if p := Place(Spec{Path: ""}); p.Path != "" {
		t.Errorf("Place of a flat entry writes the path %q", p.Path)
	}
}

// marks lists whole values as "!" for a not literal one and "-" for a
// literal one.
func marks(vs []check.Value) string {
	var out strings.Builder
	for _, v := range vs {
		if v.NotLiteral {
			out.WriteString("!")
		} else {
			out.WriteString("-")
		}
	}
	return out.String()
}

// A value a flat read marks not literal keeps its mark inside a map and a
// record, for each source of the mark: a $(NAME) the kubelet expands, a
// template's tags and blocks, a tag errata does not know, a field the
// object is chosen by that the file only computes (which marks every value
// the rule reads, as it does flat ones), and a variable Flux
// substitutes, in a scalar or in a key. A record that holds no such value
// stays literal. The tags past the 256 bytes a map's text shows still mark
// it. Planted breaks: MarkTemplated testing the shown text alone (the long
// map passes); its lines asked without the nodes' (the block passes); it
// not testing keys (the key's tags pass); the record's computed flag not
// set from the object chosen; markVariables not testing keys (Flux's key
// passes).
func TestK8sNotLiteralKeepsItsMarkInAMapAndARecord(t *testing.T) {
	long := strings.Repeat("x", 300)
	tmpl := "kind: Deployment\nmetadata: {name: d, annotations: {a: " + long + "}, labels: {\"{{ team }}\": owner}}\nspec:\n  replicas: \"{{ replicas }}\"\n  # {% if x %}\n  paused: true\n  # {% endif %}\n  minReadySeconds: 5\n"
	tagged := "kind: Deployment\nmetadata: {name: d}\nspec:\n  replicas: !Ref r\n  paused: false\n"
	expands := pod + "---\n" + strings.Replace(strings.Replace(pod, "{name: api}", "{name: web}", 1), "image: api:2", "image: api:2\n        args: [\"$(FLAGS)\"]", 1)
	keyed := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\n  labels:\n    ${team}: owner\n"
	computed := strings.Replace(cronJobs, "kind: CronJob\nmetadata: {name: prune}", "kind: !Ref CronJob\nmetadata: {name: prune}", 1)
	for _, c := range []struct {
		name  string
		files map[string]string
		s     Spec
		want  string
	}{
		{"$(NAME), map of the container", map[string]string{"m.yaml": expands}, Spec{Object: Object{Kind: "Deployment"}, Container: "api", As: "map"}, "-!"},
		{"$(NAME), record of it", map[string]string{"m.yaml": expands}, Spec{Object: Object{Kind: "Deployment"}, Container: "api", As: "record", Fields: map[string]string{"args": "args", "image": "image"}}, "-!"},
		{"$(NAME), object_fields of the object", map[string]string{"m.yaml": expands}, Spec{Object: Object{Kind: "Deployment"}, Container: "api", As: "record", ObjectFields: map[string]string{"pod": "spec.template.spec"}}, "-!"},
		{"$(NAME), record without it", map[string]string{"m.yaml": expands}, Spec{Object: Object{Kind: "Deployment"}, Container: "api", As: "record", Fields: map[string]string{"image": "image"}}, "--"},
		{"template tags past the shown text", map[string]string{"d.yaml.j2": tmpl}, Spec{Object: Object{Kind: "Deployment"}, As: "map"}, "!"},
		{"template tags in a record", map[string]string{"d.yaml.j2": tmpl}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"r": "spec.replicas"}}, "!"},
		{"template block in a record", map[string]string{"d.yaml.j2": tmpl}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"p": "spec.paused"}}, "!"},
		{"template tags in a key", map[string]string{"d.yaml.j2": tmpl}, Spec{Object: Object{Kind: "Deployment"}, Path: "metadata.labels", As: "map"}, "!"},
		{"template, a record of neither", map[string]string{"d.yaml.j2": tmpl}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"m": "spec.minReadySeconds"}}, "-"},
		{"unknown tag, map", map[string]string{"m.yaml": tagged}, Spec{Object: Object{Kind: "Deployment"}, Path: "spec", As: "map"}, "!"},
		{"unknown tag, record", map[string]string{"m.yaml": tagged}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"r": "spec.replicas"}}, "!"},
		{"unknown tag, a record without it", map[string]string{"m.yaml": tagged}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"p": "spec.paused"}}, "-"},
		{"computed kind, record", map[string]string{"m.yaml": computed}, cronJobRecord, "!!!"},
		{"computed kind, map", map[string]string{"m.yaml": computed}, Spec{Object: Object{Kind: "CronJob"}, Path: "metadata", As: "map"}, "!!!"},
		{"Flux, map", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": substituted}, Spec{Object: Object{Kind: "Deployment"}, As: "map"}, "!"},
		{"Flux, record", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": substituted}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"r": "spec.replicas"}}, "!"},
		{"Flux, a record without one", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": substituted}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"p": "spec.paused"}}, "-"},
		{"Flux key, map", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": keyed}, Spec{Object: Object{Kind: "Deployment"}, Path: "metadata.labels", As: "map"}, "!"},
		{"Flux key, record", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": keyed}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"l": "metadata.labels"}}, "!"},
		{"Flux key, a record without it", map[string]string{"clusters/prod/apps.yaml": fluxApps, "m.yaml": keyed}, Spec{Object: Object{Kind: "Deployment"}, As: "record", Fields: map[string]string{"n": "metadata.name"}}, "-"},
	} {
		s := c.s
		for f := range c.files {
			if !strings.HasPrefix(f, "clusters/") {
				s.File = f
			}
		}
		if got := marks(extracttest.MustRun(t, build, s, extracttest.Tracked(t, c.files))); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// sharedSpec is a List of two Pods, the second sharing the first's pod
// spec through an alias.
const sharedSpec = `apiVersion: v1
kind: List
items:
- apiVersion: v1
  kind: Pod
  metadata: {name: p1}
  spec: &ps
    containers:
    - name: app
      image: a:1
- apiVersion: v1
  kind: Pod
  metadata: {name: p2}
  spec: *ps
`

// A container that a second object shares through an alias stands at the
// first object's lines, so the second object's record of it is at that
// object's line, not inside the first; its fields keep their nodes' lines,
// as flat values do. Planted break: the record always at the node's line.
func TestK8sRecordOfASharedNodeIsAtItsObject(t *testing.T) {
	s := withFile(Spec{Object: Object{Kind: "Pod"}, Container: "app", As: "record",
		Fields: map[string]string{"image": "image"}, ObjectFields: map[string]string{"pod": "metadata.name"}})
	got := shown(extracttest.MustRun(t, build, s, extracttest.Tracked(t, map[string]string{"m.yaml": sharedSpec})))
	want := `{"image": "a:1", "pod": "p1"}@m.yaml:9|image@m.yaml:10|pod@m.yaml:6 {"image": "a:1", "pod": "p2"}@m.yaml:11|image@m.yaml:10|pod@m.yaml:13`
	if got != want {
		t.Errorf("records of a shared container:\n got %s\nwant %s", got, want)
	}
}

// Records whose roots are parts of objects are selected one root at a
// time, and the nodes of every root together are held to MaxValues, with
// the refusal a selection of one root gets. Two objects of MaxValues/2+1
// items each stay light. Planted break: selectNodes' running check off
// (the records' walk refuses later, in other words).
func TestK8sRecordsOfEveryObjectAreHeldToMaxValues(t *testing.T) {
	doc := "kind: Thing\nmetadata: {name: a}\nitems: [" + strings.Repeat("1,", core.MaxValues/2) + "1]\n"
	file := doc + "---\n" + strings.Replace(doc, "{name: a}", "{name: b}", 1)
	s := withFile(Spec{Where: core.Where{MaxBytes: core.MaxMaxBytes}, Object: Object{Kind: "Thing"}, Path: "items[*]", As: "record",
		Fields: map[string]string{"v": "$"}, ObjectFields: map[string]string{"name": "metadata.name"}})
	_, err := extracttest.Run(t, build, s, extracttest.Repo(t, map[string]string{"m.yaml": file}))
	extracttest.WantError(t, err, "m.yaml: the extractor selects more than 100000 values, the limit")
}

// A field and an object field over two paths that reach one node are
// read and compared, as yaml compares two fields over two such paths: an
// index into the object that reaches the container, and a selector shared
// with the labels through an alias. Each rule holds where the values agree
// and is false where they differ. One path read from a container and from
// its object reaches two nodes, so it is read too. Planted breaks: the same
// path check comparing nodes rather than paths; the check made blind to
// whether the node is the object.
func TestK8sTwoPathsToOneNodeAreCompared(t *testing.T) {
	const podOf = "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n%s"
	const deploy = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: d\n  labels: &l {app: web}\nspec:\n  selector:\n    matchLabels: %s\n"
	first := Spec{Object: Object{Kind: "Pod"}, Container: "app", As: "record",
		Fields: map[string]string{"nm": "name"}, ObjectFields: map[string]string{"first": "spec.containers[0].name"}}
	shared := Spec{Object: Object{Kind: "Deployment"}, As: "record",
		Fields: map[string]string{"sel": "spec.selector.matchLabels"}, ObjectFields: map[string]string{"lab": "metadata.labels"}}
	for _, c := range []struct {
		name, file string
		s          Spec
		assert     string
		want       check.Verdict
	}{
		{"app is the first container", fmt.Sprintf(podOf, "  - {name: app}\n"), first, "jobs.all(x, x.nm == x.first)", check.VerdictTrue},
		{"app is the second container", fmt.Sprintf(podOf, "  - {name: log}\n  - {name: app}\n"), first, "jobs.all(x, x.nm == x.first)", check.VerdictFalse},
		{"the selector is the labels' alias", fmt.Sprintf(deploy, "*l"), shared, "jobs.all(x, x.sel == x.lab)", check.VerdictTrue},
		{"the selector is a mapping of its own", fmt.Sprintf(deploy, "{app: api}"), shared, "jobs.all(x, x.sel == x.lab)", check.VerdictFalse},
		{"one path from the container and its object", fmt.Sprintf(podOf, "  - {name: app}\n"), Spec{Object: Object{Kind: "Pod"}, Container: "app", As: "record",
			Fields: map[string]string{"c": "$"}, ObjectFields: map[string]string{"o": "$"}}, `jobs.all(x, x.c.name == "app" && x.o.kind == "Pod")`, check.VerdictTrue},
	} {
		root := extracttest.Tracked(t, map[string]string{"m.yaml": c.file})
		s := withFile(c.s)
		x, err := build(s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res := runRule(t, root, x, Describe(s), c.assert); res.Verdict != c.want {
			t.Errorf("%s: verdict %s, message %q; want %s", c.name, res.Verdict, res.Message, c.want)
		}
	}
}
