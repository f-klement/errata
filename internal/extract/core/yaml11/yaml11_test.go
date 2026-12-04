package yaml11

import (
	"fmt"
	"strings"
	"testing"

	yamlv2 "go.yaml.in/yaml/v2"
	"sigs.k8s.io/yaml"
)

// Each scalar of the table is what helm template printed for it, Helm
// 4.3.0 run on a values file and a Chart.yaml that wrote it plain: Kept
// is whether {{ .Values.v }} printed the text, and KeptAsString whether
// .Chart.AppVersion did. Planted breaks: Kept comparing the text with the
// value's JSON; KeptAsString reading the scalar into an interface{}.
func TestKeptIsWhatHelmPrinted(t *testing.T) {
	for _, c := range []struct {
		text             string
		kept, keptString bool
	}{
		{"8080", true, true},
		{"api", true, true},
		{"true", true, true},
		{"false", true, true},
		{"1.5", true, true},
		{"yes", false, false},
		{"on", false, false},
		{"y", false, false},
		{"Off", false, false},
		{"True", false, false},
		{"0777", false, false},
		{"0x1F", false, false},
		{"1e3", false, false},
		{"1.10", false, false},
		{"1_000", false, false},
		{"0b101", false, false},
		{"1000000", false, true},
		{"0.123456789", true, false},
		{"~", false, false},
		{"null", false, false},
		{"2001-12-14", true, true},
		{"1.2.3", true, true},
		{"v1.10", true, true},
		{"a: b", false, false},
		{"#", false, false},
	} {
		if got := Kept(c.text); got != c.kept {
			t.Errorf("Kept(%q) = %v, want %v", c.text, got, c.kept)
		}
		if got := KeptAsString(c.text); got != c.keptString {
			t.Errorf("KeptAsString(%q) = %v, want %v", c.text, got, c.keptString)
		}
	}
}

// A plain scalar over lines is text to the loader: yes, a blank line and
// an indented --- fold to yes, a line break and ---, which goyaml.v2
// reads as that string, where after v: alone it would end the document
// and leave the bool true. Planted break: the text loaded after v: as it
// stands.
func TestAScalarOverLinesIsNotKept(t *testing.T) {
	var v map[string]any
	if err := yamlv2.Unmarshal([]byte("v: yes\n\n  ---\n"), &v); err != nil || v["v"] != "yes\n---" {
		t.Fatalf("goyaml.v2 reads %#v, %v", v, err)
	}
	if Kept("yes\n---") || KeptAsString("yes\n---") {
		t.Errorf("Kept %v, KeptAsString %v", Kept("yes\n---"), KeptAsString("yes\n---"))
	}
}

// RenamedKey finds the first plain key the loader renames, at any depth,
// in any document, through an alias, and with its line; a quoted key, a
// !!str one, a merge key and a key the loader keeps are no finding, and
// nor is a key longer than the 1024 characters YAML allows a key without
// ?. A key with another tag, and one over lines, which the loader does
// not read written after ? on its own, are reported as loading as no key
// errata can tell, and the keys beside them are still read. A key another
// is renamed to, as true beside yes, is kept. Planted breaks: a key that
// loads as its own text reported; a quoted key read as plain; the walk
// stopping at the first document; an alias key not followed; a tagged key
// asked as plain; every key written after ?, which reads the last colon of
// a: as the value's, and Helm 4.3 keeps a: as the key a:.
func TestRenamedKey(t *testing.T) {
	for data, want := range map[string]string{
		"a: 1\nb:\n  yes: 2\n":                               "3 yes true",
		"a: 1\n---\nc: {0x1F: 1}\n":                          "3 0x1F 31",
		"a: &k On\nb: {*k : 1}\n":                            "1 On true",
		"1.10: x\n":                                          "1 1.10 1.1",
		"\"yes\": 1\n'on': 2\n!!str y: 3\n":                  "",
		"a: &x {b: 1}\nc:\n  <<: *x\n":                       "",
		"8080: a\napi: b\ntrue: c\n":                         "",
		"!!int 012: a\n":                                     "1 012 ",
		"a: 1\n!!int 8080: b\n":                              "2 8080 ",
		"true: 1\ntrue2: 0\nyes: 2\n":                        "3 yes true",
		"a: [\n":                                             "",
		"? " + strings.Repeat("k", 1100) + "\n: 1\nyes: 2\n": "3 yes true",
		"a: 1\nb: 2\n? x\n\n  y\n: 3\n":                      "3 x\ny ",
		"a:: 1\n":                                            "",
		":: 1\n":                                             "",
		"?: 1\n":                                             "",
		"-: 1\n":                                             "",
		"a:: 1\nyes: 2\n":                                    "2 yes true",
	} {
		line, key, loads, found := RenamedKey([]byte(data))
		got := ""
		if found {
			got = fmt.Sprintf("%d %s %s", line, key, loads)
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", data, got, want)
		}
	}
}

