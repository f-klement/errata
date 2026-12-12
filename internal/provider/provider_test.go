package provider

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
)

type fake struct {
	name string
	caps Capabilities
}

func (f fake) Name() string               { return f.name }
func (f fake) Capabilities() Capabilities { return f.caps }
func (fake) Render(context.Context, Source) ([]Object, error) {
	return nil, errors.New("fake renders nothing")
}

// faulty is a provider errata found and cannot run.
type faulty struct{ fake }

func (faulty) Fault() error { return errors.New("the build differs from its pin") }

func (faulty) Lacks(string) string { return "" }

// explained is a provider that gives its own reasons, as the plugin host's
// does.
type explained struct {
	fake
	why string
}

func (explained) Fault() error { return nil }

func (e explained) Lacks(op string) string {
	if e.caps.has(op) {
		return ""
	}
	return e.why
}

// A check reaches its scope when the provider it names is installed and
// has the operation the scope needs: none for repo, read for live and
// predict for applied; a provider that explains itself gives the gap's
// reason. Planted breaks: applied needing read; the name not compared, so
// any provider served every check; Lacks not asked.
func TestReach(t *testing.T) {
	k := func(caps Capabilities) []Provider { return []Provider{fake{"kube", caps}} }
	cases := []struct {
		ps    []Provider
		name  string
		scope check.Scope
		gap   string
	}{
		{nil, "", check.ScopeRepo, ""},
		{k(Capabilities{Read: true}), "kube", check.ScopeLive, ""},
		{k(Capabilities{Predict: true}), "kube", check.ScopeApplied, ""},
		{nil, "kube", check.ScopeLive, "no installed plugin provides read: no provider named kube was loaded"},
		{k(Capabilities{Read: true, Predict: true}), "other", check.ScopeApplied, "no installed plugin provides predict: no provider named other was loaded"},
		{k(Capabilities{Read: true}), "kube", check.ScopeApplied, "no installed plugin provides predict: provider kube provides read"},
		{k(Capabilities{Render: true, Predict: true}), "kube", check.ScopeLive, "no installed plugin provides read: provider kube provides render, predict"},
		{k(Capabilities{}), "kube", check.ScopeLive, "no installed plugin provides read: provider kube provides none of render, read and predict"},
		{[]Provider{explained{fake{"kube", Capabilities{Read: true}}, "it is away"}}, "kube", check.ScopeApplied, "no installed plugin provides predict: it is away"},
		{[]Provider{explained{fake{"kube", Capabilities{Read: true}}, "it is away"}}, "kube", check.ScopeLive, ""},
		{nil, "kube", "other", "unknown scope other"},
	}
	for _, tc := range cases {
		gap, fault := Reach(tc.ps, []string{tc.name}, tc.scope)
		if gap != tc.gap || fault != nil {
			t.Errorf("Reach(%v, %s, %s) = %q, %v, want %q", tc.ps, tc.name, tc.scope, gap, fault, tc.gap)
		}
	}
}

// A provider that says it cannot run makes Reach return its fault and no
// gap, whatever it would provide. Planted break: the Fault method not
// asked, which made a faulty provider a skip.
func TestReachReturnsAFault(t *testing.T) {
	gap, fault := Reach([]Provider{faulty{fake{"kube", Capabilities{Read: true}}}}, []string{"kube"}, check.ScopeLive)
	if gap != "" || fault == nil || fault.Error() != "the build differs from its pin" {
		t.Fatalf("Reach = %q, %v", gap, fault)
	}
	if gap, fault := Reach([]Provider{faulty{fake{"kube", Capabilities{Read: true}}}}, []string{"kube"}, check.ScopeRepo); gap != "" || fault != nil {
		t.Fatalf("a repo check reached %q, %v", gap, fault)
	}
}

