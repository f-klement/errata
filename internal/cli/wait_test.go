package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/engine"
)

// waitRun is a run of errata check's checks in a repository, then a wait
// on what it left pending, whose ticks and bound the test sends itself:
// the wait moves only on those events, never on the clock.
type waitRun struct {
	ticks, bound chan time.Time
	done         chan check.Report
	read         chan struct{}
	printed      bytes.Buffer
}

// startWait runs the checks of root's errata.yaml once, as errata check
// does, and starts the wait on its report. Each run of a rule in the wait
// signals read once it has returned, so its read is made.
func startWait(t *testing.T, root string) *waitRun {
	t.Helper()
	absRoot, cfg, err := loadConfig(t.Context(), config.Load, configFlags{repoRoot: root, configPath: filepath.Join(root, "errata.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	e := newEngine(absRoot, cfg.Providers, fails{}, "")
	rep := e.Execute(t.Context(), cfg.Checks)
	w := &waitRun{ticks: make(chan time.Time), bound: make(chan time.Time), done: make(chan check.Report, 1), read: make(chan struct{}, 16)}
	run := e.Run
	e.Run = func(ctx context.Context, root string, c check.Check) check.Result {
		defer func() { w.read <- struct{}{} }()
		return run(ctx, root, c)
	}
	go func() {
		w.done <- e.Wait(t.Context(), rep, engine.Waiting{Ticks: w.ticks, Bound: w.bound, Awaiting: printAwaited(&w.printed)})
	}()
	return w
}

// tick sends the wait one tick, and fails the test when the wait ended
// before it took it.
func (w *waitRun) tick(t *testing.T) {
	t.Helper()
	select {
	case w.ticks <- time.Time{}:
	case rep := <-w.done:
		t.Fatalf("the wait ended before its tick, with %q", rep.Results[0].Verdict)
	}
}

// end is the wait's report: after its bound runs out when bound is set,
// else once it ends on its own. A minute is a bound only a broken wait
// reaches.
func (w *waitRun) end(t *testing.T, bound bool) check.Result {
	t.Helper()
	if bound {
		close(w.bound)
	}
	select {
	case rep := <-w.done:
		return rep.Results[0]
	case <-time.After(time.Minute):
		t.Fatal("the wait did not end")
	}
	return check.Result{}
}

// rounds waits until two runs of the wait have returned, so each of their
// rounds has made its read and is past its test of the bound: a bound
// closed before then may end the wait before the round. A minute is a
// bound only a broken wait reaches.
func (w *waitRun) rounds(t *testing.T) {
	t.Helper()
	const n = 2
	for i := range n {
		select {
		case <-w.read:
		case <-time.After(time.Minute):
			t.Fatalf("%d runs of the wait returned, want %d", i, n)
		}
	}
}

// sequence has the fake plugin argoRepo installs answer the reads of a
// test with lines, one each, the last one for every read after it
// (sequenced in the fake), and returns a function that counts the reads
// so far.
func sequence(t *testing.T, lines ...string) func() int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kube")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_KUBE", "@"+path)
	return func() int {
		data, err := os.ReadFile(path + ".reads")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
}

// The wait reads a pending rule again at each tick, through the plugin,
// until the reconciler settles it: a reply that turns from pending to
// settled on the third read ends the rule with the settled verdict, false
// here, after three reads, and the Application it waited on is printed
// once with the checked commit, though the rule was pending twice. A reply
// that never settles ends pending when the bound runs out. A read the API
// server fails in the middle of the wait is final: the rule is unknown,
// which fails the run, and no later tick reads it again into a pass. A
// cluster not reached in the middle of the wait leaves the rule pending,
// read again at the next tick, rather than a skip, which would pass a run
// --fail-on-pending fails. An Application that moves past the checked
// commit, as when someone pushed again, is a skip too: the rule stays
// pending until the bound, and its message ends with what the newest read
// found, once however many reads found it. Planted breaks: Wait ending
// after the first round; again keeping the old result; again taking a
// skip's place; announce telling each Awaited at every round; reconcile
// not calling awaited; again keeping no gap; again adding a gap at each
// read; Wait not seeding said with the first read's message.
func TestTheWaitReadsUntilTheReconcilerSettles(t *testing.T) {
	root, first, head, later := argoRepo(t)
	writeCheck(t, root, "Tracked", "2")
	const selfHeals = `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Succeeded"`
	pending := application(deployRepo, first, selfHeals)
	settled := application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "Synced", "phase": "Succeeded"`)

	t.Run("settles on the third read", func(t *testing.T) {
		reads := sequence(t, pending, pending, settled)
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		res := w.end(t, false)
		if res.Verdict != check.VerdictFalse || reads() != 3 {
			t.Errorf("verdict %q after %d reads, want false after 3: %s", res.Verdict, reads(), res.Message)
		}
		if want := "errata: waiting on Application argocd/web for the checked commit " + head + " (HEAD)\n"; w.printed.String() != want {
			t.Errorf("the wait printed %q, want %q", w.printed.String(), want)
		}
	})
	t.Run("never settles", func(t *testing.T) {
		reads := sequence(t, pending)
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		w.rounds(t)
		if res := w.end(t, true); res.Verdict != check.VerdictPending || reads() != 3 {
			t.Errorf("verdict %q after %d reads, want pending after 3: %s", res.Verdict, reads(), res.Message)
		}
	})
	t.Run("the API server fails a read", func(t *testing.T) {
		reads := sequence(t, pending, "error", settled)
		w := startWait(t, root)
		w.tick(t)
		res := w.end(t, false)
		if res.Verdict != check.VerdictUnknown || !strings.Contains(res.Message, "the API server answered 503") || reads() != 2 {
			t.Errorf("verdict %q after %d reads, want unknown, naming the error, after 2: %s", res.Verdict, reads(), res.Message)
		}
		if !(check.Report{Results: []check.Result{res}}).Failed() {
			t.Error("an unknown in the middle of the wait does not fail the run")
		}
	})
	t.Run("the cluster is not reached", func(t *testing.T) {
		reads := sequence(t, pending, "gap", pending)
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		w.rounds(t)
		if res := w.end(t, true); res.Verdict != check.VerdictPending || reads() != 3 {
			t.Errorf("verdict %q, gap %q, after %d reads, want pending after 3", res.Verdict, res.Gap, reads())
		}
	})
	t.Run("the Application moves past the checked commit", func(t *testing.T) {
		reads := sequence(t, pending, application(deployRepo, later, selfHeals))
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		w.rounds(t)
		res := w.end(t, true)
		if res.Verdict != check.VerdictPending || reads() != 3 || !strings.Contains(res.Message, "\nread again: ") || !strings.Contains(res.Message, later) || strings.Count(res.Message, "read again: ") != 1 ||
			!strings.Contains(res.Message, "applied "+first) {
			t.Errorf("verdict %q after %d reads, want pending after 3, the newest read's gap once: %s", res.Verdict, reads(), res.Message)
		}
	})
}

// countedAt is the Application argocd/web of the fake plugin that applied
// and last ran an operation for revision, which failed, and last compared
// compared: it reports any_revision, so it may count that operation as one
// of the checked commit and never sync again.
func countedAt(revision, compared string) string {
	return `{"file": "", "kind": "Application", "namespace": "argocd", "name": "web", "sources": [{"repository": "` + deployRepo + `", "revision": "` + revision + `", "operated": "` + revision + `", "compared": "` + compared + `"}], "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Failed", "any_revision": true}`
}

// A rule unknown only until its Application compares the checked commit
// is read again as a pending one is: once the Application has compared
// and synced it, the read again settles it, false here, and the
// Application it waited on is printed once. One that never compares it
// stays unknown at the bound, never pending, so it fails the run. An
// unknown of an Application that has compared the checked commit is final,
// and the wait reads nothing again. errata check says how many rules of
// each kind it waits on. Planted breaks: the any_revision member dropped
// between the reply and the table; Wait reading only pending rules;
// awaitReconcilers counting only pending rules.
func TestTheWaitReadsAnUnknownThatAwaitsTheApplication(t *testing.T) {
	root, first, head, _ := argoRepo(t)
	args := writeCheck(t, root, "Tracked", "2")
	settled := application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "Synced", "phase": "Succeeded"`)

	t.Run("settles once it compares", func(t *testing.T) {
		reads := sequence(t, countedAt(first, first), countedAt(first, first), settled)
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		res := w.end(t, false)
		if res.Verdict != check.VerdictFalse || reads() != 3 {
			t.Errorf("verdict %q after %d reads, want false after 3: %s", res.Verdict, reads(), res.Message)
		}
		if want := "errata: waiting on Application argocd/web for the checked commit " + head + " (HEAD)\n"; w.printed.String() != want {
			t.Errorf("the wait printed %q, want %q", w.printed.String(), want)
		}
	})
	t.Run("never compares", func(t *testing.T) {
		reads := sequence(t, countedAt(first, first))
		w := startWait(t, root)
		w.tick(t)
		w.tick(t)
		w.rounds(t)
		if res := w.end(t, true); res.Verdict != check.VerdictUnknown || reads() != 3 || len(res.Awaits) != 1 {
			t.Errorf("verdict %q awaiting %v after %d reads, want unknown awaiting the Application after 3: %s", res.Verdict, res.Awaits, reads(), res.Message)
		}
	})
	t.Run("compared the checked commit", func(t *testing.T) {
		reads := sequence(t, countedAt(first, head), settled)
		w := startWait(t, root)
		if res := w.end(t, false); res.Verdict != check.VerdictUnknown || reads() != 1 || res.Awaits != nil || w.printed.Len() != 0 {
			t.Errorf("verdict %q awaiting %v after %d reads, printing %q; want unknown awaiting no one after 1: %s", res.Verdict, res.Awaits, reads(), w.printed.String(), res.Message)
		}
	})
	sequence(t, countedAt(first, first))
	var out, errs bytes.Buffer
	const says = "errata: pending rules: 0; rules unknown until a reconciler compares the checked commit: 1; reading them again every 10s for up to 1ns\nerrata: waiting on Application argocd/web for the checked commit "
	if code := Execute(t.Context(), append(args, "--wait-for-reconciler", "1ns"), &out, &errs); code != ExitErrata || !strings.Contains(errs.String(), says+head+" (HEAD)\n") {
		t.Errorf("exit %d, stderr %q; want %d and %q", code, errs.String(), ExitErrata, says)
	}
}

// --wait-for-reconciler waits only when a rule is pending, and prints the
// interval and the bound once and each Application it waits on: a bound
// that runs out first leaves the rule pending, which passes the run, and
// fails it with --fail-on-pending. Without the flag errata reads once and
// prints nothing of a wait, and so does a wait with nothing pending. A
// negative wait exits 2. Planted breaks: the flag not reaching
// awaitReconcilers; awaitReconcilers waiting with nothing pending; the
// negative wait taken as none.
func TestWaitForReconciler(t *testing.T) {
	root, first, head, _ := argoRepo(t)
	args := writeCheck(t, root, "Tracked", "2")
	pending := application(deployRepo, first, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Succeeded"`)
	settled := application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "Synced", "phase": "Succeeded"`)
	const waits = "errata: pending rules: 1; reading them again every 10s for up to 1ns\nerrata: waiting on Application argocd/web for the checked commit "
	for _, c := range []struct {
		name  string
		flags []string
		code  int
		says  string
	}{
		{"the bound runs out", []string{"--wait-for-reconciler", "1ns"}, ExitOK, "PENDING replicas (live)"},
		{"the bound runs out, --fail-on-pending", []string{"--wait-for-reconciler", "1ns", "--fail-on-pending"}, ExitErrata, "A pending rule fails this run."},
		{"no wait", nil, ExitOK, "PENDING replicas (live)"},
	} {
		reads := sequence(t, pending, settled)
		var out, errs bytes.Buffer
		code := Execute(t.Context(), append(args, c.flags...), &out, &errs)
		if code != c.code || !strings.Contains(out.String(), c.says) || reads() != 1 {
			t.Errorf("%s: exit %d after %d reads, want %d after 1 and %q:\n%s", c.name, code, reads(), c.code, c.says, out.String())
		}
		if waited := strings.Contains(errs.String(), waits+head+" (HEAD)\n"); waited != (c.flags != nil) || strings.Count(errs.String(), "pending rules:") > 1 {
			t.Errorf("%s: stderr %q", c.name, errs.String())
		}
	}
	agrees := writeCheck(t, root, "Tracked", "3")
	reads := sequence(t, pending)
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), append(agrees, "--wait-for-reconciler", "1ns"), &out, &errs); code != ExitOK || reads() != 1 || errs.Len() != 0 {
		t.Errorf("nothing pending: exit %d after %d reads, stderr %q, want 0 after 1 and nothing:\n%s", code, reads(), errs.String(), out.String())
	}
	out.Reset()
	if code := Execute(t.Context(), append(args, "--wait-for-reconciler", "-1s"), &out, &out); code != ExitUsage || !strings.Contains(out.String(), `invalid argument "-1s" for "--wait-for-reconciler" flag: a wait cannot be negative`) {
		t.Errorf("a negative wait: exit %d:\n%s", code, out.String())
	}
}

// A reconciler's name comes from the plugin's reply, so the wait prints a
// control character in it escaped, never to the terminal. Planted break:
// printAwaited printing the name as it came.
func TestAReconcilerIsPrintedEscaped(t *testing.T) {
	var printed bytes.Buffer
	printAwaited(&printed)(check.Awaited{Reconciler: "Application argocd/web\x1b[2J", Commit: "1a2b (HEAD)"})
	if want := `errata: waiting on Application argocd/web\x1b[2J for the checked commit 1a2b (HEAD)` + "\n"; printed.String() != want {
		t.Errorf("printed %q, want %q", printed.String(), want)
	}
}

// --wait-for-reconciler reads a pending rule again with the run's
// flux.substitutes: the manifest's ${replicas}, which skip_not_literal
// leaves out under the key, stays out of the read that settles the rule,
// so its message holds the live and wanted values alone. The wait runs in
// a synctest bubble, whose clock moves the 10 s tick at once. Planted
// break: awaitReconcilers handed a run without flux.substitutes.
func TestTheWaitKeepsFluxSubstitutes(t *testing.T) {
	root, first, head, _ := argoRepo(t)
	if err := os.WriteFile(filepath.Join(root, "m.yaml"), []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec:\n  replicas: ${replicas}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := writeCheck(t, root, "Tracked", "2")
	config := "flux: {substitutes: true}\nchecks:\n  - id: replicas\n    reason: r\n    scope: live\n    provider: kubernetes\n    skip_not_literal: [manifest]\n    allow_empty: [manifest]\n    extract:\n" +
		"      running: {live: {provider: kubernetes, object: {kind: Tracked, namespace: prod, name: api}, path: spec.replicas}}\n" +
		"      want: {yaml: {file: want.yaml, path: replicas}}\n" +
		"      manifest: {k8s: {file: m.yaml, object: {kind: Deployment}, path: spec.replicas}}\n    agree: [running, want, manifest]\n"
	if err := os.WriteFile(filepath.Join(root, "errata.yaml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	reads := sequence(t,
		application(deployRepo, first, `, "automated": true, "self_heal": true, "sync": "OutOfSync", "phase": "Succeeded"`),
		application(deployRepo, head, `, "automated": true, "self_heal": true, "sync": "Synced", "phase": "Succeeded"`))
	synctest.Test(t, func(t *testing.T) {
		var out, errs bytes.Buffer
		code := Execute(t.Context(), append(args, "--wait-for-reconciler", "1m"), &out, &errs)
		const leftOut = `skip_not_literal left out the one value of extractor "manifest"`
		if code != ExitErrata || reads() != 2 || !strings.Contains(out.String(), "FALSE replicas") || !strings.Contains(out.String(), leftOut) {
			t.Errorf("exit %d after %d reads, want %d after 2, false with the manifest left out:\n%s%s", code, reads(), ExitErrata, out.String(), errs.String())
		}
	})
}

// A wait is any duration time.ParseDuration reads that is not negative,
// 0s, the default, among them; a negative one and one that is no duration
// are refused, and leave the wait as it was. Planted breaks: Set taking a
// duration it cannot parse as 0s, and one it parsed as an error; Set
// refusing 0s.
func TestAWaitIsADurationThatIsNotNegative(t *testing.T) {
	for in, want := range map[string]time.Duration{"0s": 0, "5m": 5 * time.Minute} {
		w := wait(time.Hour)
		if err := w.Set(in); err != nil || time.Duration(w) != want {
			t.Errorf("Set(%q): %v, %v; want %v", in, time.Duration(w), err, want)
		}
	}
	for in, want := range map[string]string{"-1s": "a wait cannot be negative", "soon": `time: invalid duration "soon"`} {
		w := wait(time.Hour)
		if err := w.Set(in); err == nil || !strings.Contains(err.Error(), want) || time.Duration(w) != time.Hour {
			t.Errorf("Set(%q): %v, %v; want an error naming %q and the wait left at 1h", in, time.Duration(w), err, want)
		}
	}
}
