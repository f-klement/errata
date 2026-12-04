package rendered

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/k8s"
	"github.com/f-klement/errata/internal/provider"
)

// fake renders by returning objs, and records the source it was given.
type fake struct {
	objs   []provider.Object
	err    error
	cannot bool
	got    *provider.Source
}

func (fake) Name() string { return "fake" }
func (f fake) Capabilities() provider.Capabilities {
	return provider.Capabilities{Render: !f.cannot}
}
func (fake) Reconciler() provider.ReconcilerModel { return provider.ReconcilerModel{} }
func (f fake) Render(_ context.Context, src provider.Source) ([]provider.Object, error) {
	if f.got != nil {
		*f.got = src
	}
	return f.objs, f.err
}

// missing is a provider that is not installed and says so itself, as
// plugin.Provider does for a plugin the lock does not pin.
type missing struct{ fake }

func (missing) Fault() error { return nil }
func (missing) Lacks(op string) string {
	return "errata-ext-fake is not installed; install it with errata plugin install fake (" + op + ")"
}

// deployment is a Deployment from file whose container api runs image.
func deployment(file, name, image string, replicas int) provider.Object {
	return provider.Object{File: file, APIVersion: "apps/v1", Kind: "Deployment", Name: name, Doc: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name},
		"spec": map[string]any{"replicas": replicas, "template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "api", "image": image}},
		}}},
	}}
}

var chart = map[string]string{
	"c/Chart.yaml":          "apiVersion: v2\nname: c\nversion: 0.1.0\n",
	"c/templates/api.yaml":  "kind: Deployment\n",
	"c/templates/web.yaml":  "kind: Deployment\n",
	"c/values.yaml":         "a: 1\n",
	"deploy/prod.yaml":      "a: 2\n",
	"elsewhere/unread.yaml": "a: 3\n",
}

// run builds s with p and extracts under root.
func run(t *testing.T, s Spec, p provider.Provider, root string) ([]check.Value, error) {
	t.Helper()
	x, err := Build(s, p)
	if err != nil {
		t.Fatal(err)
	}
	return x.Extract(t.Context(), root)
}

func spec(path string, obj k8s.Object) Spec {
	return Spec{Where: core.Where{Files: []string{"c/**", "deploy/prod.yaml"}}, Provider: "fake", Dir: "c", Select: Select{Object: obj, Path: path}}
}

// A render hands the provider the entry's files, its dir and its settings
// in key order, and each value is at the file of the object it was read
// from, line 0. Planted breaks: placed keeping the rendered line; settings
// in map order; read leaving out the last file.
func TestReadsAPathInTheRenderedObjects(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	var got provider.Source
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}, got: &got}
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Settings = map[string]Settings{"values": {"c/values.yaml", "deploy/prod.yaml"}, "release": {"api"}, "namespace": {"prod"}}
	vs, err := run(t, s, p, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []check.Value{{Text: "3", At: check.Location{File: "c/templates/api.yaml"}}, {Text: "1", At: check.Location{File: "c/templates/web.yaml"}}}
	if len(vs) != 2 || vs[0].Text != want[0].Text || vs[0].At != want[0].At || vs[1].Text != want[1].Text || vs[1].At != want[1].At {
		t.Errorf("values = %+v, want %+v", vs, want)
	}
	var paths []string
	for _, f := range got.Files {
		paths = append(paths, f.Path)
	}
	if want := []string{"c/Chart.yaml", "c/templates/api.yaml", "c/templates/web.yaml", "c/values.yaml", "deploy/prod.yaml"}; !slices.Equal(paths, want) {
		t.Errorf("Render got files %v, want %v", paths, want)
	}
	if string(got.Files[4].Data) != chart["deploy/prod.yaml"] {
		t.Errorf("deploy/prod.yaml reached Render as %q", got.Files[4].Data)
	}
	wantSettings := []provider.Setting{{Key: "namespace", Value: "prod"}, {Key: "release", Value: "api"}, {Key: "values", Value: "c/values.yaml"}, {Key: "values", Value: "deploy/prod.yaml"}}
	if got.Dir != "c" || !slices.Equal(got.Settings, wantSettings) || got.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Render got dir %q, settings %v, max_bytes %d", got.Dir, got.Settings, got.MaxBytes)
	}
}

