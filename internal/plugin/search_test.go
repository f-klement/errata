package plugin

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// buildOne builds the one entry raw of key's kind in root, and returns the
// extractor's error, a config error, as config would get it.
func buildOne(t *testing.T, root, key, raw string) error {
	t.Helper()
	set := openSet(t, root)
	s := entries(t, set, key, raw)[0]
	_, err := set.Kind(context.Background(), key).Build(s)
	return err
}

// sent is what the fake's mode search returns to searcher: path=data for
// each file of the extract request, in its order.
func sent(t *testing.T, root, raw string) []string {
	t.Helper()
	return sentTo(t, root, "searcher", raw)
}

// sentTo is sent for the fake plugin key, and after the files "not a
// dir: " and each path of the request's not_dirs.
func sentTo(t *testing.T, root, key, raw string) []string {
	t.Helper()
	vals, err := extractOne(t, root, key, raw)
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return texts(vals)
}

// The ruff case: the entry lists pyproject.toml, ruff.toml is there too,
// and ruff reads ruff.toml first. errata sends the file the entry lists,
// then each searched path that is there, so the plugin sees the file the
// tool reads; .ruff.toml, which is not there, is passed over. Planted
// breaks: readSet sending no searched path, which sent pyproject.toml
// alone; a searched path that is not there refused as an entry's file is.
func TestASearchSendsTheFileTheEntryDoesNotList(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}, "searcher")
	got := sent(t, root, `{"file": "pyproject.toml", "word": "w", "mode": "search", "names": [".ruff.toml", "ruff.toml", "pyproject.toml"], "tags": {"dir": "."}}`)
	want := []string{"pyproject.toml=p\n", "ruff.toml=r\n"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// A search with no dir starts from the directory of the entry's file and
// walks up to the root, nearest first, and a file the entry and a search
// both name is sent once. Planted breaks: Up ignored, which sent nothing
// above pkg; the seen check dropped from add, which sent
// pkg/pyproject.toml twice.
func TestASearchWalksUpFromTheEntrysFile(t *testing.T) {
	root := newRepo(t, map[string]string{"pkg/pyproject.toml": "p\n", "pkg/x": "", "ruff.toml": "r\n"}, "searcher")
	got := sent(t, root, `{"file": "pkg/pyproject.toml", "word": "w", "mode": "search", "names": ["ruff.toml", "pyproject.toml"], "tags": {"up": "1"}}`)
	want := []string{"pkg/pyproject.toml=p\n", "ruff.toml=r\n"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// An entry that only searches names no file of its own, and its walk
// stops at the root: a ruff.toml in the directory above the root is never
// read. Planted break: the walk going on to .. (path.Join(start, "..")
// until ".."), which made the entry fail to load on ../ruff.toml rather
// than send what the root holds.
func TestAWalkStopsAtTheRoot(t *testing.T) {
	root := newRepo(t, map[string]string{"a/b/ruff.toml": "ab\n", "ruff.toml": "top\n"}, "searcher")
	if err := os.WriteFile(filepath.Join(filepath.Dir(root), "ruff.toml"), []byte("above\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := sent(t, root, `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "a/b", "up": "1"}}`)
	want := []string{"a/b/ruff.toml=ab\n", "ruff.toml=top\n"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// An entry's file that a search names in another spelling reaches the
// plugin once, under the searched name, which is the name a plugin looks
// the file up by: an EditorConfig plugin that looks for src/.editorconfig
// and never finds it answers from the root's file. The same holds for a
// name a pattern matches: a plugin that looks up each file *.go matched
// finds src/a.go, which the entry names as ./src/a.go. Planted breaks:
// named sending the entry's file as the config spells it, which sent
// ./src/.editorconfig and never src/.editorconfig, and ./src/a.go beside
// src/a.go; that with put marking the clean name sent, as before the fix,
// which sent ./src/a.go and never src/a.go.
func TestAnEntrysFileInAnotherSpellingIsSentUnderTheSearchedName(t *testing.T) {
	root := newRepo(t, map[string]string{".editorconfig": "r\n", "src/.editorconfig": "s\n", "src/a.go": "a\n", "src/b.go": "b\n"}, "searcher")
	for _, row := range []struct {
		name, file, search string
		want               []string
	}{
		{"names", "src/.editorconfig", `"names": [".editorconfig"], "tags": {"up": "1"}`, []string{"src/.editorconfig=s\n", ".editorconfig=r\n"}},
		{"patterns", "src/a.go", `"tags": {"patterns": "*.go"}`, []string{"src/a.go=a\n", "src/b.go=b\n"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, base := path.Split(row.file)
			for _, file := range []string{row.file, "./" + row.file, dir + "./" + base, dir + "/" + base, dir + "../" + dir + base} {
				got := sent(t, root, `{"file": "`+file+`", "word": "w", "mode": "search", `+row.search+`}`)
				if !slices.Equal(got, row.want) {
					t.Errorf("file %s: sent %q, want %q", file, got, row.want)
				}
			}
		})
	}
}

// The directories of a walk are the start and each one above it to the
// root, and a search that does not walk looks in its start alone. Planted
// break: the same walk to .. as above.
func TestDirsOfAWalk(t *testing.T) {
	s := &Spec{plugin: &Plugin{}}
	dir := "a/b"
	for search, want := range map[*wire.Search][]string{
		{Dir: &dir, Up: true}: {"a/b", "a", "."},
		{Dir: &dir}:           {"a/b"},
	} {
		got, err := s.dirs(*search)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("up %v: %q, %v; want %q", search.Up, got, err, want)
		}
	}
}

// A searched path that is no file an entry could name, such as a drive on
// Windows, does not load, and neither does a search from the entry's file
// on an entry that names none. Planted breaks: core.CheckSource dropped
// from addPaths; dirs starting an entry with no file from the root.
func TestASearchErrataWouldNotReadDoesNotLoad(t *testing.T) {
	root := newRepo(t, nil, "searcher")
	for raw, want := range map[string]string{
		`{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "C:"}}`: "searches a path errata does not read",
		`{"word": "w", "mode": "search", "names": ["ruff.toml"]}`:                        "the entry names no file:",
	} {
		if err := buildOne(t, root, "searcher", raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", raw, err, want)
		}
	}
}

// A walk that names more than wire.MaxCandidates paths does not load, and
// its stop names count: 300 names and 300 stop names in two directories
// are 1200 paths. Planted breaks: the bound check dropped from
// checkPaths; the stop names left out of checkPaths.
func TestASearchIsBounded(t *testing.T) {
	root := newRepo(t, nil, "searcher")
	names := make([]string, 0, 600)
	for i := range 600 {
		names = append(names, "n"+itoa(i))
	}
	for _, raw := range []string{
		`{"word": "w", "mode": "search", "names": ["` + strings.Join(names, `", "`) + `"], "tags": {"dir": "a", "up": "1"}}`,
		`{"word": "w", "mode": "search", "names": ["` + strings.Join(names[:300], `", "`) + `"], "tags": {"dir": "a", "up": "1", "stop": "` + strings.Join(names[300:], ",") + `"}}`,
	} {
		if err := buildOne(t, root, "searcher", raw); err == nil || !strings.Contains(err.Error(), "searches more than 1024 paths") {
			t.Errorf("got %v", err)
		}
	}
}

// The files a search finds count to max_bytes with the entry's own.
// Planted break: add reading each file to max_bytes rather than to what
// is left of it.
func TestSearchedFilesCountToMaxBytes(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "123456\n", "ruff.toml": "123456\n"}, "searcher")
	_, err := extractOne(t, root, "searcher", `{"file": "pyproject.toml", "max_bytes": 10, "word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "."}}`)
	if err == nil || !strings.Contains(err.Error(), "hold at most max_bytes, 10, in all") {
		t.Fatalf("got %v", err)
	}
}

// A plugin of protocol 3 that declares no search behaves as protocol 1
// does: it is sent its entry's file alone, though ruff.toml is there, under
// the name the entry spells it by, and an entry with no file does not
// load. Planted breaks: an entry with no file and no search taken as one
// that only searches, which loaded; read's return for an entry with no
// search sending path.Clean of the file, which sent pyproject.toml for
// ./pyproject.toml.
func TestAPluginDeclaringNoSearchIsUnchanged(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}, "searcher", "fake")
	for _, key := range []string{"searcher", "fake"} {
		for _, file := range []string{"pyproject.toml", "./pyproject.toml"} {
			vals, err := extractOne(t, root, key, `{"file": "`+file+`", "word": "w", "mode": "files"}`)
			if err != nil || !slices.Equal(texts(vals), []string{file + "=p\n"}) {
				t.Errorf("%s, file %s: sent %q, %v", key, file, texts(vals), err)
			}
		}
		if err := buildOne(t, root, key, `{"word": "w", "mode": "files"}`); err == nil || !strings.Contains(err.Error(), "file is required") {
			t.Errorf("%s with no file: got %v", key, err)
		}
	}
}

// A protocol 1 plugin whose description holds searches has its build
// reply refused, and the rule is unknown. Planted break: CheckSearches
// dropped from builtResult, which sent ruff.toml.
func TestSearchesInProtocol1AreRefused(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}, "fake")
	_, err := extractOne(t, root, "fake", `{"file": "pyproject.toml", "word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "."}}`)
	if err == nil || !strings.Contains(err.Error(), "protocol 1 has no member searches") {
		t.Fatalf("got %v", err)
	}
}

