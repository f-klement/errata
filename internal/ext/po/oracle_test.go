package po

import (
	"encoding/hex"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The reader is compared with GNU gettext's msgfmt through a corpus of
// generated PO files and what msgfmt made of each (testdata/oracle/
// oracle.py): its refusal, or every message of the MO file it writes with
// --use-fuzzy, whether the one it writes without leaves it out, and the
// counts --statistics prints. msgfmt is not in the CI image, so the corpus
// is committed. TestRegenerateOracleCorpus writes it again where msgfmt and
// python3 are installed, as in a pod of the CI image:
//
//	apt-get install -y --no-install-recommends gettext python3
//	ERRATA_PO_ORACLE=1 go test ./internal/ext/po -run TestRegenerateOracleCorpus

// corpusPath is the committed corpus.
const corpusPath = "testdata/oracle/msgfmt.json"

// msgfmtFrom is the release of gettext the corpus came from, which
// oracle.py pins. Moving the pin without writing the corpus again fails
// TestOraclePinsTheRelease.
const msgfmtFrom = "0.23.1"

// TestOraclePinsTheRelease holds the oracle's pin to the release its corpus
// came from, and the package's doc to both. CI never runs the oracle, so a
// bump of the pin alone would pass every other test. Planted break: the
// oracle's PIN bumped to 0.23.2.
func TestOraclePinsTheRelease(t *testing.T) {
	for file, want := range map[string]string{
		"testdata/oracle/oracle.py": `PIN = "` + msgfmtFrom + `"`,
		"po.go":                     "GNU gettext " + msgfmtFrom + "'s msgfmt",
		"lex.go":                    "gettext " + msgfmtFrom + "'s po-lex.c",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not hold %q: write the corpus again (oracle_test.go) and move the release", file, want)
		}
	}
}

// TestRegenerateOracleCorpus writes the corpus again from msgfmt.
func TestRegenerateOracleCorpus(t *testing.T) {
	if os.Getenv("ERRATA_PO_ORACLE") == "" {
		t.Skip("set ERRATA_PO_ORACLE where msgfmt " + msgfmtFrom + " and python3 are installed to write the oracle corpus again")
	}
	extracttest.WriteCorpus(t, corpusPath, inputs(), "python3", "-I", "testdata/oracle/oracle.py")
}

// The pieces of generated files: the headers a catalog declares its
// charset in, or none; contexts and msgids drawn from small pools, so
// messages meet as duplicates; texts that hold every escape msgfmt reads
// and some it refuses, characters past ASCII, the escapes errata refuses
// itself, and a backslash and a LF inside an escape; comments, one past
// ASCII, which msgfmt reads in a file that declares ASCII; and now and then
// a comment that ends in a backslash, which runs on over the next line,
// and a keyword split by a backslash and a LF (someComment, keyword).
var (
	headers = []string{
		"", "", "",
		"msgid \"\"\nmsgstr \"\"\n\"Content-Type: text/plain; charset=UTF-8\\n\"\n\"Plural-Forms: nplurals=2; plural=(n != 1);\\n\"\n",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=UTF-8\\n\"\n",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=utf-8\\n\"\n",
		"#, fuzzy\nmsgid \"\"\nmsgstr \"\"\n\"Content-Type: text/plain; charset=UTF-8\\n\"\n",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=CHARSET\\n\"\n",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ASCII\\n\"\n",
		"msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=ISO-8859-1\\n\"\n",
		"msgid \"\"\nmsgstr \"\"\n",
		"msgid \"\"\nmsgstr \"Language: de\\n\"\n\"Content-\" \"Type: text/plain; charset=UTF-8\\n\"\n",
	}
	contexts = []string{"menu", "", "c"}
	ids      = []string{"a", "a", "b", "Open", "Save %s", "", "é", "a\\tb", "\\x61"}
	texts    = []string{
		"", "", "x", "Offen", "é", "\\n", "\\t", "\\\"", "\\\\", "\\a\\b\\f\\v\\r", "\\101", "\\1012", "\\x41", "\\x4142",
		"\\303\\251", "\\0", "\\x00", "\\xff", "\\351", "%s", "\t", " ", "a\\\nb",
		"\\10\\\n1", "\\x4\\\n1", "a\\\\\nnb",
	}
	// invalid are escapes msgfmt refuses, written now and then in place of
	// a text, so that most files hold none.
	invalid  = []string{"\\q", "\\'", "\\?", "\\x"}
	comments = []string{"# t", "#. extracted", "#: a.c:1", "#, fuzzy", "#, c-format", "#,fuzzy, c-format", "#! fuzzy", "#, c-format fuzzy", "#,", "#", "#. é"}
	// runOn are comments that end in a backslash.
	runOn = []string{"# see C:\\", "#. Translators: \\", "#, fuzzy \\"}
	junk  = []string{"junk", "msgstr", "\"", "[", "]", "#~", "#|", "domain \"d\"", "\xe9", "msgid_plural \"p\"", "msgstr[1] \"y\"", "\r", " ", "5"}
)

