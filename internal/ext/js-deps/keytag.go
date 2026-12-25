package jsdeps

import (
	"bytes"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// mergeWhy is why keyTag refuses a merge key << that the file wrote under
// the non-specific tag !, with an anchor or as an explicit ? key.
const mergeWhy = "a merge key << under the non-specific tag !, with an anchor or as an explicit ? key, which the plugin's YAML reader merges and pnpm's loader may read as a key named <<; write << alone"

// keyTag is the line of the first key of data, a pnpm-workspace.yaml the
// yaml reader has read, that the plugin refuses for its tag, and why; 0
// for none. The yaml reader notes the tag of no key, so keyTag reads the
// file's yaml.v3 nodes again and walks every key, in a flow mapping or a
// block one, in the file's order. A scalar key is refused for a tag the
// file wrote other than !!str, in any of the forms yaml.v3 shortens to
// one: !!seq, a verbatim !<tag:yaml.org,2002:seq> or a %TAG handle for
// YAML's domain. pnpm 10's loader, js-yaml, refused !!seq, !!map,
// !!binary and an !!int or !!float it could not resolve on a key; it
// reads !!int 10 and !!merge <<, which are refused too, on the safe side.
// A merge key << is refused unless the file wrote it with no tag and no
// anchor (plainAt): yaml.v3 merges a << under the non-specific tag !,
// where js-yaml reads a plain key named <<, so pnpm read no catalog from
// a file whose catalog only that merge gave. The non-specific ! on any
// other key leaves its text, which both loaders read alike.
func keyTag(data []byte) (int, string) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	at := newCursor(data)
	for {
		var doc yaml.Node
		if dec.Decode(&doc) != nil {
			return 0, ""
		}
		if line, why := at.keys(&doc); line != 0 {
			return line, why
		}
	}
}

// keyed is a node of a walk and whether it is a mapping's key.
type keyed struct {
	n   *yaml.Node
	key bool
}

// keys is the line of the first key of doc keyRefused refuses, and why.
// The walk takes each node before the nodes it holds, and a key before its
// value, so the keys come in the file's order, which the cursor needs. An
// alias holds no nodes here: its anchor is walked where the file wrote it.
func (c *cursor) keys(doc *yaml.Node) (int, string) {
	stack := []keyed{{n: doc}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if why := c.keyRefused(it); why != "" {
			return it.n.Line, why
		}
		for i := len(it.n.Content) - 1; i >= 0; i-- {
			stack = append(stack, keyed{n: it.n.Content[i], key: it.n.Kind == yaml.MappingNode && i%2 == 0})
		}
	}
	return 0, ""
}

// keyRefused is why keyTag refuses it, "" when it does not: a scalar key
// under a tag other than !!str, or a merge key plainAt does not find
// written alone. yaml.v3 marks a node TaggedStyle for any tag but the
// non-specific !, which it resolves as no tag, so a merge key under !
// is told apart from a plain one only by the file's bytes.
func (c *cursor) keyRefused(it keyed) string {
	k := it.n
	switch {
	case !it.key || k.Kind != yaml.ScalarNode:
		return ""
	case k.Style&yaml.TaggedStyle != 0:
		if k.ShortTag() != "!!str" {
			return tagWhy
		}
	case k.Tag == "!!merge" && !c.plainAt(k.Line, k.Column):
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
