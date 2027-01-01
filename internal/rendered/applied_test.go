package rendered

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// predictor renders as fake does, and predicts by returning objs, or the
// objects it was sent with replicas the server would set, recording what
// it was sent.
type predictor struct {
	fake
	predicted []provider.Object
	gap       string
	perr      error
	sent      *provider.Prediction
}

func (f predictor) Capabilities() provider.Capabilities {
	return provider.Capabilities{Render: true, Predict: !f.cannot}
}

func (f predictor) Predict(_ context.Context, p provider.Prediction) ([]provider.Object, string, error) {
	if f.sent != nil {
		*f.sent = p
	}
	return f.predicted, f.gap, f.perr
}

var manifests = map[string]string{
	"m/api.yaml":         "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\n",
	"m/web.yaml":         "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\n",
	"c/Chart.yaml":       "apiVersion: v2\nname: c\nversion: 0.1.0\n",
	"c/values.yaml":      "a: 1\n",
	"c/templates/a.yaml": "kind: Deployment\n",
	"c/templates/b.yaml": "kind: Deployment\n",
}

// appliedSpec is an entry of provider fake that reads spec.replicas in the
// objects obj selects, predicted from the files globs name.
func appliedSpec(obj k8s.Object, globs ...string) AppliedSpec {
	return AppliedSpec{Where: core.Where{Files: globs}, Provider: "fake", Select: Select{Object: obj, Path: "spec.replicas"}}
}

func runApplied(t *testing.T, s AppliedSpec, p provider.Provider, root string) ([]check.Value, error) {
	t.Helper()
	x, err := BuildApplied(s, p)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), root)
}

// Manifests go to the predict as the repository holds them, with the
// predict's settings in key order, and each value is read from what the
// predict returned, at the file its object came from. Planted breaks: the
// predict settings in another order than their keys'; Check of the
// predicted objects left out.
func TestAppliedReadsWhatThePredictReturns(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	var sent provider.Prediction
	p := predictor{predicted: []provider.Object{deployment("m/api.yaml", "api", "api:2.0", 3), deployment("m/web.yaml", "web", "web:1.0", 5)}, sent: &sent}
	s := appliedSpec(k8s.Object{Kind: "Deployment"}, "m/**")
	s.Predict = map[string]string{"namespace": "prod", "field_manager": "flux"}
	vs, err := runApplied(t, s, p, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].Text != "3" || vs[0].At != (check.Location{File: "m/api.yaml"}) || vs[1].Text != "5" || vs[1].At != (check.Location{File: "m/web.yaml"}) {
		t.Errorf("values = %+v", vs)
	}
	if len(sent.Files) != 2 || sent.Files[0].Path != "m/api.yaml" || string(sent.Files[1].Data) != manifests["m/web.yaml"] || sent.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("predict was sent %+v", sent)
	}
	if want := []provider.Setting{{Key: "field_manager", Value: "flux"}, {Key: "namespace", Value: "prod"}}; !slices.Equal(sent.Settings, want) {
		t.Errorf("predict settings = %v, want %v", sent.Settings, want)
	}
	p.predicted = []provider.Object{deployment("elsewhere.yaml", "api", "x", 1)}
	_, err = runApplied(t, s, p, root)
	extracttest.WantError(t, err, `applied: fake: predicted object 1 (Deployment api) names the file "elsewhere.yaml", which the predict was not given`)
}

