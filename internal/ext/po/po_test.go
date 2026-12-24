package po

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// header is a header entry that declares UTF-8 and two plural forms.
const header = `msgid ""
msgstr ""
"Project-Id-Version: shop 1.4.0\n"
"Language: de\n"
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=2; plural=(n != 1);\n"
`

// messages is a catalog of a message, one with a context, a plural, a
// fuzzy one and an obsolete one, after header.
const messages = header + `
#. The button that saves the cart.
#: src/cart.c:12 src/cart.c:40
#, c-format
msgid "Save %s"
msgstr "%s speichern"

msgctxt "menu"
msgid "Open"
msgstr "Öffnen"

msgid "Open"
msgstr "Offen"

msgid "One file"
msgid_plural "%d files"
msgstr[0] "Eine Datei"
msgstr[1] "%d Dateien"

#, fuzzy
msgid "Close"
msgstr "Schließen"

#~ msgid "Quit"
#~ msgstr "Beenden"
`

// shown are the values of an extract reply, each as file:line=text, a
// record in render's form, with [key] and (not literal) when set, or the
// reply's error or no_value as error: and no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "="
		if v.Text != nil {
			s += *v.Text
		} else {
			s += render(*v.Data, false)
		}
		if v.Key != nil {
			s += " [" + *v.Key + "]"
		}
		if v.NotLiteral {
			s += " (not literal)"
		}
		out = append(out, s)
	}
	return out
}

// render writes a node compactly: a scalar quoted, a list in brackets, a
// mapping in braces, each node after its line and @ when lines is set.
func render(n wire.Node, lines bool) string {
	at := ""
	if lines {
		at = strconv.Itoa(n.Line) + "@"
	}
	switch {
	case n.Scalar != nil:
		return at + strconv.Quote(*n.Scalar)
	case n.Map != nil:
		parts := make([]string, len(n.Map))
		for i, p := range n.Map {
			parts[i] = p.Key + ": " + render(p.Value, lines)
		}
		return at + "{" + strings.Join(parts, ", ") + "}"
	}
	parts := make([]string, len(n.List))
	for i, item := range n.List {
		parts[i] = render(item, lines)
	}
	return at + "[" + strings.Join(parts, ", ") + "]"
}

// want fails t when got, as shown, is not want.
func want(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
	}
}

// refused fails t unless reading data with spec is an error that holds
// every one of whats.
func refused(t *testing.T, spec, data string, whats ...string) {
	t.Helper()
	got := ext.Extract(t, spec, accepttest.File("de.po", data))
	if got.Error == nil {
		t.Fatalf("read %q, want an error holding %q", shown(got), whats)
	}
	for _, w := range whats {
		if !strings.Contains(*got.Error, w) {
			t.Fatalf("the error %q does not hold %q", *got.Error, w)
		}
	}
}

// describe offers protocol 1 and the plugin chooses it, naming itself po
// at its version, with its three fields, none required, and files. Planted
// break: Where set to file, which a files entry then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	d := ext.Describe(t)
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+":"+f.Type+":"+strconv.FormatBool(f.Required))
	}
	if d.Protocol != 1 || d.Name != "po" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "msgid:string:false msgctxt:string:false header:string:false" {
		t.Fatalf("got %+v", d)
	}
}

// A spec is written out with the members it sets, and described as what
// it returns: a message's forms and a header field flat and possibly not
// literal, every entry as literal records of the seven fields. Planted
// break: description giving records not_literal, which skip_not_literal
// would then have dropped whole.
func TestBuildWritesTheSpecAndDescribesItsValues(t *testing.T) {
	for _, c := range []struct{ spec, written, desc string }{
		{`{"msgid": "Save"}`, `{"msgid":"Save"}`, `{"label":"po","not_literal":true,"shape":"flat","fields":[],"reads":[]}`},
		{`{"msgid": "Open", "msgctxt": ""}`, `{"msgid":"Open","msgctxt":""}`, `{"label":"po","not_literal":true,"shape":"flat","fields":[],"reads":[]}`},
		{`{"msgid": "", "msgctxt": "c"}`, `{"msgid":"","msgctxt":"c"}`, `{"label":"po","not_literal":true,"shape":"flat","fields":[],"reads":[]}`},
		{`{"header": "Plural-Forms"}`, `{"header":"Plural-Forms"}`, `{"label":"po","not_literal":true,"shape":"flat","fields":[],"reads":[]}`},
		{`{}`, `{}`, `{"label":"po","not_literal":false,"shape":"record","fields":["msgctxt","msgid","msgid_plural","msgstr","flags","comments","references"],"reads":[]}`},
	} {
		b := ext.Build(t, c.spec)
		if b.Error != nil || string(b.Spec) != c.written || accepttest.JSON(b.Description) != c.desc {
			t.Errorf("%s: got %s, %s, %v", c.spec, b.Spec, accepttest.JSON(b.Description), b.Error)
		}
	}
}

