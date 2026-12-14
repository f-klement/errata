package config

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract"
	"github.com/f-klement/errata/internal/live"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/rendered"
)

// Keys are the keys of the kinds an extract: entry may set besides a
// plugin's: extract's, rendered, applied and live, which a plugin may not
// take as its name either.
func Keys() []string { return append(extract.Keys(), rendered.Key, rendered.AppliedKey, live.Key) }

// providerKinds are the kinds of errata's own that reach a provider
// plugin among set's, by key: rendered, applied and live. extract cannot list
// them, since each imports it for the k8s reader, so config sets them
// beside an entry's built in kinds as it sets a plugin's.
func providerKinds(ctx context.Context, set *plugin.Set) map[string]*check.ExtractorKind {
	return map[string]*check.ExtractorKind{rendered.Key: renderedKind(ctx, set), rendered.AppliedKey: appliedKind(ctx, set), live.Key: liveKind(ctx, set)}
}

// providerOf is the provider of set named name, or nil when there is none.
func providerOf(ctx context.Context, set *plugin.Set, name string) provider.Provider {
	if ps := set.Providers(ctx, []string{name}); len(ps) == 1 {
		return ps[0]
	}
	return nil
}

// renderedKind is the rendered kind, whose entries render through the
// provider plugin they name among set's. rendered imports extract, for the
// parsers its reader reads with, so extract cannot list it; config sets
// it beside an entry's built in kinds as it sets a plugin's
// (extract.Spec.With). A provider the lock does not pin, or whose build
// is not installed, is still one, whose Lacks says how to install it, and
// the entry's extractor fails saying so.
func renderedKind(ctx context.Context, set *plugin.Set) *check.ExtractorKind {
	return &check.ExtractorKind{
		Key:  rendered.Key,
		Spec: reflect.TypeFor[rendered.Spec](),
		Decode: func(raw json.RawMessage) (any, error) {
			var s rendered.Spec
			err := decodeStrict(raw, &s)
			return s, err
		},
		Build: func(spec any) (check.Extractor, error) {
			s := spec.(rendered.Spec)
			return rendered.Build(s, providerOf(ctx, set, s.Provider))
		},
		Place:    func(spec any) any { return rendered.Place(spec.(rendered.Spec)) },
		Resolve:  func(spec any) any { return rendered.Resolve(spec.(rendered.Spec)) },
		Describe: func(spec any) check.Description { return rendered.Describe(spec.(rendered.Spec)) },
		ForRule:  func(spec any, _ string) any { return spec },
	}
}

// appliedKind is the applied kind, whose entries predict, and render first,
// through the provider plugin they name among set's, set beside an entry's
// built in kinds as renderedKind is.
func appliedKind(ctx context.Context, set *plugin.Set) *check.ExtractorKind {
	return &check.ExtractorKind{
		Key:  rendered.AppliedKey,
		Spec: reflect.TypeFor[rendered.AppliedSpec](),
		Decode: func(raw json.RawMessage) (any, error) {
			var s rendered.AppliedSpec
			err := decodeStrict(raw, &s)
			return s, err
		},
		Build: func(spec any) (check.Extractor, error) {
			s := spec.(rendered.AppliedSpec)
			return rendered.BuildApplied(s, providerOf(ctx, set, s.Provider))
		},
		Place:    func(spec any) any { return rendered.PlaceApplied(spec.(rendered.AppliedSpec)) },
		Resolve:  func(spec any) any { return rendered.ResolveApplied(spec.(rendered.AppliedSpec)) },
		Describe: func(spec any) check.Description { return rendered.DescribeApplied(spec.(rendered.AppliedSpec)) },
		ForRule:  func(spec any, _ string) any { return spec },
	}
}

// liveKind is the live kind, whose entries read the live system through
// the provider plugin they name among set's, as renderedKind's render
// through one.
func liveKind(ctx context.Context, set *plugin.Set) *check.ExtractorKind {
	return &check.ExtractorKind{
		Key:  live.Key,
		Spec: reflect.TypeFor[live.Spec](),
		Decode: func(raw json.RawMessage) (any, error) {
			var s live.Spec
			err := decodeStrict(raw, &s)
			return s, err
		},
		Build: func(spec any) (check.Extractor, error) {
			return live.BuildWith(spec.(live.Spec), func(name string) provider.Provider { return providerOf(ctx, set, name) })
		},
		Place:    func(spec any) any { return live.Place(spec.(live.Spec)) },
		Resolve:  func(spec any) any { return live.Resolve(spec.(live.Spec)) },
		Describe: func(spec any) check.Description { return live.Describe(spec.(live.Spec)) },
		ForRule:  func(spec any, _ string) any { return spec },
	}
}
