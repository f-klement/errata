package webserver

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// ctok is a token of a Caddyfile as Caddy's lexer and parser hold it:
// its text; the quote it was written in, < for a heredoc, 0 for none;
// the file and the line Caddy counts, which tell a token on a new line
// from one on the same; the import chain it came through; the snippet it
// was defined in; and the token a value reports.
type ctok struct {
	text    string
	quoted  rune
	file    string
	line    int
	imports string
	snippet string
	env     bool
	tok     token
}

// isOpen reports whether t opens a block: a { not written in quotes.
func (t ctok) isOpen() bool { return t.text == "{" && t.quoted == 0 }

// isClose reports whether t closes a block.
func (t ctok) isClose() bool { return t.text == "}" && t.quoted == 0 }

// lineBreaks is the line ends t's text holds, and two more for a heredoc.
func (t ctok) lineBreaks() int {
	n := strings.Count(t.text, "\n")
	if t.quoted == '<' {
		n += 2
	}
	return n
}

// onNewLine reports whether b stands on a later line than a, as Caddy's
// isNextOnNewLine tells: in another file or through another import, or
// past a's last line.
func onNewLine(a, b ctok) bool {
	if a.file != b.file || a.imports != b.imports {
		return true
	}
	return a.line+a.lineBreaks() < b.line
}

// caddyLexer reads one Caddyfile as Caddy 2.11's lexer does
// (caddyconfig/caddyfile/lexer.go): pos is the next byte, line the line
// Caddy counts, which a \ before a line end holds back, skipped the line
// ends it holds back, and phys the line errata counts.
type caddyLexer struct {
	file    wire.File
	pos     int
	line    int
	skipped int
	phys    int
	spans   [][2]int
}

// caddyTokens is the tokens of f.
func caddyTokens(f wire.File) ([]ctok, error) {
	if err := checkBytes(f, true); err != nil {
		return nil, err
	}
	spans, err := envSpans(f)
	if err != nil {
		return nil, err
	}
	l := &caddyLexer{file: f, line: 1, phys: 1, spans: spans}
	if bytes.HasPrefix(f.Data, []byte("\xef\xbb\xbf")) {
		l.pos = 3
	}
	var out []ctok
	for {
		t, ok, err := l.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, t)
	}
}

// envSpans is where f writes {$NAME} and {$NAME:default}, which Caddy
// replaces with the environment's value before it reads any token, found
// as its replaceEnvVars finds them. A span holding a blank, a quote, a
// backslash, a # , a { or a < could change where tokens end once
// replaced, so errata refuses it.
func envSpans(f wire.File) ([][2]int, error) {
	var out [][2]int
	data := f.Data
	for off := 0; ; {
		b := bytes.Index(data[off:], []byte("{$"))
		if b < 0 {
			return out, nil
		}
		b += off
		e := bytes.IndexByte(data[b+2:], '}')
		if e < 0 {
			return out, nil
		}
		e += b + 2
		if e == b+2 {
			off = e + 1
			continue
		}
		inner := string(data[b+2 : e])
		if strings.ContainsFunc(inner, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"`\\#{<", r) }) {
			return nil, fmt.Errorf("%s:%d: the placeholder %s holds a blank, a quote, a \\, a #, a { or a <, so errata cannot tell where its tokens end once Caddy replaces it", f.Path, lineOf(data, b), strconv.Quote(string(data[b:e+1])))
		}
		out = append(out, [2]int{b, e + 1})
		off = e + 1
	}
}

// emptyEnvMoves reports whether the placeholders that start at at, a
// token's start outside quotes, stand before a character that starts a
// quote, an escape, a comment or a heredoc, or a brace or a {} alone,
// and returns the placeholders and that character. An empty value, which
// an unset name without a default gives, leaves the character at the
// token's start, where Caddy reads it as syntax: {$E}"a b" is one quoted
// token when E is empty. The differential of #399 found it.
func (l *caddyLexer) emptyEnvMoves(at int) (string, byte, bool) {
	end := l.envRunEnd(at)
	data := l.file.Data
	if end == -1 || end == len(data) {
		return "", 0, false
	}
	return string(data[at:end]), data[end], syntaxAtStart(data[end:])
}

// envRunEnd is where the placeholders that start at at, one after another
// with nothing between, end, or -1 when none starts there.
func (l *caddyLexer) envRunEnd(at int) int {
	end := -1
	for _, sp := range l.spans {
		if sp[0] == at || sp[0] == end {
			end = sp[1]
		}
	}
	return end
}

