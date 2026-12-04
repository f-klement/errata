package xmlparse

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// limit is the node limit of a file read at core's default max_bytes.
const limit = core.DefaultMaxBytes / BytesPerNode

// parse reads body at the default node limit.
func parse(body string) (*Doc, error) {
	return Parse([]byte(body), limit)
}

// wantError fails t unless err's message starts with want.
func wantError(t *testing.T, body string, err error, want string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("%q: got %v, want %s", body, err, want)
	}
}

// named is the first element of doc with the local name local, or -1.
func named(doc *Doc, local string) int32 {
	id, ok := doc.Names[local]
	for i, el := range doc.Elems {
		if ok && el.Name == id {
			return int32(i)
		}
	}
	return -1
}

// attr is the value and line of element i's attribute of the local name
// local, in no namespace.
func attr(doc *Doc, i int32, local string) (string, int32) {
	a0, a1 := doc.AttrsOf(i)
	for _, a := range doc.Attrs[a0:a1] {
		if a.Space == 0 && a.Name == doc.Names[local] {
			return a.Value, a.Line
		}
	}
	return "", 0
}

// texts is each text node of element i, with its line after an @.
func texts(doc *Doc, i int32) []string {
	var out []string
	for k := doc.Elems[i].Text; k >= 0; k = doc.Texts[k].Next {
		tx := doc.Texts[k]
		out = append(out, string(doc.Buf[tx.Start:tx.End])+"@"+strconv.Itoa(int(tx.Line)))
	}
	return out
}

