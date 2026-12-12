package gitindex

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
)

// Remotes is the url of each remote of the repository whose top is top,
// in the order its config writes them, read from the config file of its
// common directory, as a worktree's commondir names it, and running no
// git (ADR 0002). A repository with no config file has none. It reads
// what git config --get-regexp remote.*.url lists of that one file: a
// url key in a [remote "name"] section, its value unquoted and cut at a
// comment. A remote that an include, a url.insteadOf or the old
// [remote.name] form writes is not read, so a caller that ties something
// to the repository by its remotes ties less, never more.
func Remotes(top string, l Limits) ([]string, error) {
	dir, err := gitDir(top, l)
	if err != nil {
		return nil, err
	}
	common, err := commonDir(dir, l)
	if err != nil {
		return nil, err
	}
	data, err := readCapped(filepath.Join(common, "config"), l.Bytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read git's config: %w", bare(err))
	}
	return remoteURLs(string(data)), nil
}

// remoteSection is the header of a section of one remote, whose name git
// compares without case: [remote "origin"].
var remoteSection = regexp.MustCompile(`(?i)^\[\s*remote\s+"(?:[^"\\]|\\.)*"\s*\]`)

// remoteURLs is the value of each url key in a remote's section of the
// config text data. A header ends the section before it and starts its
// own; a key is compared without case, as git compares it.
func remoteURLs(data string) []string {
	var out []string
	in := false
	for line := range strings.Lines(data) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = remoteSection.MatchString(line)
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if in && ok && strings.EqualFold(strings.TrimSpace(key), "url") {
			out = append(out, configValue(value))
		}
	}
	return out
}

// configValue is the text of a config value as git reads it: blanks
// around it dropped, a "..." part unquoted, a \ keeping the character
// after it, as \" and \\ do (git reads \n, \t and \b as control
// characters, which no url holds), and an unquoted # or ; starting a
// comment.
func configValue(v string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && i+1 < len(v):
			i++
			b.WriteByte(v[i])
		case c == '"':
			quoted = !quoted
		case !quoted && (c == '#' || c == ';'):
			return strings.TrimSpace(b.String())
		default:
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}
