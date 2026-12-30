package core

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The read cannot overflow whatever its limit: a source with the largest
// int64 as its limit, which Build refuses, still reads the whole file. The
// planted break is reading limit+1 bytes, which wraps to a negative count
// and reads nothing.
func TestReadDoesNotOverflowAtTheLargestLimit(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f": "a: 1\n"})
	data, err := Source{File: "f", Limit: math.MaxInt64}.Read(t.Context(), root)
	if err != nil || string(data) != "a: 1\n" {
		t.Errorf("read %q, %v", data, err)
	}
}

// Head reads at most n bytes and gives the whole file's size, and refuses
// as Read does: a file over the limit, one that is not there, and a link
// that leads out. Planted breaks: Head reading the whole file; the limit
// check dropped from open.
func TestHead(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f": "#!/bin/sh\nX=1\n"})
	extracttest.Symlink(t, "/etc/hostname", root+"/out")
	head, size, err := Source{File: "f", Limit: 100}.Head(t.Context(), root, 4)
	if err != nil || string(head) != "#!/b" || size != 14 {
		t.Errorf("head %q, size %d, %v; want #!/b and 14", head, size, err)
	}
	if head, _, err := (Source{File: "f", Limit: 100}).Head(t.Context(), root, 100); err != nil || len(head) != 14 {
		t.Errorf("head of a short file %q, %v", head, err)
	}
	_, _, err = Source{File: "f", Limit: 13}.Head(t.Context(), root, 4)
	extracttest.WantError(t, err, "over the limit")
	_, _, err = Source{File: "g", Limit: 100}.Head(t.Context(), root, 4)
	extracttest.WantError(t, err, "read g:")
	_, _, err = Source{File: "out", Limit: 100}.Head(t.Context(), root, 4)
	extracttest.WantError(t, err, "a symlink leads outside the repository")
}

// Resolved names the file a link leads to, relative to the root, and refuses
// what Read refuses, with Read's words: a link out of the repository, one
// to .. that ends above the root, and a root that is not there. The planted
// breaks are each of its two error checks negated, which return a path for
// the refusal and refuse the link that stays inside, and the check of
// where a route ends dropped, which resolved up to "..".
func TestResolvedFollowsLinksAndRefusesAsReadDoes(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"real/f.yaml": "a: 1\n"})
	extracttest.Symlink(t, "real/f.yaml", filepath.Join(root, "link.yaml"))
	extracttest.Symlink(t, "/", filepath.Join(root, "slash"))
	extracttest.Symlink(t, "..", filepath.Join(root, "up"))
	if got, err := (Source{File: "link.yaml"}).Resolved(t.Context(), root); err != nil || got != "real/f.yaml" {
		t.Errorf("link.yaml resolves to %q, %v; want real/f.yaml", got, err)
	}
	for _, c := range []struct{ root, file, want string }{
		{root, "slash/etc/passwd", "read slash/etc/passwd: a symlink leads outside the repository"},
		{root, "up", "read up: a symlink leads outside the repository"},
		{filepath.Join(t.TempDir(), "gone"), "a.txt", "open the repository root: no such file or directory"},
	} {
		got, err := (Source{File: c.file}).Resolved(t.Context(), c.root)
		if err == nil || err.Error() != c.want || got != "" {
			t.Errorf("%s resolves to %q, %v; want the error %q", c.file, got, err, c.want)
		}
	}
}

