package engine

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/check"
)

// Waiting is what Wait waits with: Ticks, at each of which it reads the
// pending rules again; Bound, which fires, or is closed, once the wait has
// run out; and Awaiting, told of each reconciler a pending rule waits on
// (check.Awaited), once in the whole wait. errata check gives it a ticker
// and a timer; a test gives it channels it sends on itself.
type Waiting struct {
	Ticks    <-chan time.Time
	Bound    <-chan time.Time
	Awaiting func(check.Awaited)
}

// Wait is rep once the rules it holds awaiting a reconciler have been read
// again at each of w's ticks, until none is, w's bound runs out or ctx
// ends (errata check --wait-for-reconciler). A rule awaits a reconciler
// when it is pending, or unknown only until the reconcilers it names
// compare the checked commit (check.Result.Awaiting). Each round reads
// again only what still awaits one, in a run of its own, so no read of a
// provider is carried over from the round before (check.WithRun).
//
// A read again that gives true, false or a plain unknown is final, and
// never read again. A plain unknown, such as a read the API server failed
// in the middle of the wait, fails the run as it would have on the first
// read; a later round cannot turn it into a pass. An unknown that awaits a
// reconciler is read again as a pending result is, and stays unknown at
// the bound, never pending. A read again that gives a skip, such
// as a cluster errata reached before and does not reach now, or a
// reconciler that has moved past the checked commit, leaves the rule
// pending, and the next tick reads it again: a skip passes the run, and
// the pending rule it would replace may not (--fail-on-pending), and the
// unknown one does not. The kept result's message then ends with what the
// newest read again found. A rule still pending at the bound stays
// pending, and one still unknown stays unknown.
//
// The bound and the end of ctx are tested between rounds, never inside
// one: a round in progress when either comes ends first, since a read cut
// short is unknown, not pending. So the wait can overrun the bound by one
// round, which reads every pending rule once more, a rule's live reads
// one after another, each bounded by the plugin's read timeout.
func (e *Engine) Wait(ctx context.Context, rep check.Report, w Waiting) check.Report {
	seen := map[check.Awaited]bool{}
	announce(rep, seen, w.Awaiting)
	said := make([]string, len(rep.Results))
	for i, r := range rep.Results {
		said[i] = r.Message
	}
	for len(rep.Awaiting()) > 0 {
		select {
		case <-w.Bound:
			return rep
		case <-ctx.Done():
			return rep
		case <-w.Ticks:
		}
		// A tick may be ready with the bound or with the end of ctx, and
		// select picks any of them: the bound and ctx win, so no round
		// starts after either.
		select {
		case <-w.Bound:
			return rep
		case <-ctx.Done():
			return rep
		default:
		}
		rep = e.again(ctx, rep, said)
		announce(rep, seen, w.Awaiting)
	}
	return rep
}

// again is rep with each result that awaits a reconciler (Wait) read again
// in a run of its own: the new result takes its place, unless the new one
// is a skip. A skip keeps the result, whose message becomes said, the
// message of its newest read that was no skip, and a line with the skip's
// gap, so a long wait does not add a line at each tick. again keeps said
// up to date: said[i] is for rep.Results[i].
func (e *Engine) again(ctx context.Context, rep check.Report, said []string) check.Report {
	var jobs []job
	var at []int
	for i, r := range rep.Results {
		if r.Awaiting() {
			jobs = append(jobs, job{c: r.Check, witness: r.Witness})
			at = append(at, i)
		}
	}
	out := make([]check.Result, len(jobs))
	e.runAll(e.newRun(ctx), e.width(), jobs, out)
	rep.Results = slices.Clone(rep.Results)
	for k, i := range at {
		if out[k].Skipped() {
			// The line goes before the left out count, which a rule's
			// message ends with and a report that cuts it keeps whole
			// (check.LeftOutCount).
			body, tail := said[i], check.LeftOutCount(rep.Results[i].Extracted)
			if tail != "" && strings.HasSuffix(body, tail) {
				body, tail = strings.TrimSuffix(strings.TrimSuffix(body, tail), "\n"), "\n"+tail
			} else {
				tail = ""
			}
			rep.Results[i].Message = body + "\nread again: " + out[k].Gap + tail
			continue
		}
		rep.Results[i] = out[k]
		said[i] = out[k].Message
	}
	return rep
}

// announce calls tell with each reconciler a result of rep awaits that
// seen does not hold yet, and adds it to seen.
func announce(rep check.Report, seen map[check.Awaited]bool, tell func(check.Awaited)) {
	for _, r := range rep.Awaiting() {
		for _, a := range r.Awaits {
			if !seen[a] {
				seen[a] = true
				tell(a)
			}
		}
	}
}