// A spec that names two things, a context without a message, the header's
// empty msgid, or a header field no line can hold is refused, saying what
// to write. Planted break: check passing msgctxt without msgid, which then
// read every record.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, msg := range map[string]string{
		`{"msgid": "a", "header": "Language"}`: "msgid and header are both set",
		`{"msgctxt": "menu"}`:                  "msgctxt is set without msgid",
		`{"msgid": ""}`:                        "the header entry's; write header",
		`{"header": ""}`:                       "write the name of a header field",
		`{"header": "Plural-Forms:"}`:          "without its colon",
		`{"header": "Plural Forms"}`:           "write the name of a header field",
		`{"header": "X\u0085"}`:                "write the name of a header field",
		`{"msgid": "a", "Msgctxt": "b"}`:       "msgctxt",
		`{"msgid": 1}`:                         "msgid",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, msg) {
			t.Errorf("%s: refused with %q, want it to hold %q", spec, got, msg)
		}
	}
}

// msgid returns the translation of the message without a context, at the
// line of its string, and msgctxt that of the message with it; a context
// is matched exactly, so "" is not none. Planted break: sameContext taking
// nil for "", which read the message without msgctxt for msgctxt: "".
func TestMsgidSelectsTheMessageOfItsContext(t *testing.T) {
	f := accepttest.File("locale/de/LC_MESSAGES/shop.po", messages)
	want(t, ext.Extract(t, `{"msgid": "Save %s"}`, f), "locale/de/LC_MESSAGES/shop.po:12=%s speichern [msgstr]")
	want(t, ext.Extract(t, `{"msgid": "Open"}`, f), "locale/de/LC_MESSAGES/shop.po:19=Offen [msgstr]")
	want(t, ext.Extract(t, `{"msgid": "Open", "msgctxt": "menu"}`, f), "locale/de/LC_MESSAGES/shop.po:16=Öffnen [msgstr]")
	want(t, ext.Extract(t, `{"msgid": "Open", "msgctxt": ""}`, f),
		`no value: no message of locale/de/LC_MESSAGES/shop.po has msgid "Open" with msgctxt ""; it has that msgid with msgctxt "menu", without msgctxt, so name its msgctxt`)
	empty := header + "\nmsgctxt \"\"\nmsgid \"Open\"\nmsgstr \"leer\"\n\nmsgid \"Open\"\nmsgstr \"keiner\"\n"
	want(t, ext.Extract(t, `{"msgid": "Open", "msgctxt": ""}`, accepttest.File("de.po", empty)), "de.po:10=leer [msgstr]")
	want(t, ext.Extract(t, `{"msgid": "Open"}`, accepttest.File("de.po", empty)), "de.po:13=keiner [msgstr]")
}

// A message only under a context is no value for msgid alone, and the
// reason names the contexts it has. Planted break: message skipping
// the context check, which read the menu's message for msgid alone.
func TestAMessageUnderAnotherContextIsNoValue(t *testing.T) {
	data := header + "\nmsgctxt \"menu\"\nmsgid \"Open\"\nmsgstr \"Öffnen\"\n"
	want(t, ext.Extract(t, `{"msgid": "Open"}`, accepttest.File("de.po", data)),
		`no value: no message of de.po has msgid "Open" without msgctxt; it has that msgid with msgctxt "menu", so name its msgctxt`)
	want(t, ext.Extract(t, `{"msgid": "Gone"}`, accepttest.File("de.po", data), accepttest.File("fr.po", data)),
		`no value: no message of the 2 files has msgid "Gone" without msgctxt`)
}

// The values are the text the file holds after its escapes and with its
// adjacent strings joined, each at the line of its first string. Planted
// break: str dropping the text of a string after the first.
func TestStringsAreJoinedAndEscapesRead(t *testing.T) {
	data := header + "\nmsgid \"\"\n\"Long \"\n\"text\"\nmsgstr \"\"\n\"Langer \"   \"Text\\n\"\n\"\\t\\\"q\\\" \\\\ \\a\\b\\f\\r\\v \\101\\x42 \\303\\251\"\n\"jo\\\nined\"\n"
	want(t, ext.Extract(t, `{"msgid": "Long text"}`, accepttest.File("de.po", data)),
		"de.po:11=Langer Text\n\t\"q\" \\ \a\b\f\r\v AB éjoined [msgstr]")
}

// An octal escape is one to three digits and a hex escape every hex digit
// after its x, each the low byte of its value, as msgfmt writes them
// (testdata/oracle). Planted break: hex stopping after two digits, which
// read \x4142 as "A42".
func TestOctalAndHexEscapesAreReadAsMsgfmtReadsThem(t *testing.T) {
	for esc, text := range map[string]string{
		`\x41`: "A", `\x4142`: "B", `\x1234567890abcdef41`: "A", `\X41`: "", `\101`: "A", `\1012`: "A2",
		`\18`: "\x018", `\0101`: "\b1", `\x7e\x7E`: "~~", `\7`: "\a", `\x4A\x4F\x6a`: "JOj",
	} {
		data := header + "\nmsgid \"a\"\nmsgstr \"" + esc + "\"\n"
		got := ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", data))
		if text == "" {
			if got.Error == nil || !strings.Contains(*got.Error, "invalid control sequence") {
				t.Errorf("%s: got %q, want invalid control sequence", esc, shown(got))
			}
			continue
		}
		if got.Error != nil || len(got.Values) != 1 || *got.Values[0].Text != text {
			t.Errorf("%s: got %q, want %q", esc, shown(got), text)
		}
	}
}

