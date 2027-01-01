package edn

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
)

// The rule every refusal here keeps: errata returns a value only where the
// EDN specification (github.com/edn-format/edn) and clojure.edn, which reads
// deps.edn and, inside babashka, bb.edn, read the same value from the file.
// A form clojure.edn reads that EDN does not have, such as a hexadecimal,
// octal or radix integer, a ratio, ##Inf, a namespaced map #:a{...},
// metadata ^:m or a reader conditional #?, makes the file unknown, naming
// its line, and so does every form clojure.edn refuses: a duplicate map key
// or set member among them, as clojure.edn compares them. A tagged element
// other than #inst and #uuid is a value the program that reads the file
// computes, so it is read whole and marked not literal.

// kind is what a form is.
type kind uint8

// The kinds of form. A list and a vector are equal when their items are,
// as clojure.edn compares them.
const (
	kindNil kind = iota
	kindBool
	kindInt     // an integer, 42 or 42N
	kindFloat   // a double, 1.5 or 1e3
	kindDecimal // an exact decimal, 1.50M
	kindString
	kindChar
	kindKeyword
	kindSymbol
	kindInst   // #inst "...", whose text is the string's
	kindUUID   // #uuid "...", whose text is the string's
	kindTagged // any other tag: the program that reads the file computes it
	kindVector // the collections come last, from kindVector on
	kindList
	kindMap // items are key, value, key, value
	kindSet
)

// form is one value the file writes. Its text is a scalar's as the file
// wrote it, a string's content, an #inst's or a #uuid's string, and for a
// tagged element the whole element as written, its tag included.
type form struct {
	kind  kind
	line  int
	text  string
	tag   string // a tagged element's tag, without its #
	items []*form
	sum   *[16]byte // the equality sum, once a set or a map has asked for it
}

// maxDepth is how deeply forms may nest, as core holds every reader.
const maxDepth = core.MaxDepth

// bytesPerForm is how many bytes of max_bytes each form may take: a file
// may hold one form for every 8 bytes of it, as a JSON file one node.
const bytesPerForm = 8

// parser reads the forms of one file.
type parser struct {
	data  []byte
	src   string // data as a string, made once: a form's text is a slice of it, so text costs no copy
	pos   int
	lines *core.LineCursor
	forms int // forms read so far, those a discard drops included
	limit int // the most forms the file may hold
	depth int
}

// readError is a refusal of the file at a line.
type readError struct {
	line int
	why  string
}

func (e readError) Error() string { return "line " + strconv.Itoa(e.line) + ": " + e.why }

// parse reads data, the bytes of an EDN file, as its one form. maxBytes
// bounds the forms it builds.
func parse(data []byte, maxBytes int64) (*form, error) {
	if bytes.HasPrefix(data, []byte(core.BOM)) {
		return nil, readError{1, "the file starts with a byte order mark, which Clojure's reader reads as part of the first form; save the file without it"}
	}
	if !utf8.Valid(data) {
		return nil, readError{core.LineOf(data, invalidAt(data)), "a byte that is not UTF-8, which an EDN file is; Clojure's reader reads it as U+FFFD, or as another character in another encoding"}
	}
	return newParser(data, maxBytes).document()
}

// newParser is a parser of data whose forms maxBytes bounds.
func newParser(data []byte, maxBytes int64) *parser {
	return &parser{data: data, src: string(data), lines: core.NewLineCursor(data), limit: int(min(maxBytes/bytesPerForm, int64(1<<31)))}
}

// leading is the first form of text as clojure.edn's read-string reads
// it, reading that form and no more, or nil when errata's reader refuses
// it or text holds none. Java's white space (javaSpace) separates forms
// there, and metadata, ^ or #^ and the form after it, stands before the
// form it describes and is dropped.
func leading(text string) *form {
	p := newParser([]byte(strings.Map(javaSpace, text)), int64(len(text)+1)*bytesPerForm)
	for {
		if !p.atForm() {
			return nil
		}
		if !p.atMeta() {
			break
		}
		if !p.atForm() {
			return nil
		}
		if _, err := p.form(); err != nil {
			return nil
		}
	}
	f, err := p.form()
	if err != nil {
		return nil
	}
	return f
}

