package pep508

import "testing"

// Parse reads the name, the URL or the specifier, and the offset each part
// starts at, of every shape the readers meet. Planted breaks: afterExtras
// leaving the extras in, specifier keeping the parentheses, and
// URLAt counted from before the blanks after the @.
func TestParseReadsEachPart(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Requirement
	}{
		{"requests>=2.31,<3", Requirement{Name: "requests", Spec: ">=2.31,<3", SpecAt: 8}},
		{"  requests [socks, security] ( >= 2.31 ) ; python_version < '3.9'", Requirement{Name: "requests", Spec: ">= 2.31", SpecAt: 31}},
		{"pkg @ https://x/p.whl ; os_name == 'nt'", Requirement{Name: "pkg", HasURL: true, URL: "https://x/p.whl", URLAt: 6}},
		{"pkg[a]@  file:///w", Requirement{Name: "pkg", HasURL: true, URL: "file:///w", URLAt: 9}},
		{"zope.interface", Requirement{Name: "zope.interface", SpecAt: 14}},
		{"pkg", Requirement{Name: "pkg", SpecAt: 3}},
		{"~=1.0", Requirement{}},
		{"", Requirement{}},
	} {
		if got := Parse(c.in); got != c.want {
			t.Errorf("Parse(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

// Normalize folds case and each run of -, _ and . to one -, as PEP 503
// does. Planted break: the pattern without its +.
func TestNormalizeFoldsAsPEP503(t *testing.T) {
	for in, want := range map[string]string{"Foo_Bar": "foo-bar", "a.-_b": "a-b", "NumPy": "numpy", "x--y": "x-y"} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

// CommentAt finds a # at the start or after a blank, and OptionAt a - after
// a blank, as pip's req_file splits a line. Planted breaks: CommentAt taking
// a # inside a word, OptionAt taking a - at the start.
func TestCommentAndOptionCutAsPip(t *testing.T) {
	for line, want := range map[string]int{"#c": 0, "a\t#c": 2, "a #c": 2, "a#b": -1, "": -1} {
		if got := CommentAt(line); got != want {
			t.Errorf("CommentAt(%q) = %d, want %d", line, got, want)
		}
	}
	for line, want := range map[string]int{"-r x": -1, "a --hash=x": 2, "a\t-e": 2, "a-b": -1, "": -1} {
		if got := OptionAt(line); got != want {
			t.Errorf("OptionAt(%q) = %d, want %d", line, got, want)
		}
	}
}

// Name takes letters and digits to the byte, with -, _ and . between them,
// and gives back the separators it ends on. Planted breaks: isAlnum's
// bounds moved one byte in, and Name keeping a trailing separator.
func TestNameTakesItsBytesToTheEdge(t *testing.T) {
	for c := range 256 {
		b := byte(c)
		want := '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if isAlnum(b) != want {
			t.Errorf("isAlnum(%q) = %v, want %v", b, !want, want)
		}
	}
	for in, want := range map[string][2]string{
		"a-.":      {"a", "-."},
		"0_9 ":     {"0_9", " "},
		" \tz.Z>1": {"z.Z", ">1"},
		"A_":       {"A", "_"},
		"/a":       {"", "/a"},
		"-.":       {"", "-."},
		"-e":       {"-e", ""},
		"a@b":      {"a", "@b"},
		"a`b":      {"a", "`b"},
		"a[b":      {"a", "[b"},
		"a{b":      {"a", "{b"},
		"a:b":      {"a", ":b"},
	} {
		if name, rest := Name(in); name != want[0] || rest != want[1] {
			t.Errorf("Name(%q) = %q, %q, want %q, %q", in, name, rest, want[0], want[1])
		}
	}
}