// Each plural form is a value of its own, keyed msgstr[n]; a record holds
// them all in msgstr. Planted break: forms keeping only msgstr[0].
func TestPluralFormsAreEachAValue(t *testing.T) {
	want(t, ext.Extract(t, `{"msgid": "One file"}`, accepttest.File("de.po", messages)),
		"de.po:23=Eine Datei [msgstr[0]]", "de.po:24=%d Dateien [msgstr[1]]")
}

// A fuzzy message's translation is not literal, since msgfmt leaves it out
// without --use-fuzzy, and a message that is not fuzzy is literal. As
// msgfmt 0.23.1 does, the last flag line alone says whether it is fuzzy. Planted
// break: hasFlag comparing the flags line whole, which read "c-format,
// fuzzy" as not fuzzy.
func TestAFuzzyMessageIsNotLiteral(t *testing.T) {
	want(t, ext.Extract(t, `{"msgid": "Close"}`, accepttest.File("de.po", messages)), "de.po:28=Schließen [msgstr] (not literal)")
	for _, flags := range []string{"#, fuzzy", "#, c-format, fuzzy", "#,fuzzy", "#, c-format fuzzy", "#,\tfuzzy\t,c-format", "#! fuzzy", "#, no-wrap\n#, fuzzy"} {
		data := header + "\n" + flags + "\nmsgid \"a\"\nmsgstr \"b\"\n"
		got := ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", data))
		if len(got.Values) != 1 || !got.Values[0].NotLiteral {
			t.Errorf("%q: got %q, want the value not literal", flags, shown(got))
		}
	}
	for _, flags := range []string{"#, c-format", "#, Fuzzy", "#, fuzzyx", "# fuzzy", "#. fuzzy", "#| msgid \"fuzzy\"", "#, fuzzy\n#, c-format", "#, fuzzy\n#,", "#! fuzzy\n#!"} {
		data := header + "\n" + flags + "\nmsgid \"a\"\nmsgstr \"b\"\n"
		got := ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", data))
		if got.Error != nil || len(got.Values) != 1 || got.Values[0].NotLiteral {
			t.Errorf("%q: got %q, want the value literal", flags, shown(got))
		}
	}
}

// An obsolete message is left out, as msgfmt leaves it out, though it is
// read: a syntax error in one refuses the file. Planted break: add keeping
// obsolete messages among the entries.
func TestObsoleteMessagesAreLeftOut(t *testing.T) {
	want(t, ext.Extract(t, `{"msgid": "Quit"}`, accepttest.File("de.po", messages)), `no value: no message of de.po has msgid "Quit" without msgctxt`)
	refused(t, `{}`, header+"\n#~ msgid \"Quit\"\n#~ msgstr \"Beenden\" junk\n", `de.po:9: keyword "junk" unknown`)
	want(t, ext.Extract(t, `{}`, accepttest.File("de.po", header+"\n#~| msgid \"Ende\"\n#~msgid \"Quit\"\n#~msgstr \"Beenden\"\n#~ \"!\"\n")),
		`de.po:1={msgctxt: [], msgid: "", msgid_plural: [], msgstr: ["Project-Id-Version: shop 1.4.0\nLanguage: de\nContent-Type: text/plain; charset=UTF-8\nPlural-Forms: nplurals=2; plural=(n != 1);\n"], flags: [], comments: [], references: []}`)
}

// The header's fields are split at its line breaks; a field's value is the
// rest of its line after the colon and its blanks, at the line of the
// string that holds it. Planted break: lineAt returning the msgstr's line,
// which put every field at line 2.
func TestAHeaderFieldIsReadAtItsString(t *testing.T) {
	f := accepttest.File("de.po", messages)
	want(t, ext.Extract(t, `{"header": "Plural-Forms"}`, f), "de.po:6=nplurals=2; plural=(n != 1); [Plural-Forms]")
	want(t, ext.Extract(t, `{"header": "Language"}`, f), "de.po:4=de [Language]")
	split := "msgid \"\"\nmsgstr \"Language:\"\n\"\\tde\\nX-Empty:\\n\"\n\"Lang\"\n\"uage-Team: German\\nLast: \"\n"
	want(t, ext.Extract(t, `{"header": "Language"}`, accepttest.File("de.po", split)), "de.po:3=de [Language]")
	want(t, ext.Extract(t, `{"header": "Language-Team"}`, accepttest.File("de.po", split)), "de.po:5=German [Language-Team]")
	want(t, ext.Extract(t, `{"header": "X-Empty"}`, accepttest.File("de.po", split)), "de.po:3= [X-Empty]")
	want(t, ext.Extract(t, `{"header": "Last"}`, accepttest.File("de.po", split)), "de.po:5= [Last]")
	want(t, ext.Extract(t, `{"header": "language"}`, f), "no value: the header of de.po sets no field language")
	want(t, ext.Extract(t, `{"header": "Language"}`, accepttest.File("de.po", "msgid \"a\"\nmsgstr \"b\"\n")),
		`no value: de.po has no header entry, the message whose msgid is ""`)
}