// A file with a byte order mark, CRLF line ends, or a declaration of an
// encoding that agrees with UTF-8 on ASCII and holds ASCII only, reads as
// UTF-8 does.
func TestParseReadsWhatEncodingXMLReads(t *testing.T) {
	for name, body := range map[string]string{
		"bom":    "\xef\xbb\xbf<a>\n<b>1</b></a>",
		"crlf":   "<a>\r\n<b>1</b></a>",
		"latin1": "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a>\n<b>1</b></a>",
		"ascii":  "<?xml version='1.0' encoding='us-ascii'?><a>\n<b>1</b></a>",
	} {
		doc, err := parse(body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := named(doc, "b"); b < 0 || doc.Content(b) != "1" || doc.Elems[b].Line != 2 {
			t.Errorf("%s: <b> is %d", name, b)
		}
	}
}

// Each planted break is a file that is not well formed, or not namespace
// well formed, in a way encoding/xml's raw tokens let through or report;
// each control beside it is the same file mended.
func TestParseRefusesAMalformedFile(t *testing.T) {
	many := func(dup string) string {
		var b strings.Builder
		b.WriteString("<a")
		for i := range repeatedPairs + 1 {
			fmt.Fprintf(&b, " k%d='1'", i)
		}
		return b.String() + dup + "/>"
	}
	for _, c := range []struct{ body, want, control string }{
		{"<a>\n</b>", "line 2: </b> closes <a>, opened at line 1", "<a>\n</a>"},
		{"<a>\n<b>", "the file ends before <b>, opened at line 2, is closed", "<a>\n<b/></a>"},
		{"<a/></b>", "line 1: </b> closes no element", "<a/>"},
		{"<a/>\n<b/>", "line 2: <b> is a second root element; an XML file has one", "<a/>\n"},
		{"<a/>\nx", "line 2: text outside the root element", "<a/>\n "},
		{" \n<!-- c -->\n", "the file holds no root element", "<a/>"},
		{"", "the file holds no root element", "<a/>"},
		{"<p:a/>", `line 1: the prefix p of "p:a" is not bound; declare it with xmlns:p`, "<p:a xmlns:p='u'/>"},
		{"<a p:b='1'/>", `line 1: the prefix p of "p:b" is not bound; declare it with xmlns:p`, "<a p:b='1' xmlns:p='u'/>"},
		{"<a xmlns:p='u'><p:b/></a><p:c/>", "line 1: <p:c> is a second root element", "<a xmlns:p='u'><p:b/></a>"},
		{"<a><b xmlns:p='u'/><p:c/></a>", `line 1: the prefix p of "p:c" is not bound`, "<a><b xmlns:p='u'/><c/></a>"},
		{"<a b='1' b='2'/>", "line 1: <a> repeats an attribute or a namespace declaration", "<a b='1' c='2'/>"},
		{"<a xmlns:p='u' xmlns:q='u' p:b='1' q:b='2'/>", "line 1: <a> repeats an attribute or a namespace declaration", "<a xmlns:p='u' xmlns:q='v' p:b='1' q:b='2'/>"},
		{"<a xmlns:p='u' xmlns:p='v'/>", "line 1: <a> repeats an attribute or a namespace declaration", "<a xmlns:p='u' xmlns:q='v'/>"},
		{many(" k3='2'"), "line 1: <a> repeats an attribute or a namespace declaration", many(" kk='2'")},
		{"<a xmlns:p=''/>", "line 1: xmlns:p is empty; XML 1.0 cannot unbind a prefix", "<a xmlns=''/>"},
		{"<a xmlns:xmlns='u'/>", "line 1: the prefix xmlns is reserved and cannot be declared", "<a xmlns:xmln='u'/>"},
		{"<a xmlns:xml='u'/>", "line 1: the prefix xml names http://www.w3.org/XML/1998/namespace and no other namespace", "<a xmlns:xml='http://www.w3.org/XML/1998/namespace'/>"},
		{"<xmlns:a/>", "line 1: the prefix xmlns is reserved for namespace declarations", "<xml:a/>"},
		{"<a: />", `line 1: "a:" has an empty prefix or local name`, "<a />"},
		{"<a :b='1'/>", `line 1: ":b" has an empty prefix or local name`, "<a b='1'/>"},
		{"<a>&foo;</a>", "line 1: invalid character entity &foo; (errata reads only the five predefined entities and character references, never an entity a DTD declares)", "<a>&amp;</a>"},
		{"<a>\n&#0;</a>", "line 2: illegal character code U+0000", "<a>\n&#9;</a>"},
		{"\xff\xfe<\x00a\x00/\x00>\x00", "the file is UTF-16; errata reads XML in UTF-8 only", "<a/>"},
		{"\xfe\xff\x00<\x00a\x00/\x00>", "the file is UTF-16; errata reads XML in UTF-8 only", "<a/>"},
		{"<?xml version='1.0' encoding='ISO-8859-1'?><a>\xe9</a>", `xml: opening charset "ISO-8859-1": errata reads XML in UTF-8, or in an encoding such as ISO-8859-1 only when every byte is ASCII; a regex extractor can still read the file`, "<?xml version='1.0' encoding='UTF-8'?><a>\xc3\xa9</a>"},
		{"<?xml version='1.0' encoding='EBCDIC'?><a/>", `xml: opening charset "EBCDIC": errata reads XML in UTF-8`, "<?xml version='1.0'?><a/>"},
		{"<?xml version='1.1'?><a/>", `xml: unsupported version "1.1"; only version 1.0 is supported`, "<?xml version='1.0'?><a/>"},
	} {
		_, err := parse(c.body)
		wantError(t, c.body, err, c.want)
		if _, err := parse(c.control); err != nil {
			t.Errorf("control %q: %v", c.control, err)
		}
	}
}

// A message that quotes a long name cuts it as every message does.
func TestParseClipsALongNameInAMessage(t *testing.T) {
	long := strings.Repeat("n", 300)
	_, err := parse("<a>\n</" + long + ">")
	wantError(t, "a long end tag", err, "line 2: </"+strings.Repeat("n", 64)+"...> closes <a>")
	_, err = parse("<a>&" + long + ";</a>")
	if err == nil || len(err.Error()) > 4*64+len("...")+len(" (errata reads only the five predefined entities and character references, never an entity a DTD declares)") {
		t.Errorf("a long entity's message is %d bytes: %v", len(fmt.Sprint(err)), err)
	}
}

// No entity a DTD declares is ever expanded or fetched: a reference to one
// is refused, an internal one too, and a DTD that is never referenced is
// skipped, its external parts unread. The server counts every request, and
// the test's own request first shows that it counts.
func TestParseNeverExpandsOrFetchesAnEntity(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `<!ENTITY leak "FETCHED">`)
	}))
	defer srv.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/witness", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if hits.Load() != 1 {
		t.Fatalf("the server counted %d requests, want 1", hits.Load())
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := "invalid character entity &%s; (errata reads only the five predefined entities and character references, never an entity a DTD declares)"
	laughs := `<!DOCTYPE l [<!ENTITY l0 "lol">` + extracttest.RepeatLines(9, func(i int) string {
		return fmt.Sprintf(`<!ENTITY l%d "%s">`, i+1, strings.Repeat("&l"+strconv.Itoa(i)+";", 10))
	}) + "]>"
	for name, c := range map[string]struct{ body, want string }{
		"external file":      {`<!DOCTYPE a [<!ENTITY xxe SYSTEM "file://` + secret + `">]><a>&xxe;</a>`, fmt.Sprintf(refused, "xxe")},
		"external url":       {`<!DOCTYPE a [<!ENTITY xxe SYSTEM "` + srv.URL + `/e">]><a>&xxe;</a>`, fmt.Sprintf(refused, "xxe")},
		"in an attribute":    {`<!DOCTYPE a [<!ENTITY xxe SYSTEM "` + srv.URL + `/e">]><a b="&xxe;">1</a>`, fmt.Sprintf(refused, "xxe")},
		"internal":           {`<!DOCTYPE a [<!ENTITY i "x">]><a>&i;</a>`, fmt.Sprintf(refused, "i")},
		"billion laughs":     {laughs + "<l>&l9;</l>", fmt.Sprintf(refused, "l9")},
		"parameter entity":   {`<!DOCTYPE a [<!ENTITY % p SYSTEM "` + srv.URL + `/p"> %p;]><a>1</a>`, ""},
		"external DTD":       {`<!DOCTYPE a SYSTEM "` + srv.URL + `/a.dtd"><a>1</a>`, ""},
		"public DTD":         {`<!DOCTYPE a PUBLIC "-//A//DTD A//EN" "` + srv.URL + `/a.dtd"><a>1</a>`, ""},
		"declared, unused":   {`<!DOCTYPE a [<!ENTITY xxe SYSTEM "file://` + secret + `">]><a>1</a>`, ""},
		"predefined control": {`<!DOCTYPE a [<!ENTITY xxe SYSTEM "file://` + secret + `">]><a>&#49;</a>`, ""},
	} {
		doc, err := parse(c.body)
		switch {
		case c.want != "":
			wantError(t, name, err, "line 1: "+c.want)
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case doc.Content(0) != "1":
			t.Errorf("%s: got %q", name, doc.Content(0))
		}
		if err != nil && (strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "FETCHED")) {
			t.Errorf("%s: the message holds what an entity names: %v", name, err)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the parser made %d requests", n-1)
	}
}

