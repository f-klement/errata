package dependency

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/xmlparse"
)

// pomPrefixed finds a start tag whose name has a prefix, which Maven reads
// by its name as written and xmlparse by its local name; such a POM is
// refused. Any name that is not a comment, CDATA or an instruction counts,
// since XML lets a name start with a letter of any script.
var pomPrefixed = regexp.MustCompile(`<[^\s/>!?:]+:`)

// readPom reads the version a pom.xml gives the package, groupId:artifactId,
// in dependencies and dependencyManagement, each under a profile too, with
// the XML parse the xml kind reads. A version in brackets or parentheses,
// [1.0,2.0), is a range; any other, which Maven takes as written, is the
// version resolved. ${...} is expanded from the file alone: its own
// properties, and the project's groupId, artifactId and version, its
// parent element's when it writes none. A version that reads a property
// the file does not set, such as a parent's, the environment or a CI
// friendly ${revision}, or one a profile sets, is not literal and stays as
// written, and so is every version under a profile, whose activation errata
// cannot know, and a version of a dependency a profile declares too, by
// its key once expanded. In dependencies so is a version beside another
// declaration of its artifact, in the file or a parent (literal). A
// dependency without a version, which takes its managed one, gives none.
// The maven plugin reads the effective version across parents and BOMs
// (docs/reference.md#the-maven-plugin).
func readPom(rd *reading, data []byte) error {
	p, err := parsePom(rd, path.Clean(rd.src.File), data)
	if err != nil {
		return err
	}
	p.vars()
	return p.read()
}

// parsePom parses data, the POM at file: the one read, or a parent of it.
// A prefixed element and a root other than project are refused.
func parsePom(rd *reading, file string, data []byte) (*pomFile, error) {
	if loc := pomPrefixed.FindIndex(data); loc != nil {
		return nil, core.LineError(core.LineOf(data, loc[0]), "an element with a namespace prefix; Maven reads elements by their name as written, so errata does not read the file")
	}
	doc, err := xmlparse.Parse(data, rd.src.Limit/xmlparse.BytesPerNode)
	if err != nil {
		return nil, err
	}
	p := &pomFile{rd: rd, file: file, data: data, doc: doc, names: make([]string, len(doc.Names)), memo: map[string]expansion{}}
	for n, id := range doc.Names {
		p.names[id] = n
	}
	if p.name(0) != "project" {
		return nil, core.LineError(1, "the root element is <%s>, and a POM's is <project>", p.name(0))
	}
	return p, nil
}

// pomFile is a POM being read: its elements by name, and what its ${...}
// expressions read.
type pomFile struct {
	rd        *reading
	file      string // the path, cleaned
	data      []byte
	doc       *xmlparse.Doc
	names     []string
	props     map[string]string
	byProfile map[string]bool
	profiled  map[string]bool // a list a profile declares in, by its name; "name key" for each expanded key, "name " for one that does not expand
	memo      map[string]expansion
	declared  *artifacts // the project's dependencies, by their artifacts
	// parents is the chain of parents, nearest first, once parentsRead,
	// or the refusal of the parent it stops at.
	parents     []*pomFile
	parentsErr  error
	parentsRead bool
}

// expansion is a property's value once expanded, and whether errata can
// vouch for it.
type expansion struct {
	s  string
	ok bool
}

// name is element i's local name.
func (p *pomFile) name(i int32) string { return p.names[p.doc.Elems[i].Name] }

// kids is each element inside i named name, in order; nothing when i is
// -1.
func (p *pomFile) kids(i int32, name string) []int32 {
	var out []int32
	if i < 0 {
		return nil
	}
	for k := p.doc.Elems[i].Kid; k >= 0; k = p.doc.Elems[k].Next {
		if p.name(k) == name {
			out = append(out, k)
		}
	}
	return out
}