// syntaxAtStart reports whether rest, not empty, starts with a character
// Caddy reads as syntax at a token's start: a quote, a \, a #, a <, or a
// brace or a {} with a blank or the end of the file after it. Caddy opens
// or closes a block at a brace alone, and refuses or joins a {} alone
// (parse.go of v2.11.9).
func syntaxAtStart(rest []byte) bool {
	switch {
	case strings.ContainsRune("\"`\\#<", rune(rest[0])):
		return true
	case bytes.HasPrefix(rest, []byte("{}")):
		return blankOrEnd(rest[2:])
	case rest[0] == '{' || rest[0] == '}':
		return blankOrEnd(rest[1:])
	}
	return false
}

// blankOrEnd reports whether rest is empty or starts with a character
// Caddy's lexer ends a token at: any rune unicode.IsSpace takes, such as
// a vertical tab or U+00A0, as its lexer.go reads them.
func blankOrEnd(rest []byte) bool {
	if len(rest) == 0 {
		return true
	}
	r, _ := utf8.DecodeRune(rest)
	return unicode.IsSpace(r)
}

// lineOf is the line, from 1, of byte off of data, counted by LF.
func lineOf(data []byte, off int) int { return bytes.Count(data[:off], []byte("\n")) + 1 }

// rune reads the next character, or reports the end of the file.
func (l *caddyLexer) rune() (rune, bool) {
	if l.pos >= len(l.file.Data) {
		return 0, false
	}
	r, n := utf8.DecodeRune(l.file.Data[l.pos:])
	l.pos += n
	if r == '\n' {
		l.phys++
	}
	return r, true
}

// next reads the next token, as the lexer's next does, or reports the end.
func (l *caddyLexer) next() (ctok, bool, error) {
	s := &lexRun{l: l, start: -1, escAt: -1}
	for {
		at := l.pos
		ch, ok := l.rune()
		var out *lexOut
		if !ok {
			out = s.end()
		} else {
			out = s.step(at, ch)
		}
		if out != nil {
			return out.t, out.ok, out.err
		}
	}
}

// lexOut is what next returns: a token, whether there was one, or an
// error.
type lexOut struct {
	t   ctok
	ok  bool
	err error
}

// lexRun is the state of one call of next: the token's text so far, the
// quote, heredoc, escape and comment it is in, a heredoc's marker with
// its match so far, and where the token starts.
type lexRun struct {
	l                                                             *caddyLexer
	val                                                           []rune
	comment, quoted, btQuoted, inHeredoc, heredocEscaped, escaped bool
	marker                                                        string
	prefix                                                        []int
	matched                                                       int
	tok                                                           ctok
	start, escAt                                                  int
}

// failed is a lexOut of an error at line of the lexer's file.
func (s *lexRun) failed(line int, format string, a ...any) *lexOut {
	return &lexOut{err: fmt.Errorf("%s:%d: "+format, append([]any{s.l.file.Path, line}, a...)...)}
}

// emit is the token read so far, written in quote q, 0 for none, its raw
// text the file's bytes from its start to the lexer's place.
func (s *lexRun) emit(q rune) *lexOut {
	l := s.l
	s.tok.text, s.tok.quoted = string(s.val), q
	raw := string(l.file.Data[s.start:l.pos])
	if q == 0 {
		raw = strings.TrimRightFunc(raw, unicode.IsSpace)
	}
	s.tok.tok.text, s.tok.tok.raw = s.tok.text, raw
	env := l.overlaps(s.start, l.pos)
	s.tok.env = env
	s.tok.tok.literal = !env && !hasPlaceholder(s.tok.text)
	s.tok.tok.spread = env && q == 0
	return &lexOut{t: s.tok, ok: true}
}

// emitBefore is the token read so far, ended by the character at at of
// width n, which the lexer has read past.
func (s *lexRun) emitBefore(at, n int) *lexOut {
	s.l.pos = at
	out := s.emit(0)
	s.l.pos = at + n
	return out
}

// end is what next returns at the end of the file: the token read so far,
// an error for a heredoc without its end, or no token.
func (s *lexRun) end() *lexOut {
	if len(s.val) == 0 {
		return &lexOut{}
	}
	if s.inHeredoc {
		return s.failed(s.tok.tok.line, "incomplete heredoc <<%s, expected ending marker %s", s.marker, s.marker)
	}
	return s.emit(0)
}

