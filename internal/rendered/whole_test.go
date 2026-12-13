package rendered

import (
	"maps"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// cronJob is a CronJob from file named name, with ttl as its job's
// ttlSecondsAfterFinished, or none when ttl is 0.
func cronJob(file, name string, ttl int) provider.Object {
	job := map[string]any{"backoffLimit": 2}
	if ttl != 0 {
		job["ttlSecondsAfterFinished"] = ttl
	}
	return provider.Object{File: file, APIVersion: "batch/v1", Kind: "CronJob", Name: name, Doc: map[string]any{
		"apiVersion": "batch/v1", "kind": "CronJob", "metadata": map[string]any{"name": name},
		"spec": map[string]any{"jobTemplate": map[string]any{"spec": job}},
	}}
}

// cronJobs are three rendered CronJobs, the second without a ttl.
var cronJobs = []provider.Object{
	cronJob("c/templates/backup.yaml", "backup", 900),
	cronJob("c/templates/prune.yaml", "prune", 0),
	cronJob("c/templates/report.yaml", "report", 600),
}

// cronChart is chart with a template of each of cronJobs.
func cronChart() map[string]string {
	files := maps.Clone(chart)
	for _, o := range cronJobs {
		files[o.File] = "kind: CronJob\n"
	}
	return files
}

// recordSpec reads each CronJob's name and ttl as a record, with no path.
func recordSpec() Spec {
	s := spec("", k8s.Object{Kind: "CronJob"})
	s.As, s.Fields = "record", map[string]string{"name": "metadata.name", "ttl": "spec.jobTemplate.spec.ttlSecondsAfterFinished"}
	return s
}

// shown lists whole values as "shown@place", with a ! after a not literal
// one, and the place of each field after it.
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

// A rendered record keeps each object's fields together, the record and
// every field of it at the file its object came from, line 0, since a
// rendered line is no line of that file; as: map hands a node whole the
// same way. Planted breaks: placed moving the value and not its nodes (the
// fields keep the stream's lines); As and Fields not handed to the k8s
// reader.
func TestARenderedRecordKeepsItsObjectsPlace(t *testing.T) {
	root := extracttest.Tracked(t, cronChart())
	vs, err := run(t, recordSpec(), fake{objs: cronJobs}, root)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name": "backup", "ttl": "900"}@c/templates/backup.yaml|name@c/templates/backup.yaml|ttl@c/templates/backup.yaml ` +
		`{"name": "prune"}@c/templates/prune.yaml|name@c/templates/prune.yaml ` +
		`{"name": "report", "ttl": "600"}@c/templates/report.yaml|name@c/templates/report.yaml|ttl@c/templates/report.yaml`
	if got := shown(vs); got != want {
		t.Errorf("records:\n got %s\nwant %s", got, want)
	}
	m := spec("spec.jobTemplate", k8s.Object{Kind: "CronJob", Name: "prune"})
	m.As = "map"
	vs, err = run(t, m, fake{objs: cronJobs}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := shown(vs), `{"spec": {"backoffLimit": "2"}}@c/templates/prune.yaml|spec@c/templates/prune.yaml`; got != want {
		t.Errorf("map: got %s, want %s", got, want)
	}
	if vs[0].Data.Items[0].Items[0].At != (check.Location{File: "c/templates/prune.yaml"}) {
		t.Errorf("a node below the top sits at %v", vs[0].Data.Items[0].Items[0].At)
	}
}

// A rule over the records of three rendered CronJobs, one without a ttl,
// is false and names that CronJob at its file. Planted break: Describe
// leaving the shape flat (assert reads strings, and j.ttl does not load).
func TestARenderedRecordRuleNamesTheObjectThatBreaksIt(t *testing.T) {
	root := extracttest.Tracked(t, cronChart())
	s := recordSpec()
	x, err := Build(s, fake{objs: cronJobs})
	if err != nil {
		t.Fatal(err)
	}
	assert := "jobs.all(j, has(j.ttl) && int(j.ttl) >= 600)"
	exs := []check.NamedExtractor{{Name: "jobs", Extractor: x, Description: Describe(s)}}
	compiled, err := rule.Compile(assert, exs)
	if err != nil {
		t.Fatal(err)
	}
	c := check.Check{ID: "ttl", Reason: "r", Scope: check.ScopeRepo, Kind: &check.Rule{Extractors: exs, Assert: assert, Compiled: compiled}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	res := rule.Run(t.Context(), root, c)
	if res.Verdict != check.VerdictFalse || !strings.Contains(res.Message, `jobs[1] = {"name": "prune"} at c/templates/prune.yaml`) {
		t.Errorf("verdict %s, message %q; want false, naming prune at its template", res.Verdict, res.Message)
	}
}

// A rendered record of a container reads its object_fields from the
// object, so the container's image pairs with its Deployment's name and
// replicas. Planted breaks: the k8s reader not handed the fields, or not
// the object_fields.
func TestARenderedContainerRecordReadsObjectFieldsFromItsObject(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("", k8s.Object{Kind: "Deployment"})
	s.Container, s.As, s.Fields = "api", "record", map[string]string{"image": "image"}
	s.ObjectFields = map[string]string{"name": "metadata.name", "replicas": "spec.replicas"}
	vs, err := run(t, s, fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}}, root)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"image": "api:2.0", "name": "api", "replicas": "3"}@c/templates/api.yaml|image@c/templates/api.yaml|name@c/templates/api.yaml|replicas@c/templates/api.yaml ` +
		`{"image": "web:1.0", "name": "web", "replicas": "1"}@c/templates/web.yaml|image@c/templates/web.yaml|name@c/templates/web.yaml|replicas@c/templates/web.yaml`
	if got := shown(vs); got != want {
		t.Errorf("records:\n got %s\nwant %s", got, want)
	}
}

// rendered loads as and fields as yaml does, and refuses them in the cases
// yaml refuses them, with yaml's message under its own name, and
// object_fields as k8s does. Planted breaks: wholeSelector not checking as
// under the kind's name (the refusal reads "rendered: k8s:"); it checking
// fields alone.
func TestRenderedRefusesAsAndFieldsAsYamlDoes(t *testing.T) {
	for _, c := range []struct {
		as           string
		fields, objs map[string]string
		want         string
	}{
		{"list", nil, nil, `rendered: as "list" is not one errata reads`},
		{"", map[string]string{"a": "a"}, nil, "rendered: fields takes as: record"},
		{"record", nil, nil, "rendered: as: record takes fields"},
		{"record", map[string]string{"a": "x", "b": "x"}, nil, `rendered: fields: "a" and "b" both read the path "x"`},
		{"record", map[string]string{"in": "x"}, nil, `rendered: fields: "in" is a word CEL reserves`},
		{"record", map[string]string{"a": "x"}, map[string]string{"a": "y"}, `rendered: "a" is in both fields and object_fields`},
		{"map", nil, map[string]string{"a": "y"}, "rendered: object_fields takes as: record"},
	} {
		s := spec("$", k8s.Object{Kind: "CronJob"})
		s.As, s.Fields, s.ObjectFields = c.as, c.fields, c.objs
		_, err := Build(s, fake{})
		extracttest.WantError(t, err, c.want)
	}
	if _, err := Build(recordSpec(), fake{}); err != nil {
		t.Errorf("a record with no path does not load: %v", err)
	}
}

// A rendered value handed over whole is not literal when a flat value of
// it would be: its object is one the plugin cannot vouch for, or, where
// Flux substitutes, a key or a scalar of it holds a variable, past the
// bytes the map's text shows too; a $(NAME) the kubelet expands marks it as
// the k8s reader marks it. Planted breaks: placed testing the value's text
// for a Flux variable (the long map passes); Data.AnyText not testing keys
// (the key's variable passes); placed leaving the object's mark off a
// whole value.
func TestARenderedWholeValueKeepsItsMarks(t *testing.T) {
	flux := maps.Clone(chart)
	flux["clusters/apps.yaml"] = "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata: {name: apps}\nspec:\n  path: ./c\n  postBuild:\n    substitute: {tag: \"2.0\"}\n"
	vouched := deployment("c/templates/web.yaml", "web", "web:1.0", 1)
	unvouched := deployment("c/templates/api.yaml", "api", "api:1.0", 1)
	unvouched.NotLiteral = true
	long := deployment("c/templates/api.yaml", "long", "long:${tag}", 1)
	long.Doc["metadata"].(map[string]any)["annotations"] = map[string]any{"a": strings.Repeat("x", 300)}
	keyed := deployment("c/templates/api.yaml", "keyed", "k:1", 1)
	keyed.Doc["metadata"].(map[string]any)["labels"] = map[string]any{"${tag}": "owner"}
	expands := deployment("c/templates/api.yaml", "expands", "e:1", 1)
	expands.Doc["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["args"] = []any{"$(FLAGS)"}
	for _, c := range []struct {
		name  string
		files map[string]string
		objs  []provider.Object
		edit  func(*Spec)
		want  string
	}{
		{"an object the plugin cannot vouch for, map", chart, []provider.Object{unvouched, vouched}, func(s *Spec) { s.As = "map" }, "!-"},
		{"an object the plugin cannot vouch for, record", chart, []provider.Object{unvouched, vouched}, func(s *Spec) {
			s.As, s.Fields = "record", map[string]string{"r": "spec.replicas"}
		}, "!-"},
		{"a Flux variable past the shown text", flux, []provider.Object{long, vouched}, func(s *Spec) { s.As = "map" }, "!-"},
		{"a Flux variable, record", flux, []provider.Object{long, vouched}, func(s *Spec) {
			s.As, s.Fields = "record", map[string]string{"i": "spec.template.spec.containers[0].image"}
		}, "!-"},
		{"a Flux variable in a key", flux, []provider.Object{keyed, vouched}, func(s *Spec) { s.Path, s.As = "metadata", "map" }, "!-"},
		{"no Flux", chart, []provider.Object{long, vouched}, func(s *Spec) { s.As = "map" }, "--"},
		{"$(NAME), container map", chart, []provider.Object{expands, vouched}, func(s *Spec) { s.Container, s.As = "api", "map" }, "!-"},
	} {
		s := spec("", k8s.Object{Kind: "Deployment"})
		c.edit(&s)
		vs, err := run(t, s, fake{objs: c.objs}, extracttest.Tracked(t, c.files))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var marks strings.Builder
		for _, v := range vs {
			marks.WriteString(map[bool]string{true: "!", false: "-"}[v.NotLiteral])
		}
		if got := marks.String(); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// Place and Resolve write the path left out as $ under as: map and as:
// record, Resolve copies the fields and the object_fields, and Describe
// gives the shape, object_fields' names among the fields. Planted breaks:
// Place leaving the path out; Resolve sharing the fields or the
// object_fields; Describe leaving out the object_fields.
func TestPlaceResolveAndDescribeOfAsAndFields(t *testing.T) {
	s := recordSpec()
	if p := Place(s); p.Path != "$" {
		t.Errorf("Place path %q, want $", p.Path)
	}
	s.ObjectFields = map[string]string{"kind": "kind"}
	r := Resolve(s)
	r.Fields["name"], r.ObjectFields["kind"] = "x", "x"
	if s.Fields["name"] != "metadata.name" || s.ObjectFields["kind"] != "kind" || r.Path != "$" || r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve = %+v", r)
	}
	if d := Describe(s); d.Shape != check.ShapeRecord || strings.Join(d.Fields, ",") != "kind,name,ttl" {
		t.Errorf("Describe = %+v", d)
	}
}
