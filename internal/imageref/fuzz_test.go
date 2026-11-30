package imageref

import "testing"

// FuzzParse holds every reference Parse accepts to the specification's
// patterns, and its String to a reference that parses back to the same
// parts, so a normalisation never changes what a reference names.
func FuzzParse(f *testing.F) {
	for _, s := range append(append([]string{}, valid...), invalid...) {
		f.Add(s)
	}
	f.Add("busybox:latest@" + sha)
	f.Add("${REGISTRY}/app:{{ .tag }}")
	f.Fuzz(func(t *testing.T, s string) {
		r, err := Parse(s)
		if err != nil {
			return
		}
		if why := holdsSpec(r); why != "" {
			t.Fatalf("Parse(%q) = %+v: %s breaks the specification", s, r, why)
		}
		back, err := Parse(r.String())
		if err != nil || back != r {
			t.Fatalf("Parse(%q) = %+v, whose String %q parses to %+v, %v", s, r, r.String(), back, err)
		}
	})
}