// What a read costs on a real run, which opens the root by its path, and
// on a witness, which reads through the fixture the engine holds open: a
// file three directories deep, and Resolved, which a file set calls before
// each read.
func BenchmarkSourceRead(b *testing.B) {
	real := b.TempDir()
	fixture := filepath.Join(real, ".errata", "witness", "w")
	for _, dir := range []string{real, fixture} {
		if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a", "b", "c.yaml"), []byte("a: 1\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.CommandContext(b.Context(), "git", args...)
		cmd.Dir = real
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	held, err := os.OpenRoot(fixture)
	if err != nil {
		b.Fatal(err)
	}
	defer held.Close()
	onWitness, err := OnFixture(check.OnWitness(b.Context(), real), fixture, held)
	if err != nil {
		b.Fatal(err)
	}
	src := Source{File: "a/b/c.yaml", Limit: 100}
	for _, run := range []struct {
		name string
		ctx  context.Context
		root string
	}{
		{"real", b.Context(), real},
		{"witness", onWitness, fixture},
	} {
		b.Run(run.name+"/read", func(b *testing.B) {
			for b.Loop() {
				if _, err := src.Read(run.ctx, run.root); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(run.name+"/resolved", func(b *testing.B) {
			for b.Loop() {
				if _, err := src.Resolved(run.ctx, run.root); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Reads in one tree share the directories they pass through, and each
// reads its own file: a sibling directory of the same name's file, a file
// at the root after them, and a file 70 directories deep, below which the
// chain names all 70 and holds no more than maxChain of them open. Planted
// breaks: the chain kept whatever the next path's directories, which read
// a/x.txt for b/x.txt; the cap dropped, which held 70 open.
func TestATreeSharesItsDirectories(t *testing.T) {
	deep := strings.Repeat("d/", 70) + "z.txt"
	root := extracttest.Repo(t, map[string]string{"a/x.txt": "a\n", "b/x.txt": "b\n", "a/c/x.txt": "c\n", "r.txt": "r\n", deep: "z\n"})
	tr, err := openTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	for _, c := range []struct{ file, want string }{
		{"a/x.txt", "a\n"}, {"a/c/x.txt", "c\n"}, {"b/x.txt", "b\n"}, {"a/x.txt", "a\n"}, {"r.txt", "r\n"}, {deep, "z\n"},
	} {
		if data, err := (Source{File: c.file, Limit: 100}).readIn(tr); err != nil || string(data) != c.want {
			t.Errorf("%s: %q, %v; want %q", c.file, data, err, c.want)
		}
	}
	open := 0
	for _, r := range tr.dirs.roots {
		if r != nil {
			open++
		}
	}
	if open != maxChain || len(tr.dirs.names) != 70 {
		t.Errorf("the chain holds %d directories open of %d after the deep read, want %d of 70", open, len(tr.dirs.names), maxChain)
	}
}

// The chain keeps the directories the next path shares, each opened once:
// a second read of a/c/x.txt goes through the a/ and a/c/ already open, as
// does a read of a/x.txt after it and one at the root; a read of b/x.txt
// closes both. Planted breaks, among them the mutants mutation left alive:
// the shared prefix never kept (keep < len(dirs) negated), which opened a/
// again; the prefix test running past the next path's directories (<=
// len(dirs)), which read past them; the chain closed wherever it runs on
// below a path, which opened a/c/ again at each read.
func TestATreeKeepsTheDirectoriesPathsShare(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"a/x.txt": "a\n", "a/c/x.txt": "c\n", "b/x.txt": "b\n", "r.txt": "r\n"})
	tr, err := openTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	read := func(file, want string) {
		t.Helper()
		if data, err := (Source{File: file, Limit: 100}).readIn(tr); err != nil || string(data) != want {
			t.Fatalf("%s: %q, %v; want %q", file, data, err, want)
		}
	}
	read("a/c/x.txt", "c\n")
	a, c := tr.dirs.roots[0], tr.dirs.roots[1]
	read("a/c/x.txt", "c\n")
	if len(tr.dirs.roots) != 2 || tr.dirs.roots[0] != a || tr.dirs.roots[1] != c {
		t.Errorf("a second read of a/c/x.txt opened its directories again: %v", tr.dirs.names)
	}
	for _, f := range []struct{ file, want string }{{"a/x.txt", "a\n"}, {"r.txt", "r\n"}} {
		read(f.file, f.want)
		if len(tr.dirs.roots) != 2 || tr.dirs.roots[0] != a || tr.dirs.roots[1] != c {
			t.Errorf("%s after a/c/x.txt: the chain holds %v, want a and c as opened", f.file, tr.dirs.names)
		}
	}
	read("b/x.txt", "b\n")
	if !slices.Equal(tr.dirs.names, []string{"b"}) {
		t.Errorf("b/x.txt: the chain holds %v, want b", tr.dirs.names)
	}
}

// A read on a witness of a file git's index lacks says what the index lacks
// and what to commit. The one-name form is for the file itself; the
// two-name form is for a link or directory on the way, and names the file,
// the entry and the entry again as the one to commit. Planted breaks: the
// ", which is" piece dropped; the file and the entry swapped.
func TestNotIndexedNamesTheFileAndTheEntryOnTheWay(t *testing.T) {
	const lacks = " not in git's index below the fixture, so a clone of the repository does not hold it; commit "
	for _, c := range []struct{ file, entry, want string }{
		{"x.yaml", "x.yaml", "x.yaml is" + lacks + "it"},
		{"./x.yaml", "x.yaml", "./x.yaml is" + lacks + "it"},
		{"sub/x.yaml", "sub", "sub/x.yaml needs sub, which is" + lacks + "sub"},
		{"chain.yaml", "b", "chain.yaml needs b, which is" + lacks + "b"},
	} {
		if got := (notIndexed{file: c.file, entry: c.entry}).Error(); got != c.want {
			t.Errorf("notIndexed{%q, %q}: %q, want %q", c.file, c.entry, got, c.want)
		}
	}
}

// deepChain makes depth directories named d, one in the next, under a new
// root, through os.Root since the whole path may be past what one call
// names, with the file f in the last; it returns the root and f's path.
func deepChain(t *testing.T, depth int) (string, string) {
	t.Helper()
	root := t.TempDir()
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	for range depth {
		if err := r.Mkdir("d", 0o750); err != nil {
			t.Fatal(err)
		}
		next, err := r.OpenRoot("d")
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		r = next
	}
	if err := r.WriteFile("f", []byte("f\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return root, strings.Repeat("d/", depth) + "f"
}

// deepReads is reads Stats and Reads, in turn, of the file at the bottom
// of a chain of depth directories, through one Reader, as a file set reads
// its files, checking each.
func deepReads(t *testing.T, depth, reads int) func() {
	t.Helper()
	root, file := deepChain(t, depth)
	r, err := OpenReader(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	src := Source{File: file, Limit: 100}
	return func() {
		for i := range reads {
			if i%2 == 0 {
				if info, err := r.Stat(src); err != nil || !info.Mode().IsRegular() {
					t.Fatalf("stat at depth %d: %v, %v", depth, info, err)
				}
			} else if data, err := r.Read(src); err != nil || string(data) != "f\n" {
				t.Fatalf("read at depth %d: %q, %v", depth, data, err)
			}
		}
	}
}

// A read of a deep path costs its depth, not the square of it: the same
// reads four times as deep make at most five times the allocations, where
// a look at each name of the path by its whole path from the root, as
// resolve made, made sixteen times as many. Within the directories the
// chain holds open, 16 and 64 deep, they allocate at most five times the
// bytes too; past them each read opens its directories again, and os.Root
// names each by its whole path, so the bytes grow faster there. Counts,
// not time, so it holds on a loaded node and under -race, where one
// lookup in a deep directory costs more the deeper it is. Past maxChain
// the open directories slide down with the read, which 512 deep crosses.
// A Stat and a Read 512 deep look up no more than three paths each by the
// whole path (locate), where a step by the whole path looks up each prefix.
// Planted breaks: each step looked up by its whole path (t.at of the path
// so far), which the count of located bytes sees, and the chain held open
// no deeper than maxChain, which looked past it by the rest of the path.
func TestADeepReadCostsItsDepth(t *testing.T) {
	quarter, whole := deepReads(t, 128, 20), deepReads(t, 512, 20)
	a1, a4 := testing.AllocsPerRun(3, quarter), testing.AllocsPerRun(3, whole)
	if a4 > 5*a1 {
		t.Errorf("reads 512 directories deep made %.0f allocations, over five times the %.0f of 128 deep", a4, a1)
	}
	quarter, whole = deepReads(t, 16, 20), deepReads(t, 64, 20)
	quarter() // the first reads open the directories
	whole()
	b1, b4 := extracttest.Allocated(quarter), extracttest.Allocated(whole)
	if b4 > 5*b1 {
		t.Errorf("reads 64 directories deep allocated %d bytes, over five times the %d of 16 deep", b4, b1)
	}
	located := 0
	locating = func(rel string) { located += len(rel) }
	defer func() { locating = nil }()
	deepReads(t, 512, 2)()
	if most := 2 * 3 * len(strings.Repeat("d/", 512)+"f"); located > most {
		t.Errorf("a Stat and a Read 512 directories deep looked up %d bytes of paths by the whole path, over %d, three paths each", located, most)
	}
}

// linkedTree is a tree generated from seed: directories a, b and c up to
// five deep with files in them, links among them with . and .., into the
// root by its absolute path, out of it, through the root's parent by its
// name, to themselves and to nothing, and a chain deep of 140 directories
// with links that climb back above the chain's open window (back, 63 up),
// jump to the top of it by an absolute path, leave the root, loop, and go
// across into a second chain. It returns the root and about 300 paths to
// read, half of them in deep, 17 of those to a file.
func linkedTree(t *testing.T, seed uint64) (string, []string) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 452))
	root := t.TempDir()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	pick := func(from []string) string { return from[rng.IntN(len(from))] }
	dirs := []string{"."}
	for range 25 {
		n := filepath.Join(pick(dirs), pick([]string{"a", "b", "c"}))
		if strings.Count(n, "/") <= 4 && !slices.Contains(dirs, n) && os.MkdirAll(filepath.Join(root, n), 0o750) == nil {
			dirs = append(dirs, n)
		}
	}
	for range 30 {
		n := filepath.Join(pick(dirs), pick([]string{"fa", "fb", "fc"}))
		if err := os.WriteFile(filepath.Join(root, n), []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 20 {
		target := pick([]string{real + "/" + pick(dirs), "/etc", real + "/../" + filepath.Base(real) + "/a", "../" + filepath.Base(real) + "/b", "l0"})
		if rng.IntN(2) == 0 {
			var parts []string
			for k := rng.IntN(4) + 1; k > 0; k-- {
				parts = append(parts, pick([]string{"..", ".", "a", "b", "c", "fa", "fb", "l1", "l2"}))
			}
			target = strings.Join(parts, "/")
		}
		_ = os.Symlink(target, filepath.Join(root, pick(dirs), fmt.Sprintf("l%d", rng.IntN(4)))) // a name taken is passed over
	}
	links := map[int][2]string{
		3:   {"x", "d/d/f"},
		66:  {"back", strings.Repeat("../", 63)},
		70:  {"up", "../../.."},
		100: {"abs", real + "/deep/d/d/d"},
		101: {"out", strings.Repeat("../", 200) + "etc"},
		102: {"loop", "loop"},
		110: {"side", strings.Repeat("../", 111) + "deep2/" + strings.Repeat("d/", 70)},
		130: {"absout", "/tmp"},
	}
	for _, c := range []struct {
		name  string
		depth int
		links map[int][2]string
	}{{"deep", 140, links}, {"deep2", 80, nil}} {
		if err := os.Mkdir(filepath.Join(root, c.name), 0o750); err != nil {
			t.Fatal(err)
		}
		r, err := os.OpenRoot(filepath.Join(root, c.name))
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= c.depth; i++ {
			if err := r.Mkdir("d", 0o750); err != nil {
				t.Fatal(err)
			}
			next, err := r.OpenRoot("d")
			_ = r.Close()
			if err != nil {
				t.Fatal(err)
			}
			r = next
			if l, ok := c.links[i]; ok {
				err = r.Symlink(l[1], l[0])
			}
			if err == nil && (i%10 == 0 || i == c.depth) {
				err = r.WriteFile("f", []byte(fmt.Sprintf("%s@%d", c.name, i)), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		_ = r.Close()
	}
	var paths []string
	for range 150 {
		var parts []string
		for k := rng.IntN(6) + 1; k > 0; k-- {
			parts = append(parts, pick([]string{"a", "b", "c", "fa", "fb", "fc", "l0", "l1", "l2", "l3", "..", ".", "deep", "x"}))
		}
		paths = append(paths, strings.Join(parts, "/"))
	}
	ends := []string{"f", "x", "back/d/d/f", "back/..", "up", "up/d/d/f", "abs/d/f", "abs", "out", "loop", "side/f", "side/../f", "absout", "nope", "f/x", "..", "d", "."}
	for range 150 {
		paths = append(paths, "deep/"+strings.Repeat("d/", rng.IntN(141))+pick(ends))
	}
	// Reads that land on a file: each of deep's files, and one through each
	// of back, up and side.
	for k := 9; k < 140; k += 10 {
		paths = append(paths, "deep/"+strings.Repeat("d/", k)+"d/f")
	}
	paths = append(paths, "deep/"+strings.Repeat("d/", 66)+"back/"+strings.Repeat("d/", 7)+"f",
		"deep/"+strings.Repeat("d/", 70)+"up/d/d/d/f", "deep/"+strings.Repeat("d/", 110)+"side/"+strings.Repeat("d/", 10)+"f")
	return root, paths
}

// readsOf is what Read, Stat and Resolved give for each path, the
// Reader's for path i as reader(i) gives it, taken in order.
func readsOf(paths []string, order []int, reader func(i int) *Reader) []string {
	out := make([]string, len(paths))
	for _, i := range order {
		r, s := reader(i), Source{File: paths[i], Limit: 1 << 20}
		data, err := r.Read(s)
		line := fmt.Sprintf("read %q %v", data, err)
		info, err := r.Stat(s)
		if err == nil {
			line += fmt.Sprintf("; stat %v", info.Mode().Type())
		} else {
			line += fmt.Sprintf("; stat %v", err)
		}
		rel, err := r.Resolved(s)
		out[i] = line + fmt.Sprintf("; resolved %q %v", rel, err)
	}
	return out
}

// Where a read lands and what it reads does not depend on what the
// chain holds: over generated trees with links in and out, and a chain
// 140 deep whose links climb back above the directories held open, one
// Reader that reads every path in a shuffled order, holding 1 or 3
// directories open, gives what a fresh Reader gives each path, and every
// file it reads is the one the kernel reads there, inside the root.
// Planted break: open taking a directory above the open ones from the
// deepest open, not from the root, which looked in a directory it had
// not opened.
func TestAReadDoesNotDependOnWhatTheChainHolds(t *testing.T) {
	for _, seed := range []uint64{1, 2} {
		root, paths := linkedTree(t, seed)
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		inOrder := make([]int, len(paths))
		for i := range inOrder {
			inOrder[i] = i
		}
		want := readsOf(paths, inOrder, func(int) *Reader {
			r, err := OpenReader(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.Close)
			return r
		})
		shuffled := slices.Clone(inOrder)
		rand.New(rand.NewPCG(seed, 7)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		for _, most := range []int{1, 3} {
			r, err := OpenReader(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			r.t.dirs.most = most
			got := readsOf(paths, shuffled, func(int) *Reader { return r })
			r.Close()
			for i := range paths {
				if got[i] != want[i] {
					t.Errorf("seed %d, %d open: %s: %s; a fresh Reader: %s", seed, most, paths[i], got[i], want[i])
				}
			}
		}
		read := 0
		for i, p := range paths {
			data, err := Source{File: p, Limit: 1 << 20}.Read(t.Context(), root)
			if err != nil {
				continue
			}
			read++
			full := filepath.Join(root, filepath.Clean(p))
			at, atErr := filepath.EvalSymlinks(full)
			kernel, kernelErr := os.ReadFile(full)
			if atErr != nil || !within(real, at) || kernelErr != nil || !bytes.Equal(data, kernel) {
				t.Errorf("seed %d: %s reads %q (%s), where the kernel reads %q, %v at %s", seed, p, data, want[i], kernel, kernelErr, at)
			}
		}
		if read < 17 {
			t.Errorf("seed %d: %d of %d paths read, too few to hold against the kernel", seed, read, len(paths))
		}
		t.Logf("seed %d: %d of %d paths read", seed, read, len(paths))
	}
}
