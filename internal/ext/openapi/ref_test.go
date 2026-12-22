package openapi

import (
	"net/url"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// rfc6901 is the document of RFC 6901's section 5, whose examples the
// RFC answers for both a JSON Pointer as a string and as a URI's
// fragment (section 6).
const rfc6901 = `{
  "foo": ["bar", "baz"],
  "": 0,
  "a/b": 1,
  "c%d": 2,
  "e^f": 3,
  "g|h": 4,
  "i\\j": 5,
  "k\"l": 6,
  " ": 7,
  "m~n": 8
}
`

// Each fragment of RFC 6901's section 6 names the value the RFC gives
// it, at its line of the document: the RFC is the oracle. Planted breaks:
// unescapePointer reading ~0 as /; follow reading the fragment
// without its percent escapes.
func TestTheRFCsPointersNameTheRFCsValues(t *testing.T) {
	for fragment, want := range map[string]string{
		"#/foo/0": "rfc.json:2=bar", "#/foo/1": "rfc.json:2=baz", "#/": "rfc.json:3=0", "#/a~1b": "rfc.json:4=1",
		"#/c%25d": "rfc.json:5=2", "#/e%5Ef": "rfc.json:6=3", "#/g%7Ch": "rfc.json:7=4", "#/i%5Cj": "rfc.json:8=5",
		"#/k%22l": "rfc.json:9=6", "#/%20": "rfc.json:10=7", "#/m~0n": "rfc.json:11=8",
	} {
		d := "openapi: 3.1.0\ncomponents:\n  schemas:\n    S:\n      $ref: 'rfc.json" + fragment + "'\n"
		got := shown(ext.Extract(t, `{"path": "components.schemas.S"}`, accepttest.File("o.yaml", d), accepttest.File("rfc.json", rfc6901)))
		if len(got) != 1 || got[0] != want+" key S" {
			t.Errorf("%s: got %q, want %q", fragment, got, want+" key S")
		}
	}
}

// remote takes what Go's net/url, which follows RFC 3986, parses as a
// URI with a scheme or as a network path, over every reference both read:
// net/url is the oracle, beside rows that pin a network path and a
// scheme with + . and -, which the draws reach rarely, and a scheme that
// starts with no letter, which net/url refuses, so no draw checks it.
// Planted breaks: remote refusing a + in a scheme; remote passing a
// network path; remote taking a digit as a scheme's first character.
func TestRemoteIsWhatRFC3986CallsAbsoluteOrANetworkPath(t *testing.T) {
	for ref, want := range map[string]bool{
		"//h/x": true, "a+b:c": true, "urn:x": true, "x.y-z:w": true, "a/b:c": false,
		"#/a:b": false, "pets.yaml": false, "./a:b": false, "": false,
		"1a:b": false, "+a:b": false, ".a:b": false, ":b": false,
	} {
		if got := remote(ref); got != want {
			t.Errorf("remote(%q) = %v, want %v", ref, got, want)
		}
	}
	rapid.Check(t, func(t *rapid.T) {
		ref := rapid.StringMatching(`([a-zA-Z0-9+.-]{1,4}:)?[a-zA-Z0-9:/.+#?-]{0,6}`).Draw(t, "ref")
		u, err := url.Parse(ref)
		if err != nil {
			t.Skip("net/url refuses it")
		}
		want := u.Scheme != "" || strings.HasPrefix(ref, "//")
		if remote(ref) != want {
			t.Fatalf("remote(%q) = %v, net/url reads scheme %q host %q", ref, !want, u.Scheme, u.Host)
		}
	})
}

// unescape reads a %XX as net/url's PathUnescape does, and refuses what it
// refuses: net/url is the oracle. Planted break: unescape passing a % at
// the end of the text.
func TestUnescapeIsPathUnescape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.StringMatching(`[a%0-9fFgG/+ ]{0,8}`).Draw(t, "s")
		want, err := url.PathUnescape(s)
		got, ok := unescape(s)
		if ok != (err == nil) || ok && got != want {
			t.Fatalf("unescape(%q) = %q %v, PathUnescape %q %v", s, got, ok, want, err)
		}
	})
}

