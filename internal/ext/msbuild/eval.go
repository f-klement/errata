package msbuild

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// pval is a property's value at one point of an evaluation: its name as
// the file wrote it, its text, where it was set, and why errata cannot
// vouch for it, "" for a literal value. A value that is not literal holds
// the text as the file wrote it.
type pval struct {
	name, text, file string
	line             int
	why              string
}

// group is an ItemGroup met in the first pass, which the items pass reads
// with the properties' final values, as MSBuild does, and the reason it may
// not apply, such as an import's condition errata cannot decide.
type group struct {
	n           *node
	file, maybe string
}

// project is the evaluation of one project file, as MSBuild's first pass
// reads properties and imports in order, without running MSBuild.
type project struct {
	fs    *fileSet
	path  string
	props map[string]*pval // by name in lower case: MSBuild ignores case
	// toolset names what may set a property no file of the entry sets:
	// each SDK and import of MSBuild's own files, outside the repository,
	// which the kind takes to set a property only where the files leave
	// it unset, except the ones rewritten lists.
	toolset []string
	// opaque is the first import errata could not read, which may set any
	// property, "" while there is none.
	opaque string
	// global is why no value is literal and no absence known: the response
	// file MSBuild reads before it evaluates the project, whose switches may
	// set global properties, which override every file's value, or a file
	// errata sent that the kind cannot place (strays); "" while there is
	// none.
	global   string
	imported map[string]bool
	items    []group
	// untracked is why every package item may differ from what the items
	// pass reads: an ItemDefinitionGroup gives one metadata, or a Target
	// changes one when it runs; "" when nothing does.
	untracked           string
	propsDone, tgtsDone bool
	err                 error
}

// newProject is the evaluation of the project at path among fs's files.
func newProject(fs *fileSet, path string) *project {
	return &project{fs: fs, path: path, props: map[string]*pval{}, imported: map[string]bool{}}
}

// run evaluates the project: its SDKs' props, and with them
// Directory.Build.props and Directory.Packages.props, then its own
// elements, then its SDKs' targets, and with them Directory.Build.targets.
func (p *project) run() error {
	root, err := p.fs.doc(p.path)
	if err != nil {
		return err
	}
	p.imported[p.path] = true
	p.responses()
	sdks := sdksOf(root)
	for _, s := range sdks {
		p.toolset = append(p.toolset, "the SDK "+strconv.Quote(s))
	}
	if len(sdks) > 0 {
		p.implicitProps("")
	}
	p.body(p.path, root.kids, "")
	if len(sdks) > 0 {
		p.implicitTargets("")
	}
	return p.err
}

// sdksOf are the SDKs a project names, in its Sdk attribute, each of them
// split at ;, and in its Sdk elements, which MSBuild imports around the
// project wherever they stand.
func sdksOf(root *node) []string {
	var out []string
	if a, ok := root.get("Sdk"); ok {
		out = appendList(out, a.value)
	}
	for _, k := range root.kids {
		if a, ok := k.get("Name"); ok && k.name == "Sdk" {
			out = appendList(out, a.value)
		}
	}
	return out
}

