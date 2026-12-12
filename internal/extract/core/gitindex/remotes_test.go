package gitindex

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Remotes lists each url git remote add writes, in the config's order, a
// worktree's from its common directory, and none for a repository with no
// remote; a root no repository holds is refused. Planted breaks: the
// commondir not followed, which read no remote in the worktree; the
// remote section test dropped, which listed a submodule's url.
func TestRemotes(t *testing.T) {
	root := repo(t, map[string]string{"a": "x"})
	if got, err := Remotes(root, testLimits); err != nil || got != nil {
		t.Errorf("no remote: %q, %v", got, err)
	}
	git(t, root, "remote", "add", "origin", "https://git.example.com/team/deploy.git")
	git(t, root, "remote", "add", "fork", "git@git.example.com:me/deploy.git")
	git(t, root, "config", "submodule.lib.url", "https://git.example.com/lib.git")
	git(t, root, "commit", "-q", "-m", "a")
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, root, "worktree", "add", "-q", wt)
	want := []string{"https://git.example.com/team/deploy.git", "git@git.example.com:me/deploy.git"}
	for _, dir := range []string{root, wt} {
		if got, err := Remotes(dir, testLimits); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v; want %q", dir, got, err, want)
		}
	}
	if _, err := Remotes(t.TempDir(), testLimits); !errors.Is(err, ErrNoRepository) {
		t.Errorf("no repository: %v", err)
	}
}

// A repository whose git directory holds no config file has no remote,
// which is no error. Planted break: the missing config refused.
func TestRemotesWithoutAConfig(t *testing.T) {
	root := repo(t, map[string]string{"a": "x"})
	if err := os.Remove(filepath.Join(root, ".git", "config")); err != nil {
		t.Fatal(err)
	}
	if got, err := Remotes(root, testLimits); err != nil || got != nil {
		t.Errorf("no config: %q, %v", got, err)
	}
}

// A url is read as git reads a config value: its section's name and its
// key in any case, a quoted part unquoted, a \ keeping the character
// after it, and a # or ; outside quotes starting a comment; a url outside
// a remote's section is none. Planted breaks: the comment kept; the quotes
// kept; the key compared with its case.
func TestRemoteURLs(t *testing.T) {
	const config = `[core]
	url = https://not.a.remote/
[Remote "origin"]
	URL = https://a.example.com/x.git ; a comment
	url = "https://b.example.com/y#z.git" # quoted
	url = https://c.example.com/\"q\"
	pushurl = https://d.example.com/
[branch "main"]
	url = https://not.a.remote/either
`
	want := []string{"https://a.example.com/x.git", "https://b.example.com/y#z.git", `https://c.example.com/"q"`}
	if got := remoteURLs(config); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