// The object and container selectors are the k8s kind's.
func TestSelectsAsTheK8sKindDoes(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3), deployment("c/templates/web.yaml", "web", "web:1.0", 1)}}
	s := spec("image", k8s.Object{Kind: "Deployment", Name: "web"})
	s.Container = "api"
	vs, err := run(t, s, p, root)
	if err != nil || len(vs) != 1 || vs[0].Text != "web:1.0" || vs[0].At.File != "c/templates/web.yaml" {
		t.Fatalf("values = %+v, %v; want web:1.0 at c/templates/web.yaml", vs, err)
	}
	_, err = run(t, spec("image", k8s.Object{Kind: "StatefulSet"}), p, root)
	extracttest.WantError(t, err, "c: no object is")
}

// A render that fails, a provider that does not render or is not
// installed, and objects from a file the render was not given make the
// rule unknown, each named.
// Planted breaks: the capability check removed; src.Check not called;
// an Explained provider judged by its capabilities, which say it renders.
func TestARenderThatFailsIsAnError(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	_, err := run(t, s, fake{err: errors.New("lookup reads a cluster")}, root)
	extracttest.WantError(t, err, "rendered: fake could not render c: lookup reads a cluster")
	_, err = run(t, s, fake{cannot: true}, root)
	extracttest.WantError(t, err, "rendered: provider fake does not render")
	_, err = run(t, s, missing{fake{objs: []provider.Object{deployment("c/templates/api.yaml", "x", "x", 1)}}}, root)
	extracttest.WantError(t, err, "rendered: errata-ext-fake is not installed; install it with errata plugin install fake (render)")
	if _, err := Build(s, nil); err == nil || err.Error() != "rendered: no provider fake was loaded" {
		t.Errorf("Build with no provider: %v", err)
	}
	_, err = run(t, s, fake{objs: []provider.Object{deployment("elsewhere/unread.yaml", "x", "x", 1)}}, root)
	extracttest.WantError(t, err, `names the file "elsewhere/unread.yaml", which the render was not given`)
	_, err = run(t, s, fake{objs: []provider.Object{{File: "c/Chart.yaml", Kind: "Deployment", Name: "x", Doc: map[string]any{"f": func() {}}}}}, root)
	extracttest.WantError(t, err, "the object Deployment x from c/Chart.yaml")
}

// Globs that match no file render nothing and return no value.
func TestNoFileRendersNothing(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"none/**"}
	var got provider.Source
	vs, err := run(t, s, fake{got: &got}, root)
	if err != nil || vs == nil || len(vs) != 0 || got.Dir != "" {
		t.Fatalf("values = %v, %v, render got %+v; want none and no render", vs, err, got)
	}
}

// Files that leave out a file git tracks under dir, at its top or below,
// are refused before a render, naming the first left out, since Helm
// renders from the whole directory; files that cover it render. Planted
// breaks: covers not called; covers reading every file as sent; covers
// listing only the top of dir.
func TestFilesThatLeaveOutPartOfDirAreRefused(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"c/Chart.yaml", "c/templates/*.yaml"}
	var got provider.Source
	_, err := run(t, s, fake{got: &got}, root)
	extracttest.WantError(t, err, `rendered: files leave out "c/values.yaml", under dir c; a render reads the whole directory, so name every file under it, such as [c/**]`)
	if got.Dir != "" {
		t.Errorf("a partial send rendered: %+v", got)
	}
	s.Files = append(s.Files, "c/values.yaml")
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3)}, got: &got}
	if _, err := run(t, s, p, root); err != nil || len(got.Files) != 4 {
		t.Errorf("files that cover dir: %v, render got %d files", err, len(got.Files))
	}
	got = provider.Source{}
	s.Files = []string{"c/Chart.yaml", "c/values.yaml", "c/templates/api.yaml"}
	_, err = run(t, s, fake{got: &got}, root)
	extracttest.WantError(t, err, `rendered: files leave out "c/templates/web.yaml", under dir c`)
	if got.Dir != "" {
		t.Errorf("a send without a nested file rendered: %+v", got)
	}
}

