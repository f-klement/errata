package properties

import (
	"errors"
	"strings"
	"testing"
)

// Read visits every entry in file order, duplicates too, with the value
// as Properties.load unescapes it and the line its key starts on; it
// refuses an encoding but iso-8859-1 and utf-8, a malformed escape, and
// stops at the first error visit returns. Planted break: Read visiting
// each key's last entry alone, as Build keeps it.
func TestReadVisitsEveryEntryInOrder(t *testing.T) {
	var got []string
	err := Read([]byte("a=1\n# c\nb = x\\\n  y\na=2\n\\u0063=\\u00e9\n"), "iso-8859-1", func(key, value string, line int) error {
		got = append(got, key+"="+value+"@"+string(rune('0'+line)))
		return nil
	})
	if want := "a=1@1 b=xy@3 a=2@5 c=é@6"; err != nil || strings.Join(got, " ") != want {
		t.Fatalf("got %q, %v; want %s", got, err, want)
	}
	for _, enc := range []string{"ascii", "utf-16"} {
		if err := Read([]byte("a=1\n"), enc, func(string, string, int) error { return nil }); err == nil {
			t.Errorf("%s: read", enc)
		}
	}
	if err := Read([]byte("a=\\u00zz\n"), "utf-8", func(string, string, int) error { return nil }); err == nil {
		t.Error("a malformed escape: read")
	}
	stop := errors.New("stop")
	n := 0
	if err := Read([]byte("a=1\nb=2\n"), "utf-8", func(string, string, int) error { n++; return stop }); !errors.Is(err, stop) || n != 1 {
		t.Errorf("visit's error: %v after %d visits", err, n)
	}
}