// A check of several providers (ADR 0038) reaches its scope only when
// each of them can: the gap names each that cannot, in the order the check
// lists them, and none that can; a fault of any of them makes it unknown,
// whatever another lacks. A live check that names none reaches nothing.
// Planted breaks: Reach asking the first name alone; the gap naming only
// the first that cannot; a gap returned before a later provider's fault;
// a check of no provider read as one every provider reaches.
func TestReachEachProviderOfACheck(t *testing.T) {
	kube := fake{"kubernetes", Capabilities{Read: true}}
	metal := fake{"baremetal", Capabilities{Read: true}}
	both := []string{"baremetal", "kubernetes"}
	for name, tc := range map[string]struct {
		ps    []Provider
		gap   string
		fault string
	}{
		"both installed":      {[]Provider{kube, metal}, "", ""},
		"kubernetes alone":    {[]Provider{kube}, "no installed plugin provides read: no provider named baremetal was loaded", ""},
		"baremetal alone":     {[]Provider{metal}, "no installed plugin provides read: no provider named kubernetes was loaded", ""},
		"neither":             {nil, "no installed plugin provides read: no provider named baremetal was loaded; and no provider named kubernetes was loaded", ""},
		"one renders":         {[]Provider{metal, fake{"kubernetes", Capabilities{Render: true}}}, "no installed plugin provides read: provider kubernetes provides render", ""},
		"a fault after a gap": {[]Provider{faulty{kube}}, "", "the build differs from its pin"},
	} {
		gap, fault := Reach(tc.ps, both, check.ScopeLive)
		if gap != tc.gap || (fault == nil) != (tc.fault == "") || fault != nil && fault.Error() != tc.fault {
			t.Errorf("%s: Reach = %q, %v; want %q, %q", name, gap, fault, tc.gap, tc.fault)
		}
	}
	for _, names := range [][]string{nil, {}} {
		if gap, fault := Reach([]Provider{kube, metal}, names, check.ScopeLive); gap != "no installed plugin provides read: the check names no provider" || fault != nil {
			t.Errorf("Reach of no provider = %q, %v; want the check skipped", gap, fault)
		}
	}
}

func genCaps() *rapid.Generator[Capabilities] {
	return rapid.Custom(func(t *rapid.T) Capabilities {
		return Capabilities{rapid.Bool().Draw(t, "render"), rapid.Bool().Draw(t, "read"), rapid.Bool().Draw(t, "predict")}
	})
}

// Installing another provider never takes a scope away from a check, and a
// check reaches its scope exactly when the provider it names has the
// operation.
func TestPropertyAnotherProviderTakesNothingAway(t *testing.T) {
	names := []string{"a", "b", "c"}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, len(names)).Draw(t, "n")
		var ps []Provider
		for _, name := range names[:n] {
			ps = append(ps, fake{name, genCaps().Draw(t, "caps")})
		}
		name := rapid.SampledFrom(names).Draw(t, "name")
		scope := rapid.SampledFrom(check.Scopes).Draw(t, "scope")
		gap, _ := Reach(ps, []string{name}, scope)
		want := scope == check.ScopeRepo
		for _, p := range ps {
			if p.Name() == name {
				want = want || p.Capabilities().has(operations[scope])
			}
		}
		if (gap == "") != want {
			t.Fatalf("Reach(%v, %s, %s) = %q, want reached %v", ps, name, scope, gap, want)
		}
		more := slices.Concat(ps, []Provider{fake{"d", genCaps().Draw(t, "extra")}})
		if again, _ := Reach(more, []string{name}, scope); gap == "" && again != "" {
			t.Fatalf("adding a provider lost %s for %s: %q", scope, name, again)
		}
	})
}