// A file nests MaxDepth elements deep, the limit, and the planted break
// nests one more. MaxDepth is core's.
func TestParseDepthLimit(t *testing.T) {
	if MaxDepth != core.MaxDepth {
		t.Fatalf("MaxDepth is %d, core's %d", MaxDepth, core.MaxDepth)
	}
	nest := func(n int) string { return strings.Repeat("<a>", n) + "x" + strings.Repeat("</a>", n) }
	doc, err := parse(nest(MaxDepth))
	if err != nil || len(doc.Elems) != MaxDepth || doc.Content(MaxDepth-1) != "x" {
		t.Errorf("at the limit: %v", err)
	}
	_, err = parse(nest(MaxDepth + 1))
	wantError(t, "one past", err, "line 1: nested more than 1000 levels deep, the limit; a regex extractor can still read the file")
}

// The node limit counts elements, attributes and text nodes. Text between
// empty elements is the densest shape XML has: the control is the file at
// the limit, and the planted break holds one node more.
func TestParseNodeLimit(t *testing.T) {
	const nodes = 333
	file := func(k int) string { return "<r>" + strings.Repeat("x<a/>", k) + "</r>" } // 1 + 2k nodes
	k := (nodes - 1) / 2
	if _, err := Parse([]byte(file(k)), nodes); err != nil {
		t.Errorf("%d nodes: %v", 1+2*k, err)
	}
	_, err := Parse([]byte(strings.Replace(file(k), "<r>", "<r b='1'>", 1)), nodes)
	wantError(t, "one more", err, "line 1: the file holds more than 333 nodes, the limit, one for every 3 bytes of max_bytes; set max_bytes: higher to read a file this dense")
}

