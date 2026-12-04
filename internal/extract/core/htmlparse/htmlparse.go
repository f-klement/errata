// Package htmlparse is the HTML parse that the readers of HTML share: the
// html kind reads a file with it, and the text and markdown kinds read a
// Markdown file's HTML blocks with it. Scanner runs golang.org/x/net/html's
// tokenizer over the bytes and gives each token's offsets, from the
// tokenizer's raw bytes, so a line is always the file's; it leaves out what
// a browser does not show as text. It lives below core, as mdparse does,
// since no reader imports another.
package htmlparse

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// BytesPerToken is how many bytes of max_bytes allow one token of the
// tokenizer: a tag, a comment, a doctype or a run of text. The tokenizer
// reads each byte once, so a file's tokens are at most its bytes; the bound
// is what a reader spends on each token it keeps, a piece of text, a cell
// or an item. The densest of the real pages measured, RE2's syntax page,
// has a token for every 6.4 bytes (docs/reference.md#limits).
const BytesPerToken = 4

// MaxTokens is the most tokens a file of up to limit bytes may hold: one
// for every BytesPerToken bytes, and one more, so that a limit below
// BytesPerToken still reads a token.
func MaxTokens(limit int64) int64 { return limit/BytesPerToken + 1 }

// TooManyTokensError is the refusal of HTML with more tokens than its limit.
// At is the offset where the token past the limit starts.
type TooManyTokensError struct {
	At  int
	Max int64
}

func (e *TooManyTokensError) Error() string {
	return fmt.Sprintf("the HTML holds more than %d tokens, the limit, one for every %d bytes of max_bytes; set max_bytes: higher to read a file this broken up",
		e.Max, BytesPerToken)
}

// errNoProgress stops a scan whose loop runs past what its input allows,
// which only a broken scanner does.
var errNoProgress = errors.New("the HTML scan ran past the steps its input allows")

// errOffsets is the refusal of a tokenizer whose raw bytes are not the
// input's, which would put every line after it wrong.
var errOffsets = errors.New("the HTML tokenizer's bytes are not the file's, so no line would be right")

// Kind is what a token Scanner gives is.
type Kind int

const (
	// Text is text a browser shows, its blanks folded.
	Text Kind = iota
	// Pre is text a browser shows as written: in a pre, a listing or a
	// textarea element.
	Pre
	// StartTag is a start tag, self closing or not.
	StartTag
	// EndTag is an end tag.
	EndTag
	// Comment is a comment, <!-- to --> or --!>, or one with no end.
	Comment
)

// hidden are the elements a browser shows no text of, or whose text it
// reads as no HTML: the tokenizer reads the text of each as one token,
// which the scanner leaves out. A browser shows the text of xmp and
// plaintext, both obsolete; errata leaves it out. A template element, which
// the tokenizer does not know, is left out whole by the scanner.
var hidden = map[string]bool{"script": true, "style": true, "title": true, "iframe": true,
	"noscript": true, "noembed": true, "noframes": true, "xmp": true, "plaintext": true}

// restartTokens is what a scan of several blocks counts for each tokenizer
// it starts after the first, as tokens: a tokenizer allocates a buffer of
// 4096 bytes, so a fresh one costs what a token for every 4 bytes of it
// would.
const restartTokens = 4096 / BytesPerToken

