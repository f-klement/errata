package proto

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A file protoc's tokenizer refuses, or that text/scanner, which
// emicklei/proto reads with, would read another way, is an error naming
// the file and the line before emicklei/proto parses it: a number written
// as Go writes one, an octal number with an 8 or a 9, a number run into a
// name or a point, a byte outside ASCII or a control character outside a
// string or a comment, a backquote, a vertical tab or a form feed, a
// string across a line end or never closed, a ", a backquote or a
// backslash in single quotes, an escape protoc does not read, a surrogate
// with no partner, a NUL byte in a string or a comment, a /* never closed,
// and brackets that do not pair. Planted breaks, each its row's
// check removed.
func TestATokenProtocRefusesIsAnError(t *testing.T) {
	for src, want := range map[string]string{
		"option a = 1_000;":              `f.proto:1: a number runs into '_'`,
		"option a = 0o7;":                `f.proto:1: a number runs into 'o'`,
		"option a = 0b1;":                `f.proto:1: a number runs into 'b'`,
		"option a = 0x;":                 "f.proto:1: 0x is followed by no hex digit",
		"option a = 0x1p3;":              `a number runs into 'p'`,
		"option a = 08;":                 `a number runs into '8'`,
		"option a = 019;":                `a number runs into '9'`,
		"option a = 07.5;":               `a number runs into '.'`,
		"option a = 1.5.5;":              `a number runs into '.'`,
		"option a = 1e;":                 `a number runs into 'e'`,
		"\noption a = 1a;":               `f.proto:2: a number runs into 'a'`,
		"option a = é;":                  "f.proto:1: the byte 0xc3 stands outside a string or a comment, where protoc takes none",
		"option a = \x01;":               "the byte 0x01 stands outside",
		"option a = \x7f;":               "the byte 0x7f stands outside",
		"option a = `x`;":                "the byte 0x60 stands outside",
		"option a = 1;\v":                "the byte 0x0b stands outside",
		"option a = 1;\f":                "the byte 0x0c stands outside",
		"option a = \"x\ny\";":           "f.proto:1: a string runs past the end of its line",
		"option a = \"x;":                "f.proto:1: the string here is never closed",
		"option a = 'x\"y';":             `f.proto:1: a string in single quotes holds '"', which errata does not read; write the string in double quotes`,
		"option a = 'x`y';":              "a string in single quotes holds '`'",
		"option a = 'x\\ty';":            `a string in single quotes holds '\\'`,
		"option a = \"\\q\";":            `f.proto:1: an escape protoc does not read: \'q'`,
		"option a = \"\\400\";":          `an octal escape past \377`,
		"option a = \"\\x\";":            `the escape \x wants 1 hex digits`,
		"option a = \"\\u12\";":          `the escape \u wants 4 hex digits`,
		"option a = \"\\U0001F60\";":     `the escape \U wants 8 hex digits`,
		"option a = \"\\uD800\";":        `the escape \uD800 names no character UTF-8 can write`,
		"option a = \"\\U00110000\";":    `the escape \U00110000 names no character UTF-8 can write`,
		"option a = \"\\uDC00\";":        `the escape \uDC00 names no character UTF-8 can write`,
		"option a = \"\\uD83D\\uD83D\";": `the escape \uD83D names no character UTF-8 can write`,
		"option a = \"\\uD83D\\UDE00\";": `the escape \uD83D names no character UTF-8 can write`,
		"option a = \"x\x00\";":          "f.proto:1: a NUL byte in a string, which protoc refuses",
		"// x\x00\noption a = 1;":        "f.proto:1: a NUL byte in a comment, which protoc refuses",
		"/* x\n\x00 */":                  "f.proto:2: a NUL byte in a comment, which protoc refuses",
		"option a = \"\\":                "a backslash ends the file",
		"\n/* x":                         "f.proto:2: the /* here is never closed",
		"message M {":                    "f.proto:1: the { here is never closed",
		"message M { ]":                  "f.proto:1: the ] here closes no bracket of its kind",
		"}":                              "the } here closes no bracket of its kind",
		"option a = \xef\xbb\xbf1;":      "the byte 0xef stands outside",
	} {
		got := shown(extractPath(t, "package", accepttest.File("f.proto", src)))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], want) {
			t.Errorf("%q: got %q, want an error with %q", src, got, want)
		}
	}
}

// What protoc's tokenizer takes reads: a byte order mark at the start, a
// // comment that a lone CR does not end, though errata counts a line
// there, numbers protoc reads, the
// escapes it reads, and blanks of every kind it takes. Planted breaks:
// lex refusing the byte order mark; comment ending at a CR; fraction
// refusing 1. and .5.
func TestATokenProtocTakesReads(t *testing.T) {
	src := "\xef\xbb\xbfsyntax = \"proto2\";\r\n// c\r option z = 9;\npackage x;\n" +
		"option a = 1.;\toption b = .5;\noption c = 1E+5;\noption d = 0;\noption e = '';\n" +
		"option f = \"\\0\\12\\x7\\X41\\a\\b\\f\\n\\r\\v\";\n/* multi\nline */ option g = 0X1f;\n"
	f := accepttest.File("t.proto", src)
	same(t, extractPath(t, "package", f), "t.proto:4=x key package")
	same(t, extractPath(t, "option[*]", f),
		"t.proto:5=1. key a when option.a",
		"t.proto:5=.5 key b when option.b",
		"t.proto:6=1E+5 key c when option.c",
		"t.proto:7=0 key d when option.d",
		"t.proto:8= key e when option.e",
		"t.proto:9=\x00\n\x07A\a\b\f\n\r\v key f when option.f",
		"t.proto:11=31 key g when option.g")
}