// A field the header sets twice is refused, since errata would have to
// choose. Planted break: field returning the first.
func TestAHeaderFieldSetTwiceIsRefused(t *testing.T) {
	refused(t, `{"header": "Language"}`, "msgid \"\"\nmsgstr \"Language: de\\n\"\n\"Language: fr\\n\"\n", "de.po:3: the header sets Language twice, at lines 2 and 3")
}

// A header that is fuzzy gives values that are not literal, and a header
// that is not gives literal ones: msgfmt writes a fuzzy header all the
// same (measured), but its flag says no translator checked it. Planted break: header never setting NotLiteral.
func TestAFuzzyHeaderIsNotLiteral(t *testing.T) {
	got := ext.Extract(t, `{"header": "Language"}`, accepttest.File("de.po", "#, fuzzy\n"+header))
	if len(got.Values) != 1 || !got.Values[0].NotLiteral {
		t.Fatalf("got %q, want the value not literal", shown(got))
	}
	got = ext.Extract(t, `{"header": "Language"}`, accepttest.File("de.po", header))
	if len(got.Values) != 1 || got.Values[0].NotLiteral {
		t.Fatalf("got %q, want the value literal", shown(got))
	}
}

// Without msgid or header, each message that is not obsolete is a record
// of its msgctxt and msgid_plural (none or one), msgid, msgstr forms,
// flags (split at commas and blanks), extracted comments (after one blank)
// and references, each node at its line. Planted break: record putting
// the msgid one line below its own.
func TestEveryEntryIsARecord(t *testing.T) {
	got := ext.Extract(t, `{}`, accepttest.File("de.po", messages))
	if got.Error != nil || len(got.Values) != 6 {
		t.Fatalf("got %q, want the header and 5 messages", shown(got))
	}
	var lines []string
	for _, v := range got.Values[1:] {
		lines = append(lines, render(*v.Data, true))
	}
	wantLines := []string{
		`11@{msgctxt: 11@[], msgid: 11@"Save %s", msgid_plural: 11@[], msgstr: 12@[12@"%s speichern"], flags: 10@[10@"c-format"], comments: 8@[8@"The button that saves the cart."], references: 9@[9@"src/cart.c:12", 9@"src/cart.c:40"]}`,
		`14@{msgctxt: 14@[14@"menu"], msgid: 15@"Open", msgid_plural: 14@[], msgstr: 16@[16@"Öffnen"], flags: 14@[], comments: 14@[], references: 14@[]}`,
		`18@{msgctxt: 18@[], msgid: 18@"Open", msgid_plural: 18@[], msgstr: 19@[19@"Offen"], flags: 18@[], comments: 18@[], references: 18@[]}`,
		`21@{msgctxt: 21@[], msgid: 21@"One file", msgid_plural: 22@[22@"%d files"], msgstr: 23@[23@"Eine Datei", 24@"%d Dateien"], flags: 21@[], comments: 21@[], references: 21@[]}`,
		`27@{msgctxt: 27@[], msgid: 27@"Close", msgid_plural: 27@[], msgstr: 28@[28@"Schließen"], flags: 26@[26@"fuzzy"], comments: 27@[], references: 27@[]}`,
	}
	if strings.Join(lines, "\n") != strings.Join(wantLines, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(wantLines, "\n"))
	}
	for _, v := range got.Values {
		if v.NotLiteral {
			t.Fatalf("a record is marked not literal: %q", shown(got))
		}
	}
}

// Comments are kept by kind: flags of "#," and "#!" split at commas and
// blanks, an extracted comment with one blank after "#." dropped, the
// words of "#:" with a name between U+2068 and U+2069 one word, and a
// translator's comment and the previous strings not kept. Planted break:
// references splitting at the blank inside the isolates.
func TestCommentsAreKeptByKind(t *testing.T) {
	data := header + "\n# translator\n#.  two blanks\n#.\n#,no-wrap, range: 1..5\n#! x\n#: a.c:1\t\u2068b c.d\u2069:2 \u2068e f\n#| msgid \"old\"\nmsgid \"a\"\nmsgstr \"b\"\r\n"
	got := ext.Extract(t, `{}`, accepttest.File("de.po", data))
	if len(got.Values) != 2 {
		t.Fatalf("got %q", shown(got))
	}
	wantRecord := `{msgctxt: [], msgid: "a", msgid_plural: [], msgstr: ["b"], flags: ["no-wrap", "range:", "1..5", "x"], comments: [" two blanks", ""], references: ["a.c:1", "\u2068b c.d\u2069:2", "\u2068e", "f"]}`
	if g := render(*got.Values[1].Data, false); g != wantRecord {
		t.Fatalf("got  %s\nwant %s", g, wantRecord)
	}
}

