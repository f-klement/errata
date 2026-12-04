// Package xmlparse parses an XML file into a Doc, which keeps the line of
// every element, attribute and text node as errata counts lines (lineend).
// It is the xml reader's parser, kept apart so that the dependency reader
// and the maven plugin read XML the one way the xml kind does: a plugin may
// link it, since it imports from errata only core/lineend and core/clip,
// and from the standard library only what opens no file, starts no
// program and uses no network (ADR 0029).
package xmlparse

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/clip"
	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// BytesPerNode is how many bytes of max_bytes allow one node of an XML
// file: an element, an attribute, a namespace declaration or a text node,
// counted as the builder makes them. The densest of 39 real files measured,
// MARC records from a library catalogue, hold one node for every 11.5
// bytes, so the default leaves them almost 4 times the room; a POM, a
// .csproj or an XML schema holds one for every 16 to 34. The densest file
// XML can write, text between empty elements (x<a/>), holds one for every
// 2.5 bytes, and reaches the limit at 28 MB.
//
// The limit bounds nodes, not memory, as ADR 0003 has it, and an attribute
// costs more than an element: encoding/xml builds a whole start tag before
// the builder counts its attributes. The densest shape measured so far in
// memory, an example and not a ceiling, is one start tag of 8.4 million
// attributes in 32 MiB, which peaks at 1.94 GB before it is refused; 32 MiB
// of empty elements takes 1.3 GB and the 28 MB of x<a/> 1.0 GB.
const BytesPerNode = 3

// MaxDepth is how deep elements may nest, core.MaxDepth, which every
// reader holds a file to; a test of the xml reader holds the two equal.
const MaxDepth = 1000

// Namespace is the namespace the prefix xml names in every file.
const Namespace = "http://www.w3.org/XML/1998/namespace"

// otherWay is core.OtherWay, which every refusal of a file's shape names.
const otherWay = "a regex extractor can still read the file"

// bom is core.BOM, the UTF-8 byte order mark.
const bom = "\xef\xbb\xbf"

// Doc is a parsed XML file. Its elements are in document order, the order
// of their start tags, so the elements inside one are those after it up to
// its Last. Names and namespaces are kept as ids, so a test of a name costs
// the same however long the name is.
//
// Every id, offset and line is an int32, which halves the memory a dense
// file takes: a file holds at most core's largest max_bytes, far under
// 2^31, so none of them overflows (i32).
type Doc struct {
	Elems  []Elem
	Attrs  []Attr // each element's after the one before's
	Texts  []Text
	Buf    []byte           // the text of every text node, in document order
	Spaces map[string]int32 // namespace URI to id; "", no namespace, is 0
	Names  map[string]int32 // local name to id
}

// Elem is an element.
type Elem struct {
	Space, Name  int32
	Line         int32 // the line of its start tag
	Last         int32 // the last element inside it, or itself
	Kid, Next    int32 // its first child element and its next sibling, or -1
	Attr0        int32 // its first attribute, in Attrs; see AttrsOf
	Text         int32 // its first text node, or -1
	Trim0, Trim1 int32 // its text content, trimmed: Buf[Trim0:Trim1]
}

// AttrsOf returns the range of Attrs that holds element i's attributes,
// which end where the next element's start.
func (d *Doc) AttrsOf(i int32) (int32, int32) {
	if int(i)+1 < len(d.Elems) {
		return d.Elems[i].Attr0, d.Elems[i+1].Attr0
	}
	return d.Elems[i].Attr0, i32(len(d.Attrs))
}

// Content is element i's text content, the text of every element inside
// it too, without the white space at its ends, as the xml kind reads an
// element's value.
func (d *Doc) Content(i int32) string {
	return string(d.Buf[d.Elems[i].Trim0:d.Elems[i].Trim1])
}

// Attr is an attribute that declares no namespace. Its Value is
// normalised as XML 1.0 section 3.3.3 has it with no DTD.
type Attr struct {
	Space, Name, Line int32
	Value             string
}

// Text is a text node: text and CDATA sections next to each other, up to
// a tag, a comment or a processing instruction.
type Text struct {
	Start, End int32 // Buf[Start:End]
	Line       int32
	Next       int32 // the next text node of its element, or -1
}

