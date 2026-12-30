package devloop

import (
	"fmt"
	"slices"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// devspaceVersion is the version of the configurations the plugin reads,
// DevSpace 6's. DevSpace converts an older one before it applies a
// profile, and moves keys as it does.
const devspaceVersion = "v2beta1"

// devspaceSections are the sections a DevSpace profile's replace and merge
// set (latest.ProfileConfigStructure), each in the configuration under
// the same key.
var devspaceSections = []string{"vars", "pullSecrets", "images", "deployments", "dev", "commands", "dependencies", "hooks"}

// maxProfileDepth is how deep a chain of parents DevSpace follows before
// it refuses the configuration as a cycle (versions.getProfiles).
const maxProfileDepth = 50

// devspaceConfig is the configuration of the devspace.yaml f as DevSpace
// holds it with profiles applied, in one document. DevSpace applies the
// profiles that activate themselves whatever the environment and then
// those named, each after its parents, and each as its replace, then its
// merge. A profile that may activate itself from the environment leaves
// what it would change not literal. With raw set, the document is returned
// as written, to list its profiles. A file of other than one document, a
// version other than devspaceVersion, imports, a profile that patches or
// takes a parent from another file, and a profile DevSpace cannot find
// are errors.
func devspaceConfig(f wire.File, named []string, raw bool) ([]*core.Node, error) {
	d, err := devspaceDoc(f)
	if err != nil {
		return nil, err
	}
	all, err := devspaceProfiles(f.Path, d)
	if err != nil || raw {
		if err == nil {
			// Listing the profiles applies none, so the file is held to
			// the keys as written.
			err = checkKeys(f.Path, "DevSpace", devspaceVersion, devspaceSchema, "Config", d, "")
		}
		return []*core.Node{d}, err
	}
	b := newBudget(f.Path)
	eff, err := b.clone(d)
	if err != nil {
		return nil, err
	}
	remove(eff, "profiles")
	chain, maybe, err := profileChain(f.Path, all, named)
	if err != nil {
		return nil, err
	}
	if err := b.applyChain(eff, chain, maybe); err != nil {
		return nil, err
	}
	// DevSpace reads the configuration its profiles leave into its types,
	// so a key a profile's merge adds must be one of them too.
	if err := checkKeys(f.Path, "DevSpace", devspaceVersion, devspaceSchema, "Config", eff, ""); err != nil {
		return nil, err
	}
	markNulls(eff)
	return []*core.Node{eff}, nil
}

// applyChain applies the profiles of chain to eff from its end, as
// DevSpace does, and then each of maybe as one that may apply. The image
// names must hold after each.
func (b *budget) applyChain(eff *core.Node, chain, maybe []*core.Node) error {
	for i := len(chain) - 1; i >= 0; i-- {
		if err := b.applyDevspace(eff, chain[i]); err != nil {
			return err
		}
	}
	if err := imageNames(b.file, eff); err != nil {
		return err
	}
	for _, p := range maybe {
		if err := b.mayApplyDevspace(eff, p); err != nil {
			return err
		}
	}
	return imageNames(b.file, eff)
}

// imageNames refuses an effective configuration with an image whose image
// name is missing, null or empty, which DevSpace refuses as no image
// reference.
func imageNames(file string, eff *core.Node) error {
	images := eff.Member("images")
	if !isMapping(images) {
		return nil
	}
	for i, name := range images.Keys {
		img := images.Vals[i]
		if !isMapping(img) {
			continue
		}
		n := img.Member("image")
		if n == nil || isNull(n) || n.Shape == core.Scalar && n.Text == "" && !n.NotLiteral {
			return fmt.Errorf("%s:%d: the image %s names no image, which DevSpace refuses", file, img.Line, core.Quote(name))
		}
	}
	return nil
}

// devspaceDoc is the one document of the devspace.yaml f, a mapping at
// devspaceVersion with no imports and no profile with a key DevSpace's
// schema lacks, or an error. DevSpace reads its profiles as the file
// writes them, and the rest once the profiles are applied, so a key a
// profile's replace takes away is not checked.
func devspaceDoc(f wire.File) (*core.Node, error) {
	docs, _, err := yaml.ParseNoted(f.Data, 0, nil)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	case len(docs) != 1:
		return nil, fmt.Errorf("%s: holds %d documents; DevSpace reads one configuration", f.Path, len(docs))
	case !isMapping(docs[0]):
		return nil, fmt.Errorf("%s:%d: the configuration is no mapping, which DevSpace refuses", f.Path, docs[0].Line)
	}
	d := docs[0]
	if v, ok := stringAt(d, "version"); !ok || v != devspaceVersion {
		return nil, fmt.Errorf("%s:%d: version is %s; the plugin reads DevSpace 6's %s, as DevSpace converts an older file before it reads it", f.Path, d.Line, core.Quote(v), devspaceVersion)
	}
	if imp := d.Member("imports"); imp != nil && !isNull(imp) {
		return nil, fmt.Errorf("%s:%d: the configuration imports others, which the plugin does not follow, so what DevSpace holds is unknown", f.Path, imp.Line)
	}
	return d, checkKeys(f.Path, "DevSpace", devspaceVersion, devspaceSchema, "ProfileConfig", d.Member("profiles"), "profiles")
}

