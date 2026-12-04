package maven

import (
	"fmt"
	"path"
	"regexp"
	"strconv"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/extract/core/xmlparse"
)

// text is one element's text as a POM writes it, trimmed as Maven trims
// it, with where it stands. A text left out has set false.
type text struct {
	s    string
	file string
	line int
	set  bool
}

// pom is one POM file: what inheritance, interpolation and the paths read
// of it, each element's text as written, before any of them.
type pom struct {
	file    string // the path, cleaned
	line    int    // the project element's line
	fields  map[string]text
	parent  *parentRef
	props   map[string]text
	deps    []entry // dependencies
	mgmt    []entry // dependencyManagement's dependencies
	plugins []entry // build's plugins
	pmgmt   []entry // build's pluginManagement's plugins
	modules []text
	profs   []profile
}

// parentRef is a POM's parent element.
type parentRef struct {
	group, artifact, version, rel text
	line                          int
}

// entry is one dependency or plugin, by the names of the fields it sets.
type entry struct {
	fields    map[string]text
	file      string
	line      int
	inherited bool // it, or one of its executions, sets inherited
}

// profile is one profile of a POM, which may set what the POM sets.
type profile struct {
	id      string
	line    int
	props   map[string]text
	deps    []entry
	mgmt    []entry
	plugins []entry
	pmgmt   []entry
	modules []text
}

// prefixed finds a start tag whose name has a prefix. Maven's reader knows
// no namespaces and reads <p:version> as an element named p:version, which
// xmlparse would hand on as version, so a POM that writes one is refused.
// Any name that is not a comment, CDATA or an instruction counts, since
// XML lets a name start with a letter of any script, <é:version> too.
var prefixed = regexp.MustCompile(`<[^\s/>!?:]+:`)

// parsePOM reads one POM file. A file that is no XML, whose root is not a
// project, or that writes an element Maven reads once twice, is an error
// naming the file.
func parsePOM(file string, data []byte, maxBytes int64) (*pom, error) {
	if loc := prefixed.FindIndex(data); loc != nil {
		return nil, fmt.Errorf("%s: line %d: an element with a namespace prefix; Maven reads elements by their name as written, prefix and all, so errata does not read the file", file, lineend.Line(data, loc[0]))
	}
	doc, err := xmlparse.Parse(data, maxBytes/xmlparse.BytesPerNode)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	r := &reader{doc: doc, file: file, names: make([]string, len(doc.Names))}
	for n, id := range doc.Names {
		r.names[id] = n
	}
	if r.name(0) != "project" {
		return nil, fmt.Errorf("%s: the root element is <%s>, and a POM's is <project>", file, r.name(0))
	}
	p, err := r.project()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return p, nil
}

// reader reads a POM's elements by their local names.
type reader struct {
	doc   *xmlparse.Doc
	file  string
	names []string
}

// name is element i's local name.
func (r *reader) name(i int32) string { return r.names[r.doc.Elems[i].Name] }

// kids is each element inside i, in order.
func (r *reader) kids(i int32) []int32 {
	var out []int32
	for k := r.doc.Elems[i].Kid; k >= 0; k = r.doc.Elems[k].Next {
		out = append(out, k)
	}
	return out
}

// once is the element inside i named each of names, or -1, refusing one
// written twice, as Maven's reader does.
func (r *reader) once(i int32, names ...string) (map[string]int32, error) {
	out := map[string]int32{}
	for _, n := range names {
		out[n] = -1
	}
	for _, k := range r.kids(i) {
		n := r.name(k)
		at, ok := out[n]
		if !ok {
			continue
		}
		if at >= 0 {
			return nil, fmt.Errorf("line %d: <%s> is written twice in <%s>, at lines %d and %d", r.doc.Elems[k].Line, n, r.name(i), r.doc.Elems[at].Line, r.doc.Elems[k].Line)
		}
		out[n] = k
	}
	return out, nil
}

// each is every element inside i named name, in order, the items of a
// list such as <dependencies>.
func (r *reader) each(i int32, name string) []int32 {
	var out []int32
	if i < 0 {
		return nil
	}
	for _, k := range r.kids(i) {
		if r.name(k) == name {
			out = append(out, k)
		}
	}
	return out
}

