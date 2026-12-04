// Package helmvalues reads the container images a Helm chart's values
// name: a values.yaml, or the values a HelmRelease, an Argo CD Application
// or a kustomization's helmCharts write inline, as core's tree holds them.
// A chart's templates are free to build an image from any values, so it
// reads the shapes charts agree on, those helm create writes and the
// Bitnami charts use: a string under a key named image, and a mapping
// under such a key that holds a repository, with a registry before it and
// a tag and a digest after it. It joins such a mapping into the one
// reference the chart's template writes, and marks not literal what the
// template computes or what the charts render in more than one way: a
// mapping with no tag, which helm create fills in with the chart's
// appVersion, one with a digest, which helm create drops and Bitnami writes
// in place of the tag, one with a key the shapes do not know, a part Helm's
// YAML 1.1 reads as no string, which the template prints in Go's form, any
// value holding a template's {{, and every image of a tree that sets a
// global registry, which Bitnami puts in place of each image's. Readers that
// meet Helm values share it, since no reader imports another. It reads a
// tree a reader parsed and opens no file, but for the reader of a values
// file it builds (Images).
package helmvalues

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Walk returns every image the values tree root names, in the tree's order,
// each at the line of its string or of its repository, with the path of
// keys to it as its origin, such as sidecar.image or
// extraContainers[0].image. At.File is left for the caller to set. A tree
// naming more than core.MaxValues images is refused.
//
// A tree that sets a global registry, a non-empty imageRegistry under a
// key named global at any depth, as a parent chart sets one for its
// subcharts, makes every image it names not literal: the Bitnami charts'
// common.images.image puts global.imageRegistry in place of each image's
// own registry, so the chart pulls from a registry the image does not
// write, and another chart may read it otherwise.
func Walk(root *core.Node) ([]check.Value, error) {
	w := walker{out: []check.Value{}}
	if err := w.walk(root, ""); err != nil {
		return nil, err
	}
	w.settle()
	return w.out, nil
}

// walker is one walk: the images found so far, by each the texts of its
// parts that YAML 1.1 may read as other text (mayRetype), and whether the
// tree sets a global registry.
type walker struct {
	out    []check.Value
	asks   [][]string
	global bool
}

// settle marks not literal every image of a tree that sets a global
// registry, and each image a part of which Helm reads as other text than
// the tree holds, asking the loaders of every part's text at once
// (retyped).
func (w *walker) settle() {
	var texts []string
	for _, a := range w.asks {
		texts = append(texts, a...)
	}
	other := retyped(texts)
	for i := range w.out {
		if w.global || slices.ContainsFunc(w.asks[i], func(t string) bool { return other[t] }) {
			w.out[i].NotLiteral = true
		}
	}
}

// note marks w when the key k, whose value is v, sets a global registry:
// a mapping named global holding an imageRegistry that is a scalar with
// some text, not a null. Bitnami's helper takes the global with Sprig's
// default, which passes over an empty one.
func (w *walker) note(k string, v *core.Node) {
	if k != "global" || v.Shape != core.Mapping {
		return
	}
	if reg := v.Field["imageRegistry"]; written(reg) && reg.Type != core.TypeNull {
		w.global = true
	}
}

