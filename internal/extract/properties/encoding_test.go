package properties

import (
	"testing"
)

// withEncoding is props("a") read in enc.
func withEncoding(enc string) Spec {
	s := props("a")
	s.Encoding = enc
	return s
}

// The text a value means hangs on the loader, which reads the file's bytes
// in an encoding of its own (JDK 21 and Spring Boot 3.5.x and main):
//
//   - java.util.Properties.load(InputStream) reads each byte as one
//     character: LineReader.readLine's "(char)(byteBuf[off++] & 0xFF) is
//     equivalent to calling a ISO8859-1 decoder";
//   - Spring Boot's OriginTrackedPropertiesLoader.CharacterReader reads
//     application.properties through new InputStreamReader(
//     resource.getInputStream(), StandardCharsets.ISO_8859_1);
//   - PropertyResourceBundle(InputStream), which ResourceBundle.getBundle
//     reads a bundle's .properties file with on Java 9 and later, decodes
//     UTF-8 with PropertyResourceBundleCharset, which on a byte that is not
//     UTF-8 resets to the start of its buffer and reads it as ISO 8859-1.
//
// So é written as UTF-8, C3 A9, is é to ResourceBundle and Ã© to the other
// two, and written as Latin-1, E9, é to the other two and to ResourceBundle
// Latin-1 again from about there on. A \u00e9 escape is é to all three, as
// loadConvert reads it after any decoding. With no encoding, errata refuses
// the value, naming its line. The planted breaks: no refusal of a value with
// a byte above 0x7F, the bytes copied under iso-8859-1, and utf-8 reading
// on past a byte that is not UTF-8.
func TestPropertiesReadsEachEncodingAsItsLoader(t *testing.T) {
	notASCII := "a.properties: line 2: the value holds a byte that is not ASCII, which Properties.load and Spring Boot read as ISO 8859-1 and ResourceBundle as UTF-8; set encoding: to iso-8859-1 or utf-8 for the loader that reads the file, or write the character as a \\uXXXX escape"
	notUTF8 := "a.properties: line 2: a byte that is not UTF-8, on which ResourceBundle reads the file as ISO 8859-1 instead"
	files := map[string]string{"utf-8": "x=1\na=caf\xc3\xa9\n", "latin-1": "x=1\na=caf\xe9\n", "escaped": "x=1\na=caf\\u00e9\n", "the least byte above 0x7F": "x=1\na=\x80\n"}
	for _, c := range []struct{ encoding, file, want, refused string }{
		{"", "utf-8", "", notASCII},
		{"", "latin-1", "", notASCII},
		{"", "escaped", "café@2", ""},
		{"iso-8859-1", "utf-8", "cafÃ©@2", ""},
		{"iso-8859-1", "latin-1", "café@2", ""},
		{"iso-8859-1", "escaped", "café@2", ""},
		{"iso-8859-1", "the least byte above 0x7F", "\u0080@2", ""},
		{"utf-8", "utf-8", "café@2", ""},
		{"utf-8", "latin-1", "", notUTF8},
		{"utf-8", "escaped", "café@2", ""},
	} {
		s, body := withEncoding(c.encoding), files[c.file]
		if c.refused != "" {
			if got := refusal(t, body, s); got != c.refused {
				t.Errorf("%q, %s file: error %q, want %q", c.encoding, c.file, got, c.refused)
			}
			continue
		}
		if got := values(t, body, s); got != c.want {
			t.Errorf("%q, %s file: got %q, want %q", c.encoding, c.file, got, c.want)
		}
	}
	// A key that is not ASCII, written raw as UTF-8: the key é under utf-8,
	// and Ã© under iso-8859-1, which is not the spec's key.
	for enc, want := range map[string]string{"utf-8": "\u00fc@1", "iso-8859-1": ""} {
		s := props("\u00e9")
		s.Encoding = enc
		if got := values(t, "\xc3\xa9=\xc3\xbc\n", s); got != want {
			t.Errorf("%q, a key that is not ASCII: got %q, want %q", enc, got, want)
		}
	}
}