// A searched path that is a link to a file the entry lists is still sent
// under its own name, since the tool takes the file by that name: ruff in
// services/api takes services/api/ruff.toml, a link to the root's
// ruff.toml, and the plugin must see it there, not answer from
// services/pyproject.toml. Planted break: a searched path skipped when it
// leads to a file sent before, which sent ruff.toml and
// services/pyproject.toml alone.
func TestALinkedSearchedPathIsSentUnderTheToolsName(t *testing.T) {
	root := newRepo(t, map[string]string{"ruff.toml": "root\n", "services/pyproject.toml": "mid\n", "services/api/x": ""}, "searcher")
	if err := os.Symlink("../../ruff.toml", filepath.Join(root, "services/api/ruff.toml")); err != nil {
		t.Fatal(err)
	}
	got := sent(t, root, `{"file": "ruff.toml", "word": "w", "mode": "search", "names": ["ruff.toml", "pyproject.toml"], "tags": {"dir": "services/api", "up": "1"}}`)
	want := []string{"ruff.toml=root\n", "services/api/ruff.toml=root\n", "services/pyproject.toml=mid\n"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// A walk upward ends after the first directory that holds one of the
// search's stop names, of any kind, as mypy's ends at a .git or a .hg: a
// submodule's .git file, a .git directory, a .hg directory, and a stop in
// the start directory itself, whose names are still sent. The root's
// ruff.toml, above each stop, is never sent. A .git that links out of the
// repository cannot be looked at, so the entry is refused rather than walk
// past what may be the tool's stop. Planted breaks: stopsAt never
// stopping, which sent the root's ruff.toml too; stopsAt walking on past a
// stop it cannot look at, which sent the root's ruff.toml for out.
func TestAWalkEndsAtAStopName(t *testing.T) {
	root := newRepo(t, map[string]string{"ruff.toml": "top\n", "sub/ruff.toml": "sub\n", "sub/pkg/x": "", "sub/.git": "gitdir: ../.git/modules/sub\n"}, "searcher")
	for name, dir := range map[string]string{"sub/.git": "sub/pkg", "dir/.git": "dir/pkg", "hg/.hg": "hg/pkg", "start/.git": "start"} {
		top := path.Dir(name)
		writeFile(t, root, top+"/ruff.toml", top+"\n")
		writeFile(t, root, dir+"/x", "")
		if name != "sub/.git" {
			mkdir(t, filepath.Join(root, name))
		}
		got := sent(t, root, `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "`+dir+`", "up": "1", "stop": ".git,.hg"}}`)
		if want := []string{top + "/ruff.toml=" + top + "\n"}; !slices.Equal(got, want) {
			t.Errorf("stop at %s: sent %q, want %q", name, got, want)
		}
	}
	writeFile(t, root, "out/pkg/x", "")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "out", ".git")); err != nil {
		t.Fatal(err)
	}
	vals, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "out/pkg", "up": "1", "stop": ".git"}}`)
	if want := "stat out/.git: a symlink leads outside the repository"; err == nil || !strings.Contains(err.Error(), want) || vals != nil {
		t.Errorf("a .git that links out: %q, %v; want %q", texts(vals), err, want)
	}
}

// A searched path that runs through a file where a directory would be is
// passed over, as the tool passes over it, and the next name is sent.
// Planted break: ENOTDIR left out of notThere, which refused the entry
// with "not a directory".
func TestASearchedPathThroughAFileIsNotThere(t *testing.T) {
	root := newRepo(t, map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}, "searcher")
	got := sent(t, root, `{"word": "w", "mode": "search", "names": ["pyproject.toml/x.toml", "ruff.toml"], "tags": {"dir": "."}}`)
	if want := []string{"ruff.toml=r\n"}; !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// A plugin of protocol 7 is told each path its searches looked in as a
// directory and found to be a file, as the not_dirs of its request: a
// directory name of a pattern (lib, env/a), the first such name on a
// pattern's way (x/sub for x/sub/deeper), and the first on a searched
// name's way (main.jsonnet for main.jsonnet/x/y.toml), each once, however
// many paths run through it (lib). A pattern holds a * in its last name
// alone, so the tool opens each of these by name. The files sent are as
// before. A plugin of protocol 3 is sent none
// (TestASearchedPathThroughAFileIsNotThere, whose fake refuses the
// member). Planted breaks: the not_dirs left out of the request; notDirOn
// recording nothing; matchIn recording nothing; notDir recording a path
// twice; ExtractWith sending not_dirs below protocol 7, which the
// protocol 3 searcher refused.
//
// Links are followed, as the tool follows them: a link to a file (lib, on
// a pattern's way and on a name's) is recorded, a link to a directory
// (vend) is looked through and its file sent, and a link that leads
// nowhere (dang) is not there, so it is passed over. With fold, the
// pattern LIB2 that meets a file lib2 records it as the repository spells
// it. Planted break: noDir looking at a link itself rather than where it
// leads, which recorded vend and dang and left lib out.
func TestASearchNamesTheDirectoriesThatAreFiles(t *testing.T) {
	root := newRepo(t, map[string]string{"main.jsonnet": "m\n", "lib": "", "env/a": "", "x/sub": "", "vendor/k.libsonnet": "k\n"}, "seeker")
	got := sentTo(t, root, "seeker", `{"file": "main.jsonnet", "word": "w", "mode": "search", "names": ["main.jsonnet/x/y.toml", "lib/k.libsonnet"], "tags": {"dir": ".", "patterns": "lib/*.libsonnet,env/a/*.libsonnet,x/sub/deeper/*.libsonnet,vendor/*.libsonnet"}}`)
	want := []string{"main.jsonnet=m\n", "vendor/k.libsonnet=k\n", "not a dir: main.jsonnet", "not a dir: lib", "not a dir: env/a", "not a dir: x/sub"}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}

	root = newRepo(t, map[string]string{"main.jsonnet": "m\n", "real.txt": "r\n", "vendor/k.libsonnet": "k\n", "lib2": "", "env/x": ""}, "seeker")
	for link, to := range map[string]string{"lib": "real.txt", "vend": "vendor", "dang": "nowhere"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	gitAdd(t, root)
	got = sentTo(t, root, "seeker", `{"file": "main.jsonnet", "word": "w", "mode": "search", "names": ["lib/k.libsonnet", "dang/x", "vend/x/y", "env/x/deep/y"], "tags": {"dir": ".", "fold": "1", "patterns": "lib/*,vend/*,dang/*,LIB2/*,env/x/deep/*"}}`)
	want = []string{"main.jsonnet=m\n", "vend/k.libsonnet=k\n", "not a dir: lib", "not a dir: env/x", "not a dir: lib2"}
	if !slices.Equal(got, want) {
		t.Fatalf("links: sent %q, want %q", got, want)
	}
}

// A search whose dir is not there, or is a file, is refused: the tool
// cannot run there, so an answer from a parent's file describes no run. A
// dir that leads out of the repository is refused as a read is, by the
// start's own check. A dir through a link is refused and names the
// directory it leads to: ruff run in api, a link to services/api, takes
// services/ruff.toml, the real parent's, while a walk up the path as
// written would send the root's ruff.toml alone. EditorConfig walks the
// path as written, so the message does not tell the author to write
// services/api. Planted breaks:
// checkStart passing every dir, which walked up from services/apii and
// sent ruff.toml; checkStart passing a start that leads out, which left
// the refusal to the read of out/ruff.toml; checkStart taking a start
// through a link, which sent the root's ruff.toml for api.
func TestASearchFromNoDirectoryIsRefused(t *testing.T) {
	root := newRepo(t, map[string]string{"ruff.toml": "r\n", "services/ruff.toml": "s\n", "services/api/x": ""}, "searcher")
	if err := os.Symlink("services/api", filepath.Join(root, "api")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		"services/apii": "searches from services/apii, which is no directory of the repository",
		"ruff.toml":     "searches from ruff.toml, which is no directory of the repository",
		"out":           "read out: a symlink leads outside the repository",
		"api":           "searches from api, which a symlink leads to services/api; errata searches from no path a symlink is on, since a tool may walk up from either path and the two can find different files",
	} {
		vals, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "`+dir+`", "up": "1"}}`)
		if err == nil || !strings.Contains(err.Error(), want) || vals != nil {
			t.Errorf("dir %s: %q, %v; want %q", dir, texts(vals), err, want)
		}
	}
	if got, want := sent(t, root, `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "services/api", "up": "1"}}`), []string{"services/ruff.toml=s\n", "ruff.toml=r\n"}; !slices.Equal(got, want) {
		t.Errorf("dir services/api, the directory the link leads to: sent %q, want %q", got, want)
	}
}