// A submodule at dir, below it or above it is refused before a render:
// git's index lists none of its files, so files cannot name them, while a
// clone with its submodules renders them. A chart that is itself a
// submodule is refused under a glob too, which matches none of its files.
// Planted breaks: submodule not called; its refusal dropped; submodule
// called only once files name a file.
func TestASubmoduleAtDirIsRefused(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	for _, link := range []string{"c/charts/sub", "sub", "e"} {
		cmd := exec.CommandContext(t.Context(), "git", "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+","+link)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "sub", "chart"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "chart", "Chart.yaml"), []byte("name: s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dir   string
		files []string
		want  string
	}{
		{"c", []string{"c/**"}, `rendered: dir "c" meets the submodule "c/charts/sub", whose files git's index does not list`},
		{"sub/chart", []string{"sub/chart/Chart.yaml"}, `rendered: dir "sub/chart" meets the submodule "sub"`},
		{"e", []string{"e/**"}, `rendered: dir "e" meets the submodule "e"`},
	} {
		s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
		s.Dir, s.Files = c.dir, c.files
		var got provider.Source
		_, err := run(t, s, fake{got: &got}, root)
		extracttest.WantError(t, err, c.want)
		if got.Dir != "" {
			t.Errorf("dir %s with a submodule rendered: %+v", c.dir, got)
		}
	}
}

// A file git does not track is refused when files name it, in dir or out
// of it, since a clone may not hold it: a chart git tracks nothing of, an
// untracked template beside a tracked chart, a values file beside dir, and
// a kustomization's base outside dir. A tracked file outside dir is sent
// as named. Planted breaks: untracked not called; it checking only the
// files under dir; core.Tracked.Untracked reporting a tracked file.
func TestAFileGitDoesNotTrackIsRefused(t *testing.T) {
	tracked := maps.Clone(chart)
	tracked["overlay/kustomization.yaml"] = "resources: [../base]\n"
	root := extracttest.Tracked(t, tracked)
	for name, data := range map[string]string{
		"u/Chart.yaml":            "apiVersion: v2\nname: u\nversion: 0.1.0\n",
		"u/values.yaml":           "replicas: 7\n",
		"u/templates/a.yaml":      "kind: Deployment\n",
		"c/templates/extra.yaml":  "kind: Deployment\n",
		"envs/prod.yaml":          "replicas: 5\n",
		"base/kustomization.yaml": "resources: [cm.yaml]\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		dir   string
		files []string
		want  string
	}{
		{"u", []string{"u/Chart.yaml", "u/templates/a.yaml"}, `rendered: files name "u/Chart.yaml", which git does not track, so a clone may not hold it; commit it`},
		{"c", []string{"c/**", "c/templates/extra.yaml"}, `rendered: files name "c/templates/extra.yaml", which git does not track`},
		{".", []string{"**", "u/values.yaml"}, `rendered: files name "u/values.yaml", which git does not track`},
		{"c", []string{"c/**", "envs/prod.yaml"}, `rendered: files name "envs/prod.yaml", which git does not track`},
		{"overlay", []string{"overlay/**", "base/kustomization.yaml"}, `rendered: files name "base/kustomization.yaml", which git does not track`},
	} {
		s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
		s.Dir, s.Files = c.dir, c.files
		var got provider.Source
		_, err := run(t, s, fake{got: &got}, root)
		extracttest.WantError(t, err, c.want)
		if got.Dir != "" {
			t.Errorf("dir %s with an untracked file rendered: %+v", c.dir, got)
		}
	}
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	var got provider.Source
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3)}, got: &got}
	if _, err := run(t, s, p, root); err != nil || len(got.Files) != 5 {
		t.Errorf("a tracked file outside dir: %v, render got %d files", err, len(got.Files))
	}
}

// A refusal of the check that files cover dir names dir and the check, not
// a glob files does not hold: here a sparse checkout leaves dir out, and
// the file files name there is not called one git does not track.
// Planted break: the check's files key made with the kind's name alone.
// The file is one git marks skip-worktree, which core.Tracked.Untracked
// counts as tracked; its asking nothing of a file the disk does not hold
// is TestUntrackedIsFound's to witness.
func TestARefusalOfTheCoverCheckNamesDir(t *testing.T) {
	root := extracttest.Sparse(t, chart, false, "deploy")
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"c/Chart.yaml"}
	_, err := run(t, s, fake{}, root)
	extracttest.WantError(t, err, `rendered: errata lists every file under dir "c" as a files key of its own, [c/**], to check that files names each: files lists the glob "c/**", which matches`)
}

