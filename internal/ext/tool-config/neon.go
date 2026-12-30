package toolconfig

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// parseNEON reads a NEON file, the format of PHPStan's and Nette's
// configuration, into a tree. No maintained Go parser of NEON exists, so
// this is a port of nette/neon v3.4.10's Lexer and Parser (src/Neon/Lexer.php
// and Parser.php), with the values of Node/LiteralNode.php and
// Node/StringNode.php: the same tokens, the same blocks by indentation and
// the same brackets, so a file is read as Nette reads it or not at all.
// testdata/oracle/nette-neon.json holds what Nette made of generated
// files, and TestNEONAgreesWithNette replays it.
//
// It refuses what Nette refuses, and besides: a multi-line string (”' or
// """ and a line end), a CR that ends no line (Nette drops it), a block or
// bracket that mixes items with keys and items without, and a key Nette or
// PHP makes a number. An entity, Foo(...), is one computed value. A scalar
// Nette reads as another value than its text, a boolean other than true
// and false, null, a number not written as a plain decimal integer, or a
// date, is marked computed.
func parseNEON(data []byte, budget int) (*node, error) {
	text, err := neonText(data)
	if err != nil {
		return nil, err
	}
	toks, err := neonLex(text)
	if err != nil {
		return nil, err
	}
	p := &neonParser{s: text, toks: toks, left: budget, entityAt: -1}
	return p.parse()
}

// neonText is the file as Nette's lexer reads it: a BOM dropped, as
// Neon::decodeFile and nette/di's NeonAdapter drop it, and CRLF made LF. A
// CR alone is refused: Nette drops it, where errata counts it as a line end.
func neonText(data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", errors.New("the file is not UTF-8")
	}
	s := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	if i := strings.IndexByte(s, '\r'); i >= 0 {
		return "", fmt.Errorf("line %d: a CR that ends no line, which Nette drops rather than ending a line", lineAt(s, i))
	}
	return s, nil
}

// The kinds of a NEON token. A punctuation token's kind is its byte:
// , : = [ ] { } ( ) or -.
const (
	kString  byte = 's'
	kLiteral byte = 'l'
	kComment byte = '#'
	kNewline byte = '\n'
	kSpace   byte = ' '
)

// neonTok is one token: its kind and its bytes in the text.
type neonTok struct {
	kind       byte
	start, end int
}

// neonLex cuts s into tokens as Lexer::tokenize does, trying at each byte
// the patterns of Lexer::Patterns in their order: string, literal,
// punctuation, comment, line end, blank.
func neonLex(s string) ([]neonTok, error) {
	var out []neonTok
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "'''\n") || strings.HasPrefix(s[i:], "\"\"\"\n") {
			return nil, fmt.Errorf("line %d: a multi-line string, which errata does not read", lineAt(s, i))
		}
		kind, end := neonNext(s, i)
		if end == i {
			return nil, fmt.Errorf("line %d: unexpected %s, which Nette refuses", lineAt(s, i), strconv.Quote(snippet(s[i:])))
		}
		out = append(out, neonTok{kind: kind, start: i, end: end})
		i = end
	}
	return out, nil
}

// lineAt is the line, from 1, of byte i of s.
func lineAt(s string, i int) int { return 1 + strings.Count(s[:i], "\n") }

