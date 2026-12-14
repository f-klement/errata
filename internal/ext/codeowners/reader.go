package codeowners

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// matchCost is how many steps of matching a read may take for each byte of
// max_bytes. A file of a few thousand rules matched against a path of a
// few names takes a few million; a file of max_bytes in rules of long
// patterns of **/ against a deep path passes it.
const matchCost = 8

// The largest file each forge reads whole. GitHub loads a file under 3 MB
// (docs, About code owners, "CODEOWNERS file size"), read as the smaller
// 3,000,000 bytes, and not a larger one; whether it then reads the next
// location the documentation does not say, so a larger one makes the rule
// unknown. GitLab loads a blob through Repository#blobs_at with its default
// limit, Gitlab::Git::Blob::MAX_DATA_DISPLAY_SIZE, 10 MiB, and reads the
// first 10 MiB of a larger one, so a larger one is unknown too.
const (
	githubMaxBytes = 3_000_000 - 1
	gitlabMaxBytes = 10 << 20
)

// codeownersFile is the CODEOWNERS a forge reads: its path as errata sent
// it, and its lines, each without its line end, the first at index 0.
type codeownersFile struct {
	path  string
	lines []string
}

// find is the CODEOWNERS file s's forge reads: the first of its locations
// that files holds, and false when files holds none of them. errata's
// search sends each of them that exists, so one files lacks is not there.
func (s spec) find(files []wire.File) (wire.File, bool) {
	for _, loc := range s.forge.locations {
		for _, f := range files {
			if f.Path == loc {
				return f, true
			}
		}
	}
	return wire.File{}, false
}

// readFile splits f into lines, and refuses a file the forges might read
// otherwise than the plugin: past the forge's size, not UTF-8, with a byte
// order mark, a NUL or another control character but a tab, a CR that ends
// no line, or a blank outside ASCII. GitLab splits lines at a LF alone and
// strips a CR before it, and errata counts a lone CR as a line end, so a
// lone CR would set the two counts apart; GitLab takes a blob that holds a
// NUL for binary and reads no rule of it; Ruby's strip and \s take only
// ASCII blanks, and ActiveSupport's blank? takes any, so a line of a blank
// outside ASCII is skipped and one that holds one is not.
func readFile(f wire.File, max int, title string) (codeownersFile, error) {
	data := f.Data
	if len(data) > max {
		return codeownersFile{}, fmt.Errorf("%s is %d bytes, more than the %d %s reads whole", f.Path, len(data), max, title)
	}
	if !utf8.Valid(data) {
		return codeownersFile{}, fmt.Errorf("%s is not UTF-8", f.Path)
	}
	text := string(data)
	if strings.HasPrefix(text, "\ufeff") {
		return codeownersFile{}, fmt.Errorf("%s starts with a byte order mark, which %s may read as part of the first rule", f.Path, title)
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\r")
		if j := strings.IndexFunc(l, unreadable); j >= 0 {
			return codeownersFile{}, fmt.Errorf("%s:%d: the line holds %q, a control character but a tab, a CR that ends no line, or a blank outside ASCII", f.Path, i+1, []rune(l[j:])[0])
		}
		lines[i] = l
	}
	return codeownersFile{path: f.Path, lines: lines}, nil
}

// unreadable is a character readFile refuses.
func unreadable(r rune) bool {
	return r != '\t' && unicode.IsControl(r) || r > 0x7f && unicode.IsSpace(r)
}

// isBlank is Ruby's \s and strip's blank as a file readFile passes holds
// them: a space or a tab.
func isBlank(b byte) bool { return b == ' ' || b == '\t' }

// trimBlanks is Ruby's strip on such a line.
func trimBlanks(s string) string { return strings.Trim(s, " \t") }
