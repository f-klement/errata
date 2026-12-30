package devloop

import (
	"strings"
	"testing"

	"github.com/distribution/reference"
	"pgregory.net/rapid"
)

// refShapes draws texts near the grammar of an image reference: a
// registry or none, path parts of any case and separator, a tag, and a
// digest of a known algorithm or not, of hex of any case and length.
const refShapes = `((([a-zA-Z0-9.-]{1,8}(:[0-9]{1,4})?)|localhost|index\.docker\.io|docker\.io|\[::1\](:5000)?)/)?` +
	`[a-zA-Z0-9._-]{1,8}(/[a-zA-Z0-9._-]{1,6}){0,2}(:[a-zA-Z0-9._-]{0,6})?` +
	`(@(sha256|sha384|sha512|md5|SHA256):[a-fA-F0-9]{0,4}([a-f0-9]{32}){0,4})?`

// sameAsReference fails t when normalizedRef and distribution/reference's
// ParseNormalizedNamed, which Tilt calls, read s two ways: one refuses
// and the other does not, or both read it and name it differently.
func sameAsReference(t interface {
	Helper()
	Fatalf(string, ...any)
}, s string) {
	t.Helper()
	got, why := normalizedRef(s)
	named, err := reference.ParseNormalizedNamed(s)
	switch {
	case (why == "") != (err == nil):
		t.Fatalf("%q: the plugin's refusal is %q, distribution/reference's %v", s, why, err)
	case err == nil && got != named.String():
		t.Fatalf("%q: the plugin reads %q, distribution/reference %q", s, got, named.String())
	}
}

// The plugin's copy of the reference grammar refuses exactly the refs
// distribution/reference v0.6.0 refuses, Tilt's parser, and names an image
// as it does, so two refs collide where Tilt's do. Planted breaks:
// splitDockerDomain leaving a name of one part out of library/;
// refPathMax at 256.
func TestPropertyRefsAsDistributionReadsThem(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.OneOf(rapid.StringMatching(refShapes), rapid.String()).Draw(t, "ref")
		sameAsReference(t, s)
	})
	for _, s := range []string{"api", "a/b", "docker.io/api", "a/" + strings.Repeat("b", 253), "a/" + strings.Repeat("b", 254), strings.Repeat("a", 64), "a@sha256:" + strings.Repeat("A", 64)} {
		sameAsReference(t, s)
	}
}

// Whatever a ref holds, the plugin's grammar and distribution/reference
// agree on it.
func FuzzNormalizedRef(f *testing.F) {
	for _, seed := range []string{"api", "API", "gcr.io/p/a:1", "localhost:5000/a@sha256:" + strings.Repeat("0", 64), "[::1]/a", "a__b", "a___b", "Api:1", "api:Latest", "Foo/bar", "api@SHA256:" + strings.Repeat("0", 64)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) { sameAsReference(t, s) })
}
