package properties

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/coretest"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// run builds s and extracts from root.
func run(t *testing.T, s Spec, root string) ([]check.Value, error) {
	t.Helper()
	return extracttest.Run(t, Build, s, root)
}

// mustRun is run for an extraction that must succeed.
func mustRun(t *testing.T, s Spec, root string) []check.Value {
	t.Helper()
	return extracttest.MustRun(t, Build, s, root)
}

// slowOnly skips t under -race, -short and Gremlins' mutation tag, as
// extracttest.SlowOnly says; make slow runs it from the Makefile's
// SLOW_TESTS.
func slowOnly(t *testing.T) {
	t.Helper()
	extracttest.SlowOnly(t)
}

// values is the text@line of what s extracts from body in a.properties.
func values(t *testing.T, body string, s Spec) string {
	t.Helper()
	return extracttest.Texts(mustRun(t, s, extracttest.Repo(t, map[string]string{"a.properties": body})))
}

// refusal is the error s gives on body in a.properties.
func refusal(t *testing.T, body string, s Spec) string {
	t.Helper()
	got, err := run(t, s, extracttest.Repo(t, map[string]string{"a.properties": body}))
	if err == nil {
		t.Fatalf("no error, values %s", extracttest.Texts(got))
	}
	return err.Error()
}

// notLiterals extracts from body with s and writes each value as text@line,
// with a ! after the value when it is marked not literal.
func notLiterals(t *testing.T, file, body string, s Spec) string {
	t.Helper()
	var out []string
	for _, v := range mustRun(t, s, extracttest.Repo(t, map[string]string{file: body})) {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, v.Text+mark+"@"+strconv.Itoa(v.At.Line))
	}
	return strings.Join(out, " ")
}

func props(key string) Spec {
	return Spec{File: "a.properties", Key: key}
}

// The examples of the java.util.Properties.load documentation, each with
// the key and the value it gives there.
func TestPropertiesReadsTheJavadocExamples(t *testing.T) {
	for _, c := range []struct{ body, key, want string }{
		{"Truth = Beauty\n", "Truth", "Beauty@1"},
		{"  Truth:Beauty\n", "Truth", "Beauty@1"},
		{"Truth                    :Beauty\n", "Truth", "Beauty@1"},
		{"fruits                           apple, banana, pear, \\\n" +
			"                                  cantaloupe, watermelon, \\\n" +
			"                                  kiwi, mango\n", "fruits", "apple, banana, pear, cantaloupe, watermelon, kiwi, mango@1"},
		{"cheeses\n", "cheeses", "@1"},
		{"\\:\\= = x\n", ":=", "x@1"},
	} {
		if got := values(t, c.body, props(c.key)); got != c.want {
			t.Errorf("%q, key %q: got %q, want %q", c.body, c.key, got, c.want)
		}
	}
}

