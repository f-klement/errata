package devloop

import (
	"fmt"
	"slices"

	"github.com/f-klement/errata/internal/extract/core"
)

// budget is the nodes the copies of one file's read may still make. A
// profile copies the nodes it applies, and a patch may copy a part of the
// configuration into another, each copy as large as the configuration
// itself, so without a bound the work grows past any file's size.
type budget struct {
	file string
	left int
}

// newBudget is the budget of a read of file: as many nodes as YAML aliases
// and merge keys may add to a parse (core.MaxExpanded).
func newBudget(file string) *budget { return &budget{file: file, left: core.MaxExpanded} }

// clone is a copy of n that shares no node with it, or an error once the
// copies pass the budget.
func (b *budget) clone(n *core.Node) (*core.Node, error) {
	if n == nil {
		return nil, nil
	}
	if b.left--; b.left < 0 {
		return nil, fmt.Errorf("%s: applying the profiles copies more than %d nodes, the limit; narrow the profiles", b.file, core.MaxExpanded)
	}
	c := *n
	c.Items, c.Vals, c.Field = nil, nil, nil
	for _, item := range n.Items {
		ci, err := b.clone(item)
		if err != nil {
			return nil, err
		}
		c.Items = append(c.Items, ci)
	}
	if n.Shape != core.Mapping {
		return &c, nil
	}
	c.Keys = slices.Clone(n.Keys)
	c.Field = make(map[string]*core.Node, len(n.Keys))
	for i, k := range n.Keys {
		cv, err := b.clone(n.Vals[i])
		if err != nil {
			return nil, err
		}
		c.Vals = append(c.Vals, cv)
		c.Field[k] = cv
	}
	return &c, nil
}

// remove takes key out of the mapping n, and reports whether it was there.
func remove(n *core.Node, key string) bool {
	i := slices.Index(n.Keys, key)
	if i < 0 {
		return false
	}
	n.Keys = slices.Delete(n.Keys, i, i+1)
	n.Vals = slices.Delete(n.Vals, i, i+1)
	delete(n.Field, key)
	return true
}

// markAll marks n and every node below it not literal.
func markAll(n *core.Node) {
	if n == nil {
		return
	}
	n.NotLiteral = true
	for _, item := range n.Items {
		markAll(item)
	}
	for _, v := range n.Vals {
		markAll(v)
	}
}

// isMapping reports whether n is a mapping.
func isMapping(n *core.Node) bool { return n != nil && n.Shape == core.Mapping }

// isSequence reports whether n is a sequence.
func isSequence(n *core.Node) bool { return n != nil && n.Shape == core.Sequence }

// isNull reports whether n is YAML's null.
func isNull(n *core.Node) bool { return n != nil && n.Shape == core.Scalar && n.Type == core.TypeNull }

// stringAt is the text of the string scalar at key of n, and whether there
// is one the file writes as it is: a node the file computes, such as one
// under a tag errata does not know, is none.
func stringAt(n *core.Node, key string) (string, bool) {
	v := n.Member(key)
	if v == nil || v.Shape != core.Scalar || v.Type != core.TypeString || v.NotLiteral {
		return "", false
	}
	return v.Text, true
}

// mergePatch merges patch into target as RFC 7386's JSON merge patch does
// and returns the result: a mapping merges key by key, a null removes the
// key, and anything else replaces what it stands for. Nodes of patch are
// copied, so the result shares none with it.
func (b *budget) mergePatch(target, patch *core.Node) (*core.Node, error) {
	if !isMapping(patch) {
		return b.clone(patch)
	}
	if !isMapping(target) {
		target = core.NewMapping(patch.Line)
	}
	for i, k := range patch.Keys {
		v := patch.Vals[i]
		if isNull(v) {
			remove(target, k)
			continue
		}
		merged, err := b.mergePatch(target.Field[k], v)
		if err != nil {
			return nil, err
		}
		target.Set(k, merged)
	}
	return target, nil
}

// absent reports whether n is missing or null.
func absent(n *core.Node) bool { return n == nil || isNull(n) }

// profile is one profile of a YAML tool's configuration, by its name.
type profile struct {
	name string
	node *core.Node
}

// readProfiles is the profiles of the configuration d of the file named
// file, in order, for tool, the name its messages give the tool. A
// profile list the file does not write, a profile with no name and two of
// one name are errors.
func readProfiles(file string, d *core.Node, tool string) ([]profile, error) {
	list := d.Member("profiles")
	if absent(list) {
		return nil, nil
	}
	if !isSequence(list) || list.NotLiteral {
		return nil, fmt.Errorf("%s:%d: profiles is no list the file writes, which the plugin cannot read", file, list.Line)
	}
	var out []profile
	for _, p := range list.Items {
		name, err := profileName(file, p, out, tool)
		if err != nil {
			return nil, err
		}
		out = append(out, profile{name, p})
	}
	return out, nil
}

// profileName is the name of the profile p, which must be a mapping that
// writes one no profile of before has.
func profileName(file string, p *core.Node, before []profile, tool string) (string, error) {
	name, ok := stringAt(p, "name")
	switch {
	case !isMapping(p) || !ok || name == "":
		return "", fmt.Errorf("%s:%d: a profile with no name the file writes, which the plugin cannot apply", file, p.Line)
	case slices.ContainsFunc(before, func(o profile) bool { return o.name == name }):
		return "", fmt.Errorf("%s:%d: two profiles are named %s, and the plugin cannot say which %s applies", file, p.Line, core.Quote(name), tool)
	}
	return name, nil
}
