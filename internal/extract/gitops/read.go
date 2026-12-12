package gitops

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/extract/core/workload"
	"github.com/f-klement/errata/internal/repourl"
)

// extractor reads one manifest file. inSet marks a file of a set, where a
// file with no object the selector matches adds no value rather than being
// refused: a glob over every manifest holds the kind in some of them.
type extractor struct {
	core.Source
	spec    Spec
	parsers core.Parsers
	inSet   bool
	// valueLimit is the most values the file returns, core.MaxValues; a
	// test lowers it.
	valueLimit int
	// repo is the repository value files are placed in (valueFiles), nil
	// for any other field.
	repo *repository
}

// repository is the repository a run reads: the url of each of its
// remotes, and the root's path below its top, written with slashes.
type repository struct {
	remotes []string
	below   string
}

// path is the text of h, a value file, as a path from the root, and
// whether it is not literal. It is h's path (gitopsres.Hit.Path) from the
// root when h's source's repoURL names one of r's remotes, as Argo CD
// compares repositories (repourl.Normal), and h as the file writes it,
// not literal, otherwise: errata cannot tell that a source of another
// repoURL is this repository, and a file another repository holds is no
// file of this one, there or not. why then says so, naming the remotes as
// the cause, for the rule's message (check.Value.NotLiteralWhy). A path
// above the root starts with ../, which exists reads as leaving the
// repository. A reader given no repository places nothing.
func (r *repository) path(h gitopsres.Hit) (text string, notLiteral bool, why string) {
	if r == nil || h.Repository == "" {
		return h.Node.Text, true, ""
	}
	for _, remote := range r.remotes {
		if repourl.Normal(remote) == repourl.Normal(h.Repository) {
			return relative(r.below, h.Path), false, ""
		}
	}
	if len(r.remotes) == 0 {
		return h.Node.Text, true, "this repository has no git remote, and errata ties an Argo CD source to it only by a remote its repoURL names"
	}
	return h.Node.Text, true, fmt.Sprintf("the repoURL it is read from, %s, names none of this repository's git remotes, and errata ties an Argo CD source to it only by a remote its repoURL names", core.Quote(h.Repository))
}

// relative is p, a path from the top, from the directory below below.
func relative(below, p string) string {
	rel, err := filepath.Rel(filepath.FromSlash(below), filepath.FromSlash(p))
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract reads the file under root and returns the values of the field
// in the objects the spec selects.
func (e extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return core.ExtractOne(ctx, root, e.Source, e)
}

// FromShared returns the values in data, the bytes of the file, with the
// budgets the files of a set read before it have spent.
func (e extractor) FromShared(data []byte, spent *core.Spent) ([]check.Value, error) {
	docs, err := workload.Parse(e.Source, e.parsers, data, spent)
	if err != nil {
		return nil, err
	}
	if err := workload.Hidden(docs); err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	objs := e.selected(workload.Objects(docs))
	if len(objs) == 0 && !e.inSet {
		return nil, fmt.Errorf("%s: no object is %s", e.File, e.spec.Object)
	}
	var vs []check.Value
	var held int64
	for _, obj := range objs {
		hits, err := gitopsres.ReadAs(obj, e.spec.Object.Kind, e.spec.Field)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.File, err)
		}
		if vs, err = e.values(vs, &held, obj, hits); err != nil {
			return nil, err
		}
	}
	return workload.MarkTemplated(e.File, data, vs)
}

// selected is every object of objs the spec's Object matches, in the
// file's order.
func (e extractor) selected(objs []*core.Node) []*core.Node {
	var out []*core.Node
	for _, obj := range objs {
		if e.spec.Object.matches(obj) {
			out = append(out, obj)
		}
	}
	return out
}

// matches reports whether obj is an object o selects, or may be one: of
// o's kind in its API group (gitopsres.KindOf), and of o's namespace and
// name when o sets them. A field o chooses obj by that the file only
// computes may hold what o names once the program that loads the file
// fills its tag in, so obj is read, as the kind o names, its values not
// literal (computed), rather than passed over.
func (o Object) matches(obj *core.Node) bool {
	return !slices.ContainsFunc(o.fields(obj), func(c choice) bool { return !c.computed && c.text != c.want })
}

