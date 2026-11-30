package imageref

import (
	"regexp"
	"strings"
	"testing"
)

// The cases below are not typed from memory. upstream holds the rows of
// TestParseRepositoryInfo in normalize_test.go of
// github.com/distribution/reference v0.6.0, the module this package
// parses with, which docker and containerd both read references with:
// each familiar, full and ambiguous spelling of a name, with the registry
// and the path it normalises to. valid and invalid are its
// TestValidateReferenceName lists, but that the private addresses there
// are written in 203.0.113.0/24, the documentation range, since the
// public tree carries no private address.
var upstream = []struct{ remote, familiar, full, ambiguous, domain string }{
	{"fooo", "localhost/fooo", "localhost/fooo", "localhost/fooo", "localhost"},
	{"fooo/bar", "localhost/fooo/bar", "localhost/fooo/bar", "localhost/fooo/bar", "localhost"},
	{"fooo", "LOCALDOMAIN/fooo", "LOCALDOMAIN/fooo", "LOCALDOMAIN/fooo", "LOCALDOMAIN"},
	{"fooo/bar", "LOCALDOMAIN/fooo/bar", "LOCALDOMAIN/fooo/bar", "LOCALDOMAIN/fooo/bar", "LOCALDOMAIN"},
	{"fooo/bar", "fooo/bar", "docker.io/fooo/bar", "index.docker.io/fooo/bar", "docker.io"},
	{"library/ubuntu", "ubuntu", "docker.io/library/ubuntu", "library/ubuntu", "docker.io"},
	{"nonlibrary/ubuntu", "nonlibrary/ubuntu", "docker.io/nonlibrary/ubuntu", "", "docker.io"},
	{"other/library", "other/library", "docker.io/other/library", "", "docker.io"},
	{"private/moonbase", "127.0.0.1:8000/private/moonbase", "127.0.0.1:8000/private/moonbase", "", "127.0.0.1:8000"},
	{"privatebase", "127.0.0.1:8000/privatebase", "127.0.0.1:8000/privatebase", "", "127.0.0.1:8000"},
	{"private/moonbase", "example.com/private/moonbase", "example.com/private/moonbase", "", "example.com"},
	{"privatebase", "example.com/privatebase", "example.com/privatebase", "", "example.com"},
	{"private/moonbase", "example.com:8000/private/moonbase", "example.com:8000/private/moonbase", "", "example.com:8000"},
	{"privatebasee", "example.com:8000/privatebasee", "example.com:8000/privatebasee", "", "example.com:8000"},
	{"library/ubuntu-12.04-base", "ubuntu-12.04-base", "docker.io/library/ubuntu-12.04-base", "index.docker.io/library/ubuntu-12.04-base", "docker.io"},
	{"library/foo", "foo", "docker.io/library/foo", "docker.io/foo", "docker.io"},
	{"library/foo/bar", "library/foo/bar", "docker.io/library/foo/bar", "", "docker.io"},
	{"store/foo/bar", "store/foo/bar", "docker.io/store/foo/bar", "", "docker.io"},
	{"bar", "Foo/bar", "Foo/bar", "", "Foo"},
	{"bar", "FOO/bar", "FOO/bar", "", "FOO"},
}

var valid = []string{
	"docker/docker", "library/debian", "debian", "localhost/library/debian", "localhost/debian",
	"LOCALDOMAIN/library/debian", "LOCALDOMAIN/debian", "docker.io/docker/docker", "docker.io/library/debian",
	"docker.io/debian", "index.docker.io/docker/docker", "index.docker.io/library/debian", "index.docker.io/debian",
	"127.0.0.1:5000/docker/docker", "127.0.0.1:5000/library/debian", "127.0.0.1:5000/debian", "203.0.113.1",
	"203.0.113.1:80", "203.0.113.1:8/debian", "203.0.113.2:25000/debian",
	"thisisthesongthatneverendsitgoesonandonandonthisisthesongthatnev",
	"[fc00::1]:5000/docker", "[fc00::1]:5000/docker/docker", "[fc00:1:2:3:4:5:6:7]:5000/library/debian",
	"docker.io/1a3f5e7d9c1b3a5f7e9d1c3b5a7f9e1d3c5b7a9f1e3d5d7c9b1a3f5e7d9c1b3a", "Docker/docker", "DOCKER/docker",
}

