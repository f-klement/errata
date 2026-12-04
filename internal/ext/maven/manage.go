package maven

import (
	"fmt"
	"slices"
	"strings"
)

// expandedKey is e's key once its fields are expanded in m, as Maven
// matches a managed entry to a dependency or a plugin after interpolation;
// a field errata cannot expand is an error. A classifier left out adds
// nothing to the key, and an empty one adds its colon, as Maven's
// management key tells the two apart.
func (m *model) expandedKey(e entry, plugin bool) (string, error) {
	names := []string{"groupId", "artifactId", "type", "classifier"}
	defaults := map[string]string{"type": "jar"}
	if plugin {
		names, defaults = names[:2], map[string]string{"groupId": pluginGroup}
	}
	var parts []string
	for _, f := range names {
		t, ok := e.fields[f]
		if d, has := defaults[f]; !ok && has {
			parts = append(parts, d)
		}
		if !ok {
			continue
		}
		r, err := m.expand(t)
		if err != nil || !r.known {
			return "", unsure(e, f, err)
		}
		parts = append(parts, r.s)
	}
	return strings.Join(parts, ":"), nil
}

// managedField is the field name, a version or a scope, of the entry that
// manages it in its model: the dependencyManagement or pluginManagement
// entry of its key nearest the POM, then for a dependency the BOMs the
// chain imports, in order. It is not sure when a profile of the chain, or
// of a BOM searched, manages the key or imports a BOM.
func (m *model) managedField(it *item, name string) (text, *model, bool, error) {
	key, err := m.expandedKey(it.decls[0], it.plugin)
	if err != nil {
		return text{}, nil, false, err
	}
	if it.plugin {
		t, split, err := m.managedPlugin(key)
		return t, m, !split && !m.profileManages(key, true), err
	}
	return m.managedDep(key, name, map[string]bool{})
}

// managedPlugin is the version of the pluginManagement entry of key, the
// nearest POM's that sets one, as Maven merges a managed plugin field by
// field, or a text not set when no POM's does: then Maven's own super POM
// or its lifecycle picks it. split says whether two entries of the chain
// are key only once expanded, such as ${cp} and maven-compiler-plugin:
// Maven keeps both and builds with the later one's (probe j8d), so errata
// cannot vouch for the version it gives.
func (m *model) managedPlugin(key string) (text, bool, error) {
	var found managedEntry
	var err error
	herr := m.levels(func(level int, p *pom) bool {
		for _, e := range p.pmgmt {
			if err = found.add(m, level, e, key); err != nil {
				return true
			}
		}
		return false
	})
	if err != nil {
		return text{}, false, err
	}
	return found.version, found.split, herr
}

// managedEntry is what managedPlugin finds of one key in the chain's
// pluginManagement: the nearest version set, the first entry's key as
// written, and whether an entry under another key as written is the key
// too once expanded.
type managedEntry struct {
	version text
	written string
	split   bool
}

// add looks at e, an entry of the pluginManagement of the POM level deep,
// for key: one errata cannot expand is an error, since it may be key, and
// so is a parent's entry of key that sets inherited. A parent's inherited
// entry of another plugin leaves key's version as it is (probe k7).
func (f *managedEntry) add(m *model, level int, e entry, key string) error {
	k, err := m.expandedKey(e, true)
	if err != nil || k != key {
		return err
	}
	if err := checkInherited(true, level, e); err != nil {
		return err
	}
	if f.written == "" {
		f.written = pluginKey(e)
	}
	f.split = f.split || pluginKey(e) != f.written
	if v, ok := e.fields["version"]; ok && !f.version.set {
		f.version = v
	}
	return nil
}

// managedDep is the field name of the dependencyManagement entry of key,
// with the model it is expanded in: the nearest POM's, or the first BOM's
// that the chain imports and manages the key. A key nothing manages comes
// back not set. It is sure when no profile of m's chain, nor of a BOM it
// searched, manages the key or imports a BOM: Maven builds a BOM with its
// profiles active as the build's are, and a profile's entry comes before
// any import. seen is the BOMs this lookup has searched already.
func (m *model) managedDep(key, name string, seen map[string]bool) (text, *model, bool, error) {
	sure := !m.profileManages(key, false)
	var found *entry
	var imports []entry
	var err error
	herr := m.levels(func(_ int, p *pom) bool {
		found, imports, err = m.scanManaged(p, key, imports)
		return found != nil || err != nil
	})
	switch {
	case err != nil:
		return text{}, nil, false, err
	case found != nil:
		return found.fields[name], m, sure, nil
	case herr != nil:
		return text{}, nil, false, herr
	}
	t, src, bomSure, err := m.fromBOMs(key, name, imports, seen)
	return t, src, sure && bomSure, err
}