// snippet is the start of s, to its line's end and at most 40 bytes, cut
// at a character, for a message.
func snippet(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	for len(s) > 40 || !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// neonNext is the kind and end of the token at byte i of s; end is i when
// no pattern matches there.
func neonNext(s string, i int) (byte, int) {
	if j := neonString(s, i); j > i {
		return kString, j
	}
	if j := literalEnd(s, i); j > i {
		return kLiteral, j
	}
	c := s[i]
	switch {
	case strings.IndexByte(",:=[]{}()-", c) >= 0:
		return c, i + 1
	case c == '#':
		return kComment, runOf(s, i, func(c byte) bool { return c != '\n' })
	case c == '\n':
		return kNewline, runOf(s, i, func(c byte) bool { return c == '\n' })
	case isBlank(c):
		return kSpace, runOf(s, i, isBlank)
	}
	return 0, i
}

// runOf is the end of the run of bytes from i that in takes.
func runOf(s string, i int, in func(byte) bool) int {
	for i < len(s) && in(s[i]) {
		i++
	}
	return i
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// neonString is the end of the one-line string at byte i, i when none
// starts there: '...' where ” is a quote, or "..." where a backslash
// takes any character but a line end. Neither holds a line end.
func neonString(s string, i int) int {
	switch s[i] {
	case '\'':
		return singleEnd(s, i)
	case '"':
		return doubleEnd(s, i)
	}
	return i
}

func singleEnd(s string, i int) int {
	for j := i + 1; j < len(s) && s[j] != '\n'; j++ {
		if s[j] != '\'' {
			continue
		}
		if j+1 < len(s) && s[j+1] == '\'' {
			j++
			continue
		}
		return j + 1
	}
	return i
}

func doubleEnd(s string, i int) int {
	for j := i + 1; j < len(s) && s[j] != '\n'; j++ {
		switch {
		case s[j] == '"':
			return j + 1
		case s[j] == '\\' && (j+1 == len(s) || s[j+1] == '\n'):
			return i
		case s[j] == '\\':
			j++
		}
	}
	return i
}

// The byte sets of Lexer::Patterns' literal, each the bytes a part of it
// may not be.
const (
	litFirstNot = "#\"',:=[]{}()\n\t `-" // its first character
	litSignNot  = "\"',=[]{}()\n\t "     // the character after a first : or -
	litRunNot   = ",:=]})(\n\t "         // a character of its body
	litColonNot = "\n\t ,]})"            // the character after a : of its body
	litBlankNot = "#,:=]})(\n\t "        // the character after blanks of its body
)

func notIn(set string, c byte) bool { return strings.IndexByte(set, c) < 0 }

// literalEnd is the end of the unquoted literal at byte i, i when none
// starts there. It starts with a character that is not punctuation, a
// quote or a blank, or with : or - not after a quote and followed by such a
// character; it goes on over characters that are not punctuation or blanks,
// over a : that a blank, a line end, a comma, a closer or the end does not
// follow, and over blanks that a character other than # or punctuation
// follows.
func literalEnd(s string, i int) int {
	j := literalStart(s, i)
	if j == i {
		return i
	}
	for {
		k := literalStep(s, j)
		if k == j {
			return j
		}
		j = k
	}
}

func literalStart(s string, i int) int {
	c := s[i]
	switch {
	case notIn(litFirstNot, c):
		return i + 1
	case c != ':' && c != '-', i > 0 && (s[i-1] == '"' || s[i-1] == '\''):
		return i
	case i+1 < len(s) && notIn(litSignNot, s[i+1]):
		return i + 2
	}
	return i
}

func literalStep(s string, j int) int {
	if j == len(s) {
		return j
	}
	switch c := s[j]; {
	case notIn(litRunNot, c):
		return runOf(s, j, func(c byte) bool { return notIn(litRunNot, c) })
	case c == ':' && j+1 < len(s) && notIn(litColonNot, s[j+1]):
		return j + 1
	case isBlank(c):
		k := runOf(s, j, isBlank)
		if k < len(s) && notIn(litBlankNot, s[k]) {
			return k + 1
		}
	}
	return j
}

// neonMaxDepth is Parser::MaxDepth: Nette refuses brackets and blocks
// nested deeper.
const neonMaxDepth = 500

var errNEONBudget = errors.New("the file builds more nodes than its max_bytes allows")

// neonParser is Parser over the tokens of s.
type neonParser struct {
	s     string
	toks  []neonTok
	pos   int
	depth int
	left  int // the nodes the file may still build
	// entityAt is the first token of the last entity read, which no key
	// may be.
	entityAt int
}

func (p *neonParser) spend() error {
	if p.left--; p.left < 0 {
		return errNEONBudget
	}
	return nil
}

// enter is Parser::enter: one level deeper.
func (p *neonParser) enter() error {
	if p.depth++; p.depth > neonMaxDepth {
		return p.fail("brackets or blocks nested deeper than Nette reads")
	}
	return nil
}

// skip passes over comments and blanks, as TokenStream::isNext does.
func (p *neonParser) skip() {
	for p.pos < len(p.toks) && (p.toks[p.pos].kind == kComment || p.toks[p.pos].kind == kSpace) {
		p.pos++
	}
}

// isNext is TokenStream::isNext: whether a token is next past comments and
// blanks, one of kinds when any are given.
func (p *neonParser) isNext(kinds ...byte) bool {
	p.skip()
	if p.pos == len(p.toks) {
		return false
	}
	return len(kinds) == 0 || strings.IndexByte(string(kinds), p.toks[p.pos].kind) >= 0
}

// consume is TokenStream::consume of one of kinds.
func (p *neonParser) consume(kinds ...byte) bool {
	if p.isNext(kinds...) {
		p.pos++
		return true
	}
	return false
}

func (p *neonParser) newlines() {
	for p.consume(kNewline) {
	}
}

// text is the bytes of token i.
func (p *neonParser) text(i int) string { return p.s[p.toks[i].start:p.toks[i].end] }

// line is the line token i starts on, or the last line past the end.
func (p *neonParser) line(i int) int {
	if i < len(p.toks) {
		return lineAt(p.s, p.toks[i].start)
	}
	return lineAt(p.s, len(p.s))
}

// indentation is TokenStream::getIndentation: the blanks that start the
// line of token i, when token i is the first of its line.
func (p *neonParser) indentation(i int) string {
	if i >= 1 && p.toks[i-1].kind == kSpace && (i < 2 || p.toks[i-2].kind == kNewline) {
		return p.text(i - 1)
	}
	return ""
}

func (p *neonParser) fail(msg string) error {
	return fmt.Errorf("line %d: %s", p.line(p.pos), msg)
}

// unexpected is the error of the token next, which Nette refuses there.
func (p *neonParser) unexpected() error {
	p.skip()
	if p.pos == len(p.toks) {
		return p.fail("unexpected end, which Nette refuses")
	}
	return p.fail(fmt.Sprintf("unexpected %s, which Nette refuses", strconv.Quote(snippet(p.text(p.pos)))))
}

func (p *neonParser) parse() (*node, error) {
	p.newlines()
	n, err := p.block(p.indentation(p.pos), false)
	if err != nil {
		return nil, err
	}
	p.newlines()
	if p.isNext() {
		return nil, p.unexpected()
	}
	if n.shape == scalar && n.null {
		return newTable(n.line), nil // a file of blanks and comments alone
	}
	return n, nil
}

// neonBlock is a block being read: its indentation, and its node, nil until
// its first item.
type neonBlock struct {
	indent string
	out    *node
}

// neonItem is the head of one item of a block: its key, if it has one, and
// the line it starts on.
type neonItem struct {
	key   string
	keyed bool
	line  int
}

// block is Parser::parseBlock: the items at indent, or the single value the
// block is when its first item is neither - nor a key.
func (p *neonParser) block(indent string, onlyBullets bool) (*node, error) {
	depth := p.depth
	defer func() { p.depth = depth }()
	b := &neonBlock{indent: indent}
	for {
		n, done, err := p.blockItem(b, onlyBullets)
		if err != nil || done {
			return n, err
		}
	}
}

// blockItem reads one item of b; done is true, with b's value, when the
// block ends.
func (p *neonParser) blockItem(b *neonBlock, onlyBullets bool) (*node, bool, error) {
	it, n, done, err := p.itemHead(b, onlyBullets)
	if err != nil || done {
		return n, true, err
	}
	if err := p.addItem(b, it); err != nil {
		return nil, true, err
	}
	v, closed, err := p.itemValue(b, it)
	if err != nil {
		return nil, true, err
	}
	b.put(it, v)
	if closed {
		return b.out, true, nil
	}
	return p.blockNext(b)
}

// itemHead reads the start of an item: a -, or a value and the : or = that
// makes it a key. done is true when the block ends there, with its value n.
func (p *neonParser) itemHead(b *neonBlock, onlyBullets bool) (neonItem, *node, bool, error) {
	p.skip()
	it := neonItem{line: p.line(p.pos)}
	if p.consume('-') {
		return it, nil, false, nil
	}
	if !p.isNext() || onlyBullets {
		if b.out != nil {
			return it, b.out, true, nil
		}
		return it, nullAt(it.line), true, nil
	}
	start := p.pos
	v, err := p.value()
	if err != nil {
		return it, nil, true, err
	}
	if p.consume(':', '=') {
		it.keyed = true
		return it, nil, false, p.blockKey(b, &it, start, v)
	}
	if b.out != nil {
		return it, nil, true, p.unexpected()
	}
	return it, v, true, nil
}

// blockKey sets it's key from the value v at token start, refusing a key
// errata does not read and one b already holds, which Nette refuses.
func (p *neonParser) blockKey(b *neonBlock, it *neonItem, start int, v *node) error {
	key, ok := p.key(start, v)
	if !ok {
		return p.keyError(start)
	}
	if b.out != nil && b.out.field[key] != nil {
		return dupKey(it.line, key)
	}
	it.key = key
	return nil
}

func dupKey(line int, key string) error {
	return fmt.Errorf("line %d: the key %s twice in one mapping, which Nette refuses", line, strconv.Quote(key))
}

// addItem makes b's node at its first item, which also takes Nette one
// level deeper, and refuses an item of the other form than the first.
func (p *neonParser) addItem(b *neonBlock, it neonItem) error {
	if err := p.spend(); err != nil {
		return err
	}
	if b.out == nil {
		if it.keyed {
			b.out = newTable(it.line)
		} else {
			b.out = &node{shape: list, line: it.line}
		}
		return p.enter()
	}
	if (b.out.shape == table) != it.keyed {
		return fmt.Errorf("line %d: a block that mixes - items with keys, which errata does not read", it.line)
	}
	return nil
}

// put adds the item it with its value v to b.
func (b *neonBlock) put(it neonItem, v *node) {
	if it.keyed {
		b.out.set(it.key, v)
		return
	}
	b.out.items = append(b.out.items, v)
}

// itemValue reads the value of the item it, after its - or key. closed is
// true when the line after ends b.
func (p *neonParser) itemValue(b *neonBlock, it neonItem) (*node, bool, error) {
	switch {
	case p.consume(kNewline):
		return p.valueBelow(b, it)
	case !it.keyed:
		v, err := p.dashBlock(b.indent)
		return v, false, err
	case !p.isNext():
		return nullAt(it.line), false, nil
	}
	v, err := p.value()
	if err == nil && p.isNext() && !p.isNext(kNewline) {
		err = p.unexpected()
	}
	return v, false, err
}

// valueBelow is the value of an item whose line ends after its - or key:
// the block indented below it, the - items at its own indentation after a
// key, or null.
func (p *neonParser) valueBelow(b *neonBlock, it neonItem) (*node, bool, error) {
	p.newlines()
	next := p.indentation(p.pos)
	switch {
	case !p.isNext():
	case !samePrefix(next, b.indent):
		return nil, false, p.fail("indentation that mixes tabs and spaces with the block's, which Nette refuses")
	case len(next) > len(b.indent):
		v, err := p.block(next, false)
		return v, false, err
	case len(next) < len(b.indent):
		return nullAt(it.line), true, nil
	case it.keyed && p.isNext('-'):
		v, err := p.block(b.indent, true)
		return v, false, err
	}
	return nullAt(it.line), false, nil
}

// blockNext reads to the next item of b; done is true, with b's node, when
// b ends before it.
func (p *neonParser) blockNext(b *neonBlock) (*node, bool, error) {
	p.newlines()
	if !p.isNext() {
		return b.out, true, nil
	}
	next := p.indentation(p.pos)
	switch {
	case !samePrefix(next, b.indent):
		return nil, true, p.fail("indentation that mixes tabs and spaces with the block's, which Nette refuses")
	case len(next) > len(b.indent):
		return nil, true, p.fail("a line indented deeper than the block it is in, which Nette refuses")
	case len(next) < len(b.indent):
		return b.out, true, nil
	}
	return nil, false, nil
}

// samePrefix reports whether a and b agree as far as the shorter goes, as
// Parser compares two indentations.
func samePrefix(a, b string) bool {
	n := min(len(a), len(b))
	return a[:n] == b[:n]
}

// dashBlock is Parser::parseDashBlock: the block a - opens on its own line,
// indented by two spaces when the next line's indentation goes on with a
// space, and by a tab otherwise.
func (p *neonParser) dashBlock(indent string) (*node, error) {
	if i := p.nextLine(); i >= 0 && strings.HasPrefix(p.indentation(i), indent+" ") {
		return p.block(indent+"  ", false)
	}
	return p.block(indent+"\t", false)
}

// nextLine is Parser::findNextLine: the first token of the next line
// outside brackets that is not blank or a comment, -1 when none is.
func (p *neonParser) nextLine() int {
	i, depth := p.pos, 0
	for ; i < len(p.toks) && (p.toks[i].kind != kNewline || depth > 0); i++ {
		depth += bracketStep(p.toks[i].kind)
	}
	for i < len(p.toks) && strings.IndexByte("\n #", p.toks[i].kind) >= 0 {
		i++
	}
	if i == len(p.toks) {
		return -1
	}
	return i
}

// bracketStep is what a token of kind k adds to the depth of brackets.
func bracketStep(k byte) int {
	switch k {
	case '[', '{', '(':
		return 1
	case ']', '}', ')':
		return -1
	}
	return 0
}

func nullAt(line int) *node {
	return &node{shape: scalar, line: line, null: true, computed: true}
}

// value is Parser::parseValue: a string, a literal or brackets, and an
// entity when ( follows.
func (p *neonParser) value() (*node, error) {
	if err := p.spend(); err != nil {
		return nil, err
	}
	p.skip()
	start := p.pos
	var n *node
	var err error
	switch {
	case p.consume(kString):
		n, err = p.str(start)
	case p.consume(kLiteral):
		n = neonScalar(p.text(start), p.line(start))
		err = neonBigNumber(p.text(start), p.line(start))
	case p.isNext('[', '(', '{'):
		n, err = p.braces()
	default:
		err = p.unexpected()
	}
	if err == nil && p.isNext('(') {
		n, err = p.entity(start)
	}
	return n, err
}

// str is the string of token i, decoded as StringNode::parse decodes it.
func (p *neonParser) str(i int) (*node, error) {
	raw := p.text(i)
	body := raw[1 : len(raw)-1]
	if raw[0] == '\'' {
		return &node{shape: scalar, line: p.line(i), text: strings.ReplaceAll(body, "''", "'")}, nil
	}
	s, err := neonUnescape(body)
	if err != nil {
		return nil, fmt.Errorf("line %d: %w", p.line(i), err)
	}
	return &node{shape: scalar, line: p.line(i), text: s}, nil
}

// entity is Parser::parseEntity from the value at token start: its
// arguments in parentheses, and any literals chained after them, each with
// arguments of its own. Nette makes it an object, so it is one computed
// value, its text as written.
func (p *neonParser) entity(start int) (*node, error) {
	for {
		if _, err := p.braces(); err != nil {
			return nil, err
		}
		end := p.toks[p.pos-1].end
		if p.consume(kLiteral) {
			end = p.toks[p.pos-1].end
			if p.isNext('(') {
				continue
			}
		}
		p.entityAt = start
		return &node{shape: scalar, line: p.line(start), text: p.s[p.toks[start].start:end], computed: true}, nil
	}
}

// neonInline is a bracket being read: its keys and items in order.
type neonInline struct {
	keys  []string
	keyed int
	items []*node
	seen  map[string]bool
}

// neonClosers are the closers of the brackets.
var neonClosers = map[byte]byte{'[': ']', '{': '}', '(': ')'}

// braces is Parser::parseBraces: [...], {...} or (...), over any number of
// lines, of items, key: items and key = items, separated by commas or line
// ends.
func (p *neonParser) braces() (*node, error) {
	depth := p.depth
	defer func() { p.depth = depth }()
	if err := p.enter(); err != nil {
		return nil, err
	}
	open := p.pos
	closer := neonClosers[p.toks[open].kind]
	p.pos++
	b := &neonInline{seen: map[string]bool{}}
	for {
		p.newlines()
		if p.consume(closer) {
			return b.node(p.line(open), closer == '}')
		}
		if err := p.inlineItem(b, closer); err != nil {
			return nil, err
		}
		old := p.pos
		p.newlines()
		p.consume(',')
		if old == p.pos && !p.isNext(closer) {
			return nil, p.unexpected()
		}
	}
}

// inlineItem reads one item of a bracket that closer closes.
func (p *neonParser) inlineItem(b *neonInline, closer byte) error {
	p.skip()
	start := p.pos
	v, err := p.value()
	if err != nil {
		return err
	}
	if !p.consume(':', '=') {
		b.items, b.keys = append(b.items, v), append(b.keys, "")
		return nil
	}
	key, ok := p.key(start, v)
	switch {
	case !ok:
		return p.keyError(start)
	case b.seen[key]:
		return dupKey(p.line(start), key)
	}
	b.seen[key] = true
	if p.isNext(kNewline, ',', closer) {
		v = nullAt(p.line(start))
	} else if v, err = p.value(); err != nil {
		return err
	}
	b.items, b.keys, b.keyed = append(b.items, v), append(b.keys, key), b.keyed+1
	return nil
}

// node is the list or mapping of a bracket's items: a list when none has a
// key, a mapping when all have; an empty {} is a mapping.
func (b *neonInline) node(line int, braces bool) (*node, error) {
	switch {
	case b.keyed == 0 && (len(b.items) > 0 || !braces):
		return &node{shape: list, line: line, items: b.items}, nil
	case b.keyed != len(b.items):
		return nil, fmt.Errorf("line %d: a bracket that mixes items with keys and items without, which errata does not read", line)
	}
	out := newTable(line)
	for i, k := range b.keys {
		out.set(k, b.items[i])
	}
	return out, nil
}

// key is the key the value v at token start makes, ok false when it makes
// none errata reads. Nette refuses brackets and entities as keys; it makes
// a literal key that is a number a number (LiteralNode::parse with isKey),
// and PHP a string key that is a decimal integer an integer, which Nette's
// merge then treats as a list item's.
func (p *neonParser) key(start int, v *node) (string, bool) {
	if p.entityAt == start {
		return "", false
	}
	switch p.toks[start].kind {
	case kString:
		return v.text, !intKey.MatchString(v.text)
	case kLiteral:
		raw := p.text(start)
		return raw, !phpNumeric.MatchString(raw) && !neonBased.MatchString(raw)
	}
	return "", false
}

func (p *neonParser) keyError(start int) error {
	return fmt.Errorf("line %d: a key that is not text, or that Nette or PHP makes a number, which errata does not read", p.line(start))
}

var (
	// intKey is a string PHP keeps as an integer key of an array.
	intKey = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)
	// phpNumeric is what PHP 8's is_numeric takes, which LiteralNode::parse
	// makes a number.
	phpNumeric = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)
	// neonBased is LiteralNode's PatternHex, PatternOctal and PatternBinary.
	neonBased = regexp.MustCompile(`^(0x[0-9a-fA-F]+|0o[0-7]+|0b[01]+)$`)
	// neonDate is LiteralNode's PatternDatetime.
	neonDate = regexp.MustCompile(`^[0-9]{4}-[0-9][0-9]?-[0-9][0-9]?(([Tt]| +)[0-9][0-9]?:[0-9]{2}:[0-9]{2}(\.[0-9]*)? *(Z|[-+][0-9][0-9]?(:?[0-9]{2})?)?)?$`)
)

