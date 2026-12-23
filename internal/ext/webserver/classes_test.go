package webserver

import (
	"strings"
	"testing"
)

// Each character class a lexer or the path grammar tests by ranges holds
// for every byte exactly as its list of characters says. Planted break:
// isHex taking 'g', its range's bound moved by one.
func TestCharacterClasses(t *testing.T) {
	in := func(c byte, set string) bool { return strings.IndexByte(set, c) >= 0 }
	const (
		lower  = "abcdefghijklmnopqrstuvwxyz"
		upper  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
		digits = "0123456789"
	)
	for i := range 256 {
		c := byte(i)
		if got, want := isHex(c), in(c, digits+"abcdefABCDEF"); got != want {
			t.Errorf("isHex(%q) = %v", c, got)
		}
		if got, want := isLetter(c), in(c, lower+upper); got != want {
			t.Errorf("isLetter(%q) = %v", c, got)
		}
		if got, want := heredocMarker(string(c)), in(c, lower+upper+digits+"_-"); got != want {
			t.Errorf("heredocMarker(%q) = %v", c, got)
		}
		if got, want := heredocMarker("A9"+string(c)), in(c, lower+upper+digits+"_-"); got != want {
			t.Errorf("heredocMarker(%q) = %v", "A9"+string(c), got)
		}
		if got, want := ngxVariable("x$"+string(c)), in(c, lower+upper+digits+"_{"); got != want {
			t.Errorf("ngxVariable(%q) = %v", "x$"+string(c), got)
		}
		first := pathParser{text: string(c) + "b"}
		if got, want := first.name() != "", in(c, lower+upper+"_"); got != want {
			t.Errorf("a name starting with %q reads %v", c, got)
		}
		later := pathParser{text: "a" + string(c)}
		if got, want := later.name() == "a"+string(c), in(c, lower+upper+digits+"_-"); got != want {
			t.Errorf("a name going on with %q reads %v", c, got)
		}
		_, _, err := haVariable([]byte("$" + string(c) + "x"))
		// A dot starts only .LINE, .FILE and .SECTION (TestHAProxyDotVariables).
		if got, want := err == nil, in(c, lower+upper+"_"); got != want {
			t.Errorf("haVariable(%q) takes it: %v", "$"+string(c)+"x", got)
		}
		n, _, _ := haVariable([]byte("$a" + string(c)))
		if got, want := n == 3, in(c, lower+upper+digits+"_"); got != want {
			t.Errorf("haVariable(%q) = %d", "$a"+string(c), n)
		}
	}
	if heredocMarker("") {
		t.Error("an empty heredoc marker is taken")
	}
	if ngxVariable("$") || ngxVariable("a$") {
		t.Error("a $ at the end is a variable")
	}
}

// haVariable takes each form HAProxy's parse_line takes, with its length
// and whether it may spread. Planted break: the default's loop stopping a
// byte early.
func TestHAProxyVariableForms(t *testing.T) {
	for _, c := range []struct {
		in     string
		n      int
		spread bool
		err    string
	}{
		{"$A", 2, false, ""},
		{"$A9_b rest", 5, false, ""},
		{"${A}", 4, false, ""},
		{"${.LINE}x", 8, false, ""},
		{"${.A}x", 0, false, "no variable .A"},
		{"${A[*]}", 7, true, ""},
		{"${A-d e}f", 8, false, ""},
		{"${A-}", 5, false, ""},
		{"$", 0, false, "forbidden first char"},
		{"${", 0, false, "forbidden first char"},
		{"${A", 0, false, "unmatched brace"},
		{"${A-x", 0, false, "unmatched brace"},
		{"${A[0]}", 0, false, "must be [*]"},
		{"${A[*]", 0, false, "unmatched brace"},
	} {
		n, spread, err := haVariable([]byte(c.in))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: got %d, %v; want an error holding %q", c.in, n, err, c.err)
			}
			continue
		}
		if err != nil || n != c.n || spread != c.spread {
			t.Errorf("%q: got %d, %v, %v; want %d, %v", c.in, n, spread, err, c.n, c.spread)
		}
	}
}

// kmpPrefix is, at each place, the length of the longest proper prefix of
// the marker that ends there. Planted break: the fallback loop taking
// p[k] for p[k-1].
func TestKMPPrefix(t *testing.T) {
	naive := func(m string) []int {
		out := make([]int, len(m))
		for i := range m {
			for k := i; k > 0; k-- {
				if m[:k] == m[i-k+1:i+1] {
					out[i] = k
					break
				}
			}
		}
		return out
	}
	for _, m := range []string{"", "A", "AA", "ABAB", "AABAAAB", "ABCABD", "AAAA", "ABACABAB", "EOFEOE"} {
		got, want := kmpPrefix(m), naive(m)
		if len(got) != len(want) {
			t.Fatalf("%q: got %v, want %v", m, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: got %v, want %v", m, got, want)
				break
			}
		}
	}
}
