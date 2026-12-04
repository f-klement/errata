package jsonl

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	ej "github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The rule every refusal here keeps: errata returns a value only where every
// reader of JSON Lines (jsonlines.org) and NDJSON 1.0 (github.com/ndjson/
// ndjson-spec) reads the same document from the line, a number taken as the
// text the line writes. Where readers differ,
// the file is refused, naming the line, since a refusal makes the rule
// unknown and a value one reader does not see would make it wrong:
//
//   - A blank line. JSON Lines allows none ("a blank line is not" a JSON
//     value), and NDJSON's parser "MAY silently ignore empty lines" (3.2).
//   - A CR that no LF follows, but as the file's last byte. errata ends a
//     line there (lineend), a reader that splits at LF does not, and
//     NDJSON's texts "MUST NOT contain newlines or carriage returns" (3.1).
//     A CRLF is one line end in both specs and is read as one, and so is a
//     CR that ends the file, which Python, Node, jq and Go read as one.
//   - U+0085, U+2028 or U+2029. JSON allows each in a string (RFC 8259, 7),
//     Node's readline ends a line at U+2028 and U+2029, and Python's
//     str.splitlines at all three.
//   - A byte order mark. JSON Lines says it "must NOT be included", RFC 8259
//     (8.1) lets a parser ignore one or refuse it.
//   - Bytes that are not UTF-8, which both specs require: encoding/json
//     reads each as U+FFFD, Python refuses the file.
//   - A \u escape of a surrogate that no other half pairs with: it is no
//     character, so errata's text could only be U+FFFD, encoding/json's
//     reading, where Python and JavaScript keep the half.
//   - A record separator (U+001E) opening a line: a JSON text sequence (RFC
//     7464), which is another format.
//
// A line that is not one JSON document is refused by the json kind's
// parser, as are a repeated key, whose winner differs between readers, and
// a depth past core.MaxDepth. A number keeps the text the file wrote, as the
// json kind's does, so 12345678901234567890 is that text and not the float64
// a JavaScript reader rounds it to. The last line's LF is optional, as JSON
// Lines says; NDJSON writes one, and its absence changes no document.

// reading is the values of one extract request, over its files in order.
// Its counts hold the values together to wire.MaxValues and max_bytes, and
// its spent shares the filter work of core's path reading across every
// document, as a file set's files share it in the json kind.
type reading struct {
	s       spec
	limit   int64
	cond    string
	spent   *core.Spent
	out     []wire.Value
	values  int
	bytes   int64
	matched bool // a document matched the spec's where
}

// newReading is a reading of s with the request's max_bytes.
func newReading(s spec, maxBytes int64) *reading {
	return &reading{s: s, limit: maxBytes, cond: s.condition(), spent: &core.Spent{}, out: []wire.Value{}}
}

// file adds the values of f: each line's document is parsed and read on its
// own, in the file's order. It bounds the work first, as the json kind
// does: the file is refused when the parser could build more nodes from it
// than max_bytes allows.
func (r *reading) file(f wire.File) error {
	if err := vouch(f); err != nil {
		return err
	}
	if err := (core.Source{File: f.Path, Limit: r.limit}).CheckNodes(f.Data, core.JSONFormat); err != nil {
		return err
	}
	data := f.Data
	for start, n := 0, 1; start < len(data); n++ {
		next := len(data)
		end := bytes.IndexByte(data[start:], '\n')
		if end >= 0 {
			end += start
			next = end + 1
		} else {
			end = next
		}
		if err := r.line(f, n, data[start:end]); err != nil {
			return err
		}
		start = next
	}
	return nil
}

// vouch refuses a file that starts with a byte order mark or is not UTF-8.
func vouch(f wire.File) error {
	if bytes.HasPrefix(f.Data, []byte(core.BOM)) {
		return fmt.Errorf("%s:1: the file starts with a byte order mark, which JSON Lines forbids and JSON readers either skip or refuse; save the file without it", f.Path)
	}
	if at := invalidUTF8(f.Data); at >= 0 {
		return fmt.Errorf("%s:%d: %s", f.Path, core.LineOf(f.Data, at), core.NotUTF8)
	}
	return nil
}