// A file of several catalogs gives each file's values in the files' order.
// Planted break: extract stopping after the first file's values.
func TestEachFileGivesItsValues(t *testing.T) {
	fr := strings.Replace(messages, "Language: de", "Language: fr", 1)
	want(t, ext.Extract(t, `{"header": "Language"}`, accepttest.File("de.po", messages), accepttest.File("fr.po", fr)),
		"de.po:4=de [Language]", "fr.po:4=fr [Language]")
}

// Two messages of one msgctxt and msgid are refused as msgfmt refuses
// them, obsolete ones included, and a message without msgctxt is not one
// whose msgctxt is "". Planted break: add keying a message by msgid alone.
func TestADuplicateMessageIsRefused(t *testing.T) {
	refused(t, `{}`, header+"\nmsgid \"a\"\nmsgstr \"1\"\n\nmsgid \"a\"\nmsgstr \"2\"\n", "de.po:11: duplicate message definition", `msgid "a" was defined first at line 8`)
	refused(t, `{}`, header+"\nmsgid \"a\"\nmsgstr \"1\"\n\n#~ msgid \"a\"\n#~ msgstr \"2\"\n", "de.po:11: duplicate message definition")
	refused(t, `{}`, header+"\nmsgid \"a\"\nmsgid_plural \"as\"\nmsgstr[0] \"1\"\n\nmsgid \"a\"\nmsgstr \"2\"\n", "de.po:12: duplicate message definition")
	refused(t, `{}`, header+"\nmsgid \"\"\nmsgstr \"x\"\n", `de.po:8: duplicate message definition, as msgfmt says: msgid "" was defined first at line 1`)
	got := ext.Extract(t, `{}`, accepttest.File("de.po", header+"\nmsgctxt \"c\"\nmsgid \"a\"\nmsgstr \"1\"\n\nmsgid \"a\"\nmsgstr \"2\"\n\nmsgctxt \"\"\nmsgid \"a\"\nmsgstr \"3\"\n"))
	if got.Error != nil || len(got.Values) != 4 {
		t.Fatalf("got %q, want 4 records", shown(got))
	}
}

