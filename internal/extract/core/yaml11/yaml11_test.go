package yaml11

import "testing"

// Each scalar of the table is what helm template printed for it, Helm
// 4.3.0 run on a values file that wrote it plain: Kept is whether
// {{ .Values.v }} printed the text. Planted break: Kept comparing the
// text with the value's JSON.
func TestKeptIsWhatHelmPrinted(t *testing.T) {
	for text, kept := range map[string]bool{
		"8080": true, "api": true, "true": true, "false": true, "1.5": true, "0.123456789": true,
		"2001-12-14": true, "1.2.3": true, "v1.10": true,
		"yes": false, "on": false, "y": false, "Off": false, "True": false, "0777": false, "0x1F": false,
		"1e3": false, "1.10": false, "1_000": false, "0b101": false, "1000000": false, "~": false,
		"null": false, "a: b": false, "#": false, "yes\n\n  ---": false, "a\rb": false, "1\nw: 2": false,
	} {
		if got := Kept(text); got != kept {
			t.Errorf("Kept(%q) = %v, want %v", text, got, kept)
		}
	}
}
