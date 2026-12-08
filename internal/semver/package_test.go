package semver

import (
	"bufio"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// oracleLines is the lines of the oracle table testdata/name, each split
// into its fields, without the comment lines that say how the tool wrote it.
func oracleLines(t *testing.T, name string, fields int) [][]string {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines [][]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") {
			continue
		}
		parts := strings.Fields(sc.Text())
		if len(parts) != fields {
			t.Fatalf("%s: %q has %d fields, want %d", name, sc.Text(), len(parts), fields)
		}
		lines = append(lines, parts)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(lines) < 100 {
		t.Fatalf("%s holds %d lines", name, len(lines))
	}
	return lines
}

// sameOrder checks that Compare orders every pair of the oracle table name
// in syn as the tool did, and that the versions the syntax refuses are
// exactly refusedHere.
func sameOrder(t *testing.T, syn Syntax, name string, refusedHere []string) {
	t.Helper()
	var unread []string
	for _, l := range oracleLines(t, name, 3) {
		a, errA := syn.ParseVersion(l[0])
		b, errB := syn.ParseVersion(l[1])
		if errA != nil || errB != nil {
			for _, k := range []int{0, 1} {
				if _, err := syn.ParseVersion(l[k]); err != nil && !slices.Contains(unread, l[k]) {
					unread = append(unread, l[k])
				}
			}
			continue
		}
		want, _ := strconv.Atoi(l[2])
		if got := Compare(a, b); got != want {
			t.Errorf("%s: Compare(%q, %q) = %d, the tool gives %d", syn, l[0], l[1], got, want)
		}
	}
	if slices.Sort(unread); !slices.Equal(unread, refusedHere) {
		t.Errorf("%s refuses %q of %s, want %q", syn, unread, name, refusedHere)
	}
}

// sameRelations checks that each line of the oracle table name, v op b
// and the tool's answer, is Satisfies' answer for v and the range op b.
func sameRelations(t *testing.T, syn Syntax, name string) {
	t.Helper()
	for _, l := range oracleLines(t, name, 4) {
		v := mustVersionOf(t, syn, l[0])
		r := mustRangeOf(t, syn, l[1]+" "+l[2])
		if got := Satisfies(v, r); got != (l[3] == "True") {
			t.Errorf("%s: %q satisfies %q (%s) %v, the tool says %s", syn, l[0], l[1]+" "+l[2], r, got, l[3])
		}
	}
}

// dpkg is the oracle: dpkg --compare-versions ordered every pair of 61
// versions with epochs, ~rc, +deb12u1, 1ubuntu2, 1.0 beside 1.0-0, and
// leading zeros, and held or refused each relation of Depends; five pairs
// of epochs 9 and 10 follow, added by hand. The planted breaks: ~ ordered
// above the end of the string in debOrder, the revision left out of
// cmpPackage, and the epochs compared as text.
func TestDebOrdersAsDpkg(t *testing.T) {
	sameOrder(t, Deb, "dpkg-order.txt", nil)
	sameRelations(t, Deb, "dpkg-relations.txt")
}

// rpm is the oracle: rpm.vercmp ordered every pair of 62 versions with
// epochs, ~ and ^, digits beside letters, separators and leading zeros,
// with five pairs of epochs 9 and 10 added by hand, and rpm's dependency
// match held or refused each comparator of Requires. A version with no
// release matches every release of it there, so 1.0 satisfies = 1.0-1, and
// = 1.0 admits 1.0-2.el9. errata refuses a1.0, which rpm reads, since its
// version does not start with a digit. The planted breaks: a number below
// letters in rpmSegment, > 1.0 admitting the releases of 1.0, and the
// epochs compared as text.
func TestRPMOrdersAsRpm(t *testing.T) {
	sameOrder(t, RPM, "rpm-vercmp.txt", []string{"a1.0"})
	sameRelations(t, RPM, "rpm-requires.txt")
}

// A value that is not a version of dpkg or rpm is refused with the reason,
// never read as an empty version that every range admits; nor is it a
// range, which takes an operator. A value with no operator that is no
// version either, such as a package reply of git20230101-1, gives the
// version's reason beside the range's. The planted breaks: checkPackagePart
// taking an empty part; packageComparator leaving out the version's
// reason; debRevisionChar taking a colon.
func TestPackageVersionsRefuse(t *testing.T) {
	for syn, cases := range map[Syntax]map[string]string{
		Deb: {
			"latest":       "starts with 'l', where a digit starts one",
			"1.0-":         "the revision after the last - is empty",
			"-1":           "the upstream version is empty",
			":1.0":         "the epoch before the first : is not a number",
			"1:":           "the upstream version is empty",
			"+1:1.0":       "the epoch before the first : is not a number",
			"2147483648:1": "the epoch is above 2147483647",
			"1.0_1":        "holds '_'",
			"1.0-1_1":      "holds '_'",
			"1.0-1:1":      "the epoch before the first : is not a number",
			"1:1.0-1:1":    "the revision after the last - holds ':'",
			"1 0":          "holds ' '",
		},
		RPM: {
			"latest": "starts with 'l', where a digit starts one",
			"1.0-":   "the release after the last - is empty",
			":1.0":   "the epoch before the first : is not a number",
			"1.0/1":  "holds '/'",
			"-1":     "the version is empty",
		},
	} {
		for in, want := range cases {
			if v, err := syn.ParseVersion(in); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: ParseVersion(%q) = %s, %v, want an error naming %q", syn, in, v, err, want)
			}
		}
	}
	refused(t, Deb, map[string]string{
		"<1.0":          "dpkg writes a comparator as one of <<, <=, >>, >=, =",
		">= 1.0 2.0":    "one operator and one version",
		"<< 1 || >> 2":  "has no ||",
		"== 1.0":        "one operator and one version",
		"==1.0":         `"=1.0" is not a version`,
		">= 1.0,":       "a comparator beside a comma is empty",
		">= latest":     "where a digit starts one",
		"git20230101-1": "not a version, since the upstream version starts with 'g', where a digit starts one, and dpkg writes a comparator as one of",
	})
	refused(t, RPM, map[string]string{
		"==1.0":     `"=1.0" is not a version`,
		"!= 1.0":    "rpm writes a comparator as one of <=, >=, <, >, =",
		"1.0, 2.0":  "rpm writes a comparator",
		"=>1.0":     `">1.0" is not a version`,
		"package x": "rpm writes a comparator",
		"latest":    "not a version, since the version starts with 'l', where a digit starts one, and rpm writes a comparator as one of",
	})
	for _, syn := range []Syntax{Deb, RPM} {
		if _, err := syn.ParseRange("1.0"); err == nil || !strings.Contains(err.Error(), "writes a comparator as one of") || strings.Contains(err.Error(), "not a version") {
			t.Errorf("%s: ParseRange(1.0): %v, want the bare version refused as a range", syn, err)
		}
	}
}

