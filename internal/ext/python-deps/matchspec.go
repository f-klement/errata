package pythondeps

import (
	"regexp"
	"strings"
)

// The conda match specs the kind returns as PEP 440 ranges, where conda's
// documentation and PEP 440 give one meaning to the releases of digits and
// dots they admit: ==X is X, >=X and <X bound it, a comma joins clauses
// that must all hold, and =X is X.*, every release that starts with X
// (conda's "Package match specifications",
// https://docs.conda.io/projects/conda/en/latest/user-guide/concepts/pkg-specs.html,
// and pixi's, rattler's MatchSpec). X is a release of digits and dots
// alone, since conda orders a letter, an underscore or a local version
// otherwise than PEP 440. The meanings part on a version checked against
// the range that is a pre, dev or local release, as a PEP 440 lock may
// hold. errata's pep440 leaves every pre and dev release out of a range
// none of whose clauses names one, and conda admits it: >=1.0, <3 and
// ==2.* admit 2.0.0rc1 under conda and not under pep440. Past that,
// conda's <1.26 admits 1.26.0rc1, 1.26.0.dev0 and 1.26.0+local, which PEP
// 440 leaves out, and its >=1.26 and ==1.26 leave out 1.26.0+local, which
// PEP 440 admits. The kind keeps these ranges literal all the same, and
// the corpus counts where the two part. Every other
// form, a build string, a | between alternatives, a bare version, a glob, a
// bracket or an operator outside the four, is returned as written and not
// literal: errata cannot vouch that PEP 440 reads it as conda does.
// testdata/oracle holds both readings of generated specs to this
// (TestMatchSpecsAgreeWithCondaAndRattler).
var condaClause = regexp.MustCompile(`^(==|>=|<|=)([0-9]+(?:\.[0-9]+)*)$`)

// condaRelease is a version of digits and dots, which conda and PEP 440
// order alike.
var condaRelease = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)

// condaRange is the version part of a match spec, written after the name,
// as a PEP 440 range: the range and true when it is of the forms above, or
// the part as written, trimmed, and false. none reports a part that is
// empty, a spec of any version, which names none.
func condaRange(part string) (text string, literal, none bool) {
	t := strings.TrimSpace(part)
	if t == "" {
		return "", false, true
	}
	clauses := strings.Split(t, ",")
	for i, c := range clauses {
		m := condaClause.FindStringSubmatch(c)
		if m == nil {
			return t, false, false
		}
		if m[1] == "=" {
			clauses[i] = "==" + m[2] + ".*"
		}
	}
	return strings.Join(clauses, ","), true, false
}

// matchSpec cuts a conda match spec, such as conda-forge::numpy>=1.26, into
// its channel, "" for none, its name and the rest after the name. The name
// ends at the first character no conda name holds.
func matchSpec(s string) (channel, name, rest string) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "::"); i >= 0 {
		channel, s = s[:i], s[i+2:]
	}
	end := strings.IndexAny(s, " \t=<>!~|,[*")
	if end < 0 {
		end = len(s)
	}
	return channel, s[:end], s[end:]
}

// condaFound is the value of a match spec's version part at line, under the
// condition of its channel, or false when the part names no version.
func condaFound(part, channel string, line int) (found, bool) {
	text, literal, none := condaRange(part)
	if none {
		return found{}, false
	}
	return withChannel(found{text: text, line: line, notLiteral: !literal}, channel), true
}
