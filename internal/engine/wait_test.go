package engine

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
)

// rounds is a Waiting with n ticks, for a wait that ends once nothing
// awaits a reconciler. It sends the ticks one at a time, and when the
// wait takes one past them it closes the bound, so a wait that goes on
// with nothing left to read ends there, and ranOn then reports true. A
// bound that never fires would hold such a wait until the test binary's
// timeout. The sender stops with the test.
func rounds(t *testing.T, n int, awaiting func(check.Awaited)) (w Waiting, ranOn func() bool) {
	t.Helper()
	ticks, bound, done := make(chan time.Time), make(chan time.Time), make(chan struct{})
	var past atomic.Bool
	t.Cleanup(func() { close(done) })
	go func() {
		for range n {
			select {
			case ticks <- time.Time{}:
			case <-done:
				return
			}
		}
		select {
		case ticks <- time.Time{}:
			past.Store(true)
			close(bound)
		case <-done:
		}
	}()
	return Waiting{Ticks: ticks, Bound: bound, Awaiting: awaiting}, past.Load
}

// verdicts is a Runner that answers each check's runs with the verdicts
// listed for its id, one a run, the last for every run after it, counting
// the runs in ran. Every run awaits the reconciler named for the check.
func verdicts(ran map[string]int, mu *sync.Mutex, by map[string][]check.Verdict) Runner {
	return func(ctx context.Context, _ string, c check.Check) check.Result {
		mu.Lock()
		vs := by[c.ID]
		v := vs[min(ran[c.ID], len(vs)-1)]
		ran[c.ID]++
		mu.Unlock()
		// A read awaits its reconciler whatever the rule makes of it, as
		// a pending read of values that agree does.
		check.Await(ctx, check.Awaited{Reconciler: "Application argocd/" + c.ID, Commit: "1a2b (HEAD)"})
		if v == "" {
			return check.Result{Check: c, Gap: "no cluster here"}
		}
		return check.Result{Check: c, Verdict: v}
	}
}

// Wait reads again only the rules still pending, one round a tick, and
// stops once none is: a true rule is never read again, and a rule that
// turns false or unknown is final. A skip in a round leaves the rule
// pending and read again. Each pending reconciler is told once. A pending
// result names what its reads awaited, and no other result does, and the
// wait ends once nothing is pending. Planted breaks: again running every
// result; again taking a skip's place; runAt setting Awaits on any
// verdict; Wait's loop going on while none is pending.
func TestWaitReadsOnlyWhatIsPending(t *testing.T) {
	ran, mu := map[string]int{}, &sync.Mutex{}
	e := &Engine{workers: 2, Run: verdicts(ran, mu, map[string][]check.Verdict{
		"held":    {check.VerdictTrue},
		"repairs": {check.VerdictPending, check.VerdictPending, check.VerdictTrue},
		"fails":   {check.VerdictPending, check.VerdictUnknown, check.VerdictTrue},
		"lost":    {check.VerdictPending, "", check.VerdictFalse},
	})}
	checks := []check.Check{{ID: "held", Scope: check.ScopeRepo}, {ID: "repairs", Scope: check.ScopeRepo}, {ID: "fails", Scope: check.ScopeRepo}, {ID: "lost", Scope: check.ScopeRepo}}
	rep := e.Execute(t.Context(), checks)
	if rep.Results[0].Awaits != nil || len(rep.Results[1].Awaits) != 1 {
		t.Fatalf("awaits %v and %v, want none for the true rule and one for the pending", rep.Results[0].Awaits, rep.Results[1].Awaits)
	}
	var told []string
	w, ranOn := rounds(t, 2, func(a check.Awaited) { told = append(told, a.Reconciler) })
	rep = e.Wait(t.Context(), rep, w)
	if ranOn() {
		t.Error("the wait took a tick past its 2 rounds, want it to end once nothing is pending")
	}
	want := map[string]check.Verdict{"held": check.VerdictTrue, "repairs": check.VerdictTrue, "fails": check.VerdictUnknown, "lost": check.VerdictFalse}
	for _, r := range rep.Results {
		if r.Verdict != want[r.Check.ID] {
			t.Errorf("%s: %q, want %q", r.Check.ID, r.Verdict, want[r.Check.ID])
		}
	}
	if ran["held"] != 1 || ran["repairs"] != 3 || ran["fails"] != 2 || ran["lost"] != 3 {
		t.Errorf("runs %v, want held 1, repairs 3, fails 2, lost 3", ran)
	}
	if len(told) != 3 {
		t.Errorf("told %v, want each of the three pending reconcilers once", told)
	}
}