// With dir, the chart renders first, with the render's settings, and the
// predict is sent the rendered objects under the files they came from,
// never the chart's sources. Planted breaks: the sources sent in place of
// the rendered objects; asFiles putting each object in a file of its own;
// the render's objects read in place of the predict's.
func TestAppliedRendersFirstWithADir(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	var src provider.Source
	var sent provider.Prediction
	p := predictor{fake: fake{got: &src, objs: []provider.Object{
		deployment("c/templates/a.yaml", "a", "a:1", 1), deployment("c/templates/b.yaml", "b", "b:1", 1), deployment("c/templates/a.yaml", "a2", "a:1", 1),
	}}, predicted: []provider.Object{deployment("c/templates/a.yaml", "a", "a:1", 4)}, sent: &sent}
	s := appliedSpec(k8s.Object{Kind: "Deployment"}, "c/**")
	s.Dir, s.Settings = "c", map[string]Settings{"release": {"api"}}
	vs, err := runApplied(t, s, p, root)
	if err != nil || len(vs) != 1 || vs[0].Text != "4" || vs[0].At.File != "c/templates/a.yaml" {
		t.Fatalf("values = %+v, %v", vs, err)
	}
	if src.Dir != "c" || len(src.Files) != 4 || !slices.Equal(src.Settings, []provider.Setting{{Key: "release", Value: "api"}}) {
		t.Errorf("render got %+v", src)
	}
	if len(sent.Files) != 2 || sent.Files[0].Path != "c/templates/a.yaml" || sent.Files[1].Path != "c/templates/b.yaml" {
		t.Fatalf("predict was sent %+v", sent.Files)
	}
	a := string(sent.Files[0].Data)
	if strings.Count(a, "---\n") != 2 || !strings.Contains(a, `"name":"a2"`) || strings.Contains(a, "apiVersion: v2") {
		t.Errorf("c/templates/a.yaml was sent as %q", a)
	}
	_, err = runApplied(t, s, predictor{fake: fake{err: errors.New("lookup")}}, root)
	extracttest.WantError(t, err, "applied: fake could not render c: lookup")
}

// The render of an entry with dir is told it feeds a predict and that
// predict's settings, and the predict is told the render's settings, each
// as the entry writes them: which of them say where the objects are
// applied is the provider's to know, so errata adds none to the other's.
// Without dir the predict is told no render. Planted breaks: the render
// not told it feeds a predict; the render's settings not sent to the
// predict; the render's namespace copied into the predict's settings.
func TestAnAppliedDirTellsEachSideTheOthersSettings(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	render := map[string]Settings{"namespace": {"prod"}, "release": {"api"}}
	rendered := []provider.Setting{{Key: "namespace", Value: "prod"}, {Key: "release", Value: "api"}}
	flux := []provider.Setting{{Key: "field_manager", Value: "flux"}}
	for _, dir := range []string{"c", ""} {
		var src provider.Source
		var sent provider.Prediction
		obj := []provider.Object{deployment("c/templates/a.yaml", "a", "a:1", 1)}
		p := predictor{fake: fake{got: &src, objs: obj}, predicted: obj, sent: &sent}
		s := appliedSpec(k8s.Object{Kind: "Deployment"}, "c/**")
		s.Predict = map[string]string{"field_manager": "flux"}
		want := []provider.Setting(nil)
		if dir != "" {
			s.Dir, s.Settings, want = dir, render, rendered
		}
		if _, err := runApplied(t, s, p, root); err != nil || !slices.Equal(sent.Settings, flux) || !slices.Equal(sent.Render, want) {
			t.Errorf("dir %q: predict sent %+v and %+v, %v, want %+v and %+v", dir, sent.Settings, sent.Render, err, flux, want)
		}
		if dir != "" && (!src.Applied || !slices.Equal(src.Predict, flux) || !slices.Equal(src.Settings, rendered)) {
			t.Errorf("render got %+v", src)
		}
	}
}

