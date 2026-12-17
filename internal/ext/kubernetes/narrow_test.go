package kubernetes

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"text/template/parse"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// marks are the marks of each object of a reply of protocol, by its name:
// "whole" for wire.NotLiteralAnnotation, its paths joined with a space for
// wire.NotLiteralPathsAnnotation, and "" for none. The test fails on an
// object that carries both, or paths that are no JSON array of strings.
func marks(t *testing.T, m map[string]string, protocol int) map[string]string {
	t.Helper()
	got, err := Render(Spec{Dir: "c"}, tree(m), 32<<20, protocol)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range got {
		docs, err := documents(string(f.Data))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			meta, _ := d["metadata"].(map[string]any)
			notes, _ := meta["annotations"].(map[string]any)
			whole, raw := notes[wire.NotLiteralAnnotation], notes[wire.NotLiteralPathsAnnotation]
			name, _ := meta["name"].(string)
			switch {
			case whole != nil && raw != nil:
				t.Fatalf("%s carries both marks", name)
			case whole == "true":
				out[name] = "whole"
			case raw != nil:
				var paths []string
				if err := json.Unmarshal([]byte(raw.(string)), &paths); err != nil {
					t.Fatalf("%s: paths %v: %v", name, raw, err)
				}
				out[name] = strings.Join(paths, " ")
			default:
				out[name] = ""
			}
		}
	}
	return out
}

// deployment is a Deployment template named name whose annotations hold
// notes, a YAML flow mapping's members, and whose container reads its
// image from the values and holds a securityContext written out.
func deployment(name, notes string) string {
	return "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: " + name + "\n  annotations: { " + notes + " }\nspec:\n  template:\n    spec:\n      containers:\n        - name: web\n          image: {{ .Values.image }}\n          securityContext:\n            runAsNonRoot: true\n"
}

// cm is a ConfigMap template named name whose data holds data.
func cm(name, data string) string {
	return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + name + "}\ndata:\n" + data + "\n"
}

// In a reply of protocol 6, an object whose template writes a varying value
// only through an action that cannot change its structure is marked at the
// paths that action writes, and nowhere else; an object where errata cannot
// show that is marked whole, as are all of them in a reply of protocol 4.
// The rollme Deployment is the ticket's: a rule over its container's
// securityContext reads literal values, and a rule over rollme does not.
// Planted breaks: narrow left out; cuttable taking any function as
// confined; quoting taking a quote with an argument of its own, which
// writes the argument out; the count check of randAlphaNum left out; pure
// passing a mutator; the impure check of a cut's include left out; the
// rest's reach left unchecked; a marker at an identity pointer taken as a
// path; a marker that lands nowhere passed; a key not written as a
// pointer's token; a template that holds the marker's prefix narrowed;
// Render writing paths to protocol 4; annotated leaving the paths out.
func TestAVaryingSourceMarksOnlyThePathsItWrites(t *testing.T) {
	m := map[string]string{
		"c/Chart.yaml":            chartYAML,
		"c/values.yaml":           "image: web:1.0\nn: 5\n",
		"c/templates/qarg.yaml":   cm("qarg", "  conf: |\n    token={{ randAlphaNum 8 | quote \"x\" }}"),
		"c/templates/_h.tpl":      `{{ define "h.rand" }}{{ randAlpha 3 }}{{ end }}`,
		"c/templates/rollme.yaml": deployment("rollme", `rollme: {{ randAlphaNum 5 | quote }}`),
		"c/templates/bare.yaml":   deployment("bare", `rollme: {{ randAlphaNum 5 }}, a/b~c: {{ uuidv4 }}`),
		"c/templates/sum.yaml":    deployment("sum", `checksum/config: {{ include (print $.Template.BasePath "/secret.yaml") . | sha256sum }}`),
		"c/templates/secret.yaml": cm("secret", `  password: {{ randAlphaNum 10 | b64enc | quote }}`) + "---\n" + cm("steady", `  v: {{ .Values.image | quote }}`),
		"c/templates/block.yaml":  cm("block", "  conf: |\n    token={{ randAlphaNum 8 }}\n    level=1"),
		"c/templates/count.yaml":  deployment("count", `rollme: {{ randAlphaNum (int .Values.n) }}`),
		"c/templates/b64.yaml":    deployment("b64", `rollme: {{ randAlphaNum 5 | b64enc }}`),
		"c/templates/ascii.yaml":  deployment("ascii", `rollme: {{ randAscii 5 | quote }}`),
		"c/templates/quote.yaml":  deployment("quote", `rollme: {{ quote (randAlphaNum 5) }}`),
		"c/templates/key.yaml":    deployment("key", `{{ randAlphaNum 5 }}: x`),
		"c/templates/name.yaml":   deployment("named-{{ randNumeric 3 }}", `a: b`),
		"c/templates/branch.yaml": deployment("branch", `a: {{ if eq (randInt 0 2) 0 }}x{{ else }}y{{ end }}`),
		"c/templates/var.yaml":    `{{ $r := randAlphaNum 5 }}` + deployment("var", `rollme: {{ $r }}`),
		"c/templates/set.yaml":    `{{ $d := dict }}` + deployment("set", `rollme: {{ set $d "k" (randAlphaNum 5) | toString | sha256sum }}`),
		"c/templates/dict.yaml":   deployment("dict", `rollme: {{ include "h.rand" (dict "a" 1) | sha256sum }}`),
		"c/templates/rest.yaml":   deployment("rest", `rollme: {{ randAlphaNum 5 }}, day: {{ now | date "2006" | quote }}`),
		"c/templates/note.yaml":   "# {{ randAlphaNum 5 }}\n" + deployment("note", `a: b`),
		"c/templates/text.yaml":   deployment("text", `errataMark000000: x, rollme: {{ randAlphaNum 5 | quote }}`),
	}
	want := map[string]string{
		"rollme": "/metadata/annotations/rollme",
		"bare":   "/metadata/annotations/a~1b~0c /metadata/annotations/rollme",
		"sum":    "/metadata/annotations/checksum~1config",
		"secret": "/data/password", "steady": "",
		"block": "/data/conf",
		"count": "whole", "b64": "whole", "ascii": "whole", "quote": "whole", "key": "whole",
		"qarg":   "whole",
		"branch": "whole", "var": "whole", "set": "whole", "dict": "whole", "rest": "whole", "note": "whole", "text": "whole",
	}
	got := marks(t, m, wire.Protocol6)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: marks %q, want %q", name, got[name], w)
		}
	}
	for name := range got {
		if strings.HasPrefix(name, "named-") {
			if got[name] != "whole" {
				t.Errorf("%s, whose name a varying source writes: marks %q, want whole", name, got[name])
			}
		}
	}
	old := marks(t, m, wire.Protocol4)
	for _, name := range slices.Sorted(maps.Keys(old)) {
		if old[name] != "whole" {
			t.Errorf("protocol 4: %s marks %q, want whole, as every object of a template that varies", name, old[name])
		}
	}
}