var invalid = []string{
	"https://github.com/docker/docker", "docker/Docker", "-docker", "-docker/docker", "-docker.io/docker/docker",
	"docker///docker", "docker.io/docker/Docker", "docker.io/docker///docker", "[fc00::1]", "[fc00::1]:5000",
	"fc00::1:5000/debian", "[fe80::1%eth0]:5000/debian", "[2001:db8:3:4::192.0.2.33]:5000/debian",
	"1a3f5e7d9c1b3a5f7e9d1c3b5a7f9e1d3c5b7a9f1e3d5d7c9b1a3f5e7d9c1b3a",
}

// Every spelling of a name upstream lists parses to its registry and path,
// with the implicit tag latest. Planted breaks: the registry taken from
// the text before the first slash; the tag left empty.
func TestParseNormalisesAsUpstream(t *testing.T) {
	for _, c := range upstream {
		for _, s := range []string{c.familiar, c.full, c.ambiguous} {
			if s == "" {
				continue
			}
			r, err := Parse(s)
			if err != nil {
				t.Errorf("Parse(%q): %v", s, err)
				continue
			}
			want := Ref{Registry: c.domain, Repository: c.remote, Tag: DefaultTag}
			if r != want {
				t.Errorf("Parse(%q) = %+v, want %+v", s, r, want)
			}
		}
	}
}

// Upstream's valid names parse and its invalid ones are refused.
func TestParseValidAndInvalid(t *testing.T) {
	for _, s := range valid {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%q): %v", s, err)
		}
	}
	for _, s := range invalid {
		if r, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %+v, want a refusal", s, r)
		}
	}
}

const sha = "sha256:86e0e091d0da6bde2456dbb48306f3956bbeb2eae1b5b9a43045843f69fe4aaa"

// A tag, a digest, and both together are each kept; a digest alone leaves
// the tag empty, since docker pulls by the digest. String writes the parts
// back whole.
func TestParseTagAndDigest(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Ref
		str  string
	}{
		{"nginx:1.27", Ref{"docker.io", "library/nginx", "1.27", ""}, "docker.io/library/nginx:1.27"},
		{"nginx@" + sha, Ref{"docker.io", "library/nginx", "", sha}, "docker.io/library/nginx@" + sha},
		{"busybox:latest@" + sha, Ref{"docker.io", "library/busybox", "latest", sha}, "docker.io/library/busybox:latest@" + sha},
		{"ghcr.io/org/app:v2", Ref{"ghcr.io", "org/app", "v2", ""}, "ghcr.io/org/app:v2"},
		{"localhost:5000/app", Ref{"localhost:5000", "app", "latest", ""}, "localhost:5000/app:latest"},
	} {
		r, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if r != c.want || r.String() != c.str {
			t.Errorf("Parse(%q) = %+v (%s), want %+v (%s)", c.in, r, r, c.want, c.str)
		}
	}
}

// A reference holding a variable, a template or white space is no
// reference, so its parts are never returned as literal; nor is one past
// MaxLength, refused by its length; nor is one that names no registry,
// which FuzzParse found as 0_0.o/l. Planted break: the length check
// dropped, which the 1025-byte name, valid but for its length, catches
// only through the bound's own message; the bound taken as >=, which
// refused a reference of exactly MaxLength bytes by its length.
func TestParseRefusesWhatIsNoReference(t *testing.T) {
	for _, s := range []string{
		"", "${REGISTRY}/app:1", "$IMAGE", "{{ .Values.image }}", "app:{{ .Chart.AppVersion }}",
		"nginx:1.27 ", " nginx", "nginx:", "nginx@sha256:short", "nginx:-tag", "NGINX", "0_0.o/l",
	} {
		if r, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %+v, want a refusal", s, r)
		}
	}
	long := "example.com/" + strings.Repeat("a", MaxLength)
	_, err := Parse(long)
	if err == nil || !strings.Contains(err.Error(), "over the limit of 1024") {
		t.Errorf("Parse of %d bytes: %v, want the length refused", len(long), err)
	}
	if _, err := Parse(long[:MaxLength]); err == nil || strings.Contains(err.Error(), "over the limit") {
		t.Errorf("Parse of %d bytes: %v, want the grammar's refusal, not the length's", MaxLength, err)
	}
}