// i32 is n as an int32. Every n it is given counts bytes, lines or nodes of
// one file, which holds at most core's largest max_bytes.
func i32(n int) int32 {
	return int32(n) //nolint:gosec // n is below the largest max_bytes, under 2^31
}

// intern returns the id of s in m, adding it when it is new.
func intern(m map[string]int32, s string) int32 {
	id, ok := m[s]
	if !ok {
		id = i32(len(m))
		m[s] = id
	}
	return id
}

// xmlBuilder builds a Doc from encoding/xml's raw tokens. It checks
// what RawToken leaves out: that end tags match, that every prefix is
// bound, that no attribute repeats, that the file has one root element and
// no text outside it, the depth and the node limit.
//
// The decoder never reads a DTD: a <!DOCTYPE> is a directive token, which
// the builder skips. So no entity a DTD declares is expanded, internal or
// external, and none is fetched: in strict mode a reference to one is a
// syntax error. Only the five predefined entities and character references
// are read, each no longer than what it stands for.
type xmlBuilder struct {
	doc   *Doc
	data  []byte
	lines *lineCursor
	open  []openElem
	// The elements open[pending:] have no text content yet that is not
	// white space, so their trim0 is not known; solid is where the last
	// byte of buf that is not white space ends.
	pending, solid int
	inText         bool             // the token before was text, which a text token continues
	bound          map[string]int32 // each prefix in scope to its namespace's id; "" is the default
	undo           []binding        // what each declaration in scope replaced
	nodes, limit   int64
	rooted         bool
	doctype        bool // a <!DOCTYPE> came before the root
	declared       bool // the file starts with an XML declaration
}

type openElem struct {
	index           int32
	name            xml.Name // as the start tag wrote it, for its end tag
	line            int
	lastKid, lastTx int32
	undo            int // len(undo) before its declarations
}

type binding struct {
	prefix string
	id     int32
	had    bool
}

var (
	utf16BOM = [][]byte{[]byte("\xff\xfe"), []byte("\xfe\xff")}
)

// Parse reads data into a Doc, refusing more than limit nodes. Every
// pass is linear in data: the decoder reads each byte once, names and
// namespaces are hashed once where the file writes them, and an element's
// text content is a range of Buf, found as the text arrives.
func Parse(data []byte, limit int64) (*Doc, error) {
	for _, mark := range utf16BOM {
		if bytes.HasPrefix(data, mark) {
			return nil, errors.New("the file is UTF-16; errata reads XML in UTF-8 only")
		}
	}
	// A byte order mark holds no newline, so lines count the same without it.
	data = bytes.TrimPrefix(data, []byte(bom))
	b := &xmlBuilder{
		doc:   &Doc{Spaces: map[string]int32{"": 0}, Names: map[string]int32{}},
		data:  data,
		lines: newLineCursor(data),
		bound: map[string]int32{},
		limit: limit,
	}
	if err := b.read(); err != nil {
		return nil, err
	}
	return b.finish()
}

// read decodes the file a token at a time into the document.
func (b *xmlBuilder) read() error {
	d := xml.NewDecoder(bytes.NewReader(b.data))
	d.CharsetReader = ASCIIOnly(b.data)
	for {
		off := int(d.InputOffset())
		tok, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return xmlError(err, b.lines.At(int(d.InputOffset())))
		}
		if err := b.token(tok, off, int(d.InputOffset())); err != nil {
			return err
		}
	}
}

// token adds one token, which the file holds from byte off to end.
func (b *xmlBuilder) token(tok xml.Token, off, end int) error {
	switch t := tok.(type) {
	case xml.StartElement:
		return b.start(t, off, end)
	case xml.EndElement:
		return b.end(t, off)
	case xml.CharData:
		return b.chars(t, off)
	case xml.Directive:
		return b.directive(t, off)
	case xml.ProcInst:
		return b.procInst(t, off)
	default: // a comment
		b.inText = false
		return nil
	}
}

// finish refuses a file that ends inside an element or holds no root
// element, and returns the document.
func (b *xmlBuilder) finish() (*Doc, error) {
	if n := len(b.open); n > 0 {
		top := b.open[n-1]
		return nil, fmt.Errorf("the file ends before <%s>, opened at line %d, is closed", clip.Text(qname(top.name)), top.line)
	}
	if !b.rooted {
		return nil, errors.New("the file holds no root element")
	}
	return b.doc, nil
}

