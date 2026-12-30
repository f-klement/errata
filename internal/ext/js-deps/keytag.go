package jsdeps

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// mergeWhy is why keys refuses a merge key << that the file wrote under
// the non-specific tag !, with an anchor or as an explicit ? key.
const mergeWhy = "a merge key << under the non-specific tag !, with an anchor or as an explicit ? key, which the plugin's YAML reader merges and pnpm's loader may read as a key named <<; write << alone"

// keys is what firstDocument reads of the keys of a pnpm-workspace.yaml
// from the yaml reader's note of each (yaml.Key), in the file's order: the
// first key the plugin refuses for its tag, and why, each key the file
// wrote as a string, which js-yaml, pnpm's loader, reads as the text
// written, and each mapping that holds a merge key.
//
// A key is written as a string when its own style is quoted, literal or
// folded (yaml.Key.Quoted), or when a tag, the non-specific ! among them,
// stands on the line its plain text starts on (stringTagAt). js-yaml
// drops a tag that ends its line before a plain scalar on a later line,
// in a block mapping: pnpm 10 read the catalog ? !!str, then 1.10 on the
// next line, as 1.1. It keeps the tag there in a flow mapping, which is
// refused too, on the safe side, and so is an alias key of a tagged plain
// anchor: the cursor finds the alias, not a tag, at its place.
//
// A scalar key is refused for a tag the file wrote other than !!str, in
// any of the forms yaml.v3 shortens to one: !!seq, a verbatim
// !<tag:yaml.org,2002:seq> or a %TAG handle for YAML's domain. pnpm 10's
// loader refused !!seq, !!map, !!binary and an !!int or !!float it could
// not resolve on a key; it reads !!int 10 and !!merge <<, which are
// refused too, on the safe side. A merge key << is refused unless the
// file wrote it with no tag and no anchor (plainAt): yaml.v3 merges a <<
// under the non-specific tag !, where js-yaml reads a plain key named <<,
// so pnpm read no catalog from a file whose catalog only that merge gave.
// The non-specific ! on any other key leaves its text, which both loaders
// read alike. An alias key has its anchor's tag, which was refused where
// the file wrote it, at an earlier line.
//
// yaml.v3 resolves ! as no tag and keeps no mark of an explicit ? key, so
// the reader's note cannot tell ! << or ? << from <<: the cursor reads the
// file's bytes at a merge key's place to tell them apart.
type keys struct {
	at      *cursor
	line    int // the first key refused for its tag, 0 for none
	why     string
	written map[namedKey]bool
	merges  map[*core.Node]bool // the mappings that hold a merge key
}

// namedKey is a key by the mapping that holds it and its text there.
type namedKey struct {
	m    *core.Node
	text string
}

func newKeys(data []byte) *keys {
	return &keys{at: newCursor(data), written: map[namedKey]bool{}, merges: map[*core.Node]bool{}}
}

// note reads k, the next key of the file.
func (ks *keys) note(k yaml.Key) {
	if k.Quoted || ks.at.stringTagAt(k.Line, k.Column, k.Text) {
		ks.written[namedKey{k.Map, k.Text}] = true
	}
	if k.Merge {
		ks.merges[k.Map] = true
	}
	if ks.line != 0 {
		return
	}
	if why := ks.refused(k); why != "" {
		ks.line, ks.why = k.Line, why
	}
}

// strTagWhy is why keys refuses a value under !!str that js-yaml reads as
// no string.
const strTagWhy = "a value under the tag !!str on the line above its text, which pnpm's YAML loader drops there and reads the text as no string, such as 1.10 as a number; quote the value instead"

// tagged reads s, the next scalar value the file wrote under a tag. A
// plain one under !!str whose text js-yaml types (jsTyped), with the text
// on a later line than its tag (stringTagAt), is refused: js-yaml drops
// the tag there, so pnpm 10 refused zod: !!str, then 1.10 on the next
// line, as a range that is a number, and a packages item it read as one.
// Other tags on a value are taggedLine's.
func (ks *keys) tagged(s yaml.Tagged) {
	if s.Tag != "!!str" || s.Quoted || jsTyped(s.Node.Text) == "" || ks.at.stringTagAt(s.Line, s.Column, s.Node.Text) {
		return
	}
	if ks.line == 0 {
		ks.line, ks.why = s.Line, strTagWhy
	}
}

// quoted reports whether the file wrote the key text of the mapping m as a
// string. A key a merge key gave m is not m's own, and is not.
func (ks *keys) quoted(m *core.Node, text string) bool {
	return ks.written[namedKey{m, text}]
}

// refused is why keys refuses k for its tag, "" when it does not.
func (ks *keys) refused(k yaml.Key) string {
	switch {
	case k.Tag != "":
		if k.Tag != "!!str" {
			return tagWhy
		}
	case k.Merge && !ks.at.plainAt(k.Line, k.Column):
		return mergeWhy
	}
	return ""
}

