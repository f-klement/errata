package codeowners

import (
	"strings"
	"unicode/utf8"
)

// This file ports Ruby's File.fnmatch? as GitLab calls it to match a
// CODEOWNERS pattern, with FNM_PATHNAME and FNM_DOTMATCH and neither
// FNM_NOESCAPE, FNM_CASEFOLD nor FNM_EXTGLOB (PatternIndex::FNMATCH_FLAGS):
// fnmatch, fnmatch_helper and bracket of dir.c in Ruby 3.4, the Ruby
// GitLab runs (its .ruby-version, 3.4.13), function for function, so a
// reader can hold each line to its C. Ruby 3.3's are the same; Ruby's
// master takes a ] that opens a class as a member, as in []a], which 3.4
// reads as an empty class, so such a class matches nothing. A * or ? matches
// within one name, a leading **/ any run of names, a \ escapes the byte
// after it, and a class [...] takes ranges and ! or ^ for not. Braces are
// literal. A byte past the string is 0, as C's NUL ends it, which a file
// errata reads cannot hold (reader.go). The GitHub reading matches with
// it too, as gitignore's wildmatch matches the same globs alike but for
// classes, which make a GitHub line doubtful anyway (github.go).

// matcher matches patterns against paths within a budget of steps: each
// pass of a loop of the C costs one, and a match is false once the budget
// is spent, which the caller turns into an error.
type matcher struct {
	budget int64
}

// spend takes one step from the budget, and reports whether it is spent.
func (m *matcher) spend() bool {
	m.budget--
	return m.budget < 0
}

// spent reports whether a match ran out of budget.
func (m *matcher) spent() bool { return m.budget < 0 }

// at is the byte of s at i, or 0 past its end, as *p reads a C string.
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// isEnd is ISEND with FNM_PATHNAME: the end of the string or a /.
func isEnd(s string, i int) bool { return i >= len(s) || s[i] == '/' }

// unescape is UNESCAPE: past a \ when escapes are on, which they are.
func unescape(p string, i int) int {
	if at(p, i) == '\\' {
		return i + 1
	}
	return i
}

// charLen is rb_enc_mbclen in UTF-8: the bytes of the character at i.
func charLen(s string, i int) int {
	_, n := utf8.DecodeRuneInString(s[i:])
	return n
}

// codepoint is rb_enc_codepoint in UTF-8: the character at i.
func codepoint(s string, i int) rune {
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r
}

// fnmatch is dir.c's fnmatch with FNM_PATHNAME: the pattern p matched name
// by name against s, where a leading **/ of a name matches any run of
// names and the match retries from the next / of s on a failure after it.
func (m *matcher) fnmatch(p, s string) bool {
	c := cursor{m: m, p: p, s: s}
	ptmp, stmp := -1, -1
	for !m.spend() {
		if strings.HasPrefix(p[c.pi:], "**/") {
			for strings.HasPrefix(p[c.pi:], "**/") {
				c.pi += 3
			}
			ptmp, stmp = c.pi, c.si
		}
		if c.helper() {
			done, ok := c.nextName()
			if done {
				return ok
			}
			if ok {
				continue
			}
		}
		if ptmp < 0 {
			return false
		}
		var ok bool
		if stmp, ok = retryFrom(s, stmp); !ok {
			return false
		}
		c.pi, c.si = ptmp, stmp
	}
	return false
}

// retryFrom is the place past the next / of s from i, where a **/ retries,
// and false when s has no / left.
func retryFrom(s string, i int) (int, bool) {
	for i < len(s) && s[i] != '/' {
		i += charLen(s, i)
	}
	if i >= len(s) {
		return 0, false
	}
	return i + 1, true
}

// nextName follows a name that matched: s skips to its next /, and both
// step past their / when each has one (ok, not done), the match holds when
// both have ended (done and ok), and otherwise it fails (neither).
func (c *cursor) nextName() (done, ok bool) {
	for c.si < len(c.s) && c.s[c.si] != '/' {
		c.si += charLen(c.s, c.si)
	}
	if c.pi < len(c.p) && c.si < len(c.s) {
		c.pi++
		c.si++
		return false, true
	}
	if c.pi >= len(c.p) && c.si >= len(c.s) {
		return true, true
	}
	return false, false
}

// cursor is fnmatch_helper's state: the pattern and the string with their
// places, and the place of the last * and of the string it took, -1 for
// none.
type cursor struct {
	m          *matcher
	p, s       string
	pi, si     int
	ptmp, stmp int
}

