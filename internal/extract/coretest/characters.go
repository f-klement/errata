package coretest

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
)

// RefusesCharacters reports whether err is a reader's refusal of what data,
// which encoding/json calls valid, holds: core.NotUTF8 only when data is
// not UTF-8, and core.LoneHalf only when encoding/json reads a U+FFFD that
// data does not write, which a lone half or a bad byte gives and nothing
// else. An oracle that took either message alone would pass a reader that
// refuses a valid pair with it.
func RefusesCharacters(data []byte, err error) bool {
	switch {
	case strings.HasSuffix(err.Error(), core.NotUTF8):
		return !utf8.Valid(data)
	case strings.HasSuffix(err.Error(), core.LoneHalf):
		return decodedReplacements(data) > writtenReplacements(data)
	}
	return false
}

// decodedReplacements counts the U+FFFD encoding/json reads in the keys and
// strings of data.
func decodedReplacements(data []byte) int {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	n := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return n
		}
		if s, ok := tok.(string); ok {
			n += strings.Count(s, "�")
		}
	}
}

// writtenReplacements counts the U+FFFD data writes, as its UTF-8 bytes or
// as a \u escape in either case. Valid JSON holds a backslash only in a
// string, so data is read escape by escape, and an escaped backslash
// before "ufffd" writes no escape.
func writtenReplacements(data []byte) int {
	n := bytes.Count(data, []byte("�"))
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i+5 <= len(data) && data[i] == 'u' && strings.EqualFold(string(data[i+1:i+5]), "fffd") {
			n++
		}
	}
	return n
}