// specName and specTag are the repository name and tag patterns of the OCI
// distribution specification (spec.md, Pulling manifests), a second source
// beside the parser's own grammar: every part Parse returns is one the
// specification allows a registry to serve.
var (
	specName = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`)
	specTag  = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

// holdsSpec reports why r breaks the specification's patterns, "" when it
// does not.
func holdsSpec(r Ref) string {
	switch {
	case !specName.MatchString(r.Repository):
		return "repository " + r.Repository
	case r.Tag != "" && !specTag.MatchString(r.Tag):
		return "tag " + r.Tag
	case r.Tag == "" && r.Digest == "":
		return "neither tag nor digest"
	}
	return ""
}

func TestPartsHoldTheSpecification(t *testing.T) {
	for _, s := range append(append([]string{}, valid...), "nginx:1.27", "busybox:latest@"+sha, "a.b/c__d/e--f:T_1.x-y") {
		r, err := Parse(s)
		if err != nil {
			t.Fatalf("Parse(%q): %v", s, err)
		}
		if why := holdsSpec(r); why != "" {
			t.Errorf("Parse(%q) = %+v: %s breaks the specification", s, r, why)
		}
	}
}

// Disagree finds the first pair that names two images: the name or the
// tag against the first reference, the digest against the first that
// writes one. A digest only one writes decides nothing. Planted breaks:
// the tag left out of the comparison; digests compared with the first
// reference rather than the first that writes one; a digest one side
// lacks counted as a difference; the first to write one taken from the
// second reference on, which the first itself writes in two cases; the
// registry compared in its case; the repository left out of sameName.
func TestDisagree(t *testing.T) {
	parse := func(ss ...string) []Ref {
		var out []Ref
		for _, s := range ss {
			r, err := Parse(s)
			if err != nil {
				t.Fatalf("Parse(%q): %v", s, err)
			}
			out = append(out, r)
		}
		return out
	}
	other := "sha256:" + strings.Repeat("1", 64)
	for _, c := range []struct {
		refs          []string
		first, second int
		ok            bool
	}{
		{[]string{"nginx", "docker.io/library/nginx:latest", "index.docker.io/library/nginx"}, 0, 0, false},
		{[]string{"nginx:1.27", "nginx:1.27@" + sha, "docker.io/nginx:1.27"}, 0, 0, false},
		{[]string{"nginx:1.27", "nginx:1.27@" + sha, "nginx:1.27@" + sha}, 0, 0, false},
		{[]string{"nginx:1.27@" + sha, "nginx:1.27", "nginx:1.27@" + sha}, 0, 0, false},
		{[]string{"nginx:1.27@" + sha, "nginx:1.27@" + other}, 0, 1, true},
		{[]string{"nginx:1.27", "nginx:1.26"}, 0, 1, true},
		{[]string{"nginx:1.27", "ghcr.io/nginx:1.27"}, 0, 1, true},
		{[]string{"ghcr.io/org/app:1", "GHCR.IO/org/app:1", "Ghcr.io/org/app:1"}, 0, 0, false},
		{[]string{"ghcr.io/org/app:1", "ghcr.io/org/apps:1"}, 0, 1, true},
		{[]string{"nginx:1.27", "nginx:1.27@" + sha, "nginx:1.27@" + other}, 1, 2, true},
		{[]string{"nginx@" + sha, "nginx:1.27@" + sha}, 0, 1, true},
		{[]string{"nginx:1.27"}, 0, 0, false},
	} {
		first, second, ok := Disagree(parse(c.refs...))
		if first != c.first || second != c.second || ok != c.ok {
			t.Errorf("Disagree(%q) = %d, %d, %t, want %d, %d, %t", c.refs, first, second, ok, c.first, c.second, c.ok)
		}
	}
}
