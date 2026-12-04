package msbuild

import (
	"fmt"
	"strings"
)

// item is one item of a package's item type after the items pass: the
// package it names as written, the element that added it, its Version and
// VersionOverride metadata, nil where it has none, and why it may not be
// there as read, such as a condition errata cannot decide.
type item struct {
	name, file        string
	line              int
	version, override *pval
	why               string
}

// itemLists are the package items of a project, by type, and an item of
// any type whose Include errata cannot expand, which may name any package.
type itemLists struct {
	byType map[string][]*item
	wild   string
}

// itemsPass reads the project's ItemGroups in order with the properties'
// final values, as MSBuild's third pass does: each Include adds items, an
// Update changes the metadata of those added before it, and a Remove
// drops them.
func (p *project) itemsPass() *itemLists {
	l := &itemLists{byType: map[string][]*item{}}
	for _, g := range p.items {
		maybe, ok := p.when(g.file, g.n, g.maybe)
		if !ok {
			continue
		}
		for _, k := range g.n.kids {
			if kind, ok := packageItem(k.name); ok {
				p.itemOp(l, g.file, kind, k, maybe)
			}
		}
	}
	return l
}

// itemOp applies the item element k, in file, to the list of its type,
// kind.
func (p *project) itemOp(l *itemLists, file, kind string, k *node, maybe string) {
	maybe, ok := p.when(file, k, maybe)
	if !ok {
		return
	}
	for _, op := range []string{"Include", "Update", "Remove"} {
		a, ok := k.get(op)
		if !ok {
			continue
		}
		names, why := p.itemNames(file, a)
		if why != "" {
			why = fmt.Sprintf("the %s %s at %s:%d, which errata cannot expand: %s", k.name, op, file, a.line, why)
		}
		switch op {
		case "Include":
			p.include(l, file, kind, k, names, first(why, exclude(file, k)), maybe)
		case "Update":
			p.update(l, file, kind, k, names, why, maybe)
		default:
			l.remove(kind, names, why, maybe)
		}
		return
	}
}

// exclude is why an item with an Exclude is not literal: errata does not
// apply one.
func exclude(file string, k *node) string {
	if a, ok := k.get("Exclude"); ok {
		return fmt.Sprintf("the Exclude at %s:%d, which errata does not apply", file, a.line)
	}
	return ""
}

// itemNames are the names an Include, Update or Remove lists, or why errata
// cannot tell which.
func (p *project) itemNames(file string, a attr) ([]string, string) {
	if !a.plain {
		return nil, "it holds a tab or a line end"
	}
	text, why := p.expand(a.value, file)
	switch {
	case why != "":
		return nil, why
	case strings.ContainsAny(text, "*?"):
		return nil, "a wildcard"
	}
	return appendList(nil, text), ""
}

// include adds an item of type kind for each of names, with k's metadata.
// why, when an Include cannot be expanded or excludes, marks the type's
// list wild, or the items not literal.
func (p *project) include(l *itemLists, file, kind string, k *node, names []string, why, maybe string) {
	if names == nil && why != "" {
		l.wild = first(l.wild, why)
		return
	}
	for _, n := range names {
		it := &item{name: n, file: file, line: k.line, why: first(maybe, why)}
		p.metadata(it, file, k, it.why)
		l.byType[kind] = append(l.byType[kind], it)
	}
}

// update sets k's metadata on each item of type kind added before it that
// names one of names. An Update errata cannot expand may change any item,
// and one that names an item in another case alone may or may not, as
// MSBuild matches names by the file system's rules.
func (p *project) update(l *itemLists, file, kind string, k *node, names []string, why, maybe string) {
	for _, it := range l.byType[kind] {
		switch match(it.name, names) {
		case exact:
			if why == "" {
				p.metadata(it, file, k, maybe)
			}
		case folded:
			taint(it, fmt.Sprintf("the Update at %s:%d names %s in another case, which MSBuild matches on some file systems alone", file, k.line, it.name))
		}
		if why != "" {
			taint(it, why)
		}
	}
}

