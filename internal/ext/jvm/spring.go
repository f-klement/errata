package jvm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// springModel is what Spring Boot's Environment holds of a request's
// files for an entry: the documents it reads, lowest precedence first.
type springModel struct {
	s     spec
	files *sent.Files
	// read are the files Spring reads, in the order it reads them.
	read []string
	// docs are the documents that hold properties: every one whose
	// activation the profiles decide, lowest precedence first.
	docs []*sdoc
	// uncertain are the documents whose activation depends on the cloud
	// platform the application runs on, which errata does not see.
	uncertain map[*sdoc]bool
	// imported says why every value is not literal, and a name no file
	// sets is refused: a document imports a location errata does not
	// read. "" for none.
	imported string
	// profiles are the profiles Spring Boot accepts: the active ones, or
	// the default ones when none is active.
	profiles []string
}

// Spring Boot's extensions in one location, lowest precedence first: the
// probes showed .properties overriding .yml, and .yml overriding .yaml.
var springExts = []string{"yaml", "yml", "xml", "properties"}

// The keys a document's activation is under, as elems writes them.
var (
	onProfileKey = []string{"spring", "config", "activate", "onprofile"}
	onCloudKey   = []string{"spring", "config", "activate", "oncloudplatform"}
	importKey    = []string{"spring", "config", "import"}
	profilesKey  = []string{"spring", "profiles"}
	activeKey    = []string{"spring", "profiles", "active"}
	defaultKey   = []string{"spring", "profiles", "default"}
	includeKey   = []string{"spring", "profiles", "include"}
	groupKey     = []string{"spring", "profiles", "group"}
)

// readSpring is the value Spring Boot's Environment gives s's key from
// files, why there is none, or why the plugin cannot say.
func readSpring(s spec, files []wire.File) ([]wire.Value, string, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, "", err
	}
	m := &springModel{s: s, files: x, uncertain: map[*sdoc]bool{}}
	if err := m.load(); err != nil {
		return nil, "", err
	}
	if len(m.read) == 0 {
		return m.noFile()
	}
	return m.values()
}

// noFile is the reply when Spring reads no file.
func (m *springModel) noFile() ([]wire.Value, string, error) {
	q, _ := elems(m.s.key)
	if err := m.unsetElsewhere(q, found{}); err != nil {
		return nil, "", err
	}
	return nil, fmt.Sprintf("Spring Boot reads no application file in %s or %s/config, the class path directory the entry names, under the profiles %s", m.s.where(), m.s.where(), strings.Join(m.profiles, ", ")), nil
}

// load reads the application files, decides the profiles from them as
// Spring does, then reads each profile's files and keeps the documents
// the profiles activate.
func (m *springModel) load() error {
	base, err := m.readFiles("application", "")
	if err != nil {
		return err
	}
	plain, err := plainOf(base)
	if err != nil {
		return err
	}
	if m.profiles, err = m.decideProfiles(plain); err != nil {
		return err
	}
	all := base
	for _, p := range m.profiles {
		docs, err := m.profileFiles(p)
		if err != nil {
			return err
		}
		all = append(all, docs...)
	}
	return m.activate(all)
}

// plainOf are the documents of base with no activation; one with an
// activation that sets the profiles is refused.
func plainOf(base []*sdoc) ([]*sdoc, error) {
	var plain []*sdoc
	for _, d := range base {
		act, err := activationOf(d)
		switch {
		case err != nil:
			return nil, err
		case act.none():
			if err := checkNoLegacyProfiles(d); err != nil {
				return nil, err
			}
			plain = append(plain, d)
		default:
			if err := checkNoProfileKeys(d, "a document with an activation"); err != nil {
				return nil, err
			}
		}
	}
	return plain, nil
}

// profileFiles are the documents of profile p's own files, none of which
// may set the profiles.
func (m *springModel) profileFiles(p string) ([]*sdoc, error) {
	docs, err := m.readFiles("application-"+p, p)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if err := checkNoProfileKeys(d, "a profile's file"); err != nil {
			return nil, err
		}
	}
	return docs, nil
}

// readFiles reads the files called stem in the directory and its config
// directory, each extension in Spring's order, as profile's files.
func (m *springModel) readFiles(stem, profile string) ([]*sdoc, error) {
	var docs []*sdoc
	for _, loc := range []string{"", "config/"} {
		for _, ext := range springExts {
			f, ok := m.files.File(m.s.in(loc + stem + "." + ext))
			switch {
			case !ok:
				continue
			case ext == "xml":
				return nil, fmt.Errorf("%s: Spring Boot reads it as a properties file in XML, which the plugin does not read", f.Path)
			}
			d, err := readSpringFile(f, profile)
			if err != nil {
				return nil, err
			}
			m.read = append(m.read, f.Path)
			docs = append(docs, d...)
		}
	}
	return docs, nil
}