// at is the first element below i along names, or -1.
func (p *pomFile) at(i int32, names ...string) int32 {
	for _, n := range names {
		k := p.kids(i, n)
		if len(k) == 0 {
			return -1
		}
		i = k[0]
	}
	return i
}

// textAt is the text of the element below i along names, and whether it
// is there.
func (p *pomFile) textAt(i int32, names ...string) (string, bool) {
	k := p.at(i, names...)
	if k < 0 {
		return "", false
	}
	return p.doc.Content(k), true
}

// vars sets what ${...} reads: the properties, the project's fields, and
// the names a profile sets.
func (p *pomFile) vars() {
	p.props, p.byProfile = map[string]string{}, map[string]bool{}
	p.allKids(p.at(0, "properties"), func(k int32) { p.props[p.name(k)] = p.doc.Content(k) })
	for _, field := range []string{"groupId", "artifactId", "version"} {
		v, ok := p.textAt(0, field)
		if !ok && field != "artifactId" {
			v, ok = p.textAt(0, "parent", field)
		}
		if ok {
			p.props["project."+field], p.props["pom."+field] = v, v
		}
	}
	for _, field := range []string{"groupId", "artifactId", "version"} {
		if v, ok := p.textAt(0, "parent", field); ok {
			p.props["project.parent."+field] = v
		}
	}
	for _, prof := range p.kids(p.at(0, "profiles"), "profile") {
		p.allKids(p.at(prof, "properties"), func(k int32) { p.byProfile[p.name(k)] = true })
	}
}

// allKids calls f with each element inside i.
func (p *pomFile) allKids(i int32, f func(int32)) {
	if i < 0 {
		return
	}
	for k := p.doc.Elems[i].Kid; k >= 0; k = p.doc.Elems[k].Next {
		f(k)
	}
}

// read adds the version each dependency list gives the package.
func (p *pomFile) read() error {
	p.profiled = map[string]bool{}
	for _, prof := range p.kids(p.at(0, "profiles"), "profile") {
		for _, l := range p.listsOf(prof) {
			for _, d := range p.kids(l.at, "dependency") {
				k, _ := p.listKey(l.name, d)
				p.profiled[l.name], p.profiled[l.name+" "+k] = true, true
			}
		}
	}
	p.declared = newArtifacts()
	for _, d := range p.kids(p.at(0, "dependencies"), "dependency") {
		p.declared.add(p.artifactOf(d))
	}
	if err := p.lists(0, "", false); err != nil {
		return err
	}
	for _, prof := range p.kids(p.at(0, "profiles"), "profile") {
		id, _ := p.textAt(prof, "id")
		if err := p.lists(prof, "profile "+id+" ", true); err != nil {
			return err
		}
	}
	return nil
}

// list is one dependency list of a project or a profile, by its name.
type list struct {
	at   int32
	name string
}

// listsOf is the dependencies and the managed dependencies of element i,
// a project or a profile.
func (p *pomFile) listsOf(i int32) []list {
	return []list{{p.at(i, "dependencies"), "dependencies"}, {p.at(i, "dependencyManagement", "dependencies"), "dependencyManagement"}}
}

// lists adds the versions of the dependencies and the managed dependencies
// of element i, a project or a profile. A project's dependency whose key a
// profile declares in the same list is not literal, as one in a profile.
func (p *pomFile) lists(i int32, section string, inProfile bool) error {
	for _, l := range p.listsOf(i) {
		for _, d := range p.kids(l.at, "dependency") {
			if err := p.dependency(d, l.name, section, inProfile || p.profiledIn(l.name, d)); err != nil {
				return err
			}
		}
	}
	return nil
}

// profiledIn says whether a profile may put its own dependency in place of
// d in the list named list: one of d's key once expanded, or any at all
// when the key of either errata cannot expand, since the two might be one.
// Maven merges a profile on the keys as written and keeps both entries
// when only their expansions agree; Maven 3.9.11 then builds with the
// higher version of the two dependencies, and a managed version is the
// first entry's, so d is not literal either way.
func (p *pomFile) profiledIn(list string, d int32) bool {
	k, ok := p.listKey(list, d)
	return p.profiled[list+" "] || p.profiled[list+" "+k] || !ok && p.profiled[list]
}