// ASCIIOnly is the decoder's CharsetReader for data, which it calls for
// each declaration that names an encoding other than UTF-8. A file in an
// encoding that agrees with UTF-8 on ASCII, and that holds ASCII only, reads
// the same in both, so it is read; any other is refused.
//
// Each call looks at the whole file, and keeps no cache of what it found:
// a declaration stands only at the start (procInst), so the decoder calls
// this at most twice, the second time just before procInst refuses the
// file. A cache saves only that second look. Measured over 8 MB, best of 5,
// three runs each: 200000 declarations are refused in 23 to 28 ms with a
// cache and 47 to 58 ms without; one declaration before 300000 other
// instructions, one look either way, reads in 185 to 192 ms and 205 to
// 224 ms. Before procInst read the declarations, a look for each of the
// 200000 took hours.
func ASCIIOnly(data []byte) func(string, io.Reader) (io.Reader, error) {
	return func(label string, r io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "us-ascii", "ascii", "iso-8859-1", "latin1", "iso-8859-15", "windows-1252":
			if !slices.ContainsFunc(data, func(c byte) bool { return c >= 0x80 }) {
				return r, nil
			}
		}
		return nil, fmt.Errorf("errata reads XML in UTF-8, or in an encoding such as ISO-8859-1 only when every byte is ASCII; %s", otherWay)
	}
}

// xmlError is the decoder's error, at line, cut to a length a message may
// have. line is where the decoder stopped, as lineend counts it:
// the decoder's own line counts LF only.
func xmlError(err error, line int) error {
	var se *xml.SyntaxError
	if !errors.As(err, &se) {
		return clipError(err)
	}
	msg := fmt.Sprintf("line %d: %s", line, se.Msg)
	if strings.HasPrefix(se.Msg, "invalid character entity") {
		return fmt.Errorf("%w (errata reads only the five predefined entities and character references, never an entity a DTD declares)", clipError(errors.New(msg)))
	}
	return clipError(errors.New(msg))
}

func qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// count adds n nodes and refuses them past the limit.
func (b *xmlBuilder) count(n int, line int) error {
	if b.nodes += int64(n); b.nodes > b.limit {
		return fmt.Errorf("line %d: the file holds more than %d nodes, the limit, one for every %d bytes of max_bytes; set max_bytes: higher to read a file this dense",
			line, b.limit, BytesPerNode)
	}
	return nil
}

func (b *xmlBuilder) start(t xml.StartElement, off, end int) error {
	line := b.lines.At(off)
	if err := b.admit(t, line); err != nil {
		return err
	}
	doc := b.doc
	o := openElem{index: i32(len(doc.Elems)), name: t.Name, line: line, lastKid: -1, lastTx: -1, undo: len(b.undo)}
	keys, err := b.declareAll(t.Attr, line)
	if err != nil {
		return err
	}
	space, err := b.resolve(t.Name, true, line)
	if err != nil {
		return err
	}
	el := Elem{
		Space: space, Name: intern(doc.Names, t.Name.Local), Line: i32(line),
		Last: o.index, Kid: -1, Next: -1, Text: -1, Attr0: i32(len(doc.Attrs)),
	}
	if keys, err = b.attributes(t.Attr, keys, off, end); err != nil {
		return err
	}
	if repeated(keys) {
		return fmt.Errorf("line %d: <%s> repeats an attribute or a namespace declaration", line, clip.Text(qname(t.Name)))
	}
	b.link(o.index)
	doc.Elems = append(doc.Elems, el)
	b.open = append(b.open, o)
	b.rooted, b.inText = true, false
	return nil
}

// admit refuses a start tag at line that would open a second root or go
// past MaxDepth, and counts its element and attributes.
func (b *xmlBuilder) admit(t xml.StartElement, line int) error {
	if len(b.open) == 0 && b.rooted {
		return fmt.Errorf("line %d: <%s> is a second root element; an XML file has one", line, clip.Text(qname(t.Name)))
	}
	if len(b.open) == MaxDepth {
		return tooDeep(line)
	}
	return b.count(1+len(t.Attr), line)
}