// step reads the character ch at at, and is what next returns when it
// ends a token, or nil.
func (s *lexRun) step(at int, ch rune) *lexOut {
	switch {
	case s.opening():
		return s.heredocOpen(at, ch)
	case s.inHeredoc:
		return s.heredocChar(ch)
	case s.startsEscape(ch):
		s.escaped = true
		if len(s.val) == 0 {
			s.escAt = at
		}
		return nil
	case s.quoted || s.btQuoted:
		return s.quotedChar(ch)
	case unicode.IsSpace(ch):
		return s.space(at, ch)
	}
	return s.plain(at, ch)
}

// opening reports whether the token so far starts a heredoc's opening
// marker, outside quotes and not escaped.
func (s *lexRun) opening() bool {
	return !s.quoted && !s.btQuoted && !s.inHeredoc && !s.heredocEscaped && len(s.val) > 1 && string(s.val[:2]) == "<<"
}

// startsEscape reports whether ch escapes the character after it.
func (s *lexRun) startsEscape(ch rune) bool {
	return !s.escaped && !s.btQuoted && ch == '\\'
}

// heredocOpen reads ch after <<: a blank ends the token, a line end ends
// the marker, and anything else is part of it.
func (s *lexRun) heredocOpen(at int, ch rune) *lexOut {
	switch ch {
	case ' ':
		return s.emitBefore(at, 1)
	case '\r':
		return nil
	case '\n':
		return s.beginHeredoc()
	}
	s.val = append(s.val, ch)
	return nil
}

// beginHeredoc takes the marker after << and starts the heredoc's text,
// or refuses a marker Caddy refuses.
func (s *lexRun) beginHeredoc() *lexOut {
	line := s.l.phys - 1
	if len(s.val) == 2 {
		return s.failed(line, "missing opening heredoc marker")
	}
	if string(s.val[:3]) == "<<<" {
		return s.failed(line, "too many '<' for heredoc")
	}
	s.marker = string(s.val[2:])
	if !heredocMarker(s.marker) {
		return s.failed(line, "heredoc marker must contain only alphanumeric characters, dashes and underscores; got %s", strconv.Quote(s.marker))
	}
	s.prefix = kmpPrefix(s.marker)
	s.inHeredoc = true
	s.l.skipped++
	s.val = nil
	return nil
}

// heredocChar reads ch of a heredoc's text, and ends the heredoc once its
// marker ends there.
func (s *lexRun) heredocChar(ch rune) *lexOut {
	s.val = append(s.val, ch)
	if ch == '\n' {
		s.l.skipped++
	}
	for s.matched > 0 && ch != rune(s.marker[s.matched]) {
		s.matched = s.prefix[s.matched-1]
	}
	if ch == rune(s.marker[s.matched]) {
		s.matched++
	}
	if s.matched < len(s.marker) {
		return nil
	}
	text, err := finalizeHeredoc(s.val, s.marker)
	if err != nil {
		return s.failed(s.tok.tok.line, "%w", err)
	}
	s.val = text
	s.l.line += s.l.skipped
	s.l.skipped = 0
	return s.emit('<')
}

// quotedChar reads ch inside double quotes or backticks.
func (s *lexRun) quotedChar(ch rune) *lexOut {
	if s.quoted && s.escaped {
		if ch != '"' {
			s.val = append(s.val, '\\')
		}
		s.escaped = false
	} else if s.closes(ch) {
		return s.emit(ch)
	}
	if ch == '\n' {
		s.l.line += 1 + s.l.skipped
		s.l.skipped = 0
	}
	s.val = append(s.val, ch)
	return nil
}

// closes reports whether ch ends the quote the token is in.
func (s *lexRun) closes(ch rune) bool {
	return s.quoted && ch == '"' || s.btQuoted && ch == '`'
}

// space reads the blank ch at at: a line end not escaped starts a new
// line and ends a comment, and a blank ends the token so far.
func (s *lexRun) space(at int, ch rune) *lexOut {
	if ch == '\r' {
		return nil
	}
	if ch == '\n' {
		s.lineEnd()
	}
	if len(s.val) > 0 {
		return s.emitBefore(at, utf8.RuneLen(ch))
	}
	return nil
}

// lineEnd counts a line end outside quotes: one escaped joins the next
// line to this one; one not escaped starts a new line.
func (s *lexRun) lineEnd() {
	if s.escaped {
		s.l.skipped++
		s.escaped = false
	} else {
		s.l.line += 1 + s.l.skipped
		s.l.skipped = 0
	}
	s.comment = false
}