// An entry that only searches and finds nothing still runs the plugin,
// so its no_value reason, which names where the tool looks next, reaches
// the user. Planted break: ExtractWith returning no value for no file
// whatever the entry declares, which returned [] and no reason.
func TestASearchThatFindsNothingRunsThePlugin(t *testing.T) {
	root := newRepo(t, map[string]string{"x": ""}, "searcher")
	_, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "."}}`)
	var none *check.NoValue
	if !errors.As(err, &none) || !strings.Contains(none.Reason, "looks in the home directory next") {
		t.Fatalf("got %v, want the plugin's no_value", err)
	}
}

// Describe gives a protocol 3 plugin's operations, as it gives a protocol
// 2 plugin's. Planted break: Describe copying operations for protocol 2
// alone, which gave the searcher none.
func TestDescribeGivesAProtocol3PluginsOperations(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, Executable("searcher", runtime.GOOS))
	copyFake(t, p)
	got, err := Describe(t.Context(), dir, p, "searcher", "", sumOf(t, p))
	if err != nil || !slices.Equal(got.Operations, []string{wire.OpExtract}) {
		t.Fatalf("Describe = %+v, %v; want the operations [extract]", got, err)
	}
}

// moveUnder moves the repository at root into a directory named dir in a
// new temporary directory, and returns the repository's new path.
func moveUnder(t *testing.T, root, dir string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), dir, "repo")
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, to); err != nil {
		t.Fatal(err)
	}
	return to
}

// A search in a root whose absolute path holds a byte a tool may read as
// glob syntax is refused, naming the byte and the root: under {a,b} or
// [x], EditorConfig's core-py reads a section otherwise than the plugin,
// which sees only paths inside the repository. Each byte of globBytes is
// the first in one directory's name, so each has a row of its own. An
// entry that declares no search reads its files there as anywhere.
// Planted breaks: checkRoot dropped from read, which sent ruff.toml;
// globBytes without any one of its bytes, which sent it or named another
// byte; the message naming abs[i] rather than the root; the walks check
// dropped, which refused the files entry.
func TestASearchInARootWithAGlobByteIsRefused(t *testing.T) {
	for _, c := range []struct{ dir, b string }{
		{"{a,b}", "`{`"}, {"[x]", "`[`"}, {"p}{", "`}`"}, {"x]", "`]`"}, {"a,b", "`,`"}, {`x\y`, "`\\`"},
	} {
		root := moveUnder(t, newRepo(t, map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}, "searcher"), c.dir)
		_, err := extractOne(t, root, "searcher", `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "."}}`)
		if want := "the repository's root " + root + " holds " + c.b + ";"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error holding %q", c.dir, err, want)
		}
		vals, err := extractOne(t, root, "searcher", `{"files": ["pyproject.toml"], "word": "w", "mode": "files"}`)
		if err != nil || !slices.Equal(texts(vals), []string{"pyproject.toml=p\n"}) {
			t.Errorf("%s, no search: sent %q, %v", c.dir, texts(vals), err)
		}
	}
}

// linkTo makes a link named name in a new temporary directory, pointing at
// target, and returns the directory that holds it.
func linkTo(t *testing.T, target, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	return dir
}

// physical is path with its links resolved.
func physical(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// rootCase is a root given to a search from the working directory wd, or
// from the test's own when wd is empty, with $PWD naming wd as a shell
// sets it, or unset when unsetPWD is true. want is the end of the message
// a refusal holds, or "" for a search that is answered.
type rootCase struct {
	name, wd, root string
	unsetPWD       bool
	want           string
}

// searchFrom runs the search of c and checks the refusal or the answer.
func searchFrom(t *testing.T, c rootCase) {
	t.Helper()
	if c.wd != "" {
		t.Chdir(c.wd)
	}
	if c.unsetPWD {
		t.Setenv("PWD", "")
	}
	vals, err := extractOne(t, c.root, "searcher", `{"word": "w", "mode": "search", "names": ["ruff.toml"], "tags": {"dir": "."}}`)
	switch {
	case c.want == "" && (err != nil || !slices.Equal(texts(vals), []string{"ruff.toml=r\n"})):
		t.Errorf("%s: sent %q, %v; want ruff.toml", c.name, texts(vals), err)
	case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
		t.Errorf("%s: got %v, want an error holding %q", c.name, err, c.want)
	}
}

// A search through a link is judged by the root's path as given and with
// its links resolved, the path the core reader opens and a tool's getcwd
// returns. A clean link to a checkout under {a,b} is refused whichever
// way the root is given and whatever $PWD says; core-py and core-js, run
// from a shell there, read the physical path and gave space and nothing
// where the plugin gave tab. A link named {c,d} is refused when the root
// is given through it, and so is root . after changing directory through
// it with $PWD on the link: a shell and Emacs build paths from $PWD, and
// a tool reading them would see {c,d}. With $PWD unset errata knows only
// the clean names, and the search is answered; that is the documented
// limit, a directory's other names unseen. Planted breaks: the resolved
// path not judged; the given path not judged; a relative root joined to
// the physical working directory rather than $PWD.
func TestASearchThroughALinkIsJudgedByBothPaths(t *testing.T) {
	files := map[string]string{"pyproject.toml": "p\n", "ruff.toml": "r\n"}
	braced := moveUnder(t, newRepo(t, files, "searcher"), "{a,b}")
	clean := filepath.Join(linkTo(t, filepath.Dir(braced), "L1"), "L1", "repo")
	inBrace := physical(t, braced) + " holds `{`;"

	plain := newRepo(t, files, "searcher")
	above := linkTo(t, plain, "{c,d}")
	named := filepath.Join(above, "{c,d}")

	for _, c := range []rootCase{
		{name: "clean link, absolute", root: clean, want: "root, with its links resolved, " + inBrace},
		{name: "clean link, root . with $PWD on the link", wd: clean, root: ".", want: inBrace},
		{name: "clean link, root . with $PWD unset", wd: clean, root: ".", unsetPWD: true, want: inBrace},
		{name: "clean link, root repo from the link's directory", wd: filepath.Dir(clean), root: "repo", want: inBrace},
		{name: "clean link, root ../repo", wd: clean, root: "../repo", want: inBrace},
		{name: "{c,d} link, absolute", root: named, want: "root " + named + " holds `{`;"},
		{name: "{c,d} link, relative", wd: above, root: "{c,d}", want: "root " + filepath.Join(above, "{c,d}") + " holds `{`;"},
		{name: "through {c,d}, root . with $PWD on the link", wd: named, root: ".", want: "root " + named + " holds `{`;"},
		// The limit: with $PWD unset, the working directory has only its clean names.
		{name: "through {c,d}, root . with $PWD unset", wd: named, root: ".", unsetPWD: true},
	} {
		t.Run(c.name, func(t *testing.T) { searchFrom(t, c) })
	}
}
