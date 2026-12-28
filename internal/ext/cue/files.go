package cue

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/sent"
)

// tree is the one file system the cue loader reads: the files errata sent,
// and what errata's searches show of the repository besides. It answers
// only what errata looked at. A file errata looked for and did not find is
// not there, as for the cue command; a directory whose CUE files errata
// listed lists the files errata sent there; a path errata's searches
// looked in as a directory and found to be a file (the request's
// not_dirs) is a file, whose bytes errata did not send. Anything else, a
// file or a directory errata did not look at, fails with notLooked, which
// is not fs.ErrNotExist, so the load fails rather than reads the
// repository as lacking it.
type tree struct {
	files    *sent.Files
	searched evaltree.Searched
	// listed are the directories whose CUE files errata listed: where a
	// search of a package started, and each directory above it.
	listed map[string]bool
	// dirs are the directories that hold a file errata sent, each
	// directory above each file's path.
	dirs map[string]bool
}

var (
	_ fs.ReadDirFS  = (*tree)(nil)
	_ fs.StatFS     = (*tree)(nil)
	_ fs.ReadFileFS = (*tree)(nil)
)

// newTree is the file system of the request x for an entry whose file is in
// the directory dir and whose spec is s.
func newTree(x *sent.Files, s spec, dir string) *tree {
	t := &tree{files: x, searched: s.searched(dir), listed: map[string]bool{}, dirs: map[string]bool{".": true}}
	for _, start := range append([]string{dir}, s.imports...) {
		for _, d := range sent.Up(start) {
			t.listed[d] = true
		}
	}
	for _, name := range x.Names() {
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			t.dirs[d] = true
		}
	}
	return t
}

// notLooked is the error of a path errata did not look at: the repository
// may hold it, so the cue command may read it, and the plugin cannot.
type notLooked struct {
	name string
	dir  string // the directory to add to imports
}

func (e *notLooked) Error() string {
	return "errata did not look at " + e.name + ", which the cue command looks for: add " + e.dir + " to imports, the directory of the package it imports from there"
}

// lookedFor is the error for name, a path that is neither a file errata
// sent nor a directory it knows: fs.ErrNotExist where errata looked and
// found nothing, and otherwise the error of what it cannot answer.
func (t *tree) lookedFor(op, name string) error {
	if d := t.throughNotDir(name); d != "" {
		return &fs.PathError{Op: op, Path: name, Err: errors.New("not a directory: " + d + " is a file")}
	}
	switch evaltree.Look(t.files, t.searched, name) {
	case evaltree.Absent:
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	case evaltree.Folded:
		other, _ := t.files.Fold(name)
		return &fs.PathError{Op: op, Path: name, Err: errors.New("the repository holds " + path.Clean(other.Path) + ", which differs from it in case alone: the cue command reads that file where the file system ignores case, as macOS's does, so errata cannot tell what it reads")}
	case evaltree.Unlooked, evaltree.Present:
	}
	if t.unheld(name) {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}
	return &fs.PathError{Op: op, Path: name, Err: &notLooked{name: name, dir: importDir(name)}}
}

// throughNotDir is the path of the request's not_dirs that name runs
// through, or "": nothing is below a file.
func (t *tree) throughNotDir(name string) string {
	for d := path.Dir(name); d != "."; d = path.Dir(d) {
		if t.files.NotDir(d) {
			return d
		}
	}
	return ""
}

// unheld reports whether the plugin takes name as missing though errata
// did not look at it, since no search can: a cue.mod in a directory errata
// listed that holds no file errata sent and that not_dirs does not name,
// which is no cue.mod or one with no module.cue, and a directory below a
// module's cue.mod/gen, cue.mod/usr or cue.mod/pkg that holds no file
// errata sent, where the cue command looks for every package it imports.
// A search names files, and a directory a search's pattern matches
// refuses the entry, so errata cannot list either. checkRoot refuses a
// read the first changes; a package there is read once imports names its
// directory.
func (t *tree) unheld(name string) bool {
	if t.dirs[name] {
		return false
	}
	if path.Base(name) == modDir && t.listed[path.Dir(name)] {
		return true
	}
	for _, legacy := range []string{"/gen/", "/usr/", "/pkg/"} {
		if strings.HasPrefix(name, modDir+legacy) || strings.Contains(name, "/"+modDir+legacy) {
			return true
		}
	}
	return false
}