// Scanner reads the tokens of HTML one at a time, with the offsets of their
// bytes. It gives the start and end tags, the comments and the text a
// browser shows; it leaves out a doctype, a processing instruction and
// other bogus comments, the text of the hidden elements, and everything
// from a <template> to its </template>. Inside an svg or a math element it
// reads CDATA as text and every element as foreign content (foreign.go),
// as a browser does, and leaves out the text of the veiled ones. After a
// frameset that replaces the body it gives only comments (frameset.go).
//
// src may hold several blocks of HTML, one after another, each read as a
// file of its own (Blocks): the Markdown readers scan every HTML block of a
// file with one scanner. One tokenizer reads them all while each block
// ends between two tokens, or inside text the tokenizer reads as plain
// text, which the scanner splits at the block's end. A block that ends in
// the middle of a tag, a comment or the text of a raw element leaves the
// tokenizer in a state the next block must not inherit, so the scanner
// starts a fresh tokenizer at the next block, at the cost of restartTokens.
type Scanner struct {
	z          *html.Tokenizer
	src        []byte
	start, end int
	kind       Kind
	name       string
	closing    bool
	attrs      bool
	class      string
	href       string
	attrsRead  bool
	fontAttr   bool   // whether the start tag has a color, a face or a size
	encoding   []byte // the start tag's encoding attribute
	cond       bool   // whether the start tag has a requiredExtensions or a systemLanguage
	typeHidden bool   // whether the start tag's type is hidden
	frames     frames // the page's frameset-ok flag (frameset.go)
	tokens     int64
	maxTokens  int64
	err        error
	pos        int    // where the tokenizer's next token starts in src
	limit      int    // where the tokenizer's input ends in src
	ends       []int  // where each block ends in src
	block      int    // the block of the token
	split      [2]int // text the tokenizer read past a block's end, still to give
	tmpl       *nest  // the elements open in a template's content, nil outside one
	foreign    bool   // whether the tag is a foreign element's (Foreign)
	raw        string // the element whose text the next token is, if the tokenizer reads it raw
	rawOpen    string // the element whose text the tokenizer reads raw, until its end tag
	rawFrom    int    // where that element's start tag starts
	skipTo     int    // the tokens of a block read again end after this offset
	dropLF     bool   // whether a line feed that starts the next text is the start tag's, as after <pre>
	nest       nest   // the elements open in the block
	steps      int    // the passes of Next's loop
	modeSet    bool   // whether a token decided the page's mode
	maxSteps   int    // the bound on steps a test sets, 0 for stepLimit's
	held       error  // the nest's refusal held while a frameset may take the page (hold)
}

// NewScanner scans src, one block, and refuses it past maxTokens tokens.
// src has every line end read as LF (core.LineFeeds), as the HTML standard
// reads a CRLF and a lone CR before it tokenizes; the html kind and the
// Markdown parse fold it so.
func NewScanner(src []byte, maxTokens int64) *Scanner {
	s := &Scanner{z: html.NewTokenizer(bytes.NewReader(src)), src: src, maxTokens: maxTokens, ends: []int{len(src)}, limit: len(src)}
	s.nest.quirks = true // until the first doctype says otherwise
	return s
}

// Blocks makes src a run of blocks, each ending where ends says, in order,
// the last at the end of src, each read as alone, with elements perhaps
// open before it (nest). Call it before the first Next.
func (s *Scanner) Blocks(ends []int) {
	// A Markdown file's page is in standards mode, as a site renders it.
	s.ends, s.nest.outside, s.nest.quirks = ends, true, false
	s.frames = insideBody()
}

// Headings has the scanner follow headings as it follows pre elements:
// HeadingOpen says whether one is open, and a heading's end that errata
// cannot place is refused (nest).
func (s *Scanner) Headings() { s.nest.headings = true }

// Block is the index of the block that holds the token.
func (s *Scanner) Block() int { return s.block }

// Next moves to the next token and reports whether there is one. At the
// end of src, or on a refusal, it is false; Err says which.
func (s *Scanner) Next() bool {
	for s.err == nil {
		// Every pass of the loop reads a token, gives a piece of text the
		// tokenizer read past a block's end, moves to a block or starts a
		// tokenizer, each at most twice for a byte or a block of src, so
		// the passes are bounded by its size; past the bound the scan is
		// broken, and stops rather than loop.
		if s.steps++; s.steps > s.stepLimit() {
			s.err = errNoProgress
			return false
		}
		give, more := s.step()
		if !s.settleHeld(more) {
			return false
		}
		if give {
			return true
		}
		if !more {
			return false
		}
	}
	return false
}

