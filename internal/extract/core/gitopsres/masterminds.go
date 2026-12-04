package gitopsres

import (
	"regexp"
	"strings"
)

// Argo CD resolves a git source's targetRevision with versions.MaxVersion
// (util/versions/tags.go), called first in resolveRevisionWithOptions
// (util/git/client.go): a text Masterminds/semver v3 reads as a version is
// taken as written, and one it reads as a constraint and not as a version
// is the highest tag that satisfies it. The patterns below are the
// library's own at v3.4.0, the version Argo CD's go.mod requires.
const (
	// mmLoose is looseSemVerRegex (version.go), which NewVersion matches
	// under its default CoerceNewVersion.
	mmLoose = `v?([0-9]+)(\.[0-9]+)?(\.[0-9]+)?` +
		`(-([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?` +
		`(\+([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?`
	// mmVersion is cvRegex (constraints.go), the version of a constraint,
	// whose numbers may be x, X or *.
	mmVersion = `v?([0-9|x|X|\*]+)(\.[0-9|x|X|\*]+)?(\.[0-9|x|X|\*]+)?` +
		`(-([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?` +
		`(\+([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?`
	// mmOps are the operators of a constraint, the empty one among them.
	mmOps = `=||!=|>|<|>=|=>|<=|=<|~|~>|\^`
)

var (
	looseVersion = regexp.MustCompile(`^` + mmLoose + `$`)
	// hyphenRange is constraintRangeRegex, a range such as 1.0 - 2.0,
	// which NewConstraint rewrites first (rewriteRange).
	hyphenRange = regexp.MustCompile(`\s*(` + mmVersion + `)\s+-\s+(` + mmVersion + `)\s*`)
	// andGroup is validConstraintRegex, a group of constraints that hold
	// together, which each side of a || must be.
	andGroup = regexp.MustCompile(`^(\s*(` + mmOps + `)\s*(` + mmVersion + `)\s*)((?:\s+|,\s*)(` + mmOps + `)\s*(` + mmVersion + `)\s*)*$`)
)

// tagConstraint reports whether MaxVersion resolves text against the tags:
// NewVersion refuses it and NewConstraint reads it. NewConstraint also
// refuses a group whose version it then fails to read, a pre-release such
// as 01, a number past 64 bits, or a number part with x, * or | in it,
// such as 1x or 1|2; errata counts that one a constraint too, which errs
// toward not literal. A text that matches looseVersion but
// NewVersion refuses, such as 1.2.3-01, NewConstraint refuses as well, so
// Argo CD takes it as written either way.
func tagConstraint(text string) bool {
	if looseVersion.MatchString(text) {
		return false
	}
	for group := range strings.SplitSeq(rewriteRange(text), "||") {
		if !andGroup.MatchString(group) {
			return false
		}
	}
	return true
}

// rewriteRange is text with each range a - b written >= a, <= b, as
// NewConstraint's rewriteRange writes it. That one replaces the first
// occurrence of each match's text in turn, which can land inside an
// earlier replacement, so the two strings may differ: for 1 - 2 - 3 2 - 3
// they do. They differ only where a " - " between versions is left over,
// which no group matches (andGroup), so both are refused and the verdict
// is the same.
func rewriteRange(text string) string {
	return hyphenRange.ReplaceAllString(text, ">= ${1}, <= ${11} ")
}
