package core

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core/gitindex"
)

// indexLimits are the bounds of a read of git's index. The file may be as
// large as the ceiling of max_bytes: an entry is about 70 bytes and its
// path, so it holds some 600000 files, and the Linux kernel's index, of
// 90000 files, is 10 MB. It lists at most as many entries as a walk
// visits, and each path is at most as long as a file an extractor may
// name.
var indexLimits = gitindex.Limits{Bytes: MaxMaxBytes, Entries: DefaultWalk.Entries, Name: maxFileName}

// readGitIndex is gitindex.Read, a seam a test swaps to count the reads.
var readGitIndex = gitindex.Read

// indexKey is the run's key of git's index at a repository's top.
type indexKey struct{ top string }

// readIndex is git's index at the repository top top (gitindex.Read), read
// once in the run's generation in ctx and shared by every List, witness
// and tree of it that asks (check.Shared), its error too. Nothing writes
// the index while the rules of a generation run: only a job that runs
// alone may, and the run drops what it shared before the next job starts
// (check.Wrote), so the next read is of the file as that job left it. A
// job in a copy has a run of its own, so its index is never the
// repository's. Outside a run each call reads the file. The value is
// never changed: Index exposes no slice of its own, and Within, Below and
// Paths build new ones.
func readIndex(ctx context.Context, top string) (gitindex.Index, error) {
	return check.Shared(ctx, indexKey{top}, func() (gitindex.Index, error) { return readGitIndex(top, indexLimits) })
}

// rootIndex is git's index as a run at root reads it (ADR 0018): the index
// of the repository that holds root, found as git finds it (repositoryOf),
// and when root sits below that repository's top, only its entries below
// root, with root's path cut from each (gitindex.Index.Within). Every path
// it lists is relative to root, so nothing above root is matched or
// named. A root that no repository holds is refused
// (gitindex.ErrNoRepository).
func rootIndex(ctx context.Context, root string) (gitindex.Index, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return gitindex.Index{}, fmt.Errorf("open the repository root: %w", bare(err))
	}
	top, below := repositoryOf(real)
	ix, err := readIndex(ctx, top)
	if err != nil || below == "" {
		return ix, err
	}
	return ix.Within(below)
}

// HeadTags is the names of the tags on HEAD that start with prefix, in
// the repository that holds root, found as git finds it (repositoryOf),
// read from git's files under the bounds of its index
// (gitindex.HeadTags). On a witness's run it is the real root's
// repository, as a program of the check starts there: a fixture holds
// files, and no .git.
func HeadTags(ctx context.Context, root, prefix string) ([]string, error) {
	if real, ok := check.RealRoot(ctx); ok {
		root = real
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("open the repository root: %w", bare(err))
	}
	top, _ := repositoryOf(real)
	return gitindex.HeadTags(ctx, top, prefix, indexLimits)
}

// Remotes is the url of each remote of the repository that holds root,
// found as git finds it (repositoryOf), read from git's config under the
// bounds of its index (gitindex.Remotes), and root's path below that
// repository's top, written with slashes, "" when root is the top. On a
// witness's run both are the real root's: a fixture holds files, and no
// .git, and stands for the real root.
func Remotes(ctx context.Context, root string) ([]string, string, error) {
	if real, ok := check.RealRoot(ctx); ok {
		root = real
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", fmt.Errorf("open the repository root: %w", bare(err))
	}
	top, below := repositoryOf(real)
	urls, err := gitindex.Remotes(top, indexLimits)
	return urls, below, err
}

// fixtureIndex is the index of the fixture at rel, a path inside the
// repository root real, on a run of a witness: the real root's index below
// it (rootIndex, gitindex.Index.Below). Only the read of the whole index is
// shared in the run; the cut is made again on each call.
func fixtureIndex(ctx context.Context, real, rel string) (gitindex.Index, error) {
	ix, err := rootIndex(ctx, real)
	if err != nil {
		return gitindex.Index{}, err
	}
	return ix.Below(filepath.ToSlash(rel))
}
