package xmlparse

import (
	"slices"
	"testing"
)

// nameStartRanges is NameStartChar of XML 1.0 fifth edition, section 2.3,
// without the colon, which XML Namespaces keeps out of a name's parts.
var nameStartRanges = [][2]rune{
	{'A', 'Z'}, {'_', '_'}, {'a', 'z'},
	{0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D}, {0x37F, 0x1FFF},
	{0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF},
	{0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF},
}

// IsNameStart is the production: each range is tried at both its ends
// and one past each, which is a gap of the production every time, so a
// range cut short, widened or dropped fails here. The planted break is
// ending the range from 0x37F at 0x1FFE.
func TestXMLNameStartIsTheProduction(t *testing.T) {
	in := func(r rune) bool {
		for _, rg := range nameStartRanges {
			if rg[0] <= r && r <= rg[1] {
				return true
			}
		}
		return false
	}
	for _, rg := range nameStartRanges {
		for _, r := range []rune{rg[0] - 1, rg[0], rg[1], rg[1] + 1} {
			if got, want := IsNameStart(r), in(r); got != want {
				t.Errorf("IsNameStart(%U) = %v, want %v", r, got, want)
			}
		}
	}
	if IsNameStart(':') {
		t.Error("IsNameStart(':') = true; a colon separates a prefix and is no part of a name")
	}
}

// nameCharExtras is what NameChar adds to NameStartChar in XML 1.0 fifth
// edition, section 2.3.
var nameCharExtras = [][2]rune{
	{'-', '-'}, {'.', '.'}, {'0', '9'}, {0xB7, 0xB7}, {0x300, 0x36F}, {0x203F, 0x2040},
}

// IsNameRune is the production: each range it adds, and each range of
// NameStartChar, is tried at both its ends and one past each, so a range cut
// short, widened or dropped fails here. The planted break is ending the
// range from 0x203F at 0x203F.
func TestXMLNameRuneIsTheProduction(t *testing.T) {
	in := func(r rune) bool {
		for _, rg := range append(slices.Clone(nameStartRanges), nameCharExtras...) {
			if rg[0] <= r && r <= rg[1] {
				return true
			}
		}
		return false
	}
	for _, rg := range append(slices.Clone(nameStartRanges), nameCharExtras...) {
		for _, r := range []rune{rg[0] - 1, rg[0], rg[1], rg[1] + 1} {
			if got, want := IsNameRune(r), in(r); got != want {
				t.Errorf("IsNameRune(%U) = %v, want %v", r, got, want)
			}
		}
	}
	if IsNameRune(':') {
		t.Error("IsNameRune(':') = true; a colon separates a prefix and is no part of a name")
	}
}
