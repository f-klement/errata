package turtle

import "testing"

// A relative reference resolves as RFC 3986's own examples, section 5.4,
// say against the base http://a/b/c/d;p?q: the normal ones and the
// abnormal ones a strict parser reads. Planted breaks, each failing rows:
// removeDots keeping a /../ segment, or a trailing /..; dropLast dropping
// two segments; merge keeping the base's last segment; resolve keeping the
// base's query for a reference with a path, or dropping it for an empty
// one; split taking a fragment's ? as a query.
func TestResolveReadsRFC3986sExamples(t *testing.T) {
	const base = "http://a/b/c/d;p?q"
	for ref, want := range map[string]string{
		"g:h": "g:h", "g": "http://a/b/c/g", "./g": "http://a/b/c/g", "g/": "http://a/b/c/g/",
		"/g": "http://a/g", "//g": "http://g", "?y": "http://a/b/c/d;p?y", "g?y": "http://a/b/c/g?y",
		"#s": "http://a/b/c/d;p?q#s", "g#s": "http://a/b/c/g#s", "g?y#s": "http://a/b/c/g?y#s",
		";x": "http://a/b/c/;x", "g;x": "http://a/b/c/g;x", "g;x?y#s": "http://a/b/c/g;x?y#s",
		"": "http://a/b/c/d;p?q", ".": "http://a/b/c/", "./": "http://a/b/c/", "..": "http://a/b/",
		"../": "http://a/b/", "../g": "http://a/b/g", "../..": "http://a/", "../../": "http://a/",
		"../../g": "http://a/g",
		// 5.4.2, the abnormal examples.
		"../../../g": "http://a/g", "../../../../g": "http://a/g", "/./g": "http://a/g",
		"/../g": "http://a/g", "g.": "http://a/b/c/g.", ".g": "http://a/b/c/.g", "g..": "http://a/b/c/g..",
		"..g": "http://a/b/c/..g", "./../g": "http://a/b/g", "./g/.": "http://a/b/c/g/",
		"g/./h": "http://a/b/c/g/h", "g/../h": "http://a/b/c/h", "g;x=1/./y": "http://a/b/c/g;x=1/y",
		"g;x=1/../y": "http://a/b/c/y", "g?y/./x": "http://a/b/c/g?y/./x", "g?y/../x": "http://a/b/c/g?y/../x",
		"g#s/./x": "http://a/b/c/g#s/./x", "g#s/../x": "http://a/b/c/g#s/../x", "g#s?x": "http://a/b/c/g#s?x",
	} {
		got := ref
		if !hasScheme(ref) {
			got = resolve(ref, base)
		}
		if got != want {
			t.Errorf("%q against %s: got %s, want %s", ref, base, got, want)
		}
	}
}

// A base with an authority and no path takes a / before a relative path,
// and one with no authority keeps none, and a query alone replaces the
// base's, or adds one where the base has none. Planted breaks: merge
// without its case for an empty path; resolve keeping the base's lack of
// a query for a reference that is only one.
func TestMergeUnderAnEmptyPath(t *testing.T) {
	for _, c := range [][3]string{
		{"g", "http://a", "http://a/g"},
		{"g", "http://a?q", "http://a/g"},
		{"g", "urn:x", "urn:g"},
		{"g", "tag:a/b", "tag:a/g"},
		{"", "http://a#f", "http://a"},
		{"#x", "file:///p/q", "file:///p/q#x"},
		{"?q", "http://a/b", "http://a/b?q"},
		{"?", "http://a/b#f", "http://a/b?"},
	} {
		if got := resolve(c[0], c[1]); got != c[2] {
			t.Errorf("%q against %s: got %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

// A scheme is a letter, then letters, digits, +, - and dots, and a colon.
// Planted breaks: hasScheme passing a digit first, or an empty scheme.
func TestHasScheme(t *testing.T) {
	for s, want := range map[string]bool{
		"http://a": true, "a:": true, "a+b-c.d1:x": true, "urn:isbn:1": true,
		"1a:b": false, ":a": false, "a": false, "a/b:c": false, "#a:b": false, "": false, "a_b:c": false,
	} {
		if got := hasScheme(s); got != want {
			t.Errorf("hasScheme(%q) = %v, want %v", s, got, want)
		}
	}
}