// scalar is the text of element i, or a text left out when i is -1. An
// element with elements inside is refused: Maven reads none there.
func (r *reader) scalar(i int32) (text, error) {
	if i < 0 {
		return text{}, nil
	}
	if r.doc.Elems[i].Kid >= 0 {
		return text{}, fmt.Errorf("line %d: <%s> holds an element, where Maven reads text", r.doc.Elems[i].Line, r.name(i))
	}
	return text{s: r.doc.Content(i), file: r.file, line: int(r.doc.Elems[i].Line), set: true}, nil
}

// scalars is the texts of the elements inside i named each of names.
func (r *reader) scalars(i int32, names ...string) (map[string]text, error) {
	at, err := r.once(i, names...)
	if err != nil {
		return nil, err
	}
	out := map[string]text{}
	for _, n := range names {
		t, err := r.scalar(at[n])
		if err != nil {
			return nil, err
		}
		if t.set {
			out[n] = t
		}
	}
	return out, nil
}

// project reads the project element.
func (r *reader) project() (*pom, error) {
	p := &pom{file: r.file, line: int(r.doc.Elems[0].Line)}
	var err error
	if p.fields, err = r.scalars(0, "groupId", "artifactId", "version", "packaging", "name", "description", "modelVersion"); err != nil {
		return nil, err
	}
	at, err := r.once(0, "parent", "profiles")
	if err != nil {
		return nil, err
	}
	if p.parent, err = r.parentRef(at["parent"]); err != nil {
		return nil, err
	}
	var b base
	if b, err = r.base(0); err != nil {
		return nil, err
	}
	p.props, p.deps, p.mgmt, p.plugins, p.pmgmt, p.modules = b.props, b.deps, b.mgmt, b.plugins, b.pmgmt, b.modules
	p.profs, err = r.profiles(at["profiles"])
	return p, err
}

// parentRef reads the parent element i, or nil when i is -1.
func (r *reader) parentRef(i int32) (*parentRef, error) {
	if i < 0 {
		return nil, nil //nolint:nilnil // a POM with no parent element
	}
	f, err := r.scalars(i, "groupId", "artifactId", "version", "relativePath")
	if err != nil {
		return nil, err
	}
	line := int(r.doc.Elems[i].Line)
	if !f["groupId"].set || !f["artifactId"].set || !f["version"].set {
		return nil, fmt.Errorf("line %d: <parent> names no groupId, artifactId or version; Maven needs all three", line)
	}
	return &parentRef{group: f["groupId"], artifact: f["artifactId"], version: f["version"], rel: f["relativePath"], line: line}, nil
}

// base is what a project and a profile both set.
type base struct {
	props                      map[string]text
	deps, mgmt, plugins, pmgmt []entry
	modules                    []text
}

// base reads what element i, a project or a profile, sets.
func (r *reader) base(i int32) (base, error) {
	var b base
	at, err := r.once(i, "properties", "dependencies", "dependencyManagement", "build", "modules")
	if err != nil {
		return b, err
	}
	if b.props, err = r.properties(at["properties"]); err != nil {
		return b, err
	}
	if b.deps, err = r.entries(at["dependencies"], "dependency", depKey); err != nil {
		return b, err
	}
	if b.mgmt, err = r.nested(at["dependencyManagement"], "dependencies", "dependency", depKey); err != nil {
		return b, err
	}
	if b.plugins, b.pmgmt, err = r.build(at["build"]); err != nil {
		return b, err
	}
	for _, m := range r.each(at["modules"], "module") {
		t, err := r.scalar(m)
		if err != nil {
			return b, err
		}
		b.modules = append(b.modules, t)
	}
	return b, nil
}

// build reads a build element's plugins and managed plugins.
func (r *reader) build(i int32) (plugins, managed []entry, err error) {
	if i < 0 {
		return nil, nil, nil
	}
	if plugins, err = r.nested(i, "plugins", "plugin", pluginKey); err != nil {
		return nil, nil, err
	}
	at, err := r.once(i, "pluginManagement")
	if err != nil {
		return nil, nil, err
	}
	managed, err = r.nested(at["pluginManagement"], "plugins", "plugin", pluginKey)
	return plugins, managed, err
}

// nested is the entries of the list element named list inside i.
func (r *reader) nested(i int32, list, item string, key func(entry) string) ([]entry, error) {
	if i < 0 {
		return nil, nil
	}
	at, err := r.once(i, list)
	if err != nil {
		return nil, err
	}
	return r.entries(at[list], item, key)
}

