package plugin

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// slowOnly skips t under -race, -short and Gremlins' mutation tag, and
// make slow runs it once, plain, from the Makefile's SLOW_TESTS, which
// scripts/slowtests lists from the tests that call it
// (extracttest.SlowOnly). It is for a test that times a walk of hundreds
// of thousands of directories.
func slowOnly(t *testing.T) {
	t.Helper()
	extracttest.SlowOnly(t)
}

// builtOne is the extractor of raw, an entry of key's kind under root, built
// once so a test can time its Extract alone.
func builtOne(t *testing.T, root, key, raw string) check.Extractor {
	t.Helper()
	set := openSet(t, root)
	x, err := set.Kind(context.Background(), key).Build(entries(t, set, key, raw)[0])
	if err != nil {
		t.Fatalf("build %s: %v", raw, err)
	}
	return x
}

// diamond writes below root/g a chain of chain directories c0, c1, ...,
// each holding one link n to the next, the last to d0, and a diamond of
// levels directories d0, d1, ..., each but the last holding two links x
// and y to the next. A deep pattern from g/c0, or from g/d0 with no chain,
// enters 2^levels - 1 directories of the diamond, each by every path of
// links to it, from 2 * (levels - 1) + chain links. Each link is relative,
// as a repository holds it.
func diamond(t *testing.T, root string, chain, levels int) {
	t.Helper()
	diamondBelow(t, root, 0, chain, levels)
}

