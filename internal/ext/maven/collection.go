package maven

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// item is one dependency or plugin of an effective model: its declarations
// by the POMs of the chain, nearest first, the model its text is expanded
// in, and the profile that declares it, or "" for the POMs' own.
type item struct {
	decls     []entry
	m         *model
	plugin    bool
	managed   bool // an entry of dependencyManagement or pluginManagement
	condition string
	touched   bool // another declaration, a profile's or one beside it, may take its place
}

// pick is the list of the four that s reads.
func pick[T any](s selector, deps, mgmt, plugins, pmgmt T) T {
	switch {
	case s.part == partDep && !s.managed:
		return deps
	case s.part == partDep:
		return mgmt
	case !s.managed:
		return plugins
	}
	return pmgmt
}

// keyOf is the key of e as written, by which Maven merges a parent's
// entries and a profile's into a POM's.
func (s selector) keyOf(e entry) string {
	if s.part == partPlugin {
		return pluginKey(e)
	}
	return depKey(e)
}

// collectionValues is the field s names of each entry of m's effective
// list that its brackets keep.
func (s selector) collectionValues(m *model) ([]wire.Value, error) {
	items, err := s.effective(m)
	if err != nil {
		return nil, err
	}
	var vs []wire.Value
	for _, it := range items {
		keep, err := it.keeps(s.preds)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		v, ok, err := it.value(s.name)
		if err != nil {
			return nil, err
		}
		if ok {
			vs = append(vs, v)
		}
	}
	return vs, nil
}

// effective is m's effective list: each POM's entries, the nearest
// declaration of a key first, as Maven's inheritance merges them; under
// dependencyManagement, the entries of the BOMs it imports whose keys it
// has not; and each entry a profile of the chain declares with a key none
// of the others has.
func (s selector) effective(m *model) ([]*item, error) {
	chain, err := m.all()
	if err != nil {
		return nil, err
	}
	var items []*item
	at := map[string]*item{}
	var imports []entry
	for level, p := range chain {
		for _, e := range pick(s, p.deps, p.mgmt, p.plugins, p.pmgmt) {
			if err := checkInherited(s.part == partPlugin, level, e); err != nil {
				return nil, err
			}
			if imp, err := s.isImport(m, e); err != nil {
				return nil, err
			} else if imp {
				imports = appendImport(imports, e)
				continue
			}
			s.add(&items, at, m, e)
		}
	}
	if items, err = m.imported(items, imports); err != nil {
		return nil, err
	}
	if err := s.shared(items); err != nil {
		return nil, err
	}
	return s.withProfiles(m, chain, items)
}

// shared marks each item of a list of dependencies or build plugins that
// another item may name the artifact of: Maven merges entries only by the
// key as written, and keeps both of two that name one artifact. Of two
// dependencies, such as one with <classifier/> and one without, Maven
// 3.9.11 builds with the higher version; of two plugins, such as ${cp} and
// maven-compiler-plugin, with the later declaration, a child's over its
// parent's (probes j8a to j8c of the review). Either way neither one's is
// literal. Under dependencyManagement and pluginManagement it marks none:
// managedPlugin answers for a managed plugin version.
func (s selector) shared(items []*item) error {
	if s.managed {
		return nil
	}
	arts := make([]artifact, len(items))
	c := newArtifacts()
	for i, it := range items {
		a, err := s.artifactOf(it)
		if err != nil {
			return err
		}
		arts[i] = a
		c.add(a)
	}
	for i, it := range items {
		if c.shared(arts[i]) {
			it.touched = true
		}
	}
	return nil
}

// artifactOf is it's artifact, expanded in its model, its key as matchKey
// cuts it. A plugin's groupId:artifactId is never the deepest key errata
// knows of it, since its full key holds no more, so a plugin's default
// groupId is not needed here.
func (s selector) artifactOf(it *item) (artifact, error) {
	e := it.decls[0]
	g, err := it.m.expand(e.fields["groupId"])
	if err != nil {
		return artifact{}, err
	}
	a, err := it.m.expand(e.fields["artifactId"])
	if err != nil {
		return artifact{}, err
	}
	k, err := s.matchKey(it.m, e)
	return newArtifact(a.s, g.s+":"+a.s, k, a.known, g.known, err == nil), nil
}