// appendList appends to out each item of the ;-separated list s, trimmed,
// leaving out the empty ones.
func appendList(out []string, s string) []string {
	for _, item := range strings.Split(s, ";") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// body evaluates the elements kids of file in order. maybe is why they may
// not apply, "" when they do.
func (p *project) body(file string, kids []*node, maybe string) {
	for _, k := range kids {
		if p.err != nil || !p.visit() {
			return
		}
		p.element(file, k, maybe)
	}
}

// visit spends one of the visits the request allows, and records the
// error once they are spent.
func (p *project) visit() bool {
	if p.fs.visits--; p.fs.visits < 0 {
		p.err = fmt.Errorf("%s: evaluating the projects visits more than %d elements, one for each byte of max_bytes; set max_bytes higher", p.path, p.fs.maxBytes)
		return false
	}
	return true
}

// element evaluates one element of a project's top, a When's or an
// Otherwise's. A Target's properties and items are set when it runs, not
// when MSBuild evaluates the project, so it is passed over, except that
// package items it changes leave every version not literal.
func (p *project) element(file string, n *node, maybe string) {
	switch n.name {
	case "PropertyGroup":
		if maybe, ok := p.when(file, n, maybe); ok {
			p.properties(file, n.kids, maybe)
		}
	case "ItemGroup":
		p.items = append(p.items, group{n: n, file: file, maybe: maybe})
	case "ItemDefinitionGroup", "Target":
		p.untrack(file, n)
	case "Import":
		p.importElement(file, n, maybe)
	case "ImportGroup":
		if maybe, ok := p.when(file, n, maybe); ok {
			p.body(file, n.kids, maybe)
		}
	case "Choose":
		p.choose(file, n, maybe)
	}
}

// properties sets each property of a PropertyGroup in order.
func (p *project) properties(file string, kids []*node, maybe string) {
	for _, k := range kids {
		if p.err != nil || !p.visit() {
			return
		}
		p.property(file, k, maybe)
	}
}

// property sets the property n, unless its condition is false. A value
// MSBuild reads as XML is not literal.
func (p *project) property(file string, n *node, maybe string) {
	maybe, ok := p.when(file, n, maybe)
	if !ok {
		return
	}
	text, why := n.text, "the element holds an element, a comment or more than one run of text, whose value MSBuild reads as XML"
	if n.plain {
		text, why = p.expand(n.text, file)
	}
	p.props[lower(n.name)] = &pval{name: n.name, text: text, file: file, line: n.line, why: first(maybe, why)}
}

// when decides n's condition. It reports false when the condition is false,
// so n does not apply; else it returns why n may not apply: maybe, or the
// condition when errata cannot decide it.
func (p *project) when(file string, n *node, maybe string) (string, bool) {
	t := p.decide(file, n)
	if t.v == isFalse {
		return "", false
	}
	return first(maybe, t.why), true
}

// decide is n's condition, true when it has none.
func (p *project) decide(file string, n *node) tri {
	a, ok := n.get("Condition")
	if !ok {
		return tri{v: isTrue}
	}
	return p.condition(file, a)
}

// choose evaluates the first When whose condition is true, or the
// Otherwise when none is. A When errata cannot decide may be the one, or
// may not, so it and every branch after it apply only maybe.
func (p *project) choose(file string, n *node, maybe string) {
	for _, k := range n.kids {
		switch k.name {
		case "Otherwise":
			p.body(file, k.kids, maybe)
			return
		case "When":
			t := p.decide(file, k)
			if t.v == isFalse {
				continue
			}
			maybe = first(maybe, t.why)
			p.body(file, k.kids, maybe)
			if t.v == isTrue {
				return
			}
		}
	}
}

// untrack notes an element that changes package items where the items
// pass does not look: an ItemDefinitionGroup, whose metadata errata does
// not apply, or a Target, whose ItemGroups change items when it runs, such
// as one that runs before NuGet's CollectPackageReferences. Every version
// is then not literal.
func (p *project) untrack(file string, n *node) {
	groups, why := []*node{n}, "the ItemDefinitionGroup's %s at %s:%d gives every such item metadata, which errata does not apply"
	if n.name == "Target" {
		groups, why = n.kids, "the %s at %s:%d, in a Target, changes package items when the Target runs, which errata does not see"
	}
	for _, g := range groups {
		if g != n && g.name != "ItemGroup" {
			continue
		}
		for _, k := range g.kids {
			if _, ok := packageItem(k.name); ok && p.untracked == "" {
				p.untracked = fmt.Sprintf(why, k.name, file, k.line)
			}
		}
	}
}

// makeOpaque notes an import errata cannot read, why: it may set any
// property, so every value set before it is no longer literal.
func (p *project) makeOpaque(why string) {
	if p.opaque == "" {
		p.opaque = why
	}
	for _, v := range p.props {
		v.why = first(v.why, why)
	}
}

// fileSet is the files of one request, each parsed once, and what the
// evaluations of its projects may still spend.
type fileSet struct {
	data     map[string][]byte
	paths    []string          // the paths in the request's order
	folded   map[string]string // each path in lower case, to the path
	docs     map[string]*node
	listed   func(string) bool // whether the entry's imports name a path (spec.listed)
	maxBytes int64
	visits   int64 // the elements the evaluations may still visit
	bytes    int64 // the bytes their values may still hold
}

// newFileSet is the set of files, bounded by maxBytes, or an error for a
// path that starts at /: errata sends each path from the top of the
// repository, and the search upward for an implicit import ends at its
// top, ".", which such a path never reaches.
func newFileSet(files []wire.File, maxBytes int64) (*fileSet, error) {
	fs := &fileSet{data: map[string][]byte{}, folded: map[string]string{}, docs: map[string]*node{}, listed: func(string) bool { return false }, maxBytes: maxBytes, visits: maxBytes, bytes: maxBytes}
	for _, f := range files {
		if strings.HasPrefix(f.Path, "/") {
			return nil, fmt.Errorf("%s: an absolute path, and errata sends each file's path from the top of the repository", f.Path)
		}
		fs.data[f.Path] = f.Data
		fs.paths = append(fs.paths, f.Path)
		fs.folded[strings.ToLower(f.Path)] = f.Path
	}
	return fs, nil
}

// doc is the root of the file at path, parsed once.
func (fs *fileSet) doc(path string) (*node, error) {
	if d, ok := fs.docs[path]; ok {
		return d, nil
	}
	d, err := parseFile(path, fs.data[path], fs.maxBytes)
	if err != nil {
		return nil, err
	}
	fs.docs[path] = d
	return d, nil
}

// above is the file name in dir or the nearest directory above it, as
// MSBuild's GetDirectoryNameOfFileAbove finds it, or "" when no file of the
// set is. A file of that name in another case is one MSBuild finds on a
// file system that ignores case and not on one that keeps it, so it is
// returned as other.
func (fs *fileSet) above(dir, name string) (string, string) {
	for {
		if f, other := fs.at(path.Join(dir, name)); f != "" || other != "" {
			return f, other
		}
		if dir == "." {
			return "", ""
		}
		dir = path.Dir(dir)
	}
}

// at is f when the set holds it, or else the file of the set whose path
// differs from f's in case alone, as other; "" for each it does not hold.
func (fs *fileSet) at(f string) (string, string) {
	if _, ok := fs.data[f]; ok {
		return f, ""
	}
	return "", fs.folded[strings.ToLower(f)]
}

// extensionFiles are the files of the set that MSBuild's import of
// obj/<project's name>.*<ext> beside project finds, in the order it
// imports them, or why errata cannot tell which: a directory whose name
// differs from obj/'s in case alone, which MSBuild reads where the file
// system ignores case, a name outside ASCII, whose order errata does not
// compute, or two names that differ in case alone, whose order MSBuild
// leaves to the file system.
func (fs *fileSet) extensionFiles(project, ext string) ([]string, string) {
	dir := path.Join(path.Dir(project), "obj")
	var out []string
	for _, f := range fs.paths {
		d, name := path.Split(f)
		if !asciiFold(d, dir+"/") || !extensionName(name, path.Base(project), ext) {
			continue
		}
		if why := oddExtension(d, dir, name); why != "" {
			return nil, f + why
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(upper(a), upper(b)) })
	for i := 1; i < len(out); i++ {
		if upper(out[i]) == upper(out[i-1]) {
			return nil, out[i-1] + " and " + out[i] + " differ in case alone, and MSBuild imports them in the order the file system lists them"
		}
	}
	return out, ""
}

// extensionName reports whether name is project, a dot, anything, and
// ext, in any case, as the wildcard of an extension import matches. A name
// outside ASCII that matches is then refused, so the match folds Unicode
// too.
func extensionName(name, project, ext string) bool {
	l, head, tail := strings.ToLower(name), strings.ToLower(project)+".", strings.ToLower(ext)
	return len(l) >= len(head)+len(tail) && strings.HasPrefix(l, head) && strings.HasSuffix(l, tail)
}

// oddExtension is why errata cannot place the extension file name, found
// in the directory d, which matches dir in any case: d differs from it in
// case alone, or name holds a byte outside ASCII.
func oddExtension(d, dir, name string) string {
	switch {
	case d != dir+"/":
		return " lies in a directory whose name differs from " + dir + " in case alone, which MSBuild reads where the file system ignores case"
	case !ascii(name):
		return " has a name outside ASCII, whose place in MSBuild's order errata does not compute"
	}
	return ""
}

// upper is s with each ASCII letter in upper case, as .NET's ordinal
// comparison ignoring case compares them: so _ sorts after every letter.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// lower is s with each ASCII letter in lower case, as MSBuild compares the
// names of properties. A letter outside ASCII is kept, so two names that
// differ in one never meet, and errata then reads a property as unset
// rather than as another.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// first is the first reason that is not "".
func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// packageItems are the item types whose versions the kind reads.
var packageItems = []string{"PackageReference", "PackageVersion", "GlobalPackageReference"}

// packageItem is the item type of packageItems that name names, in any
// case, as MSBuild keys item types (LazyItemEvaluator.cs:44 and
// ItemDictionary.cs:48, MSBuild v18.12.2), and whether it names one.
func packageItem(name string) (string, bool) {
	for _, t := range packageItems {
		if asciiFold(name, t) {
			return t, true
		}
	}
	return "", false
}