// cdataStart is what a CDATA section starts with.
const cdataStart = "<![CDATA["

// step makes one pass of Next's loop. It reports whether Next gives the
// token it is at, and, when not, whether the scan goes on.
func (s *Scanner) step() (give, more bool) {
	if s.split[0] < s.split[1] {
		return s.textSplit(), true
	}
	for s.pos >= s.ends[s.block] {
		if !s.nextBlock(s.raw != "") {
			return false, false
		}
	}
	s.z.AllowCDATA(namespace(s.active().top()) != "") // CDATA is text in foreign content
	tt := s.z.Next()
	if tt == html.ErrorToken {
		return false, s.tokenizerEnd()
	}
	return s.token(tt)
}

// tokenizerEnd follows the end of the tokenizer's input, or its error,
// and reports whether the scan goes on: in the next block, or in this
// one read again.
func (s *Scanner) tokenizerEnd() bool {
	if err := s.z.Err(); !errors.Is(err, io.EOF) {
		s.err = err
		return false
	}
	switch {
	case s.limit < len(s.src):
		s.pos = s.limit // the block is read; the next starts afresh
	case s.block+1 == len(s.ends):
		return false
	default:
		s.readLastAgain()
	}
	return true
}

// readLastAgain follows a token left open that ran to the end of the
// last block: the block is read again from it, as alone, or from the
// start tag of a raw element it is in, as for a token cut by the block's
// end. What the tokenizer read past the block's end counts.
func (s *Scanner) readLastAgain() {
	s.charge(len(s.src)-s.ends[s.block], s.pos)
	from := s.pos
	if s.rawOpen != "" {
		s.raw, s.skipTo, from = s.rawOpen, s.pos, s.rawFrom
	}
	s.restart(from, s.ends[s.block])
}

// token follows the token of type tt the tokenizer read, and reports
// whether Next gives it and, when not, whether the scan goes on.
func (s *Scanner) token(tt html.TokenType) (give, more bool) {
	raw := s.z.Raw()
	start, end := s.pos, s.pos+len(raw)
	s.pos = end
	if end > len(s.src) || !bytes.Equal(raw, s.src[start:end]) {
		s.err = errOffsets
		return false, false
	}
	if s.tokens++; s.tokens > s.maxTokens {
		s.err = &TooManyTokensError{At: start, Max: s.maxTokens}
		return false, false
	}
	if end <= s.skipTo {
		return false, true // read again from a raw element's start tag: given before
	}
	start = max(start, s.skipTo) // a raw text read again gives only its rest
	after, dropLF := s.raw, s.dropLF
	s.raw, s.dropLF = "", false
	if blockEnd := s.ends[s.block]; end > blockEnd {
		if s.pastBlock(tt, raw, start, end, after, dropLF) {
			return false, true
		}
		end = blockEnd
	}
	s.start, s.end = start, end
	return s.keep(tt, after, dropLF), true
}

// pastBlock follows a token from start to end, of type tt and raw text
// raw, after the raw element after and with dropLF, that the tokenizer
// read past the block's end. It reports whether the block is read again;
// else the token is cut at the block's end.
func (s *Scanner) pastBlock(tt html.TokenType, raw []byte, start, end int, after string, dropLF bool) bool {
	blockEnd := s.ends[s.block]
	cdata := bytes.HasPrefix(raw, []byte(cdataStart))
	wasted := tt != html.TextToken || after != ""
	if wasted || cdata {
		// The tokenizer read this token past the block's end for
		// nothing, a comment or a script's text to the end of the
		// HTML at worst: those bytes count, so that blocks left open
		// cost no more than max_bytes in all.
		s.charge(end-blockEnd, start)
	}
	switch {
	case s.rawOpen != "" && wasted:
		// The text of a raw element, or its end tag, cut by the
		// block's end: the block is read again from the element's
		// start tag, which a fresh tokenizer needs to read the text
		// raw, by one that ends with the block, as alone; what the
		// scan gave before start it gives no more.
		s.raw, s.dropLF, s.skipTo = s.rawOpen, dropLF, start
		s.restart(s.rawFrom, blockEnd)
		return true
	case tt == html.TextToken && !cdata:
		s.split = [2]int{blockEnd, end} // plain text: the next block's own
		return false
	default:
		// A tag, a comment or a CDATA the block leaves open reads as
		// the block alone reads it: the rest of the block again, by
		// a tokenizer that ends where the block does.
		s.raw, s.dropLF = after, dropLF
		s.restart(start, blockEnd)
		return true
	}
}

