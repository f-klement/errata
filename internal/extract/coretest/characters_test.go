package coretest

import (
	"errors"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// RefusesCharacters allows a refusal only where the file holds what it
// refuses. Each row is a JSON text encoding/json calls valid and the
// refusal a reader gave: a row that wants false is a refusal of a file the
// reader must read, as a refusal of a valid pair was before the lone half
// was refused. Planted breaks: > taken as >= in the LoneHalf case; an
// escaped backslash read as the start of an escape; the case of "fffd"
// compared exactly; utf8.Valid's answer inverted.
func TestRefusesCharacters(t *testing.T) {
	notUTF8 := errors.New("f.json:1: " + core.NotUTF8)
	loneHalf := errors.New("f.json:1: " + core.LoneHalf)
	for _, c := range []struct {
		name string
		data string
		err  error
		want bool
	}{
		{"a pair", `{"k": "\ud83d\ude00"}`, loneHalf, false},
		{"a pair in upper case", `{"k": "\uD83D\uDE00"}`, loneHalf, false},
		{"a written U+FFFD as bytes", "{\"k\": \"\xef\xbf\xbd\"}", loneHalf, false},
		{"a written U+FFFD as an escape", `{"k": "\ufffd"}`, loneHalf, false},
		{"a written U+FFFD as an escape in upper case", `{"k": "\uFFFD"}`, loneHalf, false},
		{"an escaped backslash before ufffd", `{"k": "\\ufffd"}`, loneHalf, false},
		{"an escaped backslash before a written U+FFFD", "{\"k\": \"\\\\\xef\xbf\xbd\"}", loneHalf, false},
		{"two escaped backslashes before ufffd", `{"k": "\\\\ufffd"}`, loneHalf, false},
		{"a pair beside a written U+FFFD", `{"k": "\ud83d\ude00\ufffd"}`, loneHalf, false},
		{"a pair in a key", `{"\ud83d\ude00": 1}`, loneHalf, false},
		{"a lone high half", `{"k": "\ud83d"}`, loneHalf, true},
		{"a lone low half", `{"k": "\ude00"}`, loneHalf, true},
		{"a high half before a high half", `{"k": "\ud83d\ud83d"}`, loneHalf, true},
		{"a high half before a written U+FFFD", "{\"k\": \"\\ud83d\xef\xbf\xbd\"}", loneHalf, true},
		{"a high half before an escaped U+FFFD", `{"k": "\ud83d\ufffd"}`, loneHalf, true},
		{"a written U+FFFD before a lone half", `{"k": "\ufffd\ud83d"}`, loneHalf, true},
		{"a lone half in a key", `{"\ud83d": 1}`, loneHalf, true},
		{"a lone half beside a pair", `{"k": "\ud83d\ude00\ude00"}`, loneHalf, true},
		{"an escaped backslash before ufffd beside a lone half", `{"k": "\\ufffd\ud83d"}`, loneHalf, true},
		{"a byte that is not UTF-8", "{\"k\": \"\xff\"}", notUTF8, true},
		{"a byte that is not UTF-8 refused as a lone half", "{\"k\": \"\xff\"}", loneHalf, true},
		{"valid UTF-8 refused as not UTF-8", `{"k": "é"}`, notUTF8, false},
		{"another refusal", `{"k": "\ud83d"}`, errors.New("f.json:1: a key written twice"), false},
	} {
		if got := RefusesCharacters([]byte(c.data), c.err); got != c.want {
			t.Errorf("%s: RefusesCharacters(%q, %q) = %v, want %v", c.name, c.data, c.err, got, c.want)
		}
	}
}