// inputs are the corpus's files.
func inputs() []string {
	return extracttest.GenerateCorpus(302, func(r *rand.Rand) string {
		var b strings.Builder
		if r.IntN(10) == 0 {
			return soup(r)
		}
		if r.IntN(30) == 0 {
			b.WriteString("\xef\xbb\xbf")
		}
		b.WriteString(headers[r.IntN(len(headers))])
		for range 1 + r.IntN(6) {
			b.WriteString("\n")
			message(r, &b)
		}
		data := b.String()
		if r.IntN(4) == 0 {
			data = strings.ReplaceAll(data, "\n", "\r\n")
		}
		return data
	})
}

// soup is a file of pieces in any order, most of which msgfmt refuses.
func soup(r *rand.Rand) string {
	var b strings.Builder
	for range r.IntN(20) {
		switch r.IntN(4) {
		case 0:
			b.WriteString(junk[r.IntN(len(junk))])
		case 1:
			b.WriteString(someComment(r) + "\n")
		case 2:
			b.WriteString(keyword(r, []string{"msgctxt", "msgid", "msgid_plural", "msgstr", "msgstr[0]"}[r.IntN(5)]))
		default:
			b.WriteString(" \"" + text(r) + "\"\n")
		}
	}
	return b.String()
}

// message writes one message to b: comments, previous strings, a context,
// a msgid and its translation, perhaps plural, perhaps obsolete, and now
// and then a piece out of place.
func message(r *rand.Rand, b *strings.Builder) {
	for range r.IntN(3) {
		b.WriteString(someComment(r) + "\n")
	}
	prefix := ""
	if r.IntN(8) == 0 {
		prefix = "#~ "
	}
	line := func(s string) {
		if r.IntN(150) == 0 {
			b.WriteString(junk[r.IntN(len(junk))])
		}
		b.WriteString(prefix + strings.ReplaceAll(s, "\n", "\n"+prefix) + "\n")
	}
	if r.IntN(10) == 0 {
		mark := "#| "
		if prefix != "" {
			mark = "#~| "
		}
		b.WriteString(mark + "msgid \"old\"\n")
	}
	if r.IntN(4) == 0 {
		line(keyword(r, "msgctxt") + " " + strs(r, contexts[r.IntN(len(contexts))]))
	}
	id := ids[r.IntN(len(ids))]
	if r.IntN(3) != 0 {
		// Most ids are new to the file; the others test duplicates.
		id += strconv.Itoa(r.IntN(1000))
	}
	line(keyword(r, "msgid") + " " + strs(r, id))
	if r.IntN(4) != 0 {
		line(keyword(r, "msgstr") + " " + strs(r, text(r)))
		return
	}
	line(keyword(r, "msgid_plural") + " " + strs(r, "p"))
	for i := range 1 + r.IntN(3) {
		n := i
		if r.IntN(15) == 0 {
			n++
		}
		line(keyword(r, "msgstr") + "[" + strconv.Itoa(n) + "] " + strs(r, text(r)))
	}
}

// someComment is a comment, now and then one that ends in a backslash.
func someComment(r *rand.Rand) string {
	if r.IntN(30) == 0 {
		return runOn[r.IntN(len(runOn))]
	}
	return comments[r.IntN(len(comments))]
}

// keyword is the keyword k, now and then split by a backslash and a LF.
func keyword(r *rand.Rand, k string) string {
	if r.IntN(60) == 0 {
		cut := 1 + r.IntN(len(k)-1)
		return k[:cut] + "\\\n" + k[cut:]
	}
	return k
}

// text is a translation's text, now and then with an escape msgfmt refuses.
func text(r *rand.Rand) string {
	if r.IntN(60) == 0 {
		return invalid[r.IntN(len(invalid))]
	}
	return texts[r.IntN(len(texts))]
}

// strs writes text as one string, or now and then as two adjacent ones on
// one line or on two.
func strs(r *rand.Rand, text string) string {
	cut := r.IntN(len(text) + 1)
	for cut > 0 && cut < len(text) && (text[cut-1] == '\\' || text[cut] >= 0x80 && text[cut] < 0xc0) {
		cut--
	}
	switch r.IntN(4) {
	case 0:
		return "\"" + text[:cut] + "\" \"" + text[cut:] + "\""
	case 1:
		return "\"\"\n\"" + text + "\""
	}
	return "\"" + text + "\""
}

// own are the refusals of errata's own: files msgfmt reads, and errata does
// not, since it cannot vouch for the text, as the package's doc says.
var own = []string{"an escape writes NUL", "write bytes that are not UTF-8", "a CR that no LF follows", "the header declares the charset", "a domain directive", "has msgid_plural, and a header"}

