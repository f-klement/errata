package nix

import "strings"

// literal is the text of string s when it holds no interpolation, and
// whether it does not.
func (s *node) literal() (string, bool) {
	var b strings.Builder
	for _, pt := range s.parts {
		if pt.e != nil {
			return "", false
		}
		b.WriteString(pt.text)
	}
	return b.String(), true
}

// stripIndentation is the parts of an indented string after Nix's
// ParserState::stripIndentation: the least indent of its lines, counted in
// spaces, is cut from the start of each line, an interpolation or an
// escape ending a line's indent; a last line of spaces alone is dropped;
// and an empty run of text is dropped. Only literal text counts toward the
// least indent, and lines of blanks alone do not count.
func stripIndentation(parts []part) []part {
	c := &indentCut{least: leastIndent(parts), atStart: true}
	var out []part
	for i, pt := range parts {
		if pt.e != nil {
			c.atStart, c.dropped = false, 0
			out = append(out, pt)
			continue
		}
		b := c.cut(pt.text)
		if i == len(parts)-1 {
			b = dropSpacesLine(b)
		}
		if len(b) > 0 {
			out = append(out, part{text: string(b)})
		}
	}
	return out
}

// indentCut cuts the least indent from the lines of an indented string's
// text: atStart while a line's indent goes on, dropped the spaces of it
// seen so far.
type indentCut struct {
	least, dropped int
	atStart        bool
}

// cut is text with the indent cut from each of its lines.
func (c *indentCut) cut(text string) []byte {
	var b []byte
	for j := range len(text) {
		ch := text[j]
		switch {
		case !c.atStart:
			b = append(b, ch)
			c.atStart = ch == '\n'
		case ch == ' ':
			if c.dropped >= c.least {
				b = append(b, ch)
			}
			c.dropped++
		case ch == '\n':
			c.dropped = 0
			b = append(b, ch)
		default:
			c.atStart, c.dropped = false, 0
			b = append(b, ch)
		}
	}
	return b
}

// leastIndent is the least indent of the lines of an indented string's
// parts, in spaces, as stripIndentation counts it.
func leastIndent(parts []part) int {
	sc := &indentScan{atStart: true, least: 1000000}
	for _, pt := range parts {
		if pt.e != nil || !pt.ind {
			sc.lineGoesOn()
			continue
		}
		sc.scan(pt.text)
	}
	return sc.least
}

// indentScan counts the least indent of an indented string's lines: cur
// is the indent of the line read, while atStart says it goes on.
type indentScan struct {
	atStart    bool
	least, cur int
}

// lineGoesOn ends the indent of the line read, if it goes on, at text
// other than spaces, which makes its indent count toward the least.
func (sc *indentScan) lineGoesOn() {
	if sc.atStart {
		sc.atStart = false
		sc.least = min(sc.least, sc.cur)
	}
}

// scan reads text, a run of literal text, into the count.
func (sc *indentScan) scan(text string) {
	for j := range len(text) {
		c := text[j]
		switch {
		case !sc.atStart:
			if c == '\n' {
				sc.atStart, sc.cur = true, 0
			}
		case c == ' ':
			sc.cur++
		case c == '\n':
			sc.cur = 0
		default:
			sc.lineGoesOn()
		}
	}
}

// dropSpacesLine is b without its last line when that line holds spaces
// alone: the text after its last line end.
func dropSpacesLine(b []byte) []byte {
	i := strings.LastIndexByte(string(b), '\n')
	if i < 0 {
		return b
	}
	if strings.Trim(string(b[i+1:]), " ") == "" {
		return b[:i+1]
	}
	return b
}
