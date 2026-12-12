package live

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// countedCluster is fake, counting the reads it answers in n.
type countedCluster struct {
	fake
	n *int
}

func (c countedCluster) ReadObjects(ctx context.Context, q provider.Query) ([]provider.Object, string, error) {
	*c.n++
	return c.fake.ReadObjects(ctx, q)
}

// countedHost is host, counting the reads it answers in n.
type countedHost struct {
	host
	n *int
}

func (h countedHost) ReadFiles(ctx context.Context, spec json.RawMessage, maxBytes int64) ([]provider.File, string, error) {
	*h.n++
	return h.host.ReadFiles(ctx, spec, maxBytes)
}

// mixedRule is a live rule of two providers (ADR 0038): the replicas a
// host's file sets, read through h, agree with those of Deployment api,
// read through k with settle as its reconciler's state.
func mixedRule(t *testing.T, h, k provider.Provider, settle settling) check.Check {
	t.Helper()
	hs := hostSpec(t, `{"ini": {"key": "replicas"}}`)
	hx, err := Build(hs, h)
	if err != nil {
		t.Fatal(err)
	}
	ks := spec("spec.replicas", k8s.Object{Kind: "Deployment", Name: "api"})
	kx, err := Build(ks, k)
	if err != nil {
		t.Fatal(err)
	}
	kx.(*extractor).settle = settle
	c := check.Check{ID: "replicas-agree", Reason: "r", Scope: check.ScopeLive, Providers: []string{"baremetal", Kubernetes}, Kind: &check.Rule{
		Agree: []string{"host", "cluster"},
		Extractors: []check.NamedExtractor{
			{Name: "host", Extractor: hx, Description: Describe(hs)},
			{Name: "cluster", Extractor: kx, Description: Describe(ks)},
		},
	}}
	if err := c.Validate(); err != nil {
		t.Fatalf("the rule of two providers does not load: %v", err)
	}
	return c
}

// replicasFile is a host's reply that sets replicas to n.
func replicasFile(n string) []provider.File {
	return []provider.File{{Path: "etc/modprobe.d/x.conf", Data: []byte("replicas = " + n + "\n")}}
}

// A live rule with an entry of baremetal and one of kubernetes reads each
// provider once and compares what they read: true when the host's file and
// the cluster's object agree, false when they differ. Planted break: the
// rule running each extractor twice.
func TestALiveRuleReadsEachOfItsProvidersOnce(t *testing.T) {
	for _, tc := range []struct {
		host    string
		verdict check.Verdict
	}{{"2", check.VerdictTrue}, {"3", check.VerdictFalse}} {
		var hosts, clusters int
		h := countedHost{host{files: replicasFile(tc.host)}, &hosts}
		k := countedCluster{fake{objs: []provider.Object{deployment("api", "api:1", 2)}}, &clusters}
		res := rule.Run(t.Context(), t.TempDir(), mixedRule(t, h, k, nil))
		if res.Verdict != tc.verdict || res.Skipped() {
			t.Errorf("host at %s: verdict %q, message %q, gap %q; want %q", tc.host, res.Verdict, res.Message, res.Gap, tc.verdict)
		}
		if hosts != 1 || clusters != 1 {
			t.Errorf("host at %s: baremetal read %d times and kubernetes %d; want each once", tc.host, hosts, clusters)
		}
	}
}