// declareAll binds the namespaces a start tag at line declares, and
// returns a key for each declaration, for repeated.
func (b *xmlBuilder) declareAll(attrs []xml.Attr, line int) ([][2]int32, error) {
	keys := make([][2]int32, 0, len(attrs))
	for _, a := range attrs {
		prefix, ok := declares(a.Name)
		if !ok {
			continue
		}
		if err := b.declare(prefix, a.Value, line); err != nil {
			return nil, err
		}
		keys = append(keys, [2]int32{-1, intern(b.doc.Names, prefix)})
	}
	return keys, nil
}

// attributes adds the attributes of the start tag from byte off to end
// that declare no namespace, and appends a key for each to keys.
func (b *xmlBuilder) attributes(attrs []xml.Attr, keys [][2]int32, off, end int) ([][2]int32, error) {
	doc := b.doc
	spans := attrSpans(b.data[off:end], len(attrs))
	for k, a := range attrs {
		if _, ok := declares(a.Name); ok {
			continue
		}
		aline := b.lines.At(off + spans[k].name)
		aspace, err := b.resolve(a.Name, false, aline)
		if err != nil {
			return nil, err
		}
		name := intern(doc.Names, a.Name.Local)
		keys = append(keys, [2]int32{aspace, name})
		value := normalise(a.Value, b.data[off+spans[k].value0:off+spans[k].value1])
		doc.Attrs = append(doc.Attrs, Attr{Space: aspace, Name: name, Line: i32(aline), Value: value})
	}
	return keys, nil
}

// link makes element index the last child of the open element, if any.
func (b *xmlBuilder) link(index int32) {
	n := len(b.open)
	if n == 0 {
		return
	}
	parent := &b.open[n-1]
	if parent.lastKid < 0 {
		b.doc.Elems[parent.index].Kid = index
	} else {
		b.doc.Elems[parent.lastKid].Next = index
	}
	parent.lastKid = index
}

// declares reports whether an attribute declares a namespace, and the
// prefix it binds, "" for the default namespace.
func declares(n xml.Name) (string, bool) {
	switch {
	case n.Space == "xmlns":
		return n.Local, true
	case n.Space == "" && n.Local == "xmlns":
		return "", true
	default:
		return "", false
	}
}

func (b *xmlBuilder) declare(prefix, uri string, line int) error {
	switch {
	case prefix == "xmlns":
		return fmt.Errorf("line %d: the prefix xmlns is reserved and cannot be declared", line)
	case prefix == "xml" && uri != Namespace:
		return fmt.Errorf("line %d: the prefix xml names %s and no other namespace", line, Namespace)
	case prefix != "" && uri == "":
		return fmt.Errorf("line %d: xmlns:%s is empty; XML 1.0 cannot unbind a prefix", line, clip.Text(prefix))
	}
	old, had := b.bound[prefix]
	b.undo = append(b.undo, binding{prefix: prefix, id: old, had: had})
	b.bound[prefix] = intern(b.doc.Spaces, uri)
	return nil
}

// resolve returns the id of a name's namespace: its prefix's, or for an
// element without one the default namespace's. An attribute without a
// prefix is in no namespace.
func (b *xmlBuilder) resolve(n xml.Name, element bool, line int) (int32, error) {
	if strings.Contains(n.Local, ":") {
		return 0, fmt.Errorf("line %d: %s has an empty prefix or local name", line, clip.Quote(n.Local))
	}
	switch {
	case n.Space == "" && !element:
		return 0, nil
	case n.Space == "xml":
		return intern(b.doc.Spaces, Namespace), nil
	case n.Space == "xmlns":
		return 0, fmt.Errorf("line %d: the prefix xmlns is reserved for namespace declarations", line)
	}
	id, ok := b.bound[n.Space]
	if !ok && n.Space != "" {
		return 0, fmt.Errorf("line %d: the prefix %s of %s is not bound; declare it with xmlns:%s", line, clip.Text(n.Space), clip.Quote(qname(n)), clip.Text(n.Space))
	}
	return id, nil
}

// repeatedPairs is how many keys repeated compares pairwise before it
// uses a map.
const repeatedPairs = 16