// invalidUTF8 is the offset of the first byte of data that is not UTF-8,
// or -1 when it all is.
func invalidUTF8(data []byte) int {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

// line adds the values of line n of f, text without its LF: its document
// read as the json kind reads a file's, when it holds the spec's where.
func (r *reading) line(f wire.File, n int, text []byte) error {
	doc, err := lineDocument(f, n, text)
	if err != nil {
		return err
	}
	keep, err := r.s.keeps(doc)
	if err != nil {
		return fmt.Errorf("%s:%d: %w", f.Path, n, err)
	}
	if !keep {
		return nil
	}
	r.matched = true
	shift(doc, n-1)
	vs, err := core.Source{File: f.Path, Limit: r.limit}.EmbeddedValues(r.s.path, core.Embedding{}, core.Reading{Last: n, Maps: r.s.maps, Fields: r.s.recordsOf}, r.spent, doc)
	if err != nil {
		return err
	}
	for _, v := range vs {
		if err := r.add(v, n); err != nil {
			return err
		}
	}
	return nil
}

// lineDocument is the JSON document of line n of f, text without its LF,
// or the refusal of the line, naming f and n. A first line the parser
// refuses in a file that is one JSON document names the json kind.
func lineDocument(f wire.File, n int, text []byte) (*core.Node, error) {
	doc, err := document(text)
	if err == nil {
		return doc, nil
	}
	var unparsed parseError
	if n == 1 && errors.As(err, &unparsed) && oneDocument(f.Data) {
		return nil, fmt.Errorf("%s:1: the first line opens a JSON document that a later line closes, so the file is one JSON document, not JSON Lines; read it with the json kind", f.Path)
	}
	return nil, fmt.Errorf("%s:%d: %w", f.Path, n, err)
}

// document is the JSON document of one line, text without its LF, or why
// errata cannot vouch that every reader reads that document from it.
func document(text []byte) (*core.Node, error) {
	text = bytes.TrimSuffix(text, []byte("\r"))
	if err := lineEnds(text); err != nil {
		return nil, err
	}
	// The parser refuses a \u escape of a lone surrogate (core.LoneHalf).
	doc, err := ej.Parse(text)
	if err != nil {
		// Every node of a line's document is on its line 1, which the
		// reply's line names already.
		return nil, parseError{strings.TrimPrefix(err.Error(), "line 1: ")}
	}
	return doc, nil
}

// parseError is a line the json kind's parser refused: the one refusal
// that a file of one document across lines, which the json kind reads,
// gives its first line.
type parseError struct{ reason string }

func (e parseError) Error() string { return e.reason }

// lineEnds refuses a line that readers split differently, or that is not a
// line of JSON Lines: a blank one, one holding a CR or a character some
// reader ends a line at, and one a record separator opens.
func lineEnds(text []byte) error {
	switch {
	case len(bytes.Trim(text, " \t")) == 0:
		return errors.New("a blank line, which JSON Lines does not allow and an NDJSON reader may skip or refuse; remove it")
	case bytes.IndexByte(text, '\r') >= 0:
		return errors.New("a CR that no LF follows: errata ends a line there, and a reader that splits lines at LF does not")
	case text[0] == 0x1e:
		return errors.New("the line starts with a record separator, U+001E, so the file is a JSON text sequence (RFC 7464), not JSON Lines")
	}
	for _, sep := range separators {
		if bytes.Contains(text, []byte(sep.char)) {
			return fmt.Errorf("the line holds %s, at which some readers end a line, such as %s, and others do not; write it as a \\u escape", strconv.QuoteToASCII(sep.char), sep.reader)
		}
	}
	return nil
}

// separators are the characters JSON allows raw in a string at which a
// reader ends a line, each with one reader that does.
var separators = []struct{ char, reader string }{
	{"\u0085", "Python's str.splitlines"},
	{"\u2028", "Node's readline"},
	{"\u2029", "Node's readline"},
}

// oneDocument reports whether data is one JSON document, as the json kind
// reads a file.
func oneDocument(data []byte) bool {
	_, err := ej.Parse(data)
	return err == nil
}

// keeps reports whether doc holds the spec's where: a top level member of
// each where key that is a string of its text. A where key that names a
// number, a bool or null refuses the document: the config gives where's
// values as text, so where: {active: true} arrives as "true", and a
// document that does not match it would read as one without the member,
// which allow_empty can turn into a pass. A filter in the path compares
// such a member by its type instead.
func (s spec) keeps(doc *core.Node) (bool, error) {
	keep := true
	for _, kv := range s.where {
		m := doc.Field[kv.Key]
		switch {
		case doc.Shape != core.Mapping || m == nil || m.Shape != core.Scalar:
			keep = false
		case m.Type != core.TypeString:
			return false, fmt.Errorf("where names the member %q, which is %s here, not a string; where matches strings alone, so compare the member in a filter of the path%s", kv.Key, typed(m), example(kv.Key, m))
		case m.Text != kv.Value:
			keep = false
		}
	}
	return keep, nil
}

// typed names the scalar m that is not a string, with its type: the number
// 1, the bool true, null.
func typed(m *core.Node) string {
	if m.Type == core.TypeNumber {
		return "the number " + m.Text
	}
	if m.Type == core.TypeBool {
		return "the bool " + m.Text
	}
	return "null"
}

// example is the filter that compares the member key with m, as the
// refusal of a where on m offers it, or nothing when the key or m's text
// is longer than core reads in a filter, since such an example would not
// parse.
func example(key string, m *core.Node) string {
	if len(key) > core.MaxLiteral || len(m.Text) > core.MaxLiteral {
		return ""
	}
	return ", such as [?@" + step(key) + " == " + m.Text + "]"
}

// step writes key as a filter's step after @, as the path grammar reads
// it: .key for a name it reads bare, and ['key'] for any other, with a
// quote, a backslash and a control character escaped.
func step(key string) string {
	if bare(key) {
		return "." + key
	}
	var b strings.Builder
	b.WriteString("['")
	for _, r := range key {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("']")
	return b.String()
}

// bare reports whether the path grammar reads key written after a dot: a
// letter, an underscore or a character past ASCII first, and after it
// those, digits and hyphens.
func bare(key string) bool {
	for i, r := range key {
		if !nameFirst(r) && (i == 0 || !nameNext(r)) {
			return false
		}
	}
	return key != ""
}

// nameFirst reports whether a bare key can start with r.
func nameFirst(r rune) bool {
	return r == '_' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || r >= utf8.RuneSelf
}

// nameNext reports whether a bare key holds r after its first character,
// though it cannot start with it.
func nameNext(r rune) bool {
	return '0' <= r && r <= '9' || r == '-'
}

// shift moves every node of doc down by lines, from its document's line 1
// to the file's line, so core places values and names lines in messages as
// the file numbers them.
func shift(doc *core.Node, lines int) {
	doc.Line += lines
	for _, v := range doc.Vals {
		shift(v, lines)
	}
	for _, it := range doc.Items {
		shift(it, lines)
	}
}

// add adds v, found on line n, to the reply, and refuses the values past
// wire.MaxValues or max_bytes in all, counted as errata counts them: each
// node of a mapping, and the bytes of its keys and scalars, of the key and
// of the condition. A record's key is its line.
func (r *reading) add(v check.Value, n int) error {
	w := wire.Value{File: v.At.File, Line: v.At.Line}
	nodes, size := 1, int64(len(v.Text))
	if v.Data != nil {
		w.Data = toNode(v.Data)
		nodes, size = v.Data.Size()
	} else {
		text := v.Text
		w.Text = &text
	}
	if r.s.as == "record" {
		key := strconv.Itoa(n)
		w.Key, size = &key, size+int64(len(key))
	}
	if r.cond != "" {
		w.Condition, size = &r.cond, size+int64(len(r.cond))
	}
	if r.values += nodes; r.values > wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the path or where", w.File, n, wire.MaxValues)
	}
	if r.bytes += size; r.bytes > r.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the path or where, or set max_bytes: higher", w.File, n, r.limit)
	}
	r.out = append(r.out, w)
	return nil
}

// toNode is d as a reply carries it.
func toNode(d *check.Data) *wire.Node {
	n := &wire.Node{Line: d.At.Line}
	switch d.Kind {
	case check.DataScalar:
		text := d.Text
		n.Scalar = &text
	case check.DataMap:
		n.Map = make([]wire.Pair, len(d.Keys))
		for i, k := range d.Keys {
			n.Map[i] = wire.Pair{Key: k, Value: *toNode(d.Items[i])}
		}
	default:
		n.List = make([]wire.Node, len(d.Items))
		for i, it := range d.Items {
			n.List[i] = *toNode(it)
		}
	}
	return n
}