// Half a comparison is no claim: when either provider of a live rule of
// two reaches no system the rule is skipped with that provider's gap, and
// with each gap when both reach none. When either read fails, or either
// side replies nothing or finds no value, the rule is unknown, and so it is
// when the other side gaps, naming both: a gap does not stop the other
// provider's read. A side allow_empty lets find no value has no problem,
// so beside a gap the rule is skipped. Each case holds in both agree
// orders. Never true, never false on one side alone. Planted breaks:
// stopAfter reading an unreached system as any other failure; a gap
// stopping every read after it; a failure beside a gap read as a skip; a
// value not found beside a gap read as a skip.
func TestALiveRuleOfTwoProvidersIsSkippedWhenEitherGaps(t *testing.T) {
	agrees := func() provider.Object { return deployment("api", "api:1", 2) }
	unset := agrees()
	delete(unset.Doc["spec"].(map[string]any), "replicas")
	keyless := host{files: []provider.File{{Path: "etc/modprobe.d/x.conf", Data: []byte("other = 1\n")}}}
	hostGap, clusterGap := host{gap: "no ssh key here"}, fake{gap: "no cluster here"}
	for name, tc := range map[string]struct {
		h          host
		k          fake
		gaps       []string
		verdict    check.Verdict
		message    []string
		allowEmpty []string
	}{
		"host gapped":    {hostGap, fake{objs: []provider.Object{agrees()}}, []string{"no ssh key here"}, "", nil, nil},
		"cluster gapped": {host{files: replicasFile("2")}, clusterGap, []string{"no cluster here"}, "", nil, nil},
		"both gapped":    {hostGap, clusterGap, []string{"no ssh key here", "no cluster here"}, "", nil, nil},
		"host has no file, cluster gapped": {host{}, clusterGap, nil, check.VerdictUnknown,
			[]string{`extractor "host": live: baremetal replied with no file`, `extractor "cluster" could not reach its system: no cluster here`}, nil},
		"host failed":             {host{err: errors.New("ssh: exit 255")}, fake{objs: []provider.Object{agrees()}}, nil, check.VerdictUnknown, []string{`extractor "host": `}, nil},
		"cluster failed":          {host{files: replicasFile("2")}, fake{err: errors.New("the API server answered 503")}, nil, check.VerdictUnknown, []string{`extractor "cluster": `}, nil},
		"cluster replies nothing": {host{files: replicasFile("2")}, fake{objs: []provider.Object{}}, nil, check.VerdictUnknown, []string{`extractor "cluster": live: fake holds no object`}, nil},
		"host failed, cluster gapped": {host{err: errors.New("ssh: exit 255")}, clusterGap, nil, check.VerdictUnknown,
			[]string{`extractor "host": `, "ssh: exit 255", `extractor "cluster" could not reach its system: no cluster here`}, nil},
		"host gapped, cluster failed": {hostGap, fake{err: errors.New("the API server answered 503")}, nil, check.VerdictUnknown,
			[]string{`extractor "cluster": `, "503", `extractor "host" could not reach its system: no ssh key here`}, nil},
		"host has no key, cluster gapped": {keyless, clusterGap, nil, check.VerdictUnknown,
			[]string{`extractor "host" found no value`, `extractor "cluster" could not reach its system: no cluster here`}, nil},
		"host gapped, cluster has no replicas": {hostGap, fake{objs: []provider.Object{unset}}, nil, check.VerdictUnknown,
			[]string{`extractor "cluster" found no value`, `extractor "host" could not reach its system: no ssh key here`}, nil},
		"host has no key it may lack, cluster gapped": {keyless, clusterGap, []string{"no cluster here"}, "", nil, []string{"host"}},
	} {
		for _, hostFirst := range []bool{true, false} {
			c := mixedRule(t, tc.h, tc.k, nil)
			c.Rule().AllowEmpty = tc.allowEmpty
			if !hostFirst {
				slices.Reverse(c.Rule().Agree)
			}
			res := rule.Run(t.Context(), t.TempDir(), c)
			gaps := slices.Clone(tc.gaps)
			if !hostFirst {
				slices.Reverse(gaps)
			}
			if want := strings.Join(gaps, "; and "); res.Gap != want || res.Verdict != tc.verdict {
				t.Errorf("%s, host first %t: gap %q, verdict %q, message %q; want gap %q, verdict %q", name, hostFirst, res.Gap, res.Verdict, res.Message, want, tc.verdict)
			}
			for _, m := range tc.message {
				if !strings.Contains(res.Message, m) {
					t.Errorf("%s, host first %t: message %q, want it to hold %q", name, hostFirst, res.Message, m)
				}
			}
		}
	}
}

