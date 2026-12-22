package evaltree

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// MaxImports is the most entries an entry's imports may hold: each is a
// path errata checks when the config loads, and an entry's searches name
// at most wire.MaxCandidates paths together.
const MaxImports = 64

// importBytes are the bytes an entry of imports may not hold: ? [ ] are
// glob syntax a files: key reads and a search's pattern does not, and
// { } , are the bytes errata refuses in a root it searches.
const importBytes = "?[]{},"

// CheckImports refuses imports that errata cannot search as written: more
// than MaxImports entries, an entry twice, or one that is not a path from
// the top of the repository with a * in its last name alone (CheckPattern).
func CheckImports(imports []string) error {
	if len(imports) > MaxImports {
		return fmt.Errorf("imports names %d paths, more than %d", len(imports), MaxImports)
	}
	for i, e := range imports {
		if err := CheckPattern(e); err != nil {
			return fmt.Errorf("imports: %s %w; write a path from the top of the repository, such as lib/k.libsonnet, with a * in its last name alone, such as lib/*.libsonnet", strconv.Quote(e), err)
		}
		if slices.Contains(imports[:i], e) {
			return fmt.Errorf("imports names %s twice", strconv.Quote(e))
		}
	}
	return nil
}

// CheckPattern refuses e when it is not names joined by / inside the
// repository (wire.CheckPath: none empty, . or .., so it never leaves the
// repository), holds one of importBytes, or holds a * before its last
// name, which a search's pattern cannot.
func CheckPattern(e string) error {
	if err := wire.CheckPath(e); err != nil {
		return errors.New("is not names joined by / inside the repository, with no name empty, . or .. alone")
	}
	dir, _ := path.Split(e)
	switch {
	case strings.ContainsAny(e, importBytes):
		return fmt.Errorf("holds %s, which errata does not take in a path it searches for", strconv.Quote(string(e[strings.IndexAny(e, importBytes)])))
	case strings.Contains(dir, "*"):
		return errors.New("holds a * before its last name")
	}
	return nil
}

// Searched is the paths errata looked at for an entry: the exact names
// and the patterns, from the top of the repository, of its searches.
// errata sends every file a searched name or a pattern finds (ADR 0030),
// so a covered path the request lacks is one the repository lacks.
type Searched struct {
	names    map[string]bool
	patterns []string
}

// NewSearched is the record of the paths in names, each a path from the
// top of the repository with a * in its last name alone for a pattern.
func NewSearched(names ...string) Searched {
	s := Searched{names: map[string]bool{}}
	s.Add(names...)
	return s
}

// Add records more paths.
func (s *Searched) Add(names ...string) {
	for _, n := range names {
		if strings.Contains(n, "*") {
			s.patterns = append(s.patterns, n)
		} else {
			s.names[path.Clean(n)] = true
		}
	}
}

// Covers reports whether errata looked at p: a recorded name is p, or a
// recorded pattern matches it, each * standing for any run of bytes but /.
// CheckPattern leaves no byte path.Match reads as syntax other than *, so
// it matches as errata's search does.
func (s Searched) Covers(p string) bool {
	if s.names[p] {
		return true
	}
	for _, e := range s.patterns {
		if ok, _ := path.Match(e, p); ok {
			return true
		}
	}
	return false
}

// Found is what a lookup of a candidate path finds.
type Found int

// What a lookup finds.
const (
	Unlooked Found = iota // errata did not look, so the repository may hold it
	Absent                // errata looked, and the repository does not hold it
	Present               // errata sent it
	Folded                // errata sent a file whose path differs from it in case alone
)

// Look is what the request x, with the searches s records, shows of the
// path p, a clean path from the top of the repository. A path the request
// lacks while it holds one that differs in case alone is Folded: a tool
// opens that file where the file system ignores case, as macOS's does by
// default, and errata cannot tell which file system the tool runs on.
// Searches fold the case of their patterns, so a covered path is Folded
// whenever the repository holds such a file.
func Look(x *sent.Files, s Searched, p string) Found {
	if x.Has(p) {
		return Present
	}
	if _, ok := x.Fold(p); ok {
		return Folded
	}
	if s.Covers(p) {
		return Absent
	}
	return Unlooked
}

// Searches are the searches that look at each entry of imports, from the
// top of the repository, each as a pattern in any case (fold), so errata
// sends a file that differs from it in case alone too, which Look reads
// as Folded. None when imports is empty.
func Searches(imports []string) []wire.Search {
	if len(imports) == 0 {
		return nil
	}
	top := "."
	return []wire.Search{{Dir: &top, Names: []string{}, Patterns: slices.Clone(imports), Fold: true}}
}