// walk adds the images under n, whose path is at.
func (w *walker) walk(n *core.Node, at string) error {
	switch n.Shape {
	case core.Mapping:
		for _, k := range n.Keys {
			w.note(k, n.Field[k])
			if err := w.member(n.Field[k], join(at, k), names(k)); err != nil {
				return err
			}
		}
	case core.Sequence:
		for i, item := range n.Items {
			if err := w.walk(item, at+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
		}
	case core.Scalar:
		// A scalar under a key that names no image holds none.
	}
	return nil
}

// member adds the image v names, when its key names an image and v is
// one, or else the images under v.
func (w *walker) member(v *core.Node, at string, image bool) error {
	if !image {
		return w.walk(v, at)
	}
	ref, asks, ok := reference(v)
	if !ok {
		return w.walk(v, at)
	}
	if len(w.out) == core.MaxValues {
		return fmt.Errorf("the values name more than %d images, the limit", core.MaxValues)
	}
	ref.Origin = at
	w.out = append(w.out, ref)
	w.asks = append(w.asks, asks)
	return nil
}

// join is the path at, then key: a dot between them, and the key quoted
// when it holds what a path writes or is empty.
func join(at, key string) string {
	if key == "" || strings.ContainsAny(key, ".[]\" \t\r\n") || !strconv.IsPrint(rune(key[0])) {
		key = core.Quote(key)
	}
	if at == "" {
		return key
	}
	return at + "." + key
}

// names reports whether a key names an image, as charts write it: image,
// or a name that ends in Image, such as initImage, or Image itself.
func names(key string) bool {
	return key == "image" || strings.HasSuffix(key, "Image")
}

// Reference is the image v names, a string or a mapping with a repository,
// and ok false for anything else: a null, an empty string, a number, a
// boolean, a sequence, or a mapping with no repository string. A string
// Helm reads as other text (retyped) is not literal, nor is a {{ or a
// string under a tag errata does not know.
func Reference(v *core.Node) (check.Value, bool) {
	ref, asks, ok := reference(v)
	if !ok {
		return check.Value{}, false
	}
	w := walker{out: []check.Value{ref}, asks: [][]string{asks}}
	w.settle()
	return w.out[0], true
}

// reference is Reference before the loaders are asked: the image, and the
// texts of its parts to ask them of.
func reference(v *core.Node) (check.Value, []string, bool) {
	switch v.Shape {
	case core.Scalar:
		if v.Type != core.TypeString || v.Text == "" {
			return check.Value{}, nil, false
		}
		return check.Value{Text: v.Text, At: check.Location{Line: v.Line}, NotLiteral: v.NotLiteral || templated(v.Text)}, asked(v), true
	case core.Mapping:
		return joined(v)
	case core.Sequence:
		// A list of images is no one image; the walk reads its items.
	}
	return check.Value{}, nil, false
}

// joined is the reference a mapping with a repository makes: the registry,
// a slash and the repository, then a colon and the tag and an @ and the
// digest, each when the mapping writes it, and the texts of its parts to
// ask the loaders of. It is not literal where the charts' templates part
// ways or compute it (computed).
func joined(m *core.Node) (check.Value, []string, bool) {
	repo := m.Field["repository"]
	if !written(repo) || repo.Type != core.TypeString {
		return check.Value{}, nil, false
	}
	reg, tag, digest := part(m, "registry"), part(m, "tag"), part(m, "digest")
	text := repo.Text
	if reg != nil {
		text = reg.Text + "/" + text
	}
	if tag != nil {
		text += ":" + tag.Text
	}
	if digest != nil {
		text += "@" + digest.Text
	}
	parts := []*core.Node{repo, reg, tag, digest}
	var asks []string
	for _, p := range parts {
		asks = append(asks, asked(p)...)
	}
	return check.Value{Text: text, At: check.Location{Line: repo.Line}, NotLiteral: computed(m, text, parts)}, asks, true
}

// computed reports whether the chart's template may render the mapping m,
// which joins to text from parts (its repository, registry, tag and
// digest), as other text than text: with no tag it fills in the chart's
// appVersion; with a digest helm create's template drops the digest and
// Bitnami's drops the tag, so no one join is the rendering; a key the
// shapes do not know, such as name, may be one the template joins too
// (known); a part that is no string, such as the number 1e3, it prints in
// Go's form, 1000; it renders a {{; and a part under a tag errata does not
// know may be other text. A string part Helm reads as other text the
// loaders answer for (retyped).
func computed(m *core.Node, text string, parts []*core.Node) bool {
	tag, digest := parts[2], parts[3]
	if tag == nil || digest != nil || !known(m) || templated(text) {
		return true
	}
	return slices.ContainsFunc(parts, func(p *core.Node) bool { return p != nil && (p.NotLiteral || p.Type != core.TypeString) })
}

// keys are the keys of an image mapping the shapes know: the parts the
// join reads, and those helm create and the Bitnami charts write beside
// them that name no part of the reference.
var keys = map[string]bool{
	"registry": true, "repository": true, "tag": true, "digest": true,
	"pullPolicy": true, "pullSecrets": true, "debug": true,
}

// known reports whether every key of the image mapping m is one of keys.
func known(m *core.Node) bool {
	for _, k := range m.Keys {
		if !keys[k] {
			return false
		}
	}
	return true
}

// asked is the text of the part p to ask the loaders of, none when p is
// nil, no string, or a text YAML 1.1 cannot read as other text
// (mayRetype).
func asked(p *core.Node) []string {
	if p == nil || p.Type != core.TypeString || !mayRetype(p.Text) {
		return nil
	}
	return []string{p.Text}
}

// part is the scalar under key in m, or nil when there is none, it is
// empty, or it is a null, a mapping or a sequence.
func part(m *core.Node, key string) *core.Node {
	n := m.Field[key]
	if !written(n) || n.Type == core.TypeNull {
		return nil
	}
	return n
}

// written reports whether n is a scalar holding some text.
func written(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && n.Text != ""
}

// templated reports whether text holds a template's {{, which a chart's tpl
// call renders.
func templated(text string) bool { return strings.Contains(text, "{{") }