// devspaceProfiles is the profiles of the configuration d, in order.
func devspaceProfiles(file string, d *core.Node) ([]profile, error) {
	return readProfiles(file, d, "DevSpace")
}

// profileChain is the profiles DevSpace applies, last first, as
// versions.ParseProfile lists them: those that activate themselves always,
// once for each condition that holds, then those named, each kept at its
// last place, and each followed by its parents. Beside it are the
// profiles that may activate themselves from the environment, each with
// its parents.
func profileChain(file string, all []profile, named []string) ([]*core.Node, []*core.Node, error) {
	names, maybeNames := activeNames(all)
	names = lastOnly(append(names, named...))
	var chain, maybe []*core.Node
	for i := len(names) - 1; i >= 0; i-- {
		if err := parents(file, all, names[i], &chain, 1); err != nil {
			return nil, nil, err
		}
	}
	for _, n := range maybeNames {
		if inChain(all, chain, n) {
			continue // applied already, named or as a parent
		}
		if err := parents(file, all, n, &maybe, 1); err != nil {
			return nil, nil, err
		}
	}
	// A profile the chain applies already, named or as a parent, applies
	// whatever the environment, so it is not one that may apply.
	maybe = slices.DeleteFunc(maybe, func(n *core.Node) bool { return slices.Contains(chain, n) })
	return chain, maybe, nil
}

// activeNames is the names of the profiles of all that activate whatever
// the environment, each once for each condition that always holds, and
// of those that may activate.
func activeNames(all []profile) ([]string, []string) {
	var names, maybeNames []string
	for _, p := range all {
		always, maybe := devspaceActivation(p.node)
		for range always {
			names = append(names, p.name)
		}
		if maybe {
			maybeNames = append(maybeNames, p.name)
		}
	}
	return names, maybeNames
}

// inChain reports whether the profile of all named name is in chain.
func inChain(all []profile, chain []*core.Node, name string) bool {
	return slices.ContainsFunc(all, func(p profile) bool { return p.name == name && slices.Contains(chain, p.node) })
}

// lastOnly is names with each name kept at its last place only, as
// filterProfileParents keeps it.
func lastOnly(names []string) []string {
	var out []string
	for i, n := range names {
		if !slices.Contains(names[i+1:], n) {
			out = append(out, n)
		}
	}
	return out
}

