package check

import "context"

type fluxSubstitutesKey struct{}

// WithFluxSubstitutes is ctx for a run of a repository the config marks
// with flux.substitutes: true, one whose Flux Kustomizations, kept in
// another repository, may substitute the ${name} of its manifests. A
// reader then reads every such value as not literal, with no scan of the
// repository for a Kustomization (ADR 0035). errata check sets it from the
// config.
func WithFluxSubstitutes(ctx context.Context) context.Context {
	return context.WithValue(ctx, fluxSubstitutesKey{}, true)
}

// FluxSubstitutes reports whether ctx is a run under WithFluxSubstitutes.
func FluxSubstitutes(ctx context.Context) bool {
	on, _ := ctx.Value(fluxSubstitutesKey{}).(bool)
	return on
}
