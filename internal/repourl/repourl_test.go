package repourl

import "testing"

// Argo CD compares a source's repository with another as Normal writes
// both: an https URL with a user and .git, an scp-like address and an ssh
// URL with a port name the same repository in any case; another path or
// host does not. Planted breaks: the user kept; the scp-like : kept; the
// case kept; the port kept.
func TestRepositoriesCompareAsArgoCDComparesThem(t *testing.T) {
	const want = "gitlab.com/team/deploy"
	for _, url := range []string{
		"https://gitlab.com/team/deploy.git",
		"https://gitlab-ci-token:secret@GitLab.com/team/deploy.git",
		"git@gitlab.com:team/deploy.git",
		"ssh://git@gitlab.com:22/team/deploy",
		"https://gitlab.com/team/deploy/",
	} {
		if got := Normal(url); got != want {
			t.Errorf("%s: %s, want %s", url, got, want)
		}
	}
	for _, url := range []string{"https://gitlab.com/team/other.git", "https://github.com/team/deploy.git", "git@gitlab.com:deploy.git"} {
		if got := Normal(url); got == want {
			t.Errorf("%s names %s too", url, want)
		}
	}
}

// The edges of each part Normal takes off, each written as Argo CD reads
// the address. An scp-like address names its host before its first :,
// so one with no / in its path is still one; a : at the very start has
// no host before it, and a : after a / sits in a path, as in a local
// repository's, so neither is made a /. A URL whose user is empty
// (https://@host) still loses its @, and a port with no host name before
// it (https://:8080) is still a port, as net/url reads both. Planted
// breaks: a : at index 0 taken as the scp-like one; a : after a / taken
// as one; the @ at index 0 of the host kept; the : at index 0 of the
// host kept.
func TestTheEdgesOfEachPartNormalTakesOff(t *testing.T) {
	for url, want := range map[string]string{
		"git@gitlab.com:deploy.git":           "gitlab.com/deploy",
		":team/deploy.git":                    ":team/deploy",
		"/srv/git/team:deploy.git":            "/srv/git/team:deploy",
		"https://@gitlab.com/team/deploy.git": "gitlab.com/team/deploy",
		"https://:8080/team/deploy":           "/team/deploy",
	} {
		if got := Normal(url); got != want {
			t.Errorf("%s: %s, want %s", url, got, want)
		}
	}
}
