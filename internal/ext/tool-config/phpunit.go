package toolconfig

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// resolvePHPUnit reads the key from the configuration PHPUnit takes in
// dir: an attribute of the root element, <phpunit>, such as bootstrap, or
// php.<element>.<name>, the value attribute of the element of <php> with
// that name, such as php.ini.memory_limit for <ini name="memory_limit"
// value="-1"/>. PHPUnit sets an <env> without force="true" only when the
// environment does not; the plugin assumes it does not.
func resolvePHPUnit(l *lookup) (*node, string, error) {
	f, ok := l.nearest()
	if !ok {
		return nil, l.nowhere("no configuration, its defaults and the command line"), nil
	}
	name := path.Clean(f.Path)
	if err := l.charge(f); err != nil {
		return nil, "", err
	}
	key := l.s.path
	if len(key) != 1 && (len(key) != 3 || key[0] != "php") {
		return nil, "", fmt.Errorf("key %s is neither an attribute of <phpunit> nor php.<element>.<name>", quoted(l.s.key))
	}
	n, err := phpunitValue(f.Data, key)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", name, err)
	}
	if n == nil {
		return nil, l.unset(name, "its default"), nil
	}
	n.file = name
	return n, "", nil
}

// phpunitValue is the node the key names in a PHPUnit configuration, nil
// when the file does not set it.
func phpunitValue(data []byte, key []string) (*node, error) {
	r := &phpunitReader{data: data, key: key, starts: lines(lineStarts(data))}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	for {
		off := int(d.InputOffset())
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return r.found, nil
		}
		if err == nil {
			err = r.token(tok, off, int(d.InputOffset()))
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", r.starts.of(off), err)
		}
	}
}

// phpunitReader is one read of a PHPUnit configuration for key.
type phpunitReader struct {
	data   []byte
	key    []string
	starts lines
	depth  int
	inPHP  bool  // inside <php>, the root's child
	found  *node // the element that sets key, once one does
}

// token reads one token of the file, the bytes from off to end.
func (r *phpunitReader) token(tok xml.Token, off, end int) error {
	switch t := tok.(type) {
	case xml.StartElement:
		r.depth++
		hit, err := r.start(t, r.data[off:end])
		if err != nil || hit == nil {
			return err
		}
		if r.found != nil {
			return fmt.Errorf("a second element that sets %s, beside the one of line %d", strings.Join(r.key, "."), r.found.line)
		}
		hit.line = r.starts.of(off + hit.line)
		r.found = hit
	case xml.EndElement:
		r.inPHP = r.inPHP && r.depth != 2
		r.depth--
	case xml.Directive:
		return errors.New("a <!...> declaration, whose entities errata does not read")
	}
	return nil
}

// start is the node an element sets for the key, its line an offset into
// raw, the element's own bytes; nil when it sets none. The root must be
// <phpunit>.
func (r *phpunitReader) start(t xml.StartElement, raw []byte) (*node, error) {
	if r.depth == 1 {
		return rootAttr(t, r.key, raw)
	}
	switch {
	case r.depth == 2:
		r.inPHP = t.Name == xml.Name{Local: "php"}
	case r.depth == 3 && r.inPHP && len(r.key) == 3 && t.Name == xml.Name{Local: r.key[1]}:
		return phpElement(t, r.key, raw)
	}
	return nil, nil
}

// rootAttr is the attribute of the root element the key names, nil for a
// key into <php>; the root must be <phpunit>. PHPUnit trims a path it
// reads from the root (phpunitPaths), so such a value is its trimmed
// text, not literal when trimming took anything off.
func rootAttr(t xml.StartElement, key []string, raw []byte) (*node, error) {
	if t.Name.Local != "phpunit" {
		return nil, fmt.Errorf("the root element is <%s>, not <phpunit>", t.Name.Local)
	}
	if len(key) != 1 {
		return nil, nil
	}
	n := attrNode(t, key[0], raw)
	if n != nil && phpunitPaths[key[0]] {
		trimmed := strings.Trim(n.text, phpTrim)
		n.computed = trimmed != n.text
		n.text = trimmed
	}
	return n, nil
}