// importDir is the directory to add to imports so errata looks at name:
// the package directory whose module file or CUE file it is, or name
// itself.
func importDir(name string) string {
	switch {
	case strings.HasSuffix(name, "/"+moduleFile) || strings.HasSuffix(name, "/"+localFile):
		return strings.TrimSuffix(strings.TrimSuffix(path.Dir(name), modDir), "/")
	case path.Ext(name) == ".cue":
		return path.Dir(name)
	}
	return name
}

// Open is the file or the directory name.
func (t *tree) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if f, ok := t.files.File(name); ok {
		return &openFile{info: fileInfo{name: path.Base(name), size: int64(len(f.Data))}, r: bytes.NewReader(f.Data)}, nil
	}
	if t.dirs[name] || t.listed[name] {
		return &openDir{info: fileInfo{name: path.Base(name), dir: true}}, nil
	}
	if t.files.NotDir(name) {
		return &openFile{info: fileInfo{name: path.Base(name)}, r: unsent{name}}, nil
	}
	return nil, t.lookedFor("open", name)
}

// ReadFile is the bytes of the file name.
func (t *tree) ReadFile(name string) ([]byte, error) {
	if f, ok := t.files.File(name); ok && fs.ValidPath(name) {
		return slices.Clone(f.Data), nil
	}
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if t.dirs[name] || t.listed[name] {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	if t.files.NotDir(name) {
		return nil, unsent{name}.err()
	}
	return nil, t.lookedFor("read", name)
}

// Stat is what name is.
func (t *tree) Stat(name string) (fs.FileInfo, error) {
	f, err := t.Open(name)
	if err != nil {
		return nil, err
	}
	return f.Stat()
}

// ReadDir is what the directory name holds, sorted by name: the files
// errata sent there and the directories that hold one, which is every CUE
// file of a directory errata listed. A directory errata did not list, and
// that holds a file it sent, it cannot answer whole.
func (t *tree) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if t.files.Has(name) || t.files.NotDir(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	if !t.listed[name] {
		if t.dirs[name] {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: &notLooked{name: name, dir: name}}
		}
		return nil, t.lookedFor("readdir", name)
	}
	return t.entries(name), nil
}

// entries are what the listed directory name holds, sorted by name.
func (t *tree) entries(name string) []fs.DirEntry {
	var out []fs.DirEntry
	for _, n := range t.files.Names() {
		if path.Dir(n) == name {
			f, _ := t.files.File(n)
			out = append(out, fs.FileInfoToDirEntry(fileInfo{name: path.Base(n), size: int64(len(f.Data))}))
		}
	}
	for d := range t.dirs {
		if d != "." && path.Dir(d) == name {
			out = append(out, fs.FileInfoToDirEntry(fileInfo{name: path.Base(d), dir: true}))
		}
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return out
}

// fileInfo is what Stat tells of a file or a directory of the tree.
type fileInfo struct {
	name string
	size int64
	dir  bool
}

func (i fileInfo) Name() string { return i.name }
func (i fileInfo) Size() int64  { return i.size }
func (i fileInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (i fileInfo) ModTime() time.Time { return time.Time{} }
func (i fileInfo) IsDir() bool        { return i.dir }
func (i fileInfo) Sys() any           { return nil }

// openFile is a file of the tree, open for reading.
type openFile struct {
	info fileInfo
	r    io.Reader
}

// unsent reads the file name, a path of not_dirs, which errata did not
// send: it fails.
type unsent struct{ name string }

func (u unsent) Read([]byte) (int, error) { return 0, u.err() }

// err is the error of a read of u.
func (u unsent) err() error {
	return &fs.PathError{Op: "read", Path: u.name, Err: errors.New("errata found it to be a file and did not send it")}
}

func (f *openFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *openFile) Read(b []byte) (int, error) { return f.r.Read(b) }
func (f *openFile) Close() error               { return nil }

// openDir is a directory of the tree, open. It is no fs.ReadDirFile: the
// tree is an fs.ReadDirFS, and the loader lists a directory through it.
type openDir struct {
	info fileInfo
}

func (d *openDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *openDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: errors.New("is a directory")}
}
func (d *openDir) Close() error { return nil }
