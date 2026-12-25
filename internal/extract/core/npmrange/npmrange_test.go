package npmrange

import "testing"

// npm's test for a range it reads from elsewhere holds at each edge of the
// letters it tests: x and v start a range only as x, x.1, x 1 and v1.
func TestNotLiteralAtTheEdgesOfItsLetters(t *testing.T) {
	for v, want := range map[string]bool{
		"a": true, "zed": true, "{1": false, "@1": false, "x": false, "x.1": false, "x 1": false, "xa": true,
		"v": true, "v0": false, "v9": false, "va": true, "v.": true, "1.0": false, "^1": false,
		"": true, "workspace:*": true, "user/repo": true, "X": false, "V1": false, "`": false, "{": false,
	} {
		if got := NotLiteral(v); got != want {
			t.Errorf("NotLiteral(%q) = %v, want %v", v, got, want)
		}
	}
}

// A descriptor splits at the @ after its name, a scoped name's own @ kept;
// an alias is npm: and such a descriptor. Planted break: SplitAt searching
// from byte 0, which split @scope/name at its scope.
func TestSplitAtAndAlias(t *testing.T) {
	for d, want := range map[string][2]string{
		"zod@^3":          {"zod", "^3"},
		"@std/assert@1.0": {"@std/assert", "1.0"},
		"@scope/x@npm:^1": {"@scope/x", "npm:^1"},
		"zod":             {"", ""},
		"@scope/x":        {"", ""},
		"":                {"", ""},
		"@":               {"", ""},
		"a@":              {"a", ""},
		"@@1":             {"@", "1"},
	} {
		if n, r := SplitAt(d); n != want[0] || r != want[1] {
			t.Errorf("SplitAt(%q) = %q, %q, want %q, %q", d, n, r, want[0], want[1])
		}
	}
	for v, want := range map[string][2]string{"npm:zod@^3": {"zod", "^3"}, "npm:@a/b@1": {"@a/b", "1"}} {
		if n, r, ok := Alias(v); !ok || n != want[0] || r != want[1] {
			t.Errorf("Alias(%q) = %q, %q, %v", v, n, r, ok)
		}
	}
	for _, v := range []string{"zod@^3", "npm:", "npm:zod", "npm:@a/b", "^3"} {
		if _, _, ok := Alias(v); ok {
			t.Errorf("Alias(%q) is an alias", v)
		}
	}
	if len(Sections) != 4 || Sections[0] != "dependencies" || Sections[3] != "optionalDependencies" {
		t.Errorf("Sections = %q", Sections)
	}
}
