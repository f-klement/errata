package webserver

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// What ngx_conf_read_token returns: a directive that ends at ;, one that
// opens a block, the end of a block, and the end of the file.
const (
	ngxOK = iota
	ngxBlockStart
	ngxBlockDone
	ngxFileDone
)

// ngxBuffer is the size of the buffer nginx reads a configuration file
// through (NGX_CONF_BUFFER). A word, or a comment, that does not end
// within one buffer from its start is "too long parameter".
const ngxBuffer = 4096

// ngxLexer reads the words of one nginx file as ngx_conf_read_token does
// (src/core/ngx_conf_file.c, nginx 1.29): pos is the next byte, line the
// line nginx counts, by LF alone, and window where nginx's buffer starts.
type ngxLexer struct {
	file   wire.File
	pos    int
	line   int
	window int
}

// ngxScan is the state ngx_conf_read_token keeps while it reads one
// directive: the words so far, its flags, and where the current word
// starts, its raw text starts and the line it starts on.
type ngxScan struct {
	l                                                               *ngxLexer
	args                                                            []token
	needSpace, lastSpace, sharp, variable, quoted, sQuoted, dQuoted bool
	start, rawStart, startLine                                      int
}

// readToken reads the words of one directive and what ends it, or the
// error that stops nginx.
func (l *ngxLexer) readToken() (int, []token, error) {
	s := &ngxScan{l: l, lastSpace: true, start: l.pos, rawStart: l.pos, startLine: l.line}
	for {
		rc, done, err := s.step()
		if err != nil {
			return 0, nil, err
		}
		if done {
			return rc, s.args, nil
		}
	}
}

// step reads one byte, and says whether it ends the directive, with what.
func (s *ngxScan) step() (int, bool, error) {
	if s.l.pos >= len(s.l.file.Data) {
		return s.atEnd()
	}
	if err := s.refill(); err != nil {
		return 0, false, err
	}
	ch := s.next()
	if s.skips() {
		return 0, false, nil
	}
	if s.needSpace {
		return s.afterQuote(ch)
	}
	if s.lastSpace {
		return s.wordStart(ch)
	}
	return s.inWord(ch)
}

// atEnd is the end of the file: the end nginx expects between
// directives, and an error inside one.
func (s *ngxScan) atEnd() (int, bool, error) {
	if len(s.args) > 0 || !s.lastSpace {
		return 0, false, fmt.Errorf("%s:%d: unexpected end of file, expecting \";\" or \"}\"", s.l.file.Path, s.l.line)
	}
	return ngxFileDone, true, nil
}

// refill moves nginx's buffer on when the read reaches its end, which a
// word or comment that started a whole buffer before cannot survive.
func (s *ngxScan) refill() error {
	l := s.l
	if l.pos != l.window+ngxBuffer {
		return nil
	}
	if l.pos-s.start == ngxBuffer {
		return fmt.Errorf("%s:%d: too long parameter, nginx reads at most %d bytes of a word or a comment", l.file.Path, s.startLine, ngxBuffer)
	}
	l.window = s.start
	return nil
}

// next is the next byte, counting a line end, which ends a comment.
func (s *ngxScan) next() byte {
	l := s.l
	ch := l.file.Data[l.pos]
	l.pos++
	if ch == '\n' {
		l.line++
		s.sharp = false
	}
	return ch
}

// skips reports whether the byte just read is passed over: inside a
// comment, or the byte a backslash escapes.
func (s *ngxScan) skips() bool {
	if s.sharp {
		return true
	}
	if s.quoted {
		s.quoted = false
		return true
	}
	return false
}

// afterQuote reads the byte after a closing quote, which must be a blank,
// a ; a { or a ).
func (s *ngxScan) afterQuote(ch byte) (int, bool, error) {
	switch ch {
	case ' ', '\t', '\r', '\n':
		s.lastSpace, s.needSpace = true, false
		return 0, false, nil
	case ';':
		return ngxOK, true, nil
	case '{':
		return ngxBlockStart, true, nil
	case ')':
		s.lastSpace, s.needSpace = true, false
		return s.wordStart(ch)
	}
	return 0, false, fmt.Errorf("%s:%d: unexpected \"%c\"", s.l.file.Path, s.l.line, ch)
}

// wordStart reads a byte after blanks: more blanks, the end of the
// directive or of a block, a comment, or the start of a word.
func (s *ngxScan) wordStart(ch byte) (int, bool, error) {
	s.start, s.rawStart, s.startLine = s.l.pos-1, s.l.pos-1, s.l.line
	switch ch {
	case ' ', '\t', '\r', '\n':
		return 0, false, nil
	case ';', '{', '}':
		return s.endBare(ch)
	case '#':
		s.sharp = true
		return 0, false, nil
	}
	s.lastSpace = false
	s.opens(ch)
	return 0, false, nil
}

