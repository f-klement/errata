// Command walkoracle writes the corpus of what BuildKit's client sends of a
// build context, for internal/ext/dockerbuild's TestIgnoredCopiesAgreeWithTheWalk.
// For each case, drawn from a fixed seed, it lays a tree of files out in
// a directory, walks it with fsutil's FilterFS and the case's .dockerignore
// patterns as BuildKit's client walks a context it sends, and writes
// which of the case's COPY sources the walk sends: each path the tree
// holds, and each path a source with a wildcard matches. It is a module of
// its own, under testdata, so errata's module does not link fsutil:
//
//	cd internal/ext/dockerbuild/testdata/walkoracle && go run . > ../walk.txtar
package main

import (
	"context"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tonistiigi/fsutil"
)

// cases is how many cases the corpus holds.
const cases = 400

func main() {
	r := rand.New(rand.NewPCG(96, 1))
	fmt.Println("What fsutil's FilterFS sends of a context for each case's patterns (walkoracle).")
	for i := range cases {
		if err := one(r, i); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// names are the names a tree and a pattern draw from.
var names = []string{"a", "b", "c", "x.md", "y.go", "z.txt"}

// one writes case i.
func one(r *rand.Rand, i int) error {
	tree := map[string]bool{} // path: is a directory
	for range 1 + r.IntN(8) {
		var parts []string
		for range 1 + r.IntN(3) {
			parts = append(parts, names[r.IntN(len(names))])
		}
		p := strings.Join(parts, "/")
		if clash(tree, p) {
			continue
		}
		for j := 1; j < len(parts); j++ {
			tree[strings.Join(parts[:j], "/")] = true
		}
		tree[p] = false
	}
	var patterns []string
	for range r.IntN(5) {
		patterns = append(patterns, pattern(r))
	}
	paths := slices.Sorted(func(yield func(string) bool) {
		for p := range tree {
			if !yield(p) {
				return
			}
		}
	})
	var sources []string
	for range 1 + r.IntN(4) {
		if r.IntN(4) == 0 {
			sources = append(sources, glob(r))
			continue
		}
		sources = append(sources, paths[r.IntN(len(paths))])
	}
	sent, err := walk(tree, patterns)
	if err != nil {
		return err
	}
	fmt.Printf("-- %03d/patterns --\n", i)
	for _, p := range patterns {
		fmt.Println(p)
	}
	fmt.Printf("-- %03d/tree --\n", i)
	for _, p := range paths {
		kind := "f"
		if tree[p] {
			kind = "d"
		}
		fmt.Println(kind, p)
	}
	fmt.Printf("-- %03d/sent --\n", i)
	for _, s := range sources {
		var got []string
		for _, p := range paths {
			if ok, _ := path.Match(s, p); ok {
				state := "absent"
				if sent[p] {
					state = "sent"
				}
				got = append(got, p+"="+state)
			}
		}
		fmt.Printf("%s\t%s\n", s, strings.Join(got, " "))
	}
	return nil
}

// clash reports whether p cannot join tree: a directory of it is a file,
// or it is a directory already.
func clash(tree map[string]bool, p string) bool {
	parts := strings.Split(p, "/")
	for j := 1; j < len(parts); j++ {
		if dir, ok := tree[strings.Join(parts[:j], "/")]; ok && !dir {
			return true
		}
	}
	_, ok := tree[p]
	return ok
}

// pattern is a .dockerignore pattern r draws.
func pattern(r *rand.Rand) string {
	parts := []string{"a", "b", "c", "x.md", "*", "**", "*.md", "?", "[ab]", "y.*"}
	var out []string
	for range 1 + r.IntN(3) {
		out = append(out, parts[r.IntN(len(parts))])
	}
	p := strings.Join(out, "/")
	switch r.IntN(6) {
	case 0:
		p = "!" + p
	case 1:
		p = "/" + p
	case 2:
		p += "/"
	}
	return p
}

// glob is a COPY source with a wildcard r draws.
func glob(r *rand.Rand) string {
	parts := []string{"a", "b", "*", "*.md", "?", "[ab]"}
	var out []string
	for range 1 + r.IntN(3) {
		out = append(out, parts[r.IntN(len(parts))])
	}
	return strings.Join(out, "/")
}

// walk lays tree out and returns what fsutil's FilterFS sends of it with
// patterns as the excludes, each path the walk visits.
func walk(tree map[string]bool, patterns []string) (map[string]bool, error) {
	root, err := os.MkdirTemp("", "walkoracle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	for p, dir := range tree {
		full := filepath.Join(root, filepath.FromSlash(p))
		if dir {
			err = os.MkdirAll(full, 0o755)
		} else {
			if err = os.MkdirAll(filepath.Dir(full), 0o755); err == nil {
				err = os.WriteFile(full, nil, 0o644)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	base, err := fsutil.NewFS(root)
	if err != nil {
		return nil, err
	}
	// The client reads the patterns with ignorefile.ReadAll, which cleans
	// each and drops a leading /; this corpus writes them already so, but
	// for the leading / and trailing / it draws.
	filtered, err := fsutil.NewFilterFS(base, &fsutil.FilterOpt{ExcludePatterns: cleaned(patterns)})
	if err != nil {
		return nil, err
	}
	sent := map[string]bool{}
	err = filtered.Walk(context.Background(), "", func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		sent[filepath.ToSlash(p)] = true
		return nil
	})
	return sent, err
}

// cleaned is patterns as ignorefile.ReadAll keeps them.
func cleaned(patterns []string) []string {
	out := make([]string, 0, len(patterns))
	for _, p := range patterns {
		invert := strings.HasPrefix(p, "!")
		p = strings.TrimPrefix(p, "!")
		p = filepath.Clean(p)
		if len(p) > 1 && p[0] == '/' {
			p = p[1:]
		}
		if invert {
			p = "!" + p
		}
		out = append(out, p)
	}
	return out
}