// atForm moves past white space, comments and discarded forms, and
// reports whether a form stands next.
func (p *parser) atForm() bool {
	return p.skip() == nil && p.pos < len(p.data)
}

// atMeta moves past the ^ or #^ that opens metadata, and reports whether
// one did.
func (p *parser) atMeta() bool {
	for _, open := range []string{"^", "#^"} {
		if strings.HasPrefix(p.src[p.pos:], open) {
			p.pos += len(open)
			return true
		}
	}
	return false
}

// javaSpace is r, or a space for a character that is white space to
// Java's Character.isWhitespace, which clojure.edn's reader separates
// forms by: the controls U+0009 to U+000D and U+001C to U+001F, and every
// space, line and paragraph separator other than the no break spaces. The
// tab, line feed and carriage return are left as they are, since isSpace
// skips them already.
func javaSpace(r rune) rune {
	switch {
	case r == 0x0B, r == 0x0C, r >= 0x1C && r <= 0x1F:
		return ' '
	case r == 0xA0 || r == 0x2007 || r == 0x202F:
		return r
	case unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp):
		return ' '
	}
	return r
}

// invalidAt is the offset of the first byte of data that is not UTF-8.
func invalidAt(data []byte) int {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return len(data)
}

// document reads the file's one form: a file with none, or with a second
// form after it, is refused, since clojure.edn's read-string returns nil
// for the one and ignores the other.
func (p *parser) document() (*form, error) {
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.pos == len(p.data) {
		return nil, readError{p.line(), "the file holds no form; an EDN file such as deps.edn holds one, usually a map"}
	}
	f, err := p.form()
	if err != nil {
		return nil, err
	}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.pos < len(p.data) {
		return nil, readError{p.line(), "a second form after the file's first, which clojure.edn's read-string never reads; an EDN file holds one form"}
	}
	return f, nil
}

// line is the line of the byte the parser stands at.
func (p *parser) line() int { return p.lines.At(p.pos) }

// isSpace reports whether c is white space to EDN: a comma is.
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' }

