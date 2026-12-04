package core

import (
	"strings"
	"testing"
)

// CheckVersion lets a version through and refuses an empty one and one
// with a character a terminal acts on, naming the line. Each refusal is a
// planted break of the check.
func TestCheckVersion(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"1.2.3", ""},
		{"lts/*", ""},
		{"", "line 4: the version is empty"},
		{"1.0\a", "line 4: the version \"1.0\\a\" holds a control character"},
		{"1.0\u202e", "line 4: the version"},
		{"1.0\u2028", "line 4: the version"},
		{"1.0\xff", "line 4: the version"},
		{"1.0\u200e", "line 4: the version"},
		{"1.0\ufffd", "line 4: the version"},
		{"1.0\u00e9", ""},
	} {
		err := CheckVersion(4, c.text)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%q: %v", c.text, err)
		case c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)):
			t.Errorf("%q: %v, want %q", c.text, err, c.want)
		}
	}
}

// ChartRelease takes a version that names one release, as Masterminds
// reads a constraint of it, and nothing that names a range, a build, or a
// pre-release SemVer refuses, or a number past 19 digits, which Helm
// refuses past the uint64 maximum. Planted breaks: the pre-release's
// leading zero let through; the anchors dropped; a number of any length
// taken.
func TestChartRelease(t *testing.T) {
	for v, want := range map[string]bool{
		"1.2.3": true, "v1.2.3": true, "0.0.0": true, "17.3.14": true, "1.2.3-rc.1": true, "1.2.3-0": true,
		"1.2.3-x-y.0a": true, "1.2": false, "1": false, "~1.2.0": false, "^1.2.3": false, ">=1.0": false,
		"1.2.3+b": false, "1.2.3-01": false, "1.2.3-rc..1": false, "01.2.3": false, "1.2.x": false,
		"1.2.3 || 2.0.0": false, " 1.2.3": false, "1.2.3-": false, "1.2.3-.": false, "=1.2.3": false,
		"V1.2.3": false, "": false, "4.10.1": true, "1.2.3+b1": false, ">=4.0": false, "1.x": false, "*": false,
		"9999999999999999999.0.0": true, "99999999999999999999.0.0": false, "1.9999999999999999999.0": true,
		"1.2.99999999999999999999": false, "1.2.3-99999999999999999999": true,
	} {
		if got := ChartRelease(v); got != want {
			t.Errorf("ChartRelease(%q) = %v, want %v", v, got, want)
		}
	}
}

// ChartVersion takes one release with a build or without, the build as
// Masterminds takes it. Planted breaks: the build not looked at; a build
// taken that is not there.
func TestChartVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"1.2.3": true, "v1.2.3": true, "1.2.3+b": true, "1.2.3+b.01": true, "1.2.3+b-c.d": true, "1.2.3-rc.1+b": true,
		"1.2.3+": false, "1.2.3+b+c": false, "1.2.3+b..c": false, "1.2.3+b_c": false, "1.2+b": false, "abc": false,
	} {
		if got := ChartVersion(v); got != want {
			t.Errorf("ChartVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

// A Chart.yaml holds the dependencies Helm takes only when its apiVersion
// is v2: one of v1, of none, or one that is no text may have Helm take
// them from requirements.yaml. Planted breaks: the apiVersion not looked
// at; v1 taken as v2; a node that is no scalar taken by its text.
func TestChartDependenciesInFile(t *testing.T) {
	chart := func(api *Node) *Node {
		m := NewMapping(1)
		m.Set("name", &Node{Shape: Scalar, Text: "api", Line: 1})
		if api != nil {
			m.Set("apiVersion", api)
		}
		return m
	}
	for _, c := range []struct {
		name string
		doc  *Node
		want bool
	}{
		{"v2", chart(&Node{Shape: Scalar, Text: "v2", Line: 2}), true},
		{"v1", chart(&Node{Shape: Scalar, Text: "v1", Line: 2}), false},
		{"none", chart(nil), false},
		{"a list", chart(&Node{Shape: Sequence, Line: 2, Items: []*Node{{Shape: Scalar, Text: "v2", Line: 2}}}), false},
		{"V2", chart(&Node{Shape: Scalar, Text: "V2", Line: 2}), false},
		{"a mapping with text", chart(&Node{Shape: Mapping, Text: "v2", Line: 2}), false},
		{"no chart", nil, false},
	} {
		if got := ChartDependenciesInFile(c.doc); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
