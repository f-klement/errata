package live

import (
	"context"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rule"
)

// pinnedReplicas is the replica count the repository writes, as a repo
// extractor would return it.
type pinnedReplicas string

func (p pinnedReplicas) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return p.ExtractWith(ctx, root, nil)
}

func (p pinnedReplicas) ExtractWith(context.Context, string, map[string][]check.Value) ([]check.Value, error) {
	return []check.Value{{Text: string(p), At: check.Location{File: "deploy/api.yaml", Line: 9}}}, nil
}

// replicasRule is a live rule that the replicas of Deployment api, read
// through p with settle as its reconciler's state, agree with want.
func replicasRule(t *testing.T, p provider.Provider, settle settling, want string) check.Check {
	t.Helper()
	x, err := Build(spec("spec.replicas", k8s.Object{Kind: "Deployment", Name: "api"}), p)
	if err != nil {
		t.Fatal(err)
	}
	x.(*extractor).settle = settle
	return check.Check{ID: "api-replicas", Reason: "r", Scope: check.ScopeLive, Providers: []string{"fake"}, Kind: &check.Rule{
		Agree: []string{"repo", "live"},
		Extractors: []check.NamedExtractor{
			{Name: "repo", Extractor: pinnedReplicas(want)},
			{Name: "live", Extractor: x, Description: Describe(spec("spec.replicas", k8s.Object{Kind: "Deployment", Name: "api"}))},
		},
	}}
}

// A live entry whose reconciler has not settled the objects it read makes
// the live rule pending when the live value differs from the files, with
// the reconciler's state in the message; the rule holds when they agree,
// and is false when the reconciler has settled them or none applies them.
// settle is handed the objects read. This is the way in for the reconciler
// facts (#23): a fake stands for them here. Planted breaks: ExtractWith
// returning the placed values without settled; settled ignoring the state;
// settled marking a read whose state is "".
func TestAnUnsettledReadMakesTheLiveRulePending(t *testing.T) {
	p := fake{objs: []provider.Object{deployment("api", "api:2", 2)}}
	var saw []string
	syncing := func(_ context.Context, _ string, objs []provider.Object) judgement {
		for _, o := range objs {
			saw = append(saw, o.Name)
		}
		return judgement{state: "Application web applied 1a2b, an ancestor of HEAD 3c4d"}
	}
	none := func(context.Context, string, []provider.Object) judgement { return judgement{} }
	for name, c := range map[string]struct {
		settle  settling
		want    string
		verdict check.Verdict
		message string
	}{
		"unsettled, differs": {syncing, "3", check.VerdictPending, `extractor "live" read drift the reconciler has not settled: Application web applied 1a2b, an ancestor of HEAD 3c4d` + "\nagree: the values differ"},
		"unsettled, agrees":  {syncing, "2", check.VerdictTrue, ""},
		"settled, differs":   {none, "3", check.VerdictFalse, "agree: the values differ"},
		"no settle, differs": {nil, "3", check.VerdictFalse, "agree: the values differ"},
	} {
		res := rule.Run(t.Context(), t.TempDir(), replicasRule(t, p, c.settle, c.want))
		if res.Verdict != c.verdict || !strings.HasPrefix(res.Message, c.message) {
			t.Errorf("%s: verdict %q, message %q; want %q starting %q", name, res.Verdict, res.Message, c.verdict, c.message)
		}
	}
	if len(saw) != 2 || saw[0] != "api" {
		t.Errorf("settle saw %v, want the object api on each of its two runs", saw)
	}
}

// replicas is o with spec.replicas n.
func replicas(o provider.Object, n int) provider.Object {
	o.Doc["spec"].(map[string]any)["replicas"] = n
	return o
}