// The checks of one read share one read of git's index: with the index
// read and .git then taken away, the globs, the submodule check and the
// cover check still list from that read, and the chart is read. Planted
// break: read listing files with x.files.List, which reads the index
// again.
func TestTheChecksShareOneReadOfTheIndex(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	b, err := Build(spec("spec.replicas", k8s.Object{Kind: "Deployment"}), fake{})
	if err != nil {
		t.Fatal(err)
	}
	x := b.(*extractor)
	tr := core.NewTracked(t.Context(), root)
	if _, _, err := tr.Submodule("c"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	files, err := x.readWith(t.Context(), root, tr)
	if err != nil || len(files) != 5 {
		t.Errorf("readWith = %d files, %v; want the chart's 4 and deploy/prod.yaml", len(files), err)
	}
}

// A committed symlink whose read takes a file or link git does not track
// is refused, since a clone holds a link that leads nowhere: a link beside
// dir to an untracked file, one under dir that dir's glob lists, and a
// chain of two links whose second is untracked. A committed link to a
// committed file is sent. Planted breaks: core.Tracked.Untracked asking
// only the path a route ends at; it asking only the first link; strayWhy
// leaving out the path the link leads to.
func TestASymlinkToAFileGitDoesNotTrackIsRefused(t *testing.T) {
	files := maps.Clone(chart)
	files["k/Chart.yaml"] = "apiVersion: v2\nname: k\nversion: 0.1.0\n"
	root := extracttest.Repo(t, files)
	for link, target := range map[string]string{
		"envs/link.yaml": "../local.yaml", "k/values-link.yaml": "../local.yaml",
		"envs/chain.yaml": "mid.yaml", "envs/ok.yaml": "../deploy/prod.yaml",
	} {
		extracttest.Symlink(t, target, filepath.Join(root, link))
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	extracttest.Symlink(t, "../deploy/prod.yaml", filepath.Join(root, "envs", "mid.yaml"))
	if err := os.WriteFile(filepath.Join(root, "local.yaml"), []byte("replicas: 9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dir   string
		files []string
		want  string
	}{
		{"c", []string{"envs/link.yaml", "c/**"}, `rendered: files name "envs/link.yaml", which leads to "local.yaml", which git does not track, so a clone may not hold it`},
		{"k", []string{"k/**"}, `rendered: files name "k/values-link.yaml", which leads to "local.yaml", which git does not track`},
		{"c", []string{"envs/chain.yaml", "c/**"}, `rendered: files name "envs/chain.yaml", which leads to "envs/mid.yaml", which git does not track`},
	} {
		s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
		s.Dir, s.Files = c.dir, c.files
		var got provider.Source
		_, err := run(t, s, fake{got: &got}, root)
		extracttest.WantError(t, err, c.want)
		if got.Dir != "" {
			t.Errorf("files %v rendered: %+v", c.files, got)
		}
	}
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"c/**", "envs/ok.yaml"}
	var got provider.Source
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api:2.0", 3)}, got: &got}
	if _, err := run(t, s, p, root); err != nil || len(got.Files) != 5 || string(got.Files[4].Data) != chart["deploy/prod.yaml"] {
		t.Errorf("a committed link to a committed file: %v, render got %+v", err, got.Files)
	}
}

// A file on the disk below a directory a sparse index lists as one entry is
// refused, since the index cannot say whether git tracks it. Planted
// breaks: core.Tracked.Untracked counting every path a sparse checkout
// leaves out as tracked; strayWhy without its words for a sparse checkout.
func TestAFileBelowACollapsedDirectoryIsRefused(t *testing.T) {
	root := extracttest.Sparse(t, chart, true, "c")
	if err := os.MkdirAll(filepath.Join(root, "deploy"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "deploy", "new.yaml"), []byte("replicas: 8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files = []string{"c/**", "deploy/new.yaml"}
	var got provider.Source
	_, err := run(t, s, fake{got: &got}, root)
	extracttest.WantError(t, err, `rendered: files name "deploy/new.yaml", below "deploy/", which a sparse checkout leaves out, so git's index cannot say whether git tracks what the disk holds there`)
	if got.Dir != "" {
		t.Errorf("a file below a collapsed directory rendered: %+v", got)
	}
}

// gitIn runs git with args in dir, with no user's or system's config.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// The files hold at most max_bytes in all. Planted break: left not
// lowered by each file.
func TestFilesHoldMaxBytesInAll(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{"c/Chart.yaml": "12345", "c/values.yaml": "12345"})
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files, s.MaxBytes = []string{"c/**"}, 9
	_, err := run(t, s, fake{}, root)
	extracttest.WantError(t, err, "rendered: read c/values.yaml: the file is 5 bytes, over the limit of 4 bytes; set max_bytes: on the extractor to read a larger file; the files an entry of rendered reads hold at most max_bytes, 9, in all")
	s.MaxBytes = 10
	var got provider.Source
	if _, err := run(t, s, fake{got: &got}, root); len(got.Files) != 2 {
		t.Errorf("10 bytes under max_bytes 10 did not render: %v", err)
	}
}

func TestBuildRefuses(t *testing.T) {
	ok := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	for _, tc := range []struct {
		edit func(*Spec)
		want string
	}{
		{func(s *Spec) { s.Provider = "" }, "provider names no plugin"},
		{func(s *Spec) { s.Dir = "" }, "dir names no directory"},
		{func(s *Spec) { s.Files = nil }, "write files, the globs of every file the render reads, such as [c/**]"},
		{func(s *Spec) { s.File = "c/Chart.yaml" }, "write files"},
		{func(s *Spec) { s.Object.Kind = "" }, "rendered: k8s"},
		{func(s *Spec) { s.Files = []string{"/abs"} }, "rendered"},
		// A dir that leaves the repository: checkTree and k8s.Build each
		// refuse it.
		{func(s *Spec) { s.Dir = "../c" }, "outside the repository"},
		{func(s *Spec) { s.Dir, s.Files = "c[1]", []string{`c\[1\]/**`} }, `rendered: dir "c[1]" holds one of`},
		{func(s *Spec) { s.Dir = `c\d` }, "which errata reads as a glob's where it checks that files name every file under dir; rename the directory"},
		{func(s *Spec) { s.Dir = "c*" }, `rendered: dir "c*" holds one of`},
		{func(s *Spec) { s.Dir = "c?" }, `rendered: dir "c?" holds one of`},
	} {
		s := ok
		tc.edit(&s)
		_, err := Build(s, fake{})
		extracttest.WantError(t, err, tc.want)
	}
	if d := Describe(ok); d.Label != Key || !d.NotLiteral || d.Shape != check.ShapeFlat {
		t.Errorf("Describe = %+v", d)
	}
}

func TestSettingsAreAStringOrAList(t *testing.T) {
	var s Spec
	if err := json.Unmarshal([]byte(`{"settings": {"release": "api", "values": ["a.yaml", "b.yaml"]}}`), &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Settings["release"], Settings{"api"}) || !slices.Equal(s.Settings["values"], Settings{"a.yaml", "b.yaml"}) {
		t.Errorf("settings = %v", s.Settings)
	}
	if err := json.Unmarshal([]byte(`{"settings": {"release": 1}}`), &s); err == nil || !strings.Contains(err.Error(), "a setting is a string or a list of strings") {
		t.Errorf("a number: %v", err)
	}
}

// Place keeps only the files, cleaned and sorted, and Resolve writes out
// max_bytes and shares no settings with the spec. Planted break: Resolve
// returning the settings map itself.
func TestPlaceAndResolve(t *testing.T) {
	s := spec("spec.replicas", k8s.Object{Kind: "Deployment"})
	s.Files, s.MaxBytes = []string{"./deploy/prod.yaml", "c/**"}, 9
	s.Settings = map[string]Settings{"values": {"a.yaml"}}
	if p := Place(s); !slices.Equal(p.Files, []string{"c/**", "deploy/prod.yaml"}) || p.MaxBytes != 0 || p.Dir != "c" {
		t.Errorf("Place = %+v", p)
	}
	r := Resolve(s)
	r.Settings["values"][0] = "b.yaml"
	r.Settings["release"] = Settings{"x"}
	if s.Settings["values"][0] != "a.yaml" || len(s.Settings) != 1 || r.MaxBytes != 9 {
		t.Errorf("Resolve shared the settings: %v, max_bytes %d", s.Settings, r.MaxBytes)
	}
	if r := Resolve(spec("a", k8s.Object{})); r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve wrote max_bytes %d", r.MaxBytes)
	}
}

// A value of an object the render marked not literal is not literal, and
// a value of the object beside it is. Planted break: placed leaving
// NotLiteral as the extractor read it.
func TestAValueOfANotLiteralObjectIsNotLiteral(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	api := deployment("c/templates/api.yaml", "api", "api:2.0", 3)
	api.NotLiteral = true
	p := fake{objs: []provider.Object{api, deployment("c/templates/web.yaml", "web", "web:1.0", 1)}}
	vs, err := run(t, spec("spec.replicas", k8s.Object{Kind: "Deployment"}), p, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || !vs[0].NotLiteral || vs[1].NotLiteral {
		t.Errorf("values = %+v, want api's alone not literal", vs)
	}
}

// A rendered string that holds a NEL reads back as it was, not folded to
// a space by the YAML parse. Planted break: escapeBreaks returning doc.
func TestANextLineInARenderedStringReadsBack(t *testing.T) {
	root := extracttest.Tracked(t, chart)
	p := fake{objs: []provider.Object{deployment("c/templates/api.yaml", "api", "api\u0085x y", 3)}}
	vs, err := run(t, spec("spec.template.spec.containers[0].image", k8s.Object{Kind: "Deployment"}), p, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 1 || vs[0].Text != "api\u0085x y" {
		t.Errorf("values = %+v, want the image as rendered", vs)
	}
}
