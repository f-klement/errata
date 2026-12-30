package core

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// Descent is a walk down a Reader's tree that follows links, as a plugin's
// deep pattern walks (ADR 0045): it lists a directory and looks at each
// name in it from the directory, by the directory's path with its links
// resolved, so a look costs the route of that name alone, and the
// directories on the way are held open (chain), each opened from the one
// above it. A read through the Reader looks at each name of a path from the
// root again, which costs a look at a directory deep in the tree its depth
// in lookups. A look refuses what a read refuses: a link out of the
// repository, a path a sparse checkout leaves out, and on a witness what
// git's index lacks. Close it when the walk is done.
//
// It holds open at most maxDescentChain directories, the most a path of
// maxFileName bytes holds, one for each directory of the resolved path it
// stands in; past that the shallowest are closed (chain).
type Descent struct{ t tree }

// maxDescentChain is the most directories a Descent holds open.
const maxDescentChain = maxFileName / 2

// Descend is a Descent of the reader's tree, with its own directories open
// beside the reader's, so a read between its looks moves neither.
func (r *Reader) Descend() *Descent {
	t := r.t
	t.dirs = &chain{most: maxDescentChain}
	return &Descent{t: t}
}

// Close closes the directories the descent holds open.
func (d *Descent) Close() { d.t.dirs.truncate(0) }

// Look is what name in dir is once the links on its way are followed, as
// Reader.Stat gives what is at path.Join(dir, name), and the path, relative
// to the root with slashes, where it lands. dir is a path a walk stands in
// with its links resolved, as Look or Reader.Resolved gives it. name is
// one name of dir's listing. Every error names path.Join(dir, name).
func (d *Descent) Look(dir, name string) (fs.FileInfo, string, error) {
	file := path.Join(dir, name)
	rel, mode, err := d.t.findFrom(dir, name, file)
	if err != nil {
		return nil, "", fmt.Errorf("stat %s: %w", file, notThere(err))
	}
	info, err := d.t.lstatFound(file, rel, mode)
	if err != nil {
		return nil, "", err
	}
	return info, filepath.ToSlash(rel), nil
}

// Matching is Reader.Matching of dir, a directory Look found where its
// links resolve, listed through the directory the descent holds open, so
// the listing costs no lookup of its path.
func (d *Descent) Matching(dir string, match func(name string) bool, left *int) ([]string, error) {
	f, done, err := d.t.folderAt(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, notThere(bare(err)))
	}
	defer done()
	return d.t.matching(dir, dir, f, ".", match, left)
}

// folderAt is the folder of rel, a directory relative to t's root with no
// link on the way: on disk the chain's directory, opened from the one above
// it and held, or, where a directory on the way cannot be opened, one
// opened by the rest of rel from the deepest open; on a witness, what
// git's index lists there (top). done closes what folderAt opened and the
// chain does not hold.
func (t tree) folderAt(rel string) (folder, func(), error) {
	if t.index != nil {
		return indexDir{index: t.index, rel: path.Clean(rel)}, func() {}, nil
	}
	if rel == "." || rel == "" {
		return diskDir{t.Root}, func() {}, nil
	}
	c := t.dirs
	held, rest := t.locate(rel)
	if !strings.ContainsAny(rest, "/"+string(filepath.Separator)) { // one name
		if !c.namesAt(held, rest) {
			c.truncate(held)
			c.push(rest)
		}
		r, _, err := t.open(c, held+1)
		if err != nil {
			return nil, nil, err
		}
		return diskDir{r}, func() {}, nil
	}
	r, err := t.dirAt(c, held).OpenRoot(rest)
	if err != nil {
		return nil, nil, err
	}
	return diskDir{r}, func() { _ = r.Close() }, nil
}