// The bound wins a tick that is ready at the same time, so no round starts
// once the wait has run out, and so does an ended context, so an
// interrupt that comes with a tick ends the wait pending, not with a round
// of cancelled reads. A wait whose context has ended reads nothing again.
// Planted breaks: Wait without its second select; the second select not
// watching ctx; Wait not watching ctx.
func TestTheBoundAndTheContextEndTheWait(t *testing.T) {
	for range 200 {
		ran, mu := map[string]int{}, &sync.Mutex{}
		e := &Engine{Run: verdicts(ran, mu, map[string][]check.Verdict{"a": {check.VerdictPending}})}
		rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ticks := make(chan time.Time, 1)
		ticks <- time.Time{}
		if rep = e.Wait(ctx, rep, Waiting{Ticks: ticks, Bound: make(chan time.Time), Awaiting: func(check.Awaited) {}}); ran["a"] != 1 || rep.Results[0].Verdict != check.VerdictPending {
			t.Fatalf("a round ran after the context ended: %d runs, %q", ran["a"], rep.Results[0].Verdict)
		}
	}
	for range 50 {
		ran, mu := map[string]int{}, &sync.Mutex{}
		e := &Engine{Run: verdicts(ran, mu, map[string][]check.Verdict{"a": {check.VerdictPending}})}
		rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
		ticks, bound := make(chan time.Time, 1), make(chan time.Time)
		ticks <- time.Time{}
		close(bound)
		if rep = e.Wait(t.Context(), rep, Waiting{Ticks: ticks, Bound: bound, Awaiting: func(check.Awaited) {}}); ran["a"] != 1 || rep.Results[0].Verdict != check.VerdictPending {
			t.Fatalf("a round ran after the bound: %d runs, %q", ran["a"], rep.Results[0].Verdict)
		}
	}
	ran, mu := map[string]int{}, &sync.Mutex{}
	e := &Engine{Run: verdicts(ran, mu, map[string][]check.Verdict{"a": {check.VerdictPending}})}
	rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan check.Report, 1)
	go func() {
		done <- e.Wait(ctx, rep, Waiting{Ticks: make(chan time.Time), Bound: make(chan time.Time), Awaiting: func(check.Awaited) {}})
	}()
	// A minute is a bound only a wait that ignores its context reaches.
	select {
	case rep = <-done:
	case <-time.After(time.Minute):
		t.Fatal("a wait whose context has ended did not end")
	}
	if ran["a"] != 1 || rep.Results[0].Verdict != check.VerdictPending {
		t.Errorf("an ended context: %d runs, %q", ran["a"], rep.Results[0].Verdict)
	}
}

// Each round is a run of its own: what a reader shared in one round
// (check.Shared), such as the facts of a read, is computed again in the
// next, and the round keeps the run's diff base. Planted breaks: again
// running in the context it was given; newRun dropping the base.
func TestEachRoundIsARunOfItsOwn(t *testing.T) {
	computed := 0
	var bases []string
	e := &Engine{Base: "1a2b", Run: func(ctx context.Context, _ string, c check.Check) check.Result {
		n, _ := check.Shared(ctx, "facts", func() (int, error) { computed++; return computed, nil })
		bases = append(bases, check.Base(ctx))
		if n < 3 {
			return check.Result{Check: c, Verdict: check.VerdictPending}
		}
		return check.Result{Check: c, Verdict: check.VerdictTrue}
	}}
	rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
	w, ranOn := rounds(t, 2, func(check.Awaited) {})
	rep = e.Wait(t.Context(), rep, w)
	if ranOn() {
		t.Error("the wait took a tick past its 2 rounds, want it to end once nothing is pending")
	}
	if rep.Results[0].Verdict != check.VerdictTrue || computed != 3 || len(bases) != 3 || bases[2] != "1a2b" {
		t.Errorf("verdict %q, computed %d times, bases %v; want true, 3 and 1a2b each round", rep.Results[0].Verdict, computed, bases)
	}
}