// listKey is d's key in the list named list, as profiledIn and the
// grouping of dependencies compare it. In dependencies an empty classifier
// is dropped, since <classifier/> and none name one artifact: Maven 3.9.11
// keeps both and builds with the higher version. Under
// dependencyManagement the two stay apart, as Maven's management key
// keeps them.
func (p *pomFile) listKey(list string, d int32) (string, bool) {
	k, ok := p.key(d)
	if c, has := p.textAt(d, "classifier"); has && list == "dependencies" {
		if v, _ := p.expand(c); v == "" {
			k = strings.TrimSuffix(k, ":")
		}
	}
	return k, ok
}

// key is d's key once expanded: groupId:artifactId:type, type jar when
// left out, then :classifier when d writes one, an empty one too. It is
// false when a field does not expand.
func (p *pomFile) key(d int32) (string, bool) {
	t, ok := p.textAt(d, "type")
	if !ok {
		t = "jar"
	}
	fields := []string{p.field(d, "groupId"), p.field(d, "artifactId"), t}
	if c, ok := p.textAt(d, "classifier"); ok {
		fields = append(fields, c)
	}
	parts := make([]string, len(fields))
	for i, f := range fields {
		v, ok := p.expand(f)
		if !ok {
			return "", false
		}
		parts[i] = v
	}
	return strings.Join(parts, ":"), true
}

// field is the text of d's element name, or "" when it has none.
func (p *pomFile) field(d int32, name string) string {
	s, _ := p.textAt(d, name)
	return s
}

// dependency adds the version of d, in the list named list, when it names
// the package, not literal when a profile may change it. A groupId errata
// cannot expand, of a dependency whose artifactId is the package's, might
// be the package's, and is refused; so is such an artifactId.
func (p *pomFile) dependency(d int32, list, section string, inProfile bool) error {
	name, maybe, err := p.coordinates(d)
	if err != nil || !maybe {
		return err
	}
	k := p.at(d, "version")
	if !p.rd.is(name) || k < 0 {
		return nil
	}
	lit, err := p.literal(d, k, list, inProfile)
	if err != nil {
		return err
	}
	return p.rd.add(p.version(k, section+list, !lit))
}

// literal says whether errata can vouch for d's version, element k, in
// the list named list: it expands from the file, no profile holds it, and
// in dependencies no other declaration of its artifact stands beside it,
// in the file or a parent. Maven keeps every such declaration and builds
// with the highest version of them (Maven 3.9.11), so each one's is not
// literal.
func (p *pomFile) literal(d, k int32, list string, inProfile bool) (bool, error) {
	_, ok := p.expand(p.doc.Content(k))
	switch {
	case !ok || inProfile:
		return false, nil
	case list != "dependencies":
		return true, nil
	case p.declared.shared(p.artifactOf(d)):
		return false, nil
	}
	inherited, err := p.inherited(d)
	return !inherited, err
}

// coordinates is d's groupId:artifactId, expanded, and whether it may be
// the package: not when the artifactId expands to another package's.
func (p *pomFile) coordinates(d int32) (string, bool, error) {
	line := int(p.doc.Elems[d].Line)
	rawArtifact, _ := p.textAt(d, "artifactId")
	artifact, ok := p.expand(rawArtifact)
	if ok && !strings.HasSuffix(p.rd.want, ":"+artifact) {
		return "", false, nil
	}
	rawGroup, _ := p.textAt(d, "groupId")
	group, groupOK := p.expand(rawGroup)
	if !ok {
		return "", false, unknownCoordinate(line, "artifactId", rawArtifact)
	}
	if !groupOK {
		return "", false, unknownCoordinate(line, "groupId", rawGroup)
	}
	return group + ":" + artifact, true, nil
}

