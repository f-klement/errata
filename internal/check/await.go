package check

import (
	"cmp"
	"context"
	"slices"
	"sync"
)

// Awaited is a reconciler a pending live read waits on: Reconciler names
// it as a message does, such as Application argocd/web, and Commit is the
// checked commit, with which of the two it is, such as 1a2b... (HEAD).
// errata check --wait-for-reconciler prints each one it waits on.
type Awaited struct{ Reconciler, Commit string }

type awaitKey struct{}

// awaits is what the reads of one check await, each once.
type awaits struct {
	mu   sync.Mutex
	list []Awaited
}

// WithAwaits is ctx for one check's run, whose reads tell it what they
// await (Await), and a function that returns what they told it so far, in
// order of reconciler and commit. The engine gives each check one, so a
// pending result names only what its own reads await.
func WithAwaits(ctx context.Context) (context.Context, func() []Awaited) {
	ctx = context.WithValue(ctx, awaitKey{}, &awaits{})
	return ctx, func() []Awaited { return AwaitsOf(ctx) }
}

// AwaitsOf is what the reads of the check ctx is for awaited so far
// (Await), in order of reconciler and commit; nil outside a check's run
// (WithAwaits), or when no read told it of one.
func AwaitsOf(ctx context.Context) []Awaited {
	a, ok := ctx.Value(awaitKey{}).(*awaits)
	if !ok {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := slices.Clone(a.list)
	slices.SortFunc(out, func(x, y Awaited) int {
		return cmp.Or(cmp.Compare(x.Reconciler, y.Reconciler), cmp.Compare(x.Commit, y.Commit))
	})
	return out
}

// Await tells the check ctx is for that one of its reads awaits w. Outside
// a check's run (WithAwaits) it does nothing.
func Await(ctx context.Context, w Awaited) {
	a, ok := ctx.Value(awaitKey{}).(*awaits)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.list, w) {
		a.list = append(a.list, w)
	}
}

// Awaiting is the error of an extractor that cannot judge its read until
// the reconciler Awaited names compares the checked commit, such as an
// Argo CD Application whose list of orphans is of an ancestor of it: Err
// says why. The rule is unknown, as for any error. A rule that is unknown
// for such errors alone, each naming a reconciler and a commit, waits on
// them (Result.Awaits), so errata check --wait-for-reconciler reads it
// again; it never becomes pending, and stays unknown at the wait's bound.
type Awaiting struct {
	Err     error
	Awaited Awaited
}

func (e *Awaiting) Error() string { return e.Err.Error() }

func (e *Awaiting) Unwrap() error { return e.Err }

// Names reports whether w names both a reconciler and a commit, the one
// form a wait can name: an Awaited without either waits on no one.
func (w Awaited) Names() bool { return w.Reconciler != "" && w.Commit != "" }
