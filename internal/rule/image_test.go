package rule

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/check"
)

const imageDigest = "sha256:86e0e091d0da6bde2456dbb48306f3956bbeb2eae1b5b9a43045843f69fe4aaa"

// image_ref(s) returns the parts of a reference, normalised as docker
// reads it. Planted breaks: a part left out of the map; the name not the
// registry and the repository joined.
func TestImageRefInCEL(t *testing.T) {
	for _, expr := range []string{
		"image_ref(v[0]) == {'registry': 'docker.io', 'repository': 'library/nginx', 'name': 'docker.io/library/nginx', 'tag': 'latest', 'digest': ''}",
		"image_ref(v[1]).registry == 'ghcr.io' && image_ref(v[1]).repository == 'org/app' && image_ref(v[1]).tag == '2.1'",
		"image_ref(v[1]).digest == '" + imageDigest + "'",
		"image_ref('nginx@" + imageDigest + "').tag == ''",
		"image_ref(v[0]).name == image_ref('index.docker.io/library/nginx:latest').name",
	} {
		got, err := eval(t, "size(v) == 2 && ("+expr+")", "nginx", "ghcr.io/org/app:2.1@"+imageDigest)
		if err != nil || !got {
			t.Errorf("%s = %v, %v; want true", expr, got, err)
		}
	}
}

// A value that is no reference makes the rule unknown, naming the value
// and the reason, as one past the helpers' length limit does.
func TestImageRefErrors(t *testing.T) {
	long := strings.Repeat("a", MaxArgument+1)
	for _, c := range []struct{ expr, want string }{
		{"image_ref(v[0]).tag == '1'", `image_ref: "${REGISTRY}/app:1" is no image reference: invalid reference format`},
		{"image_ref(v[1]).tag == '1'", "image_ref: the argument is 1025 bytes"},
		{"image_ref('Nginx').tag == '1'", "must be lowercase"},
	} {
		_, err := eval(t, "size(v) == 2 && ("+c.expr+")", "${REGISTRY}/app:1", long)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one naming %q", c.expr, err, c.want)
		}
	}
}

// image_ref() counts 1 and the bytes it reads toward the cost limit.
// Planted break: imageCosts left out of the cost options.
func TestImageRefCountsTowardTheCostLimit(t *testing.T) {
	a, err := compile("v.all(r, image_ref(r).tag != '')", []string{"v"}, limits{cost: 2000, timeout: time.Second, grace: stopGrace})
	if err != nil {
		t.Fatal(err)
	}
	long := make([]string, 5)
	for i := range long {
		long[i] = "example.com/" + strings.Repeat("a", 240) + ":" + strings.Repeat("t", 120) + "@" + imageDigest
	}
	if _, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": long}, nil, nil)); err == nil || err.Error() != "the evaluation exceeded the cost limit of 2000" {
		t.Errorf("five references of %d bytes under a limit of 2000: %v", len(long[0]), err)
	}
	if ok, err := a.Eval(context.Background(), asExtracted(map[string][]string{"v": {"nginx", "redis:7"}}, nil, nil)); err != nil || !ok {
		t.Errorf("two short references: %v, %v", ok, err)
	}
}

func imageRule(extractors ...check.NamedExtractor) check.Check {
	c := agreeRule(extractors...)
	c.Rule().Compare = check.CompareImage
	return c
}

// compare: image reads each value as a reference: one name and one tag,
// the implicit docker.io, library/ and latest included, and one digest
// where both write one. A false rule names the pair and how it differs,
// then each value with what it was read as; a value that is no reference
// makes the rule unknown and is never compared as text. Planted breaks:
// compare: image falling through to text; the blamed value the first of
// the pair; the unread value compared as text; a true rule blaming one.
func TestAgreeImage(t *testing.T) {
	other := "sha256:" + strings.Repeat("1", 64)
	for _, c := range []struct {
		name    string
		a, b    []string
		verdict check.Verdict
		message string
		blamed  check.Blame
	}{
		{"normalised", []string{"nginx", "nginx:latest"}, []string{"docker.io/library/nginx:latest@" + imageDigest}, check.VerdictTrue, "", check.Blame{}},
		{"tags differ", []string{"nginx:1.27"}, []string{"nginx:1.26"}, check.VerdictFalse, `agree: the image references "nginx:1.27" and "nginx:1.26" name two tags
  "nginx:1.27" (docker.io/library/nginx:1.27) at a.txt:1 (a)
  "nginx:1.26" (docker.io/library/nginx:1.26) at b.txt:1 (b)`, check.Blame{Extractor: 1}},
		{"names differ", []string{"nginx:1.27"}, []string{"ghcr.io/nginx:1.27"}, check.VerdictFalse, `agree: the image references "nginx:1.27" and "ghcr.io/nginx:1.27" name two repositories
  "nginx:1.27" (docker.io/library/nginx:1.27) at a.txt:1 (a)
  "ghcr.io/nginx:1.27" (ghcr.io/nginx:1.27) at b.txt:1 (b)`, check.Blame{Extractor: 1}},
		{"digests differ", []string{"redis:7", "redis:7@" + imageDigest}, []string{"redis:7@" + other}, check.VerdictFalse, `agree: the image references "redis:7@` + imageDigest + `" and "redis:7@` + other + `" name two digests
  "redis:7" (docker.io/library/redis:7) at a.txt:1 (a)
  "redis:7@` + imageDigest + `" (docker.io/library/redis:7@` + imageDigest + `) at a.txt:2 (a)
  "redis:7@` + other + `" (docker.io/library/redis:7@` + other + `) at b.txt:1 (b)`, check.Blame{Extractor: 1}},
		{"no reference", []string{"${BASE}"}, []string{"nginx"}, check.VerdictUnknown, `agree: compare image reads every value as an image reference, and cannot read 1 value
  "${BASE}" at a.txt:1 (a): invalid reference format: repository name (library/${BASE}) must be lowercase`, check.Blame{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var a, b []check.Value
			for i, s := range c.a {
				a = append(a, at(s, "a.txt", i+1))
			}
			for i, s := range c.b {
				b = append(b, at(s, "b.txt", i+1))
			}
			res := Run(context.Background(), "/repo", imageRule(named("a", fake{values: a}), named("b", fake{values: b})))
			if res.Verdict != c.verdict || res.Message != c.message {
				t.Errorf("verdict %s, message:\n%s\nwant %s:\n%s", res.Verdict, res.Message, c.verdict, c.message)
			}
			if c.verdict == check.VerdictFalse && (res.Blamed == nil || *res.Blamed != c.blamed) {
				t.Errorf("blamed %v, want %v", res.Blamed, c.blamed)
			}
			if c.verdict != check.VerdictFalse && res.Blamed != nil {
				t.Errorf("a %s rule blames %v", c.verdict, *res.Blamed)
			}
		})
	}
}
