package yaml11

import (
	"bytes"
	"testing"
)

// Any bytes read without a crash: a renamed key is at a line of the file,
// counted at each line break yaml.v3 sees, U+2029 among them, and Kept
// and KeptAsString answer for any text. The seeds hold a renamed key, an
// alias key and an empty first document; the corpus holds a key after a
// U+2029. Planted break: U+2029 not counted.
func FuzzRenamedKey(f *testing.F) {
	for _, s := range []string{"a:\n  yes: 1\n", "a: &k On\nb: {*k : 1}\n", "---\n---\na: 1\n", "x: 1.10\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		line, _, _, found := RenamedKey(data)
		if found && (line < 1 || line > breaks(data)+1) {
			t.Fatalf("a key at line %d, outside the file", line)
		}
		FirstDocumentEmpty(data)
		Kept(string(data))
		KeptAsString(string(data))
	})
}

// breaks is how many line breaks yaml.v3 can count in data, at most: a
// line feed, a carriage return, and the breaks of Unicode it reads as
// breaks too, U+0085, U+2028 and U+2029.
func breaks(data []byte) int {
	n := 0
	for _, b := range []string{"\n", "\r", "\u0085", "\u2028", "\u2029"} {
		n += bytes.Count(data, []byte(b))
	}
	return n
}