// textSplit gives the part in the block of the text the tokenizer read
// past a block's end, and reports whether there is one to give.
func (s *Scanner) textSplit() bool {
	for s.split[0] >= s.ends[s.block] {
		if !s.nextBlock(false) {
			s.split = [2]int{}
			return false
		}
	}
	s.start, s.end = s.split[0], min(s.split[1], s.ends[s.block])
	s.split[0] = s.end
	return s.keep(html.TextToken, "", false)
}

// nextBlock moves to the next block, with none of the last one's elements
// open, and reports whether there is one. With restart, the tokenizer is in
// the raw text of an element the last block opened, and a fresh one starts
// at the block.
func (s *Scanner) nextBlock(restart bool) bool {
	if s.block+1 >= len(s.ends) {
		return false
	}
	s.block++
	s.tmpl, s.raw, s.rawOpen, s.dropLF = nil, "", "", false
	s.nest.reset()
	if restart || s.limit < len(s.src) {
		s.restart(s.ends[s.block-1], len(s.src))
	}
	return true
}

// stepLimit is the most passes Next's loop may make: 4 for each byte and
// each block of src, and 16 more, unless a test set maxSteps.
func (s *Scanner) stepLimit() int {
	if s.maxSteps > 0 {
		return s.maxSteps
	}
	return 4*(len(s.src)+len(s.ends)) + 16
}

// charge counts n bytes a tokenizer read for nothing as tokens, one for
// every BytesPerToken bytes or part of them, and refuses the scan past its
// limit at offset at.
func (s *Scanner) charge(n, at int) {
	if s.tokens += int64((n + BytesPerToken - 1) / BytesPerToken); s.tokens > s.maxTokens {
		s.err = &TooManyTokensError{At: at, Max: s.maxTokens}
	}
}

// restart starts a fresh tokenizer that reads src from at to end, and
// counts it.
func (s *Scanner) restart(at, end int) {
	s.z, s.pos, s.limit, s.split = html.NewTokenizer(bytes.NewReader(s.src[at:end])), at, end, [2]int{}
	if s.tokens += restartTokens; s.tokens > s.maxTokens {
		s.err = &TooManyTokensError{At: at, Max: s.maxTokens}
	}
}

// lineFeed is the length of the line feed text starts with, 0 for none.
// src's line ends are folded, so a line feed is a LF.
func lineFeed(text []byte) int {
	if bytes.HasPrefix(text, []byte("\n")) {
		return 1
	}
	return 0
}

// keep classifies the token the tokenizer is at, of type tt, after the raw
// element raw and with dropLF, and reports whether Next gives it.
func (s *Scanner) keep(tt html.TokenType, raw string, dropLF bool) bool {
	s.name, s.foreign = "", false
	if s.frames.took && tt != html.CommentToken {
		return false // a frameset took the page: nothing after it shows but comments
	}
	switch tt {
	case html.TextToken:
		return s.keepText(raw, dropLF)
	case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
		return s.keepTag(tt, dropLF)
	case html.CommentToken:
		return s.keepComment()
	case html.DoctypeToken:
		s.doctype(dropLF)
	case html.ErrorToken: // Next stops at an error before keep
	}
	return false
}