// What msgfmt refuses, errata refuses, naming the line msgfmt names
// (testdata/oracle). Planted break: index taking any
// number, which read msgstr[2] after msgstr[0].
func TestWhatMsgfmtRefusesIsRefused(t *testing.T) {
	for data, msg := range map[string]string{
		"msgid \"a\"\n":                                                               "de.po:1: missing 'msgstr' section",
		"msgid \"a\"\n# c\nmsgstr \"b\"\n":                                            "de.po:1: missing 'msgstr' section",
		"msgid \"a\"\n# c\n\"b\"\nmsgstr \"c\"\n":                                     "de.po:1: missing 'msgstr' section",
		"#| msgid \"old\"\n# c\nmsgid \"a\"\nmsgstr \"b\"\n":                          "de.po:2: a syntax error",
		"#| msgid \"old\"\n":                                                          "de.po:2: a syntax error",
		"#| msgstr \"old\"\nmsgid \"a\"\nmsgstr \"b\"\n":                              "de.po:1: a syntax error",
		"#| msgid \"a\"\n#| msgctxt \"c\"\nmsgid \"a\"\nmsgstr \"b\"\n":               "de.po:2: a syntax error",
		"msgctxt \"c\"\nmsgstr \"b\"\n":                                               "de.po:2: a syntax error",
		"msgctxt \"c\"\nmsgctxt \"d\"\nmsgid \"a\"\nmsgstr \"b\"\n":                   "de.po:2: a syntax error",
		"msgid \"a\"\nmsgstr\n":                                                       "de.po:3: a syntax error, as msgfmt says: msgstr is followed by the end of the file",
		"msgid \"a\" msgstr \"b\" junk\n":                                             `de.po:1: keyword "junk" unknown`,
		"MSGID \"a\"\nmsgstr \"b\"\n":                                                 `keyword "MSGID" unknown`,
		"domain \"x\"\nmsgid \"a\"\nmsgstr \"b\"\n":                                   "de.po:1: a domain directive",
		"msgid \"a\nmsgstr \"b\"\n":                                                   "de.po:1: end-of-line within string",
		"msgid \"a\"\nmsgstr \"b":                                                     "de.po:2: the file ends within a string",
		"msgid \"a\"\nmsgstr \"b\\":                                                   "de.po:2: the file ends within a string",
		"msgid \"a\"\nmsgstr \"\\1":                                                   "de.po:2: the file ends within a string",
		"msgid \"a\"\nmsgstr \"\\x41":                                                 "de.po:2: the file ends within a string",
		"msgid \"a\"\nmsgstr \"\\x":                                                   `de.po:2: invalid control sequence "\\x"`,
		"ab \"a\"\n":                                                                  `de.po:1: keyword "ab" unknown`,
		"za \"a\"\n":                                                                  `de.po:1: keyword "za" unknown`,
		"Ab \"a\"\n":                                                                  `de.po:1: keyword "Ab" unknown`,
		"Zb \"a\"\n":                                                                  `de.po:1: keyword "Zb" unknown`,
		"msgid \"a\"\nmsgstr \"\\q\"\n":                                               `de.po:2: invalid control sequence "\\q"`,
		"msgid \"a\"\nmsgstr \"\\'\\?\"\n":                                            "invalid control sequence",
		"msgid \"a\"\nmsgstr \"\\x\"\n":                                               "invalid control sequence",
		"msgid \"a\"\nmsgstr \"\\u00e9\"\n":                                           "invalid control sequence",
		"msgid \"a\"\nmsgstr \"b\\\r\nc\"\n":                                          "invalid control sequence",
		"msgid \"a\"\r\nmsgstr \"b\"\r\n\r\nmsgid \"a\"\r\nmsgstr \"c\"\r\n":          "de.po:4: duplicate message definition",
		"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr \"c\"\n":                             "de.po:3: a syntax error",
		"msgid \"a\"\nmsgid_plural \"b\"\n":                                           "de.po:1: missing 'msgstr' section",
		"msgid \"a\"\nmsgstr[0] \"c\"\n":                                              "de.po:1: missing 'msgid_plural' section",
		"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[1] \"c\"\n":                          "de.po:3: first plural form has nonzero index",
		"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[0] \"c\"\nmsgstr[2] \"d\"\n":         "de.po:4: plural form has wrong index, as msgfmt says: msgstr[2], where msgstr[1] was due",
		"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[+0] \"c\"\n":                         "de.po:3: a syntax error",
		"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[0 \"c\"\n":                           "de.po:3: a syntax error",
		"msgid \"a\"\nmsgstr \"\\x4\" \"1\"\n":                                        "de.po:2: context separator <EOT> within string",
		"msgctxt \"c\\004\"\nmsgid \"a\"\nmsgstr \"b\"\n":                             "de.po:1: context separator <EOT> within string",
		"msgid \"a\\n\"\nmsgstr \"b\"\n":                                              `de.po:2: 'msgid' and 'msgstr' entries do not both end with '\n'`,
		"#, fuzzy\nmsgid \"a\"\nmsgstr \"\\nb\"\n":                                    `de.po:3: 'msgid' and 'msgstr' entries do not both begin with '\n'`,
		"msgid \"a\"\nmsgid_plural \"b\\n\"\nmsgstr[0] \"c\"\n":                       `de.po:3: 'msgid' and 'msgid_plural' entries do not both end`,
		"msgid \"\\na\"\nmsgid_plural \"\\nb\"\nmsgstr[0] \"\\nc\"\nmsgstr[1] \"\"\n": `de.po:3: 'msgid' and 'msgstr[1]' entries do not both begin`,
		"msgid \"a\"\n#~ msgstr \"b\"\n":                                              "de.po:2: inconsistent use of #~",
		"#~ msgid \"a\"\nmsgstr \"b\"\n":                                              "de.po:2: inconsistent use of #~",
		"#~ msgid \"a\"\n#~ msgstr \"b\"\n\"c\"\n":                                    "de.po:3: inconsistent use of #~",
		"#~ msgid \"a\"\n#~ msgid_plural \"b\"\nmsgstr[0] \"c\"\n":                    "de.po:3: inconsistent use of #~",
		"#~| msgid \"a\"\nmsgid \"a\"\nmsgstr \"b\"\n":                                "de.po:2: inconsistent use of #~",
		"msgid \"a\"\u00a0msgstr \"b\"\n":                                             "de.po:1: a syntax error",
		"msgid 5\n":                                                                   "de.po:1: a syntax error, as msgfmt says: msgid is followed by the number 5",
		"\"a\"\n":                                                                     "de.po:1: a syntax error, as msgfmt says: a string where a message starts",
		"msgstr \"a\"\n":                                                              "de.po:1: a syntax error",
	} {
		refused(t, `{}`, data, msg)
	}
}

// Blanks between tokens are any of space, tab, LF, CRLF, form feed and
// vertical tab, an index may hold them, a string may follow its keyword
// with none, and a backslash before a LF joins a string's lines, as msgfmt
// reads them. Planted break: next not skipping a form feed.
func TestBlanksAreReadAsMsgfmtReadsThem(t *testing.T) {
	data := "msgid\"a\"msgstr\"b\"\f\vmsgid \"c\" msgid_plural\t\"d\"\r\nmsgstr [ 00 ] \"e\"\nmsgstr[\n1\n] \"f\"\n  msgid \"g\"\n\tmsgstr \"h\\\ni\"\n"
	want(t, ext.Extract(t, `{"msgid": "c"}`, accepttest.File("de.po", data)), "de.po:2=e [msgstr[0]]", "de.po:5=f [msgstr[1]]")
	want(t, ext.Extract(t, `{"msgid": "g"}`, accepttest.File("de.po", data)), "de.po:7=hi [msgstr]")
}

