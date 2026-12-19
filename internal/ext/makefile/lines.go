package makefile

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// logical is one line as make reads it before it decides what the line
// is: its physical lines joined, each backslash and newline between them
// kept, and the line of the file its first physical line is.
type logical struct {
	text string
	line int
}

// checkText refuses data make might read otherwise than the plugin, or
// errata would count lines in otherwise: not UTF-8, a byte order mark,
// which make reads as part of the first line, a NUL, and a CR that ends
// no line. make strips a CR before a LF and keeps any other, and errata
// counts a lone CR as a line end, so a lone CR would set the two counts
// apart.
func checkText(name string, data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("%s is not UTF-8", name)
	}
	text := string(data)
	if strings.HasPrefix(text, "\ufeff") {
		return fmt.Errorf("%s starts with a byte order mark, which make reads as part of the first line", name)
	}
	if i := strings.IndexByte(text, 0); i >= 0 {
		return fmt.Errorf("%s:%d: the line holds a NUL", name, strings.Count(text[:i], "\n")+1)
	}
	for i := strings.IndexByte(text, '\r'); i >= 0; i = nextCR(text, i) {
		if i+1 == len(text) || text[i+1] != '\n' {
			return fmt.Errorf("%s:%d: the line holds a CR that ends no line", name, strings.Count(text[:i], "\n")+1)
		}
	}
	return nil
}

// nextCR is the offset of the next CR in text after i, or -1.
func nextCR(text string, i int) int {
	j := strings.IndexByte(text[i+1:], '\r')
	if j < 0 {
		return -1
	}
	return i + 1 + j
}

// splitLogical splits text into logical lines, as GNU make's readline
// does: a physical line that ends in an odd count of backslashes goes on
// into the next, the last one into an empty line, and a CR before a LF is
// dropped.
func splitLogical(text string) []logical {
	phys := strings.Split(text, "\n")
	if phys[len(phys)-1] == "" {
		phys = phys[:len(phys)-1]
	}
	var out []logical
	for i := 0; i < len(phys); i++ {
		start := i
		cur := strings.TrimSuffix(phys[i], "\r")
		if !continued(cur) {
			out = append(out, logical{text: cur, line: start + 1})
			continue
		}
		var b strings.Builder
		b.WriteString(cur)
		for continued(cur) {
			b.WriteByte('\n')
			if i+1 == len(phys) {
				break
			}
			i++
			cur = strings.TrimSuffix(phys[i], "\r")
			b.WriteString(cur)
		}
		out = append(out, logical{text: b.String(), line: start + 1})
	}
	return out
}

// continued reports whether s ends in an odd count of backslashes.
func continued(s string) bool {
	n := len(s) - len(strings.TrimRight(s, "\\"))
	return n%2 == 1
}

// isBlank is make's ISBLANK: a space or a tab.
func isBlank(b byte) bool { return b == ' ' || b == '\t' }

// collapse is GNU make's collapse_continuations outside a recipe: each
// backslash and newline, with the blanks before the backslash and after
// the newline, becomes one space, and of the backslashes before a newline
// half are kept.
func collapse(s string) string {
	if !strings.Contains(s, "\n") {
		return s
	}
	var out []byte
	in := 0
	for {
		q := strings.IndexByte(s[in:], '\n')
		if q < 0 {
			break
		}
		q += in
		n := q - len(strings.TrimRight(s[:q], "\\"))
		out = append(out, s[in:q-(n+1)/2]...)
		in = q + 1
		for in < len(s) && isBlank(s[in]) {
			in++
		}
		for len(out) > 0 && isBlank(out[len(out)-1]) {
			out = out[:len(out)-1]
		}
		out = append(out, ' ')
	}
	return string(append(out, s[in:]...))
}

// bsdCollapse is BSD make's joining of a continued line: each backslash
// and newline, with the blanks after the newline, becomes one space, and
// the blanks before the backslash stay.
func bsdCollapse(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "\\\n")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteByte(' ')
		s = strings.TrimLeft(s[i+2:], " \t")
	}
}

// stop finds the first of the bytes of stops in s that no backslash
// quotes and no variable reference holds, as GNU make's find_map_unquote
// does with MAP_VARIABLE: a reference $( or ${ is passed over to its
// matching close, and $ and the byte after it too. Of a run of backslashes
// before a stop byte half are dropped: an odd run quotes it, and the
// search goes on. It returns s with those backslashes dropped and the
// offset of the stop byte in it, or -1.
func stop(s, stops string) (string, int) {
	var b strings.Builder
	done := 0
	for p := 0; p < len(s); {
		c := s[p]
		switch {
		case c == '$':
			p = skipReference(s, p)
			continue
		case !strings.ContainsRune(stops, rune(c)):
			p++
			continue
		}
		n := p - len(strings.TrimRight(s[:p], "\\"))
		b.WriteString(s[done : p-n])
		b.WriteString(s[p-n/2 : p])
		done = p
		if n%2 == 0 {
			at := b.Len()
			b.WriteString(s[p:])
			return b.String(), at
		}
		p++
	}
	if done == 0 {
		return s, -1
	}
	b.WriteString(s[done:])
	return b.String(), -1
}

// skipReference is the offset past the reference that starts at s[p], a
// $: past its matching close for $( and ${, counting only that kind of
// bracket, and past the byte after the $ otherwise.
func skipReference(s string, p int) int {
	if p+1 >= len(s) {
		return len(s)
	}
	open := s[p+1]
	p += 2
	if open != '(' && open != '{' {
		return p
	}
	return closeOf(s, p, open)
}

// closeOf is the offset past the bracket that closes open in s from p,
// counting only open's kind, or len(s) when none does.
func closeOf(s string, p int, open byte) int {
	closer := byte(')')
	if open == '{' {
		closer = '}'
	}
	depth := 1
	for ; p < len(s); p++ {
		switch s[p] {
		case open:
			depth++
		case closer:
			depth--
			if depth == 0 {
				return p + 1
			}
		}
	}
	return len(s)
}

// removeComment is s up to its first # that no backslash quotes and no
// reference holds, as GNU make's remove_comments.
func removeComment(s string) string {
	s, i := stop(s, "#")
	if i >= 0 {
		return s[:i]
	}
	return s
}

// firstWord is the first word of s after its blanks, and the rest after
// the blanks that follow the word.
func firstWord(s string) (string, string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}