// keepComment classifies a comment token, and reports whether Next gives
// it: a comment, not a bogus one, outside a template's content.
func (s *Scanner) keepComment() bool {
	s.kind = Comment
	return s.tmpl == nil && bytes.HasPrefix(s.src[s.start:s.end], []byte("<!--"))
}

// keepText classifies a text token, after the raw element raw and with
// dropLF, and reports whether Next gives it.
func (s *Scanner) keepText(raw string, dropLF bool) bool {
	s.modeSet = s.modeSet || len(bytes.Trim(s.src[s.start:s.end], " \t\r\n\f")) > 0
	if s.tmpl != nil || hidden[raw] {
		return false
	}
	s.cdata()
	s.frames.text(s.shownText())
	if dropLF {
		s.dropFirstLF()
	}
	if !s.reopen(raw) {
		return false
	}
	if !s.nest.textDrawn() {
		return false // inside an svg title, say, or right inside an svg (drawn.go)
	}
	s.kind = s.textKind(raw)
	return s.start < s.end
}

// cdata takes the markers off a CDATA section, whose text alone is the
// token's.
func (s *Scanner) cdata() {
	if !bytes.HasPrefix(s.src[s.start:s.end], []byte(cdataStart)) {
		return
	}
	s.start += len(cdataStart)
	if bytes.HasSuffix(s.src[s.start:s.end], []byte("]]>")) {
		s.end -= len("]]>")
	}
}

// shownText is the text of the token as the readers read it, its
// character references decoded, so that &#32; is a blank. A reader decodes
// a CDATA section's references too (Unescape), as x/net's tokenizer does,
// where the standard reads them as written.
func (s *Scanner) shownText() []byte {
	b := s.src[s.start:s.end]
	if bytes.IndexByte(b, '&') < 0 {
		return b
	}
	return []byte(html.UnescapeString(string(b)))
}

// dropFirstLF drops the line feed that starts the text after the start tag
// of a pre, a listing or a textarea, which is the tag's. x/net's tree
// builder drops it while the pre is on top and holds nothing yet, so text
// of NULs alone, which it drops as well, leaves the next line feed the
// tag's too, as a line feed alone does.
func (s *Scanner) dropFirstLF() {
	s.start += lineFeed(s.src[s.start:s.end])
	s.dropLF = len(bytes.Trim(s.src[s.start:s.end], "\x00")) == 0
}

// reopen reopens the formatting elements a browser reopens before text it
// inserts as HTML's: not a raw element's, nor NULs alone or a pre's first
// line feed, which it drops, nor text in foreign content. It reports false
// when it refuses the rebuild.
func (s *Scanner) reopen(raw string) bool {
	if raw != "" || len(bytes.Trim(s.src[s.start:s.end], "\x00")) == 0 || s.foreignToken(&s.nest, false, false) {
		return true
	}
	if err := s.nest.reconstruct(); err != "" {
		s.err = &NestError{At: s.start, msg: err}
		return false
	}
	return true
}

// textKind is Pre for text in a pre or a listing, or in a raw element, and
// Text for the rest.
func (s *Scanner) textKind(raw string) Kind {
	if s.nest.pre > 0 || raw != "" {
		return Pre
	}
	return Text
}

// keepTag classifies a start, self closing or end tag, of type tt and with
// dropLF, and reports whether Next gives it. A tag the page's nest ignores
// leaves the pre it follows holding nothing, so the line feed after it is
// still the pre's start tag's, as x/net reads <pre><th></a> and a line
// feed: the stray <th> and </a> make no element.
func (s *Scanner) keepTag(tt html.TokenType, dropLF bool) bool {
	s.modeSet = true // no doctype first: quirks mode
	name, attrs := s.z.TagName()
	s.name, s.attrs, s.class, s.href, s.attrsRead = string(name), attrs, "", "", false
	s.fontAttr, s.encoding, s.cond, s.typeHidden = false, nil, false, false
	s.closing = tt == html.EndTagToken
	s.nest.ignored = false // a tag in a template's content leaves the page's nest alone
	kept := s.tag(tt == html.SelfClosingTagToken)
	s.chargeWork()
	if s.err != nil {
		return false
	}
	if dropLF && s.nest.ignored {
		s.dropLF = true
	}
	return kept
}