// A backslash before a LF is dropped with the LF wherever it stands, as
// msgfmt's lex_getc drops it: between the digits of an escape and before
// the escape's letter, in a keyword, between a keyword and its string, and
// in a comment, which then runs on over the next line and may swallow a
// msgid (review probes 7, 9, 10 and 64 of #302, measured with msgfmt
// 0.23.1). A value's line is the file's line of its string, the pairs
// dropped before it counted, and so is the line of an error. A backslash
// before a CRLF joins nothing. Planted break: joined counting only the
// pairs before off, which put a string right after a pair a line up.
func TestABackslashBeforeALFIsDroppedWhereverItStands(t *testing.T) {
	data := header + "\nmsgid \"a\"\nmsgstr \"\\10\\\n1\\x4\\\n2\"\nmsg\\\nid \"b\"\nmsgstr \\\n\"x\"\n# c:\\\r\nmsgid \"d\"\nmsgstr \"x\\\\\nny\"\n"
	for id, value := range map[string]string{"a": "de.po:9=AB [msgstr]", "b": "de.po:15=x [msgstr]", "d": "de.po:18=x\ny [msgstr]"} {
		want(t, ext.Extract(t, `{"msgid": "`+id+`"}`, accepttest.File("de.po", data)), value)
	}
	ascii := "msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ASCII\\n\"\n\n# c\\\nd\n"
	want(t, ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", ascii+"#. \\\né\nmsgid \"a\"\nmsgstr \"b\"\n")), "de.po:9=b [msgstr]")
	for data, msg := range map[string]string{
		"# see C:\\\nmsgid \"a\"\nmsgstr \"x\"\n":           "de.po:3: a syntax error",
		"msgid \"a\" #. x\\\nmsgstr \"b\"\n":                "de.po:1: missing 'msgstr' section",
		"msgid \"a\"\nmsgstr \"b\"\n\\":                     "de.po:3: a syntax error",
		"msgid \"a\"\nmsgstr \"b\\\r\nc\"\n":                "de.po:2: invalid control sequence",
		ascii + "msgid \"a\"\nmsgstr \"\\\nb\" \\\n\"é\"\n": "de.po:7: a character past ASCII",
	} {
		refused(t, `{}`, data, msg)
	}
}

// What errata cannot vouch for is refused, though msgfmt reads it: an
// escape that writes NUL (msgfmt ends the string there) or bytes that are
// not UTF-8, a lone CR, and a charset that is not UTF-8 or ASCII. So is
// what msgfmt refuses: a byte order mark, a character past ASCII in a
// string of a file that declares ASCII or one an escape writes in a message
// msgfmt writes there, its previous strings (#|) too, or in a message
// msgfmt writes, a fuzzy one too, in a file that declares the placeholder
// CHARSET or no charset, and a binary MO file. Planted break: check passing ISO-8859-1.
func TestWhatErrataCannotVouchForIsRefused(t *testing.T) {
	cs := func(charset string) string {
		return "msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=" + charset + "\\n\"\n\nmsgid \"a\"\nmsgstr \"é\"\n"
	}
	for data, msg := range map[string]string{
		header + "\nmsgid \"a\"\nmsgstr \"x\\0y\"\n":       "de.po:9: an escape writes NUL",
		header + "\nmsgid \"a\"\nmsgstr \"x\\x00\"\n":      "de.po:9: an escape writes NUL",
		header + "\nmsgid \"a\"\nmsgstr \"\\xff\"\n":       "de.po:9: the escapes of the msgstr string write bytes that are not UTF-8",
		header + "\nmsgid \"a\"\nmsgstr \"\\303\" \"x\"\n": "de.po:9: the escapes of the msgstr string",
		header + "\nmsgid \"a\"\nmsgstr \"\\351\"\n":       "not UTF-8",
		header + "\nmsgid \"a\"\nmsgstr \"\xe9\"\n":        "de.po:9: a byte that is not UTF-8",
		header + "\n# \xff\nmsgid \"a\"\nmsgstr \"b\"\n":   "de.po:8: a byte that is not UTF-8",
		header + "\nmsgid \"a\"\rmsgstr \"b\"\n":           "de.po:8: a CR that no LF follows",
		header + "\n#, fuzzy\rmsgid \"a\"\nmsgstr \"b\"\n": "de.po:8: a CR that no LF follows",
		header + "\nmsgid \"a\"\nmsgstr \"b\"\r":           "de.po:9: a CR that no LF follows",
		"\xef\xbb\xbf" + header:                            "de.po:1: the file starts with a byte order mark",
		cs("ISO-8859-1"):                                   `de.po:2: the header declares the charset "ISO-8859-1"; errata reads a catalog in UTF-8 or ASCII`,
		cs("utf8"):                                         `the charset "utf8"`,
		cs("UTF-8;"):                                       `the charset "UTF-8;"`,
		cs("CHARSET"):                                      `de.po:4: a character past ASCII in a message of a file whose header declares the charset "CHARSET"`,
		cs("ASCII"):                                        `de.po:5: a character past ASCII in a file whose header declares the charset "ASCII", which msgfmt calls an invalid multibyte sequence`,
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ASCII\\n\"\n\n#~ msgid \"é\"\n#~ msgstr \"b\"\n":                    "de.po:4: a character past ASCII in a file whose header declares the charset \"ASCII\"",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ASCII\\n\"\n\nmsgid \"a\"\nmsgstr \"\"\n\"\\303\\251\"\n":           "de.po:5: an escape writes a character past ASCII in a message of a file whose header declares the charset \"ASCII\"",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ASCII\\n\"\n\n#| msgid \"\\303\\251\"\nmsgid \"a\"\nmsgstr \"x\"\n": "de.po:6: an escape writes a character past ASCII in a message of a file whose header declares the charset \"ASCII\"",
		"msgid \"a\"\nmsgstr \"é\"\n":           "de.po:1: a character past ASCII in a message of a file whose header declares no charset",
		"#, fuzzy\nmsgid \"é\"\nmsgstr \"b\"\n": "de.po:2: a character past ASCII in a message of a file whose header declares no charset",
		"msgctxt \"c\"\nmsgid \"\"\nmsgstr \"charset=UTF-8\"\n\nmsgid \"a\"\nmsgstr \"é\"\n": "declares no charset",
		"msgid \"\"\nmsgid_plural \"p\"\nmsgstr[0] \"charset=UTF-8\\n\"\n":                   "de.po:1: the header entry (msgid \"\") has msgid_plural",
		"\xde\x12\x04\x95\x00\x00\x00\x00":                                                   "de.po: a binary MO catalog, which errata does not read",
		"\x95\x04\x12\xde\x00\x00\x00\x00":                                                   "a binary MO catalog",
	} {
		refused(t, `{}`, data, msg)
	}
}

// A charset gettext reads as UTF-8 or ASCII is read, in any case, and so is
// a file whose header declares the placeholder CHARSET, as a template does,
// or declares none, when the messages msgfmt writes are ASCII: a comment or
// an untranslated msgid past ASCII does not count, as msgfmt does not look
// at them. Only the first charset= counts, up to a blank. Planted break: charset reading up to the line's end, which read
// "UTF-8 " as another charset.
func TestUTF8AndASCIIAreRead(t *testing.T) {
	for _, c := range []struct{ charset, msgstr string }{
		{"UTF-8", "é"}, {"utf-8", "é"}, {"UTF-8 ", "é"}, {"UTF-8\\nX: charset=ISO-8859-1", "é"},
		{"ASCII", "b"}, {"us-ascii", "b"}, {"ANSI_X3.4-1968", "b"}, {"CHARSET", "b"},
	} {
		data := "msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=" + c.charset + "\\n\"\n\nmsgid \"a\"\nmsgstr \"" + c.msgstr + "\"\n"
		got := ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", data))
		if got.Error != nil || len(got.Values) != 1 || *got.Values[0].Text != c.msgstr {
			t.Errorf("charset %q: got %q", c.charset, shown(got))
		}
	}
	want(t, ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", "msgid \"a\"\nmsgstr \"b\"\n")), "de.po:2=b [msgstr]")
	body := "# é\nmsgid \"a\"\nmsgstr \"b\"\n\nmsgid \"é\"\nmsgstr \"\"\n"
	want(t, ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", "msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=CHARSET\\n\"\n\n"+body)), "de.po:6=b [msgstr]")
	want(t, ext.Extract(t, `{"msgid": "a"}`, accepttest.File("de.po", body)), "de.po:3=b [msgstr]")
}

