package plugin

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// sentPaths are the paths of the files the fake's mode search reports in
// vals, its path=data texts, in their order, and nothing else.
func sentPaths(vals []string) []string {
	var out []string
	for _, v := range vals {
		if p, _, ok := strings.Cut(v, "="); ok {
			out = append(out, p)
		}
	}
	return out
}

// A pattern of protocol 8 whose name ** stands last sends every file below
// the directory before it, at any depth, sorted by the bytes of its path,
// hidden ones too; with a name after **, the files below whose last name
// matches it, those right in the directory too. Under protocol 7 the same
// pattern is two *, which match the names of group_vars alone, so its
// directory web refuses the entry, as a matched directory does. Planted
// breaks: compile not marking the pattern deep, which sent group_vars'
// own files alone; descend not going down into a directory; matchesPath
// taking any last name, which sent web/notes.txt for
// **/*.yml; compile making a pattern of protocol 7 deep.
func TestADeepPatternSendsEveryFileBelow(t *testing.T) {
	files := map[string]string{"group_vars/all.yml": "1", "group_vars/web/z.yml": "2", "group_vars/web/sub/b.yml": "3", "group_vars/web/notes.txt": "4", "group_vars/web/.h/c.yml": "5", "group_vars.yml": "6", "other/x.yml": "7"}
	root := newRepo(t, files, "delver", "seeker")
	for _, c := range []struct {
		key, patterns string
		want          []string
	}{
		{"delver", "group_vars/**", []string{"group_vars/all.yml", "group_vars/web/.h/c.yml", "group_vars/web/notes.txt", "group_vars/web/sub/b.yml", "group_vars/web/z.yml"}},
		{"delver", "group_vars/**/*.yml", []string{"group_vars/all.yml", "group_vars/web/.h/c.yml", "group_vars/web/sub/b.yml", "group_vars/web/z.yml"}},
		{"delver", "group_vars/web/**/b.yml", []string{"group_vars/web/sub/b.yml"}},
		{"delver", "**/x.yml", []string{"other/x.yml"}},
	} {
		got := sentPaths(sentTo(t, root, c.key, `{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+c.patterns+`"}}`))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %s: sent %q, want %q", c.key, c.patterns, got, c.want)
		}
	}
	if _, err := extractOne(t, root, "seeker", `{"word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "group_vars/**"}}`); err == nil || !strings.Contains(err.Error(), "read group_vars/web: is a directory") {
		t.Errorf("protocol 7's ** matched group_vars/web as a directory below: %v", err)
	}
}

// A deep pattern's walk follows links as a read does, and refuses what a
// read refuses: a link back to a directory above, which would loop, a link
// out of the repository, and a matched name that leads nowhere. A link to
// a directory elsewhere in the repository is walked and its files sent
// under the link's path, and the directory is walked again where it is; a
// name that leads nowhere and that the pattern
// does not match is passed over, and so is a base that is no directory,
// which not_dirs names. Planted breaks: the chain check dropped, which
// walked the loop to the depth bound; the chain entry not removed on the
// way back up (no defer), which refused g/web2 after the link to it as a
// loop; below passing over a Stat error, which passed over the link out
// as a name *.yml does not match;
// below taking a name that leads nowhere as passed over when matched.
func TestADeepPatternsWalkHoldsToTheRepository(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside, "o.yml", "o")
	for _, c := range []struct {
		name, link, to, patterns string
		want                     []string
		refused                  string
	}{
		{"loop", "g/web/loop", "..", "g/**", nil, "a symlink loop"},
		{"sibling", "g/web/shared", "../web2", "g/**", []string{"g/all.yml", "g/web/shared/s.yml", "g/web/w.yml", "g/web2/s.yml"}, ""},
		{"out", "g/web/out", outside, "g/**/*.yml", nil, "a symlink leads outside the repository"},
		{"dangling matched", "g/web/gone.yml", "nowhere", "g/**/*.yml", nil, "a name that leads nowhere"},
		{"dangling passed over", "g/web/gone.txt", "nowhere", "g/**/*.yml", []string{"g/all.yml", "g/web/w.yml", "g/web2/s.yml"}, ""},
		{"base a file", "g2", "g/all.yml", "g2/**", []string{"not a dir: g2"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRepo(t, map[string]string{"g/all.yml": "a", "g/web/w.yml": "w", "g/web2/s.yml": "s", "e": "e"}, "delver")
			if err := os.Symlink(c.to, filepath.Join(root, c.link)); err != nil {
				t.Fatal(err)
			}
			vals, err := extractOne(t, root, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+c.patterns+`"}}`)
			switch {
			case c.refused != "":
				if err == nil || !strings.Contains(err.Error(), c.refused) {
					t.Fatalf("got %q, %v; want refused naming %q", texts(vals), err, c.refused)
				}
			case err != nil:
				t.Fatal(err)
			default:
				got := texts(vals)[1:]
				for i, v := range got {
					got[i], _, _ = strings.Cut(v, "=")
				}
				if !slices.Equal(got, c.want) {
					t.Fatalf("sent %q, want %q", got, c.want)
				}
			}
		})
	}
}