// A live entry that selects by kind and namespace judges each object it
// reads alone (ADR 0034, A read of several objects): drift in an object
// Argo CD has not yet synced is pending beside an object no reconciler
// applies that agrees with the files, and false beside one that differs.
// Of two drifted objects the false rests on the one nearest false, an
// unknown before a skip before pending, and an object that agrees, or has
// no value at the path, decides nothing whatever its reconciler. The last
// three cases are reads whose verdict the set aside changed (ADR 0034):
// false, unknown and false before. Planted breaks: reconcile settling the
// read on one settled object (the first and fourth cases fail); keptAt
// setting aside a value whose file objects does not name; restsOn taking
// the furthest drift of every unsettled extractor (F8 of #23's review).
func TestEachObjectOfALiveReadIsJudgedAlone(t *testing.T) {
	const repo = "https://gitlab.com/team/deploy.git"
	root, first, head := gitRepo(t, repo)
	behind := func(n int) provider.Object { return replicas(tracked("api", repo, first, "OutOfSync"), n) }
	untracked := func(n int) provider.Object { return replicas(deployment("web", "web:1", 1), n) }
	synced := func(n int) provider.Object { return replicas(tracked("web", repo, head, "Synced"), n) }
	elsewhere := func(n int) provider.Object {
		return replicas(tracked("web", "https://gitlab.com/team/other.git", first, "OutOfSync"), n)
	}
	unread := func(n int) provider.Object {
		o := replicas(deployment("web", "web:1", 1), n)
		o.Reconciler = &provider.Reconciler{Kind: "Application", Namespace: "argocd", Name: "gone", Unread: "not found"}
		return o
	}
	bare := func(o provider.Object) provider.Object {
		delete(o.Doc["spec"].(map[string]any), "replicas")
		return o
	}
	db := replicas(deployment("db", "db:1", 1), 2)
	db.Reconciler = &provider.Reconciler{Kind: "Application", Namespace: "argocd", Name: "gone", Unread: "not found"}
	const pending = `extractor "live" read drift the reconciler has not settled: Application argocd/web applied `
	for name, c := range map[string]struct {
		objs    []provider.Object
		verdict check.Verdict
		message string
	}{
		"pending beside an untracked that agrees":          {[]provider.Object{behind(2), untracked(3)}, check.VerdictPending, pending + first},
		"pending beside an untracked that differs":         {[]provider.Object{behind(2), untracked(2)}, check.VerdictFalse, "agree: the values differ"},
		"agrees beside an untracked that differs":          {[]provider.Object{behind(3), untracked(2)}, check.VerdictFalse, "agree: the values differ"},
		"pending beside a Synced that agrees":              {[]provider.Object{behind(2), synced(3)}, check.VerdictPending, pending + first},
		"pending beside an unread that agrees":             {[]provider.Object{behind(2), unread(3)}, check.VerdictPending, pending + first},
		"pending beside an unread that differs":            {[]provider.Object{behind(2), unread(2)}, check.VerdictUnknown, `extractor "live" read drift errata cannot judge: `},
		"pending beside an elsewhere that differs":         {[]provider.Object{behind(2), elsewhere(2)}, "", ""},
		"pending beside an elsewhere that agrees":          {[]provider.Object{behind(2), elsewhere(3)}, check.VerdictPending, pending + first},
		"pending beside an untracked with no value":        {[]provider.Object{behind(2), bare(untracked(3))}, check.VerdictPending, pending + first},
		"pending beside an unread with no value":           {[]provider.Object{behind(2), bare(unread(3))}, check.VerdictPending, pending + first},
		"an unread that differs, an untracked that agrees": {[]provider.Object{db, untracked(3)}, check.VerdictUnknown, `extractor "live" read drift errata cannot judge: `},
	} {
		x, err := Build(spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod"}), fake{objs: c.objs})
		if err != nil {
			t.Fatal(err)
		}
		res := rule.Run(t.Context(), root, check.Check{ID: "replicas", Reason: "r", Scope: check.ScopeLive, Providers: []string{"fake"}, Kind: &check.Rule{
			Agree: []string{"repo", "live"},
			Extractors: []check.NamedExtractor{
				{Name: "repo", Extractor: pinnedReplicas("3")},
				{Name: "live", Extractor: x, Description: Describe(spec("spec.replicas", k8s.Object{Kind: "Deployment", Namespace: "prod"}))},
			},
		}})
		if res.Verdict != c.verdict || !strings.HasPrefix(res.Message, c.message) || (c.verdict == "") != res.Skipped() {
			t.Errorf("%s: verdict %q, message %q, gap %q; want %q starting %q", name, res.Verdict, res.Message, res.Gap, c.verdict, c.message)
		}
	}
}