// phpunitPaths are the root attributes PHPUnit 13.5.6's Loader passes to
// toAbsolutePath, which trims them: bootstrap="  b.php  " runs b.php.
var phpunitPaths = map[string]bool{"bootstrap": true, "cacheDirectory": true, "extensionsDirectory": true}

// phpTrim are the bytes PHP's trim takes off by default.
const phpTrim = " \t\n\r\x00\x0b"

// phpElement is the value of an element of <php> when its name is the
// key's last part.
func phpElement(t xml.StartElement, key []string, raw []byte) (*node, error) {
	name := attrNode(t, "name", raw)
	if name == nil || name.text != key[2] {
		return nil, nil
	}
	if v := attrNode(t, "value", raw); v != nil {
		return v, nil
	}
	return nil, fmt.Errorf("<%s name=%s> has no value attribute", key[1], quoted(key[2]))
}

// attrNode is the attribute name of t as a scalar node whose line is the
// offset of the attribute in raw, nil when t has none. The decoder keeps
// an element's attributes in t.Attr in the order the file writes them, so
// the attribute's index there is its index in raw (attrSpans). Its text
// is the value as libxml gives it (attrValue).
func attrNode(t xml.StartElement, name string, raw []byte) *node {
	spans := attrSpans(raw)
	for i, a := range t.Attr {
		if a.Name.Space == "" && a.Name.Local == name {
			var at attrSpan
			if i < len(spans) {
				at = spans[i]
			}
			return &node{shape: scalar, line: at.off, text: attrValue(at, a.Value)}
		}
	}
	return nil
}

// attrSpan is where an attribute is in a start tag: the offset of its
// name, and its value as written, the quotes around it included.
type attrSpan struct {
	off     int
	written []byte
}

// attrValue is the value of the attribute at, as libxml normalizes it: a
// tab, an LF, a CR or a CRLF written in the value is one blank, while one
// written as a reference, &#9; or &#10;, stays. PHPUnit 13.5.6 ran
// "a b.php" for bootstrap="a<TAB>b.php" and kept the tab of a&#9;b. Go's
// decoder gives both alike, so decoded, its value, is the answer only
// when the value as written holds none of the three; otherwise the
// written value, its blanks made, is decoded again. The strict decoder
// read the same bytes but for those blanks, so the second decode cannot
// fail.
func attrValue(at attrSpan, decoded string) string {
	if !bytes.ContainsAny(at.written, "\t\n\r") {
		return decoded
	}
	blanked := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(string(at.written))
	var t struct {
		V string `xml:"v,attr"`
	}
	_ = xml.Unmarshal([]byte("<a v="+blanked+"/>"), &t)
	return t.V
}

// attrSpans are the attributes of raw, a start tag the strict decoder
// read, in order. It steps over each quoted value whole, so an
// attribute's name inside another's value is passed over.
func attrSpans(raw []byte) []attrSpan {
	var out []attrSpan
	i := bytes.IndexAny(raw, " \t\r\n")
	for i >= 0 && i < len(raw) {
		for i < len(raw) && strings.IndexByte(" \t\r\n", raw[i]) >= 0 {
			i++
		}
		eq := bytes.IndexByte(raw[i:], '=')
		if eq < 0 {
			break
		}
		name := i
		i += eq + 1
		q := bytes.IndexAny(raw[i:], `"'`)
		if q < 0 {
			break
		}
		i += q
		end := bytes.IndexByte(raw[i+1:], raw[i])
		if end < 0 {
			break
		}
		out = append(out, attrSpan{off: name, written: raw[i : i+end+2]})
		i += end + 2
	}
	return out
}