func TestSourceCheck(t *testing.T) {
	src := Source{Dir: "chart", Files: []File{{Path: "chart/Chart.yaml"}, {Path: "chart/templates/cm.yaml"}}}
	cm := Object{File: "chart/templates/cm.yaml", APIVersion: "v1", Kind: "ConfigMap", Name: "a"}
	cases := []struct {
		name string
		objs []Object
		want string
	}{
		{"none", nil, ""},
		{"from a given file", []Object{cm, {File: "chart/Chart.yaml", Kind: "ConfigMap", Name: "b"}}, ""},
		{"from a file not given", []Object{cm, {File: "chart/templates/other.yaml", Kind: "Secret", Name: "s"}}, `rendered object 2 (Secret s) names the file "chart/templates/other.yaml", which the render was not given`},
		{"no kind", []Object{{File: "chart/templates/cm.yaml", Name: "a"}}, "rendered object 1 from chart/templates/cm.yaml has no kind or no name"},
		{"no name", []Object{{File: "chart/templates/cm.yaml", Kind: "ConfigMap"}}, "rendered object 1 from chart/templates/cm.yaml has no kind or no name"},
	}
	for _, tc := range cases {
		err := src.Check(tc.objs)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}

// A setting of a render source reads a string as a list of one, a list as
// itself, and refuses anything else. Planted breaks: either parse's error
// test negated, which refused a string, read a list as one empty string,
// refused a list, or read a number as no value.
func TestASettingIsAStringOrAList(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      Settings
		err       string
	}{
		{"a string", `"a.yaml"`, Settings{"a.yaml"}, ""},
		{"an empty string", `""`, Settings{""}, ""},
		{"a list", `["a.yaml", "b.yaml"]`, Settings{"a.yaml", "b.yaml"}, ""},
		{"a list of one", `["a.yaml"]`, Settings{"a.yaml"}, ""},
		{"an empty list", `[]`, Settings{}, ""},
		{"a number", `1`, nil, "a setting is a string or a list of strings"},
		{"a map", `{"a": "b"}`, nil, "a setting is a string or a list of strings"},
		{"a list holding a number", `["a", 1]`, nil, "a setting is a string or a list of strings"},
	} {
		var src RenderSource
		err := json.Unmarshal([]byte(`{"provider": "helm", "dir": "chart", "settings": {"values": `+tc.raw+`}}`), &src)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: got %v %q, want the error %q", tc.name, err, src.Settings["values"], tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		got, ok := src.Settings["values"]
		if !ok || got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A provider that cannot render says so through its error, and the fakes
// the engine's tests use satisfy the interface with Render.
func TestFakeRenders(t *testing.T) {
	var p Provider = fake{}
	if objs, err := p.Render(context.Background(), Source{}); err == nil || objs != nil {
		t.Fatalf("Render = %v, %v; want the fake's error", objs, err)
	}
}

// A read's objects each name a kind and a name, and those of the kind,
// namespace and name the query selects. A read of orphans holds the
// reconciler it names first, then orphans of any kind, and a reply with no
// reconciler is refused, never read as no orphans. Planted breaks: the
// namespace compared when the query names none; the name not compared;
// the orphans' query holding no reconciler passed; the first object of
// the orphans' query not held to it.
func TestQueryCheckHoldsObjectsToTheSelector(t *testing.T) {
	obj := func(kind, ns, name string) Object {
		return Object{File: "f.json", Kind: kind, Namespace: ns, Name: name}
	}
	orphans := Query{APIVersion: "argoproj.io/v1alpha1", Kind: "Application", Namespace: "argocd", Name: "shop", Orphans: true}
	for _, c := range []struct {
		q    Query
		objs []Object
		want string
	}{
		{Query{Kind: "Deployment"}, []Object{obj("Deployment", "a", "x"), obj("Deployment", "b", "y")}, ""},
		{Query{Kind: "Deployment", Namespace: "a", Name: "x"}, []Object{obj("Deployment", "a", "x")}, ""},
		{Query{Kind: "Deployment"}, []Object{obj("Deployment", "a", "")}, "read object 1 from f.json has no kind or no name"},
		{Query{Kind: "Deployment"}, []Object{obj("Service", "a", "x")}, "read object 1 from f.json is Service a/x, which the read did not select"},
		{Query{Kind: "Deployment", Namespace: "a"}, []Object{obj("Deployment", "a", "x"), obj("Deployment", "b", "x")}, "read object 2"},
		{Query{Kind: "Deployment", Name: "x"}, []Object{obj("Deployment", "a", "y")}, "which the read did not select"},
		{orphans, []Object{obj("Application", "argocd", "shop"), obj("Deployment", "prod", "old"), obj("ClusterRole", "", "old")}, ""},
		{orphans, nil, "the read of the orphans of Application argocd/shop returned no Application"},
		{orphans, []Object{obj("Deployment", "prod", "old")}, "read object 1 from f.json is Deployment prod/old, which the read did not select"},
		{orphans, []Object{obj("Application", "argocd", "shop"), obj("Deployment", "prod", "")}, "read object 2 from f.json has no kind or no name"},
	} {
		err := c.q.Check(c.objs)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v, want %q", c.q, err, c.want)
		}
	}
}