// activate keeps the documents of all the profiles activate, or whose
// activation depends on the cloud platform, and notes an import.
func (m *springModel) activate(all []*sdoc) error {
	for _, d := range all {
		on, err := m.active(d)
		if err != nil {
			return err
		}
		if !on {
			continue
		}
		m.docs = append(m.docs, d)
		if e := importOf(d); e != nil && m.imported == "" {
			m.imported = fmt.Sprintf("%s:%d imports %s, which can set any property and which errata does not read", d.file, e.line, strconv.Quote(e.text))
		}
	}
	return nil
}

// active reports whether the profiles activate d, noting a document that
// a cloud platform activates as uncertain.
func (m *springModel) active(d *sdoc) (bool, error) {
	act, err := activationOf(d)
	if err != nil {
		return false, err
	}
	on, err := act.matches(m.profiles)
	if err != nil {
		return false, fmt.Errorf("%s:%d: %w", d.file, act.line, err)
	}
	if on && act.cloud {
		if err := checkNoProfileKeys(d, "a document activated on a cloud platform"); err != nil {
			return false, err
		}
		m.uncertain[d] = true
	}
	return on, nil
}

// checkNoProfileKeys refuses a document, where, that sets the active,
// included, default or grouped profiles: Spring refuses the first three in
// a profile's file, and the plugin does not say which it reads elsewhere.
// spring.profiles alone Spring refuses everywhere.
func checkNoProfileKeys(d *sdoc, where string) error {
	if err := checkNoLegacyProfiles(d); err != nil {
		return err
	}
	for _, e := range d.entries {
		switch {
		case e.el == nil:
			continue
		case slices.ContainsFunc([][]string{activeKey, defaultKey, includeKey, groupKey}, func(k []string) bool { return relate(e.el, k) != unrelated }):
			return fmt.Errorf("%s:%d: %s in %s, where the plugin does not say how Spring Boot reads it", d.file, e.line, e.key, where)
		}
	}
	return nil
}

// checkNoLegacyProfiles refuses a document that sets spring.profiles,
// which Spring Boot refuses in any document, with or without an
// activation. Spring asks for spring.profiles and its item 0 alone, so
// spring.profiles[1] by itself is a name like any other (the second
// verify's Spring case 6, where x read 1).
func checkNoLegacyProfiles(d *sdoc) error {
	if e := lastWhere(d, profilesKey, func(e *entry) bool {
		return len(e.el) == len(profilesKey) || e.el[len(profilesKey)] == "[0]"
	}); e != nil {
		return fmt.Errorf("%s:%d: spring.profiles, which Spring Boot refuses; write spring.config.activate.on-profile", d.file, e.line)
	}
	return nil
}

// importOf is the last entry of d that imports a location: an empty
// spring.config.import, or an empty item of it, imports nothing, as
// Spring Boot 4.2.1 read spring.config.import: [] and
// spring.config.import[0]= (the second verify's Spring cases 22 and 23).
func importOf(d *sdoc) *entry {
	return lastWhere(d, importKey, func(e *entry) bool { return e.text != "" })
}

// lastWhere is the last entry of d whose name is k or an item of its
// list and that keep takes, nil when there is none. A key under k's map is
// not k: so spring.profiles.active is not spring.profiles.
func lastWhere(d *sdoc, k []string, keep func(*entry) bool) *entry {
	var out *entry
	for i := range d.entries {
		if d.entries[i].el == nil {
			continue
		}
		if r := relate(d.entries[i].el, k); (r == same || r == item) && keep(&d.entries[i]) {
			out = &d.entries[i]
		}
	}
	return out
}

// values are the values of the entry's key: the property the highest
// document sets, or each item of the list it sets.
func (m *springModel) values() ([]wire.Value, string, error) {
	q, _ := elems(m.s.key)
	if err := m.checkNotGiven(q); err != nil {
		return nil, "", err
	}
	r := &resolver{m: m}
	found, err := m.find(q, m.s.key)
	if err != nil {
		return nil, "", err
	}
	if found.doc == nil {
		return m.none(q, found)
	}
	out := make([]wire.Value, 0, len(found.items))
	for _, e := range found.items {
		text, lit, err := r.value(e)
		if err != nil {
			return nil, "", fmt.Errorf("%s:%d: %w", found.doc.file, e.line, err)
		}
		key := e.key
		out = append(out, wire.Value{Text: &text, File: found.doc.file, Line: e.line, Key: &key, NotLiteral: !lit || m.decidedElsewhere(q, found)})
	}
	return out, "", nil
}

