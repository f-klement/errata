// Package repourl writes a git repository's URL as Argo CD compares
// repositories, so that internal/live, matching a source with the checked
// commit's remote, and the Kubernetes plugin's read, matching a source of
// one record with another's, tell two spellings of one repository apart
// the same way. It imports strings alone, so a plugin may import it.
package repourl

import "strings"

// Normal is url as Argo CD compares repositories: in lower case, without
// its scheme, user, port, a trailing / and .git, and with the : of an
// scp-like address, git@host:path, made a /.
func Normal(url string) string {
	u := strings.ToLower(strings.TrimSpace(url))
	if _, rest, ok := strings.Cut(u, "://"); ok {
		u = rest
	} else if colon := strings.IndexByte(u, ':'); colon > 0 && !strings.Contains(u[:colon], "/") {
		u = u[:colon] + "/" + u[colon+1:]
	}
	host, path, _ := strings.Cut(u, "/")
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		host = host[at+1:]
	}
	if colon := strings.IndexByte(host, ':'); colon >= 0 && strings.Trim(host[colon+1:], "0123456789") == "" {
		host = host[:colon]
	}
	return host + "/" + strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
}
