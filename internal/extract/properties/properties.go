// Package properties is the properties extractor: every value of a key in a
// Java .properties file, read as java.util.Properties.load reads it, through
// core's entry extractor.
package properties

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/propparse"
)

// Spec returns every value of Key in a Java .properties file. Key is
// the key after its escapes are read, matched as text and never parsed as a
// path, so server.port is the key server.port: the dots the yaml extractor
// reads as steps are characters of the key here.
type Spec struct {
	core.OneFile
	Key string `json:"key"`
	// Encoding is the encoding the program's loader reads the file in:
	// iso-8859-1 or utf-8. Left out, a byte that is not ASCII where it
	// could decide a value is refused (loader.vouch).
	Encoding string `json:"encoding,omitempty"`
}

// Kind is the properties kind, which a rule writes under the key properties.
var Kind = core.Kind[Spec]{Key: "properties", Place: Place, Resolve: Resolve, Describe: Describe}

// Place is p with only what decides where it reads: the file cleaned, and
// no max_bytes, since a limit does not change what is read.
func Place(p Spec) Spec {
	p.OneFile = p.Place()
	return p
}

// Resolve is p with its max_bytes written out, for errata list.
func Resolve(p Spec) Spec {
	p.OneFile = p.Resolved()
	return p
}

// Describe is what p's extractor returns: flat values, not literal in a
// file whose placeholders Spring or Log4j fill in and in a template file,
// as Build marks them.
func Describe(p Spec) check.Description {
	return check.Description{Label: "properties", NotLiteral: notLiteral(p.File) != nil}
}

// notLiteral is the test of a value of file that the tool reading it, or a
// template engine, computes: a ${ in a file of Spring Boot's
// (application.properties, bootstrap.properties and their -profile
// files) or of Log4j's (log4j2.properties, log4j2-test.properties and
// log4j.properties), which fill in ${name} from their own properties and
// the environment, and Log4j writes $${ as ${. A template is tested as
// the file it renders. Java reads any other value as written; a
// placeholder Maven's resource filtering fills in is not modelled, since
// the pom, not the file, turns it on.
func notLiteral(file string) func(*core.Entry) bool {
	_, base := core.FileParts(core.Untemplated(file))
	var test func(*core.Entry) bool
	if placeholderFile(base) {
		test = func(e *core.Entry) bool { return bytes.Contains(e.Value, []byte("${")) }
	}
	return core.TemplateNotLiteral(file, test)
}

// placeholderFile reports whether base names a properties file Spring Boot
// or Log4j reads and fills placeholders in: application, bootstrap,
// log4j2 and log4j, each alone or, but for log4j, with -something after
// it, then .properties.
func placeholderFile(base string) bool {
	stem, ok := strings.CutSuffix(base, ".properties")
	if !ok {
		return false
	}
	if stem == "log4j" {
		return true
	}
	for _, name := range []string{"application", "bootstrap", "log4j2"} {
		if stem == name || strings.HasPrefix(stem, name+"-") {
			return true
		}
	}
	return false
}

// Build checks p and returns its extractor.
func Build(p Spec) (check.Extractor, error) {
	src, err := p.Check(Kind.Key)
	if err != nil {
		return nil, err
	}
	if p.Key == "" {
		return nil, errors.New("properties: key is required")
	}
	enc, err := parseEncoding(p.Encoding)
	if err != nil {
		return nil, err
	}
	l := loader{enc: enc, key: []byte(p.Key)}
	// Java reads every value as written; Spring, Log4j and a template's
	// engine do not.
	return core.EntryExtractor{Source: src, Query: core.Query{Key: l.key, HasKey: true}, Read: core.TemplateRead(p.File, l.read), NotLiteral: notLiteral(p.File)}, nil
}

// Read reads data as java.util.Properties.load reads it in encoding,
// iso-8859-1 or utf-8 as Spec.Encoding names them, and calls visit with
// every key and value in file order, at the line where the key starts. It
// is the reader of a plugin that reads a properties file as a JVM tool
// loads it, such as Spring Boot or Log4j, so the plugin reads the bytes as
// this kind does. Its work is bounded by the file's size, as Build's is.
func Read(data []byte, encoding string, visit func(key, value string, line int) error) error {
	enc, err := parseEncoding(encoding)
	if err != nil || enc == asciiOnly {
		return fmt.Errorf("properties: Read takes iso-8859-1 or utf-8, not %s", core.Quote(encoding))
	}
	return loader{enc: enc}.read(data, core.NewMeter(len(data)), func(e *core.Entry) error {
		return visit(string(e.Key), string(e.Value), e.Line)
	})
}

