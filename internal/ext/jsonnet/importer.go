package jsonnet

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	gojsonnet "github.com/google/go-jsonnet"
	"github.com/google/go-jsonnet/ast"

	"github.com/f-klement/errata/internal/ext/evaltree"
	"github.com/f-klement/errata/internal/plugin/sent"
)

// rootName is the name the evaluation's own root file is imported by:
// the code that imports the entry's file and calls it with the entry's
// top-level arguments. Only the selection's snippets import it, which no
// file of the repository is (their importedFrom is ""), so no import a
// file writes reaches it.
const rootName = "<errata root>"

// importer is the one source of every file an evaluation reads: the files
// errata sent, looked up as jsonnet's own FileImporter looks a path up,
// first beside the importing file and then in each -J directory from the
// right-most. It reads nothing else: no path outside the repository, no
// absolute path, no file errata did not send. A candidate errata did not
// look at stops the import, since the repository may hold it, and jsonnet
// would take it before the one sent.
type importer struct {
	files *sent.Files
	dirs  map[string]bool
	// folded is each of dirs by its lower case.
	folded   map[string]string
	searched evaltree.Searched
	jpath    []string
	entry    string
	root     gojsonnet.Contents
	// contents holds each file's Contents once, since go-jsonnet panics
	// when one file comes back as two (importCache.importData).
	contents map[string]gojsonnet.Contents
	// trees holds each file's parse, and refused the guard's error for a
	// file it refuses, by the file's name.
	trees   map[string]ast.Node
	refused map[string]error
	// code holds the paths each parsed file imports as code.
	code map[string]imports
	// found is the file each import of each file resolved to, by the
	// importing file and the path it writes, for the walk that places a
	// value.
	found map[[2]string]string
}

// newImporter is the importer of the request x for an entry of file entry,
// whose searches searched records, with the -J directories jpath and the
// root's code.
func newImporter(x *sent.Files, searched evaltree.Searched, jpath []string, entry, root string) *importer {
	dirs := directories(x)
	return &importer{files: x, dirs: dirs, folded: foldDirs(dirs), searched: searched, jpath: jpath, entry: entry, root: gojsonnet.MakeContents(root),
		contents: map[string]gojsonnet.Contents{}, trees: map[string]ast.Node{}, refused: map[string]error{}, code: map[string]imports{}, found: map[[2]string]string{}}
}

// Import is the file the path p, written in the file from, imports, as
// go-jsonnet asks for it.
func (im *importer) Import(from, p string) (gojsonnet.Contents, string, error) {
	if from == "" {
		if p != rootName {
			return gojsonnet.Contents{}, "", fmt.Errorf("the selection imports %s, which is not its root", p)
		}
		return im.root, rootName, nil
	}
	name, err := im.resolve(from, p)
	if err != nil {
		return gojsonnet.Contents{}, "", err
	}
	im.found[[2]string{from, p}] = name
	if im.asCode(from, p) {
		if err := im.guard(name); err != nil {
			return gojsonnet.Contents{}, "", err
		}
	}
	return im.contentsOf(name), name, nil
}

// asCode reports whether the file from may import p as code, with import,
// rather than as text or bytes alone, with importstr or importbin, which
// go-jsonnet asks the importer for alike. The root imports the entry as
// code. A file whose import paths the raw parse cannot decode may import
// anything as code.
func (im *importer) asCode(from, p string) bool {
	c, ok := im.code[from]
	return from == rootName || !ok || c.all || c.paths[p]
}

// resolve is the name of the file p, written in the file from, names: the
// first of its candidates errata sent, when errata looked at each one
// before it and found it absent. Like jsonnet, it reaches a candidate only
// when every one before it is missing, so a later candidate that would
// leave the repository refuses only an import that reaches it.
func (im *importer) resolve(from, p string) (string, error) {
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%s imports %s, an absolute path, and errata reads no file outside the repository", from, p)
	}
	dir := path.Dir(from)
	if from == rootName {
		dir = "."
	}
	var tried []string
	for _, base := range append([]string{dir}, reversed(im.jpath)...) {
		c, err := sent.Name(base, p)
		if err != nil {
			return "", fmt.Errorf("%s imports %s: %w", from, p, err)
		}
		if slices.Contains(tried, c) {
			continue
		}
		tried = append(tried, c)
		found, err := im.try(c)
		if err != nil {
			return "", fmt.Errorf("%s imports %s, and jsonnet tries %s: %w", from, p, c, err)
		}
		if found {
			return c, nil
		}
	}
	return "", fmt.Errorf("%s imports %s, and the repository holds none of %s", from, p, strings.Join(tried, ", "))
}

