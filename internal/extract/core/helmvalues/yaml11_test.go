package helmvalues

import (
	"fmt"
	"testing"

	yamlv3 "go.yaml.in/yaml/v3"
)

// The loaders are asked only of a text YAML 1.1 may read as no string: one
// whose first byte its resolver marks, a word of at most five bytes after
// y, n, t, f, o, ~ or <, and none with a byte the resolver never reads,
// such as a quote, a bracket or a line break of any kind, which could
// give loaded's sequence one item too many or too few. Planted breaks: the
// length bound dropped; the digits left out; a text over lines asked; the
// bytes not looked at past the first.
func TestMayRetype(t *testing.T) {
	for text, want := range map[string]bool{
		"1.25.0": true, "+1": true, ".inf": true, "-": true, "yes": true, "False": true, "nginx": true, "~": true,
		"0b1_0": true, "2001-12-14 21:59:43,10": true, "1:20\t": true, "09azAZ": true,
		"nginxx": false, "alpine": false, "v1.31.0": false, "": false, "1\n2": false, "1\r2": false, "latest": false,
		"1\u20282": false, "1\u2029": false, "1\u0085": false, "- \"q": false, "1\"": false, "[q": false, "1]": false,
		"1'": false, "1 #c": false, "1&a": false, "1*a": false, "1!a": false, "1{": false, "1é": false, "1/2": false, "1`": false, "1@": false, "1[": false,
	} {
		if got := mayRetype(text); got != want {
			t.Errorf("mayRetype(%q) = %t, want %t", text, got, want)
		}
	}
}

// retyped answers each text as Helm reads it: yes and On are retyped; 8.0,
// 0b1 and 1_000 are not, since yaml.v3 reads each as a number too, so only
// a quoted one is a string in the tree; and 1.25.0 and nginx are kept. A text that ends its item, such as 1: a: b,
// fails the one load, and the halves are asked again, so the rest are still
// answered. Planted breaks: the halves not asked again; plain taken for
// granted; kept not asked.
func TestRetyped(t *testing.T) {
	got := retyped([]string{"yes", "On", "0b1", "1_000", "8.0", "1.25.0", "nginx", "1: a: b", "yes"})
	want := map[string]bool{"yes": true, "On": true}
	for _, text := range []string{"yes", "On", "0b1", "1_000", "8.0", "1.25.0", "nginx", "1: a: b"} {
		if got[text] != want[text] {
			t.Errorf("retyped %q = %t, want %t", text, got[text], want[text])
		}
	}
	if len(got) != 8 {
		t.Errorf("%d answers, want 8: %v", len(got), got)
	}
}

// One yaml.v3 load answers every text, whatever their number, and a text
// that fails it costs the halves that hold it, not a load of each.
// Planted break: each text loaded alone.
func TestLoadedAsksOnce(t *testing.T) {
	loads := 0
	unmarshal := func(data []byte, v any) error { loads++; return yamlv3.Unmarshal(data, v) }
	texts := make([]string, 1024)
	for i := range texts {
		texts[i] = fmt.Sprintf("%d.0.%d", i, i)
	}
	if loaded(texts, unmarshal); loads != 1 {
		t.Errorf("%d loads of %d texts, want 1", loads, len(texts))
	}
	loads = 0
	texts[517] = "1: a: b"
	out := loaded(texts, unmarshal)
	if loads > 2*11+1 || out[texts[516]] != true || out["1: a: b"] {
		t.Errorf("%d loads with one bad text; 516 kept %t, the bad one %t", loads, out[texts[516]], out["1: a: b"])
	}
}

// loaded keeps a text only when yaml.v3 holds it as that very string: 1.0
// loads as a number and true as a bool, so neither is kept. Planted break:
// any value printed as the text taken for the string.
func TestLoadedKeepsOnlyStrings(t *testing.T) {
	out := loaded([]string{"1.25.0", "1.0", "true", "nginx"}, yamlv3.Unmarshal)
	if got := fmt.Sprint(out["1.25.0"], out["1.0"], out["true"], out["nginx"]); got != "true false false true" {
		t.Errorf("got %s, want true false false true", got)
	}
}