// endBare is a ; { or } after blanks: a directive needs a word before ;
// and {, and a } ends a block only after a directive's end.
func (s *ngxScan) endBare(ch byte) (int, bool, error) {
	if ch == '}' {
		if len(s.args) != 0 {
			return 0, false, fmt.Errorf("%s:%d: unexpected \"}\"", s.l.file.Path, s.l.line)
		}
		return ngxBlockDone, true, nil
	}
	if len(s.args) == 0 {
		return 0, false, fmt.Errorf("%s:%d: unexpected \"%c\"", s.l.file.Path, s.l.line, ch)
	}
	if ch == '{' {
		return ngxBlockStart, true, nil
	}
	return ngxOK, true, nil
}

// opens notes what the first byte of a word starts: an escape, a quoted
// word, whose text starts after its quote, or a variable.
func (s *ngxScan) opens(ch byte) {
	switch ch {
	case '\\':
		s.quoted = true
	case '"':
		s.start++
		s.dQuoted = true
	case '\'':
		s.start++
		s.sQuoted = true
	case '$':
		s.variable = true
	}
}

// inWord reads a byte inside a word, and ends the word at its closing
// quote or, unquoted, at a blank, a ; or a {.
func (s *ngxScan) inWord(ch byte) (int, bool, error) {
	if ch == '{' && s.variable {
		return 0, false, nil
	}
	s.variable = false
	switch ch {
	case '\\':
		s.quoted = true
		return 0, false, nil
	case '$':
		s.variable = true
		return 0, false, nil
	}
	rawEnd, found := s.closes(ch)
	if !found {
		return 0, false, nil
	}
	return s.endWord(ch, rawEnd)
}

// closes reports whether ch ends the word, and where its raw text ends:
// after a closing quote, or before the byte that ends an unquoted word.
func (s *ngxScan) closes(ch byte) (int, bool) {
	switch {
	case s.dQuoted:
		if ch == '"' {
			s.dQuoted, s.needSpace = false, true
			return s.l.pos, true
		}
	case s.sQuoted:
		if ch == '\'' {
			s.sQuoted, s.needSpace = false, true
			return s.l.pos, true
		}
	case strings.IndexByte(" \t\r\n;{", ch) >= 0:
		s.lastSpace = true
		return s.l.pos - 1, true
	}
	return s.l.pos - 1, false
}

// endWord adds the word that ends at ch, and ends the directive when ch
// is a ; or a {.
func (s *ngxScan) endWord(ch byte, rawEnd int) (int, bool, error) {
	l := s.l
	s.args = append(s.args, l.word(l.file.Data[s.start:l.pos-1], string(l.file.Data[s.rawStart:rawEnd]), s.startLine))
	switch ch {
	case ';':
		return ngxOK, true, nil
	case '{':
		return ngxBlockStart, true, nil
	}
	return 0, false, nil
}

// ngxEscapes are the bytes a backslash before them stands for in a word
// nginx copies out; a backslash before any other byte stays.
var ngxEscapes = map[byte]byte{'"': '"', '\'': '\'', '\\': '\\', 't': '\t', 'r': '\r', 'n': '\n'}

// word is the word nginx copies out of src: \", \' and \\ lose their \,
// and \t, \r and \n become the character; any other \ stays.
func (l *ngxLexer) word(src []byte, raw string, line int) token {
	text := ngxUnescape(src)
	return token{text: text, raw: raw, file: l.file.Path, line: line, literal: !ngxVariable(text)}
}

// ngxUnescape is src with each escape of ngxEscapes replaced.
func ngxUnescape(src []byte) string {
	var b strings.Builder
	for i := 0; i < len(src); i++ {
		if src[i] == '\\' && i+1 < len(src) {
			if c, ok := ngxEscapes[src[i+1]]; ok {
				b.WriteByte(c)
				i++
				continue
			}
		}
		b.WriteByte(src[i])
	}
	return b.String()
}

// ngxVariable reports whether text holds a variable nginx may expand: a $
// before a letter, a digit, _ or {.
func ngxVariable(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] == '$' && ngxVariableStart(text[i+1]) {
			return true
		}
	}
	return false
}

// ngxVariableStart reports whether c after a $ starts a variable.
func ngxVariableStart(c byte) bool {
	return isLetter(c) || c >= '0' && c <= '9' || c == '_' || c == '{'
}

