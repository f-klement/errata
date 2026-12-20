package acted

import "testing"

// On names a C0 control, DEL and a C1 control such as NEL (U+0085), and
// passes a space, a backslash, a letter outside ASCII and U+00A0 just past
// the C1 range. Planted break: the set reduced to a newline alone.
func TestOnNamesControlCharacters(t *testing.T) {
	names(t, map[rune]bool{
		'\n': true, '\r': true, '\x1b': true, '\t': true, '\x00': true, '\x7f': true, '\u0080': true, '\u0085': true, '\u009f': true,
		' ': false, '\\': false, 'a': false, 'é': false, '\u00a0': false,
	})
}

// On names each direction control, both ends of the embedding and
// override range U+202A to U+202E and of the isolate range U+2066 to
// U+2069, and U+061C, U+200E and U+200F, and passes the runes just outside
// each range and the zero width joiner beside the marks. Planted break: the
// direction controls left out.
func TestOnNamesDirectionControls(t *testing.T) {
	names(t, map[rune]bool{
		'\u202a': true, '\u202b': true, '\u202e': true, '\u2066': true, '\u2067': true, '\u2069': true,
		'\u061c': true, '\u200e': true, '\u200f': true,
		'\u2065': false, '\u206a': false, '\u202f': false, '\u200d': false, '\u2010': false, '\u061b': false,
	})
}

// On names the line separator U+2028 and the paragraph separator U+2029,
// and passes the runes beside them. Planted break: the separators left out.
func TestOnNamesSeparators(t *testing.T) {
	names(t, map[rune]bool{'\u2028': true, '\u2029': true, '\u2027': false, '\u2030': false})
}

func names(t *testing.T, cases map[rune]bool) {
	t.Helper()
	for r, want := range cases {
		if got := On(r); got != want {
			t.Errorf("On(%U) = %v, want %v", r, got, want)
		}
	}
}