// artifact is a dependency's artifact as shared groups declarations:
// keys[0] is its artifactId, keys[1] its groupId:artifactId and keys[2]
// the key that adds the type and the classifier, and known is how many of
// them errata knows. Two declarations may name one artifact when their
// keys agree at the deepest level both know: a groupId errata does not
// know might be any, but not under another artifactId.
type artifact struct {
	keys  [3]string
	known int
}

// newArtifact is the artifact of the keys a, ga and full, each with
// whether errata knows it.
func newArtifact(a, ga, full string, aOK, gOK, fullOK bool) artifact {
	x := artifact{keys: [3]string{a, ga, full}}
	switch {
	case !aOK:
	case !gOK:
		x.known = 1
	case !fullOK:
		x.known = 2
	default:
		x.known = 3
	}
	return x
}

// key is x's key at level l, which a level of 0 leaves empty.
func (x artifact) key(l int) string {
	if l == 0 {
		return ""
	}
	return x.keys[l-1]
}

// artifacts counts the declarations of one list by their artifacts, so a
// declaration's group is found without comparing it with every other:
// atLeast[l] counts those errata knows to level l by their key there, and
// exactly[l] those it knows to level l and no further.
type artifacts struct {
	atLeast, exactly [4]map[string]int
}

// newArtifacts is an empty count.
func newArtifacts() *artifacts {
	c := &artifacts{}
	for l := range c.atLeast {
		c.atLeast[l], c.exactly[l] = map[string]int{}, map[string]int{}
	}
	return c
}

// add counts x.
func (c *artifacts) add(x artifact) {
	for l := 0; l <= x.known; l++ {
		c.atLeast[l][x.key(l)]++
	}
	c.exactly[x.known][x.key(x.known)]++
}

// shared says whether x, one of the declarations counted, may name the
// artifact of another of them: one known as deep as x with x's key there,
// or one known less deep with x's key at its own depth.
func (c *artifacts) shared(x artifact) bool {
	if c.atLeast[x.known][x.key(x.known)] > 1 {
		return true
	}
	for l := range x.known {
		if c.exactly[l][x.key(l)] > 0 {
			return true
		}
	}
	return false
}

// appendImport adds e to imports unless one of its key is there.
func appendImport(imports []entry, e entry) []entry {
	if slices.ContainsFunc(imports, func(o entry) bool { return depKey(o) == depKey(e) }) {
		return imports
	}
	return append(imports, e)
}

// add puts e in items, after the declarations of its key nearer the POM.
func (s selector) add(items *[]*item, at map[string]*item, m *model, e entry) {
	k := s.keyOf(e)
	if it, ok := at[k]; ok {
		it.decls = append(it.decls, e)
		return
	}
	it := &item{decls: []entry{e}, m: m, plugin: s.part == partPlugin, managed: s.managed}
	at[k] = it
	*items = append(*items, it)
}

// checkInherited refuses a parent's plugin that sets inherited, on itself
// or an execution: whether Maven hands it on then turns on its executions
// too, which errata does not follow.
func checkInherited(plugin bool, level int, e entry) error {
	if !plugin || level == 0 || !e.inherited {
		return nil
	}
	return fmt.Errorf("%s: line %d: the plugin %s sets inherited, and errata does not work out which of a parent's plugins Maven hands on then", e.file, e.line, pluginKey(e))
}

