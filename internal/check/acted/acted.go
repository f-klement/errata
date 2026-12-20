// Package acted is the one set of runes errata refuses wherever a
// terminal or a viewer would act on them rather than show them: in a path,
// a version and the label of a plugin's entry. It is check's, kept apart and
// importing only unicode, so that internal/plugin/wire, and through it
// every plugin built from this repository, refuses a label by the same set
// errata does without linking check.
package acted

import "unicode"

// On reports whether a terminal or a viewer acts on r rather than showing
// it: a control character (C0, DEL and C1), such as a newline; a direction
// control (U+061C, U+200E, U+200F, U+202A to U+202E and U+2066 to U+2069);
// or the line or paragraph separator, U+2028 and U+2029.
func On(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}
