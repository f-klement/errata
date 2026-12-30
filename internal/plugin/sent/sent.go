// Package sent is the index of the files errata sent a plugin in one
// request: each file by its clean name, the one rule by which a plugin
// names a file another file reads, and what a lookup finds. A path that
// leaves the repository is refused, since errata never reads one. A path
// the request does not hold is not sent: the entry did not send it, so
// whether the repository holds it only errata could say, and a plugin
// that needs it reads its value as unknown, or not literal, never as the
// value of a file that is not there (ADR 0030). The one exception is a
// path a plugin's search names: errata sends every searched file that
// exists, so for those not sent is not there. A path a search looked in
// as a directory and found to be none, such as a file, a request of
// protocol 7 names in not_dirs, and Request holds it: a tool fails on a
// path through it, rather than finding nothing there. A name of a
// search's dirs that is a directory a request of protocol 8 names in
// dirs, and Request holds that too.
//
// Like wire and serve, it imports nothing of errata's but wire, and from
// the standard library only packages that open no file, start no program
// and use no network, so a plugin that imports it stays inside
// plugin-is-offline (ADR 0024).
package sent

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Files is the files of one request by their clean names.
type Files struct {
	byName map[string]wire.File
	folded map[string]string // each name in lower case, to the name
	names  []string          // the names in the request's order
	// notDirs are the request's not_dirs, and foldedNotDirs each of them
	// in lower case, to it.
	notDirs       map[string]bool
	foldedNotDirs map[string]string
	// dirs are the request's dirs.
	dirs map[string]bool
}

// Request is the files of req by their clean names, as Index has them,
// with the paths its not_dirs names, which NotDir and FoldNotDir find,
// and the paths its dirs names, which Dir finds.
func Request(req wire.ExtractRequest) (*Files, error) {
	x, err := Index(req.Files)
	if err != nil {
		return nil, err
	}
	for _, p := range req.NotDirs {
		name := path.Clean(p)
		x.notDirs[name] = true
		x.foldedNotDirs[strings.ToLower(name)] = name
	}
	for _, p := range req.Dirs {
		x.dirs[path.Clean(p)] = true
	}
	return x, nil
}

// Index is files by their clean names, as path.Clean writes them, which
// is how errata names each file it sends. It refuses a path that starts
// at /, since errata sends each path from the top of the repository and
// a walk upward from such a path never reaches it, and two paths that
// clean to one name, since a lookup could not tell which of them a file
// reads. errata sends neither.
func Index(files []wire.File) (*Files, error) {
	x := &Files{byName: make(map[string]wire.File, len(files)), folded: make(map[string]string, len(files)), names: make([]string, 0, len(files)),
		notDirs: map[string]bool{}, foldedNotDirs: map[string]string{}, dirs: map[string]bool{}}
	for _, f := range files {
		if strings.HasPrefix(f.Path, "/") {
			return nil, fmt.Errorf("%s: an absolute path, and errata sends each file's path from the top of the repository", f.Path)
		}
		name := path.Clean(f.Path)
		if g, ok := x.byName[name]; ok {
			return nil, fmt.Errorf("%s and %s name one file, %s, and errata sends each file once", g.Path, f.Path, name)
		}
		x.byName[name] = f
		x.folded[strings.ToLower(name)] = name
		x.names = append(x.names, name)
	}
	return x, nil
}

// Names are the clean names of the files, in the request's order, in a
// slice of the caller's own: changing it changes no lookup.
func (x *Files) Names() []string { return append([]string(nil), x.names...) }

// File is the file sent under name, in any spelling path.Clean makes
// name of, and whether the request holds it. The file keeps the path it
// was sent under.
func (x *Files) File(name string) (wire.File, bool) {
	f, ok := x.byName[path.Clean(name)]
	return f, ok
}

// Has reports whether the request holds the file name, as File finds it.
func (x *Files) Has(name string) bool {
	_, ok := x.File(name)
	return ok
}

// Fold is the file sent under name, or else the one whose name differs
// from name's in case alone, as strings.ToLower folds it: the file a tool
// opens on a file system that ignores case. Of two names that differ from
// name's in case alone, the later one in the request is the one.
func (x *Files) Fold(name string) (wire.File, bool) {
	if f, ok := x.File(name); ok {
		return f, true
	}
	if n, ok := x.folded[strings.ToLower(path.Clean(name))]; ok {
		return x.byName[n], true
	}
	return wire.File{}, false
}

// NotDir reports whether a search looked in name as a directory and found
// it to be none: the request's not_dirs names it, in any spelling
// path.Clean makes of it. A tool fails on a path through it.
func (x *Files) NotDir(name string) bool { return x.notDirs[path.Clean(name)] }

// Dir reports whether a search's dirs named name and found it to be a
// directory: the request's dirs names it, in any spelling path.Clean
// makes of it. A name a search's dirs hold that the request's dirs lack
// is no directory: errata reports every one that is.
func (x *Files) Dir(name string) bool { return x.dirs[path.Clean(name)] }

// FoldNotDir is the path of the request's not_dirs that is name, or else
// differs from it in case alone, as strings.ToLower folds it, and whether
// there is one: the path a tool meets on a file system that ignores case.
// Of two that differ from name's in case alone, the later one in not_dirs
// is the one.
func (x *Files) FoldNotDir(name string) (string, bool) {
	name = path.Clean(name)
	if x.notDirs[name] {
		return name, true
	}
	n, ok := x.foldedNotDirs[strings.ToLower(name)]
	return n, ok
}

// Resolve is the file a path written in a file of the directory dir
// names, relative to dir: an *Outside error for a path that leaves the
// repository, and a *NotSent error for one the request does not hold.
func (x *Files) Resolve(dir, written string) (wire.File, error) {
	name, err := Name(dir, written)
	if err != nil {
		return wire.File{}, err
	}
	f, ok := x.byName[name]
	if !ok {
		return wire.File{}, &NotSent{Name: name}
	}
	return f, nil
}

// Name is the clean name of written, a path relative to dir, the
// directory of the file that writes it, or an *Outside error when it
// leaves the repository: when it starts at /, or its .. names climb
// above the top. dir is a clean name, or "" or "." for the top.
func Name(dir, written string) (string, error) {
	name := path.Join(dir, written)
	if strings.HasPrefix(written, "/") || name == ".." || strings.HasPrefix(name, "../") {
		return "", &Outside{Path: written}
	}
	return name, nil
}

// Up is dir and each directory above it, nearest first, up to the top,
// ".", which ends it: the directories a tool that walks upward looks in.
// A dir that starts at / ends at /, which Index keeps every file's path
// from reaching.
func Up(dir string) []string {
	dir = path.Clean(dir)
	out := []string{dir}
	for dir != "." && dir != "/" {
		dir = path.Dir(dir)
		out = append(out, dir)
	}
	return out
}

// Outside is the error of a path that leaves the repository, which errata
// never reads.
type Outside struct {
	Path string // as the file writes it
}

func (e *Outside) Error() string {
	return "the path " + strconv.Quote(e.Path) + " names a file outside the repository, which errata never reads"
}

// NotSent is the error of a path the request does not hold: the entry did
// not send it, so whether the repository holds it only errata could say.
type NotSent struct {
	Name string // its clean name
}

func (e *NotSent) Error() string { return e.Name + ", which the entry does not send" }