// try reports whether jsonnet reads the candidate c, a clean path from the
// top: true when errata sent it, false when the repository lacks it, so
// jsonnet passes on to the next. jsonnet fails, rather than passing on, on
// a candidate that is a directory or that runs through a file, as reading
// one fails with neither of them missing; errata knows both from the
// files it sent. A candidate errata did not look at, or one the
// repository holds in another case alone, it cannot answer.
func (im *importer) try(c string) (bool, error) {
	found := evaltree.Look(im.files, im.searched, c)
	if found == evaltree.Present {
		return true, nil
	}
	if err := im.notAFile(c); err != nil {
		return false, err
	}
	switch found {
	case evaltree.Folded:
		other, _ := im.files.Fold(c)
		return false, fmt.Errorf("the repository holds %s, which differs from it in case alone: jsonnet reads that file where the file system ignores case, as macOS's does, so errata cannot tell what it reads", path.Clean(other.Path))
	case evaltree.Unlooked:
		return false, fmt.Errorf("errata did not look for it: add %s or %s to imports", c, path.Join(path.Dir(c), "*"+path.Ext(c)))
	case evaltree.Absent, evaltree.Present:
		// Absent: jsonnet passes over a missing file to the next
		// candidate. Present returned above.
	}
	return false, nil
}

// notAFile is the error for a candidate c that jsonnet fails on, rather
// than passing on: a directory, a path that runs through a file errata
// sent or through one its searches found to be no directory, or any of
// them in another case (inAnotherCase).
func (im *importer) notAFile(c string) error {
	if c == "." || im.dirs[c] {
		return errors.New("it is a directory, and jsonnet fails on one")
	}
	for d := path.Dir(c); d != "."; d = path.Dir(d) {
		if im.files.Has(d) {
			return fmt.Errorf("it runs through the file %s, and jsonnet fails on such a path", d)
		}
		if im.files.NotDir(d) {
			return fmt.Errorf("it runs through %s, which is no directory, and jsonnet fails on such a path", d)
		}
	}
	return im.inAnotherCase(c)
}

// inAnotherCase is the error for a candidate c that jsonnet fails on
// where the file system ignores case alone: a directory the repository
// holds in another case, or a path that runs through a file it holds in
// another case. errata cannot tell which file system jsonnet runs on.
func (im *importer) inAnotherCase(c string) error {
	const why = "jsonnet fails on it where the file system ignores case, as macOS's does, so errata cannot tell what it reads"
	if d, ok := im.folded[strings.ToLower(c)]; ok {
		return fmt.Errorf("the repository holds the directory %s, which differs from it in case alone: %s", d, why)
	}
	for d := path.Dir(c); d != "."; d = path.Dir(d) {
		if f, ok := im.files.Fold(d); ok {
			return fmt.Errorf("it runs through %s, a file the repository holds in another case alone: %s", path.Clean(f.Path), why)
		}
		if n, ok := im.files.FoldNotDir(d); ok {
			return fmt.Errorf("it runs through %s, which the repository holds in another case alone and is no directory: %s", n, why)
		}
	}
	return nil
}

// foldDirs is each of dirs by its lower case, the least of two that
// differ in case alone, so a message names the same one each time.
func foldDirs(dirs map[string]bool) map[string]string {
	out := map[string]string{}
	for d := range dirs {
		k := strings.ToLower(d)
		if old, ok := out[k]; !ok || d < old {
			out[k] = d
		}
	}
	return out
}

// reversed is dirs from the last to the first, the order jsonnet tries
// its -J directories in.
func reversed(dirs []string) []string {
	out := slices.Clone(dirs)
	slices.Reverse(out)
	return out
}

// directories are the directories that hold a file of x: every directory
// above each file's path, the top left out, which try knows for one
// anyway.
func directories(x *sent.Files) map[string]bool {
	out := map[string]bool{}
	for _, name := range x.Names() {
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			out[d] = true
		}
	}
	return out
}

// contentsOf is the one Contents of the file sent under name.
func (im *importer) contentsOf(name string) gojsonnet.Contents {
	if c, ok := im.contents[name]; ok {
		return c
	}
	f, _ := im.files.File(name)
	c := gojsonnet.MakeContentsRaw(f.Data)
	im.contents[name] = c
	return c
}

// guard refuses the file name, which a file imports as code, when its
// code reaches past the request (refusal), once per file. A file that does
// not parse as Jsonnet passes: jsonnet's own parse fails on it.
func (im *importer) guard(name string) error {
	if err, ok := im.refused[name]; ok {
		return err
	}
	f, _ := im.files.File(name)
	tree, err := parse(name, f.Data)
	if err == nil {
		im.trees[name] = tree
		im.code[name], err = refusal(name, f.Data, tree)
	} else {
		err = nil
	}
	im.refused[name] = err
	return err
}

// tree is the parse of the file name, which an import read, or nil.
func (im *importer) tree(name string) ast.Node { return im.trees[name] }

// errNoFile is the error of a request with no file, which errata never
// sends for an entry of this kind.
var errNoFile = errors.New("errata sent no file; name the entry's Jsonnet file with file")