// decidedElsewhere reports whether what errata does not see may decide
// the value found: a document activated on a cloud platform sets it too,
// a document imports a location, or it is a profiles property and the
// entry's profiles, which stand for the command line, override it.
func (m *springModel) decidedElsewhere(q []string, f found) bool {
	return f.tainted || m.imported != "" || m.s.given && relate(q, profilesKey) != unrelated
}

// none is the reply for a name no document errata decides sets.
func (m *springModel) none(q []string, f found) ([]wire.Value, string, error) {
	if err := m.unsetElsewhere(q, f); err != nil {
		return nil, "", err
	}
	return nil, m.unset(), nil
}

// unsetElsewhere refuses a name no document errata decides sets, which
// Spring may still read: one a document activated on a cloud platform
// sets, any name when a document imports a location, and
// spring.profiles.active when the entry gives the profiles.
func (m *springModel) unsetElsewhere(q []string, f found) error {
	switch {
	case f.tainted:
		return fmt.Errorf("only a document activated by spring.config.activate.on-cloud-platform sets %s, and errata does not see the platform the application runs on", m.s.key)
	case m.imported != "":
		return fmt.Errorf("no file errata reads sets %s, and %s", m.s.key, m.imported)
	}
	return m.checkNotGiven(q)
}

// checkNotGiven refuses spring.profiles.active, or an item of it, when the
// entry gives the profiles: Spring Boot then takes it from the command
// line, over any file that sets it, and the plugin does not say what it
// reads there.
func (m *springModel) checkNotGiven(q []string) error {
	if m.s.given && relate(q, activeKey) != unrelated {
		return fmt.Errorf("the entry gives the profiles, which Spring Boot then takes from the command line as %s over any file, and the plugin does not say what it reads there", m.s.key)
	}
	return nil
}

// unset is why there is no value: the files Spring reads, under which
// profiles, set no such property.
func (m *springModel) unset() string {
	return fmt.Sprintf("Spring Boot reads %s under the profiles %s, and none of them sets %s", strings.Join(m.read, ", "), strings.Join(m.profiles, ", "), m.s.key)
}

// found is what a lookup found: the document that sets the name, the
// property or the items of its list, and whether a document whose
// activation errata cannot decide sets it too.
type found struct {
	doc     *sdoc
	items   []*entry
	tainted bool
}

// find is the property the name of elements q, written name, has in the
// highest document that sets it or a list under it, as getProperty looks
// through its sources: a document that sets only keys under the name is
// passed over. A name nothing sets but a map under it is refused, and so
// is a document that sets both the name and a list, or the name written
// two ways, and a list under it when a lower document sets the name as
// one value, which getProperty and the binder read apart.
func (m *springModel) find(q []string, name string) (found, error) {
	var fd finder
	for i := len(m.docs) - 1; i >= 0; i-- {
		if done, err := m.findIn(i, q, name, &fd); err != nil || done {
			return fd.f, err
		}
	}
	if fd.mapAt != nil && !fd.f.tainted {
		return fd.f, mapError(fd.mapIn, fd.mapAt, name)
	}
	return fd.f, nil
}

// finder is what find has found so far: the property, and the first map
// under the name it passed over.
type finder struct {
	f     found
	mapAt *entry
	mapIn *sdoc
}

// findIn looks in the i-th document; done says the search ends there.
func (m *springModel) findIn(i int, q []string, name string, fd *finder) (bool, error) {
	d := m.docs[i]
	one, items, member, err := relatedList(d, q, name)
	switch {
	case err != nil:
		return true, err
	case one == nil && items == nil:
		if member != nil && fd.mapAt == nil {
			fd.mapAt, fd.mapIn = member, d
		}
		return false, nil
	case m.uncertain[d]:
		fd.f.tainted = true
		return false, nil
	case one != nil:
		fd.f.doc, fd.f.items = d, []*entry{one}
		return true, nil
	}
	fd.f.doc, fd.f.items = d, items
	return true, m.checkNoValueBelow(i, q, name, items[0])
}

func mapError(d *sdoc, e *entry, name string) error {
	return fmt.Errorf("%s:%d: %s is a map, which has no value to compare; name a key inside it", d.file, e.line, name)
}

