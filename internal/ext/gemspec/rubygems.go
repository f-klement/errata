package gemspec

import (
	"regexp"
	"strings"
)

// The grammar of a version and a requirement, as RubyGems 3.6.7 writes
// them in lib/rubygems/version.rb and lib/rubygems/requirement.rb.
// VERSION_PATTERN's atomic group (?>...) matches what the plain group does
// here, since nothing after it could take back what it matched, and
// Ruby's \s is [ \t\r\n\f\v].
const (
	versionPattern = `[0-9]+(?:\.[0-9a-zA-Z]+)*(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?`
	rubySpace      = `[ \t\r\n\f\v]*`
)

var (
	// anchoredVersion is Gem::Version::ANCHORED_VERSION_PATTERN, which
	// Version.new holds a version to.
	anchoredVersion = regexp.MustCompile(`^` + rubySpace + `(?:` + versionPattern + `)?` + rubySpace + `$`)
	// requirementPattern is Gem::Requirement::PATTERN: an operator, = when
	// it is left out, and a version.
	requirementPattern = regexp.MustCompile(`^` + rubySpace + `(=|!=|>|<|>=|<=|~>)?` + rubySpace + `(` + versionPattern + `)` + rubySpace + `$`)
	// segment is one of Gem::Version#segments: a run of digits or of letters.
	segment = regexp.MustCompile(`[0-9]+|[a-zA-Z]+`)
)

// version is the version Gem::Version.new stores for s, which it strips
// and whose - it writes .pre., and false for one it refuses. A blank s is
// the version 0 to RubyGems; the reader refuses it, as no gem means it.
func version(s string) (string, bool) {
	if !anchoredVersion.MatchString(s) || strings.Trim(s, " \t\r\n\f\v") == "" {
		return "", false
	}
	return strings.ReplaceAll(strings.Trim(s, " \t\r\n\f\v\x00"), "-", ".pre."), true
}

// requirement is the requirement Gem::Requirement.parse reads from s, as
// Requirement#to_s writes it: the operator, a space and the version; and
// false for one RubyGems refuses.
func requirement(s string) (string, bool) {
	m := requirementPattern.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	op := m[1]
	if op == "" {
		op = "="
	}
	return op + " " + strings.ReplaceAll(m[2], "-", ".pre."), true
}

// fourPart reports whether the requirement r, as requirement writes it,
// names a version of four release segments, which required_ruby_version=
// rewrites when the version is 2.1 or later: ~> 2.7.0.0 reads = 2.7.0.
// The reader refuses such a requirement rather than follow the rewrite.
func fourPart(r string) bool {
	_, v, _ := strings.Cut(r, " ")
	n := 0
	for _, s := range segment.FindAllString(v, -1) {
		if s[0] < '0' || s[0] > '9' {
			break
		}
		n++
	}
	return n == 4
}

// summaryLines are what summary= joins: a word, a - and a line end before
// a word, which lose the line end, and any other line end, which reads as
// a space with the blanks after it.
var (
	hyphenBreak = regexp.MustCompile(`(\w-)\n[ \t]*(\w)`)
	lineBreak   = regexp.MustCompile(`\n[ \t]*`)
)

// summary is the summary summary= stores for s: s.to_s.strip, then the two
// joins of summaryLines. Ruby's strip takes NUL and white space from both
// ends.
func summary(s string) string {
	s = strings.Trim(s, "\x00\t\n\v\f\r ")
	s = hyphenBreak.ReplaceAllString(s, "$1$2")
	return lineBreak.ReplaceAllString(s, " ")
}