// computed reports whether a field o chose obj by is not literal: its kind
// or apiVersion, which KindOf reads together, or the name or namespace o
// names.
func (o Object) computed(obj *core.Node) bool {
	return slices.ContainsFunc(o.fields(obj), func(c choice) bool { return c.computed })
}

// choice is a field an Object chooses an object by: the text the object
// holds there, the text the Object names, and whether the file only
// computes the field.
type choice struct {
	text, want string
	computed   bool
}

// fields is each field o chooses obj by: its kind, and the name and
// namespace o names. A field is computed when the node that holds it is,
// such as metadata: !Ref m, since the tag may write it.
func (o Object) fields(obj *core.Node) []choice {
	inMeta := obj.NotLiteral || notLiteral(obj.Member("metadata"))
	kind := obj.NotLiteral || notLiteral(obj.Member("kind")) || notLiteral(obj.Member("apiVersion"))
	cs := []choice{{gitopsres.KindOf(obj), o.Kind, kind}}
	if o.Name != "" {
		cs = append(cs, choice{gitopsres.Name(obj), o.Name, inMeta || notLiteral(obj.Member("metadata", "name"))})
	}
	if o.Namespace != "" {
		cs = append(cs, choice{namespace(obj), o.Namespace, inMeta || notLiteral(obj.Member("metadata", "namespace"))})
	}
	return cs
}

// notLiteral reports whether n is a node the file only computes.
func notLiteral(n *core.Node) bool { return n != nil && n.NotLiteral }

// namespace is the namespace of obj: the one it writes, or default.
func namespace(obj *core.Node) string {
	if ns := metadata(obj, "namespace"); ns != "" {
		return ns
	}
	return "default"
}

// metadata is the text of the scalar under key in obj's metadata, or "".
func metadata(obj *core.Node, key string) string {
	v := obj.Member("metadata", key)
	if v == nil || v.Shape != core.Scalar {
		return ""
	}
	return v.Text
}

// String is the selector as a message names it: its kind, and each other
// field it sets.
func (o Object) String() string {
	var b strings.Builder
	b.WriteString("of kind " + core.Quote(o.Kind))
	for _, f := range []struct{ what, v string }{{"namespace", o.Namespace}, {"name", o.Name}} {
		if f.v != "" {
			b.WriteString(", " + f.what + " " + core.Quote(f.v))
		}
	}
	return b.String()
}

// values appends to vs a value for each hit of obj, refusing more than
// core.MaxValues values, or values of more bytes than the file's limit,
// held counting the bytes of vs. Each value's origin names the object and
// the place the value stands in it. Every value of an object chosen by a
// field the file only computes is not literal (Object.computed).
func (e extractor) values(vs []check.Value, held *int64, obj *core.Node, hits []gitopsres.Hit) ([]check.Value, error) {
	name := core.Quote(gitopsres.Name(obj))
	yaml := !workload.JSON(e.File)
	computed := e.spec.Object.computed(obj)
	for _, h := range hits {
		if len(vs) == e.valueLimit {
			return nil, fmt.Errorf("%s: the objects hold more than %d values of %s, the limit", e.File, core.MaxValues, e.spec.Field)
		}
		if *held += int64(len(h.Node.Text)); *held > e.Limit {
			return nil, fmt.Errorf("%s: the values of %s hold more bytes than the extractor's max_bytes; aliases can repeat a value, so set max_bytes: higher", e.File, e.spec.Field)
		}
		text, notLiteral, why := h.Node.Text, h.NotLiteralIn(yaml) || computed, h.Why
		if e.spec.Field == gitopsres.ValueFiles && !notLiteral {
			text, notLiteral, why = e.repo.path(h)
		}
		vs = append(vs, check.Value{
			Text:          text,
			At:            check.Location{File: e.File, Line: h.Node.Line},
			NotLiteral:    notLiteral,
			NotLiteralWhy: why,
			Origin:        e.spec.Object.Kind + " " + name + " " + h.At,
		})
	}
	return vs, nil
}
