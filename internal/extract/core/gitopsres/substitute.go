package gitopsres

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
)

// SubstituteMark is the label or annotation by which an object turns off
// Flux's post-build substitution in itself: kustomize-controller leaves
// the ${name} of an object that carries it with the value disabled as it
// is.
const SubstituteMark = "kustomize.toolkit.fluxcd.io/substitute"

// fluxKustomizeGroup is the API group of Flux's Kustomization, which is
// not kustomize's own (kustomize.config.k8s.io).
const fluxKustomizeGroup = "kustomize.toolkit.fluxcd.io"

// MaxScanned is the most YAML files the scan of one repository for Flux's
// post-build substitution lists (Substitutes), as the markers' walk lists
// every file git tracks to its own bound: a repository the size of the
// Linux kernel's tree holds some 80000 files, few of them YAML.
const MaxScanned = 100_000

// YAMLParse is the YAML parser a reader hands Substitutes, core.Parsers'
// YAML: the documents of data, with expanded the nodes YAML aliases have
// added so far.
type YAMLParse = func(data []byte, expanded int) ([]*core.Node, int, error)

// substitutesKey is the run's key of the scan of one root.
type substitutesKey struct{ root string }

// Substitutes reports whether Flux may substitute the ${name} of the
// manifests under root: whether a file git tracks there holds a Flux
// Kustomization whose spec.postBuild substitutes (substituting). The scope
// is the repository, not the Kustomization's spec.path: a build reaches
// files outside its path (resources: [../base]) and Flux substitutes in
// the build's output, and a reader of one file cannot tell which builds
// reach it without reading every kustomization file. That errs toward not
// literal, never toward a value the cluster does not hold. Files git's
// index cannot list, as at a root no repository holds, or more than
// MaxScanned of them, a file the scan cannot read, such as one over the
// size a read allows or one the working tree lacks, and one that names
// Flux's group or postBuild and does not parse, count as substituting,
// since nothing in the scan reads as no postBuild for want of a read. The
// run scans each root once (check.Shared). A Kustomization kept in
// another repository, which points its source at this one, has no
// postBuild here to find, so its substitutions stay literal unless the
// config says Flux substitutes (check.FluxSubstitutes), which holds with
// no scan.
func Substitutes(ctx context.Context, root string, parse YAMLParse) (bool, error) {
	if check.FluxSubstitutes(ctx) {
		return true, nil
	}
	return check.Shared(ctx, substitutesKey{root}, func() (bool, error) { return substitutes(ctx, root, parse) })
}

// substitutes is Substitutes, unshared.
func substitutes(ctx context.Context, root string, parse YAMLParse) (bool, error) {
	files, err := core.CheckFiles("flux", []string{"**/*.yaml", "**/*.yml"}, 0)
	if err != nil {
		return false, err
	}
	named, err := files.WithFileLimit(MaxScanned).List(ctx, root)
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case err != nil:
		// No git index lists the files, as at a root no repository
		// holds, or it lists more than the scan reads: no file can be
		// ruled out.
		return true, nil
	}
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return false, err
	}
	defer r.Close()
	for _, n := range named {
		// A symlink git tracks leads to a file read under its own name,
		// or to none of the repository's.
		if n.Link {
			continue
		}
		if found, err := substitutingFile(ctx, r, n.File, parse); found || err != nil {
			return found, err
		}
	}
	return false, nil
}

// substitutingFile reports whether file, read through r, may hold a Flux
// Kustomization that substitutes (substituting). A file the scan cannot
// read may, one over the size a read allows or one the working tree
// lacks alike: the scope is the repository, so a read's error would
// refuse a rule over a file it never reads. Only ctx ending is the error.
func substitutingFile(ctx context.Context, r *core.Reader, file string, parse YAMLParse) (bool, error) {
	data, err := r.Read(core.Source{File: file, Limit: core.MaxBytes(0)})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return readSubstitutes(data, err, parse), nil
}

// readSubstitutes is substituting of data, a read's bytes, where err is
// the read's error: a read that failed may hold a Kustomization that
// substitutes.
func readSubstitutes(data []byte, err error, parse YAMLParse) bool {
	return err != nil || substituting(data, parse)
}

// substituting reports whether data, a YAML file's bytes, may hold a Flux
// Kustomization that substitutes: one whose bytes name Flux's group or
// postBuild and that does not parse, or an object of it that is one, or
// may be (substitutes).
func substituting(data []byte, parse YAMLParse) bool {
	if !bytes.Contains(data, []byte(fluxKustomizeGroup)) && !bytes.Contains(data, []byte("postBuild")) {
		return false
	}
	docs, _, err := parse(data, 0)
	if err != nil {
		return true
	}
	for _, d := range docs {
		if d.Shape != core.Mapping && d.NotLiteral {
			return true
		}
	}
	for _, obj := range workload.Objects(docs) {
		if substitutesIn(obj) {
			return true
		}
	}
	return false
}