// chargeWork counts a rebuild's work as tokens, one for each element or
// entry it touched (adopt), in the page's nest and a template's.
func (s *Scanner) chargeWork() {
	for _, n := range []*nest{&s.nest, s.tmpl} {
		if n != nil && n.work > 0 {
			s.charge(n.work*BytesPerToken, s.start)
			n.work = 0
		}
	}
}

// doctype follows a doctype, with dropLF. The first doctype, before any
// other token but blanks and comments, sets the page's mode, by the
// standard's rules; any later one, and any in a Markdown block, changes
// nothing, as in a browser. A browser ignores a doctype in a pre, so the
// line feed after it is still the pre's start tag's.
func (s *Scanner) doctype(dropLF bool) {
	if !s.modeSet && !s.nest.outside {
		s.nest.quirks = doctypeQuirks(string(s.z.Text()))
	}
	s.modeSet, s.dropLF = true, dropLF
}

// tag follows the elements a tag opens or closes that change what the
// scanner gives, and reports whether Next gives the tag. A tag in foreign
// content is foreignTag's, unless it is read as HTML's. A self closing tag
// opens its element, as a browser reads <pre/> as <pre>, but an svg or a
// math, and any foreign element.
func (s *Scanner) tag(selfClosing bool) bool {
	n := s.active()
	if s.foreignToken(n, true, !s.closing) {
		if kept, html := s.foreignTag(n, selfClosing); !html {
			return kept && s.tmpl == nil
		}
	}
	s.rawText()
	if s.tmpl != nil {
		return s.templateTag(selfClosing)
	}
	if s.name == "template" {
		if !s.closing {
			s.frames.start(s.name, false)
			s.tmpl = &nest{inert: true, quirks: s.nest.quirks, xnet: s.nest.xnet}
		}
		return false
	}
	if s.closing {
		return s.endTag()
	}
	return s.startTag(selfClosing)
}

// rawText follows a tag for the raw text after it. The tokenizer reads
// the text after a raw element's start tag raw, inside a template too, and
// a block that ends in it needs a fresh one.
func (s *Scanner) rawText() {
	switch {
	case s.closing:
		s.rawOpen = ""
	case s.name == "textarea" || hidden[s.name]:
		s.raw, s.rawOpen, s.rawFrom = s.name, s.name, s.start
	}
}

// endTag follows an HTML end tag in the page, and reports whether Next
// gives it: false when the nest refuses it.
func (s *Scanner) endTag() bool {
	s.kind = EndTag
	s.frames.end(s.name)
	return !s.refuse(s.nest.end(s.name))
}

// startTag follows an HTML start tag in the page, and reports whether
// Next gives it: false when the nest refuses it. An svg or a math opens
// foreign content, its own element in its namespace, unless it is self
// closing: a browser takes any start tag in their namespace as written.
func (s *Scanner) startTag(selfClosing bool) bool {
	s.kind = StartTag
	if s.name == "frameset" || s.name == "frame" {
		return s.frameTag()
	}
	s.frames.start(s.name, s.inputHidden())
	name, opens := nestName(s.name), !selfClosing
	if s.name == "svg" || s.name == "math" {
		name, s.foreign = foreignKey(s.name, s.name), true
	} else {
		opens = true
	}
	if s.refuse(s.nest.start(name, opens && !void[name])) {
		return false
	}
	// A line feed right after these start tags is the tag's.
	s.dropLF = s.name == "pre" || s.name == "listing" || s.name == "textarea"
	return true
}

// nestName is the nest's name for an HTML start tag of name. The standard
// reads an image start tag in the body as img ("in body", "image": change
// the token's tag name to img and reprocess it), which is void. svg's own
// image is foreign content and never comes here.
func nestName(name string) string {
	if name == "image" {
		return "img"
	}
	return name
}