// repeated reports whether keys holds one key twice.
func repeated(keys [][2]int32) bool {
	if len(keys) <= repeatedPairs {
		for i := range keys {
			if slices.Contains(keys[i+1:], keys[i]) {
				return true
			}
		}
		return false
	}
	seen := make(map[[2]int32]bool, len(keys))
	for _, k := range keys {
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}

// attrSpan is where an attribute's name starts in its start tag, and the
// bytes of its value between the quotes, as the file writes them.
type attrSpan struct {
	name, value0, value1 int
}

// attrSpans returns the spans of a start tag's n attributes, in tag, the
// tag's bytes from its <, which the decoder has read and checked. A name, =
// and a quoted value come in that order, with white space around = and
// none needed between attributes, as encoding/xml reads them, and a value
// ends at the next byte of its quote.
func attrSpans(tag []byte, n int) []attrSpan {
	out := make([]attrSpan, n)
	i := tagNameEnd(tag)
	for k := range out {
		var ok bool
		if out[k], i, ok = nextAttrSpan(tag, i); !ok {
			break
		}
	}
	return out
}

// tagNameEnd is the end of the element's name in tag, which starts at its <.
func tagNameEnd(tag []byte) int {
	i := 1
	for i < len(tag) && !IsSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	return i
}

// nextAttrSpan reads the span of the attribute after byte i of tag, and
// returns the byte after its value. It reports false when tag holds no
// whole attribute there, with the span's name set and its value not.
func nextAttrSpan(tag []byte, i int) (attrSpan, int, bool) {
	var sp attrSpan
	i = skipXMLSpace(tag, i)
	sp.name = i
	eq := bytes.IndexByte(tag[i:], '=')
	if eq < 0 {
		return sp, i, false
	}
	i = skipXMLSpace(tag, i+eq+1)
	if i == len(tag) {
		return sp, i, false
	}
	q := tag[i]
	end := bytes.IndexByte(tag[i+1:], q)
	if end < 0 {
		return sp, i, false
	}
	sp.value0, sp.value1 = i+1, i+1+end
	return sp, i + end + 2, true
}

// skipXMLSpace is the index of the first byte of tag from i that is not
// white space.
func skipXMLSpace(tag []byte, i int) int {
	for i < len(tag) && IsSpace(tag[i]) {
		i++
	}
	return i
}

// normalise is an attribute's value as XML 1.0 section 3.3.3 has it with no
// DTD, where every attribute is CDATA: each tab, CR and LF the file writes
// is a space, a CRLF one space, and a character reference keeps the
// character it names. decoded is the decoder's value, which has the
// references read and the literal characters kept, and raw the value as
// written. The value is decoded again only when raw holds one of the three,
// from raw, whose references the decoder has checked.
func normalise(decoded string, raw []byte) string {
	if !slices.ContainsFunc(raw, func(c byte) bool { return c == '\t' || c == '\n' || c == '\r' }) {
		return decoded
	}
	out := make([]byte, 0, len(decoded))
	for i := 0; i < len(raw); i++ {
		out, i = normaliseAt(out, raw, i)
	}
	return string(out)
}

// normaliseAt appends what the byte of raw at i stands for, a reference
// whole, and returns the index of the last byte it read.
func normaliseAt(out, raw []byte, i int) ([]byte, int) {
	switch c := raw[i]; c {
	case '\r':
		if i+1 < len(raw) && raw[i+1] == '\n' {
			i++
		}
		return append(out, ' '), i
	case '\t', '\n':
		return append(out, ' '), i
	case '&':
		end := i + bytes.IndexByte(raw[i:], ';')
		return appendReference(out, string(raw[i+1:end])), end
	default:
		return append(out, c), i
	}
}

// predefined are the five entities XML names without a DTD.
var predefined = map[string]byte{"lt": '<', "gt": '>', "amp": '&', "apos": '\'', "quot": '"'}

// appendReference appends what a reference the decoder has checked stands
// for: a predefined entity, or a character by its number, read as the
// decoder reads it.
func appendReference(out []byte, ref string) []byte {
	if c, ok := predefined[ref]; ok {
		return append(out, c)
	}
	digits, base := ref[1:], 10
	if strings.HasPrefix(digits, "x") {
		digits, base = digits[1:], 16
	}
	n, _ := strconv.ParseUint(digits, base, 32)
	return utf8.AppendRune(out, rune(n)) //nolint:gosec // the decoder took n as a rune, so n is at most U+10FFFF
}

// directive refuses a directive XML 1.0 does not allow where it stands: the
// one a document may hold is a DOCTYPE, before the root element, once.
func (b *xmlBuilder) directive(t xml.Directive, off int) error {
	b.inText = false
	line := b.lines.At(off)
	name, rest := directiveName(t)
	switch {
	case name != "DOCTYPE":
		return fmt.Errorf("line %d: a <!%s> directive outside a <!DOCTYPE> is not well formed", line, clip.Text(name))
	case unnamed(rest):
		// doctypedecl ::= '<!DOCTYPE' S Name ...
		return fmt.Errorf("line %d: a <!DOCTYPE> with no name is not well formed; it names the root element", line)
	case b.rooted:
		return fmt.Errorf("line %d: a <!DOCTYPE> after the root element starts is not well formed; it comes before the root", line)
	case b.doctype:
		return fmt.Errorf("line %d: a second <!DOCTYPE> is not well formed", line)
	}
	b.doctype = true
	return nil
}

// directiveName splits a directive into the ASCII letters that start it
// and the rest.
func directiveName(t xml.Directive) (string, []byte) {
	end := bytes.IndexFunc(t, func(r rune) bool { return ('A' > r || r > 'Z') && ('a' > r || r > 'z') })
	if end < 0 {
		end = len(t)
	}
	return string(t[:end]), t[end:]
}

// unnamed reports whether rest, what follows DOCTYPE, lacks the white space
// and the name that come next.
func unnamed(rest []byte) bool {
	named := bytes.TrimLeftFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	return len(named) == len(rest) || len(named) == 0 || !IsNameStart(firstRune(string(named[:min(len(named), utf8.UTFMax)])))
}

// procInst refuses a processing instruction XML 1.0 does not allow where
// it stands: the XML declaration only at the very start of the file, once,
// and the target xml in any case for nothing else (sections 2.6 and 2.8).
// data has its byte order mark cut, so the start is offset 0. The decoder
// has read a declaration's encoding before this sees it, so a file of many
// is refused at the second, after one look at the file (ASCIIOnly).
func (b *xmlBuilder) procInst(t xml.ProcInst, off int) error {
	b.inText = false
	if !strings.EqualFold(t.Target, "xml") {
		return nil
	}
	line := b.lines.At(off)
	switch {
	case t.Target != "xml":
		return fmt.Errorf("line %d: the processing instruction target %s is reserved for the XML declaration", line, clip.Quote(t.Target))
	case b.declared:
		return fmt.Errorf("line %d: a second XML declaration is not well formed", line)
	case off != 0:
		return fmt.Errorf("line %d: an XML declaration after the start of the file is not well formed; it comes first, before any blank", line)
	}
	b.declared = true
	return nil
}

func (b *xmlBuilder) end(t xml.EndElement, off int) error {
	n := len(b.open)
	if n == 0 {
		return fmt.Errorf("line %d: </%s> closes no element", b.lines.At(off), clip.Text(qname(t.Name)))
	}
	top := b.open[n-1]
	if t.Name != top.name {
		return fmt.Errorf("line %d: </%s> closes <%s>, opened at line %d", b.lines.At(off), clip.Text(qname(t.Name)), clip.Text(qname(top.name)), top.line)
	}
	el := &b.doc.Elems[top.index]
	if n-1 >= b.pending {
		// Nothing but white space inside it.
		el.Trim0, el.Trim1 = i32(len(b.doc.Buf)), i32(len(b.doc.Buf))
	} else {
		el.Trim1 = i32(b.solid)
	}
	el.Last = i32(len(b.doc.Elems) - 1)
	for len(b.undo) > top.undo {
		u := b.undo[len(b.undo)-1]
		if u.had {
			b.bound[u.prefix] = u.id
		} else {
			delete(b.bound, u.prefix)
		}
		b.undo = b.undo[:len(b.undo)-1]
	}
	b.open = b.open[:n-1]
	b.pending = min(b.pending, n-1)
	b.inText = false
	return nil
}

func (b *xmlBuilder) chars(t xml.CharData, off int) error {
	if len(t) == 0 {
		return nil
	}
	first := slices.IndexFunc(t, func(c byte) bool { return !IsSpace(c) })
	n := len(b.open)
	if n == 0 {
		if first >= 0 {
			return fmt.Errorf("line %d: text outside the root element", b.lines.At(off+first))
		}
		return nil
	}
	doc := b.doc
	start := len(doc.Buf)
	if !b.inText {
		if err := b.openText(start, off); err != nil {
			return err
		}
	}
	doc.Buf = append(doc.Buf, t...)
	doc.Texts[len(doc.Texts)-1].End = i32(len(doc.Buf))
	if first >= 0 {
		b.solidText(t, start, first)
	}
	b.inText = true
	return nil
}

// openText adds a text node, from byte start of buf and byte off of the
// file, as the last text of the open element.
func (b *xmlBuilder) openText(start, off int) error {
	doc := b.doc
	line := b.lines.At(off)
	if err := b.count(1, line); err != nil {
		return err
	}
	idx := i32(len(doc.Texts))
	doc.Texts = append(doc.Texts, Text{Start: i32(start), Line: i32(line), Next: -1})
	o := &b.open[len(b.open)-1]
	if o.lastTx < 0 {
		doc.Elems[o.index].Text = idx
	} else {
		doc.Texts[o.lastTx].Next = idx
	}
	o.lastTx = idx
	return nil
}

// solidText marks text t, from byte start of buf, whose first byte that is
// not white space is first: the open elements still waiting for one start
// their trimmed text there, and the trimmed text of each ends after t's
// last such byte.
func (b *xmlBuilder) solidText(t xml.CharData, start, first int) {
	doc := b.doc
	for _, o := range b.open[b.pending:] {
		doc.Elems[o.index].Trim0 = i32(start + first)
	}
	b.pending = len(b.open)
	last := len(t) - 1
	for IsSpace(t[last]) {
		last--
	}
	b.solid = start + last + 1
}

// firstRune is the first rune of s.
func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// lineCursor is core.LineCursor: the line of an offset, counted from the
// offset asked before, so a pass that asks in order counts each byte once.
type lineCursor struct {
	data []byte
	off  int
	line int
}

func newLineCursor(data []byte) *lineCursor { return &lineCursor{data: data, line: 1} }

// At returns the line, counted from 1, that holds byte offset off. An
// offset before the one asked before counts back.
func (c *lineCursor) At(off int) int {
	if off >= c.off {
		c.line += lineend.Count(c.data, c.off, off)
	} else {
		c.line -= lineend.Count(c.data, off, c.off)
	}
	c.off = off
	return c.line
}

// clipError is core.ClipError: the message of a library's error, which may
// quote file text, cut to four times clip.MaxQuote bytes.
func clipError(err error) error {
	if msg := err.Error(); len(msg) > 4*clip.MaxQuote {
		return errors.New(clip.Cut(msg, 4*clip.MaxQuote))
	}
	return err
}

// tooDeep is core.TooDeep, the depth refusal of every format, at the line
// that crosses it.
func tooDeep(line int) error {
	return fmt.Errorf("line %d: nested more than %d levels deep, the limit; %s", line, MaxDepth, otherWay)
}

// IsSpace reports whether b is white space as XML and XPath write it.
func IsSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// nameStarts is NameStartChar of XML 1.0 fifth edition and XML Namespaces,
// without the colon, as ranges in ascending order.
var nameStarts = [][2]rune{
	{'A', 'Z'}, {'_', '_'}, {'a', 'z'},
	{0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D}, {0x37F, 0x1FFF},
	{0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF},
	{0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF},
}

// nameRunes is what NameChar adds to NameStartChar, as ranges in ascending
// order.
var nameRunes = [][2]rune{
	{'-', '.'}, {'0', '9'}, {0xB7, 0xB7}, {0x300, 0x36F}, {0x203F, 0x2040},
}

// inRanges reports whether r lies in one of ranges, which ascend.
func inRanges(r rune, ranges [][2]rune) bool {
	for _, rg := range ranges {
		if r < rg[0] {
			return false
		}
		if r <= rg[1] {
			return true
		}
	}
	return false
}

// IsNameStart reports whether r may start a name without a colon (NCName),
// as XML 1.0 fifth edition and XML Namespaces define it.
func IsNameStart(r rune) bool {
	return inRanges(r, nameStarts)
}

// IsNameRune reports whether r may follow the start of a name without a
// colon.
func IsNameRune(r rune) bool {
	return IsNameStart(r) || inRanges(r, nameRunes)
}
