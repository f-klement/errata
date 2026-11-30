package dotenv

import (
	"strings"
	"unicode/utf8"
)

// Node's dotenv 16.6.1 (lib/main.js, parse) reads a file with one regular
// expression, LINE, run again and again over the whole text with the g and
// m flags:
//
//	(?:^|^)\s*(?:export\s+)?([\w.-]+)(?:\s*=\s*?|:\s+?)(\s*'(?:\\'|[^'])*'|
//	\s*"(?:\\"|[^"])*"|\s*`(?:\\`|[^`])*`|[^#\r\n]+)?\s*(?:#.*)?(?:$|$)
//
// Each match sets the key of its first group to its second, trimmed, its
// quotes taken off when it starts and ends with the same one, and \n and
// \r read as line ends when it starts with ". Vite 7.3.8 bundles dotenv
// 17.2.3, whose parse is the same. The text between two matches is skipped:
// dotenv reads no line there and says nothing. The plugin refuses a file
// whose skipped text holds anything but white space and comments, since a
// skipped line is one errata cannot vouch for.
//
// scanNode is that expression, run as a JavaScript engine runs it, by hand:
// a regular expression would scan to the end of the file for a quote that
// never closes at every line that opens one. At a line start the leading
// \s*, the export, the key and the separator each read one way, since
// matching less of any of them leaves a character the next part cannot
// start with. Once the separator matches, the line always matches, with
// the fewest spaces after the separator, so what is left to run in the
// engine's order is the value: each quoted alternative, the unquoted one
// and none.

// nodeMatch is one match of LINE: where it starts and ends, the key and
// its line, and the value group, "" when the group matched nothing.
type nodeMatch struct {
	start, end int
	key        string
	keyAt      int
	value      string
}

// scanNode is every match of LINE in text, in order. A skipped line that is
// not blank or a comment is refused.
func scanNode(text string, b *budget, ls *lines) ([]nodeMatch, error) {
	var out []nodeMatch
	from := 0 // the engine's lastIndex
	for p := 0; p <= len(text); {
		m, next, ok, err := nodeAttempt(text, p, b)
		if err != nil {
			return nil, err
		}
		if !ok {
			p = nextLineStart(text, next)
			continue
		}
		if err := skipped(text[from:m.start], from, ls, isJSSpace, "node's dotenv"); err != nil {
			return nil, err
		}
		out = append(out, m)
		from = m.end
		p = lineStartAtOrAfter(text, m.end)
	}
	if err := skipped(text[from:], from, ls, isJSSpace, "node's dotenv"); err != nil {
		return nil, err
	}
	return out, nil
}

// nextLineStart is the first line start after off: the offset after the
// next LF, or past the text.
func nextLineStart(text string, off int) int {
	if off >= len(text) {
		return len(text) + 1
	}
	return lineEnd(text, off) + 1
}

// lineStartAtOrAfter is the first line start at or after off.
func lineStartAtOrAfter(text string, off int) int {
	if off == 0 || off <= len(text) && text[off-1] == '\n' {
		return off
	}
	return nextLineStart(text, off)
}

// skipped refuses text the expression passed over, which starts at off,
// unless each of its lines is blank or a comment: white space to the
// loader's language, then a # or the line's end.
func skipped(text string, off int, ls *lines, isSpace func(rune) bool, loader string) error {
	for i := 0; i < len(text); {
		end := lineEnd(text, i)
		j := skipRunes(text[:end], i, isSpace)
		if j < end && text[j] != '#' {
			return errAt(ls.at(off+j), "%s skips this line, which it cannot read, and errata does not vouch for a file whose line is skipped", loader)
		}
		i = end + 1
	}
	return nil
}

// nodeAttempt runs LINE at the line start p. When it does not match, next
// is where the attempt read to: every line start before it reads the same
// key at the same place, and fails the same way.
func nodeAttempt(text string, p int, b *budget) (m nodeMatch, next int, ok bool, err error) {
	q := skipRunes(text, p, isJSSpace)
	if strings.HasPrefix(text[q:], "export") {
		if r, n := utf8.DecodeRuneInString(text[q+6:]); n > 0 && isJSSpace(r) {
			if m, ok, err = nodeFromKey(text, p, skipRunes(text, q+6, isJSSpace), b); ok || err != nil {
				return m, q, ok, err
			}
		}
	}
	m, ok, err = nodeFromKey(text, p, q, b)
	return m, q, ok, err
}

// nodeFromKey runs the rest of LINE from the key at k, for the match that
// starts at p.
func nodeFromKey(text string, p, k int, b *budget) (nodeMatch, bool, error) {
	end := k
	for end < len(text) && isNodeKey(text[end]) {
		end++
	}
	if end == k {
		return nodeMatch{}, false, nil
	}
	r, ok := nodeSeparator(text, end)
	if !ok {
		return nodeMatch{}, false, nil
	}
	value, matchEnd, err := nodeValue(text, r, "'\"`", isJSSpace, "#\n", b)
	if err != nil {
		return nodeMatch{}, false, err
	}
	return nodeMatch{start: p, end: matchEnd, key: text[k:end], keyAt: k, value: value}, true, nil
}

