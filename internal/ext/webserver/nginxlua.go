package webserver

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// The block of a *_by_lua_block directive is Lua, which lua-nginx-module
// reads with a lexer of its own in place of ngx_conf_read_token. This file
// ports that lexer from lua-nginx-module v0.10.31: the parse in
// ngx_http_lua_conf_lua_block_parse and the read of one token in
// ngx_http_lua_conf_read_lua_token (src/ngx_http_lua_directive.c), and the
// token rules of ngx_http_lua_lex (src/ngx_http_lua_lex.c), a DFA that
// util/gen-lexer-c generates from eight regular expressions.

// The tokens ngx_http_lua_lex finds, by the index of its expression: a {,
// a }, the opening of a long string and of a long comment, a closing long
// bracket, a line comment, and a string in double and in single quotes.
const (
	luaOpen = iota
	luaClose
	luaLongString
	luaLongComment
	luaCloseBracket
	luaLineComment
	luaDoubleQuoted
	luaSingleQuoted
)

// luaLex is the eight expressions of util/gen-lexer-c, in its order, each
// a group. The generated DFA takes the match that starts first and, of
// those starting there, the expression listed first (after --[ a [ ends
// the long comment's opening and drops the line comment), which is how
// Go's regexp chooses among alternatives.
var luaLex = regexp.MustCompile(`(\{)|(\})|(\[=*\[)|(--\[=*\[)|(\]=*\])|(--[^\n]*)|("(?:\\[^\n]|[^"\n\\])*")|('(?:\\[^\n]|[^'\n\\])*')`)

// luaBlock reads the Lua of the block whose { the lexer has just read, up
// to the } that closes it, as ngx_http_lua_conf_lua_block_parse does: each
// { the lexer finds opens a level and each } closes one, and the braces
// inside a string or a comment are no token. The block's Lua, without its
// closing }, is the argument the module receives, unless a token's read
// cut part of it out (luaToken): errata then gives no text for it, since
// the module's would not be the bytes between the braces. Each token
// moves past at least one byte, so a block holds fewer tokens than the
// file has bytes; more is a defect that would loop, and leaves the rule
// unknown.
func (l *ngxLexer) luaBlock() (token, error) {
	open, line := l.pos, l.line
	errLine, level, cut := line, 1, false
	for steps := 0; level > 0; steps++ {
		if steps > len(l.file.Data) {
			return token{}, fmt.Errorf("%s:%d: the Lua lexer made no progress", l.file.Path, l.line)
		}
		rc, passes, err := l.luaToken(errLine)
		if err != nil {
			return token{}, err
		}
		cut = cut || passes > 1
		switch rc {
		case luaOpen:
			errLine = l.line
			level++
		case luaClose:
			level--
		}
	}
	code := string(l.file.Data[open : l.pos-1])
	t := token{text: code, raw: code, file: l.file.Path, line: line, literal: !cut}
	if cut {
		t.unknown = luaCut
	}
	return t, nil
}

// luaCut says why errata gives no text for the Lua of a block the module
// cut part of.
const luaCut = "lua-nginx-module truncates the Lua of this block: one read of a token passed more than one stretch of its 4096 byte buffer without a brace, string or comment, and the module keeps only the last stretch, so errata cannot give the code nginx hands it"

// luaToken reads up to the end of the next token as
// ngx_http_lua_conf_read_lua_token does, through nginx's buffer of
// ngxBuffer bytes: errLine is the line an end of file inside the block is
// reported at. It also gives how often the read passed a stretch of the
// buffer without a token (luaPass). Each pass moves the stretch to the
// buffer's start, where the module's word now begins, so a second pass
// overwrites the first: the word, and the block's Lua with it, lose every
// stretch but the last.
func (l *ngxLexer) luaToken(errLine int) (int, int, error) {
	start, startLine := l.pos, l.line
	for passes := 0; ; passes++ {
		if err := l.luaRefill(start, startLine, errLine); err != nil {
			return 0, 0, err
		}
		m := luaLex.FindSubmatchIndex(l.file.Data[l.pos:l.last()])
		if m != nil {
			rc, err := l.luaMatch(m)
			return rc, passes, err
		}
		if err := l.luaPass(errLine); err != nil {
			return 0, 0, err
		}
		start = l.window
	}
}