// Each rule of LineReader and loadConvert. Every case was run through
// Properties.load of Temurin 21.0.12.1, which gives the same values.
func TestPropertiesLines(t *testing.T) {
	for _, c := range []struct{ name, body, key, want string }{
		{"a dotted key", "server.port=8080\nserver.port.x=1\n", "server.port", "8080@1"},
		{"a key set twice", "a=1\nb=2\na=3\n", "a", "1@1 3@3"},
		{"comments", "# a=1\n  ! a=2\na=3 # kept\n", "a", "3 # kept@3"},
		{"a comment is never joined", "# x \\\na=1\n", "a", "1@2"},
		{"a pair across a continuation", "a=\\uD83D\\\n   \\uDE00\n", "a", "\U0001F600@1"},
		{"a joined line may start with #", "a=1 \\\n  # 2\n", "a", "1 # 2@1"},
		{"a lone \\ before a comment", "\\\n#a=1\na=2\n", "a", "2@3"},
		{"the comment after a lone \\ sets no key", "\\\n#a=1\na=2\n", "#a", ""},
		{"a lone \\ before a key", "\\\n  a=1\n", "a", "1@2"},
		{"an even run of \\ ends the line", "a=x\\\\\nb=y\n", "a", "x\\@1"},
		{"an odd run of \\ joins", "a=x\\\\\\\nb=y\n", "a", "x\\b=y@1"},
		{"\\ at the end of the file", "a=x\\", "a", "x@1"},
		{"\\ and a newline at the end", "a=x\\\n", "a", "x@1"},
		{"a joined empty line ends it", "a=x\\\n\nb=y\n", "a", "x@1"},
		{"a joined blank line ends it", "a=x\\\n   \nb=y\n", "b", "y@3"},
		{"CR ends a line", "a=1\rb=2\r", "b", "2@2"},
		{"CRLF", "a=1\r\nb=2\r\n", "b", "2@2"},
		{"\\ and CRLF joins", "a=1\\\r\n  2\r\nb=3\r\n", "a", "12@1"},
		{"\\ and CR joins", "a=1\\\r  2\rb=3\r", "a", "12@1"},
		{"the line of a key after CRs", "a=1\\\r  2\rb=3\r", "b", "3@3"},
		{"form feed is white space", "\fa\f=\f1\n", "a", "1@1"},
		{"one separator, then white space", "a = = 1\n", "a", "= 1@1"},
		{"white space, then a separator", "a   :  1\n", "a", "1@1"},
		{"white space alone separates", "a b c\n", "a", "b c@1"},
		{"an escaped space in a key", "a\\ b = c\n", "a b", "c@1"},
		{"escapes", "a=\\t\\n\\r\\f\\b\\z\\\\\\\"\\'\n", "a", "\t\n\r\fbz\\\"'@1"},
		{"a unicode escape", "a=\\u0041\\u00e9\\u20AC\n", "a", "Aé€@1"},
		{"an escaped key", "\\u0061=1\n", "a", "1@1"},
		{"a surrogate pair", "a=\\uD83D\\uDE00\n", "a", "\U0001F600@1"},
		{"blank lines first", "\n\n  \t\n\na=1\n", "a", "1@5"},
		{"the line of the key", "x=1\n\n  key \\\n = value\n", "key", "value@3"},
		{"no line break at the end", "a=1", "a", "1@1"},
		{"a byte order mark is a character", "\xef\xbb\xbfa=1\n", "a", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := values(t, c.body, props(c.key)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The planted breaks: a \u with fewer than four hex digits, in a key and in
// a value, which Properties.load refuses with IllegalArgumentException.
// A surrogate escape that no escape pairs is refused too, naming it as
// written: Java keeps it as a character, which no Go string can hold, so
// any value errata read for it would be wrong. The planted breaks: such
// an escape read as U+FFFD, and a low surrogate taken as a high one.
func TestPropertiesRefusesAMalformedUnicodeEscape(t *testing.T) {
	const half = " escape is half a surrogate pair, a character Java keeps and UTF-8 cannot hold"
	for body, want := range map[string]string{
		"a=\\u12\n":                 "a.properties: line 1: the value: a \\u is not followed by four hex digits, which Properties.load refuses",
		"x=1\na=\\u12g4\n":          "a.properties: line 2: the value: a \\u is not followed by four hex digits, which Properties.load refuses",
		"\\uXYZW=1\n":               "a.properties: line 1: the key: a \\u is not followed by four hex digits, which Properties.load refuses",
		"a=\\uD83D\\uDE00\\u12":     "a.properties: line 1: the value: a \\u is not followed by four hex digits, which Properties.load refuses",
		"a=\\uD83Dx\\uDE00\n":       "a.properties: line 1: the value: a \\uD83D" + half,
		"a=\\uD83D\\uD83D\\uDE00\n": "a.properties: line 1: the value: a \\uD83D" + half,
		"a=\\ude00\n":               "a.properties: line 1: the value: a \\ude00" + half,
		"a=\\uDE00\\uDE00\n":        "a.properties: line 1: the value: a \\uDE00" + half,
		"x=1\n\\uDBFF=1\n":          "a.properties: line 2: the key: a \\uDBFF" + half,
		"b=\\uD800\na=1\n":          "a.properties: line 1: the value: a \\uD800" + half,
	} {
		if got := refusal(t, body, props("a")); got != want {
			t.Errorf("%q: error %q, want %q", body, got, want)
		}
	}
}

// A \u escape reads hex digits in either case, and the surrogates of a
// pair at both ends of their ranges. A low surrogate before a second one
// pairs with nothing, nor does a high one at the end, and each is refused.
func TestPropertiesUnescapeEdges(t *testing.T) {
	for in, want := range map[string]string{
		`\uafAF`:       "\uafaf",
		`\u0f0F`:       "\u0f0f",
		`\uD83D\uDE00`: "\U0001F600",
		`\uD800\uDC00`: "\U00010000",
		`\uDBFF\uDFFF`: "\U0010FFFF",
	} {
		got, err := unescape(nil, []byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v, want %q", in, got, err, want)
		}
	}
	for in, escape := range map[string]string{`\uDC00\uDC00`: `\uDC00`, `x\uD83D`: `\uD83D`, `\uDFFF`: `\uDFFF`, `\uD83D\uE000`: `\uD83D`, `\uD83D\uDBFF`: `\uD83D`} {
		want := "a " + escape + " escape is half a surrogate pair, a character Java keeps and UTF-8 cannot hold"
		if _, err := unescape(nil, []byte(in)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}

// Java reads every value as written, so only a template's values are marked
// not literal, as its engine renders them.
func TestPropertiesMarksWhatATemplateComputes(t *testing.T) {
	for _, c := range []struct{ name, file, body, want string }{
		{"a jinja comment", "app.properties.j2", "a=x {# c #}\n", "x {# c #}!@1"},
		{"a template", "app.properties.j2", "a={{ x }}\nb=1\n", "{{ x }}!@1"},
		{"a file that is no template", "a.properties", "a={{ x }}\n", "{{ x }}@1"},
		// #120: Spring Boot and Log4j fill in ${name}; Java and another
		// file keep it.
		{"spring", "src/main/resources/application.properties", "a=${PORT:8080}\na=8080\na=$x\n", "${PORT:8080}!@1 8080@2 $x@3"},
		{"a spring profile", "application-prod.properties", "a=${DB_URL}\n", "${DB_URL}!@1"},
		{"spring bootstrap", "bootstrap.properties", "a=${x}\n", "${x}!@1"},
		{"log4j2", "log4j2.properties", "a=${sys:LOG_DIR}/app.log\n", "${sys:LOG_DIR}/app.log!@1"},
		{"log4j2 test", "log4j2-test.properties", "a=$${x}\n", "$${x}!@1"},
		{"log4j", "log4j.properties", "a=${catalina.base}/logs\n", "${catalina.base}/logs!@1"},
		{"a spring template", "application.properties.j2", "a=${x}\nb=1\n", "${x}!@1"},
		{"another file", "app.properties", "a=${x}\n", "${x}@1"},
		{"a name close to spring's", "applications.properties", "a=${x}\n", "${x}@1"},
		{"log4j with a suffix", "log4j-x.properties", "a=${x}\n", "${x}@1"},
		{"no properties suffix", "application.props", "a=${x}\n", "${x}@1"},
	} {
		if got := notLiterals(t, c.file, c.body, Spec{File: c.file, Key: "a"}); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	for file, want := range map[string]bool{"app.properties.tmpl": true, "a.properties": false, "application.properties": true, "log4j2.properties": true} {
		if _, err := Build(Spec{File: file, Key: "a"}); err != nil {
			t.Fatal(err)
		}
		if got := Describe(Spec{File: file, Key: "a"}).NotLiteral; got != want {
			t.Errorf("%s: may return not literal %v, want %v", file, got, want)
		}
	}
}

// #119: in a template, a value inside one of the engine's blocks may not be
// in the rendered file, so it is not literal, beside one outside the block;
// one row for each engine. The planted break is TemplateRead left out of
// Build.
func TestPropertiesMarksAValueInsideATemplateBlock(t *testing.T) {
	for _, c := range []struct{ name, file, body, want string }{
		{"jinja", "app.properties.j2", "{% if x %}\na=1\n{% endif %}\na=2\n", "1!@2 2@4"},
		{"erb", "app.properties.erb", "<% if @x %>\na=1\n<% end %>\na=2\n", "1!@2 2@4"},
		{"go", "app.properties.tmpl", "{{ if .x }}\na=1\n{{ end }}\na=2\n", "1!@2 2@4"},
		{"terraform", "app.properties.tftpl", "%{ for x in y }\na=1\n%{ endfor }\na=2\n", "1!@2 2@4"},
		{"no template", "app.properties", "{% if x %}\na=1\n", "1@2"},
	} {
		if got := notLiterals(t, c.file, c.body, Spec{File: c.file, Key: "a"}); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// propertiesExtractor is the extractor of key in a.properties.
func propertiesExtractor(t *testing.T, key string) core.EntryExtractor {
	t.Helper()
	return encodedExtractor(t, key, "")
}

// encodedExtractor is the extractor of key in a.properties, read in enc.
func encodedExtractor(t *testing.T, key, enc string) core.EntryExtractor {
	t.Helper()
	s := props(key)
	s.Encoding = enc
	e, err := Build(s)
	if err != nil {
		t.Fatal(err)
	}
	return e.(core.EntryExtractor)
}

// An ordinary file, the tests' own, short and so denser than a real one,
// charges a few units a byte, under a quarter of workPerByte, without the
// floor: the budget leaves it room, in each encoding, utf-8's pass over the
// file too. TestWorkMeterLeavesRoomForOrdinaryFiles is the same for the ini
// dialects.
func TestPropertiesWorkMeterLeavesRoomForOrdinaryFiles(t *testing.T) {
	for _, enc := range encodingNames {
		coretest.LeavesRoom(t, encodedExtractor(t, "server.port", enc), "server.port=8080\nspring.datasource.url=jdbc:x \\\n  y\n# c\n")
	}
}

// Each budget below what a read costs refuses it; at its cost it reads what
// it reads with no meter, in each encoding. TestWorkMeterRefusesAtEveryBudget
// is the same for the ini dialects.
func TestPropertiesWorkMeterRefusesAtEveryBudget(t *testing.T) {
	for _, enc := range encodingNames {
		coretest.RefusesAtEveryBudget(t, encodedExtractor(t, "server.port", enc), "# c\nserver.port=8080\nspring.datasource.url=jdbc:x \\\n  y\n")
	}
}

// utf-8 charges its pass over the file a unit a byte, on top of the read
// every encoding charges: a file of ASCII costs that much more under utf-8
// than under iso-8859-1, which reads it alike. The planted break: the pass
// charged nothing.
func TestPropertiesWorkMeterChargesTheUTF8Pass(t *testing.T) {
	data := []byte("# c\nserver.port=8080\nspring.datasource.url=jdbc:x \\\n  y\n")
	latin, utf := coretest.Spent(t, encodedExtractor(t, "server.port", "iso-8859-1"), data), coretest.Spent(t, encodedExtractor(t, "server.port", "utf-8"), data)
	if utf != latin+int64(len(data)) {
		t.Errorf("utf-8 spent %d, iso-8859-1 %d, want %d more", utf, latin, len(data))
	}
}

// The reader charges each line it reads, a comment line too: 1000 comment
// lines, then an entry, cost at least lineWork a line, and so do lines a lone
// \r ends; and no more than the read's budget, which a charge that grows
// with the line's place in the file would pass. The planted breaks are a
// line loop that charges nothing, a reader that charges the comments before
// an entry as one line, one that counts \n alone, and a line charged from
// the file's start, by its bytes or by its line ends.
// TestWorkMeterChargesEveryLine is the same for the ini dialects.
func TestPropertiesWorkMeterChargesEveryLine(t *testing.T) {
	for _, comment := range []string{"# c\n", "# c\r", "k=1\r\r"} {
		data := []byte(strings.Repeat(comment, 1000) + "k=1\n")
		spent := coretest.Spent(t, propertiesExtractor(t, "k"), data)
		lines := 1000 * (strings.Count(comment, "\n") + strings.Count(strings.ReplaceAll(comment, "\r\n", ""), "\r"))
		if want := int64(lines) * core.LineWork; spent < want {
			t.Errorf("%q: %d units for %d lines, want at least %d", comment, spent, lines, want)
		}
		if budget := core.NewMeter(len(data)).Budget; spent > budget {
			t.Errorf("%q: %d units for %d lines, over the read's budget of %d", comment, spent, lines, budget)
		}
	}
}

// The lines before an entry, a lone \r's among them, are charged before the
// entry is visited, so a budget they pass refuses the read there and not
// at its end. The planted break: an entry charged as one line, the lines
// before it left to the read's last charge.
func TestPropertiesChargesTheLinesBeforeAnEntryFirst(t *testing.T) {
	data := []byte(strings.Repeat("# c\r", 1000) + "k=1\n")
	m := core.NewMeter(len(data))
	var spent int64
	err := loader{}.read(data, m, func(*core.Entry) error {
		spent = m.Spent
		return nil
	})
	if err != nil || spent < 1000*core.LineWork {
		t.Errorf("at the entry: %d units and %v, want at least %d", spent, err, 1000*core.LineWork)
	}
}

// A read charges each line once, from the last charged end: 1000 comment
// lines cost as much after the entry as before it. The planted break is
// the read's last charge taken from the file's start instead, by its bytes
// or by its line ends, which costs the comments' 4000 bytes again when they
// come first.
func TestPropertiesChargesTheSameLinesAlikeInEitherOrder(t *testing.T) {
	comments, entry := strings.Repeat("# c\n", 1000), "k=1\n"
	first := coretest.Spent(t, propertiesExtractor(t, "k"), []byte(comments+entry))
	last := coretest.Spent(t, propertiesExtractor(t, "k"), []byte(entry+comments))
	if first != last {
		t.Errorf("%d units with the comments first, %d with them last", first, last)
	}
}

// properties decodes a line of bytes above 0x7F as ISO 8859-1, two bytes
// each, into one buffer sized once, and reads its escapes in place: a file
// of 256 KiB of them allocates twice its bytes. Growing the line by appends
// allocates 16 times, and a value buffer of its own 19 times;
// decoding the whole file first as well peaked at 1.76 GB at 64 MiB. A
// value joined over 16384 lines grows its buffer by doubling, under eight
// times its bytes; sized exactly for each line, it copied the value at
// every line, 128 MiB. The planted breaks are those three.
func TestPropertiesDecodesALineOnce(t *testing.T) {
	for _, c := range []struct {
		data        []byte
		value, most int
	}{
		{append([]byte("a="), bytes.Repeat([]byte{0xff}, 256<<10)...), 2 * (256 << 10), 3 * (256 << 10)},
		{append([]byte("a="), bytes.Repeat([]byte("x\\\n  "), 16384)...), 16384, 8 * 16384},
	} {
		// The fewest bytes of five reads, since the count is the
		// process's and a goroutine another test left can allocate
		// during one.
		least := uint64(1 << 62)
		for range 5 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			n := 0
			err := loader{enc: latin1}.read(c.data, nil, func(e *core.Entry) error { n += len(e.Value); return nil })
			runtime.ReadMemStats(&after)
			if err != nil || n != c.value {
				t.Fatalf("%d bytes, %v", n, err)
			}
			least = min(least, after.TotalAlloc-before.TotalAlloc)
		}
		if least > uint64(c.most) {
			t.Errorf("allocated %d bytes for a value of %d, over %d", least, c.value, c.most)
		}
	}
}

// Build names the field it needs.
func TestBuildRefusesPropertiesFields(t *testing.T) {
	for want, s := range map[string]Spec{
		"properties: file is required": {},
		"properties: key is required":  {File: "a.properties"},
	} {
		_, err := Build(s)
		if err == nil || err.Error() != want {
			t.Errorf("%+v: error %v, want %q", s, err, want)
		}
	}
}

// A properties file is described as not literal only when it is a
// template, as Build marks its values, and each spec as its built
// extractor says. Planted break: the template's test negated.
func TestDescribe(t *testing.T) {
	for file, want := range map[string]bool{"a.properties": false, "a.properties.j2": true} {
		s := Spec{File: file, Key: "k"}
		if _, err := Build(s); err != nil {
			t.Fatal(err)
		}
		d := Describe(s)
		if d.Label != "properties" || d.NotLiteral != want {
			t.Errorf("%s: %+v; want not literal %t", file, d, want)
		}
	}
}