// cursor walks the bytes of a YAML file forward to the places yaml.v3
// gives its nodes, a line and a column counted from 1, the column in
// runes, past a UTF-8 byte order mark, for which yaml.v3 counts no column.
// The keys come in the file's order, so the cursor reads the file once in
// all. Every loop step moves it forward, and it stops at the file's end.
type cursor struct {
	data      []byte
	line, col int // where the cursor is, as yaml.v3 counts
	off       int // the offset of that place
}

func newCursor(data []byte) *cursor {
	c := &cursor{data: data, line: 1, col: 1}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		c.off = 3
	}
	return c
}

// plainAt reports whether the node yaml.v3 places at line and col is <<,
// the merge key's own text, with its colon after it on its line, so the
// file wrote no tag and no anchor before it and no ? key: js-yaml merges
// no block key written ? <<, where yaml.v3 does. It is false where the
// cursor does not reach that place: a place before one it reached, a line
// that ends first, the file's end, and a UTF-16 file, whose bytes are not
// the UTF-8 yaml.v3 counts in. A false refuses the key, on the safe side.
func (c *cursor) plainAt(line, col int) bool {
	if !c.seek(line, col) || !bytes.HasPrefix(c.data[c.off:], []byte("<<")) {
		return false
	}
	rest := bytes.TrimLeft(c.data[c.off+2:], " \t")
	return len(rest) > 0 && rest[0] == ':'
}

// stringTagAt reports whether the key or value yaml.v3 places at line
// and col, of the plain text given, has a tag on the line its text starts
// on: past the tags and anchors it starts with (pastProperties), the
// text's first rune stands on the line of the last tag. It is false for
// no tag, for a comment where the text would stand, and where the cursor
// does not reach that place, which leaves the key refused, on the safe
// side. It reads ahead of the cursor without moving it there.
func (c *cursor) stringTagAt(line, col int, text string) bool {
	if !c.seek(line, col) {
		return false
	}
	rest, tagHere := pastProperties(c.data[c.off:])
	if !tagHere || len(rest) == 0 {
		return false
	}
	first, _ := utf8.DecodeRuneInString(text)
	r, _ := utf8.DecodeRune(rest)
	return r == first
}

// pastProperties is rest past the tags and anchors it starts with, in any
// order, and the spaces and line breaks between them, and whether a tag
// stands on the line it ends on.
func pastProperties(rest []byte) ([]byte, bool) {
	tagHere := false
	for {
		rest = bytes.TrimLeft(rest, " \t")
		if n := lineBreak(rest); n > 0 {
			rest, tagHere = rest[n:], false
			continue
		}
		if len(rest) == 0 || rest[0] != '!' && rest[0] != '&' {
			return rest, tagHere
		}
		tagHere = tagHere || rest[0] == '!'
		rest = bytes.TrimLeftFunc(rest, inToken)
	}
}

// inToken reports whether c continues a tag or an anchor: it is no space
// and no line break.
func inToken(c rune) bool {
	return !strings.ContainsRune(" \t\r\n\u0085\u2028\u2029", c)
}

// seek moves the cursor forward to line and col, and reports whether it
// reached them.
func (c *cursor) seek(line, col int) bool {
	if line < c.line || line == c.line && col < c.col {
		return false
	}
	for c.line < line {
		if !c.nextLine() {
			return false
		}
	}
	for c.col < col {
		if !c.nextRune() {
			return false
		}
	}
	return true
}

// nextLine moves the cursor past the end of its line, to the start of the
// next, and reports whether the file has a next line.
func (c *cursor) nextLine() bool {
	moved := true
	for moved {
		moved = c.nextRune()
	}
	n := lineBreak(c.data[c.off:])
	if n == 0 {
		return false
	}
	c.off += n
	c.line++
	c.col = 1
	return true
}

// nextRune moves the cursor one rune along its line, and reports whether
// the line had one left.
func (c *cursor) nextRune() bool {
	if c.off == len(c.data) || lineBreak(c.data[c.off:]) != 0 {
		return false
	}
	_, size := utf8.DecodeRune(c.data[c.off:])
	c.off += size
	c.col++
	return true
}

// lineBreaks are the line breaks yaml.v3 counts lines by, CR LF before CR.
var lineBreaks = [...][]byte{[]byte("\r\n"), []byte("\r"), []byte("\n"), []byte("\u0085"), []byte(" "), []byte(" ")}

// lineBreak is the length of the line break rest starts with, 0 for none.
func lineBreak(rest []byte) int {
	for _, br := range lineBreaks {
		if bytes.HasPrefix(rest, br) {
			return len(br)
		}
	}
	return 0
}
