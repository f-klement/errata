package rendered

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// unread is an error when the entry's read took no value from an object of
// objs whose source varies and where a value it would select may be one
// the provider cannot vouch for (reaches), so allow_empty never passes a
// read that a varying value could fill (#416). read says, for each of
// objs, whether the read took a value from it. An object that does not
// vary, or that the read cannot reach, keeps a read of none as empty.
func (x *extractor) unread(objs []provider.Object, read []bool) error {
	for i, o := range objs {
		if read[i] || !x.reaches(o) {
			continue
		}
		what := "marks it whole"
		if !o.NotLiteral {
			what = "marks " + strings.Join(o.Marks, ", ")
		}
		return fmt.Errorf("%s: the path selects no value of the %s %s from %s, where %s %s: a value the path would select there is unknown, since %s cannot vouch for it", Key, o.Kind, o.Name, o.File, x.provider.Name(), what, x.provider.Name())
	}
	return nil
}

// reaches reports whether a read of no value from o may miss a value its
// source writes, and so never for an object that does not vary: the
// entry's selector selects o (by kind alone where o is marked whole,
// since the mark may hold its apiVersion, name or namespace), and o is
// marked whole, or a mark of o is below a node the entry reads
// its path at (below) and the path is not apart from it
// (provider.TokensReach), or errata cannot place the path, as with a
// filter, which selects by a value a mark may change.
func (x *extractor) reaches(o provider.Object) bool {
	sel := x.s.Object
	if o.NotLiteral {
		// A whole mark may hold the apiVersion, the name or the namespace
		// the selector compares (ADR 0041), as a chart's Capabilities
		// choose an apiVersion, so each may be the selector's in another
		// render.
		sel.APIVersion, sel.Name, sel.Namespace = "", "", ""
	}
	if !sel.Selects(o.APIVersion, o.Kind, o.Namespace, o.Name) {
		return false
	}
	if o.NotLiteral {
		return true
	}
	steps, placed := provider.Steps(k8s.PathOf(x.s.As, x.s.Path))
	for _, m := range o.Marks {
		rests, ok := x.below(o.Doc, m)
		if !ok {
			return true
		}
		for _, rest := range rests {
			if !placed || provider.TokensReach(steps, rest) != provider.Apart {
				return true
			}
		}
	}
	return false
}

// hop is one step from a node to the item of a list that a selector names:
// a list under one of keys, and its item whose name is name.
type hop struct {
	keys []string
	name string
}

// containerKeys are the lists of a pod spec that hold containers, each of
// which the k8s reader reads a container of by name.
var containerKeys = []string{"containers", "initContainers", "ephemeralContainers"}

// hops are the steps from the object to the node the entry reads its
// path at: none for the object, else the container, then its port or its
// mount of the volume, or the pod's volume alone.
func (x *extractor) hops() []hop {
	switch {
	case x.s.Container == "" && x.s.Volume == "":
		return nil
	case x.s.Container == "":
		return []hop{{[]string{"volumes"}, x.s.Volume}}
	case x.s.Port != "":
		return []hop{{containerKeys, x.s.Container}, {[]string{"ports"}, x.s.Port}}
	case x.s.Volume != "":
		return []hop{{containerKeys, x.s.Container}, {[]string{"volumeMounts"}, x.s.Volume}}
	}
	return []hop{{containerKeys, x.s.Container}}
}

// below are the tokens of m, a mark of doc, past each node the entry reads
// its path at that m is under: all of m's for the object, and with hops,
// the tokens past them wherever m passes through them, the first anywhere
// in m (a pod spec sits at a depth its kind decides) and each next one
// right after. It is false where errata cannot tell: m is no pointer, or
// with hops, names no scalar of doc, so it may hold the very node the
// path is read at.
func (x *extractor) below(doc map[string]any, m string) ([][]string, bool) {
	tokens, ok := provider.Tokens(m)
	if !ok {
		return nil, false
	}
	hops := x.hops()
	if len(hops) == 0 {
		return [][]string{tokens}, true
	}
	if node, err := provider.Find(doc, m); err != nil || isNode(node) {
		return nil, false
	}
	var out [][]string
	for i := range tokens {
		if rest, ok := hopped(doc, m, tokens, i, hops); ok {
			out = append(out, rest)
		}
	}
	return out, true
}

// hopped is tokens past hops taken from the token at, and false when m,
// whose tokens they are, does not go through them there: each hop a key of
// its own and the item of the name it names, which doc holds at m's
// pointer that far.
func hopped(doc map[string]any, m string, tokens []string, at int, hops []hop) ([]string, bool) {
	for _, h := range hops {
		if at+1 >= len(tokens) || !slices.Contains(h.keys, tokens[at]) {
			return nil, false
		}
		item, err := provider.Find(doc, prefix(m, at+2))
		if err != nil {
			return nil, false
		}
		if named, _ := item.(map[string]any); named == nil || named["name"] != h.name {
			return nil, false
		}
		at += 2
	}
	return tokens[at:], true
}

// prefix is the pointer of the first n tokens of m.
func prefix(m string, n int) string {
	i := 0
	for range n {
		j := strings.IndexByte(m[i+1:], '/')
		if j < 0 {
			return m
		}
		i += j + 1
	}
	return m[:i]
}

// isNode reports whether v, a node of a decoded object, is a mapping or a
// list rather than a scalar.
func isNode(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}