// node is one name of a tree the property test draws: a file with its
// bytes, or a directory with its names.
type node struct {
	data  string
	names map[string]*node
}

// drawTree draws a tree of at most a dozen paths, each of up to five names
// from a small set, so names repeat across levels and cases, and a
// directory c may stand beside a file c.yml, whose paths sort apart from
// the order a walk meets them in. A path whose way runs through a file it
// drew before is left out.
func drawTree(t *rapid.T) *node {
	top := &node{names: map[string]*node{}}
	alphabet := []string{"a", "b", "B", "c", "c.yml", ".h"}
	for range rapid.IntRange(0, 12).Draw(t, "paths") {
		names := rapid.SliceOfN(rapid.SampledFrom(alphabet), 1, 5).Draw(t, "path")
		at := top
		for i, n := range names {
			next, ok := at.names[n]
			switch {
			case !ok && i == len(names)-1:
				at.names[n] = &node{data: rapid.StringMatching(`[a-z]{0,5}`).Draw(t, "data")}
			case !ok:
				next = &node{names: map[string]*node{}}
				at.names[n] = next
			}
			if next == nil || next.names == nil {
				break
			}
			at = next
		}
	}
	return top
}

// write writes n below dir, and returns the size of each of its files by
// its path below dir, and how many directories deep its deepest directory
// is.
func (n *node) write(t *rapid.T, dir string) (sizes map[string]int, depth int) {
	sizes = map[string]int{}
	for name, below := range n.names {
		p := filepath.Join(dir, name)
		if below.names == nil {
			if err := os.WriteFile(p, []byte(below.data), 0o644); err != nil {
				t.Fatal(err)
			}
			sizes[name] = len(below.data)
			continue
		}
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		in, d := below.write(t, p)
		for x, size := range in {
			sizes[name+"/"+x] = size
		}
		depth = max(depth, d+1)
	}
	return sizes, depth
}

// The files a deep pattern sends are, for any tree, every file below its
// base that the pattern matches, each once and sorted by its path's bytes,
// and the walk is refused, rather than cut short, exactly when the files
// pass maxMatches, a directory is nested deeper than maxDepth, or their
// bytes pass max_bytes. rapid draws the tree and which bound to lower, and
// how far. A count past the bound stops the walk itself, which its message
// says, before any file is read. Under a lowered max_bytes the files may fit and the fake's
// values, which name each file, not; errata refuses those after the
// read, which the property tells apart by the message. Planted breaks: the sort dropped; the count bound at the bound
// itself (>), which left the refusal to sendMatch after the walk; the depth check at depth >=
// maxDepth, which refused a tree as deep as the bound; the depth counted
// from the root, not the base.
func TestADeepPatternsFilesAndBoundsHoldForAnyTree(t *testing.T) {
	root := newRepo(t, map[string]string{"e": "e"}, "delver")
	for _, patterns := range []string{"t/**", "t/**/*.yml"} {
		set := openSet(t, root)
		s := entries(t, set, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+patterns+`"}}`)[0]
		built, err := set.Kind(context.Background(), "delver").Build(s)
		if err != nil {
			t.Fatal(err)
		}
		x := built.(*extractor)
		yml := strings.HasSuffix(patterns, "*.yml")
		rapid.Check(t, func(rt *rapid.T) {
			base := filepath.Join(root, "t")
			if err := os.RemoveAll(base); err != nil {
				rt.Fatal(err)
			}
			if err := os.Mkdir(base, 0o755); err != nil {
				rt.Fatal(err)
			}
			sizes, depth := drawTree(rt).write(rt, base)
			want, bytes := []string{}, 0
			for f, size := range sizes {
				if !yml || strings.HasSuffix(path.Base(f), ".yml") {
					want, bytes = append(want, "t/"+f), bytes+size
				}
			}
			slices.Sort(want)
			defer func(m, d int, l int64) { maxMatches, maxDepth, x.limit = m, d, l }(maxMatches, maxDepth, x.limit)
			refused, valuesOver := "", false
			switch rapid.IntRange(0, 3).Draw(rt, "bound") {
			case 1:
				if maxMatches = rapid.IntRange(0, len(want)+1).Draw(rt, "matches"); len(want) > maxMatches {
					refused = "match more than " + strconv.Itoa(maxMatches) + " files; the walk stopped at"
				}
			case 2:
				if maxDepth = rapid.IntRange(0, depth+1).Draw(rt, "depth"); depth > maxDepth {
					refused = "directories below where it starts"
				}
			case 3:
				limit := rapid.IntRange(1, bytes+2).Draw(rt, "max_bytes")
				x.limit = int64(limit)
				if bytes+1 > limit {
					refused = "hold at most max_bytes"
				}
				valuesOver = true
			}
			vals, err := x.Extract(context.Background(), root)
			switch {
			case refused != "":
				if err == nil || !strings.Contains(err.Error(), refused) {
					rt.Fatalf("got %q, %v; want refused with %q", texts(vals), err, refused)
				}
			case valuesOver && err != nil && strings.Contains(err.Error(), "the values hold more than"):
				// The files fit and were sent; the plugin's values, which
				// name each file, pass the same max_bytes.
			case err != nil:
				rt.Fatal(err)
			default:
				if got := sentPaths(texts(vals))[1:]; !slices.Equal(got, want) {
					rt.Fatalf("sent %q, want %q", got, want)
				}
			}
		})
	}
}

