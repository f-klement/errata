package live

import (
	"context"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/provider"
)

// settling judges objs, read in the repository at root, by the state of
// the reconciler that applies them, such as an Argo CD Application that has
// not synced the checked commit: its state when it has not settled them,
// with what a false their values give becomes, and a zero judgement when it
// has, or when no reconciler applies them. The extractor of a kubernetes
// entry holds one, reconcile, which reads the facts the provider's read
// reply gives each object (ADR 0034).
type settling func(ctx context.Context, root string, objs []provider.Object) judgement

// judgement is what settling says of a read: state, "" when the drift it
// found is an erratum, and becomes, what a false its values give becomes
// otherwise. A settling that judges each object alone also gives objects,
// the drift of each object its reconciler has not settled, by the file of
// its values, and settled, whether the read holds an object whose drift is
// an erratum (check.Unsettled). awaits says an unknown is unknown only
// until the reconciler compares the checked commit: of a row, its own; of
// a read, that each of its unknown rows awaits (check.Unsettled.Awaits).
type judgement struct {
	state   string
	becomes check.Drift
	objects map[string]check.Drift
	settled bool
	awaits  bool
}

// settled is vs, the values read from objs, as the extractor returns them:
// with check.Unsettled, the reconciler's state and what a false becomes
// when settle says the reconciler has not settled objs, which makes a live
// rule they make false pending, skipped or unknown unless it is false
// without them (ADR 0032), and as they are otherwise.
func settled(ctx context.Context, root string, settle settling, vs []check.Value, objs []provider.Object) ([]check.Value, error) {
	if settle == nil {
		return vs, nil
	}
	if j := settle(ctx, root, objs); j.state != "" {
		return nil, &check.Unsettled{Values: vs, State: j.state, Becomes: j.becomes, Objects: j.objects, Settled: j.settled, Awaits: j.awaits}
	}
	return vs, nil
}