// nodeSeparator is where the value starts after the separator that follows
// the key ending at end, and whether one does: = after white space, with
// none after it (the lazy \s*?), or : and one white space character (the
// lazy \s+?).
func nodeSeparator(text string, end int) (int, bool) {
	if end < len(text) && text[end] == ':' {
		if r, n := utf8.DecodeRuneInString(text[end+1:]); n > 0 && isJSSpace(r) {
			return end + 1 + n, true
		}
		return 0, false
	}
	e := skipRunes(text, end, isJSSpace)
	if e < len(text) && text[e] == '=' {
		return e + 1, true
	}
	return 0, false
}

// nodeValue runs the value group at r and the rest of the expression after
// it, in the engine's order: each quoted alternative, \s* then a quote of
// quotes, its content and its closing quote; then the unquoted one, a run
// of bytes none of stops; then none. It returns the group's text and where
// the match ends. Ruby's LINE has the same shape, with its own quotes, white
// space and stops.
func nodeValue(text string, r int, quotes string, isSpace func(rune) bool, stops string, b *budget) (string, int, error) {
	s := skipRunes(text, r, isSpace)
	if s < len(text) && strings.IndexByte(quotes, text[s]) >= 0 {
		c, ok, err := closingQuote(text, s, isSpace, b)
		if err != nil {
			return "", 0, err
		}
		if ok {
			end, _ := tail(text, c+1, isSpace)
			return text[r : c+1], end, nil
		}
	}
	if r < len(text) && strings.IndexByte(stops, text[r]) < 0 {
		run := len(text)
		if i := strings.IndexAny(text[r:], stops); i >= 0 {
			run = r + i
		}
		end, _ := tail(text, run, isSpace)
		return text[r:run], end, nil
	}
	end, _ := tail(text, r, isSpace)
	return "", end, nil
}

// closingQuote is the quote that closes the one at s, in the order a
// backtracking engine tries them for '(?:\\'|[^'])*' and the tail of the
// expression after it. The content's greedy run takes \' as a pair, and so
// stops at the first quote no \ comes before; after that, each quote of a
// \' pair, from the last back, closes it in turn. The first whose tail
// matches is the one.
func closingQuote(text string, s int, isSpace func(rune) bool, b *budget) (int, bool, error) {
	q := text[s]
	e := s + 1
	for e < len(text) && (text[e] != q || text[e-1] == '\\') {
		e++
	}
	if err := b.spend(e - s); err != nil {
		return 0, false, err
	}
	if e < len(text) {
		if _, ok := tail(text, e+1, isSpace); ok {
			return e, true, nil
		}
	}
	if err := b.spend(e - s); err != nil {
		return 0, false, err
	}
	c, ok := lastClosing(text, s, e, isSpace)
	return c, ok, nil
}

// lastClosing is the last quote before e, after the opening one at s,
// whose tail matches, or false when none does.
func lastClosing(text string, s, e int, isSpace func(rune) bool) (int, bool) {
	for c := e - 1; c > s; c-- {
		if text[c] != text[s] {
			continue
		}
		if _, ok := tail(text, c+1, isSpace); ok {
			return c, true
		}
	}
	return 0, false
}

// tail runs \s*(?:#.*)?(?:$|$) at t, with m: it matches when white space
// reaches the end of the text, a #, whose comment runs to the end of its
// line, or else a LF, the last the white space holds. It returns where the
// match ends.
func tail(text string, t int, isSpace func(rune) bool) (int, bool) {
	u := skipRunes(text, t, isSpace)
	switch {
	case u == len(text):
		return u, true
	case text[u] == '#':
		return lineEnd(text, u), true
	}
	if i := strings.LastIndexByte(text[t:u], '\n'); i >= 0 {
		return t + i, true
	}
	return 0, false
}

// nodeValueOf is the value dotenv's parse gives a match's group: trimmed,
// its quotes taken off when it starts and ends with the same one, and, when
// it starts with ", each \n and \r read as a line end. written is the value
// with its quotes taken off and nothing read.
func nodeValueOf(group string) (value, written string) {
	v := strings.TrimFunc(group, isJSSpace)
	written = v
	if len(v) >= 2 && strings.IndexByte("'\"`", v[0]) >= 0 && v[len(v)-1] == v[0] {
		written = v[1 : len(v)-1]
	}
	value = written
	if strings.HasPrefix(v, `"`) {
		value = strings.ReplaceAll(strings.ReplaceAll(value, `\n`, "\n"), `\r`, "\r")
	}
	return value, written
}

// readNode is what node's dotenv holds once it parses text: the last value
// of each key, and with expand, each value as dotenv-expand 11.0.7 expands
// it after dotenv's config.
func readNode(text string, expand bool, b *budget) ([]binding, error) {
	k, err := parseNode(text, b)
	if err != nil || !expand {
		return k.all(), err
	}
	return expandNode(k, b)
}

// parseNode is what dotenv's parse returns for text, each binding literal.
func parseNode(text string, b *budget) (*keep, error) {
	ls := newLines(text)
	ms, err := scanNode(text, b, ls)
	if err != nil {
		return newKeep(), err
	}
	k := newKeep()
	for _, m := range ms {
		line := ls.at(m.keyAt)
		if m.key == "__proto__" {
			return newKeep(), errAt(line, "the key __proto__, which node's dotenv drops")
		}
		value, written := nodeValueOf(m.value)
		k.set(binding{key: m.key, line: line, text: value, written: written, literal: true})
	}
	return k, nil
}
