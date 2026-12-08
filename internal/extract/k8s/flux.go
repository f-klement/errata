package k8s

import (
	"context"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
)

// scoped is e with substitutes set from the repository under root
// (gitopsres.Substitutes): whether Flux may substitute the ${name} of its
// manifests.
func (e extractor) scoped(ctx context.Context, root string) (extractor, error) {
	on, err := gitopsres.Substitutes(ctx, root, e.parsers.YAML)
	e.substitutes = on
	return e, err
}

// markSubstituted marks not literal each value of objs that Flux's
// post-build substitution replaces, when e reads in a repository where
// Flux substitutes (gitopsres.MarkSubstituted).
func (e extractor) markSubstituted(objs []*core.Node) {
	if !e.substitutes {
		return
	}
	for _, obj := range objs {
		gitopsres.MarkSubstituted(obj)
	}
}

// buildScoped is core.BuildOneOrSet of w, its readers made by build, whose
// argument is whether they mark Flux's substitutions. A reader of one file
// asks the repository itself as it reads (scoped); a set's readers read
// through FromShared, which has no root to ask, so a set is one of each
// (scopedSet).
func buildScoped(w core.Where, p core.Parsers, build func(substitutes bool) core.BuildOne) (check.Extractor, error) {
	literal, err := core.BuildOneOrSet(kindKey, w, build(false))
	if err != nil || w.Files == nil {
		return literal, err
	}
	substituted, err := core.BuildOneOrSet(kindKey, w, build(true))
	if err != nil {
		return nil, err
	}
	return scopedSet{literal: literal, substituted: substituted, yaml: p.YAML}, nil
}

// scopedSet is a set of manifests read by readers that mark Flux's
// substitutions, substituted, where the repository it reads in has
// Flux substitute, and by literal ones elsewhere.
type scopedSet struct {
	literal, substituted check.Extractor
	yaml                 gitopsres.YAMLParse
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (s scopedSet) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return s.Extract(ctx, root)
}

// Extract reads the set under root with the readers its repository's
// scope chooses.
func (s scopedSet) Extract(ctx context.Context, root string) ([]check.Value, error) {
	on, err := gitopsres.Substitutes(ctx, root, s.yaml)
	switch {
	case err != nil:
		return nil, err
	case on:
		return s.substituted.Extract(ctx, root)
	}
	return s.literal.Extract(ctx, root)
}