// substitutesIn reports whether obj is a Flux Kustomization whose
// postBuild substitutes, or may be one: its apiVersion or kind the file
// only computes, or a postBuild, or the spec that holds it, under a tag
// errata does not know. A postBuild substitutes with a variable to set in
// substitute or substituteFrom, or with substituteStrategy Always, which
// fills in each ${name:=default} with no variable set.
func substitutesIn(obj *core.Node) bool {
	if !mayBeFluxKustomization(obj) {
		return false
	}
	spec := obj.Field["spec"]
	if spec != nil && spec.NotLiteral {
		return true
	}
	return postBuildSubstitutes(member(obj, "spec.postBuild"))
}

// postBuildSubstitutes reports whether pb, a Kustomization's
// spec.postBuild, nil for none, substitutes, or may: one under a tag
// errata does not know, or no mapping, may.
func postBuildSubstitutes(pb *core.Node) bool {
	switch {
	case pb == nil:
		return false
	case pb.NotLiteral || pb.Shape != core.Mapping:
		return true
	}
	strategy := pb.Field["substituteStrategy"]
	return held(pb.Field["substitute"]) || held(pb.Field["substituteFrom"]) ||
		strategy != nil && (strategy.NotLiteral || strategy.Text == "Always")
}

// mayBeFluxKustomization reports whether obj is a Kustomization of Flux's
// group, or may be: its apiVersion or kind the file only computes.
func mayBeFluxKustomization(obj *core.Node) bool {
	apiVersion, kind := obj.Field["apiVersion"], obj.Field["kind"]
	if apiVersion != nil && apiVersion.NotLiteral || kind != nil && kind.NotLiteral {
		return true
	}
	group, _, _ := strings.Cut(text(obj, "apiVersion"), "/")
	return group == fluxKustomizeGroup && text(obj, "kind") == "Kustomization"
}

// held reports whether n, a substitute map or a substituteFrom list, holds
// anything, or may: a mapping or a list that is not empty, or a node under
// a tag errata does not know.
func held(n *core.Node) bool {
	switch {
	case n == nil:
		return false
	case n.NotLiteral:
		return true
	case n.Shape == core.Mapping:
		return len(n.Keys) > 0
	case n.Shape == core.Sequence:
		return len(n.Items) > 0
	}
	return false
}

// SubstitutionOff reports whether obj carries SubstituteMark: disabled,
// as a label or an annotation, so Flux leaves its ${name} as it is. A mark
// whose value the file only computes does not count, which errs toward
// not literal.
func SubstitutionOff(obj *core.Node) bool {
	meta := obj.Field["metadata"]
	if meta == nil || meta.Shape != core.Mapping {
		return false
	}
	return disables(meta.Field["labels"]) || disables(meta.Field["annotations"])
}

// disables reports whether m, an object's labels or annotations, sets
// SubstituteMark to disabled, as text the file writes.
func disables(m *core.Node) bool {
	if m == nil || m.Shape != core.Mapping {
		return false
	}
	v := m.Field[SubstituteMark]
	return v != nil && v.Shape == core.Scalar && !v.NotLiteral && v.Text == "disabled"
}

// SubstitutionOffIn is SubstitutionOff of doc, an object as a YAML or a
// JSON decoder gives it, such as one a render returns.
func SubstitutionOffIn(doc map[string]any) bool {
	meta, _ := doc["metadata"].(map[string]any)
	for _, under := range []string{"labels", "annotations"} {
		m, _ := meta[under].(map[string]any)
		if v, _ := m[SubstituteMark].(string); v == "disabled" {
			return true
		}
	}
	return false
}

// MarkSubstituted marks not literal, in place, each scalar of obj, a
// manifest's object, that holds a variable Flux's substitution replaces
// (FluxVariable), and each mapping with a key that holds one, unless obj
// turns the substitution off (SubstitutionOff).
// A reader calls it only where Substitutes holds. In place is safe: Flux
// substitutes in every field of the object, so a node an alias shares
// within it is substituted wherever it stands, and one a List's item
// shares with an item that turns substitution off errs toward not
// literal.
func MarkSubstituted(obj *core.Node) {
	if !SubstitutionOff(obj) {
		markVariables(obj)
	}
}

// markVariables marks not literal each scalar below n that FluxVariable
// holds, and each mapping with a key that holds one: Flux substitutes the
// whole text, keys included, so such a mapping's keys are not the file's.
func markVariables(n *core.Node) {
	switch n.Shape {
	case core.Mapping:
		if slices.ContainsFunc(n.Keys, FluxVariable) {
			n.NotLiteral = true
		}
		for _, v := range n.Vals {
			markVariables(v)
		}
	case core.Sequence:
		for _, v := range n.Items {
			markVariables(v)
		}
	case core.Scalar:
		if FluxVariable(n.Text) {
			n.NotLiteral = true
		}
	}
}