// With no encoding, a byte above 0x7F is refused only where it could
// decide a value the spec selects: in that value, or in any key when the
// spec's key is not ASCII. Anywhere else no encoding changes what is
// selected, so the file reads on. The planted breaks: a key's byte never
// refused, every value's refused, the first byte of a line taken as its
// last, and the bytes of one line left for the next.
func TestPropertiesRefusesOnlyWhatDecidesAValue(t *testing.T) {
	for _, c := range []struct{ name, body, key, want string }{
		{"a comment", "# caf\xc3\xa9 \xff\na=1\n", "a", "1@2"},
		{"another key's value", "b=caf\xc3\xa9\na=1\n", "a", "1@2"},
		{"a key, for a key that is ASCII", "caf\xc3\xa9=1\na=2\n", "a", "2@2"},
		{"a byte order mark", "\xef\xbb\xbfa=1\na=2\n", "a", "2@2"},
		{"an escaped key that is not ASCII", "caf\\u00e9=1\n", "café", "1@1"},
		{"after a line with such a byte", "x=\xc3\xa9\ncaf\\u00e9=1\n", "café", "1@2"},
		{"a key with no value", "a\n", "a", "@1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := values(t, c.body, props(c.key)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	for _, c := range []struct{ name, body, key, what string }{
		{"a key, for a key that is not ASCII", "x=1\ncaf\xc3\xa9=1\n", "café", "the key"},
		{"a key and a value", "x=1\n\xe9=\xe9\n", "café", "the key"},
		{"a value joined to its key's line", "x=1\na=1\\\n  \xe9\n", "a", "the value"},
		{"a value that starts with one", "x=1\na=\xe9x\n", "a", "the value"},
		{"the least such byte in a value", "x=1\na=\x80\n", "a", "the value"},
		{"the least such byte in a key", "x=1\n\x80=1\n", "\x80", "the key"},
		{"a value that starts with one, its key escaped", "x=1\ncaf\\u00e9=\xe9x\n", "café", "the value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			want := "a.properties: line 2: " + c.what + " holds a byte that is not ASCII"
			if got := refusal(t, c.body, props(c.key)); len(got) < len(want) || got[:len(want)] != want {
				t.Errorf("error %q, want %q", got, want)
			}
		})
	}
}

// utf-8 refuses a file with any byte that is not UTF-8, in a comment too:
// PropertyResourceBundleCharset reads the decoder's whole buffer again as
// ISO 8859-1 on it, so it changes the values before it as well as after.
// Java's decoder (sun.nio.cs.UTF_8) and Go's agree on what is not UTF-8: an
// encoded surrogate, an overlong form and a sequence cut short among them.
// The planted break: utf-8 reading on, as no encoding does.
func TestPropertiesUTF8RefusesAFileThatIsNotUTF8(t *testing.T) {
	for _, body := range []string{"a=1\n# caf\xe9\n", "a=1\nb=\xed\xa0\x80\n", "a=1\nb=\xc0\xaf\n", "a=1\n\xe2\x82"} {
		want := "a.properties: line 2: a byte that is not UTF-8"
		if got := refusal(t, body, withEncoding("utf-8")); len(got) < len(want) || got[:len(want)] != want {
			t.Errorf("%q: error %q, want %q", body, got, want)
		}
	}
}

// An encoding errata does not read does not load, and the message names
// the two it reads, as the ini dialects' does. The planted break: a name
// in another case taken.
func TestBuildRefusesAnUnknownEncoding(t *testing.T) {
	for _, name := range []string{"UTF-8", "utf8", "latin1", "ISO-8859-1", "ascii", "us-ascii", " utf-8"} {
		want := "properties: encoding " + `"` + name + `"` + " is not one errata reads; write iso-8859-1, as Properties.load and Spring Boot read, or utf-8, as ResourceBundle reads, or leave it out to refuse a byte that is not ASCII"
		if _, err := Build(withEncoding(name)); err == nil || err.Error() != want {
			t.Errorf("%q: error %v, want %q", name, err, want)
		}
	}
	for _, name := range encodingNames {
		if _, err := Build(withEncoding(name)); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}