// last is the end of what nginx's buffer holds: ngxBuffer bytes from
// where it starts, or the end of the file.
func (l *ngxLexer) last() int {
	return min(l.window+ngxBuffer, len(l.file.Data))
}

// luaRefill moves the buffer to start, as the Lua lexer does before each
// match once less than half the buffer is left to read and the file has
// more. The end of the file, or a token that fills the buffer, is an
// error.
func (l *ngxLexer) luaRefill(start, startLine, errLine int) error {
	last := l.last()
	if l.pos < last && (last-l.pos >= ngxBuffer/2 || last == len(l.file.Data)) {
		return nil
	}
	if last == len(l.file.Data) {
		return l.luaEOF(errLine)
	}
	if last-start == ngxBuffer {
		return l.luaTooLong(startLine)
	}
	l.window = start
	return nil
}

// luaPass passes over the rest of the buffer, which holds no token, as the
// Lua lexer does: it moves the buffer to where the read stands and reads
// on after those bytes. nginx counts no line end among them, so its lines
// run short after a long stretch of Lua without a token; errata counts
// them, to give each later value the line it is written on. The module
// also refuses a whole buffer without a token here, as too long; errata
// leaves that to the next luaRefill, which refuses it the same way.
func (l *ngxLexer) luaPass(errLine int) error {
	last := l.last()
	if last == len(l.file.Data) {
		return l.luaEOF(errLine)
	}
	l.window = l.pos
	l.skipTo(last)
	return nil
}

// luaMatch takes the token of m, a match of luaLex from the lexer's
// position, and reads past it; a long string or comment runs to its
// closing bracket.
func (l *ngxLexer) luaMatch(m []int) (int, error) {
	rc := 0
	for m[2*rc+2] < 0 {
		rc++
	}
	end := l.pos + m[1]
	if rc == luaLongString || rc == luaLongComment {
		l.skipTo(l.pos + m[0])
		var err error
		if end, err = l.luaLongEnd(rc, end); err != nil {
			return 0, err
		}
	}
	l.skipTo(end)
	return rc, nil
}

// luaLongEnd is the end of the long string or comment whose opening ends
// at end: past the first closing bracket of as many = within the buffer.
// The module looks no further, so one that does not close there is an
// error.
func (l *ngxLexer) luaLongEnd(rc, end int) (int, error) {
	opening := l.file.Data[l.pos:end]
	if rc == luaLongComment {
		opening = opening[2:]
	}
	closing := "]" + strings.Repeat("=", len(opening)-2) + "]"
	i := bytes.Index(l.file.Data[end:l.last()], []byte(closing))
	if i < 0 {
		return 0, fmt.Errorf("%s:%d: Lua code block missing the closing long bracket %q, the inlined Lua code may be too long", l.file.Path, l.line, closing)
	}
	return end + i + len(closing), nil
}

// skipTo moves the lexer to end, counting the line ends it passes.
func (l *ngxLexer) skipTo(end int) {
	l.line += bytes.Count(l.file.Data[l.pos:end], []byte{'\n'})
	l.pos = end
}

// luaEOF is the error of a file that ends inside a Lua block.
func (l *ngxLexer) luaEOF(line int) error {
	return fmt.Errorf("%s:%d: unexpected end of file, expecting terminating characters for lua code block", l.file.Path, line)
}

// luaTooLong is the error of a token longer than nginx's buffer.
func (l *ngxLexer) luaTooLong(line int) error {
	return fmt.Errorf("%s:%d: too long lua code block, probably missing terminating characters", l.file.Path, line)
}