// devspaceActivation is how many conditions of the profile p's activation
// hold whatever the environment, one that sets no env and no vars, and
// whether one may hold by the environment or a variable.
func devspaceActivation(p *core.Node) (int, bool) {
	list := p.Member("activation")
	if list == nil || isNull(list) {
		return 0, false
	}
	if !isSequence(list) || list.NotLiteral {
		return 0, true
	}
	always, maybe := 0, false
	for _, c := range list.Items {
		if emptyCondition(c) {
			always++
		} else {
			maybe = true
		}
	}
	return always, maybe
}

// emptyCondition reports whether the activation condition c sets no env
// and no vars, as the file writes it: a null, or a mapping of nothing but
// env and vars, each null or an empty mapping.
func emptyCondition(c *core.Node) bool {
	if !isMapping(c) || c.NotLiteral {
		return isNull(c)
	}
	for i, k := range c.Keys {
		if !emptyEntry(k, c.Vals[i]) {
			return false
		}
	}
	return true
}

// emptyEntry reports whether the key k of an activation condition, with
// the value v, sets nothing: it is env or vars, null or an empty mapping
// the file writes.
func emptyEntry(k string, v *core.Node) bool {
	if k != "env" && k != "vars" {
		return false
	}
	return isNull(v) || isMapping(v) && len(v.Keys) == 0 && !v.NotLiteral
}

// parents appends the profile name and its parents to chain, as
// versions.getProfiles does: the profile, then its parent, or each of its
// parents from the last, each with its own. A profile no profile names, a
// profile with both parent and parents, a parent from another file and a
// chain deeper than maxProfileDepth are errors.
func parents(file string, all []profile, name string, chain *[]*core.Node, depth int) error {
	if depth > maxProfileDepth {
		return fmt.Errorf("%s: the parents of the profile %s run deeper than %d, which DevSpace refuses as a cycle", file, core.Quote(name), maxProfileDepth)
	}
	i := slices.IndexFunc(all, func(p profile) bool { return p.name == name })
	if i < 0 {
		return fmt.Errorf("%s: no profile is named %s, which DevSpace refuses", file, core.Quote(name))
	}
	*chain = append(*chain, all[i].node)
	return parentsOf(file, all, all[i], chain, depth)
}

// parentsOf appends the parents of the profile p to chain, as parents
// does: its parent, or each of its parents.
func parentsOf(file string, all []profile, p profile, chain *[]*core.Node, depth int) error {
	one, many := p.node.Member("parent"), p.node.Member("parents")
	hasOne, hasMany := !absent(one), isSequence(many) && len(many.Items) > 0
	switch {
	case hasOne && hasMany:
		return fmt.Errorf("%s:%d: the profile %s sets both parent and parents, which DevSpace refuses", file, p.node.Line, core.Quote(p.name))
	case hasOne:
		parent, ok := stringAt(p.node, "parent")
		if !ok {
			return fmt.Errorf("%s:%d: the parent of the profile %s is no name the file writes", file, one.Line, core.Quote(p.name))
		}
		return parents(file, all, parent, chain, depth+1)
	case !absent(many) && !isSequence(many):
		return fmt.Errorf("%s:%d: the parents of the profile %s are no list, which DevSpace refuses", file, many.Line, core.Quote(p.name))
	}
	return eachParent(file, all, many, chain, depth)
}