// A namespace declaration and an attribute of the same local name are no
// repeat, even where the attribute is in the namespace the declaration
// binds. The planted break keys a declaration as an attribute in that
// namespace, which refuses the file as one that repeats an attribute.
func TestParseADeclarationIsNoRepeatOfAnAttribute(t *testing.T) {
	doc, err := parse(`<r xmlns:p="urn:x" p:p="v"/>`)
	if err != nil {
		t.Fatal(err)
	}
	a0, a1 := doc.AttrsOf(0)
	if a1-a0 != 1 || doc.Attrs[a0].Value != "v" || doc.Attrs[a0].Space != doc.Spaces["urn:x"] {
		t.Errorf("attributes %v", doc.Attrs[a0:a1])
	}
}

// A declaration that names an encoding other than UTF-8 asks whether the
// file is ASCII, which looks at the whole file. A declaration stands only at
// the start, so a file of 10000 more is refused at the second, and a file
// of 15000 other processing instructions after one is read: each in one
// pass, where a look for each declaration took hours at 200000.
// TestParseDeclarationsLookAtALargeFileOnce runs those of 8 MB.
func TestParseDeclarationsLookAtTheFileOnce(t *testing.T) {
	declarationsLookOnce(t, 10_000)
}

// TestParseDeclarationsLookAtTheFileOnce at 200000 declarations, 8 MB,
// which -race slows past make test's time.
func TestParseDeclarationsLookAtALargeFileOnce(t *testing.T) {
	slowOnly(t)
	declarationsLookOnce(t, 200_000)
}

// declarationsLookOnce reads n declarations after the first, and one and a
// half times as many other instructions, each within 2 s of CPU time at
// the fastest of three reads (extracttest.WithinTime).
func declarationsLookOnce(t *testing.T, n int) {
	t.Helper()
	decl := "<?xml version='1.0' encoding='us-ascii'?>"
	for name, c := range map[string]struct{ body, want string }{
		"declarations": {decl + "<a>\n" + strings.Repeat(decl, n) + "1</a>", "line 2: a second XML declaration is not well formed"},
		"instructions": {decl + "<a>\n" + strings.Repeat("<?pi encoding='us-ascii'?>", n*3/2) + "1</a>", ""},
	} {
		extracttest.WithinTime(t, 2*time.Second, func() {
			doc, err := parse(c.body)
			switch {
			case c.want != "":
				wantError(t, name, err, c.want)
			case err != nil || doc.Content(0) != "1":
				t.Errorf("%s: %v", name, err)
			}
		}, nil)
	}
}