// plain reads ch at at outside quotes and heredocs: a # starts a comment,
// a quote at the start opens one, and anything else is part of the token.
func (s *lexRun) plain(at int, ch rune) *lexOut {
	if ch == '#' && len(s.val) == 0 {
		s.comment = true
	}
	if s.comment {
		return nil
	}
	if out := s.envMoves(at); out != nil {
		return out
	}
	if len(s.val) == 0 && s.startToken(at, ch) {
		return nil
	}
	if s.escaped {
		s.unescape(ch)
	}
	s.val = append(s.val, ch)
	return nil
}

// envMoves is the error of placeholders that start a token at at, outside
// quotes and not escaped, before syntax an empty value moves to the
// token's start (emptyEnvMoves), or nil.
func (s *lexRun) envMoves(at int) *lexOut {
	if len(s.val) > 0 || s.escaped {
		return nil
	}
	env, next, ok := s.l.emptyEnvMoves(at)
	if !ok {
		return nil
	}
	return s.failed(s.l.phys, "%s starts a token before %s, which Caddy reads as syntax when the value is empty, so errata cannot tell where its tokens end", env, strconv.Quote(string(next)))
}

// startToken starts a token at at, or at its escape before it, and
// reports whether ch opens a quote, which is not part of its text.
func (s *lexRun) startToken(at int, ch rune) bool {
	s.tok = ctok{file: s.l.file.Path, line: s.l.line, tok: token{file: s.l.file.Path, line: s.l.phys}}
	s.start = at
	if s.escAt >= 0 {
		s.start = s.escAt
	}
	switch ch {
	case '"':
		s.quoted = true
		return true
	case '`':
		s.btQuoted = true
		return true
	}
	return false
}

// unescape ends an escape before ch outside quotes: before < it keeps a
// heredoc from opening, before anything else the \ stays.
func (s *lexRun) unescape(ch rune) {
	if ch == '<' {
		s.heredocEscaped = true
	} else {
		s.val = append(s.val, '\\')
	}
	s.escaped = false
}

// overlaps reports whether bytes from to to of the file hold part of an
// environment placeholder.
func (l *caddyLexer) overlaps(from, to int) bool {
	for _, s := range l.spans {
		if s[0] < to && from < s[1] {
			return true
		}
	}
	return false
}

// hasPlaceholder reports whether text holds a placeholder Caddy may
// replace when it runs, a { and the first } after it with a key between,
// as caddy.Replacer finds one.
func hasPlaceholder(text string) bool {
	for i := 0; i+2 < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		j := strings.IndexByte(text[i:], '}')
		if j < 0 {
			return false
		}
		if j > 1 {
			return true
		}
		i += j
	}
	return false
}

// heredocMarker reports whether m is a heredoc marker: letters, digits,
// _ and -.
func heredocMarker(m string) bool {
	if m == "" {
		return false
	}
	for i := range len(m) {
		c := m[i]
		if !isLetter(c) && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// kmpPrefix is the prefix table the lexer matches a heredoc's end with.
func kmpPrefix(m string) []int {
	p := make([]int, len(m))
	for i, k := 1, 0; i < len(m); i++ {
		for k > 0 && m[i] != m[k] {
			k = p[k-1]
		}
		if m[i] == m[k] {
			k++
		}
		p[i] = k
	}
	return p
}

// finalizeHeredoc is a heredoc's text: its lines without the whitespace
// before the closing marker, which each line must start with, and without
// its last line end.
func finalizeHeredoc(val []rune, marker string) ([]rune, error) {
	s := string(val)
	last := strings.LastIndex(s, "\n")
	lines := strings.Split(s[:last+1], "\n")
	pad := s[last+1 : len(s)-len(marker)]
	var out strings.Builder
	for _, line := range lines[:len(lines)-1] {
		if line == "" || line == "\r" {
			out.WriteString("\n")
			continue
		}
		if !strings.HasPrefix(line, pad) {
			return nil, fmt.Errorf("mismatched leading whitespace in heredoc <<%s, expected whitespace %s to match the closing marker", marker, strconv.Quote(pad))
		}
		out.WriteString(strings.ReplaceAll(line[len(pad):]+"\n", "\r", ""))
	}
	text := strings.TrimSuffix(out.String(), "\n")
	return []rune(text), nil
}