// version is the version element k as found: expanded, or as written and
// not literal when errata cannot vouch for it or held says another
// declaration may take its place; a range when it starts with a bracket or
// a parenthesis.
func (p *pomFile) version(k int32, section string, held bool) found {
	raw := p.doc.Content(k)
	v, ok := p.expand(raw)
	f := found{text: v, section: section, role: Resolved, line: int(p.doc.Elems[k].Line), notLiteral: !ok || held}
	if f.notLiteral {
		f.text, f.asWritten = raw, true
	}
	if strings.HasPrefix(f.text, "[") || strings.HasPrefix(f.text, "(") {
		f.role = Range
	}
	return f
}

// unknownCoordinate refuses a dependency whose field errata cannot
// expand.
func unknownCoordinate(line int, field, raw string) error {
	return core.LineError(line, "the %s of the dependency, %s, is not known before Maven runs, so errata cannot tell which package it is", field, core.Quote(raw))
}

// lookup is the value the file gives ${name}, and whether errata can vouch
// for it: not for a name the file does not set, one a profile may set, one
// Maven takes from elsewhere over the POM's, or a name that holds an
// expression.
func (p *pomFile) lookup(name string) (string, bool) {
	v, ok := p.props[name]
	return v, ok && !strings.ContainsAny(name, "${") && !p.byProfile[name] && !slices.Contains(pomUnknown, name)
}

// pomUnknown are the names whose value Maven takes from elsewhere over the
// POM's properties: the project's directory and the build's time, which
// its own value sources give first, and the CI friendly versions, which
// the command line gives.
var pomUnknown = []string{
	"basedir", "baseUri", "project.basedir", "project.baseUri", "pom.basedir", "pom.baseUri",
	"maven.build.timestamp", "build.timestamp", "revision", "sha1", "changelist",
}

// maxDepth bounds how many expressions deep one value resolves through
// others; a property that refers to itself reaches it.
const maxDepth = 100

// expand is s with its ${...} expanded from the file, and whether errata
// can vouch for it: false when it reads a name the file does not set or a
// profile may set, or holds a form Maven reads otherwise.
func (p *pomFile) expand(s string) (string, bool) { return p.expandAt(s, 0) }

