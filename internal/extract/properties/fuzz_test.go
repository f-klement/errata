package properties

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/coretest"
)

// encodingNames are the settings of encoding:, none first.
var encodingNames = []string{"", "iso-8859-1", "utf-8"}

// The properties reader reads any file, in each encoding, into keys and
// values at lines inside it, and every key and value it reads, written
// again as Properties.store(OutputStream) writes them, reads back as
// itself. Under iso-8859-1 it reads the file as utf-8 reads the file's
// bytes each turned into the character of its value, since Java's grammar
// reads characters and ISO 8859-1 is that turn (encoding).
func FuzzProperties(f *testing.F) {
	f.Add("fruits  apple, \\\n   banana\n# c \\\n\\:\\= = x\n", "fruits", uint8(0))
	f.Add("a=\\u0041\\uD83D\\uDE00\\uD83Dx\r\n\\\n#c\r\\\n  b c\\\r\n d", "a", uint8(1))
	f.Add("\f k \t:= \\t\\n\\r\\f\\z\\\\\n!c\n\\u12", "k", uint8(2))
	f.Add("caf\xc3\xa9=\xe9\\\n \xc3\xa9\n# \xff\n\\u00e9=\xe9", "é", uint8(0))
	f.Add("a=caf\xe9\nb\xff=1\n", "a", uint8(1))
	f.Add("x=1\n\\u00e9=caf\xc3\xa9\n", "\u00e9", uint8(0))
	f.Fuzz(func(t *testing.T, data, key string, enc uint8) {
		name := encodingNames[int(enc)%len(encodingNames)]
		e, err := Build(Spec{File: "f", Key: key, Encoding: name})
		if err != nil {
			return
		}
		l, _ := parseEncoding(name)
		coretest.CheckEntryValues(t, e.(core.EntryExtractor), []byte(data), decodedLen([]byte(data), l == latin1))
		checkWrittenBack(t, loader{enc: l}, []byte(data))
		if l == latin1 {
			checkLatin1IsUTF8OfTheBytes(t, []byte(data))
		}
		if l == asciiOnly {
			checkLoadersAgree(t, e.(core.EntryExtractor), []byte(data), key)
		}
	})
}

// checkLoadersAgree holds what x, of no encoding, reads from data to what
// every loader reads: the values iso-8859-1 reads, and utf-8's unless utf-8
// refuses the file. A value it reads is one errata vouches for.
func checkLoadersAgree(t *testing.T, x core.EntryExtractor, data []byte, key string) {
	t.Helper()
	got, err := x.FromData(data)
	if err != nil {
		return
	}
	for _, name := range encodingNames[1:] {
		e, _ := Build(Spec{File: "f", Key: key, Encoding: name})
		other, oerr := e.(core.EntryExtractor).FromData(data)
		if oerr == nil && !slices.Equal(got, other) || oerr != nil && name == "iso-8859-1" {
			t.Fatalf("no encoding reads %v, %s reads %v (%v)", got, name, other, oerr)
		}
	}
}

// checkWrittenBack reads data with l, writes every key and value it reads
// that is UTF-8 as Properties.store(OutputStream) writes it, and reads that
// back as the same keys and values, one a line.
func checkWrittenBack(t *testing.T, l loader, data []byte) {
	t.Helper()
	var written strings.Builder
	var keys, values []string
	_ = l.read(data, nil, func(en *core.Entry) error {
		if utf8.Valid(en.Key) && utf8.Valid(en.Value) && !strings.ContainsRune(string(en.Key)+string(en.Value), utf8.RuneError) {
			keys, values = append(keys, string(en.Key)), append(values, string(en.Value))
			written.WriteString(javaEscape(string(en.Key), true) + "=" + javaEscape(string(en.Value), false) + "\n")
		}
		return nil
	})
	i := 0
	err := l.read([]byte(written.String()), nil, func(en *core.Entry) error {
		if string(en.Key) != keys[i] || string(en.Value) != values[i] || en.Line != i+1 {
			t.Fatalf("%q=%q at line %d read back as %q=%q at line %d", keys[i], values[i], i+1, en.Key, en.Value, en.Line)
		}
		i++
		return nil
	})
	if err != nil || i != len(keys) {
		t.Fatalf("%d of %d read back: %v\n%s", i, len(keys), err, written.String())
	}
}

// checkLatin1IsUTF8OfTheBytes holds the iso-8859-1 read of data to the
// utf-8 read of its bytes each written as the character of its value.
func checkLatin1IsUTF8OfTheBytes(t *testing.T, data []byte) {
	t.Helper()
	var asText []byte
	for _, c := range data {
		asText = utf8.AppendRune(asText, rune(c))
	}
	latin, latinErr := entriesOf(loader{enc: latin1}, data)
	text, textErr := entriesOf(loader{enc: utf8Only}, asText)
	if latin != text || (latinErr == nil) != (textErr == nil) {
		t.Fatalf("iso-8859-1 read %q (%v), utf-8 of its characters %q (%v)", latin, latinErr, text, textErr)
	}
}

// entriesOf is every entry l reads from data, as key=value@line lines.
func entriesOf(l loader, data []byte) (string, error) {
	var b strings.Builder
	err := l.read(data, nil, func(en *core.Entry) error {
		b.WriteString(string(en.Key) + "=" + string(en.Value) + "@" + strconv.Itoa(en.Line) + "\n")
		return nil
	})
	return b.String(), err
}

// decodedLen is the length of data in an encoding: under iso-8859-1 each
// byte above 0x7F is two bytes of UTF-8, the most text the reader makes.
func decodedLen(data []byte, latin1 bool) int {
	n := len(data)
	for _, c := range data {
		if latin1 && c >= 0x80 {
			n++
		}
	}
	return n
}