// The unset syntax reads neither dpkg's nor rpm's own forms, so a rule that
// sets no syntax reads what it read before deb and rpm came. The planted
// break: Any reading as Deb.
func TestAnyReadsNoPackageVersion(t *testing.T) {
	for _, s := range []string{"1.0~rc1", "1:1.0-1", "1:2.38.1-5+deb12u3", "1.0^git1"} {
		if v, err := Any.Parse(s); err == nil {
			t.Errorf("the unset syntax reads %q as %s", s, v)
		}
	}
}

// Under dpkg a version stands for itself, revision and all; under rpm a
// version with no release stands for every release of it, as Requires
// matches one, so 1.0 agrees with 1.0-3.el9 and 1.0-1 does not agree with
// 1.0-2. The planted break: rpmSameVersion comparing the releases too.
func TestPackageVersionsAgree(t *testing.T) {
	for _, c := range []struct {
		syn   Syntax
		a, b  string
		agree bool
	}{
		{Deb, "1.0", "1.0-0", true},
		{Deb, "0:1.0-1", "1.0-1", true},
		{Deb, "1.0", "1.0-1", false},
		{Deb, "1.0-1", "1.0-1+b1", false},
		{RPM, "1.0", "1.0-3.el9", true},
		{RPM, "1.0-3.el9", "1.0", true},
		{RPM, "0:1.0", "1.0-1", true},
		{RPM, "1:1.0", "1.0-1", false},
		{RPM, "1.0", "1.1-1", false},
		{RPM, "1.0-1", "1.0-2", false},
		{RPM, "1_0", "1.0", true},
	} {
		if got := AgreeAt(mustVersionOf(t, c.syn, c.a), mustVersionOf(t, c.syn, c.b)); got != c.agree {
			t.Errorf("%s: %q and %q agree %v, want %v", c.syn, c.a, c.b, got, c.agree)
		}
	}
	var values []Value
	for _, s := range []string{"1.0", "1.0-1", "1.0-2"} {
		v, err := RPM.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		values = append(values, v)
	}
	if out := Agree(values); out.Holds || out.First != 1 || out.Second != 2 {
		t.Errorf("rpm: 1.0, 1.0-1 and 1.0-2 agree: %+v", out)
	}
}

// A range reads back as the tool writes it: dpkg's strict operators as <<
// and >>, and each version as written. dpkg and rpm have no rule for
// pre-releases, so ranges that share only a ~ version overlap. dpkg's
// 0:1:2 is the version 1:2 at epoch 0, so it keeps its epoch when written.
// The planted breaks: orderOp writing < for dpkg; packageString leaving
// out an epoch of 0 before a version that holds a colon.
func TestPackageRangesRead(t *testing.T) {
	for _, c := range []struct {
		syn       Syntax
		in, wants string
	}{
		{Deb, ">= 1:1.0-1, << 1:2.0", ">=1:1.0-1 <<1:2.0"},
		{Deb, ">>1.0~rc1", ">>1.0~rc1"},
		{Deb, "= 2.36-9+deb12u10", "=2.36-9+deb12u10"},
		{Deb, ">= 0:1:2", ">=0:1:2"},
		{Deb, ">= 1:2", ">=1:2"},
		{RPM, ">= 1.0-1.el9, < 2", ">=1.0-1.el9 <2"},
		{RPM, "= 1.0", ">=1.0 <=1.0"},
		{RPM, "> 1.0", ">1.0"},
	} {
		if got := mustRangeOf(t, c.syn, c.in).String(); got != c.wants {
			t.Errorf("%s: %q reads as %s, want %s", c.syn, c.in, got, c.wants)
		}
	}
	for _, syn := range []Syntax{Deb, RPM} {
		if !Overlap([]Range{mustRangeOf(t, syn, ">= 1.0~rc1"), mustRangeOf(t, syn, "<= 1.0~rc2")}) {
			t.Errorf("%s: ranges that share 1.0~rc1 do not overlap", syn)
		}
	}
	if v := mustVersionOf(t, Deb, " 0:1.0-1 "); v.String() != "1.0-1" || v.Partial() {
		t.Errorf("dpkg: 0:1.0-1 reads as %s, partial %v", v, v.Partial())
	}
	if v := mustVersionOf(t, RPM, "2:1.0"); v.String() != "2:1.0" || !v.Partial() {
		t.Errorf("rpm: 2:1.0 reads as %s, partial %v", v, v.Partial())
	}
}