// The reader reads every file of the corpus as msgfmt read it: each message
// msgfmt writes, with its context, msgid, msgid_plural, forms and whether
// it is fuzzy, and none other; the counts of translated, fuzzy and
// untranslated messages msgfmt prints; and a refusal of each file msgfmt
// refused. A file errata refuses for a reason of its own, one of own, is
// not compared. Planted breaks: the lexer reading \x as one hex digit at
// most, which read "\x4142" as "A42"; and joining a backslash and a LF
// only where the backslash starts an escape in a string, as the lexer did
// before #302's review.
func TestReaderAgreesWithMsgfmt(t *testing.T) {
	cases := extracttest.ReadCorpus(t, corpusPath, inputs())
	compared, refused, ownRefused, sameLine := 0, 0, 0, 0
	for i, c := range cases {
		cat, err := parse("f", c.File(), 1<<30)
		switch {
		case c.Refused != "" && err == nil:
			t.Errorf("case %d %q: msgfmt refuses it (%s) and errata reads it", i, c.File(), c.Refused)
		case c.Refused != "":
			refused++
			if strings.HasPrefix(c.Refused, errorLine(err)) {
				sameLine++
			}
		case err != nil && ownRefusal(err):
			ownRefused++
		case err != nil:
			t.Errorf("case %d %q: msgfmt reads %q and errata refuses it: %v", i, c.File(), c.Entries, err)
		default:
			compared += compare(t, i, c.File(), c.Entries, cat)
		}
	}
	// The corpus must hold each outcome in number, or it compares little.
	if compared < extracttest.OracleCases/4 || refused < extracttest.OracleCases/10 || ownRefused < extracttest.OracleCases/40 {
		t.Errorf("the corpus compares %d messages, with %d refusals and %d of errata's own", compared, refused, ownRefused)
	}
	t.Logf("%d messages compared, %d refusals (%d at msgfmt's first line), %d of errata's own", compared, refused, sameLine, ownRefused)
}

// errorLine is the "f:N:" an error of the reader starts with.
func errorLine(err error) string {
	msg := err.Error()
	if i := strings.Index(msg[2:], ":"); strings.HasPrefix(msg, "f:") && i > 0 {
		return msg[:i+3]
	}
	return "f:"
}

func ownRefusal(err error) bool {
	for _, o := range own {
		if strings.Contains(err.Error(), o) {
			return true
		}
	}
	return false
}

// compare fails t when cat's messages and counts are not msgfmt's, entries,
// and returns how many it compared.
func compare(t *testing.T, i int, file []byte, entries [][]string, cat *catalog) int {
	t.Helper()
	got, stats := rows(cat)
	want := slices.Clone(entries[1:])
	key := func(a, b []string) int { return strings.Compare(strings.Join(a, " "), strings.Join(b, " ")) }
	slices.SortFunc(got, key)
	slices.SortFunc(want, key)
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("case %d %q: errata reads\n%q\nmsgfmt\n%q", i, file, got, want)
	}
	if !slices.Equal(stats, entries[0]) {
		t.Errorf("case %d %q: errata counts %q, msgfmt %q", i, file, stats, entries[0])
	}
	return len(want)
}

// rows are cat's messages as oracle.py writes those of an MO file, and the
// counts msgfmt --statistics prints. msgfmt writes a message whose first
// form is not empty; it counts the header in none of the counts, a message
// whose first form is empty as untranslated, and the others as fuzzy or
// translated.
func rows(cat *catalog) ([][]string, []string) {
	var out [][]string
	var translated, fuzzy, untranslated int
	for _, e := range cat.entries {
		switch {
		case !e.written():
			untranslated++
			continue
		case e.isHeader():
		case e.fuzzy:
			fuzzy++
		default:
			translated++
		}
		out = append(out, row(e))
	}
	return out, []string{"stats", strconv.Itoa(translated), strconv.Itoa(fuzzy), strconv.Itoa(untranslated)}
}

// charsetValue is a header's charset declaration, which msgfmt rewrites to
// UTF-8 in the MO file it writes.
var charsetValue = regexp.MustCompile(`charset=[^ \t\n]*`)

// row is e as oracle.py writes a message.
func row(e *entry) []string {
	r := []string{"", "-", hex.EncodeToString([]byte(e.id.text)), "-"}
	if e.isHeader() {
		// msgfmt writes a fuzzy header without --use-fuzzy, so the
		// oracle cannot see its flag, and converts its charset to UTF-8.
		return append(r, hex.EncodeToString([]byte(charsetValue.ReplaceAllString(e.forms[0].text, "charset=UTF-8"))))
	}
	if e.fuzzy {
		r[0] = "fuzzy"
	}
	if e.ctx != nil {
		r[1] = "c:" + hex.EncodeToString([]byte(e.ctx.text))
	}
	if e.plural != nil {
		r[3] = hex.EncodeToString([]byte(e.plural.text))
	}
	for _, f := range e.forms {
		r = append(r, hex.EncodeToString([]byte(f.text)))
	}
	return r
}
