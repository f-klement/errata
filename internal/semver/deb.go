package semver

import (
	"fmt"
	"slices"
	"strings"
)

// maxDebEpoch is the largest epoch dpkg reads, INT_MAX: dpkg's parseversion
// refuses a larger one as too big.
const maxDebEpoch = num("2147483647")

// parseDeb reads t as dpkg's parseversion reads a version: an epoch of
// digits before the first colon, the upstream version, and a revision after
// its last hyphen. The upstream version starts with a digit and holds
// letters, digits, dots, plus signs, tildes, hyphens and colons, the
// revision letters, digits, dots, plus signs and tildes.
// dpkg only warns of a first character that is not a digit, or of another
// character, and its tools refuse such a version in a package; errata
// refuses it too, so a word such as latest is not a version.
func parseDeb(t string) (Version, error) {
	v := Version{epoch: "0", syn: codeDeb, exact: true}
	rest, err := v.cutPackageEpoch(t, "dpkg")
	if err != nil {
		return Version{}, err
	}
	upstream, revision, hasRevision := cutRevision(rest)
	if err := checkPackagePart(upstream, "upstream version", true, debUpstreamChar); err != nil {
		return Version{}, err
	}
	if hasRevision {
		if err := checkPackagePart(revision, "revision after the last -", false, debRevisionChar); err != nil {
			return Version{}, err
		}
	}
	v.build = rest
	return v, nil
}

// cutPackageEpoch takes the epoch before the first colon of t, if any, into
// v, and is the rest. who names the tool whose epoch it reads: dpkg's is at
// most maxDebEpoch, rpm's any number.
func (v *Version) cutPackageEpoch(t, who string) (string, error) {
	epoch, rest, found := strings.Cut(t, ":")
	if !found {
		return t, nil
	}
	e, ok := parseNum(epoch)
	if !ok {
		return "", fmt.Errorf("the epoch before the first : is not a number, as %s writes one", who)
	}
	if who == "dpkg" && cmpNum(e, maxDebEpoch) > 0 {
		return "", fmt.Errorf("the epoch is above %s, the largest dpkg reads", maxDebEpoch)
	}
	v.epoch = e
	return rest, nil
}

// cutRevision splits s at its last hyphen into the version before it and
// the revision (dpkg) or release (rpm) after it, and reports whether there
// was one.
func cutRevision(s string) (string, string, bool) {
	i := strings.LastIndexByte(s, '-')
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// checkPackagePart refuses the part of a package's version named what when
// it is empty, when it does not start with a digit where digitFirst asks
// one to, or when it holds a byte in does not take.
func checkPackagePart(s, what string, digitFirst bool, in func(byte) bool) error {
	if s == "" {
		return fmt.Errorf("the %s is empty", what)
	}
	if digitFirst && !isDigit(s[0]) {
		return fmt.Errorf("the %s starts with %q, where a digit starts one", what, s[0])
	}
	for i := range len(s) {
		if !in(s[i]) {
			return fmt.Errorf("the %s holds %q, which a version does not", what, s[i])
		}
	}
	return nil
}

func debUpstreamChar(c byte) bool { return isAlnum(c) || strings.IndexByte(".+~-:", c) >= 0 }
func debRevisionChar(c byte) bool { return isAlnum(c) || strings.IndexByte(".+~", c) >= 0 }

// cmpPackage orders two versions of dpkg or of rpm by the tool's own
// rules: the epochs as numbers, then the versions and the revisions or
// releases, each by verrevcmp or rpmvercmp. Both are read in one syntax,
// the syntax of a.
func cmpPackage(a, b Version) int {
	if c := cmpNum(a.epoch, b.epoch); c != 0 {
		return c
	}
	av, ar, aHas := cutRevision(a.build)
	bv, br, bHas := cutRevision(b.build)
	if a.syn == codeDeb {
		if c := verrevcmp(av, bv); c != 0 {
			return c
		}
		return verrevcmp(ar, br)
	}
	if c := rpmvercmp(av, bv); c != 0 {
		return c
	}
	return cmpRPMRelease(rpmRank(a, aHas), ar, rpmRank(b, bHas), br)
}

// verrevcmp orders two upstream versions or two revisions as dpkg's
// verrevcmp does: in turn a run of bytes that are not digits, compared byte
// by byte by debOrder, and a run of digits, compared as a number, a
// missing run as an empty one. So 1.0 and 1.0-0 are one version.
func verrevcmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for nonDigitAt(a, i) || nonDigitAt(b, j) {
			if c := cmpInt(debOrder(a, i), debOrder(b, j)); c != 0 {
				return c
			}
			i, j = i+1, j+1
		}
		ei, ej := runOf(a, i, isDigit), runOf(b, j, isDigit)
		if c := cmpNum(num(strings.TrimLeft(a[i:ei], "0")), num(strings.TrimLeft(b[j:ej], "0"))); c != 0 {
			return c
		}
		i, j = ei, ej
	}
	return 0
}

