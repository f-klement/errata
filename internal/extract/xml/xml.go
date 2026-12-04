// Package xml is the xml extractor: the values a path of an XPath 1.0
// subset selects in an XML file.
package xml

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/xmlparse"
)

// Spec returns the values Path selects in File, an XML file. Path is the
// XPath 1.0 subset in xpath.go. Namespaces binds the prefixes Path uses to
// namespace URIs; a file's own prefixes do not count, since a file may bind
// any prefix to any namespace. An element's value is its text content, the
// text of every element inside it too, without the white space at its ends;
// an attribute's is its value, with each tab, CR and LF written in it read
// as a space (normalise), and text()'s the text as the file has it. Lines
// end as XML 1.0 section 2.11 ends them, at a CRLF, a lone CR or a LF,
// which is the rule every reader numbers lines by (core.LineCursor).
type Spec struct {
	core.OneFile
	Path       string            `json:"path"`
	Namespaces map[string]string `json:"namespaces,omitempty"`
}

// Kind is the xml kind, which a rule writes under the key xml.
var Kind = core.Kind[Spec]{Key: "xml", Place: Place, Resolve: Resolve, Describe: Describe}

// Place is x with only what decides where it reads: the file cleaned, and
// no max_bytes, since a limit does not change what is read.
func Place(x Spec) Spec {
	x.OneFile = x.Place()
	return x
}

// Resolve is x with its max_bytes written out and its namespaces copied,
// for errata list.
func Resolve(x Spec) Spec {
	x.Namespaces = maps.Clone(x.Namespaces)
	x.OneFile = x.Resolved()
	return x
}

// Describe is what the kind's extractor returns: flat values, each literal.
func Describe(Spec) check.Description {
	return check.Description{Label: "xml"}
}

// xmlExtractor reads the values its path selects in an XML file.
type xmlExtractor struct {
	core.Source
	path xpath
}

// Build checks x and returns its extractor.
func Build(x Spec) (check.Extractor, error) {
	src, err := x.Check(Kind.Key)
	if err != nil {
		return nil, err
	}
	if err := checkNamespaces(x.Namespaces); err != nil {
		return nil, fmt.Errorf("xml: %w", err)
	}
	if x.Path == "" {
		return nil, errors.New("xml: path is required; write one from the root, such as /project/version")
	}
	p, err := parseXPath(x.Path, x.Namespaces)
	if err != nil {
		return nil, fmt.Errorf("xml: %w", err)
	}
	return xmlExtractor{Source: src, path: p}, nil
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e xmlExtractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract reads the file under root and returns every value its path
// selects.
func (e xmlExtractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return core.ExtractOne(ctx, root, e.Source, e)
}

// FromShared is FromData: a read of an XML file has its own node budget,
// and spends none of a set's.
func (e xmlExtractor) FromShared(data []byte, _ *core.Spent) ([]check.Value, error) {
	return e.FromData(data)
}

// FromData returns the values in data, the bytes of the file, as Extract
// does once it has read them.
func (e xmlExtractor) FromData(data []byte) ([]check.Value, error) {
	doc, err := parseXML(data, e.Limit/xmlparse.BytesPerNode)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	return e.fromDoc(doc)
}

// fromDoc returns the values the path selects from doc.
func (e xmlExtractor) fromDoc(doc *xmlDoc) ([]check.Value, error) {
	kind, ids, err := e.path.eval(doc)
	switch {
	case errors.Is(err, core.ErrTooManyValues):
		return nil, core.TooManyValues(e.File)
	case err != nil:
		return nil, fmt.Errorf("%s: path %s: %w", e.File, core.Quote(e.path.text), err)
	}
	return e.values(doc, kind, ids)
}

// values turns the nodes the path selected into values, refusing them when
// they hold more bytes in all than max_bytes. An element's text holds the
// text of every element inside it, so a path that selects nested elements
// can return the same text many times over.
func (e xmlExtractor) values(doc *xmlDoc, kind xstepKind, ids []int32) ([]check.Value, error) {
	var total int64
	for _, i := range ids {
		if total += int64(doc.size(kind, i)); total > e.Limit {
			return nil, fmt.Errorf("%s: the values the path selects hold more than %d bytes in all, the extractor's max_bytes; an element's value holds the text of every element inside it, so narrow the path, or set max_bytes: higher", e.File, e.Limit)
		}
	}
	out := make([]check.Value, 0, len(ids))
	for _, i := range ids {
		text, line := doc.value(kind, i)
		out = append(out, check.Value{Text: text, At: check.Location{File: e.File, Line: int(line)}})
	}
	return out, nil
}

// size is the length of the value of node i of the kind a step selects.
func (d *xmlDoc) size(kind xstepKind, i int32) int {
	switch kind {
	case xAttribute:
		return len(d.Attrs[i].Value)
	case xText:
		return int(d.Texts[i].End - d.Texts[i].Start)
	default:
		return int(d.Elems[i].Trim1 - d.Elems[i].Trim0)
	}
}

// value is the value of node i of the kind a step selects, and its line.
func (d *xmlDoc) value(kind xstepKind, i int32) (string, int32) {
	switch kind {
	case xAttribute:
		return d.Attrs[i].Value, d.Attrs[i].Line
	case xText:
		t := d.Texts[i]
		return string(d.Buf[t.Start:t.End]), t.Line
	default:
		el := d.Elems[i]
		return string(d.Buf[el.Trim0:el.Trim1]), el.Line
	}
}

// xmlDoc is a parsed XML file (xmlparse.Doc) with the limits a path's
// evaluation keeps to.
type xmlDoc struct {
	*xmlparse.Doc
	// valueLimit and workLimit replace maxValues and maxFilterBytes when
	// set, so a test reaches each limit with a small file; zero, as in
	// every document errata parses, is the constant.
	valueLimit int
	workLimit  int64
}

// parseXML reads data into an xmlDoc, refusing more than limit nodes.
func parseXML(data []byte, limit int64) (*xmlDoc, error) {
	d, err := xmlparse.Parse(data, limit)
	if err != nil {
		return nil, err
	}
	return &xmlDoc{Doc: d}, nil
}

// valuesAllowed is the most nodes one step of a path may select.
func (d *xmlDoc) valuesAllowed() int {
	if d.valueLimit > 0 {
		return d.valueLimit
	}
	return core.MaxValues
}

// workAllowed is the most work a path's comparisons may cost, in bytes.
func (d *xmlDoc) workAllowed() int64 {
	if d.workLimit > 0 {
		return d.workLimit
	}
	return core.MaxFilterBytes
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// firstRune is the first rune of s.
func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}