// properties reads a properties element: each element inside it is one.
func (r *reader) properties(i int32) (map[string]text, error) {
	out := map[string]text{}
	if i < 0 {
		return out, nil
	}
	for _, k := range r.kids(i) {
		n := r.name(k)
		if prev, ok := out[n]; ok {
			return nil, fmt.Errorf("line %d: the property %s is set twice, at lines %d and %d", r.doc.Elems[k].Line, n, prev.line, r.doc.Elems[k].Line)
		}
		t, err := r.scalar(k)
		if err != nil {
			return nil, err
		}
		out[n] = t
	}
	return out, nil
}

// entries reads the items of a list element, each a dependency or a
// plugin, refusing two with the same key, which Maven refuses as well.
func (r *reader) entries(i int32, item string, key func(entry) string) ([]entry, error) {
	var out []entry
	seen := map[string]int{}
	for _, k := range r.each(i, item) {
		e, err := r.entry(k)
		if err != nil {
			return nil, err
		}
		if prev, ok := seen[key(e)]; ok {
			return nil, fmt.Errorf("line %d: the %s %s is declared twice, at lines %d and %d", e.line, item, key(e), prev, e.line)
		}
		seen[key(e)] = e.line
		out = append(out, e)
	}
	return out, nil
}

// entry reads one dependency or plugin.
func (r *reader) entry(i int32) (entry, error) {
	f, err := r.scalars(i, "groupId", "artifactId", "version", "type", "classifier", "scope", "optional", "inherited")
	if err != nil {
		return entry{}, err
	}
	e := entry{fields: f, file: r.file, line: int(r.doc.Elems[i].Line), inherited: f["inherited"].set}
	if !f["artifactId"].set {
		return entry{}, fmt.Errorf("line %d: <%s> names no artifactId", e.line, r.name(i))
	}
	for _, x := range r.each(r.child(i, "executions"), "execution") {
		e.inherited = e.inherited || r.child(x, "inherited") >= 0
	}
	return e, nil
}

// child is the first element inside i named name, or -1.
func (r *reader) child(i int32, name string) int32 {
	if k := r.each(i, name); len(k) > 0 {
		return k[0]
	}
	return -1
}

// profiles reads a profiles element, refusing two profiles of one id.
func (r *reader) profiles(i int32) ([]profile, error) {
	var out []profile
	for _, k := range r.each(i, "profile") {
		f, err := r.scalars(k, "id")
		if err != nil {
			return nil, err
		}
		pr := profile{id: f["id"].s, line: int(r.doc.Elems[k].Line)}
		for _, o := range out {
			if o.id == pr.id {
				return nil, fmt.Errorf("line %d: the profile %s is declared twice, at lines %d and %d", pr.line, strconv.Quote(pr.id), o.line, pr.line)
			}
		}
		b, err := r.base(k)
		if err != nil {
			return nil, err
		}
		pr.props, pr.deps, pr.mgmt, pr.plugins, pr.pmgmt, pr.modules = b.props, b.deps, b.mgmt, b.plugins, b.pmgmt, b.modules
		out = append(out, pr)
	}
	return out, nil
}

// pluginGroup is the groupId of a plugin that names none.
const pluginGroup = "org.apache.maven.plugins"

// depKey is a dependency's key as Maven merges them, from the text as
// written: groupId:artifactId:type, type jar when left out, then
// :classifier when the dependency writes one, an empty one too: Maven's
// key tells <classifier/> from no classifier, and keeps both entries.
func depKey(e entry) string {
	typ := e.fields["type"].s
	if !e.fields["type"].set {
		typ = "jar"
	}
	k := e.fields["groupId"].s + ":" + e.fields["artifactId"].s + ":" + typ
	if c, ok := e.fields["classifier"]; ok {
		k += ":" + c.s
	}
	return k
}

// pluginKey is a plugin's key as Maven merges them: groupId:artifactId,
// with Maven's own plugins' groupId when it is left out.
func pluginKey(e entry) string {
	g := e.fields["groupId"].s
	if !e.fields["groupId"].set {
		g = pluginGroup
	}
	return g + ":" + e.fields["artifactId"].s
}

// dir is the directory of the POM's file.
func (p *pom) dir() string { return path.Dir(p.file) }
