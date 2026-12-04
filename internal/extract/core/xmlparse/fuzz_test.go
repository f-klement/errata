package xmlparse

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// refElem is an element as encoding/xml's Token reads it, with names
// translated to namespaces and end tags checked, independent of errata's
// builder.
type refElem struct {
	space, local string
	line         int
	attrs        []string // space, local, value and line of each, joined
	text         []byte   // the text of every text token inside it
	texts        []string // its text nodes' text and line, joined
}

// rawAttr finds each attribute's name and quoted value in a start tag. No
// blank need stand before a name, since encoding/xml reads <a b=""c="">.
var rawAttr = regexp.MustCompile(`([^ \t\r\n=/><"']+)[ \t\r\n]*=[ \t\r\n]*("[^"]*"|'[^']*')`)

// lineEnds writes each XML line end, CRLF, CR or LF, as one LF.
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// xmlLineCount is the number of lines of data as XML counts them.
func xmlLineCount(data []byte) int {
	return strings.Count(lineEnds.Replace(string(data)), "\n") + 1
}

// refAttrValue is a quoted attribute value as XML 1.0 section 3.3.3 reads
// it: each literal tab, CR, LF and CRLF made a space first, then the
// references read, by encoding/xml from a document of its own.
func refAttrValue(t *testing.T, quoted []byte) string {
	t.Helper()
	q, raw := quoted[0], string(quoted[1:len(quoted)-1])
	raw = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(raw)
	tok, err := xml.NewDecoder(strings.NewReader("<x a=" + string(q) + raw + string(q) + "/>")).RawToken()
	if err != nil {
		t.Fatalf("the value %q alone does not read: %v", quoted, err)
	}
	return tok.(xml.StartElement).Attr[0].Value
}

// refParse reads data with Token, as a check of what errata's builder makes
// of it through RawToken.
func refParse(t *testing.T, data []byte) ([]*refElem, error) {
	t.Helper()
	data = core.DropBOM(data)
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = ASCIIOnly(data)
	lineAt := func(off int) int { return xmlLineCount(data[:off]) }
	var all, open []*refElem
	inText := false
	for {
		off := int(d.InputOffset())
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		switch tk := tok.(type) {
		case xml.StartElement:
			el := &refElem{space: tk.Name.Space, local: tk.Name.Local, line: lineAt(off)}
			tag := data[off:d.InputOffset()]
			found := rawAttr.FindAllSubmatchIndex(tag, -1)
			if len(found) != len(tk.Attr) {
				t.Fatalf("the oracle finds %d attributes in %q, Token %d", len(found), tag, len(tk.Attr))
			}
			for i, a := range tk.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					continue
				}
				value := refAttrValue(t, tag[found[i][4]:found[i][5]])
				el.attrs = append(el.attrs, strings.Join([]string{a.Name.Space, a.Name.Local, value, strconv.Itoa(lineAt(off + found[i][2]))}, "|"))
			}
			all = append(all, el)
			open = append(open, el)
			inText = false
		case xml.EndElement:
			open = open[:len(open)-1]
			inText = false
		case xml.CharData:
			if len(open) == 0 || len(tk) == 0 {
				continue
			}
			for _, el := range open {
				el.text = append(el.text, tk...)
			}
			top := open[len(open)-1]
			if inText {
				// The line follows the last bar: the text may hold bars of
				// its own, the line number none.
				last := len(top.texts) - 1
				bar := strings.LastIndexByte(top.texts[last], '|')
				top.texts[last] = top.texts[last][:bar] + string(tk) + top.texts[last][bar:]
			} else {
				top.texts = append(top.texts, string(tk)+"|"+strconv.Itoa(lineAt(off)))
			}
			inText = true
		default:
			inText = false
		}
	}
}

// A file Parse reads, encoding/xml's Token reads too, element for element:
// the same namespaces, names, lines, attributes and text nodes, and the
// same text content, trimmed. Every node's line lies inside the file.
func FuzzParse(f *testing.F) {
	f.Add([]byte("<shop id='s1' xml:lang='en'>\n  <item sku='a1'>\n    <name> Ball </name>\n  </item>\n  <note>a <b>bold</b> word<!-- split -->, then <![CDATA[<raw>]]> &amp; &#x41;</note>\n</shop>"))
	f.Add([]byte("<project xmlns='http://maven.apache.org/POM/4.0.0'>\n<dependencies><dependency><artifactId>guava</artifactId><version>33.0</version></dependency></dependencies></project>"))
	f.Add([]byte("<a xmlns='urn:m' xmlns:n='urn:n'><n:b n:c='1' c='2'>x<![CDATA[y]]>z<!---->w</n:b><b xmlns=''/></a>"))
	f.Add([]byte("\xef\xbb\xbf<?xml version='1.0' encoding='latin1'?>\r\n<a\r\n b = 'x'\r\n/>"))
	f.Add([]byte("<!DOCTYPE a [<!ENTITY e 'x'>]><a>&e;&amp;&#x41;</a>"))
	f.Add([]byte("<a><a><a/></a><a/></a>"))
	f.Add([]byte("<a>\n</b>"))
	f.Add([]byte("<a xmlns:n='urn:n' xmlns:m='urn:m'><n:b m:x='1'><n:b m:x='2'/></n:b></a>"))
	f.Add([]byte("<a>x<a>y</a><b>1</b></a>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := Parse(data, core.DefaultMaxBytes/BytesPerNode)
		if err != nil {
			return
		}
		ref, err := refParse(t, data)
		if err != nil {
			t.Fatalf("errata reads the file, Token refuses it: %v", err)
		}
		if len(ref) != len(doc.Elems) {
			t.Fatalf("%d elements, Token %d", len(doc.Elems), len(ref))
		}
		spaces, names := reverse(doc.Spaces), reverse(doc.Names)
		for i, el := range doc.Elems {
			r := ref[i]
			if spaces[el.Space] != r.space || names[el.Name] != r.local || int(el.Line) != r.line {
				t.Fatalf("element %d is {%s}%s at line %d, Token's {%s}%s at line %d", i, spaces[el.Space], names[el.Name], el.Line, r.space, r.local, r.line)
			}
			var attrs []string
			a0, a1 := doc.AttrsOf(int32(i))
			for _, a := range doc.Attrs[a0:a1] {
				attrs = append(attrs, strings.Join([]string{spaces[a.Space], names[a.Name], a.Value, strconv.Itoa(int(a.Line))}, "|"))
			}
			if !reflect.DeepEqual(attrs, r.attrs) {
				t.Fatalf("element %d has attributes %q, Token's %q", i, attrs, r.attrs)
			}
			var texts []string
			for k := el.Text; k >= 0; k = doc.Texts[k].Next {
				tx := doc.Texts[k]
				texts = append(texts, string(doc.Buf[tx.Start:tx.End])+"|"+strconv.Itoa(int(tx.Line)))
			}
			if !reflect.DeepEqual(texts, r.texts) {
				t.Fatalf("element %d has text nodes %q, Token's %q", i, texts, r.texts)
			}
			if got, want := string(doc.Buf[el.Trim0:el.Trim1]), strings.Trim(string(r.text), " \t\r\n"); got != want {
				t.Fatalf("element %d holds %q, Token's text %q", i, got, want)
			}
		}
	})
}

// reverse lists the strings of an intern map by id.
func reverse(m map[string]int32) []string {
	out := make([]string, len(m))
	for s, id := range m {
		out[id] = s
	}
	return out
}