// A pending result kept through a skip says what the newest read again
// found, under the message of its newest read that was no skip: a rule
// read pending twice, then skipped twice, ends with the second pending
// message and the second gap, each once. Planted breaks: again keeping
// the message of the first read; again adding a line at each skip.
func TestAKeptPendingResultSaysWhatTheNewestReadFound(t *testing.T) {
	bound := make(chan time.Time)
	reads := []check.Result{
		{Verdict: check.VerdictPending, Message: "applied 1"},
		{Verdict: check.VerdictPending, Message: "applied 2"},
		{Gap: "runs a later commit"},
		{Gap: "runs a later commit still"},
	}
	n := 0
	e := &Engine{Run: func(_ context.Context, _ string, c check.Check) check.Result {
		r := reads[n]
		n++
		if n == len(reads) {
			close(bound)
		}
		r.Check = c
		return r
	}}
	rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
	ticks := make(chan time.Time, 3)
	for range 3 {
		ticks <- time.Time{}
	}
	rep = e.Wait(t.Context(), rep, Waiting{Ticks: ticks, Bound: bound, Awaiting: func(check.Awaited) {}})
	if r := rep.Results[0]; r.Verdict != check.VerdictPending || r.Message != "applied 2\nread again: runs a later commit still" {
		t.Errorf("%q: %q, want pending with the second message and the newest gap", r.Verdict, r.Message)
	}
}

// A pending result kept through a skip still ends with the left out
// count, which a report that cuts the message keeps whole: the line of
// the skip's gap goes before it. Planted break: the line added after the
// count.
func TestAKeptPendingResultEndsWithTheLeftOutCount(t *testing.T) {
	ex := []check.Extracted{{Extractor: "running", Values: []check.Value{{Text: "1"}}, LeftOut: []check.Value{{Text: "$(x)", NotLiteral: true}}}}
	tail := "\n" + check.LeftOutCount(ex)
	bound := make(chan time.Time)
	reads := []check.Result{{Verdict: check.VerdictPending, Message: "applied 1" + tail, Extracted: ex}, {Gap: "runs a later commit"}}
	n := 0
	e := &Engine{Run: func(_ context.Context, _ string, c check.Check) check.Result {
		r := reads[n]
		n++
		if n == len(reads) {
			close(bound)
		}
		r.Check = c
		return r
	}}
	rep := e.Execute(t.Context(), []check.Check{{ID: "a", Scope: check.ScopeRepo}})
	if m := rep.Results[0].Message; len(m) < len(tail) || m[len(m)-len(tail):] != tail {
		t.Fatalf("control: the first read does not end with the count: %q", m)
	}
	ticks := make(chan time.Time, 1)
	ticks <- time.Time{}
	rep = e.Wait(t.Context(), rep, Waiting{Ticks: ticks, Bound: bound, Awaiting: func(check.Awaited) {}})
	if m := rep.Results[0].Message; len(m) < len(tail) || m[len(m)-len(tail):] != tail || !strings.Contains(m, "\nread again: runs a later commit\n") {
		t.Errorf("the kept pending message no longer ends with the left out count: %q", m)
	}
}