// nonDigitAt reports whether s has a byte at i that is not a digit.
func nonDigitAt(s string, i int) bool { return i < len(s) && !isDigit(s[i]) }

// debOrder is dpkg's order of the byte at i of s: ~ below the end of the
// string or a digit, which are below a letter, which is below any other
// byte, so 1.0~rc1 is below 1.0, 1.0a below 1.0+, and 1.0-a above 1.0-1,
// since a letter meets the digit of the other.
func debOrder(s string, i int) int {
	switch {
	case i >= len(s), isDigit(s[i]):
		return 0
	case isLetter(s[i]):
		return int(s[i])
	case s[i] == '~':
		return -1
	}
	return int(s[i]) + 256
}

// debOperators are the relations of a Depends field, longest first; dpkg
// reads the old < and > as <= and >=, and errata refuses them.
var debOperators = []string{"<<", "<=", ">>", ">=", "="}

// debClause reads one relation as dpkg reads it in Depends: an operator of
// debOperators and a version, where << and >> are strictly below and
// above.
func debClause(t string) (clause, error) {
	op, v, err := packageComparator(t, "dpkg", debOperators, parseDeb)
	if err != nil {
		return clause{}, err
	}
	if op == "<<" || op == ">>" {
		op = op[:1]
	}
	return clause{iv: orderedBy(op, v)}, nil
}

// packageComparator reads the comparator t of dpkg or rpm: one of ops,
// which every comparator starts with, and a version parse reads.
func packageComparator(t, who string, ops []string, parse func(string) (Version, error)) (string, Version, error) {
	if !slices.ContainsFunc(ops, func(o string) bool { return strings.HasPrefix(t, o) }) {
		if _, err := parse(t); err != nil {
			return "", Version{}, fmt.Errorf("%s: not a version, since %w, and %s writes a comparator as one of %s and a version", quoteToken(t), err, who, strings.Join(ops, ", "))
		}
		return "", Version{}, fmt.Errorf("%s: %s writes a comparator as one of %s and a version", quoteToken(t), who, strings.Join(ops, ", "))
	}
	op, rest, err := cutOperator(t, ops)
	if err != nil {
		return "", Version{}, err
	}
	v, err := parse(rest)
	if err != nil {
		return "", Version{}, fmt.Errorf("%s is not a version: %w", quoteToken(rest), err)
	}
	return op, v, nil
}

// packageString is v as dpkg or rpm writes it: the epoch and a colon when
// the epoch is not 0, or when the version after it holds a colon, since
// dpkg reads the first colon as the epoch's (0:1:2 is 1:2 at epoch 0,
// and 1:2 alone is 2 at epoch 1); then the version as written.
func (v Version) packageString() string {
	if v.epoch == "0" && !strings.Contains(v.build, ":") {
		return v.build
	}
	return string(v.epoch) + ":" + v.build
}