// A relative path a $ref names leads where RFC 3986's resolution against
// the referring file's URI leads, under a root deep enough that no .. is
// cut short at the top: net/url's ResolveReference is the oracle. A path
// that leaves the root is refused, and so is one that resolves to a
// directory, which namesDirectory tells from its last segment. Planted
// breaks: joinRef joining to the file's path rather than its directory;
// namesDirectory passing a last segment that is a dot.
func TestARelativeRefResolvesAsRFC3986Does(t *testing.T) {
	const root = "/1/2/3/4/5/6/7/8/repo/"
	seg := rapid.SampledFrom([]string{"a", "b", "..", ".", "c.yaml"})
	rapid.Check(t, func(t *rapid.T) {
		from := strings.Join(rapid.SliceOfN(rapid.SampledFrom([]string{"a", "b"}), 0, 3).Draw(t, "dirs"), "/")
		if from != "" {
			from += "/"
		}
		from += "doc.yaml"
		name := strings.Join(rapid.SliceOfN(seg, 1, 5).Draw(t, "segments"), "/")
		base, _ := url.Parse("file://" + root + from)
		ref, err := url.Parse(name)
		if err != nil {
			t.Fatalf("net/url refuses %q: %v", name, err)
		}
		resolved := base.ResolveReference(ref).Path
		if dir := strings.HasSuffix(resolved, "/"); namesDirectory(name) != dir {
			t.Fatalf("namesDirectory(%q) = %v, and RFC 3986 resolves it to %q", name, !dir, resolved)
		}
		if namesDirectory(name) {
			return
		}
		got, err := joinRef(from, name)
		inside := err == nil
		wantInside := strings.HasPrefix(resolved, root) && resolved != root
		if inside != wantInside {
			t.Fatalf("joinRef(%q, %q) = %q inside %v, RFC 3986 gives %q", from, name, got, inside, resolved)
		}
		if inside && got != strings.TrimSuffix(strings.TrimPrefix(resolved, root), "/") {
			t.Fatalf("joinRef(%q, %q) = %q, RFC 3986 gives %q", from, name, got, resolved)
		}
	})
}

// A 3.2 document's $self is the URI a $ref to another file resolves
// against, which the plugin does not follow; a $ref within the document
// still resolves. The $self is that of the file the $ref stands in, even
// one the entry document reaches through a $ref. Planted breaks:
// selfBased passing a document with $self; target asking only the entry
// document.
func TestADocumentsSelfStopsARefToAnotherFile(t *testing.T) {
	d := "openapi: 3.2.0\n$self: https://example.com/api/openapi.yaml\npaths:\n  /a:\n    $ref: 'a.yaml'\n  /b:\n    $ref: '#/components/pathItems/B'\ncomponents:\n  pathItems:\n    B:\n      get: {operationId: b}\n"
	failsWith(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", d), accepttest.File("a.yaml", "get: {operationId: a}\n")), "resolves against the document's $self")
	same(t, ext.Extract(t, `{"path": "paths['/b'].get.operationId"}`, accepttest.File("o.yaml", d), accepttest.File("a.yaml", "get: {operationId: a}\n")), "o.yaml:11=b key operationId")
	same(t, ext.Extract(t, `{"path": "paths['/a'].get.operationId"}`, accepttest.File("o.yaml", strings.Replace(d, "3.2.0", "3.1.0", 1)), accepttest.File("a.yaml", "get: {operationId: a}\n")), "a.yaml:1=a key operationId")
	o := "openapi: 3.2.0\ninfo: {title: t, version: v}\npaths:\n  /x:\n    $ref: 'b.yaml#/components/pathItems/P'\n"
	b := "openapi: 3.2.0\n$self: https://other.example/x/b.yaml\ncomponents:\n  pathItems:\n    P:\n      $ref: 'c.yaml'\n"
	failsWith(t, ext.Extract(t, `{"path": "paths['/x'].get.operationId"}`, accepttest.File("o.yaml", o), accepttest.File("b.yaml", b), accepttest.File("c.yaml", "get: {operationId: c}\n")), "resolves against the document's $self, set in b.yaml")
}

// A $ref finds the file it names by its clean name (sent.Index), however
// the request spells the file's path. errata sends clean paths alone, so
// this pins the lookup, not a reply users see. Planted break: parseAll
// keying each file by its path as it is sent.
func TestARefFindsAFileByItsCleanName(t *testing.T) {
	d := "openapi: 3.1.0\ninfo: {title: t, version: v}\npaths:\n  /a:\n    $ref: 'a.yaml'\n"
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("api/o.yaml", d), accepttest.File("./api/a.yaml", "get: {operationId: a}\n")),
		`./api/a.yaml:1=a key paths["/a"].get`)
}