// scanManaged looks through p's dependencyManagement for key, adding the
// BOM imports it passes to imports.
func (m *model) scanManaged(p *pom, key string, imports []entry) (*entry, []entry, error) {
	for i, e := range p.mgmt {
		imp, err := m.importing(e)
		if err != nil {
			return nil, nil, err
		}
		if imp {
			imports = appendImport(imports, e)
			continue
		}
		k, err := m.expandedKey(e, false)
		if err != nil {
			return nil, nil, err
		}
		if k == key {
			return &p.mgmt[i], imports, nil
		}
	}
	return nil, imports, nil
}

// fromBOMs is the field name of the first of imports' BOMs that manages
// key, as Maven's importer adds only the keys a POM does not manage, and
// whether no profile of a BOM it searched may change it. A BOM in seen was
// searched before in this lookup and gave nothing, as first wins, so it is
// passed over: without that, BOMs that import each other in a diamond are
// searched once per path, and the paths grow as Fibonacci's numbers.
func (m *model) fromBOMs(key, name string, imports []entry, seen map[string]bool) (text, *model, bool, error) {
	sure := true
	for _, e := range imports {
		bm, err := m.bom(e)
		if err != nil {
			return text{}, nil, false, err
		}
		if seen[bm.chain[0].file] {
			continue
		}
		seen[bm.chain[0].file] = true
		m.pr.imports = append(m.pr.imports, m.chain[0].file)
		t, src, bomSure, err := bm.managedDep(key, name, seen)
		m.pr.imports = m.pr.imports[:len(m.pr.imports)-1]
		sure = sure && bomSure
		if err != nil || src != nil {
			return t, src, sure, err
		}
	}
	return text{}, nil, sure, nil
}