// void are the elements that have no end tag and hold nothing.
var void = set(`area base br col embed hr img input keygen link meta param source track wbr`)

// set is the words of s as a set.
func set(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// NestError is the refusal of an end tag a browser may read two ways
// inside a pre or a heading, or of elements nested past the limit. At is
// the offset of the tag.
type NestError struct {
	At  int
	msg string
}

func (e *NestError) Error() string { return e.msg }

// Kind is the kind of the token.
func (s *Scanner) Kind() Kind { return s.kind }

// Start is the offset in src where the token starts. For text after the
// start tag of a pre, a listing or a textarea, the line feed that starts it
// is the tag's, as a browser reads it, and not the text's.
func (s *Scanner) Start() int { return s.start }

// End is the offset in src after the token.
func (s *Scanner) End() int { return s.end }

// Bytes is the token's bytes in src, from Start to End.
func (s *Scanner) Bytes() []byte { return s.src[s.start:s.end] }

// Name is a tag's name in lower case.
func (s *Scanner) Name() string { return s.name }

// InPre reports whether the token is inside a pre or a listing element.
func (s *Scanner) InPre() bool { return s.nest.pre > 0 }

// HeadingOpen reports whether a heading is open after the token, when the
// scanner follows headings (Headings).
func (s *Scanner) HeadingOpen() bool { return s.nest.heads > 0 }

// Class is the class attribute of a start tag, "" for none.
func (s *Scanner) Class() string {
	s.readAttrs()
	return s.class
}

// Href is the href attribute of a start tag, "" for none.
func (s *Scanner) Href() string {
	s.readAttrs()
	return s.href
}

// readAttrs reads a start tag's attributes once: the tokenizer gives a
// tag's attributes one pass only.
func (s *Scanner) readAttrs() {
	if s.attrsRead || s.kind != StartTag {
		return
	}
	s.attrsRead = true
	for more := s.attrs; more; {
		var key, val []byte
		key, val, more = s.z.TagAttr()
		s.attr(key, val)
	}
}

// attr follows a start tag's attribute key, of value val.
func (s *Scanner) attr(key, val []byte) {
	switch string(key) {
	case "class":
		s.class = string(val)
	case "href":
		s.href = string(val)
	case "color", "face", "size":
		s.fontAttr = true
	case "encoding":
		s.encoding = val
	case "requiredextensions", "systemlanguage":
		s.cond = true
	case "type":
		s.typeHidden = bytes.EqualFold(val, []byte("hidden"))
	}
}

// CommentText is the offsets of a comment's text: from after its <!-- to
// before its --> or --!>. <!--> and <!---> are empty comments, as in a
// browser. ok is false for a comment that runs to the end of the file with
// no end, which errata reads as none, as CommonMark does.
func (s *Scanner) CommentText() (start, end int, ok bool) {
	b := s.Bytes()
	start = s.start + len("<!--")
	switch {
	case bytes.HasSuffix(b, []byte("--!>")) && len(b) >= len("<!----!>"):
		return start, s.end - len("--!>"), true
	case bytes.HasSuffix(b, []byte("-->")):
		return start, max(start, s.end-len("-->")), true
	}
	return 0, 0, false
}

// Tokens is how many tokens the scan has read.
func (s *Scanner) Tokens() int64 { return s.tokens }

// Err is the refusal that stopped the scan, or nil at the end of src.
func (s *Scanner) Err() error { return s.err }

// Ignored reports whether the tag opened and closed nothing, as a browser
// ignores a stray end tag, or a cell's start tag outside a table.
func (s *Scanner) Ignored() bool { return s.nest.ignored }

// BreaksLine reports whether the token is a start or end tag of one of
// the elements a browser starts a new line at (LineTag) that opens or
// closes one, as a browser ignores a stray end tag such as </li> with no
// li open, or a tag that closes one open, as </listing> closes a div.
func (s *Scanner) BreaksLine() bool {
	return (s.kind == StartTag || s.kind == EndTag) && (LineTag(s.name) && !s.foreign && !s.nest.ignored || s.nest.closedLine)
}

// StandardOnly reports whether the scan has followed a rule of the HTML
// standard that golang.org/x/net/html v0.63.0, the browser tests' oracle,
// does not: the adoption agency took a fourth formatting element below a
// block off the stack (adopt), or the two decide a frameset apart
// (frameset.go). The browser tests compare no such page with the oracle.
func (s *Scanner) StandardOnly() bool { return s.nest.standardOnly || s.frames.standardOnly }

// FollowXNetAdoption has the scan follow golang.org/x/net/html v0.63.0,
// the browser tests' oracle, in the rules where StandardOnly says it is
// not the standard: the adoption agency takes a fourth formatting element
// below a block off the list, and x/net leaves it on the stack, where the
// standard takes it off; and a frameset takes the page by x/net's
// frameset-ok flag (frameset.go). The browser tests compare a page
// StandardOnly marks with x/net so, and no page goes uncompared. No
// reader calls it.
func (s *Scanner) FollowXNetAdoption() { s.nest.xnet = true }

// XNetMovesText reports whether, in x/net's way, text came while an
// element the adoption agency left on the stack was still open. x/net's
// tree puts that text inside the element, which stands before the block
// the agency moved, where the scan reads it in the order of the source,
// so the line breaks around it differ: such a page's read in x/net's way
// is not x/net's, and the browser tests do not compare it.
func (s *Scanner) XNetMovesText() bool { return s.nest.movedText }

// Foreign reports whether the tag is an element's of svg or math, an svg
// or a math among them, which no reader takes for the HTML element of its
// name: a td inside an svg is no cell.
func (s *Scanner) Foreign() bool { return s.foreign }

// lineTags are the elements a browser starts a new line at, or puts a cell
// or a rule between. Any other tag, a comment or an inline element such as
// <code>, <a>, <b> or <sub>, joins the text on either side of it.
var lineTags = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`address article aside blockquote br caption center dd details dialog div
		dl dt fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hr legend li main nav
		dir hgroup menu noscript ol optgroup option p pre search section summary table tbody td
		tfoot th thead tr ul`) {
		lineTags[t] = true
	}
}