// A template of the render that varies and may change the values marks
// every template whole, in protocol 6 as before, even one that reads no
// value it writes: reach cannot say which values a template reads. Planted break: narrow's check
// of reach.changed left out.
func TestAChartThatChangesTheValuesNarrowsNothing(t *testing.T) {
	m := map[string]string{
		"c/Chart.yaml":            chartYAML,
		"c/values.yaml":           "image: web:1.0\n",
		"c/templates/a.yaml":      `{{ $_ := set .Values "other" (randAlpha 3) }}`,
		"c/templates/rollme.yaml": deployment("rollme", `rollme: {{ randAlphaNum 5 | quote }}`),
	}
	if got := marks(t, m, wire.Protocol6); got["rollme"] != "whole" {
		t.Errorf("rollme: marks %q, want whole", got["rollme"])
	}
}

// A template whose parse tree does not write out as Helm reads it, here
// one Helm parses with two trees of its name, is never narrowed: the
// sentinel text is no longer the template. sentinelText refuses a position
// of no action, and compareDocs refuses documents that differ in number.
// Planted breaks: compareDocs passing a different number of documents;
// sentinelText writing a marker where no action is; the comparison passing
// any difference; mark taking a mapping as a scalar.
func TestTheSentinelHoldsToItsTemplate(t *testing.T) {
	if _, _, ok := sentinelText("t", "a: {{ uuidv4 }}", []parse.Pos{99}, new(int)); ok {
		t.Error("sentinelText took a position of no action")
	}
	if _, ok := compareDocs("a: 1\n---\nb: 2\n", "a: 1\n", nil); ok {
		t.Error("compareDocs took two documents for one")
	}
	if _, ok := compareDocs("a: 1\n", "a: errataMark000000\n", []string{"errataMark000001"}); ok {
		t.Error("compareDocs took a marker that never landed")
	}
	ps, ok := compareDocs("a: [1, x]\n", "a: [1, errataMark000000]\n", []string{"errataMark000000"})
	if !ok || len(ps) != 1 || !slices.Equal(ps[0], []string{"/a/1"}) {
		t.Errorf("compareDocs = %v, %v, want [[/a/1]]", ps, ok)
	}
	if _, ok := compareDocs("a: 1\nb: 2\n", "a: errataMark000000\nb: 3\n", []string{"errataMark000000"}); ok {
		t.Error("compareDocs passed a difference beside the marker")
	}
	if _, ok := compareDocs("a: {b: 1}\n", "a: errataMark000000\n", []string{"errataMark000000"}); ok {
		t.Error("compareDocs marked a mapping as a scalar")
	}
}