// An unknown that awaits a reconciler is read again as a pending result
// is, and its reconciler told once: a read again that settles it takes
// its place, one still awaiting at the bound stays unknown, never pending,
// and a skip keeps it unknown with the skip's gap. A plain unknown, which
// awaits no one, is never read again, and neither is a result that names
// what it awaits with any other verdict. Planted breaks: again reading
// only pending results; Wait's loop counting only pending results;
// announce telling only pending results' reconcilers; runAt dropping an
// unknown's Awaits; runAt keeping Awaits on a false; Result.Awaiting
// taking an unknown that awaits no one.
func TestAnUnknownThatAwaitsIsReadAgain(t *testing.T) {
	awaiting := func(id string) check.Result {
		return check.Result{Verdict: check.VerdictUnknown, Message: "compared an ancestor", Awaits: []check.Awaited{{Reconciler: "Application argocd/" + id, Commit: "1a2b (HEAD)"}}}
	}
	reads := map[string][]check.Result{
		"settles": {awaiting("settles"), awaiting("settles"), {Verdict: check.VerdictTrue}},
		"stays":   {awaiting("stays")},
		"plain":   {{Verdict: check.VerdictUnknown, Message: "unreadable"}, {Verdict: check.VerdictTrue}},
		"skipped": {awaiting("skipped"), {Gap: "runs a later commit"}},
		"false":   {{Verdict: check.VerdictFalse, Awaits: []check.Awaited{{Reconciler: "Application argocd/false", Commit: "1a2b (HEAD)"}}}, {Verdict: check.VerdictTrue}},
	}
	ran, mu := map[string]int{}, &sync.Mutex{}
	bound := make(chan time.Time)
	e := &Engine{workers: 2, Run: func(_ context.Context, _ string, c check.Check) check.Result {
		mu.Lock()
		defer mu.Unlock()
		rs := reads[c.ID]
		r := rs[min(ran[c.ID], len(rs)-1)]
		ran[c.ID]++
		if c.ID == "stays" && ran[c.ID] == 3 {
			close(bound)
		}
		r.Check = c
		return r
	}}
	var checks []check.Check
	for _, id := range []string{"settles", "stays", "plain", "skipped", "false"} {
		checks = append(checks, check.Check{ID: id, Scope: check.ScopeRepo})
	}
	rep := e.Execute(t.Context(), checks)
	ticks := make(chan time.Time, 2)
	ticks <- time.Time{}
	ticks <- time.Time{}
	var told []string
	// A wait that never reads the awaiting unknowns again never closes
	// the bound; the deadline ends it, and the counts below fail.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	rep = e.Wait(ctx, rep, Waiting{Ticks: ticks, Bound: bound, Awaiting: func(a check.Awaited) { told = append(told, a.Reconciler) }})
	want := map[string]check.Verdict{"settles": check.VerdictTrue, "stays": check.VerdictUnknown, "plain": check.VerdictUnknown, "skipped": check.VerdictUnknown, "false": check.VerdictFalse}
	for _, r := range rep.Results {
		if r.Verdict != want[r.Check.ID] {
			t.Errorf("%s: %q, want %q", r.Check.ID, r.Verdict, want[r.Check.ID])
		}
		if r.Verdict != check.VerdictUnknown && r.Awaits != nil {
			t.Errorf("%s: %q awaiting %v, want a result neither pending nor unknown to await no one", r.Check.ID, r.Verdict, r.Awaits)
		}
	}
	if ran["settles"] != 3 || ran["stays"] != 3 || ran["plain"] != 1 || ran["skipped"] != 3 || ran["false"] != 1 {
		t.Errorf("runs %v, want settles 3, stays 3, plain 1, skipped 3, false 1", ran)
	}
	if m := rep.Results[3].Message; m != "compared an ancestor\nread again: runs a later commit" {
		t.Errorf("the skipped unknown says %q, want its message and the newest gap", m)
	}
	if slices.Sort(told); !slices.Equal(told, []string{"Application argocd/settles", "Application argocd/skipped", "Application argocd/stays"}) {
		t.Errorf("told %v, want each of the three awaiting reconcilers once", told)
	}
}
