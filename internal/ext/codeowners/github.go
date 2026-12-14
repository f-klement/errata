package codeowners

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// GitHub's reading follows its documentation, About code owners, as of
// 2026-12-13: "CODEOWNERS syntax" and its example file. GitHub's parser is
// not public, and the documentation says what a valid line means and that
// a line of invalid syntax is skipped, but not which lines are invalid. So
// a line it leaves open is doubtful: where some reading of it could match
// the path and decide its owners, the rule is unknown, and elsewhere the
// line is passed over, since no reading lets it touch the path.

// ghRule is one rule of a CODEOWNERS as GitHub reads it: its line, its
// pattern, its owners, and why its reading is doubtful, "" when the
// documentation settles it.
type ghRule struct {
	line    int
	pattern string
	owners  []string
	doubt   string
}

// The owners GitHub's documentation names: @username, @org/team-name and
// an email address. These are hmarr/codeowners's patterns for them, the
// reading conftest and others share.
var (
	ghUser  = regexp.MustCompile(`\A@[a-zA-Z0-9\-_]+\z`)
	ghTeam  = regexp.MustCompile(`\A@[a-zA-Z0-9\-]+/[a-zA-Z0-9_\-]+\z`)
	ghEmail = regexp.MustCompile(`\A[A-Z0-9a-z._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,6}\z`)
)

// github is the owners GitHub gives s.path from f: those of the last rule
// that matches it, none when that rule names none, and none when no rule
// matches. A doubtful rule some reading of which matches the path, and a
// rule that matches it only in a way the documentation leaves open, make
// the read an error.
func (s spec) github(f wire.File, m *matcher) ([]owner, string, error) {
	cf, err := readFile(f, githubMaxBytes, github.title)
	if err != nil {
		return nil, "", err
	}
	rules := parseGitHub(cf.lines)
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		v, how := r.matches(m, s.path)
		switch {
		case v == matchNo:
			continue
		case v == matchDoubt:
			return nil, "", fmt.Errorf("%s:%d: the rule %s may match %s: %s, and GitHub's documentation does not say how GitHub reads it", f.Path, r.line, r.pattern, s.path, how)
		case len(r.owners) == 0:
			return nil, fmt.Sprintf("GitHub assigns %s no owner: %s:%d, the last rule that matches it, names none", s.path, f.Path, r.line), nil
		}
		owners := make([]owner, len(r.owners))
		for j, o := range r.owners {
			owners[j] = owner{text: o, line: r.line}
		}
		return owners, "", nil
	}
	return nil, fmt.Sprintf("GitHub assigns %s no owner: no rule of %s matches it", s.path, f.Path), nil
}