// XML 1.0 sections 2.6 and 2.8: the XML declaration stands only at the very
// start of the file, after a byte order mark at most, and once; no other
// processing instruction takes the target xml in any case; and a DOCTYPE
// names the root. The planted breaks are each of those; the controls a
// declaration at the start, after a BOM, and another instruction anywhere.
func TestParseRefusesADeclarationOutOfPlace(t *testing.T) {
	for body, want := range map[string]string{
		"<a>\n<?xml version='1.0'?></a>":                 "line 2: an XML declaration after the start of the file is not well formed; it comes first, before any blank",
		" <?xml version='1.0'?><a/>":                     "line 1: an XML declaration after the start of the file is not well formed",
		"<!DOCTYPE a>\n<?xml version='1.0'?><a/>":        "line 2: an XML declaration after the start of the file is not well formed",
		"<?xml version='1.0'?><?xml version='1.0'?><a/>": "line 1: a second XML declaration is not well formed",
		"<?XML version='1.0'?><a/>":                      `line 1: the processing instruction target "XML" is reserved for the XML declaration`,
		"<a><?Xml x?></a>":                               `line 1: the processing instruction target "Xml" is reserved for the XML declaration`,
		"<!DOCTYPE><a/>":                                 "line 1: a <!DOCTYPE> with no name is not well formed; it names the root element",
		"<!DOCTYPE [<!ELEMENT a ANY>]><a/>":              "line 1: a <!DOCTYPE> with no name is not well formed",
		"<!DOCTYPE\n><a/>":                               "line 1: a <!DOCTYPE> with no name is not well formed",
	} {
		_, err := parse(body)
		wantError(t, body, err, want)
	}
	for _, body := range []string{
		"<?xml version='1.0'?>\n<a>1</a>",
		"\xef\xbb\xbf<?xml version='1.0'?><a>1</a>",
		"<?xml-stylesheet href='s.xsl'?><a><?xml-model x?>1</a>",
		"<!DOCTYPE\na\n[<!ELEMENT a ANY>]><a>1</a>",
	} {
		if doc, err := parse(body); err != nil || doc.Content(0) != "1" {
			t.Errorf("control %q: %v", body, err)
		}
	}
}

// XML 1.0 section 3.3.3: with no DTD every attribute is CDATA, so each tab,
// CR and LF written in its value reads as a space, a CRLF as one, while a
// character reference keeps the character it names. The planted break is
// each literal character; the control is each reference.
func TestParseNormalisesAttributeValues(t *testing.T) {
	doc, err := parse("<a b=\"x\ty\nz\r\nw  v\" c='&#9;&#10;&#13;' d=\"p&#10;q\nr&amp;\tA&#x41;\" e=\"x\r\" f='&lt;&gt;&apos;&quot;'/>")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"b": "x y z w  v",
		"c": "\t\n\r",
		"d": "p\nq r& AA",
		"e": "x ", // a CR that ends the value, with no byte after it to look at
		"f": `<>'"`,
	} {
		if got, _ := attr(doc, 0, name); got != want {
			t.Errorf("@%s: got %q, want %q", name, got, want)
		}
	}
	if _, line := attr(doc, 0, "d"); line != 3 {
		t.Errorf("@d is at line %d, want 3", line)
	}
}

// XML 1.0 section 2.8: the one directive a document holds is its DOCTYPE,
// in the prolog. The planted breaks are one inside and one after the root
// element, a second one and another directive; the control is a DOCTYPE
// before the root.
func TestParseRefusesADirectiveOutsideTheProlog(t *testing.T) {
	for body, want := range map[string]string{
		"<a>\n<!DOCTYPE a></a>":          "line 2: a <!DOCTYPE> after the root element starts is not well formed; it comes before the root",
		"<a/>\n<!DOCTYPE a>":             "line 2: a <!DOCTYPE> after the root element starts is not well formed; it comes before the root",
		"<!DOCTYPE a>\n<!DOCTYPE a><a/>": "line 2: a second <!DOCTYPE> is not well formed",
		"<!ENTITY e 'x'>\n<a/>":          "line 1: a <!ENTITY> directive outside a <!DOCTYPE> is not well formed",
		"<a><!ELEMENT a ANY></a>":        "line 1: a <!ELEMENT> directive outside a <!DOCTYPE> is not well formed",
		"<!AZaz><a/>":                    "line 1: a <!AZaz> directive outside a <!DOCTYPE> is not well formed",
		"<!1><a/>":                       "line 1: a <!> directive outside a <!DOCTYPE> is not well formed",
	} {
		_, err := parse(body)
		wantError(t, body, err, want)
	}
	doc, err := parse("<?xml version='1.0'?>\n<!DOCTYPE a [<!ELEMENT a ANY>]>\n<!-- c -->\n<a>1</a>")
	if err != nil || doc.Content(0) != "1" || doc.Elems[0].Line != 4 {
		t.Errorf("control: %v", err)
	}
}

