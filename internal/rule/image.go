package rule

import (
	"fmt"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/imageref"
)

// The image helper reads a container image reference with internal/imageref,
// the reader agree's compare: image uses, so an assert and an agree rule
// never read one reference two ways:
//
//	image_ref(s)  the parts of the reference s, as a map of strings
//
// The map holds registry (docker.io when s names none), repository (the
// path, library/nginx for nginx on Docker Hub), name (the two joined by a
// slash), tag (latest when s writes neither a tag nor a digest, "" when it
// writes a digest alone) and digest ("" for none). A value that is no
// reference, such as one holding ${VAR} or a template's {{ }}, is an error,
// so the rule is unknown.

// imageHelpers declares image_ref.
func imageHelpers() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Function("image_ref",
			cel.Overload("errata_image_ref_string", []*cel.Type{cel.StringType}, cel.MapType(cel.StringType, cel.StringType),
				cel.UnaryBinding(stringFunc("image_ref", func(s string) (ref.Val, error) {
					r, err := imageref.Parse(s)
					if err != nil {
						return nil, fmt.Errorf("%q is no image reference: %w", s, err)
					}
					return types.NewStringStringMap(types.DefaultTypeAdapter, map[string]string{
						"registry": r.Registry, "repository": r.Repository, "name": r.Name(), "tag": r.Tag, "digest": r.Digest,
					}), nil
				})))),
	}
}

// imageCosts charges image_ref() 1 and the bytes it reads, as semverCosts
// charges the semver helpers.
func imageCosts() []cost.TrackerOption {
	return []cost.TrackerOption{
		cost.OverloadTracker("errata_image_ref_string", func(args []ref.Val, _ ref.Val) *uint64 {
			n := uint64(1)
			if s, ok := args[0].(types.String); ok {
				n += uint64(len(s))
			}
			return &n
		}),
	}
}

// agreeImage is agree with compare: image over the distinct values. Each
// must read as an image reference (imageref.Parse), or the rule is
// unknown, naming each one that does not; a value is never compared as
// text. The references agree as imageref.Disagree decides: one name and one
// tag, and one digest where they write one. A false rule's message names
// the first pair that does not, then lists each value with its places and
// the reference it was read as. blamed is the later of that pair, -1 for
// any other verdict.
func agreeImage(groups []distinct) (verdict check.Verdict, message string, blamed int) {
	texts := make([]string, len(groups))
	for i, g := range groups {
		texts[i] = g.text
	}
	q := newQuoter(texts)
	refs := make([]imageref.Ref, len(groups))
	var unread []string
	for i, g := range groups {
		r, err := imageref.Parse(g.text)
		if err != nil {
			unread = append(unread, fmt.Sprintf("%s at %s: %v", q.quote(g.text), places(g), err))
		}
		refs[i] = r
	}
	if len(unread) > 0 {
		return check.VerdictUnknown, "agree: compare image reads every value as an image reference, and cannot read " +
			count(len(unread), "value") + "\n  " + strings.Join(unread, "\n  "), -1
	}
	first, second, differ := imageref.Disagree(refs)
	if !differ {
		return check.VerdictTrue, "", -1
	}
	var b strings.Builder
	b.WriteString("agree: the image references " + q.quote(texts[first]) + " and " + q.quote(texts[second]) + " " + imageDiffer(refs[first], refs[second]))
	for i, g := range groups {
		fmt.Fprintf(&b, "\n  %s (%s) at %s", q.quote(g.text), clip(refs[i].String()), places(g))
	}
	return check.VerdictFalse, b.String(), second
}

// imageDiffer says how a and b, which imageref.Disagree found to name two
// images, differ: the first of name, tag and digest that does.
func imageDiffer(a, b imageref.Ref) string {
	switch {
	case a.Name() != b.Name():
		return "name two repositories"
	case a.Tag != b.Tag:
		return "name two tags"
	}
	return "name two digests"
}
