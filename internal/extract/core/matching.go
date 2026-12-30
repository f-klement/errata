package core

import (
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/f-klement/errata/internal/extract/core/gitindex"
)

// Matching is the names of the entries of the directory dir, below the
// reader's root, that match accepts, sorted by their bytes: what a tool
// that lists dir and takes the names it matches sees there, files and
// directories alike. dir is reached as a read reaches a file, following
// the links on the way and refusing one that leads out. On a witness the
// listing is what git's index lists in the fixture, as a clone holds it.
//
// When nothing is at dir, or dir is no directory, the error is one
// errors.Is reads as fs.ErrNotExist, so a caller passes over both, as the
// tool does.
//
// The list is whole or refused, never cut short: in a sparse checkout a
// name the checkout leaves out of dir that match accepts is refused, since
// a clone holds it there (leftOutError), and so is dir when the checkout
// leaves it out; an index that cannot be read refuses the listing, since
// it says what the checkout leaves out. Each entry read counts against
// *left, the entries the caller's listings may still read, which starts at
// DefaultWalk.Entries, so the listings of one extractor read no more than a
// walk of the repository may; a listing that would read more is refused.
func (r *Reader) Matching(dir string, match func(name string) bool, left *int) ([]string, error) {
	rel, mode, err := r.t.find(dir)
	switch {
	case err != nil:
		return nil, fmt.Errorf("list %s: %w", dir, notThere(err))
	case !mode.IsDir():
		return nil, fmt.Errorf("list %s: %w", dir, noDirectory{syscall.ENOTDIR})
	}
	rel = filepath.ToSlash(rel)
	return r.t.matching(dir, rel, r.t.top(), rel, match, left)
}

// matching is Matching of dir once it is found at rel, a directory relative
// to t's root with slashes and no link on the way, which the folder from
// holds as at: the names match accepts, refused where a sparse checkout
// leaves out of rel what a clone holds there.
func (t tree) matching(dir, rel string, from folder, at string, match func(name string) bool, left *int) ([]string, error) {
	ix, below, err := t.sparseIndex()
	if err != nil {
		return nil, fmt.Errorf("list %s: git's index, which says what a sparse checkout leaves out of the directory, cannot be read: %w", dir, err)
	}
	names, err := listIn(from, at, match, left)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	if ix == nil {
		return names, nil
	}
	if err := leftAtError(ix, below, rel); err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	if err := leftInError(ix, below, rel, names, match); err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	return names, nil
}

// listIn lists the directory rel below top, relative to it with slashes
// and no link on the way, and returns the names match accepts, sorted,
// counting each entry read against *left. A listing that fails partway is
// refused, never read as the entries before the failure.
func listIn(top folder, rel string, match func(name string) bool, left *int) ([]string, error) {
	d, err := top.enter(rel)
	if err != nil {
		return nil, bare(err)
	}
	defer d.close()
	l, err := d.list()
	if err != nil {
		return nil, bare(err)
	}
	defer l.Close()
	var names []string
	for {
		batch, err := l.ReadDir(walkBatch)
		if *left -= len(batch); *left < 0 {
			return nil, fmt.Errorf("the directories listed hold more than %d entries, the limit of a walk of the repository", DefaultWalk.Entries)
		}
		for _, e := range batch {
			if match(e.Name()) {
				names = append(names, e.Name())
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, bare(err)
		}
	}
	slices.Sort(names)
	return names, nil
}

// leftInError refuses the listing of rel, which found names, when the
// sparse checkout ix says leaves out of rel a name match accepts that the
// listing lacks: a clone holds it there, so a list without it would be
// short (gitindex.Index.LeftIn).
func leftInError(ix *gitindex.Index, below, rel string, names []string, match func(string) bool) error {
	for _, e := range ix.LeftIn(path.Join(below, rel)) {
		if _, listed := slices.BinarySearch(names, e.Path); listed || !match(e.Path) {
			continue
		}
		if err := leftOutError(ix, below, path.Join(rel, e.Path)); err != nil {
			return err
		}
	}
	return nil
}
