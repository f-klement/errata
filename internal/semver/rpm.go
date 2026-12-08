package semver

import "strings"

// parseRPM reads t as rpm reads an EVR: an epoch of digits before a colon,
// the version, and a release after the last hyphen. The version and the
// release hold letters, digits and . _ + ~ ^, as rpmbuild accepts them. rpm
// takes a version that starts with a letter, but no package of a
// distribution ships one, and errata refuses it so that a word such as
// latest is not a version. A version with no release stands for every
// release of it, as rpm matches it in Requires: it is partial.
func parseRPM(t string) (Version, error) {
	v := Version{epoch: "0", syn: codeRPM}
	rest, err := v.cutPackageEpoch(t, "rpm")
	if err != nil {
		return Version{}, err
	}
	version, release, hasRelease := cutRevision(rest)
	if err := checkPackagePart(version, "version", true, rpmChar); err != nil {
		return Version{}, err
	}
	if hasRelease {
		if err := checkPackagePart(release, "release after the last -", false, rpmChar); err != nil {
			return Version{}, err
		}
	}
	v.build, v.exact = rest, hasRelease
	return v, nil
}

func rpmChar(c byte) bool { return isAlnum(c) || strings.IndexByte("._+~^", c) >= 0 }

// rpmRank places a version among the releases of its epoch and version:
// -1 for a version with no release, which lies below every release of it,
// 1 for a bound above every release of it (ceil), and 0 for a release.
func rpmRank(v Version, hasRelease bool) int {
	switch {
	case v.ceil:
		return 1
	case !hasRelease:
		return -1
	}
	return 0
}

// cmpRPMRelease orders two versions of one epoch and version by their
// ranks (rpmRank), and two releases by rpmvercmp.
func cmpRPMRelease(rankA int, a string, rankB int, b string) int {
	if rankA != rankB || rankA != 0 {
		return cmpInt(rankA, rankB)
	}
	return rpmvercmp(a, b)
}

// rpmvercmp orders two versions or two releases as rpm's rpmvercmp does.
// It skips the bytes that are neither letters, digits, ~ nor ^, so 1_0
// equals 1.0; a ~ lies below anything, even the end, and a ^ above the
// end and below anything else. Then it compares a run of digits with a run
// of digits as a number, a run of letters with a run of letters by its
// bytes, and a number above letters.
func rpmvercmp(a, b string) int {
	if a == b {
		return 0
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		i, j = runOf(a, i, isRPMSep), runOf(b, j, isRPMSep)
		if c, marked := rpmMark(a, i, b, j); marked {
			if c != 0 {
				return c
			}
			i, j = i+1, j+1
			continue
		}
		if i == len(a) || j == len(b) {
			break
		}
		var c int
		if c, i, j = rpmSegment(a, i, b, j); c != 0 {
			return c
		}
	}
	return cmpInt(len(a)-i, len(b)-j)
}

// isRPMSep reports whether rpmvercmp skips c.
func isRPMSep(c byte) bool { return !isAlnum(c) && c != '~' && c != '^' }

// rpmMark compares a ~ or a ^ at i of a or at j of b, and reports whether
// either is one: 0 when both are the same mark, which rpmvercmp then
// passes.
func rpmMark(a string, i int, b string, j int) (int, bool) {
	ca, cb := byteAt(a, i), byteAt(b, j)
	switch {
	case ca == '~' || cb == '~':
		return cmpFlags(cb == '~', ca == '~'), true
	case ca != '^' && cb != '^':
		return 0, false
	case i == len(a) || j == len(b):
		// The end of one is below a ^ of the other.
		return cmpInt(len(a)-i, len(b)-j), true
	}
	return cmpFlags(cb == '^', ca == '^'), true
}

// byteAt is the byte at i of s, 0 past its end.
func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// rpmSegment compares the runs at i of a and j of b, both bytes there:
// digits with digits as numbers, letters with letters by their bytes, and
// a number above letters. It is the result and the ends of the two runs.
func rpmSegment(a string, i int, b string, j int) (int, int, int) {
	in := isLetter
	if isDigit(a[i]) {
		in = isDigit
	}
	ei, ej := runOf(a, i, in), runOf(b, j, in)
	switch {
	case ej == j && isDigit(a[i]):
		return 1, ei, ej
	case ej == j:
		return -1, ei, ej
	case isDigit(a[i]):
		return cmpNum(num(strings.TrimLeft(a[i:ei], "0")), num(strings.TrimLeft(b[j:ej], "0"))), ei, ej
	}
	return strings.Compare(a[i:ei], b[j:ej]), ei, ej
}

// rpmOperators are rpm's comparison operators in Requires, longest first.
var rpmOperators = []string{"<=", ">=", "<", ">", "="}

// rpmClause reads one comparator as rpm reads one in Requires. A version
// with no release compares with the epoch and version alone, so = 1.0
// admits every release of 1.0 and > 1.0 none of them; a version with a
// release is the one version.
func rpmClause(t string) (clause, error) {
	op, v, err := packageComparator(t, "rpm", rpmOperators, parseRPM)
	switch {
	case err != nil:
		return clause{}, err
	case v.exact:
		return clause{iv: orderedBy(op, v)}, nil
	}
	all := rpmReleases(v)
	switch op {
	case ">=":
		return clause{iv: interval{lo: all.lo, hi: bound{inf: true}}}, nil
	case ">":
		return clause{iv: interval{lo: bound{v: all.hi.v}, hi: bound{inf: true}}}, nil
	case "<=":
		return clause{iv: interval{lo: bound{inf: true}, hi: all.hi}}, nil
	case "<":
		return clause{iv: interval{lo: bound{inf: true}, hi: bound{v: v}}}, nil
	}
	return clause{iv: all}, nil
}

// rpmReleases is the interval of every release of v, a version with no
// release, which rpm's Requires matches as any of them.
func rpmReleases(v Version) interval {
	top := v
	top.ceil = true
	return interval{lo: bound{v: v, inc: true}, hi: bound{v: top, inc: true}}
}

// rpmSameVersion reports whether a and b, one of them with no release,
// have one epoch and one version, so the one stands for a release of the
// other, or both for every release of it.
func rpmSameVersion(a, b Version) bool {
	av, _, _ := cutRevision(a.build)
	bv, _, _ := cutRevision(b.build)
	return cmpNum(a.epoch, b.epoch) == 0 && rpmvercmp(av, bv) == 0
}