// expandAt is expand at depth expressions deep. It writes left to right
// and never reads again what a value wrote, as Maven's interpolator moves
// past it: $ from one property and {b} after it stay ${b}.
func (p *pomFile) expandAt(s string, depth int) (string, bool) {
	raw := s
	var b strings.Builder
	for {
		before, after, found := strings.Cut(s, "${")
		if !found {
			b.WriteString(s)
			return b.String(), true
		}
		name, tail, closed := strings.Cut(after, "}")
		if !closed || strings.Contains(before, `\`) {
			return raw, false
		}
		v, ok := p.value(name, depth+1)
		if b.WriteString(before + v); !ok || b.Len() > int(p.rd.src.Limit) {
			return raw, false
		}
		s = tail
	}
}

// value is ${name}'s value, itself expanded, worked out once per name.
// The memo saves time alone and changes no value: without it the depth
// bound and max_bytes still end an expansion that refers back on itself.
func (p *pomFile) value(name string, depth int) (string, bool) {
	if e, ok := p.memo[name]; ok {
		return e.s, e.ok
	}
	v, ok := p.lookup(name)
	if !ok || depth > maxDepth {
		return "", false
	}
	v, ok = p.expandAt(v, depth)
	p.memo[name] = expansion{v, ok}
	return v, ok
}

// artifact is a dependency's artifact as the reader groups declarations:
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

// artifactOf is d's artifact, expanded from the file.
func (p *pomFile) artifactOf(d int32) artifact {
	g, gOK := p.expand(p.field(d, "groupId"))
	a, aOK := p.expand(p.field(d, "artifactId"))
	k, ok := p.listKey("dependencies", d)
	return newArtifact(a, g+":"+a, k, aOK, gOK, ok)
}

// writtenArtifact is d's artifact from its text as written, which a
// parent's declaration is compared by: errata does not know a field that
// holds ${, since the child's properties come first in the expansion.
func (p *pomFile) writtenArtifact(d int32) artifact {
	f := p.written(d)
	ga := f[0] + ":" + f[1]
	full := ga + ":" + f[2]
	if f[3] != "" {
		full += ":" + f[3]
	}
	known := func(s string) bool { return !strings.Contains(s, "${") }
	return newArtifact(f[1], ga, full, known(f[1]), known(f[0]), known(full))
}

// mayBe says whether x and y may name one artifact: their keys agree at
// the deepest level both are known to.
func (x artifact) mayBe(y artifact) bool {
	l := min(x.known, y.known)
	return x.key(l) == y.key(l)
}

// written is d's groupId, artifactId, type and classifier as written, the
// type jar when left out.
func (p *pomFile) written(d int32) [4]string {
	t, ok := p.textAt(d, "type")
	if !ok {
		t = "jar"
	}
	return [4]string{p.field(d, "groupId"), p.field(d, "artifactId"), t, p.field(d, "classifier")}
}

// mergeKey is d's key as Maven merges a parent's dependency into its
// child's: the fields as written, :classifier when d writes one, an empty
// one too.
func (p *pomFile) mergeKey(d int32) string {
	f := p.written(d)
	k := f[0] + ":" + f[1] + ":" + f[2]
	if _, ok := p.textAt(d, "classifier"); ok {
		k += ":" + f[3]
	}
	return k
}

// maxParents is how many parents deep errata follows a chain. Maven sets
// no bound; a deeper chain is refused.
const maxParents = 32

// inherited says whether a parent declares d's artifact under another
// key: Maven merges a parent's dependency of d's key into d, which keeps
// d's version, and keeps one of another key beside d, in the parent's
// dependencies or a profile's. A parent errata cannot read is refused,
// since it might.
func (p *pomFile) inherited(d int32) (bool, error) {
	chain, err := p.ancestors()
	if err != nil {
		return false, core.LineError(int(p.doc.Elems[d].Line), "Maven may build this dependency with a version a parent declares, and %v", err)
	}
	a, key := p.artifactOf(d), p.mergeKey(d)
	for _, up := range chain {
		for _, l := range append([]int32{up.at(0, "dependencies")}, up.profileLists()...) {
			for _, e := range up.kids(l, "dependency") {
				if up.mergeKey(e) != key && up.writtenArtifact(e).mayBe(a) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// profileLists is the dependencies of each profile of the POM.
func (p *pomFile) profileLists() []int32 {
	var out []int32
	for _, prof := range p.kids(p.at(0, "profiles"), "profile") {
		out = append(out, p.at(prof, "dependencies"))
	}
	return out
}

// ancestors is p's parents, nearest first, read once.
func (p *pomFile) ancestors() ([]*pomFile, error) {
	if !p.parentsRead {
		p.parentsRead = true
		p.parents, p.parentsErr = p.climb()
	}
	return p.parents, p.parentsErr
}

// climb reads p's parents up to one with no parent element, refusing a
// cycle, which Maven refuses, and a chain deeper than maxParents.
func (p *pomFile) climb() ([]*pomFile, error) {
	var out []*pomFile
	seen := map[string]bool{p.file: true}
	for at := p; ; {
		next, err := at.parent()
		switch {
		case err != nil || next == nil:
			return out, err
		case seen[next.file]:
			return nil, fmt.Errorf("the parents of %s come back to %s, and Maven refuses a cycle of parents", p.file, next.file)
		case len(out) == maxParents:
			return nil, fmt.Errorf("the parents of %s go more than %d deep, the most errata follows", p.file, maxParents)
		}
		seen[next.file] = true
		out, at = append(out, next), next
	}
}

// parent is the POM p's parent element names, as Maven 3.9 reads a parent
// in the repository: at relativePath, ../pom.xml when it is left out, the
// pom.xml in it when it names a directory, with the coordinates the
// element names and packaging pom; nil when p has no parent element.
// Where Maven would read the parent from a repository instead, the error
// says why.
func (p *pomFile) parent() (*pomFile, error) {
	el := p.at(0, "parent")
	if el < 0 {
		return nil, nil //nolint:nilnil // a POM with no parent element
	}
	gav := p.field(el, "groupId") + ":" + p.field(el, "artifactId") + ":" + p.field(el, "version")
	rel, set := p.textAt(el, "relativePath")
	if !set {
		rel = "../pom.xml"
	}
	switch {
	case rel == "":
		return nil, fmt.Errorf("the parent %s of %s has an empty relativePath, so Maven reads it from a repository, which errata does not", gav, p.file)
	case strings.ContainsAny(p.field(el, "version"), "[("):
		return nil, fmt.Errorf("the parent %s of %s names a version range, which errata does not hold the POM at its relativePath to", gav, p.file)
	}
	cand, err := p.rd.repo.pomAt(p.rd, path.Join(path.Dir(p.file), strings.ReplaceAll(rel, `\`, "/")))
	if err != nil {
		return nil, fmt.Errorf("the parent %s of %s, at %s: %w", gav, p.file, rel, err)
	}
	return cand, p.isParent(cand, gav)
}

// isParent refuses cand as the parent p's parent element names, gav,
// unless its own coordinates, its parent element's groupId and version
// when it writes none, are gav as written, as Maven compares them, and
// its packaging is pom.
func (p *pomFile) isParent(cand *pomFile, gav string) error {
	got := cand.own("groupId") + ":" + cand.field(0, "artifactId") + ":" + cand.own("version")
	pack, ok := cand.textAt(0, "packaging")
	switch {
	case got != gav:
		return fmt.Errorf("the parent element of %s names %s, and %s is %s, so Maven reads the parent from a repository, which errata does not", p.file, gav, cand.file, got)
	case !ok:
		pack = "jar"
	}
	if pack != "pom" {
		return fmt.Errorf("the parent %s of %s has packaging %s, and Maven takes only pom for a parent", cand.file, p.file, pack)
	}
	return nil
}

// own is the groupId or version p gives itself: its own element's, or its
// parent element's.
func (p *pomFile) own(field string) string {
	if v, ok := p.textAt(0, field); ok {
		return v
	}
	return p.field(p.at(0, "parent"), field)
}

// pomAt is the POM at file in the tree, read once a run, or the pom.xml in
// it when file is a directory. A file that is not there is the error of a
// parent Maven reads from a repository.
func (t *repo) pomAt(rd *reading, file string) (*pomFile, error) {
	if _, err := core.CheckSource("dependency", file, 0); err != nil {
		return nil, errors.New("outside the repository, so Maven reads it from there or a repository, and errata reads neither")
	}
	if p, ok := t.cached(file); ok {
		return p, nil
	}
	data, err := t.read(file)
	if errors.Is(err, core.ErrDirectory) {
		file = path.Join(file, "pom.xml")
		data, err = t.read(file)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errors.New("is not in the repository, so Maven reads it from a repository, which errata does not")
	case err != nil:
		return nil, err
	}
	p, err := parsePom(rd, file, data)
	if err != nil {
		return nil, fmt.Errorf("%s does not read: %w", file, err)
	}
	t.poms[file] = p
	return p, nil
}

// cached is the POM at file when the run read it already, as itself or as
// the pom.xml in it.
func (t *repo) cached(file string) (*pomFile, bool) {
	if t == nil {
		return nil, false
	}
	if p, ok := t.poms[file]; ok {
		return p, true
	}
	p, ok := t.poms[path.Join(file, "pom.xml")]
	return p, ok
}