// An encoding is how the loader that reads a file turns its bytes into
// characters. Java's loaders differ, and a \uXXXX escape reads the same
// under all of them:
//
//   - java.util.Properties.load(InputStream) takes each byte as the
//     character of its value, ISO 8859-1 (Properties.LineReader.readLine,
//     "(char)(byteBuf[off++] & 0xFF) is equivalent to calling a ISO8859-1
//     decoder", JDK 21);
//   - Spring Boot reads application.properties with the same
//     (OriginTrackedPropertiesLoader.CharacterReader, an InputStreamReader of
//     StandardCharsets.ISO_8859_1, 3.5.x and main);
//   - ResourceBundle on Java 9 and later reads UTF-8, and on a byte that is
//     not UTF-8 reads the decoder's buffer again as ISO 8859-1
//     (PropertyResourceBundle(InputStream) and
//     sun.util.PropertyResourceBundleCharset's decodeLoop, JDK 21).
type encoding uint8

const (
	// asciiOnly is no encoding named: a file whose loader errata does not
	// know, where a byte that is not ASCII is text errata cannot vouch for.
	asciiOnly encoding = iota
	latin1             // iso-8859-1: each byte is the character U+0000 to U+00FF
	utf8Only           // utf-8: the file is UTF-8, or refused
)

// parseEncoding is the encoding name sets, asciiOnly for none.
func parseEncoding(name string) (encoding, error) {
	switch name {
	case "":
		return asciiOnly, nil
	case "iso-8859-1":
		return latin1, nil
	case "utf-8":
		return utf8Only, nil
	}
	return asciiOnly, fmt.Errorf("properties: encoding %s is not one errata reads; write iso-8859-1, as Properties.load and Spring Boot read, or utf-8, as ResourceBundle reads, or leave it out to refuse a byte that is not ASCII", core.Quote(name))
}

// loader reads a file as the loader of its encoding does, for the spec's key.
type loader struct {
	enc encoding
	key []byte
}

// errNotASCII is the refusal of a byte that is not ASCII under no encoding.
const errNotASCII = "%s holds a byte that is not ASCII, which Properties.load and Spring Boot read as ISO 8859-1 and ResourceBundle as UTF-8; set encoding: to iso-8859-1 or utf-8 for the loader that reads the file, or write the character as a \\uXXXX escape"

// vouch refuses an entry, its key unescaped and whether its key and its
// value hold a byte that is not ASCII, whose text hangs on an encoding no
// spec named. A key with such a byte is text that is not ASCII under
// ISO 8859-1 and UTF-8, the encodings Java's loaders read, so it is refused
// only when the spec's key is not ASCII either; a value only when its key
// is the spec's. Any other entry reads on, since neither encoding makes it
// one the spec selects. An encoding whose bytes above 0x7F may decode to
// ASCII, such as Shift_JIS read through load(Reader), is not one of them.
func (l loader) vouch(key []byte, keyHigh, valueHigh bool) error {
	switch {
	case l.enc != asciiOnly:
		return nil
	case keyHigh && !isASCII(l.key):
		return fmt.Errorf(errNotASCII, "the key")
	case valueHigh && bytes.Equal(key, l.key):
		return fmt.Errorf(errNotASCII, "the value")
	}
	return nil
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// notUTF8 refuses data, read as utf-8, at the line of its first byte that
// is not UTF-8, charging m for the bytes it looked at.
func notUTF8(data []byte, lines *core.LineCursor, m *core.Meter) error {
	if err := m.Charge(len(data)); err != nil || utf8.Valid(data) {
		return err
	}
	i := 0
	for {
		r, w := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && w == 1 {
			return core.LineError(lines.At(i), "a byte that is not UTF-8, on which ResourceBundle reads the file as ISO 8859-1 instead")
		}
		i += w
	}
}

// read reads a .properties file as java.util.Properties.load does
// (propparse.Parse), and visits every key and value in file order, at the
// line where the key starts. Properties.load keeps the last value of a key
// set twice; errata returns every one, so an agree rule sees the file
// disagree with itself. The bytes are characters as l's encoding says:
// under iso-8859-1 each byte above 0x7F is the character of its value,
// under utf-8 the file is UTF-8 or refused, and under none such a byte is
// kept and refused where it could decide a value (vouch).
func (l loader) read(data []byte, m *core.Meter, visit func(*core.Entry) error) error {
	if l.enc == utf8Only {
		if err := notUTF8(data, core.NewLineCursor(data), m); err != nil {
			return err
		}
	}
	var e core.Entry
	o := propparse.Options{Latin1: l.enc == latin1, LineWork: core.LineWork}
	if m != nil {
		o.Budget = m
	}
	return propparse.Parse(data, o, func(p *propparse.Pair) error {
		if err := l.vouch(p.Key, p.KeyHigh, p.ValueHigh); err != nil {
			return core.LineError(p.Line, "%v", err)
		}
		e.Key, e.Value, e.Line = p.Key, p.Value, p.Line
		return visit(&e)
	})
}
