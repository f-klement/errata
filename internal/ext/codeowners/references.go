package codeowners

import (
	"strings"
	"unicode/utf8"
)

// references is Gitlab::CodeOwners::ReferenceExtractor#raw_references of
// an entry's owner text: the names, then the roles, then the email
// addresses its three patterns scan out of it, each list without
// repeats, a name written @name and a role @@role. A word the patterns do
// not take, such as a name with no @ or a # and what follows it, is no
// owner, as GitLab reads none from it.
func references(text string) []string {
	var out []string
	for _, n := range uniq(scanNames(text)) {
		out = append(out, "@"+n)
	}
	for _, r := range uniq(scanRoles(text)) {
		out = append(out, "@@"+r)
	}
	return append(out, uniq(scanEmails(text))...)
}

// uniq is Ruby's uniq: each string once, where it first stands.
func uniq(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// startsReference reports whether an @ at i may start a reference:
// (?<![\w@]), no word character or @ before it.
func startsReference(s string, i int) bool {
	return i == 0 || !isWordByte(s[i-1]) && s[i-1] != '@'
}

// scanNames is text.scan(NAME_REGEXP): (?<![\w@])@ and a full namespace
// after it, PathRegex::FULL_NAMESPACE_FORMAT_REGEX, as Ruby's engine
// takes the first match at each place, scanning on from its end.
func scanNames(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '@' || !startsReference(s, i) {
			continue
		}
		if end, ok := fullNamespace(s, i+1, 0); ok {
			out = append(out, s[i+1:end])
			i = end - 1
		}
	}
	return out
}

// maxAncestors is Namespace::NUMBER_OF_ANCESTORS_ALLOWED, how many
// namespace/ a full namespace may hold before its last name; maxNameLen
// is Namespace::URL_MAX_LENGTH, how long each name may be... plus one: the
// pattern is a start character, up to 254 more and an end character.
const (
	maxAncestors = 20
	maxNameLen   = 256
)

// fullNamespace is FULL_NAMESPACE_FORMAT_REGEX at pos,
// (NS/){,20}NS where NS is NAMESPACE_FORMAT_REGEX, matched as Ruby
// backtracks: a further NS/ first, which can only take the whole run of
// name characters before a /, then the longest NS that ends the match. The
// end of the match, and false when none starts at pos.
func fullNamespace(s string, pos, depth int) (int, bool) {
	run := pos
	for run < len(s) && isNameByte(s[run]) {
		run++
	}
	if depth < maxAncestors && at(s, run) == '/' && validName(s, pos, run) {
		if end, ok := fullNamespace(s, run+1, depth+1); ok {
			return end, true
		}
	}
	for end := min(run, pos+maxNameLen); end > pos; end-- {
		if validName(s, pos, end) {
			return end, true
		}
	}
	return 0, false
}

// isNameByte is a byte a namespace name may hold: [a-zA-Z0-9_\-\.].
func isNameByte(b byte) bool { return isWordByte(b) || b == '-' || b == '.' }

// validName reports whether s[pos:end], a run of name bytes, is
// NAMESPACE_FORMAT_REGEX: [a-zA-Z0-9_.][a-zA-Z0-9_\-.]{0,254}[a-zA-Z0-9_\-]
// or one [a-zA-Z0-9_], not followed by (?<!\.git|\.atom).
func validName(s string, pos, end int) bool {
	n := end - pos
	switch {
	case n < 1 || n > maxNameLen:
		return false
	case n == 1 && !isWordByte(s[pos]):
		return false
	case n > 1 && (s[pos] == '-' || s[end-1] == '.'):
		return false
	}
	return !strings.HasSuffix(s[:end], ".git") && !strings.HasSuffix(s[:end], ".atom")
}

// roles are ROLES_MAP's keys, the roles a @@ reference names.
var roles = []string{"developer", "maintainer", "owner"}

// scanRoles is text.scan(ROLE_REGEXP), (?<![\w@])@@(role)s?(?:\s|$) with
// the i flag: the role as written, an s after it too, before a blank or
// the end. The match takes the blank, so the scan goes on after it.
func scanRoles(s string) []string {
	var out []string
	for i := 0; i+2 <= len(s); i++ {
		if !strings.HasPrefix(s[i:], "@@") || !startsReference(s, i) {
			continue
		}
		if end, ok := role(s, i+2); ok {
			out = append(out, s[i+2:end])
			i = end
		}
	}
	return out
}

// role is the end of a role named at pos, an s after it taken when a
// blank or the end follows, and false when no role is named there so.
func role(s string, pos int) (int, bool) {
	for _, r := range roles {
		end := pos + len(r)
		if end > len(s) || !strings.EqualFold(s[pos:end], r) {
			continue
		}
		if (at(s, end) == 's' || at(s, end) == 'S') && roleEnds(s, end+1) {
			return end + 1, true
		}
		return end, roleEnds(s, end)
	}
	return 0, false
}

// roleEnds is (?:\s|$) at i.
func roleEnds(s string, i int) bool { return i >= len(s) || isBlank(s[i]) }

// Email addresses are EMAIL_REGEXP, [^@\s]{1,100}@[^@\s]{1,255}(?<!\W):
// up to 100 characters before the @ and up to 255 after it, the last of
// which is an ASCII word character.
const (
	maxLocal  = 100
	maxDomain = 255
)

// scanEmails is text.scan(EMAIL_REGEXP). An address holds no blank, so
// each run of the text between blanks is scanned alone.
func scanEmails(s string) []string {
	var out []string
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' }) {
		out = append(out, emailsIn(word)...)
	}
	return out
}

// emailsIn is the addresses in word, a run with no blank, split at its @s
// into pieces. A match that starts in a piece takes the @ after it, so it
// starts at the first place no further than 100 characters before that @
// and no earlier than where the scan stands; it ends at the last ASCII word
// character of the first 255 characters of the next piece, and no match
// starts in the piece when there is none.
func emailsIn(word string) []string {
	pieces := strings.Split(word, "@")
	var out []string
	cur, off := 0, 0
	for k := 0; k+1 < len(pieces); k++ {
		at := off + len(pieces[k])
		start := max(cur, off, backRunes(word, at, maxLocal))
		off = at + 1
		if start >= at {
			continue
		}
		if end, ok := domainEnd(word, off, off+len(pieces[k+1])); ok {
			out = append(out, word[start:end])
			cur = end
		}
	}
	return out
}

// backRunes is the place n characters before i in s, or 0.
func backRunes(s string, i, n int) int {
	for ; n > 0 && i > 0; n-- {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
	}
	return i
}

// domainEnd is the end of the longest run from start, of 255 characters at
// most and inside end, whose last character is an ASCII word character.
func domainEnd(s string, start, end int) (int, bool) {
	last, n := -1, 0
	for i, r := range s[start:end] {
		if n++; n > maxDomain {
			break
		}
		if r < utf8.RuneSelf && isWordByte(s[start+i]) {
			last = start + i + 1
		}
	}
	return last, last > 0
}
