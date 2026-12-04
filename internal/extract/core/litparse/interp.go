package litparse

import (
	"bytes"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// interpolated reads the code inside s, a string span of data, which
// starts at base in the file, for what it may change: PowerShell's
// "$($n++)", Ruby's "#{n += 1}", Python's f"{(n := 2)}" and JavaScript's
// `${n++}` change n where the string stands. A piece that holds an
// assignment, ++ or --, a call operator, a Source that runs, or one of the
// row's Setters or Items, may set any name, as a setter of its statement
// does; one that holds one of its Definers makes no name literal; and in a
// row with a Source an Exits word in it ends the run. The reader cannot
// tell which name such code changes, so it watches none: "$($v.Major)"
// changes nothing.
func (p *parser) interpolated(data []byte, base int, s core.Span) {
	for _, c := range p.lang.Code(data, s) {
		p.piece(data[c[0]:c[1]], base+c[0])
	}
}

// piece reads code, a piece of a string that starts at base in the file,
// token by token, and the strings inside it in turn. Code the tokenizer
// loses its place in refuses the file, since what it does is unknown, and
// so do pieces nested so deep that reading them would take more than
// twice the file's bytes: each string's pieces are read once for each
// string around it.
func (p *parser) piece(code []byte, base int) {
	if p.budget -= len(code); p.budget < 0 {
		p.fail(p.t.lost(base, "code nests in strings deeper than the reader reads"))
		return
	}
	lang := p.lang
	lang.Begin = "" // the piece is code, as PHP's "{$a}" is
	t := newTokenizer(p.t.file, lang, code, core.LineIndex(code))
	defer t.stop()
	var prev token
	for tok := t.token(); tok.kind != tEOF; {
		next := t.token()
		if tok.kind == tString {
			p.interpolated(code, base, tok.span)
		}
		p.inPiece(moved(tok, base), moved(prev, base), moved(next, base))
		prev, tok = tok, next
	}
	if p.syn.Symbols && charCloses(code) {
		p.setsAny()
	}
	if t.err != nil || !p.observed(code, lang) {
		p.fail(p.t.lost(base, "code the reader cannot read stands in a string here"))
	}
}

// observed reads code, a piece of a string, with a parser of its own as
// the file's own code is read, and notes each name that parser saw the
// code change, as L of Ruby's "#{L.push 'b'}" or Python's
// f"{L.append('b')}", as changed by the statement that holds the string,
// and every name of the file when that parser saw the code may set any.
// It reports false when that parser cannot read the code.
func (p *parser) observed(code []byte, lang core.Language) bool {
	q := newParser(p.t.file, lang, code, p.members)
	defer q.t.stop()
	q.inner = true
	for q.tok.kind != tEOF && q.err == nil {
		q.statement()
	}
	for name := range q.obs.taints {
		p.obs.taint(name, p.stmt)
	}
	p.every = p.every || q.every // "$(& ('Set-Ali'+'as') s sv)"
	return q.err == nil
}

// charCloses reports whether code, a piece of a string in a row with
// Symbols, ends in a ? that ends no name, or in ?\: Ruby reads the }
// after it as a character, ?}, and the piece goes on past where the walk
// closed it, as in "#{?}; x += 1}", so what it does is unknown.
func charCloses(code []byte) bool {
	c := bytes.TrimSuffix(code, []byte(`\`))
	n := len(c)
	return n > 0 && c[n-1] == '?' && (n == 1 || !identByte(c[n-2]))
}

// moved is t, a token of a piece, at its place in the file, base bytes on.
func moved(t token, base int) token {
	t.start += base
	t.end += base
	return t
}

// inPiece reads t, a token of a string's code, with prev and n the tokens
// of the piece before and after it, for what it may change.
func (p *parser) inPiece(t, prev, n token) {
	if p.pieceSets(t, prev, n) {
		p.setsAny()
	}
	if p.defines(t, prev) {
		p.every = true
	}
	if p.pieceExits(t, prev) {
		p.exited = p.stmt
	}
}

// pieceSets reports whether t, after prev and before n in a string's code,
// may set any name: an assignment, ++ or --, a call operator, a Source
// that runs, one of the row's Items, a string a word processes or one of
// its Setters.
func (p *parser) pieceSets(t, prev, n token) bool {
	w := p.t.text(t)
	mark := t.kind == tPunct && (assigns[w] || p.syn.Commands && w == "&")
	return mark || p.sourcesAt(t, prev, n, true) || p.commandOf(t, p.syn.Items) || p.processed(t, prev) ||
		slices.ContainsFunc(p.syn.Setters, func(s string) bool { return p.setter(t, prev, s) })
}

// pieceExits reports whether t, after prev in a string's code, is the
// first Exits word at the top of a row with a Source, where it ends the run.
func (p *parser) pieceExits(t, prev token) bool {
	top := p.syn.Source != "" && p.sc.body == bodyTop && p.exited == 0
	return top && p.exitWord(t) && !p.member(prev)
}

// processed reports whether t, prev standing before it, is a string a word
// glued before it processes in a Processed row, as Scala's foo"${x}", that
// holds code the reader does not read.
func (p *parser) processed(t, prev token) bool {
	glued := p.syn.Processed && t.kind == tString && t.glued && prev.kind == tIdent
	return glued && strings.Contains(p.src[t.start:t.end], "${")
}