// LineTag reports whether name, in lower case, is an element a browser
// starts a new line at.
func LineTag(name string) bool { return lineTags[name] }

// Unescape calls put for each piece of b, text of HTML that starts at
// offset from: a run of b as it is, with wrote false, or the text a
// character reference such as &amp; stands for, with wrote true and from
// the offset of its &. Each reference is decoded as html.UnescapeString
// decodes it, on the bytes from its & to the next, so the pass is linear. A
// piece may be empty.
func Unescape(b []byte, from int, put func(piece []byte, at int, wrote bool)) {
	first := bytes.IndexByte(b, '&')
	if first < 0 {
		put(b, from, false)
		return
	}
	put(b[:first], from, false)
	// b[i] is a &, and each pass moves i to the next one, at most once for
	// each byte of b.
	for i, passes := first, 0; i < len(b) && passes < len(b); passes++ {
		j := len(b)
		if next := bytes.IndexByte(b[i+1:], '&'); next >= 0 {
			j = i + 1 + next
		}
		seg := string(b[i:j])
		dec := html.UnescapeString(seg)
		if dec == seg {
			put(b[i:j], from+i, false)
			i = j
			continue
		}
		// The text after the reference is the same in both: what is left
		// differs, and is the reference.
		k := 0
		for k < len(seg) && k < len(dec) && seg[len(seg)-1-k] == dec[len(dec)-1-k] {
			k++
		}
		put([]byte(dec[:len(dec)-k]), from+i, true)
		put(b[j-k:j], from+j-k, false)
		i = j
	}
}