// XML 1.0 section 2.11: a CRLF, a lone CR and a lone LF each end a line, so
// a file with the CR line ends of classic Mac OS reports the lines an editor
// shows, in nodes and in messages, the decoder's too. The planted break is
// each lone CR.
func TestParseCountsALoneCRAsALineEnd(t *testing.T) {
	doc, err := parse("<a>\r<b>1</b>\r\n<c\rx='2'/>\n\rtext</a>")
	if err != nil {
		t.Fatal(err)
	}
	b, c := named(doc, "b"), named(doc, "c")
	if doc.Elems[b].Line != 2 || doc.Elems[c].Line != 3 {
		t.Errorf("<b> at %d, <c> at %d", doc.Elems[b].Line, doc.Elems[c].Line)
	}
	if v, line := attr(doc, c, "x"); v != "2" || line != 4 {
		t.Errorf("@x is %q at %d", v, line)
	}
	if got := texts(doc, 0); len(got) != 3 || got[2] != "\n\ntext@4" {
		t.Errorf("the text nodes of <a>: %q", got)
	}
	for body, want := range map[string]string{
		"<a>\r\r</b>":      "line 3: </b> closes <a>, opened at line 1",
		"<a>\r\r&foo;</a>": "line 3: invalid character entity &foo;",
		"<a>\r\n\r<b>":     "the file ends before <b>, opened at line 3, is closed",
	} {
		_, err := parse(body)
		wantError(t, body, err, want)
	}
}

// An element's content is its text and the text of every element inside
// it, trimmed of XML's white space at both ends, and a node's links run in
// document order: the first child and the next sibling, the last element
// inside, and the first text node and the next. The planted break is a
// link to the element after the right one.
func TestParseLinksTheTree(t *testing.T) {
	doc, err := parse("<r>\n <a k='1'> x <b>y</b> z </a>\n <c/>\n</r>")
	if err != nil {
		t.Fatal(err)
	}
	r, a, b, c := named(doc, "r"), named(doc, "a"), named(doc, "b"), named(doc, "c")
	e := doc.Elems
	switch {
	case e[r].Kid != a || e[a].Next != c || e[c].Next != -1 || e[a].Kid != b || e[b].Kid != -1:
		t.Errorf("the links: %+v", e)
	case e[r].Last != c || e[a].Last != b || e[c].Last != c:
		t.Errorf("the last elements: %+v", e)
	case doc.Content(a) != "x y z" || doc.Content(r) != "x y z" || doc.Content(c) != "":
		t.Errorf("the contents: %q %q %q", doc.Content(a), doc.Content(r), doc.Content(c))
	case len(texts(doc, a)) != 2 || texts(doc, a)[0] != " x @2" || texts(doc, a)[1] != " z @2":
		t.Errorf("the text nodes of <a>: %q", texts(doc, a))
	}
	if v, line := attr(doc, a, "k"); v != "1" || line != 2 {
		t.Errorf("@k is %q at %d", v, line)
	}
	if a0, a1 := doc.AttrsOf(c); a0 != a1 {
		t.Errorf("<c> holds the attributes %d to %d", a0, a1)
	}
}