// withProfiles marks each item a profile of the chain declares too, and
// adds each entry a profile declares with a key no item has, as written.
// A profile that imports a BOM may add entries errata cannot list, so a
// path under dependencyManagement refuses it. An item matches a profile's
// entry by its key once both are expanded, the entries the BOMs add too.
// Maven merges a profile on the keys as written, so where only the
// expansions agree it keeps both entries. Maven 3.9.11 then builds with
// the higher version of the two dependencies, and a managed version is the
// first entry's, so errata marks the item not literal either way. touch
// sees only the items
// before the profiles' own, base: an entry two profiles add is each
// one's, and the second is listed too.
func (s selector) withProfiles(m *model, chain []*pom, items []*item) ([]*item, error) {
	base := items
	for _, p := range chain {
		for _, pr := range p.profs {
			if s.part == partDep && s.managed && slices.ContainsFunc(pr.mgmt, isImportAsWritten) {
				return nil, fmt.Errorf("%s: line %d: the profile %s imports a BOM, and errata cannot list what it adds without knowing whether the profile is active", p.file, pr.line, strconv.Quote(pr.id))
			}
			for _, e := range pick(s, pr.deps, pr.mgmt, pr.plugins, pr.pmgmt) {
				hit, err := s.touch(m, e, base)
				if err != nil {
					return nil, err
				}
				if !hit {
					items = append(items, &item{decls: []entry{e}, m: m, plugin: s.part == partPlugin, managed: s.managed, condition: profileCondition(p, pr)})
				}
			}
		}
	}
	return items, nil
}

// touch marks each item of items a profile's entry e may change, and says
// whether there is one: an item whose key, expanded in its own model,
// equals e's expanded in m. An item whose key errata cannot expand is
// marked too, since it might be e's; e's own key not expanding is an
// error, since it might be any item's. Items of one model whose keys
// agree as written agree once expanded, so no match by the written key is
// needed.
func (s selector) touch(m *model, e entry, items []*item) (bool, error) {
	k, err := s.matchKey(m, e)
	if err != nil {
		return false, err
	}
	hit := false
	for _, it := range items {
		ik, err := s.matchKey(it.m, it.decls[0])
		if err != nil || ik == k {
			it.touched, hit = true, true
		}
	}
	return hit, nil
}

// matchKey is e's key expanded in m, as touch compares it with a
// profile's and shared groups the items. In a list of dependencies an
// empty classifier is dropped, since <classifier/> and none name one
// artifact: Maven 3.9.11 keeps both and builds with the higher version.
// Under dependencyManagement the two stay apart, as Maven's management
// key keeps them. A plugin's key ends in its artifactId, which Maven
// refuses empty, so no colon is dropped from it.
func (s selector) matchKey(m *model, e entry) (string, error) {
	k, err := m.expandedKey(e, s.part == partPlugin)
	c, ok := e.fields["classifier"]
	if err != nil || s.managed || !ok {
		return k, err
	}
	if r, _ := m.expand(c); r.s == "" {
		k = strings.TrimSuffix(k, ":")
	}
	return k, nil
}

// isImportAsWritten says whether e is a BOM import as written.
func isImportAsWritten(e entry) bool {
	return e.fields["type"].s == "pom" && e.fields["scope"].s == "import"
}

// isImport says whether e, an entry of dependencyManagement as s reads it,
// imports a BOM: its type pom and its scope import, once expanded.
func (s selector) isImport(m *model, e entry) (bool, error) {
	if s.part != partDep || !s.managed {
		return false, nil
	}
	return m.importing(e)
}

// importing says whether e imports a BOM, once its type and scope are
// expanded in m; one errata cannot expand is an error.
func (m *model) importing(e entry) (bool, error) {
	want := map[string]string{"type": "pom", "scope": "import"}
	for _, f := range []string{"type", "scope"} {
		r, err := m.expand(e.fields[f])
		if err != nil || !r.known {
			return false, unsure(e, f, err)
		}
		if r.s != want[f] {
			return false, nil
		}
	}
	return true, nil
}

// unsure is the error of an entry whose field errata cannot expand, or err.
func unsure(e entry, field string, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%s: line %d: the %s of the entry at line %d, %s, is not known before Maven runs, so errata cannot tell which entry it is", e.file, e.fields[field].line, field, e.line, strconv.Quote(e.fields[field].s))
}

