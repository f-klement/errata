package core

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core/gitindex"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// countReads counts the reads of git's index from here to the end of the
// test (readGitIndex swapped).
func countReads(tb testing.TB) *atomic.Int64 {
	tb.Helper()
	var n atomic.Int64
	was := readGitIndex
	tb.Cleanup(func() { readGitIndex = was })
	readGitIndex = func(top string, l gitindex.Limits) (gitindex.Index, error) {
		n.Add(1)
		return was(top, l)
	}
	return &n
}

// indexRepo is a repository of files tracked files, spread over one
// directory for each of rules rules, d00/f0000.yaml and on, and of a
// fixture of one tracked file for each rule, .errata/witness/w00/a.yaml
// and on, built with git.
func indexRepo(tb testing.TB, files, rules int) string {
	tb.Helper()
	root := tb.TempDir()
	write := func(name string) {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a: 1\n"), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	for i := range files {
		write(fmt.Sprintf("d%02d/f%04d.yaml", i%rules, i))
	}
	for w := range rules {
		write(fmt.Sprintf(".errata/witness/w%02d/a.yaml", w))
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.CommandContext(tb.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			tb.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

// runRules is one run over root as the engine runs rules: under one
// check.WithRun, each rule lists its glob and its witness's (runRule).
func runRules(tb testing.TB, root string, held []*os.Root) {
	tb.Helper()
	ctx := check.WithRun(tb.Context())
	for w, dir := range held {
		runRule(tb, ctx, root, w, dir)
	}
}

// runRule is rule w of indexRepo under ctx: it lists its glob,
// d00/*.yaml for rule 0, and its witness, held as the engine holds it
// (OnFixture) in dir, lists *.yaml in its fixture. It is what the two
// lists named, joined with spaces.
func runRule(tb testing.TB, ctx context.Context, root string, w int, dir *os.Root) string {
	tb.Helper()
	names, err := listRule(ctx, root, w, dir)
	if err != nil {
		tb.Fatal(err)
	}
	return names
}

// holdFixtures is the directory of each of the rules fixtures of
// indexRepo, open, as the engine holds a witness's fixture.
func holdFixtures(tb testing.TB, root string, rules int) []*os.Root {
	tb.Helper()
	held := make([]*os.Root, rules)
	for w := range rules {
		dir, err := os.OpenRoot(filepath.Join(root, ".errata", "witness", fmt.Sprintf("w%02d", w)))
		if err != nil {
			tb.Fatal(err)
		}
		tb.Cleanup(func() { _ = dir.Close() })
		held[w] = dir
	}
	return held
}

// benchRunIndex is runRules over root, whose fixtures are held, and the
// reads of git's index each run makes, as index-reads/op.
func benchRunIndex(b *testing.B, root string, held []*os.Root) {
	b.Helper()
	reads := countReads(b)
	b.ReportAllocs()
	for b.Loop() {
		runRules(b, root, held)
	}
	b.ReportMetric(float64(reads.Load())/float64(b.N), "index-reads/op")
}

// BenchmarkRunIndex is a run of 50 rules over a repository of 1000 tracked
// files, each with a glob and a witness.
func BenchmarkRunIndex(b *testing.B) {
	root := indexRepo(b, 1000, 50)
	benchRunIndex(b, root, holdFixtures(b, root, 50))
}

// A run reads git's index once per repository top in each generation: a
// run of three rules, each with a glob and a witness, reads it once, and
// lists what a read outside the run lists; with a check in place between
// the first two rules (check.Wrote) it reads it twice, and a file
// untracked by that check is gone from the second rule's glob; outside a
// run every List and every witness reads it. Planted break: fixtureIndex
// reading the index outside the run (rootIndex under
// context.Background()), which read it four times.
func TestGitsIndexIsReadOncePerRunGeneration(t *testing.T) {
	root := indexRepo(t, 6, 3)
	held := holdFixtures(t, root, 3)
	reads := countReads(t)
	var outside []string
	for w, dir := range held {
		outside = append(outside, runRule(t, t.Context(), root, w, dir))
	}
	if n := reads.Swap(0); n != 6 {
		t.Errorf("three rules outside a run read the index %d times, want 6, one for each glob and each witness", n)
	}
	ctx := check.WithRun(t.Context())
	for w, dir := range held {
		if got := runRule(t, ctx, root, w, dir); got != outside[w] {
			t.Errorf("rule %d in a run listed %q, want %q as outside one", w, got, outside[w])
		}
	}
	if n := reads.Swap(0); n != 1 {
		t.Errorf("three rules in one run read the index %d times, want 1", n)
	}
	ctx = check.WithRun(t.Context())
	runRule(t, ctx, root, 0, held[0])
	cmd := exec.CommandContext(t.Context(), "git", "rm", "-q", "--cached", "d01/f0001.yaml")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git rm: %v\n%s", err, out)
	}
	check.Wrote(ctx)
	if got, want := runRule(t, ctx, root, 1, held[1]), "d01/f0004.yaml a.yaml"; got != want {
		t.Errorf("rule 1 after a check in place untracked d01/f0001.yaml listed %q, want %q", got, want)
	}
	runRule(t, ctx, root, 2, held[2])
	if n := reads.Load(); n != 2 {
		t.Errorf("three rules with a check in place after the first read the index %d times, want 2", n)
	}
}

// A refusal of the index is shared as a value is, and reads as it does
// outside a run: a root that no repository holds is refused by every
// List of a run with the message a List outside one gives, from one read.
func TestARefusalOfGitsIndexIsSharedInTheRun(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := CheckFiles("yaml", []string{"*.yaml"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, want := f.List(t.Context(), root)
	if !errors.Is(want, gitindex.ErrNoRepository) {
		t.Fatalf("a List outside a repository: %v, want ErrNoRepository", want)
	}
	reads := countReads(t)
	ctx := check.WithRun(t.Context())
	for range 2 {
		if _, err := f.List(ctx, root); err == nil || err.Error() != want.Error() || !errors.Is(err, gitindex.ErrNoRepository) {
			t.Errorf("a List in a run outside a repository: %v, want %v", err, want)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("two Lists in a run read the index %d times, want 1", n)
	}
}

// Rules that run at once in a run share one read of git's index: eight
// at once each list their glob and their witness's, which read it once,
// and each lists what it lists alone (run under -race).
func TestRulesAtOnceShareOneReadOfGitsIndex(t *testing.T) {
	const rules = 8
	root := indexRepo(t, 16, rules)
	held := holdFixtures(t, root, rules)
	want := make([]string, rules)
	for w, dir := range held {
		want[w] = runRule(t, t.Context(), root, w, dir)
	}
	reads := countReads(t)
	ctx := check.WithRun(t.Context())
	got := make([]string, rules)
	errs := make([]error, rules)
	var wg sync.WaitGroup
	for w, dir := range held {
		wg.Go(func() { got[w], errs[w] = listRule(ctx, root, w, dir) })
	}
	wg.Wait()
	for w := range rules {
		if errs[w] != nil || got[w] != want[w] {
			t.Errorf("rule %d at once: %q, %v, want %q", w, got[w], errs[w], want[w])
		}
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("%d rules at once read the index %d times, want 1", rules, n)
	}
}

// listRule is runRule with its error returned, for a goroutine to call.
func listRule(ctx context.Context, root string, w int, dir *os.Root) (string, error) {
	f, err := CheckFiles("yaml", []string{fmt.Sprintf("d%02d/*.yaml", w)}, 0)
	if err != nil {
		return "", err
	}
	files, err := f.List(ctx, root)
	if err != nil {
		return "", err
	}
	fixture := filepath.Join(root, ".errata", "witness", fmt.Sprintf("w%02d", w))
	on, err := OnFixture(check.OnWitness(ctx, root), fixture, dir)
	if err != nil {
		return "", err
	}
	g, err := CheckFiles("yaml", []string{"*.yaml"}, 0)
	if err != nil {
		return "", err
	}
	fixed, err := g.List(on, fixture)
	if err != nil {
		return "", err
	}
	var names []string
	for _, n := range append(files, fixed...) {
		names = append(names, n.File)
	}
	return strings.Join(names, " "), nil
}

// Within and Below leave the index a run shares as it was: the paths a
// glob matches and an entry's lookup are the same after each as before,
// and so is what the next read of the run hands back. Planted breaks:
// entriesWithin and entriesBelow cutting the paths in the entries they
// were given (entries[:0]), which changed the shared index, and cutLeft
// cutting what a sparse checkout leaves out in place (left[:0]).
func TestCutsLeaveTheSharedIndexUnchanged(t *testing.T) {
	root := indexRepo(t, 4, 2)
	top, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := check.WithRun(t.Context())
	ix, err := readIndex(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	want := globbedOf(t, ix)
	if _, err := ix.Within("d00"); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Below(".errata/witness/w01"); err != nil {
		t.Fatal(err)
	}
	again, err := readIndex(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []gitindex.Index{ix, again} {
		if got := globbedOf(t, x); got != want {
			t.Errorf("the shared index after Within and Below: %q, want %q", got, want)
		}
		if _, ok := x.Lookup(".errata/witness/w01/a.yaml"); !ok {
			t.Error("the shared index after Below lost .errata/witness/w01/a.yaml")
		}
	}
	sparseCutsLeaveTheSharedIndexUnchanged(t)
}

// sparseCutsLeaveTheSharedIndexUnchanged is TestCutsLeaveTheSharedIndexUnchanged
// in a sparse checkout, whose index lists what the checkout leaves out
// too: Within and Below leave that list as it was, in the index and in the
// next read of the run.
func sparseCutsLeaveTheSharedIndexUnchanged(t *testing.T) {
	t.Helper()
	// Cone mode keeps every file directly inside a kept directory's parents,
	// so w/a is checked out and w/d/e, below the witness but outside the
	// cone w/k, is left out: Below's cut of the shared list is not empty.
	files := map[string]string{"top": "", "in/a": "", "in/c": "", "out/x/b": "",
		"out/.errata/witness/w/a": "", "out/.errata/witness/w/k/f": "", "out/.errata/witness/w/d/e": ""}
	top, err := filepath.EvalSymlinks(extracttest.Sparse(t, files, false, "in", "out/.errata/witness/w/k"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := check.WithRun(t.Context())
	ix, err := readIndex(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%v", ix.Paths())
	if _, err := ix.Within("out"); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Below("out/.errata/witness/w"); err != nil {
		t.Fatal(err)
	}
	again, err := readIndex(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []gitindex.Index{ix, again} {
		if got := fmt.Sprintf("%v", x.Paths()); got != want {
			t.Errorf("the sparse index's paths after Within and Below: %s, want %s", got, want)
		}
		for _, p := range []string{"out/x/b", "out/.errata/witness/w/d/e"} {
			if at, ok := x.LeftOut(p); !ok || at != p {
				t.Errorf("the sparse index after Within and Below: LeftOut(%s) = %q, %v, want %s, true", p, at, ok, p)
			}
		}
	}
}

// BenchmarkRunIndex's run reads git's index once, so a return to a read
// for each glob or witness fails make test and not only a reader of the
// numbers. Planted break: fixtureIndex reading the index outside the run.
func TestBenchmarkRunIndexReadsTheIndexOnce(t *testing.T) {
	root := indexRepo(t, 1000, 50)
	held := holdFixtures(t, root, 50)
	bt := flag.Lookup("test.benchtime")
	was := bt.Value.String()
	if err := bt.Value.Set("1x"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bt.Value.Set(was) }()
	r := testing.Benchmark(func(b *testing.B) {
		b.Helper()
		benchRunIndex(b, root, held)
	})
	if n := r.Extra["index-reads/op"]; n != 1 {
		t.Errorf("BenchmarkRunIndex: %v index-reads/op, want 1", n)
	}
}

// A read that misses in a sparse checkout takes the run's read of git's
// index too (tree.leftOut): a glob and then a Stat of a file the checkout
// leaves out read it once in a run, and twice outside one, with the same
// refusal. Planted break: openTree's gitIndexOnce under
// context.Background(), which read it twice in the run.
func TestASparseLookupSharesTheRunsReadOfGitsIndex(t *testing.T) {
	top := extracttest.Sparse(t, map[string]string{"top": "", "in/a": "", "out/b": ""}, false, "in")
	f, err := CheckFiles("yaml", []string{"in/*"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	reads := countReads(t)
	stat := func(ctx context.Context) error {
		if _, err := f.List(ctx, top); err != nil {
			t.Fatal(err)
		}
		_, err := Source{File: "out/b", Limit: DefaultMaxBytes}.Stat(ctx, top)
		return err
	}
	want := stat(t.Context())
	extracttest.WantError(t, want, "sparse checkout")
	if n := reads.Swap(0); n != 2 {
		t.Errorf("a glob and a sparse lookup outside a run read the index %d times, want 2", n)
	}
	if err := stat(check.WithRun(t.Context())); err == nil || err.Error() != want.Error() {
		t.Errorf("a sparse lookup in a run: %v, want %v", err, want)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("a glob and a sparse lookup in a run read the index %d times, want 1", n)
	}
}

// Each repository top has its own read in a run: a glob over two
// repositories in one run lists each one's files. Planted break: one key
// for every top, which listed the first repository's files for the second.
func TestEachRepositoryHasItsOwnReadInTheRun(t *testing.T) {
	one := indexRepo(t, 2, 1)
	two := indexRepo(t, 4, 1)
	f, err := CheckFiles("yaml", []string{"d00/*.yaml"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := check.WithRun(t.Context())
	for _, c := range []struct{ root, want string }{
		{one, "d00/f0000.yaml d00/f0001.yaml"},
		{two, "d00/f0000.yaml d00/f0001.yaml d00/f0002.yaml d00/f0003.yaml"},
	} {
		files, err := f.List(ctx, c.root)
		var names []string
		for _, n := range files {
			names = append(names, n.File)
		}
		if got := strings.Join(names, " "); err != nil || got != c.want {
			t.Errorf("a glob at %s in a run: %q, %v, want %q", c.root, got, err, c.want)
		}
	}
}