// A search's dirs report each of their names that is a directory, links
// followed, in each directory of the walk and in its order, in the
// request's dirs; a name that is a file is not reported, and is sent when
// names holds it too, where a name of names alone that is a directory
// refuses the entry. A dirs name through a file names that file in
// not_dirs, and one that leads out of the repository refuses the entry,
// and one an entry's file could not be does not load.
// Below protocol 8 a search with dirs does not load. Planted breaks: the
// walk's dir names dropped, which reported none; searchIn reading a name
// dirs holds too when it is a directory, which refused the m/cue.mod
// directory; lookDir passing over every error of Stat, which walked on
// past the link out; checkPaths leaving dir names out, which loaded a
// dirs name errata does not read.
func TestASearchsDirsReportTheDirectoriesTheyName(t *testing.T) {
	root := newRepo(t, map[string]string{"m/e/x.cue": "x", "m/cue.mod/gen/a": "g", "cue.mod": "c", "m/e/lib": "f"}, "delver", "seeker")
	if err := os.Symlink("../cue.mod", filepath.Join(root, "m", "e", "cue.mod")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(root, "m", "cue.link")); err != nil {
		t.Fatal(err)
	}
	got := sentTo(t, root, "delver", `{"file": "m/e/x.cue", "word": "w", "mode": "search", "names": ["cue.mod"], "tags": {"up": "1", "dirs": "cue.mod,cue.link,lib/sub"}}`)
	want := []string{"m/e/x.cue=x", "cue.mod=c", "not a dir: m/e/lib", "a dir: m/e/cue.mod", "a dir: m/cue.mod", "a dir: m/cue.link"}
	if !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	if _, err := extractOne(t, root, "delver", `{"file": "m/e/x.cue", "word": "w", "mode": "search", "names": ["cue.mod"], "tags": {"up": "1"}}`); err == nil {
		t.Error("a name of names alone that is a directory was taken")
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "m", "e", "out")); err != nil {
		t.Fatal(err)
	}
	if vals, err := extractOne(t, root, "delver", `{"file": "m/e/x.cue", "word": "w", "mode": "search", "tags": {"dirs": "out"}}`); err == nil || !strings.Contains(err.Error(), "a symlink leads outside the repository") {
		t.Errorf("a dirs name that leads out was looked through: %q", texts(vals))
	}
	if err := buildOne(t, root, "delver", `{"file": "m/e/x.cue", "word": "w", "mode": "search", "tags": {"dir": ".", "dirs": "C:x"}}`); err == nil || !strings.Contains(err.Error(), "searches a path errata does not read") {
		t.Errorf("a dirs name on a drive: %v", err)
	}
	if _, err := extractOne(t, root, "seeker", `{"file": "m/e/x.cue", "word": "w", "mode": "search", "tags": {"dirs": "cue.mod"}}`); err == nil || !strings.Contains(err.Error(), "protocol 7 has no member dirs") {
		t.Errorf("a protocol 7 search with dirs: %v", err)
	}
}