// skip moves past white space, comments and discarded forms (#_), to the
// next form or a closing bracket or the end of the file.
func (p *parser) skip() error {
	for p.pos < len(p.data) {
		switch c := p.data[p.pos]; {
		case isSpace(c):
			p.pos++
		case c == ';':
			p.comment()
		case p.atDiscard():
			if err := p.discard(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// atDiscard reports whether #_ stands at the parser's byte.
func (p *parser) atDiscard() bool {
	return bytes.HasPrefix(p.data[p.pos:], []byte("#_"))
}

// comment moves past a comment, to its line end, which Clojure's reader
// finds at a LF or a CR.
func (p *parser) comment() {
	end := bytes.IndexAny(p.data[p.pos:], "\n\r")
	if end < 0 {
		p.pos = len(p.data)
		return
	}
	p.pos += end
}

// discard reads the form after #_ and drops it. The form must read, as
// clojure.edn reads it, and counts to the limit.
func (p *parser) discard() error {
	line := p.line()
	p.pos += 2
	if err := p.enter(); err != nil {
		return err
	}
	if err := p.skip(); err != nil {
		return err
	}
	if p.pos == len(p.data) || isCloser(p.data[p.pos]) {
		return readError{line, "#_ discards the next form, and there is none"}
	}
	_, err := p.form()
	p.depth--
	return err
}

// isCloser reports whether c closes a list, a vector, a map or a set.
func isCloser(c byte) bool { return c == ')' || c == ']' || c == '}' }

// form reads the form at the parser's byte, which is not white space and
// not the end of the file.
func (p *parser) form() (*form, error) {
	if p.forms++; p.forms > p.limit {
		return nil, readError{p.line(), fmt.Sprintf("the file holds more than %d forms, one for every %d bytes of max_bytes; set max_bytes: higher to read a file this dense", p.limit, bytesPerForm)}
	}
	c := p.data[p.pos]
	if k, ok := opens[c]; ok {
		return p.collection(k)
	}
	switch c {
	case ')', ']', '}':
		return nil, readError{p.line(), fmt.Sprintf("%c closes nothing that is open", c)}
	case '"':
		return p.str()
	case '\\':
		return p.char()
	case '#':
		return p.dispatch()
	case '^':
		return nil, readError{p.line(), "^ is Clojure's metadata, which EDN does not have"}
	}
	return p.atom()
}

// opens are the collections a byte opens; #{ opens a set.
var opens = map[byte]kind{'(': kindList, '[': kindVector, '{': kindMap}

// closers are the bytes that close each kind of collection.
var closers = map[kind]byte{kindList: ')', kindVector: ']', kindMap: '}', kindSet: '}'}

// enter counts one more level of nesting, refusing one past maxDepth.
func (p *parser) enter() error {
	if p.depth++; p.depth > maxDepth {
		return readError{p.line(), fmt.Sprintf("nested more than %d levels deep, the limit", maxDepth)}
	}
	return nil
}

// collection reads a list, a vector, a map or a set, whose opening is at
// the parser's byte, through its closer.
func (p *parser) collection(k kind) (*form, error) {
	closer := closers[k]
	f := &form{kind: k, line: p.line()}
	if err := p.enter(); err != nil {
		return nil, err
	}
	p.pos += openWidth(k)
	for {
		if err := p.skip(); err != nil {
			return nil, err
		}
		if p.pos == len(p.data) {
			return nil, readError{f.line, fmt.Sprintf("the %s opened here is not closed", k)}
		}
		if p.data[p.pos] == closer {
			p.pos++
			p.depth--
			return f, closed(f)
		}
		item, err := p.form()
		if err != nil {
			return nil, err
		}
		f.items = append(f.items, item)
	}
}

// openWidth is the bytes that open a collection of kind k: #{ for a set.
func openWidth(k kind) int {
	if k == kindSet {
		return 2
	}
	return 1
}

// closed checks a map or a set once it is closed: a map holds pairs, and
// neither holds a key or a member twice, as clojure.edn refuses either.
func closed(f *form) error {
	switch f.kind {
	case kindMap:
		if len(f.items)%2 != 0 {
			return readError{f.line, "the map opened here holds a key without a value, " + shown(f.items[len(f.items)-1])}
		}
		return once(f, 2, "the map opened here holds the key %s twice, at lines %d and %d, %s")
	case kindSet:
		return once(f, 1, "the set opened here holds %s twice, at lines %d and %d, %s")
	default:
		return nil
	}
}

// once refuses f when two of its items, every step-th from the first, are
// equal as clojure.edn compares them, naming the first of them by message.
// Two items that hold a tagged element are refused when errata's equality
// says they may be equal: clojure.edn compares what a tag tags as Java
// does, so #foo 1 and #foo 1N are two members there, and errata, which
// compares them as clojure.edn compares untagged forms, refuses them.
func once(f *form, step int, message string) error {
	seen := make(map[[16]byte]*form, len(f.items)/step)
	for i := 0; i < len(f.items); i += step {
		it := f.items[i]
		s := it.equality()
		if first, ok := seen[s]; ok {
			why := "which clojure.edn refuses"
			if tagsIn(it, nil) != nil {
				why = "as errata compares the tagged elements in them; clojure.edn compares what a tag tags as Java does, and may read both"
			}
			return readError{f.line, fmt.Sprintf(message, shown(first), first.line, it.line, why)}
		}
		seen[s] = it
	}
	return nil
}

// String names a collection kind in a message.
func (k kind) String() string { return collectionNames[k] }

// collectionNames are the names of the collection kinds.
var collectionNames = map[kind]string{kindList: "list", kindVector: "vector", kindMap: "map", kindSet: "set"}

// dispatch reads the form a # opens: a set, a tagged element, or one of
// Clojure's reader macros, which EDN does not have.
func (p *parser) dispatch() (*form, error) {
	if p.pos+1 == len(p.data) {
		return nil, readError{p.line(), "the file ends after #"}
	}
	r, _ := utf8.DecodeRune(p.data[p.pos+1:])
	switch {
	case r == '{':
		return p.collection(kindSet)
	case unicode.IsLetter(r):
		return p.tagged()
	case r == '?':
		return nil, readError{p.line(), "#? opens a reader conditional, which Clojure reads in .cljc files and EDN does not have"}
	case r == ':':
		return nil, readError{p.line(), "#: opens a namespaced map, which Clojure's reader has and EDN does not"}
	case r == '#':
		return nil, readError{p.line(), "## writes a symbolic value such as ##Inf, which Clojure's reader has and EDN does not"}
	}
	return nil, readError{p.line(), fmt.Sprintf("#%c is a reader macro of Clojure, or nothing; EDN has #{ for a set, #_ to discard a form, and # before a tag that starts with a letter", r)}
}

// tagged reads a tagged element: # and a tag, then the form it tags. #inst
// and #uuid are literal, as clojure.edn reads each; any other tag is the
// reading program's, so the element is kept as written and its tag named.
func (p *parser) tagged() (*form, error) {
	start, line := p.pos, p.line()
	p.pos++
	tag := p.token()
	if err := checkSymbol(tag); err != nil {
		return nil, readError{line, fmt.Sprintf("the tag #%s: %v", tag, err)}
	}
	inner, err := p.taggedForm(tag, line)
	if err != nil {
		return nil, err
	}
	switch tag {
	case "inst":
		return instant(inner, line)
	case "uuid":
		return uuid(inner, line)
	}
	return &form{kind: kindTagged, line: line, tag: tag, text: p.src[start:p.pos], items: []*form{inner}}, nil
}

// taggedForm reads the form the tag of line tags, one level deeper.
func (p *parser) taggedForm(tag string, line int) (*form, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	if err := p.skip(); err != nil {
		return nil, err
	}
	if p.pos == len(p.data) || isCloser(p.data[p.pos]) {
		return nil, readError{line, fmt.Sprintf("the tag #%s tags no form", tag)}
	}
	inner, err := p.form()
	p.depth--
	return inner, err
}

// token reads a token from the parser's byte: up to white space or a
// character that ends one in Clojure's reader.
func (p *parser) token() string {
	start := p.pos
	for p.pos < len(p.data) && !endsToken(p.data[p.pos]) {
		p.pos++
	}
	return p.src[start:p.pos]
}

// endsToken reports whether c ends a token: white space, or a character
// Clojure's EDN reader ends one at (a terminating macro).
func endsToken(c byte) bool {
	return isSpace(c) || strings.IndexByte(`";^()[]{}\`, c) >= 0
}

// atom reads a token as a number, nil, true, false, a keyword or a symbol.
func (p *parser) atom() (*form, error) {
	line := p.line()
	text := p.token()
	k, err := atomKind(text)
	if err != nil {
		return nil, readError{line, err.Error()}
	}
	return &form{kind: k, line: line, text: text}, nil
}

// atomKind is what the token text is, or why EDN has no such token.
// Clojure reads a token that starts with a digit, or with a sign and a
// digit, as a number.
func atomKind(text string) (kind, error) {
	if startsNumber(text) {
		return number(text)
	}
	switch text {
	case "nil":
		return kindNil, nil
	case "true", "false":
		return kindBool, nil
	}
	if strings.HasPrefix(text, ":") {
		return kindKeyword, checkKeyword(text)
	}
	return kindSymbol, checkSymbol(text)
}

// startsNumber reports whether Clojure reads text as a number.
func startsNumber(text string) bool {
	if text[0] == '+' || text[0] == '-' {
		text = text[1:]
	}
	return text != "" && isDigit(text[0])
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// numberSyntax is a number token split at its parts: the sign, the
// integer part, the fraction's digits, the exponent's with its sign, and
// the suffix N or M; frac and exp are "" when left out, and dot and e
// say whether a . or an e was written.
type numberSyntax struct {
	sign, whole, frac, exp, suffix string
	dot, e                         bool
}

// splitNumber splits text by EDN's grammar of a number, or reports false
// when it does not follow it.
func splitNumber(text string) (numberSyntax, bool) {
	var n numberSyntax
	n.sign, text = cutAny(text, "+-")
	n.whole, text = digits(text)
	var mark string
	if mark, text = cutAny(text, "."); mark != "" {
		n.dot = true
		n.frac, text = digits(text)
	}
	if mark, text = cutAny(text, "eE"); mark != "" {
		n.e = true
		sign, rest := cutAny(text, "+-")
		n.exp, text = digits(rest)
		n.exp = sign + n.exp
	}
	if text == "N" || text == "M" {
		n.suffix, text = text, ""
	}
	return n, text == "" && n.wellFormed()
}

// cutAny splits text after its first byte when that byte is one of set,
// and returns "" and text when it is not.
func cutAny(text, set string) (string, string) {
	if text != "" && strings.IndexByte(set, text[0]) >= 0 {
		return text[:1], text[1:]
	}
	return "", text
}

// wellFormed reports whether the parts make a number EDN writes: no
// integer part with a leading 0 but 0 itself, digits after a . and after an
// e, and N only on an integer.
func (n numberSyntax) wellFormed() bool {
	if n.whole == "" || len(n.whole) > 1 && n.whole[0] == '0' {
		return false
	}
	return n.partsWritten() && (n.suffix != "N" || !n.dot && !n.e)
}

// partsWritten reports whether a . and an e each have digits after them.
func (n numberSyntax) partsWritten() bool {
	return (!n.dot || n.frac != "") && (!n.e || strings.TrimLeft(n.exp, "+-") != "")
}

// digits splits text after its leading ASCII digits.
func digits(text string) (string, string) {
	i := 0
	for i < len(text) && isDigit(text[i]) {
		i++
	}
	return text[:i], text[i:]
}

// number is the kind of the number token text, or why errata refuses it.
func number(text string) (kind, error) {
	n, ok := splitNumber(text)
	if !ok {
		return 0, fmt.Errorf("%s is no number EDN writes: an integer such as 42 or 42N, or a float such as 1.5, 1e3 or 1.50M; Clojure's hexadecimal, octal, radix and ratio forms are not EDN", core.Quote(text))
	}
	switch {
	case n.suffix == "M":
		if len(strings.TrimLeft(n.exp, "+-")) > 9 {
			return 0, fmt.Errorf("the decimal %s has an exponent of more than nine digits, past what Clojure's BigDecimal reads", core.Quote(text))
		}
		return kindDecimal, nil
	case n.dot || n.e:
		return kindFloat, checkDouble(text, n)
	}
	return kindInt, nil
}

// checkDouble refuses a float a double cannot hold: one that reads as an
// infinity, or as zero though its digits are not all 0, since its text
// would then not be the value clojure.edn reads.
func checkDouble(text string, n numberSyntax) error {
	v, err := strconv.ParseFloat(text, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return fmt.Errorf("the float %s does not read: %w", core.Quote(text), err)
	}
	if v == 0 && strings.Trim(n.whole+n.frac, "0") != "" || err != nil && v != 0 {
		return fmt.Errorf("the float %s is past what a double holds, which clojure.edn reads it as", core.Quote(text))
	}
	return nil
}

// checkKeyword refuses a keyword EDN does not write: a symbol after one
// colon, not / alone.
func checkKeyword(text string) error {
	name := text[1:]
	if name == "" || name == "/" || name[0] == ':' {
		return fmt.Errorf("%s is no keyword EDN writes: a colon and then a symbol, such as :paths or :mvn/version", core.Quote(text))
	}
	if err := checkSymbol(name); err != nil {
		return fmt.Errorf("the keyword %s: %w", core.Quote(text), err)
	}
	return nil
}

// checkSymbol refuses a symbol EDN does not write: / alone, or a name, or
// a prefix and a name around one /.
func checkSymbol(text string) error {
	if text == "/" {
		return nil
	}
	prefix, name, ok := strings.Cut(text, "/")
	if !ok {
		return checkName(text)
	}
	if err := checkName(prefix); err != nil {
		return err
	}
	return checkName(name)
}

// checkName refuses a name of a symbol EDN does not write: it starts with
// a letter or one of *!_?$%&=<>, or with - + or . not before a digit, and
// goes on with letters, digits and .*+!-_?$%&=<>:#. Clojure refuses a name
// that ends with a colon or holds two together.
func checkName(name string) error {
	why := func(w string) error {
		return fmt.Errorf("%s is no symbol EDN writes: %s", core.Quote(name), w)
	}
	switch {
	case name == "":
		return why("a / has a name on each side, or stands alone")
	case strings.HasSuffix(name, ":") || strings.Contains(name, "::"):
		return why("Clojure refuses a name that ends with a colon or holds two together")
	}
	size := startOfName(name)
	if size == 0 {
		return why("it starts with a letter or one of *!_?$%&=<>-+., and -, + or . not before a digit")
	}
	for _, r := range name[size:] {
		if !nameRune(r) {
			return why(fmt.Sprintf("it holds %q, and a symbol holds letters, digits and .*+!-_?$%%&=<>:# alone", r))
		}
	}
	return nil
}

// startOfName is the bytes of name's first character when a name may
// start with it, or 0: a letter or one of *!_?$%&=<>, or -, + or . when
// no digit follows.
func startOfName(name string) int {
	first, size := utf8.DecodeRuneInString(name)
	if !nameStart(first) || strings.ContainsRune("-+.", first) && size < len(name) && isDigit(name[size]) {
		return 0
	}
	return size
}

// nameStart reports whether a name may start with r.
func nameStart(r rune) bool { return unicode.IsLetter(r) || strings.ContainsRune("*!_?$%&=<>-+.", r) }

// nameRune reports whether a name may hold r after its first character.
func nameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".*+!-_?$%&=<>:#", r)
}

// str reads a string from its opening quote. Its text is its content,
// with its escapes read: \t \r \n \\ \" \b \f and \u and four hexadecimal
// digits, a surrogate pair written as two. A string holds any other
// character as written, a line end too.
func (p *parser) str() (*form, error) {
	line := p.line()
	var b strings.Builder
	for i := p.pos + 1; i < len(p.data); i++ {
		switch c := p.data[i]; c {
		case '"':
			p.pos = i + 1
			return &form{kind: kindString, line: line, text: b.String()}, nil
		case '\\':
			next, err := p.escape(&b, i+1)
			if err != nil {
				return nil, readError{p.lines.At(i), err.Error()}
			}
			i = next - 1
		default:
			b.WriteByte(c)
		}
	}
	return nil, readError{line, "the string opened here is not closed"}
}

// escapes are the escapes of one character in a string, by the letter
// after the backslash.
var escapes = map[byte]byte{'t': '\t', 'r': '\r', 'n': '\n', '\\': '\\', '"': '"', 'b': '\b', 'f': '\f'}

// escape reads the escape whose letter is at byte i into b, and returns
// the byte after it.
func (p *parser) escape(b *strings.Builder, i int) (int, error) {
	if i == len(p.data) {
		return i, errors.New("the file ends inside a string")
	}
	if c, ok := escapes[p.data[i]]; ok {
		b.WriteByte(c)
		return i + 1, nil
	}
	if p.data[i] != 'u' {
		r, _ := utf8.DecodeRune(p.data[i:])
		return i, fmt.Errorf("\\%c is no escape EDN writes in a string: \\t \\r \\n \\\\ \\\" \\b \\f and \\u with four hexadecimal digits are", r)
	}
	r, next, err := p.unicodeEscape(i + 1)
	if err != nil {
		return i, err
	}
	b.WriteRune(r)
	return next, nil
}

// unicodeEscape reads the four digits of a \u escape at byte i, and of a
// second one after a high surrogate, which pairs with it. A half of a pair
// alone is no character Go holds, where Java keeps it.
func (p *parser) unicodeEscape(i int) (rune, int, error) {
	r, ok := hex4(p.data, i)
	if !ok {
		return 0, i, errors.New("\\u takes four hexadecimal digits")
	}
	next := i + 4
	if !isSurrogate(r) {
		return r, next, nil
	}
	if r < 0xDC00 && bytes.HasPrefix(p.data[next:], []byte(`\u`)) {
		if low, ok := hex4(p.data, next+2); ok && low >= 0xDC00 && low <= 0xDFFF {
			return 0x10000 + (r-0xD800)<<10 + (low - 0xDC00), next + 6, nil
		}
	}
	return 0, i, fmt.Errorf("\\u%s is half of a surrogate pair, without its other half", p.data[i:i+4])
}

// isSurrogate reports whether r is half of a UTF-16 surrogate pair.
func isSurrogate(r rune) bool { return r >= 0xD800 && r <= 0xDFFF }

// hex4 is the four hexadecimal digits at byte i of data, as a character.
func hex4(data []byte, i int) (rune, bool) {
	if i+4 > len(data) {
		return 0, false
	}
	v, err := strconv.ParseUint(string(data[i:i+4]), 16, 16)
	return rune(uint16(v)), err == nil
}

// char reads a character from its backslash: a character after it, one of
// the names newline, return, space and tab, or \u and four hexadecimal
// digits. Its text is as the file writes it. Clojure reads the backslash's
// next character and the token after it, so \ab is no character.
func (p *parser) char() (*form, error) {
	line, start := p.line(), p.pos
	p.pos++
	if p.pos == len(p.data) {
		return nil, readError{line, "the file ends after \\"}
	}
	_, size := utf8.DecodeRune(p.data[p.pos:])
	p.pos += size
	p.token()
	text := p.src[start:p.pos]
	if _, err := charValue(text); err != nil {
		return nil, readError{line, err.Error()}
	}
	return &form{kind: kindChar, line: line, text: text}, nil
}

// charNames are the characters EDN writes by name.
var charNames = map[string]rune{"newline": '\n', "return": '\r', "space": ' ', "tab": '\t'}

// charValue is the character text, a character literal as written, is.
func charValue(text string) (rune, error) {
	name := text[1:]
	if r, size := utf8.DecodeRuneInString(name); size == len(name) {
		return oneChar(text, r)
	}
	if r, ok := charNames[name]; ok {
		return r, nil
	}
	if r, ok := hex4([]byte(name), 1); ok && len(name) == 5 && name[0] == 'u' && !isSurrogate(r) {
		return r, nil
	}
	return 0, fmt.Errorf("%s is no character EDN writes: \\ and one character, \\newline, \\return, \\space, \\tab, or \\u and four hexadecimal digits outside the surrogates", core.Quote(text))
}

// oneChar is r, the one character after the backslash of text, or why
// errata refuses it.
func oneChar(text string, r rune) (rune, error) {
	if r > 0xFFFF || unicode.IsSpace(r) || unicode.IsControl(r) {
		return 0, fmt.Errorf("%s: write white space by its name, \\space, \\tab, \\newline or \\return, and a character past U+FFFF in a string, as Clojure's reader reads one UTF-16 unit after \\", core.Quote(text))
	}
	return r, nil
}

// shown is f as a message names it: its text, or for a collection its
// kind.
func shown(f *form) string {
	switch f.kind {
	case kindString:
		return core.Quote(f.text)
	case kindVector, kindList, kindMap, kindSet:
		return "a " + f.kind.String()
	case kindInst:
		return "#inst " + core.Quote(f.text)
	case kindUUID:
		return "#uuid " + core.Quote(f.text)
	default:
		return core.Clip(f.text)
	}
}