// eachParent appends each parent of the list many, from the last, as
// parents does.
func eachParent(file string, all []profile, many *core.Node, chain *[]*core.Node, depth int) error {
	if many == nil {
		return nil
	}
	for i := len(many.Items) - 1; i >= 0; i-- {
		name, err := parentName(file, many.Items[i])
		if err != nil {
			return err
		}
		if name == "" {
			continue // DevSpace passes over a parent with no profile
		}
		if err := parents(file, all, name, chain, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// parentName is the profile the entry item of a parents list names, or
// "" for one that names none, which DevSpace passes over. A parent from
// another file, and a profile the file does not write, are errors.
func parentName(file string, item *core.Node) (string, error) {
	if !absent(item.Member("source")) {
		return "", fmt.Errorf("%s:%d: a parent profile from another configuration, which the plugin does not follow", file, item.Line)
	}
	name, ok := stringAt(item, "profile")
	switch {
	case ok:
		return name, nil
	case isMapping(item) && absent(item.Member("profile")):
		return "", nil
	}
	return "", fmt.Errorf("%s:%d: a parent's profile is no name the file writes", file, item.Line)
}

// applyDevspace applies the profile p to eff as DevSpace does: each
// section its replace sets takes the replace's value, then each its merge
// sets is merged as a JSON merge patch. A profile that patches is an
// error, since the plugin does not follow DevSpace's patch paths, and so
// is a replace or a merge of a key that is no section.
func (b *budget) applyDevspace(eff, p *core.Node) error {
	if patches := p.Member("patches"); setsPatches(patches) {
		return fmt.Errorf("%s:%d: the profile patches the configuration, which the plugin does not follow, so what DevSpace holds is unknown", b.file, patches.Line)
	}
	for _, part := range []string{"replace", "merge"} {
		if err := b.applyPart(eff, p, part); err != nil {
			return err
		}
	}
	return nil
}

// setsPatches reports whether a profile's patches, patches, change
// anything: a list that is not empty, or anything but a list or a null.
func setsPatches(patches *core.Node) bool {
	return !absent(patches) && (!isSequence(patches) || len(patches.Items) > 0)
}

// applyPart applies the part, replace or merge, of the profile p to eff.
func (b *budget) applyPart(eff, p *core.Node, part string) error {
	sections, err := b.sections(p, part)
	if err != nil {
		return err
	}
	for i, k := range sections.Keys {
		if err := b.applySection(eff, part, k, sections.Vals[i]); err != nil {
			return err
		}
	}
	return nil
}

// sections is the part, replace or merge, of the profile p: a mapping
// whose keys are each one of devspaceSections, an empty one when p sets
// none, or an error.
func (b *budget) sections(p *core.Node, part string) (*core.Node, error) {
	n := p.Member(part)
	if n == nil || isNull(n) {
		return core.NewMapping(p.Line), nil
	}
	if !isMapping(n) || n.NotLiteral {
		return nil, fmt.Errorf("%s:%d: the profile's %s is no mapping the file writes, which the plugin cannot apply", b.file, n.Line, part)
	}
	for _, k := range n.Keys {
		if !slices.Contains(devspaceSections, k) {
			return nil, fmt.Errorf("%s:%d: the profile's %s sets %s, which DevSpace does not take; it takes %s", b.file, n.Line, part, core.Quote(k), joined(devspaceSections))
		}
	}
	return n, nil
}

// applySection sets the section k of eff to v for a replace, or merges v
// into it for a merge. A null leaves it as it is.
func (b *budget) applySection(eff *core.Node, part, k string, v *core.Node) error {
	if isNull(v) {
		return nil
	}
	if part == "replace" {
		c, err := b.clone(v)
		if err == nil {
			eff.Set(k, c)
		}
		return err
	}
	merged, err := b.mergePatch(eff.Field[k], v)
	if err == nil {
		eff.Set(k, merged)
	}
	return err
}

// mayApplyDevspace marks what the profile p, which may activate itself,
// changes in eff not literal, as mayApply does for Skaffold: each section
// it replaces or merges takes p's beside what eff holds, and a profile
// that patches marks the whole of eff.
func (b *budget) mayApplyDevspace(eff, p *core.Node) error {
	if patches := p.Member("patches"); patches != nil && !isNull(patches) {
		markAll(eff)
		return nil
	}
	for _, part := range []string{"replace", "merge"} {
		sections, err := b.sections(p, part)
		if err != nil {
			return err
		}
		for i, k := range sections.Keys {
			merged, err := b.union(eff.Field[k], sections.Vals[i])
			if err != nil {
				return err
			}
			markAll(merged)
			if merged != nil {
				eff.Set(k, merged)
			}
		}
	}
	return nil
}