// remove drops the items of type kind that names lists. A Remove errata
// cannot expand, or that applies only maybe, makes them not literal.
func (l *itemLists) remove(kind string, names []string, why, maybe string) {
	kept := l.byType[kind][:0]
	for _, it := range l.byType[kind] {
		m := match(it.name, names)
		switch {
		case why != "":
			taint(it, why)
		case m == exact && maybe == "":
			continue
		case m != none:
			taint(it, first(maybe, "a Remove names "+it.name+" in another case, which MSBuild matches on some file systems alone"))
		}
		kept = append(kept, it)
	}
	l.byType[kind] = kept
}

// taint marks it not literal, for why.
func taint(it *item, why string) {
	it.why = first(it.why, why)
}

// How a name matches a list.
const (
	none = iota
	exact
	folded
)

// match is how name matches names: exactly, in another ASCII case alone,
// or not at all.
func match(name string, names []string) int {
	m := none
	for _, n := range names {
		if n == name {
			return exact
		}
		if asciiFold(n, name) {
			m = folded
		}
	}
	return m
}

// metadata sets it's Version and VersionOverride from k's attributes and
// then its child elements, each of which may have a condition.
func (p *project) metadata(it *item, file string, k *node, maybe string) {
	for _, a := range k.attrs {
		p.setMeta(it, a.name, a.value, file, a.line, maybe, a.plain)
	}
	for _, c := range k.kids {
		if m, ok := p.when(file, c, maybe); ok {
			p.setMeta(it, c.name, c.text, file, c.line, m, c.plain)
		}
	}
}

// setMeta sets the metadata name of it to text, set at file:line.
func (p *project) setMeta(it *item, name, text, file string, line int, maybe string, plain bool) {
	var slot **pval
	switch {
	case asciiFold(name, "Version"):
		slot = &it.version
	case asciiFold(name, "VersionOverride"):
		slot = &it.override
	default:
		return
	}
	v, why := text, "it holds a tab, a line end, an element or a comment, which MSBuild reads in its own way"
	if plain {
		v, why = p.expand(text, file)
	}
	*slot = &pval{name: it.name, text: v, file: file, line: line, why: first(maybe, why)}
}

// versions are the version of pkg the project's PackageReferences ask for,
// one for each reference: its Version, or, where the project manages
// versions centrally, its VersionOverride or the Version of the
// PackageVersion that names it. A version errata cannot vouch for is not
// literal, with why.
func (p *project) versions(pkg string) ([]*pval, error) {
	l := p.itemsPass()
	refs := named(l.byType["PackageReference"], pkg)
	central := p.central()
	if central.v != isFalse {
		refs = append(refs, p.globals(named(l.byType["GlobalPackageReference"], pkg))...)
	}
	if len(refs) == 0 {
		return nil, p.unreferenced(l, pkg)
	}
	out := make([]*pval, 0, len(refs))
	for _, r := range refs {
		v := p.versionOf(r, central, l)
		cause := first(first(l.wild, p.opaque), first(p.untracked, floating(v.text)))
		out = append(out, &pval{name: r.name, text: v.text, file: v.file, line: v.line, why: first(first(r.why, v.why), cause)})
	}
	disagree(out)
	return out, nil
}

// unreferenced is why errata cannot tell that no reference names pkg, or
// nil when it can. A global property a response file sets overrides the
// files' values, so it may turn a condition, a Remove or central
// management, and bring a reference the files leave out.
func (p *project) unreferenced(l *itemLists, pkg string) error {
	if cause := first(l.wild, p.opaque); cause != "" {
		return fmt.Errorf("%s: %s may reference %s", p.path, cause, pkg)
	}
	if p.global != "" {
		return fmt.Errorf("%s: %s, and one may make the project reference %s", p.path, p.global, pkg)
	}
	return nil
}

// named are the items of items that name pkg, as NuGet compares package
// ids: in any case.
func named(items []*item, pkg string) []*item {
	var out []*item
	for _, it := range items {
		if asciiFold(it.name, pkg) {
			out = append(out, it)
		}
	}
	return out
}

// floating is why a version is not literal when it floats, as 1.* or
// 1.0.0-* does: NuGet restores whichever matching version a feed holds
// then. A range such as [1.0,2.0) is returned as written.
func floating(version string) string {
	if strings.Contains(version, "*") {
		return "the floating version " + version + ", which NuGet resolves to whichever matching version a feed holds when it restores"
	}
	return ""
}