// neonSimple are LiteralNode's SimpleTypes: true for a boolean, false for
// null.
var neonSimple = map[string]bool{
	"true": true, "True": true, "TRUE": true, "yes": true, "Yes": true, "YES": true,
	"false": true, "False": true, "FALSE": true, "no": true, "No": true, "NO": true,
	"null": false, "Null": false, "NULL": false,
}

// neonScalar is the value of a literal as LiteralNode::parse reads it:
// literal when Nette's value is its text, true or false, or the decimal
// integer it writes, and computed otherwise.
func neonScalar(raw string, line int) *node {
	out := &node{shape: scalar, line: line, text: raw}
	isBool, simple := neonSimple[raw]
	switch {
	case simple && !isBool:
		out.null, out.computed = true, true
	case simple:
		out.computed = raw != "true" && raw != "false"
	case phpNumeric.MatchString(raw):
		out.computed = !canonicalInt.MatchString(raw)
	default:
		out.computed = neonBased.MatchString(raw) || neonDate.MatchString(raw)
	}
	return out
}

// neonBigNumber refuses a hex, octal or binary number of 16 digits or
// more. LiteralNode converts one with base_convert below 16 digits and
// past that only with PHP's bcmath extension: nette/neon 3.4.10 failed
// "The number '8000000000000000' is too large, enable 'bcmath' extension"
// without it. Whether PHPStan's PHP has bcmath errata does not see.
func neonBigNumber(raw string, line int) error {
	if neonBased.MatchString(raw) && len(raw)-2 >= 16 {
		return fmt.Errorf("line %d: the number %s has 16 digits or more, which Nette reads only when PHP has the bcmath extension", line, raw)
	}
	return nil
}

