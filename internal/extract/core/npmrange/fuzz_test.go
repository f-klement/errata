package npmrange

import (
	"strings"
	"testing"
)

// Whatever the text, SplitAt's two parts and the @ between them are the
// descriptor, split at the first @ after its first byte, and an alias is
// npm: and a descriptor that splits.
func FuzzSplitAt(f *testing.F) {
	for _, s := range []string{"zod@^3", "@a/b@1", "@", "", "npm:x@1", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, d string) {
		name, rest := SplitAt(d)
		if name == "" {
			// Only a descriptor with no @ after its first byte splits to
			// nothing.
			if rest != "" || len(d) > 1 && strings.Contains(d[1:], "@") {
				t.Fatalf("SplitAt(%q) = %q, %q", d, name, rest)
			}
		} else if name+"@"+rest != d || strings.Contains(name[1:], "@") {
			t.Fatalf("SplitAt(%q) = %q, %q", d, name, rest)
		}
		if n, r, ok := Alias("npm:" + d); ok != (name != "") || n != name || r != rest {
			t.Fatalf("Alias(npm:%q) = %q, %q, %v", d, n, r, ok)
		}
		_ = NotLiteral(d)
	})
}