// With the kubernetes side unsettled by its reconciler and the host's file
// differing from it, the rule is pending, not false: set aside, the
// cluster's values leave the host's alone, with nothing to compare (ADR
// 0032). Settled, the same difference is false. Planted break: settle
// leaving every false as it is.
func TestALiveRuleOfTwoProvidersIsPendingOnTheUnsettledSide(t *testing.T) {
	syncing := func(context.Context, string, []provider.Object) judgement {
		return judgement{state: "Application web applied 1a2b, an ancestor of HEAD 3c4d"}
	}
	settled := func(context.Context, string, []provider.Object) judgement { return judgement{} }
	for name, tc := range map[string]struct {
		settle  settling
		verdict check.Verdict
		message string
	}{
		"unsettled": {syncing, check.VerdictPending, `extractor "cluster" read drift the reconciler has not settled: Application web applied 1a2b`},
		"settled":   {settled, check.VerdictFalse, "agree: the values differ"},
	} {
		k := fake{objs: []provider.Object{deployment("api", "api:1", 2)}}
		res := rule.Run(t.Context(), t.TempDir(), mixedRule(t, host{files: replicasFile("3")}, k, tc.settle))
		if res.Verdict != tc.verdict || !strings.HasPrefix(res.Message, tc.message) {
			t.Errorf("%s: verdict %q, message %q; want %q starting %q", name, res.Verdict, res.Message, tc.verdict, tc.message)
		}
	}
}

// A host list taken from a kubernetes entry, the cluster's node names, in
// a rule of baremetal and kubernetes reads the hosts the cluster names: the
// rule holds when each is active and is false on one that is not. A node
// name the provider refuses as a host reaches its refusal and no host is
// read; a cluster with no such object makes the rule unknown, and one not
// reached skips it. Planted breaks: the refusal ignored; the hosts' values
// read from the first host alone. An entry that reads the host list's
// values is left out with it, so a cluster not reached still skips the
// rule. Planted break: an entry left for a gap not marked unread.
func TestHostsTakenFromAClustersNodesReachEachHost(t *testing.T) {
	nodes := func(names ...string) fake {
		objs := []provider.Object{}
		for _, n := range names {
			objs = append(objs, deployment(n, "api:1", 1))
		}
		return fake{objs: objs}
	}
	for name, tc := range map[string]struct {
		k       fake
		gap     string
		verdict check.Verdict
		message string
		read    int
		// chain adds an entry whose hosts are the host list's values.
		chain bool
	}{
		"each host active":        {nodes("web1", "web3"), "", check.VerdictTrue, "", 2, false},
		"a host failed":           {nodes("web1", "web2"), "", check.VerdictFalse, "web2", 2, false},
		"a refused name":          {nodes("web1", "-oX"), "", check.VerdictUnknown, `the provider refuses 1 host, so no host was read: host "-oX"`, 0, false},
		"no node":                 {fake{objs: []provider.Object{}}, "", check.VerdictUnknown, `extractor "nodes": `, 0, false},
		"no cluster":              {fake{gap: "no cluster here"}, "no cluster here", "", "", 0, false},
		"no cluster, an entry on": {fake{gap: "no cluster here"}, "no cluster here", "", "", 0, true},
	} {
		f := newFleet(map[string]string{"web1": "active", "web2": "failed", "web3": "active"})
		f.refuse = map[string]string{"-oX": `host "-oX" starts with -, which ssh would read as an option`}
		ks := spec("metadata.name", k8s.Object{Kind: "Deployment"})
		kx, err := Build(ks, tc.k)
		if err != nil {
			t.Fatal(err)
		}
		c := fleetRule(t, fleetSpec(t, Hosts{From: "nodes"}), asking{f}, check.NamedExtractor{Name: "nodes", Extractor: kx, Description: Describe(ks)})
		c.Providers = []string{"baremetal", Kubernetes}
		if tc.chain {
			cs := fleetSpec(t, Hosts{From: "bouncer"})
			cx, err := Build(cs, asking{f})
			if err != nil {
				t.Fatal(err)
			}
			r := c.Rule()
			r.Extractors = append(r.Extractors, check.NamedExtractor{Name: "again", Extractor: cx, Description: Describe(cs)})
			r.Assert = everyHostActive + " && size(again) >= 0"
			if r.Compiled, err = rule.Compile(r.Assert, r.Extractors); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: the rule does not load: %v", name, err)
		}
		res := rule.Run(t.Context(), t.TempDir(), c)
		if res.Gap != tc.gap || res.Verdict != tc.verdict || !strings.Contains(res.Message, tc.message) {
			t.Errorf("%s: gap %q, verdict %q, message %q; want gap %q, verdict %q, message holding %q", name, res.Gap, res.Verdict, res.Message, tc.gap, tc.verdict, tc.message)
		}
		if len(*f.read) != tc.read {
			t.Errorf("%s: read %q, want %d hosts read", name, *f.read, tc.read)
		}
	}
}