// What one step of fnmatch_helper leads to: the next step, the failure
// that retries the last *, or the name's verdict.
const (
	stepNext = iota
	stepFailed
	stepMatch
	stepNoMatch
)

// helper is fnmatch_helper: one name of p from pi against one of s from si.
func (c *cursor) helper() bool {
	c.ptmp, c.stmp = -1, -1
	for !c.m.spend() {
		r := c.step()
		if r == stepFailed {
			r = c.failed()
		}
		if r != stepNext {
			return r == stepMatch
		}
	}
	return false
}

// step is one pass of fnmatch_helper's loop.
func (c *cursor) step() int {
	switch at(c.p, c.pi) {
	case '*':
		return c.star()
	case '?':
		return c.question()
	case '[':
		return c.class()
	}
	return c.ordinary()
}

// star is the case '*': a run of * matches the rest of the name when the
// pattern's name ends after it, and otherwise records where to retry.
func (c *cursor) star() int {
	for at(c.p, c.pi) == '*' {
		c.pi++
	}
	if u := unescape(c.p, c.pi); isEnd(c.p, u) {
		c.pi = u
		return stepMatch
	}
	if isEnd(c.s, c.si) {
		return stepNoMatch
	}
	c.ptmp, c.stmp = c.pi, c.si
	return stepNext
}

// question is the case '?': any one character of the name.
func (c *cursor) question() int {
	if isEnd(c.s, c.si) {
		return stepNoMatch
	}
	c.pi++
	c.si += charLen(c.s, c.si)
	return stepNext
}

// class is the case '[': a character the class takes, and a failure when
// it takes none or no ] closes it.
func (c *cursor) class() int {
	if isEnd(c.s, c.si) {
		return stepNoMatch
	}
	t, ok := bracket(c.p, c.pi+1, c.s, c.si)
	if !ok {
		return stepFailed
	}
	c.pi = t
	c.si += charLen(c.s, c.si)
	return stepNext
}

// ordinary is a character the pattern writes, or escapes, matched as it is.
func (c *cursor) ordinary() int {
	c.pi = unescape(c.p, c.pi)
	if isEnd(c.s, c.si) {
		if isEnd(c.p, c.pi) {
			return stepMatch
		}
		return stepNoMatch
	}
	if isEnd(c.p, c.pi) {
		return stepFailed
	}
	r := charLen(c.p, c.pi)
	if strings.HasPrefix(c.s[c.si:], c.p[c.pi:c.pi+r]) {
		c.pi += r
		c.si += r
		return stepNext
	}
	return stepFailed
}

// failed is the label failed: retry the last * one character further on,
// or fail the name when there is none.
func (c *cursor) failed() int {
	if c.ptmp < 0 {
		return stepNoMatch
	}
	c.pi = c.ptmp
	c.stmp += charLen(c.s, c.stmp)
	c.si = c.stmp
	return stepNext
}

// bracket is dir.c's bracket: whether the class after the [ at i takes the
// character of s at si, and the place past its ], false when it does not
// or no ] closes it.
func bracket(p string, i int, s string, si int) (int, bool) {
	if i >= len(p) {
		return 0, false
	}
	not := false
	if p[i] == '!' || p[i] == '^' {
		not = true
		i++
	}
	ok := false
	for at(p, i) != ']' {
		var took, closed bool
		if i, took, closed = member(p, i, s, si); !closed {
			return 0, false
		}
		ok = ok || took
	}
	if ok == not {
		return 0, false
	}
	return i + 1, true
}

// member reads one member of a class at i, a character or a range, and
// returns the place after it, whether it takes the character of s at si,
// and false for closed when the pattern ends inside it.
func member(p string, i int, s string, si int) (int, bool, bool) {
	t1 := unescape(p, i)
	if at(p, t1) == 0 {
		return 0, false, false
	}
	r1 := charLen(p, t1)
	i = t1 + r1
	if i >= len(p) {
		return 0, false, false
	}
	if p[i] != '-' || at(p, i+1) == ']' {
		return i, strings.HasPrefix(s[si:], p[t1:i]), true
	}
	t2 := unescape(p, i+1)
	if at(p, t2) == 0 {
		return 0, false, false
	}
	r2 := charLen(p, t2)
	if strings.HasPrefix(s[si:], p[t1:t1+r1]) || strings.HasPrefix(s[si:], p[t2:t2+r2]) {
		return t2 + r2, true, true
	}
	c := codepoint(s, si)
	return t2 + r2, codepoint(p, t1) <= c && c <= codepoint(p, t2), true
}