// nginx reads the entry's file and every file it includes, relative to
// the entry's directory, nginx's conf_prefix.
func (r *reader) nginx() (*tree, error) {
	top := &node{hasBlock: true}
	if err := r.ngxFile(r.root, top, 0); err != nil {
		return nil, err
	}
	return &tree{top: top}, nil
}

// ngxFile reads f's directives into the block of parent, at include
// depth depth.
func (r *reader) ngxFile(f wire.File, parent *node, depth int) error {
	if err := checkBytes(f, false); err != nil {
		return err
	}
	l := &ngxLexer{file: f, line: 1}
	return r.ngxBlock(l, parent, depth, 0)
}

// ngxBlock reads directives into parent until the block or the file ends,
// as ngx_conf_parse does: a } ends a block and is refused at the top of a
// file, and the end of the file is refused inside a block.
func (r *reader) ngxBlock(l *ngxLexer, parent *node, depth, nesting int) error {
	for {
		rc, args, err := l.readToken()
		if err != nil {
			return err
		}
		if rc == ngxFileDone || rc == ngxBlockDone {
			return ngxEnd(l, rc, nesting)
		}
		if err := r.count.add(); err != nil {
			return err
		}
		if err := r.ngxDirective(l, args, rc, parent, depth, nesting); err != nil {
			return err
		}
	}
}

// ngxEnd is the error, if any, of a block or a file ending at nesting.
func ngxEnd(l *ngxLexer, rc, nesting int) error {
	switch {
	case rc == ngxFileDone && nesting > 0:
		return fmt.Errorf("%s:%d: unexpected end of file, expecting \"}\"", l.file.Path, l.line)
	case rc == ngxBlockDone && nesting == 0:
		return fmt.Errorf("%s:%d: unexpected \"}\"", l.file.Path, l.line)
	}
	return nil
}

// ngxDirective adds the directive of args to parent's block and reads its
// block, or reads the files an include names in its place.
func (r *reader) ngxDirective(l *ngxLexer, args []token, rc int, parent *node, depth, nesting int) error {
	n := &node{name: args[0], args: args[1:]}
	if args[0].text == "include" && args[0].literal {
		return r.ngxInclude(n, rc, parent, depth)
	}
	parent.block = append(parent.block, n)
	if rc != ngxBlockStart {
		return nil
	}
	if strings.HasSuffix(args[0].text, "_by_lua_block") {
		return ngxLua(l, n)
	}
	if nesting+1 > maxBlockDepth {
		return fmt.Errorf("%s: blocks nest deeper than %d, past which errata reads no block", args[0].at(), maxBlockDepth)
	}
	n.hasBlock = true
	return r.ngxBlock(l, n, depth, nesting+1)
}

// ngxLua reads the Lua block of n, a *_by_lua_block directive, as
// lua-nginx-module does (luaBlock). Its Lua is the directive's last
// argument, and its block is unread: a path that looks in it is unknown,
// and the rest of the file is read as without it.
func ngxLua(l *ngxLexer, n *node) error {
	code, err := l.luaBlock()
	if err != nil {
		return err
	}
	n.args = append(n.args, code)
	n.hasBlock = true
	n.unread = n.name.at() + ": the block of " + n.name.text + " is Lua, which errata does not read"
	return nil
}

// ngxIncludeForm refuses an include nginx refuses: one with a block or
// not one argument, and one past the depth errata reads.
func ngxIncludeForm(n *node, rc, depth int) error {
	switch {
	case rc == ngxBlockStart:
		return fmt.Errorf("%s: directive \"include\" has no opening \"{\"", n.name.at())
	case len(n.args) != 1:
		return fmt.Errorf("%s: invalid number of arguments in \"include\" directive", n.name.at())
	case depth+1 > maxDepth:
		return fmt.Errorf("%s: includes nest deeper than %d, past which errata reads no include", n.name.at(), maxDepth)
	}
	return nil
}

// ngxInclude reads the files an include names into parent's block, as
// ngx_conf_include does: one argument, no block, the path relative to the
// entry's directory. Files errata was not sent leave parent's block
// unread, which a path that looks in it finds.
func (r *reader) ngxInclude(n *node, rc int, parent *node, depth int) error {
	if err := ngxIncludeForm(n, rc, depth); err != nil {
		return err
	}
	files, err := r.included(n.name, n.args[0].text, path.Dir(r.root.Path))
	var u *unsent
	switch {
	case errors.As(err, &u):
		if parent.unread == "" {
			parent.unread = u.why
		}
		return nil
	case err != nil:
		return err
	}
	for _, f := range files {
		if err := r.ngxFile(f, parent, depth+1); err != nil {
			return err
		}
	}
	return nil
}