// diamondBelow is diamond with its directories placed under real nested
// directories g/p/p/..., one p for each of below, and a link g/start to the
// first of them, c0 or d0 with no chain: a deep pattern from g/start
// walks the diamond by paths as short as diamond's, but every directory it
// enters lies below + 2 names deep once its links resolve.
func diamondBelow(t *testing.T, root string, below, chain, levels int) {
	t.Helper()
	prefix := strings.Repeat("p/", below)
	g := filepath.Join(root, "g", filepath.FromSlash(prefix))
	link := func(to, at string) {
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(name string) string {
		p := filepath.Join(g, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for i := range chain {
		next := "../c" + strconv.Itoa(i+1)
		if i == chain-1 {
			next = "../d0"
		}
		link(next, filepath.Join(mkdir("c"+strconv.Itoa(i)), "n"))
	}
	for i := range levels {
		d := mkdir("d" + strconv.Itoa(i))
		if i < levels-1 {
			next := "../d" + strconv.Itoa(i+1)
			link(next, filepath.Join(d, "x"))
			link(next, filepath.Join(d, "y"))
		}
	}
	first := "d0"
	if chain > 0 {
		first = "c0"
	}
	link(prefix+first, filepath.Join(root, "g", "start"))
}

// The walks of an entry's deep patterns enter at most maxDirs directories
// together, counting every path a link makes to one, and a walk that would
// enter more is refused, naming the bound. A diamond of six levels makes a
// walk enter 63 directories: it is taken under a bound of 63 and refused
// under 62, and two patterns over it, 126 together, are refused under 125.
// Planted breaks: the count dropped, which took the diamond under every
// bound; the count at the bound itself (>=), which refused 63 under 63;
// the count kept per walk, which took two walks of 63 under 125.
func TestADeepPatternsWalksEnterAtMostMaxDirs(t *testing.T) {
	root := newRepo(t, map[string]string{"e": "e"}, "delver")
	diamond(t, root, 0, 6)
	for _, c := range []struct {
		patterns string
		dirs     int
		refused  bool
	}{
		{"g/d0/**/*.yml", 63, false},
		{"g/d0/**/*.yml", 62, true},
		{"g/d0/**/*.yml,g/d0/**/*.txt", 126, false},
		{"g/d0/**/*.yml,g/d0/**/*.txt", 125, true},
	} {
		func() {
			defer func(d int) { maxDirs = d }(maxDirs)
			maxDirs = c.dirs
			vals, err := extractOne(t, root, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+c.patterns+`"}}`)
			want := "enter more than " + strconv.Itoa(c.dirs) + " directories, the limit of a walk"
			switch {
			case c.refused && (err == nil || !strings.Contains(err.Error(), want)):
				t.Errorf("%s under %d: got %q, %v; want refused with %q", c.patterns, c.dirs, texts(vals), err, want)
			case !c.refused && err != nil:
				t.Errorf("%s under %d: %v", c.patterns, c.dirs, err)
			}
		}()
	}
}

// A deep walk's time is bounded by the directories it enters, each looked
// at from the directory above it, however many links lead to it and
// however deep it lies once they resolve: the review's diamond of 17
// directories and 32 links, 131071 entered, is taken, and one of 18 levels
// below a chain of 40 links, so 58 links deep at its bottom, is refused at
// the default bound of 200000, with the diamond at the root and with it
// placed 64 and 128 directories deep. On the slower build node they took
// 12 s, 19 s, 26 s and 33 s of CPU, about 100 us a directory at the root
// and 0.55 us more for each directory of depth, and the diamond of 10
// levels 128 deep 0.23 s; the walk of c794852d2 took that one 92 s, 90 ms
// a directory. Each is held to about twice its time by CPU time
// (extracttest.WithinTime); make slow runs it. Planted breaks: belowDir
// going down by the walk's path, so every look followed every link on the
// way again, which took the review's diamond past its bound; the walk of
// c794852d2, which looked at each name from the root by its resolved path
// (Reader.Stat, Reader.Resolved and Reader.Matching), which took the
// diamond of 10 levels past its bound; LeftOut cleaning each directory
// above a path again, which took the bound 128 deep to 50 s, is
// TestLeftOutCostsAPathsLengthOnce's.
func TestADeepPatternsWalkIsBoundedInTime(t *testing.T) {
	slowOnly(t)
	for _, c := range []struct {
		name                 string
		below, chain, levels int
		patterns, error      string
		bound                time.Duration
	}{
		{"review's diamond", 0, 0, 17, "g/d0/**/*.yml", "", 30 * time.Second},
		{"at the bound", 0, 40, 18, "g/c0/**/*.yml", "enter more than 200000 directories", 45 * time.Second},
		{"at the bound 64 deep", 64, 40, 18, "g/start/**/*.yml", "enter more than 200000 directories", 60 * time.Second},
		{"at the bound 128 deep", 128, 40, 18, "g/start/**/*.yml", "enter more than 200000 directories", 75 * time.Second},
		{"128 deep with 1023 directories", 128, 0, 10, "g/start/**/*.yml", "", 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newRepo(t, map[string]string{"e": "e"}, "delver")
			diamondBelow(t, root, c.below, c.chain, c.levels)
			x := builtOne(t, root, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+c.patterns+`"}}`)
			extracttest.WithinTime(t, c.bound, func() {
				_, err := x.Extract(t.Context(), root)
				switch {
				case c.error == "" && err != nil:
					t.Error(err)
				case c.error != "" && (err == nil || !strings.Contains(err.Error(), c.error)):
					t.Errorf("got %v; want refused with %q", err, c.error)
				}
			}, nil)
		})
	}
}

// A path a pattern matches that is no UTF-8 is refused, at every depth and
// under protocol 3's * as under 8's **: a request's JSON writes each bad
// byte as U+FFFD, so g/a\xfe.yml and g/a\xff.yml would reach the plugin as
// two files of one name that is neither's. Planted break: checkListed
// taking a path that is no UTF-8, which sent both under g/a�.yml.
func TestAPatternRefusesAPathThatIsNoUTF8(t *testing.T) {
	for _, c := range []struct{ key, file, patterns string }{
		{"searcher", "g/a\xfe.yml", "g/*.yml"},
		{"delver", "g/a\xfe.yml", "g/*.yml"},
		{"delver", "g/a\xfe.yml", "g/**/*.yml"},
		{"delver", "g/s/t/a\xfe.yml", "g/**"},
		{"delver", "g/a\xfe/x.yml", "g/**/x.yml"},
	} {
		twin := strings.ReplaceAll(c.file, "\xfe", "\xff")
		root := newRepo(t, map[string]string{c.file: "1", twin: "2", "e": "e"}, c.key)
		vals, err := extractOne(t, root, c.key, `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "`+c.patterns+`"}}`)
		if err == nil || !strings.Contains(err.Error(), "is no UTF-8") {
			t.Errorf("%s %s over %q: got %q, %v; want refused as no UTF-8", c.key, c.patterns, c.file, texts(vals), err)
		}
	}
}

// A deep walk checks a directory it goes down into, with a message that
// says so, and a file only once the pattern matches it: a directory g/d\x1b
// is refused under g/**/*.yml though it holds no .yml file, since nothing
// below it could be sent, and a file g/n\x1b.txt the pattern does not
// match is passed over. The refusal names a directory, for a control
// character and for a name that is no UTF-8, and says nothing of a
// request, which never carries a directory's path. Planted breaks: below
// checking every listed name as a match before it looks at it, which
// refused n\x1b.txt; belowDir going down without the check, which took the
// directory; belowDir checking the path as a file's (checkListed), which
// named a file and a request's JSON.
func TestADeepWalkChecksADirectoryAndAMatchedFile(t *testing.T) {
	root := newRepo(t, map[string]string{"g/a.yml": "a", "g/n\x1b.txt": "n", "e": "e"}, "delver")
	got := sentPaths(sentTo(t, root, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "g/**/*.yml"}}`))
	if want := []string{"e", "g/a.yml"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	for _, c := range []struct{ dir, says string }{
		{"g/d\x1b", "holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on; rename the directory"},
		{"g/d\xfe", "is no UTF-8; rename the directory"},
	} {
		root := newRepo(t, map[string]string{"g/a.yml": "a", c.dir + "/n.txt": "n", "e": "e"}, "delver")
		vals, err := extractOne(t, root, "delver", `{"file": "e", "word": "w", "mode": "search", "tags": {"dir": ".", "patterns": "g/**/*.yml"}}`)
		want := "its walk goes down into a directory whose path errata does not read: delver: directory " + core.Quote(c.dir) + " " + c.says
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "request") {
			t.Errorf("%q: got %q, %v; want refused with %q and no word of a request", c.dir, texts(vals), err, want)
		}
	}
}