// neonEscapes are StringNode's EscapeSequences.
var neonEscapes = map[byte]string{'t': "\t", 'n': "\n", 'r': "\r", 'f': "\f", 'b': "\b", '"': `"`, '\\': `\`, '/': "/", '_': "\u00a0"}

// neonUnescape is the text of a "..." string's body, its escapes read as
// StringNode::parse reads them: those of neonEscapes, and \u with four hex
// digits, a pair of them for a character past U+FFFF. Nette refuses any
// other escape, and a surrogate alone.
func neonUnescape(body string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		s, n, err := neonEscape(body[i+1:])
		if err != nil {
			return "", err
		}
		b.WriteString(s)
		i += n
	}
	return b.String(), nil
}

// neonEscape is what the escape at the start of s, after its backslash,
// stands for, and how many bytes of s it takes.
func neonEscape(s string) (string, int, error) {
	if r, ok := neonEscapes[s[0]]; ok {
		return r, 1, nil
	}
	if s[0] == 'u' {
		if r, n := utf16Escape(s); n > 0 {
			return string(r), n, nil
		}
	}
	_, size := utf8.DecodeRuneInString(s)
	return "", 0, fmt.Errorf("the escape \\%s, which Nette refuses", s[:size])
}

// utf16Escape is the character of the \u escape at the start of s, after
// its backslash, and how many bytes it takes, 0 for none Nette reads.
func utf16Escape(s string) (rune, int) {
	r, ok := hex4(s, 1)
	switch {
	case !ok:
		return 0, 0
	case r >= 0xd800 && r <= 0xdfff:
		return surrogatePair(s, r)
	}
	return r, 5
}

// surrogatePair is the character of a \u escape that holds the surrogate
// hi when a second \u escape follows it and the two make a pair, and the
// bytes both take; a lone surrogate, high or low, is 0 for none.
func surrogatePair(s string, hi rune) (rune, int) {
	lo, ok := hex4(s, 7)
	if !ok || s[5:7] != `\u` || hi > 0xdbff || lo < 0xdc00 || lo > 0xdfff {
		return 0, 0
	}
	return 0x10000 + (hi-0xd800)<<10 + (lo - 0xdc00), 11
}

// hex4 is the four hex digits of s at i.
func hex4(s string, i int) (rune, bool) {
	if len(s) < i+4 {
		return 0, false
	}
	var r rune
	for _, c := range []byte(s[i : i+4]) {
		d, ok := hexDigit(c)
		if !ok {
			return 0, false
		}
		r = r<<4 | d
	}
	return r, true
}

// hexDigit is the value of the hex digit c.
func hexDigit(c byte) (rune, bool) {
	switch {
	case c >= '0' && c <= '9':
		return rune(c - '0'), true
	case c >= 'a' && c <= 'f':
		return rune(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return rune(c-'A') + 10, true
	}
	return 0, false
}