// A file holding more entries and comments than max_bytes allows is refused
// before it is read, naming the bound to raise. Planted break: vouch
// counting against max_bytes itself, which read the file.
func TestMoreEntriesThanMaxBytesAllowsAreRefused(t *testing.T) {
	data := header + strings.Repeat("#\n", 200)
	got := ext.Within(int64(len(data))).Extract(t, `{}`, accepttest.File("de.po", data))
	if got.Error == nil || !strings.Contains(*got.Error, "de.po: the file holds 201 keywords msgid and comments, more than the") || !strings.Contains(*got.Error, "raise max_bytes") {
		t.Fatalf("got %q", shown(got))
	}
	if got := ext.Within(int64(len(data))*unitBytes).Extract(t, `{}`, accepttest.File("de.po", data)); got.Error != nil {
		t.Fatalf("got %q at %d bytes for each unit", shown(got), unitBytes)
	}
}

// Records past wire.MaxValues nodes are refused, naming the line where the
// count passed it. Planted break: add counting each record as one node.
func TestRecordsPastTheMostValuesAreRefused(t *testing.T) {
	var b strings.Builder
	for i := range wire.MaxValues/9 + 1 {
		b.WriteString("msgid \"" + strconv.Itoa(i) + "\"\nmsgstr \"x\"\n")
	}
	got := ext.Within(1<<30).Extract(t, `{}`, accepttest.File("de.po", b.String()))
	if got.Error == nil || !strings.Contains(*got.Error, "values, the limit") {
		t.Fatalf("got %d values, want the limit refused", len(got.Values))
	}
}
