package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/gitopsres"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// withRemote adds a remote of url to the config of the repository at
// root, as git remote add writes it.
func withRemote(t *testing.T, root, url string) string {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(root, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("[remote \"origin\"]\n\turl = " + url + "\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"); err != nil {
		t.Fatal(err)
	}
	return root
}

// apps writes an Application whose value files are in this repository,
// spelled as a remote of it with a user and .git, and one whose value
// file is in another.
const apps = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  source:
    repoURL: https://git.example.com/team/deploy
    path: sub/charts/web
    helm: {valueFiles: [values.yaml, /common/v.yaml, /sub/v.yaml]}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: other}
spec:
  source:
    repoURL: https://git.example.com/team/other.git
    helm: {valueFiles: [v.yaml]}
`

// valueFilesSpec reads value_files of every Application in file.
func valueFilesSpec(file string) Spec {
	return Spec{Where: core.Where{File: file}, Object: Object{Kind: "Application"}, Field: "value_files"}
}

// A value file whose source's repoURL names a remote of the repository, as
// Argo CD compares repositories, is its path from the root, at the line of
// its entry; from a root below the top that path starts there, and one
// above it climbs with ../. A value file of a source of another repoURL is
// not literal, and so is every value file of a repository with no remote:
// errata cannot tell that the file is in this repository. Planted breaks:
// a source of another repoURL read as this repository; the root's path
// below the top not taken off; the remotes compared as written, which read
// the remote with a user as another repository.
func TestValueFilesArePlacedInThisRepository(t *testing.T) {
	files := map[string]string{"sub/m.yaml": apps}
	top := withRemote(t, extracttest.Tracked(t, files), "https://ci:token@git.example.com/team/deploy.git")
	got := values(extracttest.MustRun(t, build, valueFilesSpec("sub/m.yaml"), top))
	if want := "sub/charts/web/values.yaml(sub/m.yaml)@8 common/v.yaml(sub/m.yaml)@8 sub/v.yaml(sub/m.yaml)@8 v.yaml!(sub/m.yaml)@16"; got != want {
		t.Errorf("from the top:\n got  %s\n want %s", got, want)
	}
	got = values(extracttest.MustRun(t, build, valueFilesSpec("m.yaml"), filepath.Join(top, "sub")))
	if want := "charts/web/values.yaml@8 ../common/v.yaml@8 v.yaml@8 v.yaml!@16"; got != want {
		t.Errorf("from sub:\n got  %s\n want %s", got, want)
	}
	bare := extracttest.Tracked(t, files)
	got = values(extracttest.MustRun(t, build, valueFilesSpec("sub/m.yaml"), bare))
	if want := "values.yaml!(sub/m.yaml)@8 /common/v.yaml!(sub/m.yaml)@8 /sub/v.yaml!(sub/m.yaml)@8 v.yaml!(sub/m.yaml)@16"; got != want {
		t.Errorf("no remote:\n got  %s\n want %s", got, want)
	}
}

// value_files needs the repository's remotes, so a root no repository
// holds is refused, never read as a repository with none; an
// ApplicationSet writes no value_files errata reads, and is refused at
// load. Planted break: the error of the remotes dropped.
func TestValueFilesRefusals(t *testing.T) {
	_, err := extracttest.Run(t, build, valueFilesSpec("m.yaml"), extracttest.Repo(t, map[string]string{"m.yaml": apps}))
	extracttest.WantError(t, err, "gitops: value_files needs the remotes of the repository, to tell which sources are this repository: no git repository holds the root")
	_, err = build(Spec{Where: core.Where{File: "m.yaml"}, Object: Object{Kind: "ApplicationSet"}, Field: "value_files"})
	extracttest.WantError(t, err, `gitops: an ApplicationSet writes no field "value_files"`)
}

// A value file errata cannot tie to this repository says why, naming the
// remotes as the cause: the repository has none, or none is the repoURL
// of the source it is read from, a ref source's in another repository
// among them. A URL, and a file of a source that names a chart, say why
// too, whatever the remotes, rather than "the file only computes it".
// Planted breaks: the reason left out; the no remote reason given for a
// remote that does not match; the URL's cause and the chart's left out.
func TestValueFilesSayWhyTheyAreNotPlaced(t *testing.T) {
	const refs = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  sources:
  - {repoURL: https://git.example.com/team/deploy.git, helm: {valueFiles: [$elsewhere/v.yaml, v.yaml, https://x/y.yaml]}}
  - {repoURL: https://git.example.com/team/other.git, ref: elsewhere}
  - {repoURL: https://charts.example.com, chart: web, helm: {valueFiles: [c.yaml]}}
`
	const none = "this repository has no git remote, and errata ties an Argo CD source to it only by a remote its repoURL names"
	const other = `the repoURL it is read from, "https://git.example.com/team/other.git", names none of this repository's git remotes`
	const url, chart = "it is a URL", "names a chart"
	files := map[string]string{"m.yaml": refs}
	for _, c := range []struct {
		name, remote string
		want         []string
	}{
		{"no remote", "", []string{none, none, url, chart}},
		{"a remote that does not match", "https://git.example.com/me/fork.git", []string{other, `"https://git.example.com/team/deploy.git", names none`, url, chart}},
		{"a ref source in another repository", "https://git.example.com/team/deploy.git", []string{other, "", url, chart}},
	} {
		root := extracttest.Tracked(t, files)
		if c.remote != "" {
			withRemote(t, root, c.remote)
		}
		got := extracttest.MustRun(t, build, valueFilesSpec("m.yaml"), root)
		if len(got) != len(c.want) {
			t.Fatalf("%s: %+v", c.name, got)
		}
		for i, v := range got {
			if c.want[i] == "" && v.NotLiteralWhy != "" || !strings.Contains(v.NotLiteralWhy, c.want[i]) {
				t.Errorf("%s: value %d says %q, want %q", c.name, i, v.NotLiteralWhy, c.want[i])
			}
		}
	}
}

// A reader given no repository, and a value file of no repository, place
// nothing, even beside a remote whose url is empty: each is not literal,
// never a path. Planted breaks: the nil test dropped, which crashed; the
// empty repository test dropped, which matched the empty remote.
func TestValueFilesFailClosed(t *testing.T) {
	r, err := core.BuildOneOrSet(kindKey, core.Where{File: "m.yaml"}, readers(valueFilesSpec("m.yaml"), parsers, nil))
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.(core.FileReader).FromShared([]byte(apps), &core.Spent{})
	if err != nil {
		t.Fatal(err)
	}
	if s := values(got); s != "values.yaml!@8 /common/v.yaml!@8 /sub/v.yaml!@8 v.yaml!@16" {
		t.Errorf("no repository: %s", s)
	}
	repo := &repository{remotes: []string{""}}
	if text, notLiteral, _ := repo.path(gitopsres.Hit{Node: &core.Node{Text: "v.yaml"}}); text != "v.yaml" || !notLiteral {
		t.Errorf("no repository of the value: %q, %v", text, notLiteral)
	}
}