// brokenFile is a repository extractor whose read fails, counting its
// reads in n.
type brokenFile struct{ n *int }

func (b brokenFile) Extract(context.Context, string) ([]check.Value, error) {
	*b.n++
	return nil, errors.New("open deploy.yaml: no such file")
}

func (b brokenFile) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return b.Extract(ctx, root)
}

// A gap outweighs a failed read of its own provider, and of the
// repository, as when the first gap stopped the rule: such a rule is
// skipped in either order, and the repository is not read after the gap.
// Only another provider's failure makes a gap unknown. Planted breaks: a
// failure of the provider that gapped counted against the gap; one of the
// repository counted; the repository read after a gap.
func TestAGapOutweighsAFailureOfItsOwnProviderOrTheRepository(t *testing.T) {
	failed, gapped := spec("spec.replicas", k8s.Object{Kind: "Deployment", Name: "api"}), spec("spec.replicas", k8s.Object{Kind: "Deployment", Name: "web"})
	fx, err := Build(failed, fake{err: errors.New("the API server answered 503")})
	if err != nil {
		t.Fatal(err)
	}
	gx, err := Build(gapped, fake{gap: "no cluster here"})
	if err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]func(*int) check.NamedExtractor{
		"same provider": func(*int) check.NamedExtractor {
			return check.NamedExtractor{Name: "other", Extractor: fx, Description: Describe(failed)}
		},
		"repository": func(n *int) check.NamedExtractor {
			return check.NamedExtractor{Name: "other", Extractor: brokenFile{n}}
		},
	} {
		for _, agree := range [][]string{{"other", "cluster"}, {"cluster", "other"}} {
			var reads int
			c := check.Check{ID: "replicas-agree", Reason: "r", Scope: check.ScopeLive, Providers: []string{Kubernetes}, Kind: &check.Rule{
				Agree: agree,
				Extractors: []check.NamedExtractor{
					other(&reads),
					{Name: "cluster", Extractor: gx, Description: Describe(gapped)},
				},
			}}
			res := rule.Run(t.Context(), t.TempDir(), c)
			if res.Gap != "no cluster here" {
				t.Errorf("%s, order %v: gap %q, verdict %q, message %q; want it skipped on the gap", name, agree, res.Gap, res.Verdict, res.Message)
			}
			if want := map[bool]int{true: 1, false: 0}[agree[0] == "other"]; name == "repository" && reads != want {
				t.Errorf("order %v: the repository read %d times, want %d", agree, reads, want)
			}
		}
	}
}

