package check

import "context"

type baseKey struct{}

// WithBase is ctx for a run whose diff base is base, the commit the change
// under check starts from, which errata check takes from --base or the CI
// system it runs in. A live rule then compares what a reconciler applied
// with base rather than HEAD: a merge request's HEAD is a merge commit no
// reconciler applies (ADR 0034).
func WithBase(ctx context.Context, base string) context.Context {
	return context.WithValue(ctx, baseKey{}, base)
}

// Base is the diff base of the run ctx is for, "" when it has none.
func Base(ctx context.Context) string {
	base, _ := ctx.Value(baseKey{}).(string)
	return base
}
