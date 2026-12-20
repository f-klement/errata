package msbuild

import (
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in files: for each project among them, in
// the files' order, the property's final value or the package's versions,
// each at the line that set it, which may be in a file the project
// imports. Each value's condition names its project. The other files are
// the ones a project may import. A file that does not parse is an error
// naming it.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, error) {
	fs, err := newFileSet(files, maxBytes)
	if err != nil {
		return nil, err
	}
	fs.listed = s.listed
	projects, err := evaluate(fs)
	if err != nil {
		return nil, err
	}
	if len(projects) == 0 && len(files) > 0 {
		return nil, fmt.Errorf("%s holds no project, a file whose extension ends in proj, such as src/App/App.csproj; the kind reads the .props and .targets files a project imports", filesText(files))
	}
	wide := wideAny(projects)
	out := []wire.Value{}
	for _, p := range projects {
		p.strays(wide)
		vs, err := s.values(p)
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}

// evaluate runs each project among the set's files, in the request's
// order. A project after the first file that the entry's imports name is a
// file to import, which errata sent for that search alone, and not run.
func evaluate(fs *fileSet) ([]*project, error) {
	var projects []*project
	for i, name := range fs.files.Names() {
		if !fs.runs(i, name) {
			continue
		}
		p := newProject(fs, name)
		if err := p.run(); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, nil
}

// runs reports whether f, the request's file i, is a project to run: a
// project that is the entry's own, the first file, or one imports does not
// name.
func (fs *fileSet) runs(i int, f string) bool {
	return isProject(f) && (i == 0 || !fs.listed(f))
}

// wideAny reports whether some project's file name, from which {file}
// makes names, is not ASCII alone (strays).
func wideAny(projects []*project) bool {
	for _, p := range projects {
		if !ascii(path.Base(p.path)) {
			return true
		}
	}
	return false
}

// isProject reports whether file is a project MSBuild builds, one whose
// extension ends in proj: .csproj, .fsproj, .vbproj, .proj and the like.
func isProject(file string) bool {
	return strings.HasSuffix(strings.ToLower(path.Ext(file)), "proj")
}

// values are the values s selects in the evaluated project p.
func (s spec) values(p *project) ([]wire.Value, error) {
	if s.property != "" {
		return p.propertyValue(s.property)
	}
	vs, err := p.versions(s.pkg)
	if err != nil || p.err != nil {
		return nil, first2(p.err, err)
	}
	out := make([]wire.Value, 0, len(vs))
	for _, v := range vs {
		out = append(out, p.value(v))
	}
	return out, nil
}

// first2 is the first error that is not nil.
func first2(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// propertyValue is the final value of the property name, none when no file
// of the entry sets it, or an error when an SDK or an import errata cannot
// read may, or when NuGet.props set it.
func (p *project) propertyValue(name string) ([]wire.Value, error) {
	v, ok := p.props[lower(name)]
	switch {
	case ok && v.file == "":
		return nil, fmt.Errorf("%s: NuGet.props sets $(%s) where it imports Directory.Packages.props, in no file of the entry", p.path, v.name)
	case ok:
		return []wire.Value{p.value(v)}, nil
	case len(p.toolset) > 0 || p.opaque != "" || p.global != "":
		return nil, fmt.Errorf("%s: %s", p.path, p.unset(name))
	}
	return nil, nil
}

// value is v as a reply writes it: not literal when errata cannot vouch
// for it, or when a response file may override it.
func (p *project) value(v *pval) wire.Value {
	text, key, cond := v.text, v.name, "project "+p.path
	return wire.Value{Text: &text, File: v.file, Line: v.line, NotLiteral: v.why != "" || p.global != "", Key: &key, Condition: &cond}
}

// strays notes the first file of the request whose name the kind cannot
// place (placed), so no value is literal. errata sent it because a search
// matched it under fold, which folds case and Unicode's normalisation as
// macOS's and Windows' file systems do, and MSBuild may read it there as
// the file the search names; the kind folds by case alone. A file a project
// imports by its own Import is no exception: where the file system folds,
// MSBuild reads it a second time as the file the search names, or instead
// of a farther one. A file the kind does not place, whose names a fold may
// change are ASCII alone (asciiWhereFolded), folds to no name of ASCII
// alone the searches hold. Such a file is a stray only where a project's file
// name, wide, is not ASCII, from which {file} makes a name, and only in a
// shape a name made from {file} takes (fileShaped): STRASSE.csproj.user
// folds to Straße.csproj's .user file, and an i.props that Café/Café.csproj
// imports folds to no name the searches hold.
func (p *project) strays(wide bool) {
	for _, f := range p.fs.files.Names() {
		if !p.fs.placed(f) && (!asciiWhereFolded(f) || wide && fileShaped(f)) {
			p.global = first(p.global, "errata sent "+f+", which the plugin's search matched as another spelling of a file MSBuild reads where the file system ignores case or normalisation, and the kind cannot tell which")
			return
		}
	}
}

// asciiWhereFolded reports whether the names of f that errata's fold may
// change are ASCII alone. The directories of a search are exact, so a fold
// changes only the last name, and the name of the directory searched's obj
// arm takes the file from: a file in ob\u200cj is a stray, and one in Café
// is not for that.
func asciiWhereFolded(f string) bool {
	dir := lower(path.Base(path.Dir(f)))
	return ascii(path.Base(f)) && (ascii(dir) || asciiOnly(dir) != "obj")
}

// fileShaped reports whether f, a name of ASCII alone, has the shape of
// a name the searches make from {file}: one that ends in .user, or one in
// a directory named obj, in any ASCII case.
func fileShaped(f string) bool {
	return strings.HasSuffix(lower(f), ".user") || lower(path.Base(path.Dir(f))) == "obj"
}

// placed reports whether the kind reads f by its name, in any case as
// strings.ToLower folds it: a project, a file of implicitNames or
// MSBuild.rsp, or a project's .user or extension file; or whether the
// entry's imports name f, by its own bytes, where no folded search looks
// (searched).
func (fs *fileSet) placed(f string) bool {
	return isProject(f) || implicitName(strings.ToLower(path.Base(f))) || fs.userFile(f) || fs.extensionFile(f) || fs.listed(f) && !fs.searched(f)
}

// searched reports whether f lies where a folded search may have sent it:
// in the directory of a project the plugin runs or one above it, or in a
// directory beside such a project whose name errata's fold may match to obj. There a file imports
// names may also be another spelling of a file MSBuild reads, so the stray
// rule decides. The test errs toward a stray, which costs a value its
// literal state and never gives a wrong one: it ignores the case of ASCII
// letters, and drops every byte outside ASCII from the name it matches to
// obj, as errata's fold drops the code points HFS+ ignores.
func (fs *fileSet) searched(f string) bool {
	dir := lower(path.Dir(f))
	for i, q := range fs.files.Names() {
		at := lower(path.Dir(q))
		if fs.runs(i, q) && (onChain(dir, at) || path.Dir(dir) == at && asciiOnly(path.Base(dir)) == "obj") {
			return true
		}
	}
	return false
}

// asciiOnly is s without its bytes outside ASCII.
func asciiOnly(s string) string {
	b := make([]byte, 0, len(s))
	for i := range len(s) {
		if s[i] < 0x80 {
			b = append(b, s[i])
		}
	}
	return string(b)
}

// implicitName reports whether name, in lower case, is one of
// implicitNames or MSBuild.rsp.
func implicitName(name string) bool {
	for _, n := range implicitNames {
		if strings.ToLower(n) == name {
			return true
		}
	}
	return name == "msbuild.rsp"
}

// userFile reports whether f is a project of the set's path with .user
// after it.
func (fs *fileSet) userFile(f string) bool {
	stem, ok := strings.CutSuffix(strings.ToLower(f), ".user")
	return ok && fs.project(stem)
}

// extensionFile reports whether f lies in a directory obj beside a project
// of the set and is that project's name, a dot, anything, and .props or
// .targets, as extensionFiles matches it.
func (fs *fileSet) extensionFile(f string) bool {
	dir, name := path.Split(f)
	if !asciiFold(path.Base(dir), "obj") {
		return false
	}
	for i := range len(name) {
		stem := path.Join(path.Dir(path.Clean(dir)), name[:i])
		if name[i] == '.' && fs.project(strings.ToLower(stem)) &&
			(extensionName(name, path.Base(stem), ".props") || extensionName(name, path.Base(stem), ".targets")) {
			return true
		}
	}
	return false
}

// project reports whether the set holds a project whose path is l in
// lower case.
func (fs *fileSet) project(l string) bool {
	f, ok := fs.files.Fold(l)
	return ok && isProject(f.Path)
}