// An entry with dir reads its files as rendered does: files that leave
// out a file git tracks under dir, a file git does not track, a file below
// a directory a sparse checkout leaves out and a submodule that meets dir
// are each refused before the render, naming the kind, since a clone as a
// reconciler renders it holds what git tracks; files that cover dir render
// and predict, and the value reads as the predict returns it, literal.
// Planted breaks: ExtractWith reading the files without tree.read's
// checks; covers listing no file under dir; untracked not called; the
// submodule check skipped; checkTree leaving under unset with a dir.
func TestAnAppliedDirReadsAsRenderedReads(t *testing.T) {
	obj := []provider.Object{deployment("c/templates/a.yaml", "a", "a:1", 6)}
	try := func(root string, files ...string) (provider.Source, []check.Value, error) {
		t.Helper()
		var src provider.Source
		s := appliedSpec(k8s.Object{Kind: "Deployment"}, files...)
		s.Dir = "c"
		vs, err := runApplied(t, s, predictor{fake: fake{got: &src, objs: obj}, predicted: obj}, root)
		return src, vs, err
	}
	root := extracttest.Tracked(t, manifests)
	src, vs, err := try(root, "c/**")
	if err != nil || len(vs) != 1 || vs[0].Text != "6" || vs[0].NotLiteral || len(src.Files) != 4 {
		t.Fatalf("files that cover dir: values %+v, %v, render got %d files", vs, err, len(src.Files))
	}
	untracked := filepath.Join(root, "c", "templates", "extra.yaml")
	if err := os.WriteFile(untracked, []byte("kind: Deployment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sparse := extracttest.Sparse(t, manifests, true, "c")
	if err := os.MkdirAll(filepath.Join(sparse, "m"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sparse, "m", "new.yaml"), []byte("kind: Deployment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := extracttest.Tracked(t, manifests)
	gitIn(t, sub, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",c/charts/sub")
	for _, c := range []struct {
		root  string
		files []string
		want  string
	}{
		{root, []string{"c/Chart.yaml", "c/templates/*.yaml"}, `applied: files leave out "c/values.yaml", under dir c; a render reads the whole directory, so name every file under it, such as [c/**]`},
		{root, []string{"c/Chart.yaml", "c/values.yaml", "c/templates/a.yaml"}, `applied: files leave out "c/templates/b.yaml", under dir c`},
		{root, []string{"c/**", "c/templates/extra.yaml"}, `applied: files name "c/templates/extra.yaml", which git does not track, so a clone may not hold it`},
		{sparse, []string{"c/**", "m/new.yaml"}, `applied: files name "m/new.yaml", below "m/", which a sparse checkout leaves out`},
		{sub, []string{"c/**"}, `applied: dir "c" meets the submodule "c/charts/sub", whose files git's index does not list`},
	} {
		src, _, err := try(c.root, c.files...)
		extracttest.WantError(t, err, c.want)
		if src.Dir != "" {
			t.Errorf("files %v rendered: %+v", c.files, src)
		}
	}
}

// A live system the provider cannot reach is check.Unreached, which skips
// the rule; a provider that does not predict or is not installed, and a
// predict that fails, are errors, which make it unknown
// (TestAppliedRefusals for a refusal). Planted breaks: the reply's gap
// returned as an error; lacksPredict left out.
func TestAppliedGapsAndErrors(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	s := appliedSpec(k8s.Object{Kind: "Deployment"}, "m/**")
	_, err := runApplied(t, s, predictor{gap: `plugin errata-ext-fake says "no cluster"`}, root)
	var u *check.Unreached
	if !errors.As(err, &u) || u.Gap != `plugin errata-ext-fake says "no cluster"` {
		t.Errorf("gap: %v, want Unreached", err)
	}
	for _, tc := range []struct {
		p    provider.Provider
		want string
	}{
		{predictor{fake: fake{cannot: true}}, "applied: no installed plugin provides predict: provider fake does not predict"},
		{fake{}, "applied: no installed plugin provides predict: provider fake does not predict"},
		{missing{fake{}}, "applied: no installed plugin provides predict: errata-ext-fake is not installed; install it with errata plugin install fake (predict)"},
		{predictor{perr: errors.New("namespaces \"x\" not found")}, `applied: fake could not predict: namespaces "x" not found`},
	} {
		_, err := runApplied(t, s, tc.p, root)
		if errors.As(err, &u) {
			t.Errorf("%T is unreached: %v", tc.p, err)
		}
		extracttest.WantError(t, err, tc.want)
	}
}

// A refusal makes the rule false, a check.Refused naming the refused
// objects the entry selects, by kind, apiVersion, namespace (default for
// none) and name as the k8s reader selects them, with the system's
// message; a refusal of objects the entry does not select is an error,
// which makes it unknown, since whether the selected ones are applied
// beside it is the reconciler's. Planted breaks: the refusal wrapped as
// the predict's failure; every refused object named; a refusal of objects
// the entry does not select taken; Selects not reading apiVersion,
// namespace or name.
func TestAppliedRefusals(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	refusal := func(apiVersion, kind, ns, name string) provider.Refusal {
		return provider.Refusal{Object: provider.Object{File: "m/api.yaml", APIVersion: apiVersion, Kind: kind, Namespace: ns, Name: name}, Index: 1, Message: `admission webhook "x" denied the request: no`}
	}
	refused := &provider.Refused{Source: "plugin errata-ext-fake", Objects: []provider.Refusal{
		refusal("v1", "ConfigMap", "prod", "api"),
		refusal("apps/v1", "Deployment", "", "api"),
		refusal("apps/v1", "Deployment", "prod", "api"),
	}}
	const head = "plugin errata-ext-fake says the live system would refuse the apply:\n"
	line := func(kind string) string {
		return "m/api.yaml: object 1, " + kind + ` api: admission webhook "x" denied the request: no`
	}
	for _, tc := range []struct {
		sel  k8s.Object
		want string
	}{
		{k8s.Object{Kind: "Deployment"}, head + line("Deployment") + "\n" + line("Deployment")},
		{k8s.Object{Kind: "Deployment", Namespace: "default"}, head + line("Deployment")},
		{k8s.Object{Kind: "Deployment", Namespace: "prod", Name: "api", APIVersion: "apps/v1"}, head + line("Deployment")},
		{k8s.Object{Kind: "ConfigMap"}, head + line("ConfigMap")},
	} {
		_, err := runApplied(t, appliedSpec(tc.sel, "m/**"), predictor{perr: refused}, root)
		var r *check.Refused
		if !errors.As(err, &r) || r.Why != tc.want {
			t.Errorf("%+v: %v, want check.Refused %q", tc.sel, err, tc.want)
		}
	}
	for _, sel := range []k8s.Object{
		{Kind: "Deployment", Namespace: "staging"},
		{Kind: "Deployment", Name: "web"},
		{Kind: "Deployment", APIVersion: "apps/v1beta1"},
		{Kind: "Secret"},
	} {
		_, err := runApplied(t, appliedSpec(sel, "m/**"), predictor{perr: refused}, root)
		var r *check.Refused
		if errors.As(err, &r) || err == nil || !strings.HasPrefix(err.Error(), "applied: "+head) || !strings.Contains(err.Error(), "\nThe entry selects none of these objects") {
			t.Errorf("%+v: %v, want an error that the entry selects none", sel, err)
		}
	}
}

// Globs that match no file predict nothing.
func TestAppliedNoFilePredictsNothing(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	var sent provider.Prediction
	vs, err := runApplied(t, appliedSpec(k8s.Object{Kind: "Deployment"}, "none/**"), predictor{sent: &sent}, root)
	if err != nil || vs == nil || len(vs) != 0 || sent.Files != nil {
		t.Fatalf("values = %v, %v, predict got %+v", vs, err, sent)
	}
}

func TestBuildAppliedRefuses(t *testing.T) {
	ok := appliedSpec(k8s.Object{Kind: "Deployment"}, "m/**")
	for _, tc := range []struct {
		edit func(*AppliedSpec)
		want string
	}{
		{func(s *AppliedSpec) { s.Provider = "" }, "provider names no plugin"},
		{func(s *AppliedSpec) { s.Settings = map[string]Settings{"release": {"x"}} }, "settings are a render's"},
		{func(s *AppliedSpec) { s.Files = nil }, "write files"},
		{func(s *AppliedSpec) { s.File = "m/api.yaml" }, "write files"},
		{func(s *AppliedSpec) { s.Object.Kind = "" }, "applied: k8s"},
		{func(s *AppliedSpec) { s.Files = []string{"/abs"} }, "applied"},
		{func(s *AppliedSpec) { s.Dir, s.Files = "c[1]", []string{`c\[1\]/**`} }, `applied: dir "c[1]" holds one of`},
	} {
		s := ok
		tc.edit(&s)
		_, err := BuildApplied(s, fake{})
		extracttest.WantError(t, err, tc.want)
	}
	if _, err := BuildApplied(ok, nil); err == nil || err.Error() != "applied: no provider fake was loaded" {
		t.Errorf("Build with no provider: %v", err)
	}
	if d := DescribeApplied(ok); d.Label != AppliedKey || !d.NotLiteral || d.Scope != check.ScopeApplied || d.Provider != "fake" {
		t.Errorf("Describe = %+v", d)
	}
}

// Place keeps only the files, and Resolve shares no settings with the
// spec. Planted break: ResolveApplied returning the predict map itself.
func TestPlaceAndResolveApplied(t *testing.T) {
	s := appliedSpec(k8s.Object{Kind: "Deployment"}, "./m/api.yaml", "c/**")
	s.MaxBytes, s.Predict, s.Settings = 9, map[string]string{"field_manager": "flux"}, map[string]Settings{"values": {"a.yaml"}}
	if p := PlaceApplied(s); !slices.Equal(p.Files, []string{"c/**", "m/api.yaml"}) || p.MaxBytes != 0 {
		t.Errorf("Place = %+v", p)
	}
	r := ResolveApplied(s)
	r.Predict["field_manager"] = "x"
	r.Settings["values"][0] = "b.yaml"
	if s.Predict["field_manager"] != "flux" || s.Settings["values"][0] != "a.yaml" || r.MaxBytes != 9 {
		t.Errorf("Resolve shared the settings: %v %v", s.Predict, s.Settings)
	}
}

// A rendered object the provider marked not literal is still not literal
// once the predict returns it: the predict is sent the object without the
// mark, as the render's reply loses its annotation, and returns it with
// none, so the mark is carried from the render to the object the predict
// returns for it, by its file, kind and name. A predicted object that
// matches no rendered one of its file, such as one whose name the server
// chose, is not literal when any object of its file is not. An object
// with marked paths is not literal whole there. Planted breaks: the mark
// not carried; carried by file alone; the fallback for an object that
// matches none left out; carryMarks reading NotLiteral alone.
func TestAnAppliedDirKeepsTheRendersMark(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	a, b, a2 := deployment("c/templates/a.yaml", "a", "a:1", 1), deployment("c/templates/b.yaml", "b", "b:1", 2), deployment("c/templates/a.yaml", "a2", "a:1", 3)
	a.NotLiteral = true
	b.Marks = []string{"/spec/replicas"}
	chosen := deployment("c/templates/a.yaml", "a-x7k2p", "a:1", 4)
	p := predictor{fake: fake{objs: []provider.Object{a, b, a2}}, predicted: []provider.Object{
		deployment("c/templates/a.yaml", "a", "a:1", 1), deployment("c/templates/b.yaml", "b", "b:1", 2), deployment("c/templates/a.yaml", "a2", "a:1", 3), chosen,
	}}
	s := appliedSpec(k8s.Object{Kind: "Deployment"}, "c/**")
	s.Dir = "c"
	vs, err := runApplied(t, s, p, root)
	if err != nil || len(vs) != 4 {
		t.Fatalf("values = %+v, %v", vs, err)
	}
	for i, want := range []bool{true, true, false, true} {
		if vs[i].NotLiteral != want {
			t.Errorf("value %d (%s) not literal %v, want %v", i, vs[i].Text, vs[i].NotLiteral, want)
		}
	}
}

// An object the predict returns with marks of its own is not literal
// whole, as every object of an applied entry with marks is: the entry
// reads no path's mark, so a value beside the marked path, here
// spec.replicas beside a marked image, is not literal too, and one of an
// object without marks stays literal. Planted break: carryMarks reading
// the predicted object's NotLiteral alone.
func TestAPredictedObjectsOwnMarksMakeItWhole(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	api := deployment("m/api.yaml", "api", "api:2.0", 3)
	api.Marks = []string{"/spec/template/spec/containers/0/image"}
	p := predictor{predicted: []provider.Object{api, deployment("m/web.yaml", "web", "web:1.0", 5)}}
	vs, err := runApplied(t, appliedSpec(k8s.Object{Kind: "Deployment"}, "m/**"), p, root)
	if err != nil || len(vs) != 2 {
		t.Fatalf("values = %+v, %v", vs, err)
	}
	if !vs[0].NotLiteral || vs[1].NotLiteral {
		t.Errorf("not literal = %v, %v, want true, false", vs[0].NotLiteral, vs[1].NotLiteral)
	}
}

// An applied read of no value is an error for an object whose source
// varies that the entry selects, naming the kind of the entry and the
// object (#462). Where the object is marked whole its name and namespace
// may be what varies, so the entry selects it by its kind alone; where
// only a path is marked they are literal, and a read of another name
// beside it stays empty, while a read of the object itself is unknown at
// the object's grain. A read of another kind, and a read of objects that
// do not vary, stay empty. Planted breaks: the empty read left unchecked;
// the error named the rendered kind; the selector's name and namespace
// kept for an object marked whole; the kind dropped from the check; the
// name cleared for an object with a marked path.
func TestAnEmptyAppliedReadBesideAWholeMarkIsUnknown(t *testing.T) {
	root := extracttest.Tracked(t, manifests)
	api := deployment("m/api.yaml", "api", "api:1.0", 1)
	api.Namespace = "prod"
	api.Doc["metadata"].(map[string]any)["namespace"] = "prod"
	varying := deployment("m/web.yaml", "web", "web:1.0", 2)
	varying.NotLiteral = true
	pathMarked := deployment("m/web.yaml", "web", "web:1.0", 2)
	pathMarked.Marks = []string{"/spec/template/spec/containers/0/image"}
	cfg := provider.Object{File: "m/api.yaml", APIVersion: "v1", Kind: "ConfigMap", Name: "api", Doc: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "api"}}}
	read := func(obj k8s.Object, predicted ...provider.Object) ([]check.Value, error) {
		s := appliedSpec(obj, "m/**")
		s.Path = "spec.hostNetwork"
		return runApplied(t, s, predictor{predicted: predicted}, root)
	}
	for name, c := range map[string]struct {
		sel  k8s.Object
		objs []provider.Object
	}{
		"by name beside a whole mark":      {k8s.Object{Kind: "Deployment", Name: "api"}, []provider.Object{api, varying}},
		"by namespace beside a whole mark": {k8s.Object{Kind: "Deployment", Namespace: "prod"}, []provider.Object{api, varying}},
		"the path marked object itself":    {k8s.Object{Kind: "Deployment", Name: "web"}, []provider.Object{api, pathMarked}},
	} {
		vs, err := read(c.sel, c.objs...)
		if err == nil || !strings.HasPrefix(err.Error(), "applied: the path selects no value of the Deployment web from m/web.yaml, where fake marks it whole") {
			t.Errorf("%s: %v, %v; want an applied error naming web", name, vs, err)
		}
	}
	for name, c := range map[string]struct {
		sel  k8s.Object
		objs []provider.Object
	}{
		"another kind":            {k8s.Object{Kind: "ConfigMap", Name: "api"}, []provider.Object{cfg, varying}},
		"by name beside a path":   {k8s.Object{Kind: "Deployment", Name: "api"}, []provider.Object{api, pathMarked}},
		"by namespace beside one": {k8s.Object{Kind: "Deployment", Namespace: "prod"}, []provider.Object{api, pathMarked}},
		"no varying":              {k8s.Object{Kind: "Deployment"}, []provider.Object{api, deployment("m/web.yaml", "web", "web:1.0", 2)}},
	} {
		if vs, err := read(c.sel, c.objs...); err != nil || len(vs) != 0 {
			t.Errorf("%s: %v, %v; want an empty read", name, vs, err)
		}
	}
}

// carryMarks says an object's name, namespace or apiVersion may move in
// another render where the rendered object it matches is marked whole,
// where the predict reply marks it whole itself, and where it matches no
// rendered object in a file with a mark; a mark of a path, the render's
// or the reply's, leaves them literal. Planted breaks: each of the three
// left out; moved read from the object's NotLiteral after carryMarks
// sets it.
func TestCarryMarksSaysWhichObjectsMayMove(t *testing.T) {
	whole, path, steady := deployment("c/a.yaml", "a", "a:1", 1), deployment("c/b.yaml", "b", "b:1", 1), deployment("c/c.yaml", "c", "c:1", 1)
	whole.NotLiteral = true
	path.Marks = []string{"/spec/replicas"}
	replyWhole, replyPath := deployment("c/c.yaml", "c", "c:1", 1), deployment("c/c.yaml", "c", "c:1", 1)
	replyWhole.NotLiteral = true
	replyPath.Marks = []string{"/spec/replicas"}
	_, moved := carryMarks([]provider.Object{whole, path, steady}, []provider.Object{
		deployment("c/a.yaml", "a", "a:1", 1), deployment("c/b.yaml", "b", "b:1", 1), deployment("c/b.yaml", "b-x7k2p", "b:1", 1),
		deployment("c/c.yaml", "c", "c:1", 1), replyWhole, replyPath,
	})
	if want := []bool{true, false, true, false, true, false}; !slices.Equal(moved, want) {
		t.Errorf("moved = %v, want %v", moved, want)
	}
}