// checkNoValueBelow refuses a list at the i-th document when a lower one
// sets the name itself.
func (m *springModel) checkNoValueBelow(i int, q []string, name string, first *entry) error {
	for j := i - 1; j >= 0; j-- {
		if one, _, _ := relatedIn(m.docs[j], q, name); one != nil {
			return fmt.Errorf("%s:%d: sets %s as a list, and %s:%d sets it as one value, which Environment.getProperty reads and Spring's binder does not", m.docs[i].file, first.line, name, m.docs[j].file, one.line)
		}
	}
	return nil
}

// relatedIn is the last entry of d that is the name of elements q, and
// the items of the list d sets under it, in order. A map under the name, a
// name written two ways, both the name and a list, an item that is not one
// value, a list with a gap, and an irregular name that may be the name are
// refused.
func relatedIn(d *sdoc, q []string, name string) (*entry, []*entry, error) {
	one, items, member, err := related(d, q, name)
	if err == nil && member != nil && (one == nil || items != nil) {
		err = mapError(d, member, name)
	}
	return one, items, err
}

// related is relatedIn with the last entry of a map under the name,
// under, returned, not refused.
func related(d *sdoc, q []string, name string) (one *entry, items []*entry, under *entry, err error) {
	r := relatives{byIndex: map[int]*entry{}}
	for i := range d.entries {
		if err := r.add(d, &d.entries[i], q, name); err != nil {
			return nil, nil, nil, err
		}
	}
	items, err = listOf(r.byIndex, d.file, name)
	if err == nil && r.one != nil && items != nil {
		err = fmt.Errorf("%s:%d: sets %s both as one value and as a list", d.file, r.one.line, name)
	}
	return r.one, items, r.under, err
}

// relatedList is related, refusing a map under the name beside a list
// of it.
func relatedList(d *sdoc, q []string, name string) (one *entry, items []*entry, under *entry, err error) {
	one, items, under, err = related(d, q, name)
	if err == nil && items != nil && under != nil {
		err = mapError(d, under, name)
	}
	return one, items, under, err
}

// relatives are the entries of one document related to a name: the name
// itself, the last key under its map, and its list's items by index.
type relatives struct {
	one, under *entry
	byIndex    map[int]*entry
}

// add adds e, an entry of d, to r by how it relates to the name of
// elements q, written name.
func (r *relatives) add(d *sdoc, e *entry, q []string, name string) error {
	if e.el == nil {
		if strings.HasPrefix(loose(e.key), loose(name)) {
			return fmt.Errorf("%s:%d: %s, which the plugin does not compare with %s as Spring Boot does", d.file, e.line, strconv.Quote(e.key), name)
		}
		return nil
	}
	switch relate(e.el, q) {
	case same:
		if r.one != nil && r.one.key != e.key {
			return fmt.Errorf("%s:%d: sets %s as %s and as %s, and the plugin does not say which Spring Boot takes", d.file, e.line, name, r.one.key, e.key)
		}
		r.one = e
	case member:
		r.under = e
	case item:
		return addItem(r.byIndex, e, len(q), d.file, name)
	case unrelated:
	}
	return nil
}

// addItem adds e, an item of a list at depth n, to byIndex.
func addItem(byIndex map[int]*entry, e *entry, n int, file, name string) error {
	if len(e.el) > n+1 {
		return fmt.Errorf("%s:%d: %s is a list that holds a map or a list, which has no value to compare; name a key inside it", file, e.line, name)
	}
	i, _ := strconv.Atoi(strings.Trim(e.el[n], "[]"))
	if prev, ok := byIndex[i]; ok && prev.key != e.key {
		return fmt.Errorf("%s:%d: sets %s as %s and as %s, and the plugin does not say which Spring Boot takes", file, e.line, name, prev.key, e.key)
	}
	byIndex[i] = e
	return nil
}

// listOf is the items of byIndex in order, nil for none, refused when an
// index is missing, which the binder reads otherwise.
func listOf(byIndex map[int]*entry, file, name string) ([]*entry, error) {
	if len(byIndex) == 0 {
		return nil, nil
	}
	out := make([]*entry, len(byIndex))
	for i, e := range byIndex {
		if i >= len(out) {
			return nil, fmt.Errorf("%s:%d: the list %s has no item %d, and the plugin does not say how Spring's binder reads a list with a gap", file, e.line, name, len(out)-1)
		}
		out[i] = e
	}
	return out, nil
}