// imported is items with the entries of each BOM of imports that manage a
// key none of items, nor an earlier BOM, has, in order. have holds each
// key claimed, true for a plain entry and false for one only a BOM's
// profile declares.
func (m *model) imported(items []*item, imports []entry) ([]*item, error) {
	if len(imports) == 0 {
		return items, nil
	}
	have := map[string]bool{}
	for _, it := range items {
		k, err := m.expandedKey(it.decls[0], false)
		if err != nil {
			return nil, err
		}
		have[k] = true
	}
	for _, e := range imports {
		var err error
		if items, err = m.importOne(items, have, e); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// importOne adds to items the managed entries of e's BOM whose keys have
// holds no plain entry of, and adds those keys to have. An entry only a
// BOM's profile declares claims no key, since Maven imports the next BOM's
// when the profile is not active; a later entry of its key is added, not
// literal, since it is Maven's only when the profile is not active. Each
// is a copy, so a profile of the importer that marks it leaves the BOM's
// own list as it was.
func (m *model) importOne(items []*item, have map[string]bool, e entry) ([]*item, error) {
	bm, err := m.bom(e)
	if err != nil {
		return nil, err
	}
	m.pr.imports = append(m.pr.imports, m.chain[0].file)
	defer func() { m.pr.imports = m.pr.imports[:len(m.pr.imports)-1] }()
	theirs, err := bm.managedItems()
	if err != nil {
		return nil, err
	}
	for _, it := range theirs {
		k, err := it.m.expandedKey(it.decls[0], false)
		if err != nil {
			return nil, err
		}
		plain, claimed := have[k]
		if plain {
			continue
		}
		c := *it
		c.touched = c.touched || claimed
		have[k] = it.condition == ""
		items = append(items, &c)
	}
	return items, nil
}

// managedItems is m's effective dependencyManagement, worked out once: a
// BOM that several of a diamond's BOMs import is listed once, not once per
// path through the imports.
func (m *model) managedItems() ([]*item, error) {
	if !m.mgmtDone {
		items, err := selector{part: partDep, managed: true}.effective(m)
		if err != nil {
			return nil, err
		}
		m.mgmt, m.mgmtDone = items, true
	}
	return m.mgmt, nil
}

// bom is the model of the BOM e imports: the one POM among the files whose
// effective groupId, artifactId and version are e's, expanded. One errata
// was not sent is an error naming its coordinates, and so is an import
// that comes back to a BOM it passed through.
func (m *model) bom(e entry) (*model, error) {
	gav, err := m.bomCoordinates(e)
	if err != nil {
		return nil, err
	}
	want := strings.Join(gav, ":")
	found, err := m.findBOM(e, gav, want)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, fmt.Errorf("%s: line %d: the BOM %s it imports is %w errata was sent; Maven reads it from a repository, so list its pom.xml under files and context", e.file, e.line, want, errHole)
	}
	if slices.Contains(m.pr.imports, found.chain[0].file) {
		return nil, fmt.Errorf("%s: line %d: the BOM %s it imports comes back to %s through its own imports, and Maven refuses a cycle of imports", e.file, e.line, want, found.chain[0].file)
	}
	return found, nil
}

// bomCoordinates is the groupId, artifactId and version e imports,
// expanded, or the error of one errata cannot know.
func (m *model) bomCoordinates(e entry) ([]string, error) {
	gav := make([]string, 3)
	for i, f := range []string{"groupId", "artifactId", "version"} {
		r, err := m.expand(e.fields[f])
		if err != nil || !r.known || !e.fields[f].set {
			return nil, unsureBOM(e, f, err)
		}
		gav[i] = r.s
	}
	return gav, nil
}

// findBOM is the model of the one POM among the files whose effective
// coordinates are gav, or nil when none is; two that are is an error.
func (m *model) findBOM(e entry, gav []string, want string) (*model, error) {
	var found *model
	for _, p := range m.pr.order {
		pm, ok, err := m.pr.is(p, gav)
		if err != nil {
			return nil, fmt.Errorf("%s: line %d: errata cannot tell whether %s is the BOM %s it imports: %w", e.file, e.line, p.file, want, err)
		}
		if ok && found != nil {
			return nil, fmt.Errorf("%s: line %d: both %s and %s are the BOM %s it imports", e.file, e.line, found.chain[0].file, p.file, want)
		}
		if ok {
			found = pm
		}
	}
	return found, nil
}

// unsureBOM is the error of an import whose coordinate is not known.
func unsureBOM(e entry, field string, err error) error {
	if err != nil {
		return err
	}
	if !e.fields[field].set {
		return fmt.Errorf("%s: line %d: the BOM import names no %s", e.file, e.line, field)
	}
	return fmt.Errorf("%s: line %d: the BOM import's %s, %s, is not known before Maven runs, so errata cannot tell which BOM it is", e.file, e.fields[field].line, field, e.fields[field].s)
}

// is says whether p's effective coordinates are gav, with p's model. A
// POM whose artifactId differs is not; one whose groupId or version errata
// cannot expand is an error.
func (pr *project) is(p *pom, gav []string) (*model, bool, error) {
	pm, err := pr.model(p)
	if err != nil {
		return nil, false, err
	}
	for i, f := range []string{"artifactId", "groupId", "version"} {
		t, err := pm.field(f)
		if err != nil {
			return nil, false, err
		}
		r, err := pm.expand(t)
		if err != nil || !r.known {
			return nil, false, unsureField(p, f, err)
		}
		if r.s != gav[[]int{1, 0, 2}[i]] {
			return nil, false, nil
		}
	}
	return pm, true, nil
}

// unsureField is the error of a POM whose own field is not known.
func unsureField(p *pom, field string, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("the %s of %s is not known before Maven runs", field, p.file)
}

// profileManages says whether a profile of m's chain manages key, or, for
// a dependency, imports a BOM: either may change what manages it. A
// profile's entry whose key errata cannot expand counts as managing it.
func (m *model) profileManages(key string, plugin bool) bool {
	for _, p := range m.chain {
		for _, pr := range p.profs {
			list := pr.mgmt
			if plugin {
				list = pr.pmgmt
			}
			for _, e := range list {
				k, err := m.expandedKey(e, plugin)
				if err != nil || k == key || !plugin && isImportAsWritten(e) {
					return true
				}
			}
		}
	}
	return false
}
