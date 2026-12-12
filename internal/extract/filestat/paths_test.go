package filestat

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// tracked is a git repository whose index lists an Application, a values
// file, a kustomize base and a link to the values file, with an untracked
// file and a directory that holds only an untracked file beside them.
func tracked(t *testing.T) string {
	t.Helper()
	root := extracttest.Tracked(t, map[string]string{
		"apps/a.yaml":        "kind: Application\n",
		"vals/v.yaml":        "a: 1\n",
		"base/kustomization": "resources: []\n",
	})
	extracttest.Symlink(t, "vals/v.yaml", filepath.Join(root, "vlink"))
	gitAdd(t, root, "vlink")
	if err := os.WriteFile(filepath.Join(root, "loose.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "scratch"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scratch", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// gitAdd adds the files to the index of the repository at root.
func gitAdd(t *testing.T, root string, files ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"add", "--"}, files...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
}

// lookAt runs an exists of paths, under the name refs with relative_to
// and type as given, over the values texts names, each at line i+1 of
// apps/a.yaml.
func lookAt(t *testing.T, root, relativeTo, typ string, texts ...string) ([]check.Value, error) {
	t.Helper()
	x, err := BuildExists(ExistsSpec{Paths: "refs", RelativeTo: relativeTo, Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	vs := make([]check.Value, len(texts))
	for i, s := range texts {
		vs[i] = check.Value{Text: s, At: check.Location{File: "apps/a.yaml", Line: i + 1}}
	}
	return x.ExtractWith(t.Context(), root, map[string][]check.Value{"refs": vs})
}

// Each path gives one value at the location of the value that names it,
// never marked Missing, since the file that names it is there: true for a
// file git tracks, through a tracked link too, and false for none. A path
// is read from the root, and with relative_to: file from the directory of
// the file that names it, so ../vals/v.yaml from apps/a.yaml is the values
// file. A path is read cleaned, as kustomize v5.8.1 and Argo CD read it,
// so vals/v.yaml/, vals/v.yaml/. and vals/v.yaml/x/.. are the file
// vals/v.yaml. Planted breaks: the two texts swapped; the location of the
// path left out; relative_to: file read from the root; a path that ends
// in / refused, which read vals/v.yaml/ as unknown.
func TestExistsOfPaths(t *testing.T) {
	root := tracked(t)
	got, err := lookAt(t, root, "", "", "vals/v.yaml", "./vals/v.yaml", "vlink", "vals/gone.yaml", "apps/a.yaml/x", "vals/v.yaml/", "vals/v.yaml/.", "vals/v.yaml/x/..")
	if err != nil {
		t.Fatal(err)
	}
	if s := extracttest.Texts(got); s != "true@1 true@2 true@3 false@4 false@5 true@6 true@7 true@8" {
		t.Errorf("from the root: %s", s)
	}
	for _, v := range got {
		if v.At.File != "apps/a.yaml" || v.At.Missing {
			t.Errorf("%+v, want it at apps/a.yaml and not Missing", v)
		}
	}
	got, err = lookAt(t, root, RelativeToFile, "", "../vals/v.yaml", "v.yaml", "a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if s := extracttest.Texts(got); s != "true@1 false@2 true@3" {
		t.Errorf("relative to the file: %s", s)
	}
}

// What exists cannot decide gives no value and makes the read incomplete,
// naming each such path at its location, so the rule is unknown and never
// false or true: a path that climbs out of the repository, from the root
// or from the naming file; an absolute one; one with a glob character; an
// empty one; a directory without type: any; a file the working tree holds
// that git does not track, and a directory that holds only such files; a
// value handed over whole; a URL, with a query too, whose ? is no glob's.
// The paths it decides keep their values beside them. Planted breaks: the
// URL test dropped, which read https://x/y.yaml as false and named the
// query a glob; the IsLocal test dropped; the glob test dropped, which
// read the glob as false; the untracked test dropped, which read
// loose.yaml as true; the directory refusal dropped, which read base as
// true; holdsDir reading every directory as held, which read scratch as
// true; the Data test dropped; the Incomplete dropped, which returned the
// decided values alone.
func TestExistsOfPathsUndecided(t *testing.T) {
	root := tracked(t)
	for _, c := range []struct{ relativeTo, typ, path, want string }{
		{"", "", "../x", `it leaves the repository, as "../x"`},
		{RelativeToFile, "", "../../x", `it leaves the repository, as "../x"`},
		{RelativeToFile, "", "../..", `it leaves the repository, as ".."`},
		{"", "", "/etc/passwd", "it is absolute"},
		{"", "", "vals/*.yaml", "it holds *, ? or ["},
		{"", "", "", "it is empty"},
		{"", "", "base", "stat base: is a directory; with type: any a directory counts as there"},
		{"", "", "loose.yaml", `"loose.yaml" is in the working tree but git does not track it, so a clone lacks it`},
		{"", TypeAny, "scratch", `"scratch" is in the working tree but git does not track it`},
		{"", "", "https://x/y.yaml", "it is a URL, and errata looks at nothing outside the repository"},
		{"", TypeAny, "https://x/y?ref=v1", "it is a URL"},
		{"", "", "base/", "stat base: is a directory; with type: any"},
	} {
		decided := "vals/v.yaml"
		if c.relativeTo == RelativeToFile {
			decided = "../vals/v.yaml"
		}
		got, err := lookAt(t, root, c.relativeTo, c.typ, decided, c.path)
		var in *check.Incomplete
		if !errors.As(err, &in) {
			t.Errorf("%q: %+v, %v; want an incomplete read", c.path, got, err)
			continue
		}
		if s := extracttest.Texts(got); s != "true@1" {
			t.Errorf("%q: values %s, want the decided path's alone", c.path, s)
		}
		prefix := "exists cannot decide the path " + core.Quote(c.path) + " at apps/a.yaml:2: "
		if !strings.HasPrefix(in.Why, prefix) || !strings.Contains(in.Why, c.want) {
			t.Errorf("%q: %q, want %q then %q", c.path, in.Why, prefix, c.want)
		}
	}
	x, err := BuildExists(ExistsSpec{Paths: "refs"})
	if err != nil {
		t.Fatal(err)
	}
	whole := check.Value{Text: "vals/v.yaml", Data: &check.Data{Kind: check.DataScalar, Text: "vals/v.yaml"}, At: check.Location{File: "apps/a.yaml", Line: 3}}
	_, err = x.ExtractWith(t.Context(), root, map[string][]check.Value{"refs": {whole}})
	extracttest.WantError(t, err, "at apps/a.yaml:3: it is a value handed over whole, not a path")
}

// With type: any a directory git tracks a path below counts as there, the
// root among them, as kustomize reads a resources entry that is a
// directory, and a file still does, written with a trailing / too, as
// kustomize builds it. Planted breaks: holdsDir reading the root as not
// held, which made .. unknown; a file named with a trailing / read as
// false.
func TestExistsOfPathsTypeAny(t *testing.T) {
	root := tracked(t)
	got, err := lookAt(t, root, RelativeToFile, TypeAny, "../base", "../vals/v.yaml", "../gone", "..", "../base/", "../vals/v.yaml/")
	if err != nil {
		t.Fatal(err)
	}
	if s := extracttest.Texts(got); s != "true@1 true@2 false@3 true@4 true@5 true@6" {
		t.Errorf("%s", s)
	}
}

// The message names the first five paths exists cannot decide and counts
// the rest. Planted break: the count never applied, which named all six.
func TestExistsOfPathsCountsTheRest(t *testing.T) {
	root := tracked(t)
	_, err := lookAt(t, root, "", "", "/a", "/b", "/c", "/d", "/e", "/f")
	var in *check.Incomplete
	if !errors.As(err, &in) {
		t.Fatalf("%v, want an incomplete read", err)
	}
	if strings.Contains(in.Why, `"/f"`) || !strings.HasSuffix(in.Why, "; and 1 more") || !strings.Contains(in.Why, `"/e"`) {
		t.Errorf("%q, want /a to /e named and 1 more", in.Why)
	}
}

// relative_to: file needs a file to read the path from: a value at no
// file, or at a place marked Missing, such as a live object's, is
// undecided. Planted break: the test dropped, which read the path from
// the root.
func TestExistsOfPathsRelativeToNoFile(t *testing.T) {
	root := tracked(t)
	x, err := BuildExists(ExistsSpec{Paths: "refs", RelativeTo: RelativeToFile})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []check.Location{{}, {File: "kubernetes Deployment/api", Missing: true}} {
		_, err := x.ExtractWith(t.Context(), root, map[string][]check.Value{"refs": {{Text: "vals/v.yaml", At: at}}})
		extracttest.WantError(t, err, "relative_to: file has no file to read it from")
	}
}

// An extractor that gave no path leaves nothing to look for, a
// check.NoValue, so allow_empty decides, never an empty pass. A run
// outside any git repository cannot say whether git tracks a file that is
// there, so it is undecided, while a path where nothing is stays false.
// The kind reads its paths only from its rule. Planted breaks: the empty
// test dropped, which returned no value and no error; the index's error
// dropped in UntrackedIn, which named no repository.
func TestExistsOfPathsNeedsPathsAndAnIndex(t *testing.T) {
	_, err := lookAt(t, tracked(t), "", "")
	var none *check.NoValue
	if !errors.As(err, &none) || none.Reason != `extractor "refs" gave no path to look for` {
		t.Errorf("no path: %v, want a NoValue", err)
	}
	bare := extracttest.Repo(t, map[string]string{"f": ""})
	got, err := lookAt(t, bare, "", "", "f", "gone")
	if s := extracttest.Texts(got); s != "false@2" {
		t.Errorf("no repository: %s", s)
	}
	extracttest.WantError(t, err, `the path "f" at apps/a.yaml:1: no git repository holds the root`)
	x, _ := BuildExists(ExistsSpec{Paths: "refs"})
	_, err = x.Extract(context.Background(), bare)
	extracttest.WantError(t, err, `exists: paths are the values of extractor "refs", which only its rule gives it`)
}

// An exists spec of paths refuses at load a file beside it, a word
// relative_to or type does not take, and either key beside a file.
// Planted break: the relative_to word test dropped.
func TestExistsOfPathsBuildRefuses(t *testing.T) {
	for _, c := range []struct {
		s    ExistsSpec
		want string
	}{
		{ExistsSpec{Paths: "refs", File: "f"}, "exists: give file or paths, not both"},
		{ExistsSpec{Paths: "refs", RelativeTo: "dir"}, `exists: relative_to "dir" must be root or file`},
		{ExistsSpec{Paths: "refs", Type: "dir"}, `exists: type "dir" must be file or any`},
		{ExistsSpec{File: "f", RelativeTo: RelativeToFile}, "exists: relative_to and type go with paths"},
		{ExistsSpec{File: "f", Type: TypeAny}, "exists: relative_to and type go with paths"},
	} {
		_, err := BuildExists(c.s)
		extracttest.WantError(t, err, c.want)
	}
}

// The message of a path git does not track names the path, and when the
// read reaches the untracked file through a tracked link, the file the link
// leads to. Exactly five undecided paths are all named, with no count of
// the rest. Planted breaks: the "which leads to" clause given for the path
// itself rather than for a link's target; the count applied from five.
func TestExistsOfPathsNamesTheStray(t *testing.T) {
	root := tracked(t)
	extracttest.Symlink(t, "loose.yaml", filepath.Join(root, "llink"))
	gitAdd(t, root, "llink")
	const untracked = " is in the working tree but git does not track it, so a clone lacks it"
	for _, c := range []struct{ path, want string }{
		{"loose.yaml", `"loose.yaml"` + untracked},
		{"llink", `"llink", which leads to "loose.yaml"` + untracked},
	} {
		_, err := lookAt(t, root, "", "", c.path)
		var in *check.Incomplete
		if !errors.As(err, &in) {
			t.Fatalf("%q: %v, want an incomplete read", c.path, err)
		}
		if want := "exists cannot decide the path " + core.Quote(c.path) + " at apps/a.yaml:1: " + c.want; in.Why != want {
			t.Errorf("%q: %q, want %q", c.path, in.Why, want)
		}
	}
	_, err := lookAt(t, root, "", "", "/a", "/b", "/c", "/d", "/e")
	var in *check.Incomplete
	if !errors.As(err, &in) {
		t.Fatalf("%v, want an incomplete read", err)
	}
	if strings.Contains(in.Why, "more") || !strings.Contains(in.Why, `"/e"`) {
		t.Errorf("%q, want /a to /e named and no count", in.Why)
	}
}