// globals are the GlobalPackageReferences gs as NuGet.targets:136 adds
// them, unless RestoreEnableGlobalPackageReference is false; where errata
// cannot decide that, they are not literal.
func (p *project) globals(gs []*item) []*item {
	off := p.is("RestoreEnableGlobalPackageReference", "false")
	switch off.v {
	case isTrue:
		return nil
	case undecided:
		for _, g := range gs {
			taint(g, off.why)
		}
	case isFalse:
	}
	return gs
}

// central is whether the project manages its package versions centrally,
// as NuGet.targets:65 decides it: ManagePackageVersionsCentrally and
// CentralPackageVersionsFileImported are both true. NuGet.props sets the
// second where it imports a Directory.Packages.props, and the files may set
// either. The kind takes it that an SDK leaves both unset, as
// Microsoft.NET.Sdk does.
func (p *project) central() tri {
	return and3(p.is("ManagePackageVersionsCentrally", "true"), p.is(fileImported, "true"))
}

// is decides whether the final value of the property name equals want, as
// MSBuild's == compares them, an unset property as "". It is undecided when
// the value is not literal, or when the property is unset after an import
// errata cannot read, which may set it.
func (p *project) is(name, want string) tri {
	v, ok := p.props[lower(name)]
	switch {
	case !ok && p.opaque != "":
		return tri{v: undecided, why: p.opaque + ", may set $(" + name + ")"}
	case !ok:
		return equal("", want)
	case v.why != "":
		return tri{v: undecided, why: v.why}
	}
	return equal(v.text, want)
}

// versionOf is the version the reference r asks for.
func (p *project) versionOf(r *item, central tri, l *itemLists) *pval {
	at := r.version
	if at == nil {
		at = &pval{file: r.file, line: r.line, why: "the PackageReference of " + r.name + " gives no version"}
	}
	switch {
	case central.v == undecided:
		return &pval{text: at.text, file: at.file, line: at.line, why: central.why}
	case central.v == isFalse:
		return at
	case r.version != nil && !p.isGlobal(r, l):
		return &pval{text: r.version.text, file: r.version.file, line: r.version.line, why: "NU1008: a project that manages versions centrally gives no PackageReference a Version"}
	case r.override != nil:
		return p.override(r)
	case p.isGlobal(r, l):
		return at
	}
	return central1(named(l.byType["PackageVersion"], r.name), r)
}

// isGlobal reports whether r is a GlobalPackageReference, whose Version
// NuGet takes as its PackageVersion.
func (p *project) isGlobal(r *item, l *itemLists) bool {
	for _, g := range l.byType["GlobalPackageReference"] {
		if g == r {
			return true
		}
	}
	return false
}

// override is r's VersionOverride, unless the files turn overrides off.
func (p *project) override(r *item) *pval {
	o := r.override
	off := p.is("CentralPackageVersionOverrideEnabled", "false")
	switch off.v {
	case undecided:
		return &pval{text: o.text, file: o.file, line: o.line, why: first(o.why, off.why)}
	case isTrue:
		return &pval{text: o.text, file: o.file, line: o.line, why: "NU1013: CentralPackageVersionOverrideEnabled is false, so NuGet refuses a VersionOverride"}
	case isFalse:
	}
	return o
}

// central1 is the one PackageVersion of r's package, from versions: NuGet
// refuses a reference none gives a version (NU1010), and keeps one of
// several (NU1506), so several that differ are not literal.
func central1(versions []*item, r *item) *pval {
	if len(versions) == 0 {
		return &pval{file: r.file, line: r.line, why: "NU1010: no PackageVersion gives " + r.name + " a version"}
	}
	out := make([]*pval, 0, len(versions))
	for _, it := range versions {
		v := it.version
		if v == nil {
			v = &pval{file: it.file, line: it.line, why: "the PackageVersion of " + r.name + " gives no Version"}
		}
		out = append(out, &pval{text: v.text, file: v.file, line: v.line, why: first(it.why, v.why)})
	}
	disagree(out)
	return out[0]
}

// disagree marks every one of vs not literal when they are not all the same
// text, since NuGet then keeps one of them (NU1504, NU1506).
func disagree(vs []*pval) {
	for _, v := range vs[1:] {
		if v.text != vs[0].text {
			for _, w := range vs {
				w.why = first(w.why, "the package is named more than once with different versions, and NuGet keeps one of them")
			}
			return
		}
	}
}