// parseGitHub reads the rules of lines: each line stripped, a blank line
// and one that starts with # passed over, and every other line a pattern,
// its first word, and owners, the words after it up to one that starts
// with #, which starts a comment (the documentation's example writes
// "*.js @js-owner #This is an inline comment."). A blank a \ escapes
// stays in its word, as gitignore reads "\ " in a pattern, so foo\ bar is
// one pattern; its \ makes the rule doubtful.
func parseGitHub(lines []string) []ghRule {
	var rules []ghRule
	for i, raw := range lines {
		line := trimGitHub(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		words := githubWords(line)
		r := ghRule{line: i + 1, pattern: words[0], doubt: patternDoubt(words[0])}
		r.readOwners(words[1:])
		rules = append(rules, r)
	}
	return rules
}

// trimGitHub is line stripped of its blanks, but for a trailing blank a
// \ escapes: gitignore ignores trailing spaces "unless they are quoted
// with backslash".
func trimGitHub(line string) string {
	line = strings.TrimLeft(line, " \t")
	end := len(strings.TrimRight(line, " \t"))
	if end < len(line) && escaped(line, end) {
		end++
	}
	return line[:end]
}

// githubWords are the words of line, split at each run of blanks; a blank
// a \ escapes splits nothing and stays in its word.
func githubWords(line string) []string {
	var words []string
	start := 0
	for i := 0; i <= len(line); i++ {
		if i < len(line) && (!isBlank(line[i]) || escaped(line, i)) {
			continue
		}
		if i > start {
			words = append(words, line[start:i])
		}
		start = i + 1
	}
	return words
}

// escaped reports whether the byte at i of s follows a \ that escapes it:
// an odd run of \ before it, as \\ is a \ escaped.
func escaped(s string, i int) bool {
	n := 0
	for i-n > 0 && s[i-n-1] == '\\' {
		n++
	}
	return n%2 == 1
}

// readOwners reads the owners of r from words, the words after its
// pattern, up to one that starts with #, and makes r doubtful for an
// owner of no form the documentation names.
func (r *ghRule) readOwners(words []string) {
	for _, w := range words {
		if w[0] == '#' {
			break
		}
		if !ghUser.MatchString(w) && !ghTeam.MatchString(w) && !ghEmail.MatchString(w) {
			r.doubt = fmt.Sprintf("its owner %s is no @username, @org/team-name or email address, and the documentation does not say whether GitHub skips the owner or the line", w)
		}
		r.owners = appendNew(r.owners, w)
	}
}

// appendNew appends w to ws unless ws holds it already.
func appendNew(ws []string, w string) []string {
	for _, x := range ws {
		if x == w {
			return ws
		}
	}
	return append(ws, w)
}

// patternDoubt is why the documentation leaves a pattern's reading open,
// or "". It says gitignore's escape of a leading #, its ! and its [ ]
// ranges do not work in CODEOWNERS, and not what GitHub reads instead;
// it says nothing of an escape elsewhere, of a # inside a pattern, which
// hmarr/codeowners reads as a comment and gitignore as a character, or of
// braces, which gitignore reads as characters and Ruby's File.fnmatch with
// FNM_EXTGLOB as choices; and / alone names no path gitignore matches.
func patternDoubt(p string) string {
	switch {
	case strings.HasPrefix(p, "!"):
		return "a ! before a pattern, which the documentation says does not negate it"
	case strings.ContainsAny(p, "[]"):
		return "a [ or ], which the documentation says does not make a range"
	case strings.Contains(p, `\`):
		return `a \, whose escape the documentation says does not work before a #, and does not mention elsewhere`
	case strings.Contains(p, "#"):
		return "a # inside a pattern"
	case strings.ContainsAny(p, "{}"):
		return "a brace"
	case strings.Trim(p, "/") == "":
		return "a pattern of / alone"
	}
	return ""
}

// The verdicts of a rule on a path.
const (
	matchNo = iota
	matchYes
	matchDoubt
)

// matches is r's verdict on path, and when it is matchDoubt, why. A
// doubtful rule is matchDoubt when one of its readings matches path or
// leaves it open, and matchNo when none does.
func (r ghRule) matches(m *matcher, path string) (int, string) {
	if r.doubt == "" {
		v := gitignoreMatch(m, r.pattern, path)
		if v == matchDoubt {
			return v, "its last name holds a wildcard and matches a directory above the file, where gitignore matches every file below it and the documentation's example docs/* matches only the files in docs"
		}
		return v, ""
	}
	if strings.ContainsAny(r.pattern, "{}") || strings.Trim(r.pattern, "/") == "" {
		return matchDoubt, r.doubt
	}
	for _, p := range readings(r.pattern) {
		if gitignoreMatch(m, p, path) != matchNo {
			return matchDoubt, r.doubt
		}
	}
	return matchNo, ""
}

// readings are the patterns a doubtful pattern p may stand for, as the
// glob fnmatch reads: p with its \ escapes and [ ] classes as gitignore
// reads them, and with its [ and ] as characters; each with a leading !
// as a character and, as gitignore reads it, negating the rest, which
// would take the path's owners away where the rest matches it; and with
// a # inside, the part before it, as a reading that takes the # for a
// comment sees it. A reading that keeps a \ as a character matches no
// path errata takes, which holds no \.
func readings(p string) []string {
	bases := []string{p}
	if i := strings.IndexByte(p, '#'); i > 0 {
		bases = append(bases, p[:i])
	}
	if strings.HasPrefix(p, "!") {
		bases = append(bases, `\`+p, p[1:])
	}
	var out []string
	for _, b := range bases {
		out = append(out, b, strings.NewReplacer("[", `\[`, "]", `\]`).Replace(b))
	}
	return out
}

// gitignoreMatch is whether the gitignore pattern p matches path, a file
// (gitignore's "PATTERN FORMAT"): a / at its end matches a directory
// alone, a / at its start or inside anchors it at the root and otherwise
// it matches a name at any depth, a trailing /** matches everything below,
// and a pattern that matches a directory matches every file below it. The
// documentation's example /apps/github, **/logs and apps/ match the files
// below the directory; its docs/* does not match docs/build-app/x.md, so a
// last name of * alone matches no directory, and one with another wildcard
// that matches only a directory above the file is matchDoubt.
func gitignoreMatch(m *matcher, p, path string) int {
	dirOnly := strings.HasSuffix(p, "/")
	p = strings.TrimSuffix(p, "/")
	anchored := strings.Contains(p, "/")
	p = strings.TrimPrefix(p, "/")
	if strings.HasSuffix(p, "/**") || p == "**" {
		p += "/*"
	}
	if !anchored {
		p = "**/" + p
	}
	if !dirOnly && m.fnmatch(p, path) {
		return matchYes
	}
	return ancestorMatch(m, p, path, dirOnly)
}

// ancestorMatch is the verdict of p, written for fnmatch, on the
// directories above path, nearest first: matchYes when it matches one and
// its last name holds no wildcard, matchDoubt when its last name holds one
// other than a lone * of a pattern that is no directory's, which matches
// none, and matchNo when it matches none.
func ancestorMatch(m *matcher, p, path string, dirOnly bool) int {
	last := p[strings.LastIndexByte(p, '/')+1:]
	for dir := path; strings.Contains(dir, "/"); {
		dir = dir[:strings.LastIndexByte(dir, '/')]
		if !m.fnmatch(p, dir) {
			continue
		}
		switch {
		case !strings.ContainsAny(last, "*?["):
			return matchYes
		case last != "*" || dirOnly:
			return matchDoubt
		}
	}
	return matchNo
}