// FirstDocumentEmpty is whether goyaml.v2, which the loader reads the
// first document with, reads the first document as null, for each of the
// table's files; a file it refuses has none. Planted breaks: a second ---
// not seen; a null scalar taken for a document that holds something; a
// file the loader refuses taken for an empty one.
func TestFirstDocumentEmpty(t *testing.T) {
	for data, want := range map[string]bool{
		"---\n---\na: 1\n": true, "# c\n\n--- # c\n  # c\n---\n": true, "---\n...\n": true, "": true,
		"~\n---\na: 1\n": true, "--- null\n---\na: 1\n": true, "--- ~\n": true, "null\n": true,
		"a: 1\n---\n": false, "--- {a: 1}\n---\n": false, "%YAML 1.1\n---\na: 1\n": false, "---\na: 1\n": false,
		"----\n---\n": false, "---\t# c\n---\n": true, "--- 'null'\n---\n": false, "a: [\n": false,
	} {
		var v any
		err := yamlv2.Unmarshal([]byte(data), &v)
		if (err == nil && v == nil) != want {
			t.Fatalf("%q: goyaml.v2 reads %v, %v, and the table says empty is %v", data, v, err, want)
		}
		if got := FirstDocumentEmpty([]byte(data)); got != want {
			t.Errorf("%q: got %v, want %v", data, got, want)
		}
	}
}

// RenamedKey asks the loader once for all the keys, and once more for
// the key it reports, so its cost is a parse and a load of the file
// whatever the number of keys: on a file of 10,000 distinct keys, and on
// one that adds a key of 1100 characters and a key over lines, it loads
// at most twice, and a text it asks alone it asks once. Planted breaks: the loader asked once for each key; the
// keys written without ?, which a key of 1100 characters fails; a key
// over lines asked with the others, which fails the load; a load that
// worked taken for one that failed; a key such as a: written after ?,
// which fails the one load; a text asked alone again at each place it is
// written, as true is beside yes.
func TestRenamedKeyLoadsAFewTimesAtMost(t *testing.T) {
	loads := 0
	t.Cleanup(func() { loadKeys = yaml.Unmarshal })
	loadKeys = func(y []byte, o any, opts ...yaml.JSONOpt) error {
		loads++
		return yaml.Unmarshal(y, o, opts...)
	}
	var b strings.Builder
	for i := range 10000 {
		fmt.Fprintf(&b, "key%d: %d\n", i, i)
	}
	plain := b.String()
	for data, want := range map[string]struct {
		key  string
		most int
	}{
		plain: {"", 2},
		plain + "? " + strings.Repeat("k", 1100) + "\n: 1\n? x\n\n  y\n: 2\n": {"x\ny", 2},
		plain + "a:: 1\n": {"", 2},
		// One load for all, one for true and one for yes, which the batch
		// leaves one place for.
		strings.Repeat("- {true: 1}\n", 2000) + "- {yes: 1}\n": {"yes", 3},
	} {
		loads = 0
		if _, key, _, found := RenamedKey([]byte(data)); key != want.key || found != (want.key != "") {
			t.Fatalf("found %v, the key %q; want %q", found, key, want.key)
		}
		if loads > want.most {
			t.Errorf("%d bytes: RenamedKey loaded %d times, over %d", len(data), loads, want.most)
		}
	}
}

// String is whether the loader holds each plain scalar as that string,
// and ok whether it loads one scalar: true, 8080 and 1.10 load as no
// string, as yes and 0b101 do, which YAML 1.2 holds as text; # loads as
// a null and a #b as the string a, each after v: as before a comment. Planted
// breaks: a scalar that loads taken as one that does not, a string of
// other text taken as kept.
func TestString(t *testing.T) {
	for text, want := range map[string][2]bool{
		"main": {true, true}, "v1.10": {true, true}, "2001-12-14": {true, true}, "https://a/b": {true, true},
		"on": {false, true}, "yes": {false, true}, "Off": {false, true}, "0b101": {false, true}, "1_000": {false, true},
		"true": {false, true}, "8080": {false, true}, "1.10": {false, true}, "~": {false, true},
		"a: b": {false, false}, "#": {false, true}, "1:20": {true, true}, "[a": {false, false}, "a #b": {false, true}, "1\nw: 2": {false, false},
	} {
		if kept, ok := String(text); kept != want[0] || ok != want[1] {
			t.Errorf("String(%q) = %v, %v, want %v, %v", text, kept, ok, want[0], want[1])
		}
	}
}