// keeps says whether it matches every bracket, comparing the field's
// expanded value; a field errata cannot vouch for is an error, since the
// entry might be the one the path means.
func (it *item) keeps(preds []pred) (bool, error) {
	for _, p := range preds {
		t, src, sure, err := it.text(p.field)
		if err != nil || !t.set {
			return false, err
		}
		r, err := src.expand(t)
		if err != nil {
			return false, err
		}
		if !r.known || !sure {
			return false, unsure(entry{fields: map[string]text{p.field: t}, file: t.file, line: it.decls[0].line}, p.field, nil)
		}
		if r.s != p.value {
			return false, nil
		}
	}
	return true, nil
}

// value is the field name of it, expanded, and whether it has one. A field
// a profile may change, and every field of an entry only a profile
// declares, is as written and not literal. A plugin's version that no POM
// sets is Maven's own choice, not literal, with no text, at the plugin.
func (it *item) value(name string) (wire.Value, bool, error) {
	t, src, sure, err := it.text(name)
	if err != nil {
		return wire.Value{}, false, err
	}
	if !t.set {
		return it.unset(name)
	}
	r, err := src.expand(t)
	if err != nil {
		return wire.Value{}, false, err
	}
	if !sure || it.condition != "" || it.touched {
		r = raw(t)
	}
	return out(r, it.keyText(), it.condition), true, nil
}

// unset is the value of a field no POM sets: none, but for a version,
// which a dependency must have and Maven picks for a plugin.
func (it *item) unset(name string) (wire.Value, bool, error) {
	e := it.decls[0]
	switch {
	case name != "version":
		return wire.Value{}, false, nil
	case it.plugin:
		return out(resolved{file: e.file, line: e.line}, it.keyText(), it.condition), true, nil
	}
	return wire.Value{}, false, fmt.Errorf("%s: line %d: the dependency %s names no version, and no dependencyManagement errata read manages it", e.file, e.line, it.keyText())
}

// keyText is the key a value of it carries: groupId:artifactId as written.
func (it *item) keyText() string {
	e := it.decls[0]
	if it.plugin {
		return pluginKey(e)
	}
	return e.fields["groupId"].s + ":" + e.fields["artifactId"].s
}

// text is the field name of it as written, the model to expand it in, and
// whether no profile can change it: the nearest declaration's, since a
// POM's dependency replaces its parent's whole, or for a plugin the
// nearest that sets it, as Maven merges a plugin field by field; then, for
// a version or a scope, its managed entry's; then the field's default.
func (it *item) text(name string) (text, *model, bool, error) {
	if t, ok := it.declared(name); ok {
		return t, it.m, true, nil
	}
	if t, ok := it.fieldDefault(name); ok {
		return t, it.m, true, nil
	}
	if it.managed || name != "version" && (name != "scope" || it.plugin) {
		return text{}, it.m, true, nil
	}
	return it.m.managedField(it, name)
}

// declared is the field name as the nearest declaration of it writes it:
// a dependency's nearest alone, since it replaces its parent's whole, and
// for a plugin the nearest that sets the field.
func (it *item) declared(name string) (text, bool) {
	for _, d := range it.decls {
		if t, ok := d.fields[name]; ok {
			return t, true
		}
		if !it.plugin {
			break
		}
	}
	return text{}, false
}

// fieldDefault is Maven's default of the field name, at the entry: a
// dependency's type jar and a plugin's groupId org.apache.maven.plugins.
func (it *item) fieldDefault(name string) (text, bool) {
	e := it.decls[0]
	switch {
	case name == "type" && !it.plugin:
		return text{s: "jar", file: e.file, line: e.line, set: true}, true
	case name == "groupId" && it.plugin:
		return text{s: pluginGroup, file: e.file, line: e.line, set: true}, true
	}
	return text{}, false
}