// A host list whose every host replies without the key finds no value,
// which makes a rule of two providers unknown beside the cluster's gap, as
// it is without the gap, in both agree orders. With allow_empty listing
// the list, it has no problem, and the gap skips the rule. Planted break:
// a value not found beside a gap read as a skip.
func TestAHostListThatFindsNoValueBesideAGapIsUnknown(t *testing.T) {
	ks := spec("metadata.name", k8s.Object{Kind: "Deployment"})
	kx, err := Build(ks, fake{gap: "no cluster here"})
	if err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{false, true} {
		for _, agree := range [][]string{{"bouncer", "cluster"}, {"cluster", "bouncer"}} {
			f := newFleet(nil)
			f.keyless = []string{"web1", "web2"}
			hs := fleetSpec(t, Hosts{List: []string{"web1", "web2"}})
			hx, err := Build(hs, f)
			if err != nil {
				t.Fatal(err)
			}
			r := &check.Rule{Agree: agree, Extractors: []check.NamedExtractor{
				{Name: "bouncer", Extractor: hx, Description: Describe(hs)},
				{Name: "cluster", Extractor: kx, Description: Describe(ks)},
			}}
			if allow {
				r.AllowEmpty = []string{"bouncer"}
			}
			c := check.Check{ID: "bouncer-agrees", Reason: "r", Scope: check.ScopeLive, Providers: []string{"baremetal", Kubernetes}, Kind: r}
			if err := c.Validate(); err != nil {
				t.Fatalf("the rule does not load: %v", err)
			}
			res := rule.Run(t.Context(), t.TempDir(), c)
			switch {
			case allow && (res.Gap != "no cluster here" || res.Verdict != ""):
				t.Errorf("allow_empty, order %v: gap %q, verdict %q, message %q; want it skipped on the gap", agree, res.Gap, res.Verdict, res.Message)
			case !allow && (res.Gap != "" || res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "bouncer" found no value: on 2 hosts of the list`)):
				t.Errorf("order %v: gap %q, verdict %q, message %q; want unknown on the list's empty value", agree, res.Gap, res.Verdict, res.Message)
			}
		}
	}
}

// A value not literal beside a gap is a problem of its provider's read, as
// a value not found is, when skip_not_literal does not list its extractor:
// the rule is unknown in either agree order, not skipped on the gap. The
// cluster's arg holds the kubelet's $(PORT), which the server keeps as a
// reference. Planted break: only a read that kept no value counted after
// keep.
func TestANotLiteralValueBesideAGapIsUnknown(t *testing.T) {
	hs := hostSpec(t, `{"ini": {"key": "replicas"}}`)
	hx, err := Build(hs, host{gap: "no ssh key here"})
	if err != nil {
		t.Fatal(err)
	}
	ks := Spec{Provider: Kubernetes, Object: obj(k8s.Object{Kind: "Deployment", Name: "api"}), Container: "api", Path: "args[*]"}
	kx, err := Build(ks, fake{objs: []provider.Object{deployment("api", "api:1", 2)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, agree := range [][]string{{"host", "cluster"}, {"cluster", "host"}} {
		c := check.Check{ID: "args-agree", Reason: "r", Scope: check.ScopeLive, Providers: []string{"baremetal", Kubernetes}, Kind: &check.Rule{
			Agree: agree,
			Extractors: []check.NamedExtractor{
				{Name: "host", Extractor: hx, Description: Describe(hs)},
				{Name: "cluster", Extractor: kx, Description: Describe(ks)},
			},
		}}
		if err := c.Validate(); err != nil {
			t.Fatalf("the rule does not load: %v", err)
		}
		res := rule.Run(t.Context(), t.TempDir(), c)
		if res.Gap != "" || res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, `extractor "cluster" returned 1 not literal value`) || !strings.Contains(res.Message, `extractor "host" could not reach its system: no ssh key here`) {
			t.Errorf("order %v: gap %q, verdict %q, message %q; want unknown on the cluster's not literal value", agree, res.Gap, res.Verdict, res.Message)
		}
	}
}
